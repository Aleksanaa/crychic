// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"

	"crychic/internal/cache"
)

// newCachedMediaManager returns a served MediaManager with a media cache of
// maxBytes.
func newCachedMediaManager(t *testing.T, maxBytes int64, handler http.HandlerFunc) (*MediaManager, string) {
	t.Helper()
	mm := newServedMediaManager(t, handler)
	dir := t.TempDir()
	store, err := cache.Open(filepath.Join(dir, "cache.db"), maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	mm.cache = store
	return mm, filepath.Join(dir, "media")
}

func TestMediaFileDownloadsOnceIntoTheCache(t *testing.T) {
	video := bytes.Repeat([]byte("frame"), 1000)
	var requests atomic.Int32
	mm, _ := newCachedMediaManager(t, 1<<20, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer token" || r.URL.Path != "/_matrix/client/v1/media/download/example.org/v" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(video)
	})
	ref := FileRef{MXC: "mxc://example.org/v", MIME: "video/mp4", Size: int64(len(video))}
	var last [2]int64
	path, err := mm.MediaFile(context.Background(), ref, func(d, total int64) { last = [2]int64{d, total} })
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) != ".mp4" {
		t.Fatalf("path = %q, want an .mp4 file", path)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, video) {
		t.Fatal("file content differs from the upload")
	}
	if last != [2]int64{int64(len(video)), int64(len(video))} {
		t.Fatalf("last progress = %v, want the whole file", last)
	}
	again, err := mm.MediaFile(context.Background(), ref, nil)
	if err != nil || again != path {
		t.Fatalf("second MediaFile = %q, %v; want %q", again, err, path)
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}

	saved, err := mm.DownloadAttachment(context.Background(), ref.MXC, nil, "clip.mp4", t.TempDir(), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(saved); !bytes.Equal(got, video) {
		t.Fatal("saved attachment differs from the cached file")
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests after saving = %d, want the cached file reused", n)
	}
}

func TestMediaFileDecryptsAndChecksTheHash(t *testing.T) {
	plain := bytes.Repeat([]byte("secret frame "), 500)
	enc := attachment.NewEncryptedFile()
	cipher := enc.Encrypt(plain)
	// Events carry keys as JSON, which leaves them to decode on first use.
	raw, err := json.Marshal(event.EncryptedFileInfo{EncryptedFile: *enc, URL: "mxc://example.org/e"})
	if err != nil {
		t.Fatal(err)
	}
	file := parseEncryptedFile(gjson.ParseBytes(raw))
	tampered := false
	mm, filesDir := newCachedMediaManager(t, 1<<20, func(w http.ResponseWriter, r *http.Request) {
		body := bytes.Clone(cipher)
		if tampered {
			body[10] ^= 1
		}
		_, _ = w.Write(body)
	})

	tampered = true
	bad := FileRef{MXC: "mxc://example.org/bad", File: file, Name: "clip.webm"}
	if _, err := mm.MediaFile(context.Background(), bad, nil); !errors.Is(err, attachment.ErrHashMismatch) {
		t.Fatalf("MediaFile of tampered file err = %v, want a hash mismatch", err)
	}
	entries, _ := os.ReadDir(filesDir)
	if len(entries) != 0 {
		t.Fatalf("media files after a failed download = %d, want none", len(entries))
	}

	tampered = false
	path, err := mm.MediaFile(context.Background(), FileRef{MXC: file.URL, File: file, Name: "clip.webm"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) != ".webm" {
		t.Fatalf("path = %q, want the file name's extension", path)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, plain) {
		t.Fatal("decrypted file differs from the plaintext")
	}
}

func TestMediaFileRefusesFilesOverTheCacheBudget(t *testing.T) {
	var requests atomic.Int32
	mm, _ := newCachedMediaManager(t, 100, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Transfer-Encoding", "chunked")
		_, _ = w.Write(bytes.Repeat([]byte("x"), 101))
	})
	if _, err := mm.MediaFile(context.Background(), FileRef{MXC: "mxc://example.org/big", Size: 101}, nil); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("declared size err = %v, want ErrMediaTooLarge", err)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("requests = %d, want none for a declared size over the budget", n)
	}
	if _, err := mm.MediaFile(context.Background(), FileRef{MXC: "mxc://example.org/big"}, nil); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("undeclared size err = %v, want ErrMediaTooLarge", err)
	}
}

func TestStreamSourceOnlyForPlainUploads(t *testing.T) {
	var probes atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		if r.Header.Get("Range") != "bytes=0-0" || r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("probe headers %v", r.Header)
		}
		w.Header().Set("Content-Range", "bytes 0-0/10")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("x"))
	})
	ctx := context.Background()
	for range 2 {
		url, headers, ok := mm.StreamSource(ctx, FileRef{MXC: "mxc://example.org/v"})
		if !ok || !strings.HasSuffix(url, "/_matrix/client/v1/media/download/example.org/v") || headers["Authorization"] != "Bearer token" {
			t.Fatalf("StreamSource = %q, %v, %v; want the authenticated download", url, headers, ok)
		}
	}
	if n := probes.Load(); n != 1 {
		t.Errorf("probes = %d, want one per homeserver", n)
	}
	if _, _, ok := mm.StreamSource(ctx, FileRef{MXC: "mxc://example.org/e", File: &event.EncryptedFileInfo{}}); ok {
		t.Fatal("StreamSource offered an encrypted upload")
	}
}

// Synapse answers a range request with the whole file, which players cannot stream.
func TestStreamSourceNeedsByteRanges(t *testing.T) {
	var probes atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		_, _ = w.Write(bytes.Repeat([]byte("x"), 10))
	})
	for range 2 {
		if url, _, ok := mm.StreamSource(context.Background(), FileRef{MXC: "mxc://example.org/v"}); ok {
			t.Fatalf("StreamSource = %q on a homeserver without byte ranges", url)
		}
	}
	if n := probes.Load(); n != 1 {
		t.Errorf("probes = %d, want one per homeserver", n)
	}
}
