// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestImageEditorRotateCropDraw(t *testing.T) {
	// 4x2 image with distinct corner pixels.
	src := image.NewRGBA(image.Rect(0, 0, 4, 2))
	red := color.RGBA{R: 255, A: 255}
	green := color.RGBA{G: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	src.SetRGBA(0, 0, red)
	src.SetRGBA(3, 0, green)
	src.SetRGBA(0, 1, blue)

	// Rotate 90° CW: 4x2 -> 2x4; (0,0) -> (1,0), (3,0) -> (1,3), (0,1) -> (0,0).
	cw := rotateRGBA90CW(src)
	if cw.Bounds().Dx() != 2 || cw.Bounds().Dy() != 4 {
		t.Fatalf("rotateRGBA90CW bounds = %v, want 2x4", cw.Bounds())
	}
	if cw.RGBAAt(1, 0) != red || cw.RGBAAt(1, 3) != green || cw.RGBAAt(0, 0) != blue {
		t.Fatalf("rotateRGBA90CW pixel mismatch: (1,0)=%v (1,3)=%v (0,0)=%v", cw.RGBAAt(1, 0), cw.RGBAAt(1, 3), cw.RGBAAt(0, 0))
	}

	// Rotate 90° CCW back to 4x2: restores original pixels.
	back := rotateRGBA90CCW(cw)
	if back.Bounds().Dx() != 4 || back.Bounds().Dy() != 2 {
		t.Fatalf("rotateRGBA90CCW bounds = %v, want 4x2", back.Bounds())
	}
	if back.RGBAAt(0, 0) != red || back.RGBAAt(3, 0) != green || back.RGBAAt(0, 1) != blue {
		t.Fatalf("rotateRGBA90CCW did not restore original pixels")
	}

	// Crop 10x10 -> 4x5.
	big := image.NewRGBA(image.Rect(0, 0, 10, 10))
	big.SetRGBA(3, 4, red)
	cropped := cropRGBA(big, image.Rect(2, 3, 6, 8))
	if cropped.Bounds().Dx() != 4 || cropped.Bounds().Dy() != 5 {
		t.Fatalf("cropRGBA bounds = %v, want 4x5", cropped.Bounds())
	}
	if cropped.RGBAAt(1, 1) != red {
		t.Fatalf("cropped pixel (1,1) = %v, want red", cropped.RGBAAt(1, 1))
	}

	// Draw brush segment across 20x20 image.
	canvas := image.NewRGBA(image.Rect(0, 0, 20, 20))
	drawBrushSegment(canvas, 2, 10, 18, 10, green, 2)
	if canvas.RGBAAt(10, 10) != green {
		t.Fatalf("expected center of brush stroke to be green, got %v", canvas.RGBAAt(10, 10))
	}

	// Verify unzoomStagePoint inverts a 2x center-anchored zoom + pan.
	ux, uy := unzoomStagePoint(620, 350, 800, 500, 2.0, 20, -10)
	if ux != 500 || uy != 305 {
		t.Fatalf("unzoomStagePoint = (%.1f, %.1f), want (500.0, 305.0)", ux, uy)
	}
}

func TestLocalUploadPreviewAndEditor(t *testing.T) {
	rid := id.RoomID("!imgedit:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PhotoRoom"}
	})

	// Create a real 40x20 PNG on disk.
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	pngBytes, err := encodeRGBAPNG(img)
	if err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(t.TempDir(), "sample.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	app.Advance(0)

	a.enqueueDroppedURIs(nil, composerTarget{Room: rid}, []string{"file://" + imgPath})
	app.Advance(0)

	// Clicking the local upload chip opens the shared image preview lightbox.
	app.Press("label:Preview sample.png")
	app.Advance(50 * time.Millisecond)
	lt := a.lightbox.Get()
	if lt == nil || lt.UploadID == 0 || lt.LocalPath != imgPath {
		t.Fatalf("expected lightbox open for local upload, got %+v", lt)
	}

	// Enter Edit mode, rotate right (40x20 -> 20x40), and click Done.
	app.Press("label:Edit image")
	app.Advance(0)
	if len(app.Query("id:image-editor-toolbar")) != 1 {
		t.Fatalf("expected image-editor-toolbar to appear in Edit mode")
	}
	app.Press("label:Rotate right")
	app.Advance(0)
	app.Press("text:Done")
	app.Advance(0)

	// Verify the pending upload's updated file has rotated 20x40 dimensions.
	a.ulMu.RLock()
	if len(a.uploads) != 1 {
		a.ulMu.RUnlock()
		t.Fatalf("expected 1 upload, got %d", len(a.uploads))
	}
	editedPath := a.uploads[0].Path
	a.ulMu.RUnlock()
	defer os.Remove(editedPath)

	mi, err := matrix.DecodeLocalMedia(editedPath, 0)
	if err != nil {
		t.Fatalf("decode edited image: %v", err)
	}
	decoded := mi.RGBA
	if decoded.Bounds().Dx() != 20 || decoded.Bounds().Dy() != 40 {
		t.Fatalf("expected rotated upload dimensions 20x40, got %dx%d", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}
}
