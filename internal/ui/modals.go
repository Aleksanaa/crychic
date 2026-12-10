// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// joinVia holds the servers from the link that pre-filled the Join Room
// dialog. They apply only while the address is left unchanged.
type joinVia struct {
	target  string
	servers []string
}

// joinRoomDialog is the manual "Join room" address dialog.
// NOTE: Subject to removal; a unified search will replace this dialog.
func (a *App) openJoinRoom(target string, via []string) {
	target = strings.TrimSpace(target)
	a.joinVia = joinVia{target: target, servers: via}
	if a.joinTarget != nil {
		a.joinTarget.Set(target)
	}
	if a.joinOpen != nil {
		a.joinOpen.Set(true)
	}
}

func (a *App) joinRoomDialog(cx *core.Scope) core.Node {
	alias := a.joinTarget
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	submit := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		target := alias.Get()
		if target == "" {
			return
		}
		var via []string
		if a.joinVia.target == target {
			via = a.joinVia.servers
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			rid, err := a.matrix.JoinRoom(context.Background(), target, via)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				alias.Set("")
				a.joinOpen.Set(false)
				a.navigateRoom(rid)
				a.showToast(locales.ModalJoinedTarget(cx, target))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.joinOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.joinOpen.Set(open)
		},
		TitleFunc: func() string { return locales.RoomJoin(cx) },
		Width:     420,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 12},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModalJoinDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModalJoinAddressLabel(cx) }, func() string { return "#nixos:nixos.org" }, alias, false, submit),
					),
					core.Show{
						When: func() bool { return errText.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: errText.Get,
								StyleFunc:   func() core.Style { return core.Style{Color: a.palette().Red, FontSize: 12.5} },
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, func() { a.joinOpen.Set(false) }),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.ModalJoining(cx)
				}
				return locales.ModalJoinButton(cx)
			}, adwButtonSuggested, submit),
		},
	})
}

func (a *App) searchDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "search" && !a.isWide() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "search" {
				a.rightPopup.Set("")
			}
		},
		TitleFunc: func() string { return locales.ModalSearchTitle(cx) },
		Width:     460,
		Height:    460,
		Body:      a.searchPaneBody(cx),
	})
}

// searchPaneBody renders the shared message search UI used in both the right
// sidebar (wide windows) and the search popup (narrow windows).
func (a *App) searchPaneBody(cx *core.Scope) []core.Node {
	mode := core.NewSignal(cx, "local") // "local", "server", "mentions"
	query := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	hits := core.NewSignal[*[]state.SearchHit](cx, nil)
	getHits := func() []state.SearchHit {
		if ptr := hits.Get(); ptr != nil {
			return *ptr
		}
		return nil
	}

	loadMentions := func() {
		if a.matrix == nil {
			return
		}
		busy.Set(true)
		go func() {
			res, err := a.matrix.GetRecentMentions(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					a.showToast(locales.ModalMentionsLoadFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hits.Set(&res)
			})
		}()
	}

	runSearch := func() {
		if mode.Get() == "mentions" {
			loadMentions()
			return
		}
		q := strings.TrimSpace(query.Get())
		if a.matrix == nil || q == "" {
			hits.Set(nil)
			return
		}
		m := mode.Get()
		busy.Set(true)
		go func() {
			var res []state.SearchHit
			var err error
			if m == "server" {
				res, err = a.matrix.SearchServer(context.Background(), q, "")
			} else {
				res, err = a.matrix.SearchLocal(context.Background(), q, "")
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					a.showToast(locales.ModalSearchFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hits.Set(&res)
			})
		}()
	}

	modeTab := func(key string, label func() string) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) {
				if mode.Get() == key {
					return
				}
				mode.Set(key)
				hits.Set(nil)
				if key == "mentions" {
					loadMentions()
				} else if strings.TrimSpace(query.Get()) != "" {
					runSearch()
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				selected := mode.Get() == key
				var bg core.Color
				if selected {
					bg = p.ActiveBG
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(28),
					CornerRadius:   7,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						p := a.palette()
						selected := mode.Get() == key
						c := p.Subtext0
						w := core.FontWeightMedium
						if selected {
							c = p.Text
							w = core.FontWeightBold
						}
						return core.Style{FontSize: 12.5, FontWeight: w, Color: c}
					},
				},
			},
		}
	}

	return []core.Node{
		// Mode switcher: Local | Server | Mentions
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					Gap:         4,
					Padding:     core.Edges{Left: 12, Right: 12, Top: 10, Bottom: 8},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: a.palette().Hairline,
				}
			},
			Children: []core.Node{
				modeTab("local", func() string { return locales.ModalSearchTabLocal(cx) }),
				modeTab("server", func() string { return locales.ModalSearchTabServer(cx) }),
				modeTab("mentions", func() string { return locales.ModalSearchTabMentions(cx) }),
			},
		},
		core.Show{
			When: func() bool { return mode.Get() != "mentions" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						FlexShrink: core.NoShrink,
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        8,
						Padding:    core.Edges{Left: 12, Top: 10, Right: 12, Bottom: 8},
					},
					Children: []core.Node{
						core.Func(func(*core.Scope) core.Node {
							searchInputRef := new(core.Ref)
							return core.View{
								NoFocus: true,
								OnPress: func(core.PressEvent) { searchInputRef.Focus() },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										FlexGrow:     1,
										Height:       core.Pt(34),
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          7,
										Padding:      edgesXY(10, 0),
										CornerRadius: 8,
										Background:   p.EntryBG,
										BorderWidth:  1,
										BorderColor:  p.Hairline,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Search(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 14, Color: a.palette().Overlay0}
										},
									},
									core.Input{
										Ref:             searchInputRef,
										Value:           query.Get,
										PlaceholderFunc: func() string { return locales.ModalSearchPlaceholder(cx) },
										OnChange:        func(s string) { query.Set(s) },
										OnSubmit:        func(string) { runSearch() },
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow: 1,
												FontSize: 13.5,
												Color:    a.palette().Text,
											}
										},
									},
								},
							}
						}),
						a.adwCompactButton(cx, func() string {
							if busy.Get() {
								return "..."
							}
							return locales.ModalSearchButton(cx)
						}, adwButtonSuggested, runSearch),
					},
				}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						FlexShrink:     core.NoShrink,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 14, Top: 10, Right: 12, Bottom: 6},
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.ModalRecentMentions(cx) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, FontWeight: core.FontWeightBold, Color: a.palette().Subtext0}
							},
						},
						a.adwCompactButton(cx, func() string {
							if busy.Get() {
								return locales.ModalLoading(cx)
							}
							return locales.ModalRefresh(cx)
						}, adwButtonFlat, loadMentions),
					},
				}
			},
		},
		core.Scroll{
			Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Padding: core.Edges{Left: 12, Top: 4, Right: 12, Bottom: 12}, Gap: 6},
					Children: []core.Node{
						core.Show{
							When: func() bool {
								return !busy.Get() && len(getHits()) == 0 && (mode.Get() == "mentions" || strings.TrimSpace(query.Get()) != "")
							},
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string {
												if mode.Get() == "mentions" {
													return locales.ModalNoMentions(cx)
												}
												return locales.ModalNoMatchingMessages(cx)
											},
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, Color: a.palette().Subtext0}
											},
										},
									},
								}
							},
						},
						core.Each(getHits, func(h state.SearchHit) string { return string(h.EventID) }, func(cx *core.Scope, item func() state.SearchHit, _ func() int) core.Node {
							return core.View{
								OnPress: func(core.PressEvent) {
									h := item()
									a.navigateRoom(h.RoomID)
									if h.EventID != "" {
										a.jumpToMessage(h.RoomID, h.EventID)
									}
									if a.rightPopup != nil && a.rightPopup.Get() != "" {
										a.rightPopup.Set("")
									}
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Padding:      edgesXY(12, 9),
										CornerRadius: 10,
										Background:   p.CardBG,
										BorderWidth:  1,
										BorderColor:  p.Hairline,
										Gap:          3,
										Hover:        &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													h := item()
													return fmt.Sprintf("%s · %s", h.RoomName, h.SenderName)
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow:   1,
														MinWidth:   core.Pt(0),
														FontSize:   12,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().Blue,
													}
												},
											},
											core.Text{
												ContentFunc: func() string {
													ts := item().Timestamp
													if ts.IsZero() {
														return ""
													}
													return locales.DateMonthDay(cx, ts.Local())
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.NoShrink,
														FontSize:   11,
														Color:      a.palette().Overlay1,
													}
												},
											},
										},
									},
									core.Text{
										ContentFunc: func() string { return item().Body },
										MaxLines:    2,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13, Color: a.palette().Text}
										},
									},
								},
							}
						}),
					},
				},
			},
		},
	}
}

// lightboxPixels are a decoded lightbox picture with the image they show,
// keyed by its MXC URI or local path: pixels, or an SVG document.
type lightboxPixels struct {
	key    string
	img    *image.RGBA
	vector *core.SVG
}

// lightboxPicture turns mi into what the lightbox shows, parsing an SVG.
// It blocks, so callers run it off the UI thread.
func (a *App) lightboxPicture(key string, mi *matrix.MediaImage) lightboxPixels {
	if mi.SVG != nil {
		return lightboxPixels{key: key, vector: a.vectors.parse(mi)}
	}
	return lightboxPixels{key: key, img: mi.RGBA}
}

