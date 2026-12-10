// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type uploadStatus int

const (
	uploadActive uploadStatus = iota
	uploadDone
	uploadFailed
)

type pendingUpload struct {
	ID        int
	RoomID    id.RoomID
	Thread    id.EventID
	Path      string
	Filename  string
	MIME      string
	Size      int64
	Temporary bool
	IsImage   bool
	Thumb     *matrix.MediaImage
	Status    uploadStatus
	Sent      int64
	Total     int64
	Uploaded  *matrix.UploadedMedia
	Err       error
	cancel    context.CancelFunc
}

func (a *App) bumpUploadRev(cx *core.Scope) {
	if a.ulRev == nil {
		return
	}
	if cx != nil {
		cx.Post(func() {
			a.ulRev.Update(func(n uint64) uint64 { return n + 1 })
		})
		return
	}
	a.scopeMu.RLock()
	root := a.rootCx
	a.scopeMu.RUnlock()
	if root != nil {
		root.Post(func() {
			a.ulRev.Update(func(n uint64) uint64 { return n + 1 })
		})
	}
}

// localThumbnail decodes the composer preview of a local picture, or
// returns nil when the file is not one it can draw. It blocks, so callers
// run it off the UI thread.
func (a *App) localThumbnail(path string) *matrix.MediaImage {
	mi, err := matrix.DecodeLocalMedia(path, 88)
	if err != nil || mi.SVG != nil && a.vectors.parse(mi) == nil {
		return nil
	}
	return mi
}

func (a *App) pickAndUploadFiles(cx *core.Scope, cs *composerState) {
	target := a.composerTargetOf(cs)
	if target.Room == "" || a.matrix == nil {
		return
	}
	cx.PickFiles(core.PickFilesOptions{
		Multiple: true,
		Title:    locales.UploadPickerTitle(cx),
		Button:   locales.UploadPickerButton(cx),
	}, func(files []core.File, err error) {
		if err != nil {
			a.showToast(locales.UploadPickerFailed(cx))
			return
		}
		if len(files) == 0 {
			return
		}
		a.enqueueUploads(cx, target, files)
	})
}

func inferFileMIME(name, path, existing string, sample []byte) string {
	if existing != "" {
		return existing
	}
	if ext := filepath.Ext(name); ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			return m
		}
	}
	if ext := filepath.Ext(path); ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			return m
		}
	}
	if len(sample) > 0 {
		return matrix.SniffMIME(sample)
	}
	return "application/octet-stream"
}

func extForMIME(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0])) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// enqueueDroppedURIs converts platform file: URLs (from drag-and-drop or
// clipboard paste) into core.Files and starts uploading them into target.
func (a *App) enqueueDroppedURIs(cx *core.Scope, target composerTarget, uris []string) {
	if target.Room == "" || len(uris) == 0 {
		return
	}
	var files []core.File
	var skipped int
	for _, raw := range uris {
		f, err := core.FileFromURL(raw)
		if err != nil || f.Path == "" {
			skipped++
			continue
		}
		if f.Name == "" {
			f.Name = filepath.Base(f.Path)
		}
		f.MIME = inferFileMIME(f.Name, f.Path, f.MIME, nil)
		files = append(files, f)
	}
	if len(files) == 0 {
		if skipped > 0 {
			a.showToast(locales.UploadDropFailed(cx))
		}
		return
	}
	a.enqueueUploads(cx, target, files)
}

// enqueuePastedFiles writes clipboard file/image bytes to temporary files and
// enqueues them for upload into target.
func (a *App) enqueuePastedFiles(cx *core.Scope, target composerTarget, pasted []core.PastedFile) {
	if target.Room == "" || len(pasted) == 0 {
		return
	}
	var files []core.File
	for idx, pf := range pasted {
		if len(pf.Data) == 0 {
			continue
		}
		mimeType := inferFileMIME(pf.Name, "", pf.MIME, pf.Data)
		ext := filepath.Ext(pf.Name)
		if ext == "" {
			ext = extForMIME(mimeType)
		}
		name := strings.TrimSpace(pf.Name)
		if name == "" {
			base := "pasted-file"
			if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
				base = "pasted-image"
			}
			if idx > 0 {
				name = fmt.Sprintf("%s-%d%s", base, idx+1, ext)
			} else {
				name = base + ext
			}
		}
		tmp, err := os.CreateTemp("", "crychic-paste-*"+ext)
		if err != nil {
			continue
		}
		tmpPath := tmp.Name()
		if _, err := tmp.Write(pf.Data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			continue
		}
		_ = tmp.Close()
		files = append(files, core.File{
			Path:      tmpPath,
			Name:      name,
			MIME:      mimeType,
			Size:      int64(len(pf.Data)),
			Temporary: true,
		})
	}
	if len(files) > 0 {
		a.enqueueUploads(cx, target, files)
	}
}

