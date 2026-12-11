// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRehostPreviewImageEncryptsAndCaches(t *testing.T) {
	png := encodeTestPNG(t, 4, 3)
	var uploads [][]byte
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/upload") {
			body, _ := io.ReadAll(r.Body)
			uploads = append(uploads, body)
			_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/rehosted"}`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	s := &Service{media: mm}

	for range 2 {
		img, err := s.rehostPreviewImage(context.Background(), "mxc://example.org/og", true)
		if err != nil {
			t.Fatal(err)
		}
		if img.file == nil || img.file.URL != "mxc://example.org/rehosted" || img.w != 4 || img.h != 3 {
			t.Fatalf("rehosted = %+v, want an encrypted 4x3 upload", img)
		}
	}
	if len(uploads) != 1 {
		t.Fatalf("uploads = %d, want the second call served from cache", len(uploads))
	}
	if bytes.Equal(uploads[0], png) {
		t.Fatal("uploaded the image unencrypted")
	}
}