func (a *App) imageLightboxDialog(cx *core.Scope) core.Node {
	const lightboxMaxEdge = 1600
	isVideo := func() bool {
		t := a.lightbox.Get()
		return t != nil && t.IsVideo
	}
	showOriginal := core.NewSignal(cx, false)
	zoomScale := core.NewSignal[float32](cx, 1.0)
	panX := core.NewSignal[core.Points](cx, 0)
	panY := core.NewSignal[core.Points](cx, 0)
	stageSize := core.NewSignal(cx, core.Size{Width: 840, Height: 520})
	stageRef := &core.Ref{}
	onStageLayout := func(b core.Bounds) {
		if b.Size.Width > 0 && b.Size.Height > 0 {
			cur := stageSize.Get()
			if cur.Width != b.Size.Width || cur.Height != b.Size.Height {
				stageSize.Set(b.Size)
			}
		}
	}

	animScale := core.NewAnimatedValue(cx, 1.0)
	animPanX := core.NewAnimatedValue(cx, 0)
	animPanY := core.NewAnimatedValue(cx, 0)

	// Image editor state (crop, draw with colors, rotate 90°, undo)
	editing := core.NewSignal(cx, false)
	activeTool := core.NewSignal(cx, editorToolDraw)
	colorIdx := core.NewSignal(cx, 0)
	brushIdx := core.NewSignal(cx, 1) // 0=small, 1=medium, 2=large
	editVer := core.NewSignal[uint64](cx, 100)
	undoCount := core.NewSignal(cx, 0)
	cropActive := core.NewSignal(cx, false)
	cropRectStage := core.NewSignal(cx, core.Bounds{})

	var (
		panStartX       core.Points
		panStartY       core.Points
		pinchStartScale float32 = 1.0
		pinchStartX     core.Points
		pinchStartY     core.Points
		editImg         *image.RGBA
		undoStack       []*image.RGBA
		drawPrevX       int
		drawPrevY       int
		drawHasPrev     bool
		cropAnchor      core.Point
	)

	resetEditor := func() {
		editing.Set(false)
		activeTool.Set(editorToolDraw)
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editImg = nil
		undoStack = nil
		undoCount.Set(0)
		drawHasPrev = false
	}

	localRes := core.NewResource(
		cx,
		func() (string, bool) {
			t := a.lightbox.Get()
			if t == nil || t.LocalPath == "" {
				return "", false
			}
			return t.LocalPath, true
		},
		func(_ context.Context, path string, _ core.ResourceInfo) (lightboxPixels, error) {
			mi, err := matrix.DecodeLocalMedia(path, 0)
			if err != nil {
				return lightboxPixels{}, err
			}
			return a.lightboxPicture(path, mi), nil
		},
	)

	lightboxRef := func(use matrix.MediaUse, size int) (matrix.MediaRef, bool) {
		t := a.lightbox.Get()
		if t == nil || t.IsVideo || t.LocalPath != "" || t.MXC == "" || a.matrix == nil {
			return matrix.MediaRef{}, false
		}
		return matrix.MediaRef{MXC: t.MXC, File: t.EncFile, MIME: t.MIME, Use: use, Size: size}, true
	}
	fetchPixels := func(ctx context.Context, ref matrix.MediaRef, _ core.ResourceInfo) (lightboxPixels, error) {
		mi, err := a.matrix.Media().Fetch(ctx, ref)
		if err != nil || mi == nil {
			return lightboxPixels{}, err
		}
		return a.lightboxPicture(string(ref.MXC), mi), nil
	}
	previewRes := core.NewResource(cx, func() (matrix.MediaRef, bool) {
		return lightboxRef(matrix.MediaPreview, lightboxMaxEdge)
	}, fetchPixels)
	origRes := core.NewResource(cx, func() (matrix.MediaRef, bool) {
		if !showOriginal.Get() {
			return matrix.MediaRef{}, false
		}
		return lightboxRef(matrix.MediaOriginal, 0)
	}, fetchPixels)
	// A resource keeps its last value after its source goes away, and these
	// pixels are kept nowhere else: drop them once the lightbox closes.
	cx.Effect(func() {
		if a.lightbox.Get() == nil {
			previewRes.Mutate(lightboxPixels{})
			origRes.Mutate(lightboxPixels{})
		}
	})

	basePixels := func() (*image.RGBA, uint64) {
		t := a.lightbox.Get()
		if t == nil || t.IsVideo {
			return nil, 0
		}
		if t.LocalPath != "" {
			if p, ok := localRes.Get(); ok && p.key == t.LocalPath && p.img != nil {
				return p.img, 3
			}
			if t.UploadID > 0 {
				if u, ok := a.getUploadSnapshot(t.UploadID); ok && u.Thumb != nil && u.Thumb.RGBA != nil {
					return u.Thumb.RGBA, 1
				}
			}
			return nil, 0
		}
		if t.MXC == "" || a.matrix == nil {
			return nil, 0
		}
		if showOriginal.Get() {
			if p, ok := origRes.Get(); ok && p.key == string(t.MXC) && p.img != nil {
				return p.img, 2
			}
		}
		// The previous image's pixels stay in the resource while the next loads.
		if p, ok := previewRes.Get(); ok && p.key == string(t.MXC) && p.img != nil {
			return p.img, 1
		}
		// Fallback to already-decoded inline preview while high-res loads.
		if mi := a.matrix.Media().Peek(t.Thumb); mi != nil && mi.RGBA != nil {
			return mi.RGBA, 1
		}
		return nil, 0
	}

	// currentVector is the SVG document the lightbox shows, drawn as
	// vectors so it stays sharp at every zoom; nil for other pictures.
	currentVector := func() *core.SVG {
		t := a.lightbox.Get()
		if t == nil {
			return nil
		}
		if t.LocalPath != "" {
			if p, ok := localRes.Get(); ok && p.key == t.LocalPath {
				return p.vector
			}
			return nil
		}
		if p, ok := previewRes.Get(); ok && p.key == string(t.MXC) && p.vector != nil {
			return p.vector
		}
		if a.matrix == nil {
			return nil
		}
		if mi := a.matrix.Media().Peek(t.Thumb); mi != nil && mi.SVG != nil {
			doc, _ := a.vectors.peek(mi)
			return doc
		}
		return nil
	}

	// pictureErr is why the picture cannot show, once its loads end.
	pictureErr := func() error {
		t := a.lightbox.Get()
		switch {
		case t == nil || t.IsVideo:
			return nil
		case t.LocalPath != "":
			if localRes.Loading() {
				return nil
			}
			return localRes.Err()
		case showOriginal.Get() && !origRes.Loading() && origRes.Err() != nil:
			return origRes.Err()
		case previewRes.Loading():
			return nil
		}
		return previewRes.Err()
	}

	currentPixels := func() (*image.RGBA, uint64) {
		if editing.Get() && editImg != nil {
			return editImg, editVer.Get()
		}
		return basePixels()
	}

	pushUndo := func() {
		if editImg == nil {
			return
		}
		const maxUndo = 20
		if len(undoStack) >= maxUndo {
			undoStack = undoStack[1:]
		}
		undoStack = append(undoStack, cloneRGBA(editImg))
		undoCount.Set(len(undoStack))
	}

	doUndo := func() {
		if len(undoStack) == 0 {
			return
		}
		editImg = undoStack[len(undoStack)-1]
		undoStack = undoStack[:len(undoStack)-1]
		undoCount.Set(len(undoStack))
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	doRotate := func(cw bool) {
		if editImg == nil {
			return
		}
		pushUndo()
		if cw {
			editImg = rotateRGBA90CW(editImg)
		} else {
			editImg = rotateRGBA90CCW(editImg)
		}
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	doApplyCrop := func() {
		if editImg == nil || !cropActive.Get() {
			return
		}
		cr := cropRectStage.Get()
		sz := stageSize.Get()
		b := editImg.Bounds()
		rx, ry, rw, rh := fitImageRect(float32(sz.Width), float32(sz.Height), b.Dx(), b.Dy(), 12)
		if rw <= 0 || rh <= 0 {
			return
		}
		x0, y0 := stagePointToImagePixel(float32(cr.Origin.X), float32(cr.Origin.Y), rx, ry, rw, rh, b.Dx(), b.Dy())
		x1, y1 := stagePointToImagePixel(float32(cr.Origin.X+cr.Size.Width), float32(cr.Origin.Y+cr.Size.Height), rx, ry, rw, rh, b.Dx(), b.Dy())
		rect := image.Rect(x0, y0, x1, y1).Canon()
		if rect.Dx() < 4 || rect.Dy() < 4 {
			cropActive.Set(false)
			cropRectStage.Set(core.Bounds{})
			return
		}
		pushUndo()
		editImg = cropRGBA(editImg, rect)
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	brushRadiusForImage := func(img *image.RGBA) int {
		if img == nil {
			return 4
		}
		edge := max(img.Bounds().Dx(), img.Bounds().Dy())
		scale := float64(edge) / 800.0
		if scale < 0.6 {
			scale = 0.6
		}
		baseR := []float64{3.0, 7.0, 14.0}[brushIdx.Get()]
		r := int(math.Round(baseR * scale))
		if r < 2 {
			r = 2
		}
		return r
	}

	saveEditedImage := func() {
		if editImg == nil {
			resetEditor()
			return
		}
		t := a.lightbox.Get()
		if t == nil {
			resetEditor()
			return
		}
		if t.UploadID > 0 {
			newPath, err := a.replaceUploadWithEditedImage(cx, t.UploadID, editImg)
			if err != nil {
				a.showToast(locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			next := *t
			next.LocalPath = newPath
			resetEditor()
			a.lightbox.Set(&next)
			a.showToast(locales.ModalUpdatedImage(cx))
			return
		}
		pngBytes, err := encodeRGBAPNG(editImg)
		if err != nil {
			a.showToast(locales.ModalEncodeImageFailed(cx))
			return
		}
		rid := t.RoomID
		if rid == "" {
			rid = a.selectedRoom.Get()
		}
		name := t.Filename
		if name == "" {
			name = "edited-image.png"
		} else if ext := filepath.Ext(name); strings.ToLower(ext) != ".png" {
			name = strings.TrimSuffix(name, ext) + ".png"
		}
		resetEditor()
		a.lightbox.Set(nil)
		if rid != "" {
			a.enqueuePastedFiles(cx, rid, []core.PastedFile{{
				Name: name,
				MIME: "image/png",
				Data: pngBytes,
			}})
			a.showToast(locales.ModalAddedEditedImage(cx))
		}
	}

	dlState := func() (downloadItem, bool) {
		t := a.lightbox.Get()
		if t == nil || t.MXC == "" {
			return downloadItem{}, false
		}
		return a.downloadForMXC(t.MXC)
	}

	copyingImage := core.NewSignal(cx, false)

	copyImage := func() {
		t := a.lightbox.Get()
		if t == nil || copyingImage.GetUntracked() {
			return
		}
		if t.LocalPath == "" && t.MXC == "" {
			return
		}
		a.copyImageToClipboard(
			cx,
			t.LocalPath,
			t.MXC,
			t.EncFile,
			t.MIME,
			func() { copyingImage.Set(true) },
			func() { copyingImage.Set(false) },
		)
	}

	saveOrOpen := func() {
		t := a.lightbox.Get()
		if t == nil {
			return
		}
		name := t.Filename
		if name == "" {
			name = t.Caption
		}
		if name == "" && t.IsVideo {
			name = "video"
		} else if name == "" {
			name = "image.png"
		}
		if t.MXC == "" {
			if t.LocalPath == "" {
				return
			}
			localPath := t.LocalPath
			go func() {
				data, err := os.ReadFile(localPath)
				if err != nil {
					cx.Post(func() {
						a.showToast(locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					})
					return
				}
				cx.Post(func() {
					cx.SaveFile(core.SaveOptions{Name: name, Data: data}, func(saved bool, path string, err error) {
						if err != nil {
							a.showToast(locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
						} else if saved {
							a.showToast(locales.DlSavedToast(cx, filepath.Base(path)))
						}
					})
				})
			}()
			return
		}
		a.startOrOpenAttachment(cx, &state.Message{
			RoomID:        t.RoomID,
			MediaMXC:      t.MXC,
			MediaFile:     t.EncFile,
			MediaFilename: name,
			Body:          name,
			MediaMime:     t.MIME,
			MediaSize:     t.Size,
		})
	}

	clampScale := func(s float32) float32 {
		if s < 1.0 {
			return 1.0
		}
		if s > 8.0 {
			return 8.0
		}
		return s
	}

	clampPan := func(scale float32, x, y core.Points) (core.Points, core.Points) {
		if scale <= 1.0 {
			return 0, 0
		}
		sz := stageSize.Get()
		maxX := sz.Width * core.Points(scale-1) / 2
		maxY := sz.Height * core.Points(scale-1) / 2
		if x < -maxX {
			x = -maxX
		} else if x > maxX {
			x = maxX
		}
		if y < -maxY {
			y = -maxY
		} else if y > maxY {
			y = maxY
		}
		return x, y
	}

	applyTransform := func(scale float32, x, y core.Points, animated bool) {
		zoomScale.Set(scale)
		panX.Set(x)
		panY.Set(y)
		if animated {
			cfg := core.TimingConfig{
				Duration: 220 * time.Millisecond,
				Easing:   core.BezierEasing(core.EaseOut),
			}
			cx.StartAnimation(core.Parallel(
				core.Timing(animScale, float64(scale), cfg),
				core.Timing(animPanX, float64(x), cfg),
				core.Timing(animPanY, float64(y), cfg),
			), nil)
		} else {
			animScale.Set(float64(scale))
			animPanX.Set(float64(x))
			animPanY.Set(float64(y))
		}
	}

	zoomAround := func(fromScale float32, fromX, fromY core.Points, nextScale float32, anchor core.Point, animated bool) {
		nextScale = clampScale(nextScale)
		if fromScale <= 0 {
			fromScale = 1.0
		}
		sz := stageSize.Get()
		dx := anchor.X - sz.Width/2
		dy := anchor.Y - sz.Height/2
		ratio := core.Points(nextScale / fromScale)
		nx := dx - (dx-fromX)*ratio
		ny := dy - (dy-fromY)*ratio
		nx, ny = clampPan(nextScale, nx, ny)
		applyTransform(nextScale, nx, ny, animated)
	}

	setZoom := func(next float32, center *core.Point, animated bool) {
		sz := stageSize.Get()
		anchor := core.Point{X: sz.Width / 2, Y: sz.Height / 2}
		if center != nil {
			anchor = *center
		}
		zoomAround(zoomScale.Get(), panX.Get(), panY.Get(), next, anchor, animated)
	}

	// Collect the pictures and videos in the current item's room for Left/Right navigation.
	roomMediaNav := func() (prev, next *state.Message) {
		t := a.lightbox.Get()
		if t == nil || t.LocalPath != "" || t.RoomID == "" || editing.Get() {
			return nil, nil
		}
		_ = a.rev.Get()
		var imgs []*state.Message
		a.store.WithRLock(func(st *state.Store) {
			for _, m := range st.ActiveTimelineLocked(t.RoomID) {
				if isViewerMessage(m) {
					imgs = append(imgs, m)
				}
			}
		})
		idx := -1
		for i, m := range imgs {
			if t.EventID != "" && m.EventID == t.EventID {
				idx = i
				break
			}
		}
		if idx < 0 {
			for i, m := range imgs {
				if m.MediaMXC == t.MXC {
					idx = i
					break
				}
			}
		}
		if idx < 0 {
			return nil, nil
		}
		if idx > 0 {
			prev = imgs[idx-1]
		}
		if idx+1 < len(imgs) {
			next = imgs[idx+1]
		}
		return prev, next
	}

	jumpToMedia := func(m *state.Message) {
		if m == nil {
			return
		}
		resetEditor()
		showOriginal.Set(false)
		applyTransform(1.0, 0, 0, false)
		a.lightbox.Set(lightboxTargetFromMessage(m))
	}

	closeLightbox := func() {
		resetEditor()
		showOriginal.Set(false)
		applyTransform(1.0, 0, 0, false)
		a.lightbox.Set(nil)
	}

	enterEditMode := func() {
		px, _ := basePixels()
		if px == nil {
			return
		}
		applyTransform(1.0, 0, 0, false)
		editImg = cloneRGBA(px)
		undoStack = nil
		undoCount.Set(0)
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		activeTool.Set(editorToolDraw)
		editing.Set(true)
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.lightbox.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeLightbox()
			}
		},
		LabelFunc: func() string {
			if isVideo() {
				return locales.ModalVideoPlayer(cx)
			}
			return locales.ModalImagePreview(cx)
		},
		TitleFunc: func() string {
			if t := a.lightbox.Get(); t != nil && t.Caption != "" {
				return formatRoomSubtitle(t.Caption)
			}
			if isVideo() {
				return locales.PreviewVideo(cx)
			}
			return locales.ModalImageTitle(cx)
		},
		Width:  840,
		Height: 620,
		HeaderExtra: []core.Node{
			// Edit button (enters crop / draw / rotate editor)
			core.Show{
				When: func() bool {
					if editing.Get() {
						return false
					}
					px, _ := basePixels()
					return px != nil
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Pencil, func() string { return locales.ModalEditImage(cx) }, nil, enterEditMode)
				},
			},
			// Zoom controls (available in both preview and edit mode)
			core.Show{
				When: func() bool { return !isVideo() },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						a.adwIconButtonFunc(cx, lucide.ZoomOut, func() string { return locales.ModalZoomOut(cx) }, nil, func() {
							setZoom(zoomScale.Get()/1.35, nil, true)
						}),
						// Live zoom readout (click to reset to 100%)
						core.View{
							LabelFunc: func() string { return locales.ModalResetZoom(cx) },
							Tooltip:   a.tooltipFunc(func() string { return locales.ModalResetZoom(cx) }),
							OnPress:   func(core.PressEvent) { setZoom(1.0, nil, true) },
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									Height:         core.Pt(28),
									Padding:        edgesXY(8, 0),
									CornerRadius:   7,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Hover:          &core.Style{Background: p.HoverBG},
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										pct := int(math.Round(float64(zoomScale.Get()) * 100))
										if pct < 100 {
											pct = 100
										}
										return fmt.Sprintf("%d%%", pct)
									},
									StyleFunc: func() core.Style {
										return core.Style{
											FontSize:   12,
											FontWeight: core.FontWeightMedium,
											Color:      a.palette().Subtext1,
										}
									},
								},
							},
						},
						// Zoom in
						a.adwIconButtonFunc(cx, lucide.ZoomIn, func() string { return locales.ModalZoomIn(cx) }, nil, func() {
							setZoom(zoomScale.Get()*1.35, nil, true)
						}),
					}
				},
			},
			// Original resolution toggle (remote raster images only, hidden while editing)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !editing.Get() && t != nil && !t.IsVideo && t.LocalPath == "" && t.MXC != "" && currentVector() == nil
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.ModalOriginalResLabel(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ModalOriginalResTooltip(cx) }),
						OnPress: func(core.PressEvent) {
							showOriginal.Set(true)
						},
						StyleFunc: func() core.Style {
							p := a.palette()
							bg := core.Transparent
							if showOriginal.Get() {
								bg = p.ActiveBG
							}
							return core.Style{
								Height:       core.Pt(28),
								Padding:      edgesXY(9, 0),
								CornerRadius: 7,
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          5,
								Background:   bg,
								Hover:        &core.Style{Background: p.HoverBG},
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return showOriginal.Get() && origRes.Loading() },
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{
										Size:      13,
										LineWidth: 1.8,
										Tint:      func() core.Color { return a.palette().Blue },
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									if showOriginal.Get() {
										if rgba, ver := currentPixels(); rgba != nil && ver == 2 {
											// The upload's own size: what shows is bounded.
											w, h := rgba.Bounds().Dx(), rgba.Bounds().Dy()
											if t := a.lightbox.Get(); t != nil && t.Width > 0 && t.Height > 0 {
												w, h = t.Width, t.Height
											}
											return locales.ModalOriginalWithDim(cx, strconv.Itoa(w), strconv.Itoa(h))
										}
										if origRes.Loading() {
											return locales.ModalLoading(cx)
										}
									}
									return locales.ModalOriginal(cx)
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext1
									if showOriginal.Get() {
										c = p.Text
									}
									return core.Style{
										FontSize:   12,
										FontWeight: core.FontWeightMedium,
										Color:      c,
									}
								},
							},
						},
					}
				},
			},
			// Copy image to clipboard button (hidden while editing)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !editing.Get() && t != nil && (t.LocalPath != "" || t.MXC != "")
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.AttachCopyImage(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.AttachCopyImage(cx) }),
						OnPress:   func(core.PressEvent) { copyImage() },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(32),
								Height:         core.Pt(32),
								CornerRadius:   7,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							core.Show{
								When: copyingImage.Get,
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{
										Size:      15,
										LineWidth: 2,
										Tint:      func() core.Color { return a.palette().Blue },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Copy(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Subtext1}
										},
									}
								},
							},
						},
					}
				},
			},
			// Save / Open in another app button (hidden while editing or previewing a pending upload)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !editing.Get() && t != nil && (t.MXC != "" || (t.LocalPath != "" && t.UploadID == 0))
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string {
							if dl, ok := dlState(); ok {
								if dl.Status == downloadDone && dl.Path != "" {
									return locales.AttachOpenInAppLower(cx)
								}
								if dl.Status == downloadActive {
									if isVideo() {
										return locales.ModalSavingVideo(cx)
									}
									return locales.ModalSavingImage(cx)
								}
							}
							if isVideo() {
								return locales.ModalSaveVideo(cx)
							}
							return locales.ModalSaveImage(cx)
						},
						Tooltip: a.tooltipFunc(func() string {
							if dl, ok := dlState(); ok {
								if dl.Status == downloadDone && dl.Path != "" {
									return locales.ModalSavedOpenInApp(cx)
								}
								if dl.Status == downloadActive {
									return locales.AttachDownloading(cx)
								}
							}
							if isVideo() {
								return locales.ModalSaveVideo(cx)
							}
							return locales.ModalSaveImage(cx)
						}),
						OnPress: func(core.PressEvent) { saveOrOpen() },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(32),
								Height:         core.Pt(32),
								CornerRadius:   7,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									dl, ok := dlState()
									return ok && dl.Status == downloadActive
								},
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											dl, _ := dlState()
											return dl.progressPct()
										},
										Indeterminate: func() bool {
											dl, _ := dlState()
											return dl.Total <= 0
										},
										Size:      17,
										LineWidth: 2.2,
										Tint:      func() core.Color { return a.palette().Blue },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVGFunc: func() *core.SVG {
											if dl, ok := dlState(); ok && dl.Status == downloadDone && dl.Path != "" {
												return lucide.Check()
											}
											return lucide.Download()
										},
										StyleFunc: func() core.Style {
											p := a.palette()
											c := p.Subtext1
											if dl, ok := dlState(); ok && dl.Status == downloadDone && dl.Path != "" {
												c = p.Green
											}
											return core.Style{FontSize: 16, Color: c}
										},
									}
								},
							},
						},
					}
				},
			},
		},
		Body: []core.Node{
			// Image Editor Toolbar (visible when editing: Draw, Crop, Rotate, Colors, Undo, Cancel, Done)
			core.Show{
				When: editing.Get,
				Then: func(cx *core.Scope) core.Node {
					toolBtn := func(icon func() *core.SVG, label func() string, active func() bool, onPress func()) core.Node {
						return core.View{
							LabelFunc: label,
							Tooltip:   a.tooltipFunc(label),
							OnPress:   func(core.PressEvent) { onPress() },
							StyleFunc: func() core.Style {
								p := a.palette()
								bg := core.Transparent
								if active != nil && active() {
									bg = p.ActiveBG
								}
								return core.Style{
									Height:       core.Pt(30),
									Padding:      edgesXY(10, 0),
									CornerRadius: 7,
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          6,
									Background:   bg,
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: p.HoverBG},
								}
							},
							Children: []core.Node{
								core.Icon{
									SVG: icon(),
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if active != nil && active() {
											c = p.Text
										}
										return core.Style{FontSize: 14, Color: c}
									},
								},
								core.Text{
									ContentFunc: label,
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if active != nil && active() {
											c = p.Text
										}
										return core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: c}
									},
								},
							},
						}
					}

					localizedColorName := func(raw string) string {
						switch raw {
						case "Red":
							return locales.EditorColorRed(cx)
						case "Yellow":
							return locales.EditorColorYellow(cx)
						case "Green":
							return locales.EditorColorGreen(cx)
						case "Blue":
							return locales.EditorColorBlue(cx)
						case "White":
							return locales.EditorColorWhite(cx)
						case "Black":
							return locales.EditorColorBlack(cx)
						default:
							return raw
						}
					}
					swatches := make([]core.Node, 0, len(editorColorSwatches))
					for i, sw := range editorColorSwatches {
						idx := i
						hex := sw.Hex
						name := sw.Name
						swatches = append(swatches, core.View{
							LabelFunc: func() string { return locales.ModalColorLabel(cx, localizedColorName(name)) },
							Tooltip:   a.tooltipFunc(func() string { return localizedColorName(name) }),
							OnPress: func(core.PressEvent) {
								activeTool.Set(editorToolDraw)
								colorIdx.Set(idx)
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								bw := core.Points(1)
								bc := p.CardBorder
								if colorIdx.Get() == idx {
									bw = 2
									bc = p.Text
								}
								return core.Style{
									Width:        core.Pt(20),
									Height:       core.Pt(20),
									CornerRadius: 999,
									Background:   core.RGB(hex),
									BorderWidth:  bw,
									BorderColor:  bc,
									Cursor:       core.CursorPointer,
								}
							},
						})
					}

					brushSizes := []struct {
						label func(*core.Scope) string
						dot   core.Points
					}{
						{locales.EditorBrushSmall, 5},
						{locales.EditorBrushMedium, 8},
						{locales.EditorBrushLarge, 12},
					}
					brushBtns := make([]core.Node, 0, len(brushSizes))
					for i, bs := range brushSizes {
						idx := i
						dot := bs.dot
						lblFn := bs.label
						brushBtns = append(brushBtns, core.View{
							LabelFunc: func() string { return lblFn(cx) },
							Tooltip:   a.tooltipFunc(func() string { return lblFn(cx) }),
							OnPress: func(core.PressEvent) {
								activeTool.Set(editorToolDraw)
								brushIdx.Set(idx)
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								bg := core.Transparent
								if brushIdx.Get() == idx {
									bg = p.ActiveBG
								}
								return core.Style{
									Width:          core.Pt(24),
									Height:         core.Pt(24),
									CornerRadius:   999,
									Background:     bg,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Cursor:         core.CursorPointer,
									Hover:          &core.Style{Background: p.HoverBG},
								}
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:        core.Pt(dot),
											Height:       core.Pt(dot),
											CornerRadius: 999,
											Background:   a.palette().Text,
										}
									},
								},
							},
						})
					}

					return core.View{
						TestID: "image-editor-toolbar",
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Direction:      core.Row,
								Wrap:           core.Wrap,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Padding:        edgesXY(12, 8),
								Gap:            8,
								Background:     p.SidebarBG,
								Borders:        core.Edges{Bottom: 1},
								BorderColor:    p.Hairline,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									Wrap:       core.Wrap,
									AlignItems: core.AlignCenter,
									Gap:        6,
								},
								Children: []core.Node{
									toolBtn(lucide.Pencil, func() string { return locales.EditorToolDraw(cx) }, func() bool { return activeTool.Get() == editorToolDraw }, func() {
										activeTool.Set(editorToolDraw)
										cropActive.Set(false)
										cropRectStage.Set(core.Bounds{})
									}),
									toolBtn(lucide.Crop, func() string { return locales.EditorToolCrop(cx) }, func() bool { return activeTool.Get() == editorToolCrop }, func() {
										activeTool.Set(editorToolCrop)
									}),
									a.adwIconButtonFunc(cx, lucide.RotateCcw, func() string { return locales.EditorRotateLeft(cx) }, nil, func() { doRotate(false) }),
									a.adwIconButtonFunc(cx, lucide.RotateCw, func() string { return locales.EditorRotateRight(cx) }, nil, func() { doRotate(true) }),
									core.Show{
										When: func() bool { return undoCount.Get() > 0 },
										Then: func(cx *core.Scope) core.Node {
											return a.adwIconButtonFunc(cx, lucide.Undo2, func() string { return locales.EditorUndo(cx) }, nil, doUndo)
										},
									},
									core.Show{
										When: func() bool { return activeTool.Get() == editorToolDraw },
										Then: func(*core.Scope) core.Node {
											return core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        6,
													Margin:     core.Edges{Left: 6},
												},
												Children: append(swatches, brushBtns...),
											}
										},
									},
									core.Show{
										When: func() bool { return activeTool.Get() == editorToolCrop && cropActive.Get() },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Left: 6}},
												Children: []core.Node{
													a.adwCompactButton(cx, func() string { return locales.EditorApplyCrop(cx) }, adwButtonSuggested, doApplyCrop),
													a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonRegular, func() {
														cropActive.Set(false)
														cropRectStage.Set(core.Bounds{})
													}),
												},
											}
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, resetEditor),
									a.adwCompactButton(cx, func() string { return locales.EditorDone(cx) }, adwButtonSuggested, saveEditedImage),
								},
							},
						},
					}
				},
			},
			// Interactive GPU-transformed image stage with Left/Right edge navigation:
			// - Two-finger touchpad & touchscreen pinch zoom (OnPinch)
			// - Mouse drag & touch drag panning when zoomed (OnPan)
			// - Mouse wheel / Ctrl+wheel zoom & two-finger touchpad pan (OnWheel)
			// - Animated double-click to zoom in (2.5x at pointer) / zoom out (1x fit)
			a.adwContextMenu(
				core.Style{
					FlexGrow:  1,
					MinHeight: core.Pt(0),
				},
				nil,
				core.View{
					Style: core.Style{
						FlexGrow:  1,
						MinHeight: core.Pt(0),
						Position:  core.Relative,
					},
					Children: []core.Node{
						core.Show{
							When: isVideo,
							Then: func(cx *core.Scope) core.Node {
								return a.videoStage(cx, onStageLayout, saveOrOpen)
							},
							Else: func(cx *core.Scope) core.Node {
								return core.View{
									Ref:      stageRef,
									OnLayout: onStageLayout,
									OnPress: func(ev core.PressEvent) {
										if editing.Get() {
											return
										}
										if ev.Clicks == 2 {
											if zoomScale.Get() > 1.05 {
												setZoom(1.0, nil, true)
											} else {
												pos := ev.Position
												setZoom(2.5, &pos, true)
											}
										}
									},
									OnPan: func(ev core.PanEvent) {
										if editing.Get() && editImg != nil {
											sz := stageSize.Get()
											sx, sy := float32(ev.Position.X), float32(ev.Position.Y)
											if sb, ok := stageRef.Bounds(); ok && sb.Size.Width > 0 && sb.Size.Height > 0 {
												sz = sb.Size
												sx = float32(ev.PagePosition.X - sb.Origin.X)
												sy = float32(ev.PagePosition.Y - sb.Origin.Y)
											}
											// Invert current zoom/pan transform so drawing and cropping
											// follow the cursor accurately at any zoom level.
											ux, uy := unzoomStagePoint(
												sx, sy,
												float32(sz.Width), float32(sz.Height),
												zoomScale.Get(), float32(panX.Get()), float32(panY.Get()),
											)
											b := editImg.Bounds()
											rx, ry, rw, rh := fitImageRect(float32(sz.Width), float32(sz.Height), b.Dx(), b.Dy(), 12)
											if rw <= 0 || rh <= 0 {
												return
											}
											switch activeTool.Get() {
											case editorToolDraw:
												px, py := stagePointToImagePixel(ux, uy, rx, ry, rw, rh, b.Dx(), b.Dy())
												col := editorColorSwatches[colorIdx.Get()].RGBA
												rad := brushRadiusForImage(editImg)
												switch ev.Phase {
												case core.GestureBegan:
													pushUndo()
													drawBrushSegment(editImg, px, py, px, py, col, rad)
													drawPrevX, drawPrevY, drawHasPrev = px, py, true
													editVer.Update(func(v uint64) uint64 { return v + 1 })
												case core.GestureChanged:
													if !drawHasPrev {
														drawPrevX, drawPrevY, drawHasPrev = px, py, true
													}
													drawBrushSegment(editImg, drawPrevX, drawPrevY, px, py, col, rad)
													drawPrevX, drawPrevY = px, py
													editVer.Update(func(v uint64) uint64 { return v + 1 })
												case core.GestureEnded:
													if drawHasPrev {
														drawBrushSegment(editImg, drawPrevX, drawPrevY, px, py, col, rad)
														editVer.Update(func(v uint64) uint64 { return v + 1 })
													}
													drawHasPrev = false
												}
											case editorToolCrop:
												clampPt := func(x, y float32) core.Point {
													if x < rx {
														x = rx
													} else if x > rx+rw {
														x = rx + rw
													}
													if y < ry {
														y = ry
													} else if y > ry+rh {
														y = ry + rh
													}
													return core.Point{X: core.Points(x), Y: core.Points(y)}
												}
												p := clampPt(ux, uy)
												switch ev.Phase {
												case core.GestureBegan:
													cropAnchor = p
													cropActive.Set(true)
													cropRectStage.Set(core.Bounds{Origin: p})
												case core.GestureChanged, core.GestureEnded:
													x0, y0 := cropAnchor.X, cropAnchor.Y
													x1, y1 := p.X, p.Y
													if x1 < x0 {
														x0, x1 = x1, x0
													}
													if y1 < y0 {
														y0, y1 = y1, y0
													}
													cropRectStage.Set(core.Bounds{
														Origin: core.Point{X: x0, Y: y0},
														Size:   core.Size{Width: x1 - x0, Height: y1 - y0},
													})
												}
											}
											return
										}
										switch ev.Phase {
										case core.GestureBegan:
											panStartX = panX.Get()
											panStartY = panY.Get()
										case core.GestureChanged, core.GestureEnded:
											s := zoomScale.Get()
											if s > 1.0 {
												nx, ny := clampPan(s, panStartX+ev.Translation.X, panStartY+ev.Translation.Y)
												applyTransform(s, nx, ny, false)
											}
										}
									},
									OnPinch: func(ev core.GestureEvent) {
										switch ev.Phase {
										case core.GestureBegan:
											pinchStartScale = zoomScale.Get()
											pinchStartX = panX.Get()
											pinchStartY = panY.Get()
										case core.GestureChanged, core.GestureEnded:
											if ev.Value > 0 {
												zoomAround(pinchStartScale, pinchStartX, pinchStartY, pinchStartScale*ev.Value, ev.Position, false)
											}
										}
									},
									OnWheel: func(ev core.WheelEvent) {
										if ev.Modifiers.Control || !ev.Touchpad {
											factor := float32(math.Exp(float64(-ev.Delta.Y) * 0.004))
											zoomAround(zoomScale.Get(), panX.Get(), panY.Get(), zoomScale.Get()*factor, ev.Position, false)
											return
										}
										if s := zoomScale.Get(); s > 1.0 {
											nx, ny := clampPan(s, panX.Get()-ev.Delta.X, panY.Get()-ev.Delta.Y)
											applyTransform(s, nx, ny, false)
										}
									},
									StyleFunc: func() core.Style {
										return core.Style{
											Width:          core.Pct(100),
											Height:         core.Pct(100),
											Position:       core.Relative,
											Overflow:       core.Hidden,
											Background:     a.palette().RailBG,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										}
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												Width:          core.Pct(100),
												Height:         core.Pct(100),
												Position:       core.Relative,
												Padding:        core.All(12),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Animated: &core.AnimatedStyle{
													TranslateX: animPanX,
													TranslateY: animPanY,
													Scale:      animScale,
												},
											},
											Children: []core.Node{
												core.Show{
													When: func() bool { return currentVector() != nil },
													Then: func(cx *core.Scope) core.Node {
														return a.vectorView(currentVector, mediaViewSpec{
															Fit:   core.Contain,
															Style: fillBox,
															Backdrop: func() bool {
																t := a.lightbox.Get()
																return t != nil && !t.IsSticker
															},
														})
													},
													Else: func(cx *core.Scope) core.Node {
														return core.Show{
															When: func() bool {
																px, _ := currentPixels()
																return px != nil
															},
															Then: func(cx *core.Scope) core.Node {
																return core.Image{
																	SourceFunc: func() core.ImageSource {
																		rgba, ver := currentPixels()
																		if rgba == nil {
																			return core.ImageSource{}
																		}
																		return core.ImageSource{Pixels: rgba, Version: ver}
																	},
																	ResizeMode: core.Contain,
																	Style: core.Style{
																		Width:  core.Pct(100),
																		Height: core.Pct(100),
																	},
																}
															},
															Else: func(cx *core.Scope) core.Node {
																return core.Show{
																	When: func() bool { return pictureErr() != nil },
																	Then: func(cx *core.Scope) core.Node {
																		return a.adwStatusPageFunc(cx, lucide.ImageOff, func() string { return locales.ModalImageFailed(cx) }, func() string {
																			return formatMatrixError(locales.For(cx), pictureErr())
																		})
																	},
																	Else: func(*core.Scope) core.Node {
																		return nsui.Spinner{
																			Size:      28,
																			LineWidth: 2.5,
																			Tint:      func() core.Color { return a.palette().Blue },
																		}
																	},
																}
															},
														}
													},
												},
												// Crop selection frame overlay (inside transformed container so it zooms/pans with the image)
												core.Show{
													When: func() bool { return editing.Get() && activeTool.Get() == editorToolCrop && cropActive.Get() },
													Then: func(*core.Scope) core.Node {
														return core.View{
															PointerEvents: core.PointerEventsNone,
															StyleFunc: func() core.Style {
																cr := cropRectStage.Get()
																return core.Style{
																	Position:    core.Absolute,
																	Left:        core.Pt(cr.Origin.X),
																	Top:         core.Pt(cr.Origin.Y),
																	Width:       core.Pt(cr.Size.Width),
																	Height:      core.Pt(cr.Size.Height),
																	BorderWidth: 2,
																	BorderColor: a.palette().Blue,
																	Background:  core.RGBA(0x89b4fa, 0.14),
																}
															},
														}
													},
												},
											},
										},
									},
								}
							},
						},
						// Left middle edge navigation button (Previous item)
						core.Show{
							When: func() bool {
								prev, _ := roomMediaNav()
								return prev != nil
							},
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									LabelFunc: func() string { return locales.ModalPrevMedia(cx) },
									Tooltip:   a.tooltipFunc(func() string { return locales.ModalPrevMedia(cx) }),
									OnPress: func(core.PressEvent) {
										if prev, _ := roomMediaNav(); prev != nil {
											jumpToMedia(prev)
										}
									},
									StyleFunc: func() core.Style {
										p := a.palette()
										top := stageSize.Get().Height/2 - 18
										if top < 8 {
											top = 8
										}
										return core.Style{
											Position:       core.Absolute,
											Left:           core.Pt(12),
											Top:            core.Pt(top),
											ZIndex:         10,
											Width:          core.Pt(36),
											Height:         core.Pt(36),
											CornerRadius:   999,
											Background:     p.PopoverBG,
											BorderWidth:    1,
											BorderColor:    p.CardBorder,
											Shadows:        []core.BoxShadow{{Offset: core.Point{Y: 2}, Blur: 8, Color: p.ShadowColor}},
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Hover:          &core.Style{Background: p.Surface0},
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.ChevronLeft(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 18, Color: a.palette().Text}
											},
										},
									},
								}
							},
						},
						// Right middle edge navigation button (Next item)
						core.Show{
							When: func() bool {
								_, next := roomMediaNav()
								return next != nil
							},
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									LabelFunc: func() string { return locales.ModalNextMedia(cx) },
									Tooltip:   a.tooltipFunc(func() string { return locales.ModalNextMedia(cx) }),
									OnPress: func(core.PressEvent) {
										if _, next := roomMediaNav(); next != nil {
											jumpToMedia(next)
										}
									},
									StyleFunc: func() core.Style {
										p := a.palette()
										top := stageSize.Get().Height/2 - 18
										if top < 8 {
											top = 8
										}
										return core.Style{
											Position:       core.Absolute,
											Right:          core.Pt(12),
											Top:            core.Pt(top),
											ZIndex:         10,
											Width:          core.Pt(36),
											Height:         core.Pt(36),
											CornerRadius:   999,
											Background:     p.PopoverBG,
											BorderWidth:    1,
											BorderColor:    p.CardBorder,
											Shadows:        []core.BoxShadow{{Offset: core.Point{Y: 2}, Blur: 8, Color: p.ShadowColor}},
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Hover:          &core.Style{Background: p.Surface0},
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.ChevronRight(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 18, Color: a.palette().Text}
											},
										},
									},
								}
							},
						},
					},
				},
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyImage(cx) }, copyImage),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if dl, ok := dlState(); ok && dl.Status == downloadDone && dl.Path != "" {
						return locales.AttachOpenInApp(cx)
					}
					return locales.AttachDownload(cx)
				}, saveOrOpen),
				core.Show{
					When: func() bool { return zoomScale.Get() > 1.05 },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.RotateCcw, func() string { return locales.ModalResetZoomTitle(cx) }, func() {
							setZoom(1.0, nil, true)
						})
					},
				},
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
					if t := a.lightbox.Get(); t != nil && t.Filename != "" {
						cx.SetClipboard(t.Filename)
						a.showToast(locales.AttachCopiedFileName(cx))
					}
				}),
			),
			// Original message bar (without the image) at the bottom of the popup
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return t != nil && t.LocalPath == "" && (t.SenderName != "" || strings.TrimSpace(t.Caption) != "")
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								FlexShrink:  core.NoShrink,
								Direction:   core.Row,
								AlignItems:  core.AlignStart,
								Gap:         10,
								Padding:     edgesXY(16, 10),
								Background:  p.SidebarBG,
								Borders:     core.Edges{Top: 1},
								BorderColor: p.Hairline,
							}
						},
						Children: []core.Node{
							core.View{
								OnPress: func(core.PressEvent) {
									if t := a.lightbox.Get(); t != nil && t.Sender != "" {
										closeLightbox()
										a.openUserDetails(cx, t.Sender, t.RoomID)
									}
								},
								Style: core.Style{CornerRadius: 999, Hover: &core.Style{Opacity: core.Alpha(0.88)}},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString {
											if t := a.lightbox.Get(); t != nil {
												return t.SenderAvatarMXC
											}
											return ""
										},
										func() string {
											if t := a.lightbox.Get(); t != nil && t.SenderAbbr != "" {
												return t.SenderAbbr
											}
											return "?"
										},
										func() int {
											if t := a.lightbox.Get(); t != nil {
												return t.SenderColorIdx
											}
											return 0
										},
										28, 999, 11.5,
									),
								},
							},
							core.View{
								LabelFunc: func() string { return locales.ChatJumpToMessage(cx) },
								Tooltip:   a.tooltipFunc(func() string { return locales.ModalJumpToMsgChat(cx) }),
								OnPress: func(core.PressEvent) {
									t := a.lightbox.Get()
									if t == nil || t.EventID == "" {
										return
									}
									rid, eid := t.RoomID, t.EventID
									closeLightbox()
									a.jumpToMessage(rid, eid)
								},
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:     1,
										MinWidth:     core.Pt(0),
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          10,
										Padding:      edgesXY(8, 4),
										CornerRadius: 8,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: a.palette().HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													a.adwUserPill(cx, adwUserPillOptions{
														UserID: func() id.UserID {
															if t := a.lightbox.Get(); t != nil {
																return t.Sender
															}
															return ""
														},
														RoomID: func() id.RoomID {
															if t := a.lightbox.Get(); t != nil {
																return t.RoomID
															}
															return ""
														},
														FallbackName: func() string {
															if t := a.lightbox.Get(); t != nil {
																return t.SenderName
															}
															return ""
														},
														FallbackAbbr: func() string {
															if t := a.lightbox.Get(); t != nil {
																return t.SenderAbbr
															}
															return ""
														},
														FallbackMXC: func() id.ContentURIString {
															if t := a.lightbox.Get(); t != nil {
																return t.SenderAvatarMXC
															}
															return ""
														},
														FallbackColor: func() int {
															if t := a.lightbox.Get(); t != nil {
																return t.SenderColorIdx
															}
															return 0
														},
														TestID: "lightbox-sender-pill",
													}),
													core.Text{
														ContentFunc: func() string {
															if t := a.lightbox.Get(); t != nil && !t.Timestamp.IsZero() {
																return locales.DateMonthDayTime(cx, t.Timestamp.Local())
															}
															return ""
														},
														StyleFunc: func() core.Style {
															return core.Style{FontSize: 11.5, Color: a.palette().Overlay1}
														},
													},
												},
											},
											core.Show{
												When: func() bool {
													t := a.lightbox.Get()
													if t == nil {
														return false
													}
													body := strings.TrimSpace(t.Caption)
													return body != "" && body != strings.TrimSpace(t.Filename)
												},
												Then: func(cx *core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string {
															if t := a.lightbox.Get(); t != nil {
																return strings.TrimSpace(t.Caption)
															}
															return ""
														},
														MaxLines: 3,
														StyleFunc: func() core.Style {
															p := a.palette()
															return core.Style{
																FontSize:   13,
																LineHeight: 19,
																Color:      p.Text,
															}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool {
											t := a.lightbox.Get()
											return t != nil && t.EventID != ""
										},
										Then: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.ArrowUpRight(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.palette().Subtext0}
												},
											}
										},
									},
								},
							},
						},
					}
				},
			},
		},
	})
}