func (a *App) handleComposerPaste(cx *core.Scope, cs *composerState, pe core.PasteEvent) {
	target := a.composerTargetOf(cs)
	if target.Room == "" {
		return
	}
	if len(pe.URIs) > 0 {
		a.enqueueDroppedURIs(cx, target, pe.URIs)
	}
	if len(pe.Files) > 0 {
		a.enqueuePastedFiles(cx, target, pe.Files)
	}
}

func (a *App) pasteClipboardMediaIfPresent(cx *core.Scope, cs *composerState) {
	target := a.composerTargetOf(cs)
	if target.Room == "" {
		return
	}
	cx.ReadClipboardFiles(func(uris []string) {
		if len(uris) > 0 {
			a.enqueueDroppedURIs(cx, target, uris)
			return
		}
		cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
			if err != nil || !ok || len(img.PNG) == 0 {
				return
			}
			a.enqueuePastedFiles(cx, target, []core.PastedFile{{
				Name: "pasted-image.png",
				MIME: "image/png",
				Data: img.PNG,
			}})
		})
	})
}

func (a *App) enqueueUploads(cx *core.Scope, target composerTarget, files []core.File) {
	var ids []int
	a.ulMu.Lock()
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		name := f.Name
		if name == "" {
			name = filepath.Base(f.Path)
		}
		size := f.Size
		if size <= 0 {
			if st, err := os.Stat(f.Path); err == nil {
				size = st.Size()
			}
		}
		a.ulNextID++
		entry := &pendingUpload{
			ID:        a.ulNextID,
			RoomID:    target.Room,
			Thread:    target.Thread,
			Path:      f.Path,
			Filename:  name,
			MIME:      f.MIME,
			Size:      size,
			Temporary: f.Temporary,
			IsImage:   strings.HasPrefix(strings.ToLower(f.MIME), "image/"),
			Status:    uploadActive,
			Total:     size,
		}
		a.uploads = append(a.uploads, entry)
		ids = append(ids, entry.ID)
	}
	a.ulMu.Unlock()

	if len(ids) == 0 {
		return
	}
	a.bumpUploadRev(cx)
	for _, id := range ids {
		a.startUpload(cx, id)
	}
}

func (a *App) startUpload(cx *core.Scope, uploadID int) {
	if a.matrix == nil {
		return
	}

	var (
		roomID    id.RoomID
		filePath  string
		filename  string
		mimeHint  string
		needThumb bool
	)

	ctx, cancel := context.WithCancel(context.Background())

	a.ulMu.Lock()
	var found bool
	for _, u := range a.uploads {
		if u.ID == uploadID {
			if u.cancel != nil {
				u.cancel()
			}
			u.cancel = cancel
			u.Status = uploadActive
			u.Sent = 0
			u.Err = nil
			u.Uploaded = nil
			roomID = u.RoomID
			filePath = u.Path
			filename = u.Filename
			mimeHint = u.MIME
			needThumb = u.Thumb == nil
			found = true
			break
		}
	}
	a.ulMu.Unlock()

	if !found {
		cancel()
		return
	}
	a.bumpUploadRev(cx)

	go func() {
		defer cancel()

		// Decode a lightweight preview thumbnail for image files right away.
		if needThumb {
			if thumb := a.localThumbnail(filePath); thumb != nil {
				a.ulMu.Lock()
				for _, u := range a.uploads {
					if u.ID == uploadID {
						u.Thumb = thumb
						u.IsImage = true
						break
					}
				}
				a.ulMu.Unlock()
				a.bumpUploadRev(cx)
			}
		}

		uploaded, err := a.matrix.UploadMedia(ctx, roomID, filePath, filename, mimeHint, func(sent, total int64) {
			a.ulMu.Lock()
			for _, u := range a.uploads {
				if u.ID == uploadID {
					u.Sent = sent
					if total > 0 {
						u.Total = total
					}
					break
				}
			}
			a.ulMu.Unlock()
			a.bumpUploadRev(cx)
		})

		if ctx.Err() == context.Canceled {
			return
		}

		a.ulMu.Lock()
		for _, u := range a.uploads {
			if u.ID == uploadID {
				u.cancel = nil
				if err != nil {
					u.Status = uploadFailed
					u.Err = err
				} else {
					u.Status = uploadDone
					u.Uploaded = uploaded
					if u.Total > 0 {
						u.Sent = u.Total
					}
				}
				break
			}
		}
		a.ulMu.Unlock()
		a.bumpUploadRev(cx)
	}()
}

