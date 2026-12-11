// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli/database"

	"crychic/internal/cache"
	"crychic/internal/state"
)

func TestMediaManagerLRUAndByteBound(t *testing.T) {
	mm := NewMediaManager(nil, nil)
	mm.smallMem = newMemPool(3, 1024)

	img1 := image.NewRGBA(image.Rect(0, 0, 10, 10)) // 400 bytes
	img2 := image.NewRGBA(image.Rect(0, 0, 10, 10)) // 400 bytes
	img3 := image.NewRGBA(image.Rect(0, 0, 10, 10)) // 400 bytes

	u1 := id.ContentURIString("mxc://example.org/1")
	u2 := id.ContentURIString("mxc://example.org/2")
	u3 := id.ContentURIString("mxc://example.org/3")

	mm.storeMem(avatarCacheKey(u1, 96), &MediaImage{RGBA: img1})
	mm.storeMem(avatarCacheKey(u2, 96), &MediaImage{RGBA: img2})
	// Promote u1 so u2 becomes LRU.
	if got := mm.Peek(MediaRef{MXC: u1, Use: MediaAvatar, Size: 96}).RGBA; got != img1 {
		t.Fatalf("expected img1 hit")
	}
	// Adding u3 pushes total bytes to 1200 > 1024, so LRU (u2) must be evicted while u1 stays.
	mm.storeMem(avatarCacheKey(u3, 96), &MediaImage{RGBA: img3})

	if mm.Peek(MediaRef{MXC: u2, Use: MediaAvatar, Size: 96}) != nil {
		t.Fatal("expected LRU entry u2 to be evicted")
	}
	if mm.Peek(MediaRef{MXC: u1, Use: MediaAvatar, Size: 96}).RGBA != img1 {
		t.Fatal("expected recently accessed u1 to remain")
	}
	if mm.Peek(MediaRef{MXC: u3, Use: MediaAvatar, Size: 96}).RGBA != img3 {
		t.Fatal("expected newest u3 to remain")
	}

	mm.Clear()
	if mm.Peek(MediaRef{MXC: u1, Use: MediaAvatar, Size: 96}) != nil || mm.Peek(MediaRef{MXC: u3, Use: MediaAvatar, Size: 96}) != nil {
		t.Fatal("expected Clear() to empty L1 memory cache")
	}
}

func TestTimelinePicturesDoNotEvictAvatars(t *testing.T) {
	mm := NewMediaManager(nil, nil)
	avatar := id.ContentURIString("mxc://example.org/avatar")
	mm.storeMem(avatarCacheKey(avatar, 96), &MediaImage{RGBA: image.NewRGBA(image.Rect(0, 0, 96, 96))})
	// Far more 720px pictures than the large pool's byte cap holds.
	for i := range 40 {
		uri := id.ContentURIString(fmt.Sprintf("mxc://example.org/pic%d", i))
		mm.storeMem(imageMemKey(uri, 720), &MediaImage{RGBA: image.NewRGBA(image.Rect(0, 0, 720, 720))})
	}
	if mm.Peek(MediaRef{MXC: avatar, Use: MediaAvatar, Size: 96}) == nil {
		t.Fatal("timeline pictures evicted an avatar")
	}
	if mm.largeMem.cache.bytes > maxMemoryLargeBytes {
		t.Fatalf("large pool holds %d bytes, over its %d cap", mm.largeMem.cache.bytes, maxMemoryLargeBytes)
	}
}

func TestFetchAvatarKeepsRequestedSize(t *testing.T) {
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1200, 600))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uri := id.ContentURIString("mxc://example.org/big")
	if err := store.PutMedia(ctx, avatarCacheKey(uri, 96), "image/png", buf.Bytes()); err != nil {
		t.Fatal(err)
	}

	mi, err := NewMediaManager(nil, store).Fetch(ctx, MediaRef{MXC: uri, Use: MediaAvatar, Size: 96})
	if err != nil {
		t.Fatal(err)
	}
	if b := mi.RGBA.Bounds(); b.Dx() != 96 || b.Dy() != 48 {
		t.Fatalf("avatar size = %dx%d, want 96x48", b.Dx(), b.Dy())
	}
}

func TestLightboxImagesStayOutOfMemoryCache(t *testing.T) {
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 5000, 1000))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uri := id.ContentURIString("mxc://example.org/photo")
	for _, key := range []string{imageDiskKey(uri, false, 720), imageDiskKey(uri, false, 1600), "img:orig:" + string(uri)} {
		if err := store.PutMedia(ctx, key, "image/png", buf.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	mm := NewMediaManager(nil, store)

	if mi, err := mm.Fetch(ctx, MediaRef{MXC: uri, Use: MediaPreview, Size: 1600}); err != nil || mi.RGBA.Bounds().Dx() != 1600 {
		t.Fatalf("preview = %v, %v; want 1600px wide", mi, err)
	}
	if mi, err := mm.Fetch(ctx, MediaRef{MXC: uri, Use: MediaOriginal}); err != nil || mi.RGBA.Bounds().Dx() != maxOriginalEdge {
		t.Fatalf("original = %v, %v; want it bounded to %dpx", mi, err, maxOriginalEdge)
	}
	if b := mm.smallMem.cache.bytes + mm.largeMem.cache.bytes; b != 0 {
		t.Fatalf("L1 holds %d bytes after lightbox loads, want 0", b)
	}

	inline := MediaRef{MXC: uri, MIME: "image/png", Use: MediaInline, Size: 720}
	if _, err := mm.Fetch(ctx, inline); err != nil {
		t.Fatal(err)
	}
	if mm.Peek(inline) == nil {
		t.Fatal("inline fetch did not keep the timeline image in L1")
	}
}

func TestBackoffForHTTPStatus(t *testing.T) {
	if d := backoffForHTTPStatus(http.StatusNotFound, ""); d != permanentBackoff {
		t.Fatalf("404 backoff = %v, want %v", d, permanentBackoff)
	}
	if d := backoffForHTTPStatus(http.StatusGone, ""); d != permanentBackoff {
		t.Fatalf("410 backoff = %v, want %v", d, permanentBackoff)
	}
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, "30"); d != 30*time.Second {
		t.Fatalf("429 Retry-After=30 backoff = %v, want 30s", d)
	}
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, "9999"); d != 5*time.Minute {
		t.Fatalf("429 clamped backoff = %v, want 5m", d)
	}
	if d := backoffForHTTPStatus(http.StatusBadGateway, ""); d != transientBackoff {
		t.Fatalf("502 backoff = %v, want %v", d, transientBackoff)
	}
	// Retry-After may also be an HTTP-date.
	future := time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, future); d < 90*time.Second || d > 2*time.Minute {
		t.Fatalf("429 date backoff = %v, want about 2m", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, past); d != transientBackoff {
		t.Fatalf("429 past date backoff = %v, want %v", d, transientBackoff)
	}
}