func (a *App) deleteMessageDialog(cx *core.Scope) core.Node {
	reason := core.NewSignal(cx, "")
	closeDialog := func() {
		reason.Set("")
		a.deleteTarget.Set(nil)
	}
	confirmDelete := func() {
		m := a.deleteTarget.Get()
		if m == nil {
			return
		}
		r := strings.TrimSpace(reason.Get())
		roomID, evtID := m.RoomID, m.EventID
		closeDialog()
		if a.matrix == nil {
			return
		}
		go func() {
			if err := a.matrix.RedactMessage(context.Background(), roomID, evtID, r); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.ModalDeleteFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			}
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.deleteTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalDeleteTitle(cx) },
		Width:     420,
		Body: []core.Node{
			core.View{
				Style: core.Style{
					Direction: core.Column,
					Padding:   core.Edges{Left: 16, Top: 14, Right: 16, Bottom: 16},
					Gap:       12,
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModalDeleteDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13,
								LineHeight: 19,
								Color:      a.palette().Subtext1,
							}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Direction:    core.Column,
								Gap:          6,
								Padding:      edgesXY(12, 9),
								CornerRadius: 10,
								Background:   p.CardBG,
								BorderWidth:  1,
								BorderColor:  p.CardBorder,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row},
								Children: []core.Node{
									a.adwUserPill(cx, adwUserPillOptions{
										UserID: func() id.UserID {
											if m := a.deleteTarget.Get(); m != nil {
												return m.Sender
											}
											return ""
										},
										RoomID: func() id.RoomID {
											if m := a.deleteTarget.Get(); m != nil {
												return m.RoomID
											}
											return ""
										},
										FallbackName: func() string {
											if m := a.deleteTarget.Get(); m != nil {
												return m.SenderName
											}
											return ""
										},
										TestID: "delete-sender-pill",
									}),
								},
							},
							core.Text{
								ContentFunc: func() string {
									if m := a.deleteTarget.Get(); m != nil {
										if strings.TrimSpace(m.Body) != "" {
											return m.Body
										}
										if m.MediaFilename != "" {
											return m.MediaFilename
										}
									}
									return ""
								},
								MaxLines: 3,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   13,
										LineHeight: 19,
										Color:      a.palette().Subtext0,
									}
								},
							},
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModalDeleteReasonPlaceholder(cx) }, reason, false, confirmDelete),
					),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string { return locales.MsgDelete(cx) }, adwButtonDestructive, confirmDelete),
		},
	})
}