func (a *App) removeUpload(cx *core.Scope, uploadID int) {
	var tempPath string
	a.ulMu.Lock()
	for i, u := range a.uploads {
		if u.ID == uploadID {
			if u.cancel != nil {
				u.cancel()
			}
			if u.Temporary && u.Path != "" {
				tempPath = u.Path
			}
			a.uploads = append(a.uploads[:i], a.uploads[i+1:]...)
			break
		}
	}
	a.ulMu.Unlock()
	if tempPath != "" {
		_ = os.Remove(tempPath)
	}
	a.bumpUploadRev(cx)
}

// replaceUploadWithEditedImage writes edited as a PNG to a temporary file,
// updates the pending composer upload in place (including its thumbnail), and
// re-uploads it so the edited version is what gets sent.
func (a *App) replaceUploadWithEditedImage(cx *core.Scope, uploadID int, edited *image.RGBA) (string, error) {
	if uploadID <= 0 || edited == nil {
		return "", fmt.Errorf("invalid image")
	}
	pngBytes, err := encodeRGBAPNG(edited)
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp("", "crychic-edited-*.png")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(pngBytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	thumb := a.localThumbnail(tmpPath)

	var oldTempPath string
	var found bool
	a.ulMu.Lock()
	for _, u := range a.uploads {
		if u.ID == uploadID {
			if u.cancel != nil {
				u.cancel()
				u.cancel = nil
			}
			if u.Temporary && u.Path != "" {
				oldTempPath = u.Path
			}
			u.Path = tmpPath
			u.Temporary = true
			u.MIME = "image/png"
			u.IsImage = true
			u.Size = int64(len(pngBytes))
			u.Total = u.Size
			u.Sent = 0
			u.Uploaded = nil
			u.Err = nil
			u.Status = uploadActive
			if thumb != nil {
				u.Thumb = thumb
			}
			if ext := strings.ToLower(filepath.Ext(u.Filename)); ext != ".png" {
				base := strings.TrimSuffix(u.Filename, filepath.Ext(u.Filename))
				if base == "" {
					base = "edited-image"
				}
				u.Filename = base + ".png"
			}
			found = true
			break
		}
	}
	a.ulMu.Unlock()

	if !found {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("upload not found")
	}
	if oldTempPath != "" {
		_ = os.Remove(oldTempPath)
	}
	a.bumpUploadRev(cx)
	a.startUpload(cx, uploadID)
	return tmpPath, nil
}

func (a *App) roomUploadIDs(target composerTarget) []int {
	if a.ulRev != nil {
		_ = a.ulRev.Get()
	}
	if target.Room == "" {
		return nil
	}
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	var ids []int
	for _, u := range a.uploads {
		if u.target() == target {
			ids = append(ids, u.ID)
		}
	}
	return ids
}

func (a *App) getUploadSnapshot(uploadID int) (pendingUpload, bool) {
	if a.ulRev != nil {
		_ = a.ulRev.Get()
	}
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	for _, u := range a.uploads {
		if u.ID == uploadID {
			cp := *u
			cp.cancel = nil
			return cp, true
		}
	}
	return pendingUpload{}, false
}

// roomUploadReadiness summarizes pending uploads for target.
func (a *App) roomUploadReadiness(target composerTarget) (total, active, failed int) {
	if a.ulRev != nil {
		_ = a.ulRev.Get()
	}
	if target.Room == "" {
		return 0, 0, 0
	}
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	for _, u := range a.uploads {
		if u.target() != target {
			continue
		}
		total++
		switch u.Status {
		case uploadActive:
			active++
		case uploadFailed:
			failed++
		}
	}
	return total, active, failed
}

// takeRoomReadyUploads removes and returns all completed uploads for target.
func (a *App) takeRoomReadyUploads(cx *core.Scope, target composerTarget) []*matrix.UploadedMedia {
	var ready []*matrix.UploadedMedia
	var tempPaths []string

	a.ulMu.Lock()
	kept := a.uploads[:0]
	for _, u := range a.uploads {
		if u.target() == target && u.Status == uploadDone && u.Uploaded != nil {
			ready = append(ready, u.Uploaded)
			if u.Temporary && u.Path != "" {
				tempPaths = append(tempPaths, u.Path)
			}
			continue
		}
		kept = append(kept, u)
	}
	a.uploads = kept
	a.ulMu.Unlock()

	for _, p := range tempPaths {
		_ = os.Remove(p)
	}
	if len(ready) > 0 {
		a.bumpUploadRev(cx)
	}
	return ready
}

// composerUploadsTray renders the upward-expanding upload area inside the
// message composer card when the current room has pending/active uploads.
func (a *App) composerUploadsTray(cx *core.Scope, cs *composerState) core.Node {
	idsMemo := core.NewMemoFunc(cx, func() []int {
		return a.roomUploadIDs(a.composerTargetOf(cs))
	}, slices.Equal[[]int])

	return core.Show{
		When: func() bool { return len(idsMemo.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					FlexShrink: core.NoShrink,
					Padding:    core.Edges{Left: 10, Top: 8, Right: 10},
					Gap:        8,
				},
				Children: []core.Node{
					core.Scroll{
						Style: core.Style{
							FlexShrink: core.NoShrink,
							MaxHeight:  core.Pt(148),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction: core.Row,
									Wrap:      core.Wrap,
									Gap:       8,
								},
								Children: []core.Node{
									core.Each(idsMemo.Get, func(uid int) int { return uid }, func(cx *core.Scope, item func() int, _ func() int) core.Node {
										return a.uploadChip(cx, item)
									}),
								},
							},
						},
					},
					// Subtle hairline separator between uploads tray and text input
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Height:     core.Pt(1),
								Background: a.palette().Hairline,
							}
						},
					},
				},
			}
		},
	}
}