func TestEventLRU(t *testing.T) {
	c := newEventLRU(2)
	e1 := &database.Event{RowID: 1, ID: "$e1"}
	e2 := &database.Event{RowID: 2, ID: "$e2"}
	e3 := &database.Event{RowID: 3, ID: "$e3"}

	c.Put(1, e1)
	c.Put(2, e2)
	_ = c.Get(1) // promote 1
	c.Put(3, e3) // should evict 2

	if c.Get(2) != nil || c.GetByID("$e2") != nil {
		t.Fatal("expected row 2 to be evicted from both RowID and EventID indexes")
	}
	if c.Get(1) != e1 || c.GetByID("$e1") != e1 || c.Get(3) != e3 || c.GetByID("$e3") != e3 {
		t.Fatal("expected rows 1 and 3 to remain in both indexes")
	}
}

func TestReplyFallbackAndSnippet(t *testing.T) {
	raw := "> <@alice:example.org> First line\n> Second line\n\nMy actual reply"
	sender, snippet := parseReplyFallback(raw)
	if sender != "@alice:example.org" {
		t.Fatalf("sender = %q, want @alice:example.org", sender)
	}
	if snippet != "First line Second line" {
		t.Fatalf("snippet = %q, want %q", snippet, "First line Second line")
	}
}

func TestRoomLRUPinnedProtection(t *testing.T) {
	r := newRoomLRU(2)
	r1 := id.RoomID("!r1:example.org")
	r2 := id.RoomID("!r2:example.org")
	r3 := id.RoomID("!r3:example.org")

	if ev := r.Touch(r1, r1); len(ev) != 0 {
		t.Fatalf("unexpected eviction: %v", ev)
	}
	if ev := r.Touch(r2, r1); len(ev) != 0 {
		t.Fatalf("unexpected eviction: %v", ev)
	}
	// Touch r3 while r1 (oldest) is pinned: r2 must be evicted instead of r1.
	ev := r.Touch(r3, r1)
	if len(ev) != 1 || ev[0] != r2 {
		t.Fatalf("evicted = %v, want [%s]", ev, r2)
	}
}

func TestEvictInactiveRoomsRespectsExplicitActiveRoom(t *testing.T) {
	st := state.NewStore()
	active := id.RoomID("!active:example.org")
	inactive := id.RoomID("!inactive:example.org")
	st.WithLock(func(s *state.Store) {
		s.Members[active] = []state.Member{{UserID: "@a:example.org"}}
		s.Members[inactive] = []state.Member{{UserID: "@b:example.org"}}
	})
	svc := &Service{
		store:        st,
		loadedRooms:  map[id.RoomID]bool{active: true, inactive: true},
		memberNames:  make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents: make(map[id.RoomID]*event.Event),
	}
	svc.SetActiveRoom(active)
	svc.evictInactiveRooms([]id.RoomID{active, inactive})

	st.WithRLock(func(s *state.Store) {
		if len(s.Members[active]) != 1 {
			t.Fatalf("active room members evicted despite SetActiveRoom")
		}
		if len(s.Members[inactive]) != 0 {
			t.Fatalf("inactive room members not evicted")
		}
	})
}

func TestSanitizeFilename(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"report.pdf", "report.pdf"},
		{"../../etc/passwd", "passwd"},
		{`C:\Users\alice\notes.txt`, "notes.txt"},
		{"   ", "attachment"},
		{"..", "attachment"},
	}
	for _, tc := range tests {
		if got := sanitizeFilename(tc.in); got != tc.want {
			t.Fatalf("sanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDecodeLocalMediaAndMIME(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	src.SetRGBA(0, 0, color.RGBA{R: 120, G: 180, B: 240, A: 255})
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	thumb, err := DecodeLocalMedia(imgPath, 80)
	if err != nil {
		t.Fatal(err)
	}
	if b := thumb.RGBA.Bounds(); b.Dx() != 80 || b.Dy() != 40 {
		t.Fatalf("thumb size = %dx%d, want 80x40", b.Dx(), b.Dy())
	}

	rf, err := os.Open(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rf.Close()
	if got := detectUploadMIME(rf, "sample.bin", ""); got != "image/png" {
		t.Fatalf("detectUploadMIME = %q, want image/png", got)
	}
}