func fallbackStatusEventType(kind state.StatusKind) string {
	switch kind {
	case state.StatusCallVoiceInvite, state.StatusCallVideoInvite:
		return "m.call.invite"
	case state.StatusCallAnswered:
		return "m.call.answer"
	case state.StatusCallRejected:
		return "m.call.reject"
	case state.StatusCallEnded,
		state.StatusCallMissed,
		state.StatusCallConnectionFailed,
		state.StatusCallBusy,
		state.StatusCallFailed:
		return "m.call.hangup"
	default:
		return "m.room.state"
	}
}

func (a *App) openMessageProperties(m *state.Message) {
	if m == nil {
		return
	}
	var src *matrix.MessageSource
	if a.matrix != nil && m.EventID != "" && m.RoomID != "" {
		src = a.matrix.GetMessageSource(context.Background(), m.RoomID, m.EventID)
	}
	if src == nil {
		evtType := "m.room.message"
		content := map[string]any{
			"msgtype": m.MsgType,
			"body":    m.Body,
		}
		if m.IsStatus {
			evtType = fallbackStatusEventType(m.StatusKind)
			content = map[string]any{}
		} else if m.FormattedBody != "" {
			content["formatted_body"] = m.FormattedBody
		}
		fallback := map[string]any{
			"event_id": m.EventID,
			"room_id":  m.RoomID,
			"sender":   m.Sender,
			"type":     evtType,
			"content":  content,
		}
		b, _ := json.MarshalIndent(fallback, "", "  ")
		src = &matrix.MessageSource{
			EventID:      m.EventID,
			RoomID:       m.RoomID,
			Sender:       m.Sender,
			SenderName:   m.SenderName,
			EventType:    evtType,
			Timestamp:    m.Timestamp,
			OriginalJSON: string(b),
			MatrixToLink: matrix.FormatMessageLink(m.RoomID, m.EventID),
		}
	}
	a.msgPropsData.Set(src)
}