func (a *App) uploadChip(cx *core.Scope, idAt func() int) core.Node {
	snap := func() pendingUpload {
		u, _ := a.getUploadSnapshot(idAt())
		return u
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			u := snap()
			bc := p.CardBorder
			if u.Status == uploadFailed {
				bc = p.Red
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          8,
				MinWidth:     core.Pt(172),
				MaxWidth:     core.Pt(250),
				Padding:      core.Edges{Left: 6, Top: 5, Right: 6, Bottom: 5},
				CornerRadius: 9,
				Background:   p.SidebarBG,
				BorderWidth:  1,
				BorderColor:  bc,
			}
		},
		Children: []core.Node{
			// Clickable preview trigger (opens image lightbox & editor for local images)
			core.View{
				LabelFunc: func() string {
					u := snap()
					if u.IsImage {
						return locales.UploadPreviewFile(cx, u.Filename)
					}
					return u.Filename
				},
				Tooltip: a.tooltipFunc(func() string {
					if snap().IsImage {
						return locales.UploadPreviewEditImage(cx)
					}
					return ""
				}),
				OnPress: func(core.PressEvent) {
					if u := snap(); u.IsImage && u.Path != "" {
						a.lightbox.Set(lightboxTargetFromUpload(u))
					}
				},
				StyleFunc: func() core.Style {
					st := core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        8,
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
					}
					if snap().IsImage {
						st.Cursor = core.CursorPointer
					}
					return st
				},
				Children: []core.Node{
					// Leading 36x36 preview thumbnail or progress/status icon
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(36),
								Height:         core.Pt(36),
								FlexShrink:     core.NoShrink,
								CornerRadius:   7,
								Overflow:       core.Hidden,
								Background:     a.palette().HoverBG,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							a.pictureView(func() *matrix.MediaImage { return snap().Thumb }, mediaViewSpec{
								Fit: core.Cover,
								Style: core.Style{
									Position: core.Absolute,
									Top:      core.Pt(0),
									Left:     core.Pt(0),
									Right:    core.Pt(0),
									Bottom:   core.Pt(0),
								},
								Backdrop: func() bool { return true },
							}, nil),
							core.Show{
								When: func() bool { return snap().Status == uploadActive },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											bg := core.Transparent
											if snap().Thumb != nil {
												bg = core.RGBA(0x000000, 0.48)
											}
											return core.Style{
												Position:       core.Absolute,
												Top:            core.Pt(0),
												Left:           core.Pt(0),
												Right:          core.Pt(0),
												Bottom:         core.Pt(0),
												Background:     bg,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											}
										},
										Children: []core.Node{
											nsui.ProgressRing{
												Value: func() float32 {
													u := snap()
													if u.Total > 0 {
														pct := float32(u.Sent) * 100 / float32(u.Total)
														if pct > 100 {
															return 100
														}
														return pct
													}
													return 0
												},
												Indeterminate: func() bool {
													u := snap()
													return u.Total <= 0 || u.Sent <= 0
												},
												Size:      20,
												LineWidth: 2.3,
												Tint: func() core.Color {
													if snap().Thumb != nil {
														return core.RGB(0xffffff)
													}
													return a.palette().Blue
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return snap().Thumb == nil || snap().Status == uploadFailed },
										Then: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVGFunc: func() *core.SVG {
													u := snap()
													if u.Status == uploadFailed {
														return lucide.CircleAlert()
													}
													mime := strings.ToLower(u.MIME)
													switch {
													case u.IsImage || strings.HasPrefix(mime, "image/"):
														return lucide.Image()
													case strings.HasPrefix(mime, "video/"):
														return lucide.Film()
													case strings.HasPrefix(mime, "audio/"):
														return lucide.Music()
													default:
														return lucide.FileText()
													}
												},
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Subtext1
													if snap().Status == uploadFailed {
														c = p.Red
													}
													return core.Style{FontSize: 16, Color: c}
												},
											}
										},
									}
								},
							},
						},
					},
					// Filename + live progress / status
					core.View{
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Gap:        1,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return snap().Filename },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   12.5,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									u := snap()
									switch u.Status {
									case uploadActive:
										if u.Total > 0 && u.Sent > 0 {
											pct := int(float64(u.Sent) * 100 / float64(u.Total))
											if pct > 100 {
												pct = 100
											}
											return locales.UploadUploadingPct(cx, strconv.Itoa(pct))
										}
										return locales.UploadUploading(cx)
									case uploadFailed:
										var tooLarge *matrix.UploadTooLargeError
										if errors.As(u.Err, &tooLarge) {
											return locales.UploadTooLarge(cx, formatByteSize(tooLarge.Limit))
										}
										return locales.UploadFailed(cx)
									default:
										if u.Size > 0 {
											return locales.UploadReadyWithSize(cx, formatByteSize(u.Size))
										}
										return locales.UploadReady(cx)
									}
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext0
									switch snap().Status {
									case uploadActive:
										c = p.Blue
									case uploadFailed:
										c = p.Red
									}
									return core.Style{
										FontSize: 11,
										Color:    c,
									}
								},
							},
						},
					},
				},
			},
			// Retry button (only when failed)
			core.Show{
				When: func() bool {
					u := snap()
					var tooLarge *matrix.UploadTooLargeError
					return u.Status == uploadFailed && !errors.As(u.Err, &tooLarge)
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.UploadRetry(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.UploadRetry(cx) }),
						OnPress:   func(core.PressEvent) { a.startUpload(cx, idAt()) },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(24),
								Height:         core.Pt(24),
								FlexShrink:     core.NoShrink,
								CornerRadius:   6,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.RotateCw(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.palette().Blue}
								},
							},
						},
					}
				},
			},
			// Cancel / Remove button
			core.View{
				LabelFunc: func() string { return locales.UploadRemove(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.UploadRemove(cx) }),
				OnPress:   func(core.PressEvent) { a.removeUpload(cx, idAt()) },
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(24),
						Height:         core.Pt(24),
						FlexShrink:     core.NoShrink,
						CornerRadius:   6,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Hover:          &core.Style{Background: a.palette().HoverBG},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.X(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
				},
			},
		},
	}
}

func lightboxTargetFromUpload(u pendingUpload) *lightboxTarget {
	if u.Path == "" {
		return nil
	}
	return &lightboxTarget{
		RoomID:    u.RoomID,
		UploadID:  u.ID,
		LocalPath: u.Path,
		Caption:   u.Filename,
		Filename:  u.Filename,
		MIME:      u.MIME,
		Size:      u.Size,
	}
}