func (a *App) messagePropertiesDialog(cx *core.Scope) core.Node {
	sourceTab := core.NewSignal(cx, "decrypted") // "decrypted" or "original"

	closeDialog := func() {
		sourceTab.Set("decrypted")
		a.msgPropsData.Set(nil)
	}

	activeJSON := func() string {
		src := a.msgPropsData.Get()
		if src == nil {
			return ""
		}
		if src.DecryptedJSON != "" && sourceTab.Get() == "decrypted" {
			return src.DecryptedJSON
		}
		return src.OriginalJSON
	}

	tabBtn := func(tabID string, label func() string) core.Node {
		return core.View{
			LabelFunc: label,
			Role:      core.RoleTab,
			OnPress: func(core.PressEvent) {
				sourceTab.Set(tabID)
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				bg := core.Transparent
				if sourceTab.Get() == tabID {
					bg = p.ActiveBG
				}
				return core.Style{
					Padding:      edgesXY(10, 4),
					CornerRadius: 6,
					Background:   bg,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Subtext1
						w := core.FontWeightMedium
						if sourceTab.Get() == tabID {
							c = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 12, FontWeight: w, Color: c}
					},
				},
			},
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.msgPropsData.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalMsgPropsTitle(cx) },
		Width:     580,
		Height:    560,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction: core.Column,
							Padding:   core.Edges{Left: 16, Top: 14, Right: 16, Bottom: 16},
							Gap:       14,
						},
						Children: []core.Node{
							a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsTitle(cx) }, nil,
								a.adwActionRowFunc(cx, func() string { return locales.ModalEventID(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil {
										return string(s.EventID)
									}
									return ""
								}, core.Icon{
									SVG:       lucide.Copy(),
									StyleFunc: func() core.Style { return core.Style{FontSize: 14, Color: a.palette().Subtext0} },
								}, func() {
									if s := a.msgPropsData.Get(); s != nil && s.EventID != "" {
										cx.SetClipboard(string(s.EventID))
										a.showToast(locales.ModalCopiedEventID(cx))
									}
								}),
								a.adwActionRowFunc(cx, func() string { return locales.DetailsRoomID(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil {
										return string(s.RoomID)
									}
									return ""
								}, core.Icon{
									SVG:       lucide.Copy(),
									StyleFunc: func() core.Style { return core.Style{FontSize: 14, Color: a.palette().Subtext0} },
								}, func() {
									if s := a.msgPropsData.Get(); s != nil && s.RoomID != "" {
										cx.SetClipboard(string(s.RoomID))
										a.showToast(locales.RoomCopiedID(cx))
									}
								}),
								a.adwActionRowFunc(cx, func() string { return locales.ModalSender(cx) }, nil, core.Show{
									When: func() bool {
										s := a.msgPropsData.Get()
										return s != nil && s.Sender != ""
									},
									Then: func(cx *core.Scope) core.Node {
										return a.adwUserPill(cx, adwUserPillOptions{
											UserID: func() id.UserID {
												if s := a.msgPropsData.Get(); s != nil {
													return s.Sender
												}
												return ""
											},
											RoomID: func() id.RoomID {
												if s := a.msgPropsData.Get(); s != nil {
													return s.RoomID
												}
												return a.selectedRoom.Get()
											},
											FallbackName: func() string {
												if s := a.msgPropsData.Get(); s != nil {
													return s.SenderName
												}
												return ""
											},
											LabelFormat: func(name string) string { return locales.ModalSenderLabel(cx, name) },
											TestID:      "msg-props-sender-pill",
										})
									},
								}, nil),
								a.adwActionRowFunc(cx, func() string { return locales.ModalTimestamp(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil && !s.Timestamp.IsZero() {
										return locales.DateTimeSeconds(cx, s.Timestamp.Local())
									}
									return ""
								}, nil, nil),
								a.adwActionRowFunc(cx, func() string { return locales.ModalType(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil {
										if s.Encrypted {
											return locales.ModalTypeEncrypted(cx, s.EventType)
										}
										return s.EventType
									}
									return ""
								}, nil, nil),
							),
							// Event Source JSON section
							core.View{
								Style: core.Style{Direction: core.Column, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Gap:            8,
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ModalEventSource(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   13,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().Text,
													}
												},
											},
											core.Show{
												When: func() bool {
													s := a.msgPropsData.Get()
													return s != nil && s.DecryptedJSON != ""
												},
												Then: func(*core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
														Children: []core.Node{
															tabBtn("decrypted", func() string { return locales.ModalTabDecrypted(cx) }),
															tabBtn("original", func() string { return locales.ModalOriginal(cx) }),
														},
													}
												},
											},
										},
									},
									core.View{
										StyleFunc: func() core.Style {
											p := a.palette()
											return core.Style{
												CornerRadius: 10,
												Background:   p.CardBG,
												BorderWidth:  1,
												BorderColor:  p.CardBorder,
												Overflow:     core.Hidden,
											}
										},
										Children: []core.Node{
											core.Scroll{
												Horizontal: true,
												Style: core.Style{
													Width: core.Pct(100),
												},
												Children: []core.Node{
													core.View{
														Selectable: true,
														Style: core.Style{
															Padding:    core.All(12),
															FlexShrink: core.NoShrink,
														},
														Children: []core.Node{
															core.Text{
																ContentFunc: activeJSON,
																Selectable:  core.SelectableOn,
																StyleFunc: func() core.Style {
																	p := a.palette()
																	return core.Style{
																		FontFamily:     "monospace",
																		FontSize:       12,
																		LineHeight:     18,
																		Color:          p.Text,
																		SelectionColor: p.SelectionBG,
																	}
																},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			core.Show{
				When: func() bool {
					s := a.msgPropsData.Get()
					return s != nil && s.MatrixToLink != ""
				},
				Then: func(*core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.MsgCopyLink(cx) }, adwButtonRegular, func() {
						if s := a.msgPropsData.Get(); s != nil && s.MatrixToLink != "" {
							cx.SetClipboard(s.MatrixToLink)
							a.showToast(locales.MsgCopiedMessageLink(cx))
						}
					})
				},
			},
			a.adwCompactButton(cx, func() string { return locales.ModalCopySource(cx) }, adwButtonRegular, func() {
				if j := activeJSON(); j != "" {
					cx.SetClipboard(j)
					a.showToast(locales.ModalCopiedSource(cx))
				}
			}),
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, closeDialog),
		},
	})
}

func (a *App) saveCustomEmojiDialog(cx *core.Scope) core.Node {
	shortcode := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	cx.Effect(func() {
		t := a.saveEmojiTarget.Get()
		cx.Untrack(func() {
			if t != nil {
				shortcode.Set(t.SuggestedShortcode)
				errText.Set("")
				busy.Set(false)
			}
		})
	})

	preview := a.trackMedia(cx, func() matrix.MediaRef {
		t := a.saveEmojiTarget.Get()
		if t == nil {
			return matrix.MediaRef{}
		}
		return matrix.MediaRef{MXC: t.MXC, Use: matrix.MediaInline, Size: customEmojiThumbMaxEdge}
	}, nil)

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.saveEmojiTarget.Set(nil)
		errText.Set("")
	}

	submit := func() {
		if busy.Get() {
			return
		}
		t := a.saveEmojiTarget.Get()
		if t == nil || t.MXC == "" {
			return
		}
		sc := matrix.SanitizeEmojiShortcode(shortcode.Get())
		if sc == "" {
			errText.Set(locales.ModalShortcodeEmpty(cx))
			return
		}
		if a.matrix == nil {
			errText.Set(locales.ModalNotConnected(cx))
			return
		}
		busy.Set(true)
		errText.Set("")
		mxc := t.MXC
		isSticker := t.IsSticker
		var info map[string]any
		if isSticker {
			info = make(map[string]any)
			if t.MIME != "" {
				info["mimetype"] = t.MIME
			}
			if t.Width > 0 {
				info["w"] = t.Width
			}
			if t.Height > 0 {
				info["h"] = t.Height
			}
			if t.Size > 0 {
				info["size"] = t.Size
			}
		}
		go func() {
			var err error
			if isSticker {
				err = a.matrix.SaveStickerToPersonalPack(context.Background(), sc, mxc, info)
			} else {
				err = a.matrix.SaveEmojiToPersonalPack(context.Background(), sc, mxc)
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.saveEmojiTarget.Set(nil)
				if isSticker {
					a.showToast(locales.ModalSavedStickerPack(cx))
				} else {
					a.showToast(locales.ModalSavedEmojiPack(cx, sc))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.saveEmojiTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ReactionSavePersonalPack(cx) },
		Width:     380,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        12,
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(40),
										Height:         core.Pt(40),
										CornerRadius:   10,
										Background:     a.palette().Surface0,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
									}
								},
								Children: []core.Node{
									preview.View(mediaViewSpec{
										Fit:   core.Contain,
										Style: core.Style{Width: core.Pt(30), Height: core.Pt(30)},
										Placeholder: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Image(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 18, Color: a.palette().Subtext1}
												},
											}
										},
									}),
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.ModalSaveEmojiDesc(cx) },
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   13,
										Color:      a.palette().Subtext0,
									}
								},
							},
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModalShortcodeLabel(cx) }, func() string { return "blobcat" }, shortcode, false, submit),
					),
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.palette().Red, FontSize: 12.5}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.DetailsSaving(cx)
				}
				return locales.ModalSave(cx)
			}, adwButtonSuggested, submit),
		},
	})
}

func (a *App) leaveRoomDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	roomName := func() string {
		rid := a.leaveRoomTarget.Get()
		if rid == "" || a.store == nil {
			return ""
		}
		var name string
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[rid]; r != nil && r.Name != "" {
				name = r.Name
			}
		})
		if name == "" {
			return string(rid)
		}
		return name
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.leaveRoomTarget.Set("")
		errText.Set("")
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		rid := a.leaveRoomTarget.Get()
		if rid == "" {
			return
		}
		name := roomName()
		if a.matrix == nil {
			a.leaveRoomTarget.Set("")
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			err := a.matrix.LeaveRoom(context.Background(), rid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.leaveRoomTarget.Set("")
				a.showToast(locales.ModalLeftTarget(cx, name))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.leaveRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalLeaveRoomTitle(cx) },
		Width:     380,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							return locales.ModalLeaveRoomConfirm(cx, roomName())
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, Color: a.palette().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.palette().Red, FontSize: 12.5}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.DetailsLeaving(cx)
				}
				return locales.RoomLeave(cx)
			}, adwButtonDestructive, confirm),
		},
	})
}

func (a *App) pinnedMessagesDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.pinnedOpen.Set(false) }

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.pinnedOpen.Get() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalPinnedTitle(cx) },
		Width:     460,
		Height:    480,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						rid := a.selectedRoom.Get()
						pins, _ := a.splitRoomPins(rid)
						if len(pins) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModalNoPinned(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
										},
									},
								},
							}
						}
						canPin := a.canPinInRoom(rid)
						rows := make([]core.Node, 0, len(pins))
						for _, pm := range pins {
							item := pm
							var trailing core.Node
							if canPin {
								trailing = a.adwIconButtonFunc(cx, lucide.PinOff, func() string { return locales.ModalUnpinMessage(cx) }, nil, func() {
									a.togglePinMessage(cx, rid, item.EventID)
								})
							}
							rows = append(rows, core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Padding:    edgesXY(14, 10),
										Gap:        10,
										Hover:      &core.Style{Background: a.palette().HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										LabelFunc: func() string { return locales.ChatJumpToPinned(cx) },
										OnPress: func(core.PressEvent) {
											closeDialog()
											a.jumpToMessage(rid, item.EventID)
										},
										Style: core.Style{
											FlexGrow:   1,
											FlexShrink: core.Shrink(1),
											MinWidth:   core.Pt(0),
											Gap:        4,
											Cursor:     core.CursorPointer,
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        8,
												},
												Children: []core.Node{
													core.Show{
														When: func() bool { return item.Sender != "" },
														Then: func(cx *core.Scope) core.Node {
															return a.adwUserPill(cx, adwUserPillOptions{
																UserID:       func() id.UserID { return item.Sender },
																RoomID:       func() id.RoomID { return rid },
																FallbackName: func() string { return item.SenderName },
															})
														},
													},
													core.Show{
														When: func() bool { return !item.Timestamp.IsZero() },
														Then: func(tsCx *core.Scope) core.Node {
															ts := item.Timestamp.Local()
															return core.Text{
																ContentFunc: func() string { return locales.DateMonthDayTime(tsCx, ts) },
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 11.5, Color: a.palette().Overlay1}
																},
															}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string { return formatPinnedSnippet(locales.For(cx), item) },
												MaxLines:    2,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Text}
												},
											},
										},
									},
									trailing,
								},
							})
						}
						return core.View{
							Style:    core.Style{Padding: core.All(16)},
							Children: []core.Node{a.adwBoxedList(cx, rows...)},
						}
					}),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
		},
	})
}

// modalState holds the open state and targets of App dialogs.
type modalState struct {
	joinOpen         *core.Signal[bool]
	joinTarget       *core.Signal[string]
	joinVia          joinVia
	settingsOpen     *core.Signal[bool]
	settingsTab      *core.Signal[string]
	downloadsOpen    *core.Signal[bool]
	deleteTarget     *core.Signal[*state.Message]
	leaveRoomTarget  *core.Signal[id.RoomID]
	blockInviteRoom  *core.Signal[id.RoomID]
	msgPropsData     *core.Signal[*matrix.MessageSource]
	lightbox         *core.Signal[*lightboxTarget]
	detailsRoom      *core.Signal[id.RoomID]
	detailsData      *core.Signal[*matrix.RoomDetails]
	userDetailsID    *core.Signal[id.UserID]
	userDetailsData  *core.Signal[*matrix.UserDetails]
	saveEmojiTarget  *core.Signal[*saveEmojiTarget]
	pinnedOpen       *core.Signal[bool]
	inviteRoomTarget *core.Signal[id.RoomID]
	modActionTarget  *core.Signal[*moderationTarget]
	bannedRoomTarget *core.Signal[id.RoomID]
	reportTarget     *core.Signal[*reportTarget]
	ignoreTarget     *core.Signal[id.UserID]
	unignoringUser   *core.Signal[id.UserID]
}
