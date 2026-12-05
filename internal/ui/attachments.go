// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type imageGridRow struct {
	key  string
	msgs [3]*state.Message
}

// attachmentsDialog presents shared media in a popup dialog when the window is
// too narrow to show the right sidebar inline.
func (a *App) attachmentsDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "attachments" && !a.isWide() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "attachments" {
				a.rightPopup.Set("")
			}
		},
		Title:  "Attachments",
		Width:  460,
		Height: 540,
		Body:   a.attachmentsPaneBody(cx, func() core.Points { return 138 }),
	})
}

// attachmentsPaneBody builds the shared Images/Files content used in both the
// right sidebar and the narrow-window popup.
func (a *App) attachmentsPaneBody(cx *core.Scope, tileHeight func() core.Points) []core.Node {
	activeTab := core.NewSignal(cx, "images") // "images" or "files"

	type attachSnap struct {
		roomID id.RoomID
		rev    uint64
		images []*state.Message
		files  []*state.Message
	}

	snapMemo := core.NewMemoFunc(cx, func() attachSnap {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var out attachSnap
		out.roomID = rid
		if rid == "" {
			return out
		}
		a.store.WithRLock(func(st *state.Store) {
			out.rev = st.TimelineRev[rid]
			tl := st.Timelines[rid]
			for i := len(tl) - 1; i >= 0; i-- {
				m := tl[i]
				if m == nil || m.IsRedacted {
					continue
				}
				if isImageMessage(m) && !m.IsSticker {
					out.images = append(out.images, m)
				} else if isAttachmentMessage(m) {
					out.files = append(out.files, m)
				}
			}
		})
		return out
	}, func(x, y attachSnap) bool {
		return x.roomID == y.roomID && x.rev == y.rev
	})

	imageRows := func() []imageGridRow {
		imgs := snapMemo.Get().images
		rows := make([]imageGridRow, 0, (len(imgs)+2)/3)
		for i := 0; i < len(imgs); i += 3 {
			var r imageGridRow
			r.msgs[0] = imgs[i]
			r.key = string(imgs[i].EventID)
			if r.key == "" {
				r.key = string(imgs[i].MediaMXC)
			}
			if i+1 < len(imgs) {
				r.msgs[1] = imgs[i+1]
			}
			if i+2 < len(imgs) {
				r.msgs[2] = imgs[i+2]
			}
			rows = append(rows, r)
		}
		return rows
	}

	fileList := func() []*state.Message {
		return snapMemo.Get().files
	}

	tabButton := func(tabID, label string, countFn func() int) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) { activeTab.Set(tabID) },
			StyleFunc: func() core.Style {
				p := a.palette()
				selected := activeTab.Get() == tabID
				bg := core.Transparent
				if selected {
					bg = p.ActiveBG
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(30),
					CornerRadius:   7,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						if c := countFn(); c > 0 {
							return fmt.Sprintf("%s (%d)", label, c)
						}
						return label
					},
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Subtext0
						if activeTab.Get() == tabID {
							c = p.Text
						}
						return core.Style{
							FontSize:   13,
							FontWeight: core.FontWeightSemibold,
							Color:      c,
						}
					},
				},
			},
		}
	}

	return []core.Node{
		// Segmented Images / Files switcher
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					Gap:         4,
					Padding:     core.Edges{Left: 12, Top: 10, Right: 12, Bottom: 10},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: a.palette().Hairline,
				}
			},
			Children: []core.Node{
				tabButton("images", "Images", func() int { return len(snapMemo.Get().images) }),
				tabButton("files", "Files", func() int { return len(snapMemo.Get().files) }),
			},
		},
		// Content area
		core.Show{
			When: func() bool { return activeTab.Get() == "images" },
			Then: func(cx *core.Scope) core.Node {
				return core.Show{
					When: func() bool { return len(snapMemo.Get().images) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.Scroll{
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Style: core.Style{Padding: core.All(12), Gap: 6},
									Children: []core.Node{
										core.Each(imageRows, func(r imageGridRow) string { return r.key }, func(cx *core.Scope, rowAt func() imageGridRow, _ func() int) core.Node {
											return core.View{
												Style: core.Style{
													Direction: core.Row,
													Gap:       6,
												},
												Children: []core.Node{
													a.attachmentImageTile(cx, func() *state.Message { return rowAt().msgs[0] }, tileHeight),
													a.attachmentImageTile(cx, func() *state.Message { return rowAt().msgs[1] }, tileHeight),
													a.attachmentImageTile(cx, func() *state.Message { return rowAt().msgs[2] }, tileHeight),
												},
											}
										}),
									},
								},
							},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{
								a.adwStatusPage(cx, lucide.Image, "No Images", "Images shared in this room will appear here."),
							},
						}
					},
				}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.Show{
					When: func() bool { return len(snapMemo.Get().files) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.Scroll{
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Style: core.Style{Padding: core.All(8), Gap: 2},
									Children: []core.Node{
										core.Each(fileList, func(m *state.Message) string {
											if m.EventID != "" {
												return string(m.EventID)
											}
											return string(m.MediaMXC)
										}, func(cx *core.Scope, msgAt func() *state.Message, _ func() int) core.Node {
											return a.attachmentFileRow(cx, msgAt)
										}),
									},
								},
							},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{
								a.adwStatusPage(cx, lucide.FileText, "No Files", "Files shared in this room will appear here."),
							},
						}
					},
				}
			},
		},
	}
}

func (a *App) attachmentImageTile(cx *core.Scope, msgAt func() *state.Message, tileHeight func() core.Points) core.Node {
	const thumbEdge = 320
	res := core.NewResource(
		cx,
		func() (imageResourceKey, bool) {
			m := msgAt()
			if m == nil || m.MediaMXC == "" || a.matrix == nil {
				return imageResourceKey{}, false
			}
			if a.matrix.Media().PeekImage(m.MediaMXC, thumbEdge) != nil || a.matrix.Media().PeekImage(m.MediaMXC, 720) != nil {
				return imageResourceKey{}, false
			}
			return imageResourceKey{mxc: m.MediaMXC, encFile: m.MediaFile}, true
		},
		func(ctx context.Context, key imageResourceKey, _ core.ResourceInfo) (*image.RGBA, error) {
			return a.matrix.Media().FetchImage(ctx, key.mxc, key.encFile, thumbEdge)
		},
	)

	currentPixels := func() *image.RGBA {
		m := msgAt()
		if m == nil || m.MediaMXC == "" || a.matrix == nil {
			return nil
		}
		if rgba := a.matrix.Media().PeekImage(m.MediaMXC, thumbEdge); rgba != nil {
			return rgba
		}
		if rgba := a.matrix.Media().PeekImage(m.MediaMXC, 720); rgba != nil {
			return rgba
		}
		if rgba, ok := res.Get(); ok && rgba != nil {
			return rgba
		}
		return nil
	}

	return core.Show{
		When: func() bool { return msgAt() != nil },
		Then: func(cx *core.Scope) core.Node {
			openLightbox := func() {
				if m := msgAt(); m != nil {
					if a.rightPopup != nil && a.rightPopup.Get() != "" {
						a.rightPopup.Set("")
					}
					a.lightbox.Set(lightboxTargetFromMessage(m))
				}
			}
			isSaved := func() bool {
				m := msgAt()
				if m == nil || m.MediaMXC == "" {
					return false
				}
				dl, ok := a.downloadForMXC(m.MediaMXC)
				return ok && dl.Status == downloadDone && dl.Path != ""
			}
			tile := core.View{
				Label:   "View image",
				OnPress: func(core.PressEvent) { openLightbox() },
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pct(100),
						Height:         core.Pt(tileHeight()),
						CornerRadius:   8,
						Overflow:       core.Hidden,
						Background:     a.palette().CardBG,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Hover:          &core.Style{Opacity: core.Alpha(0.88)},
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return currentPixels() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.Image{
								SourceFunc: func() core.ImageSource {
									rgba := currentPixels()
									if rgba == nil {
										return core.ImageSource{}
									}
									return core.ImageSource{Pixels: rgba, Version: 1}
								},
								ResizeMode: core.Cover,
								Style: core.Style{
									Width:  core.Pct(100),
									Height: core.Pct(100),
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return nsui.Spinner{
								Size:      18,
								LineWidth: 2,
								Tint:      func() core.Color { return a.palette().Overlay1 },
							}
						},
					},
				},
			}
			return a.adwContextMenu(
				core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				nil,
				tile,
				a.adwContextMenuItem(lucide.Maximize2, "View Image", openLightbox),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if isSaved() {
						return "Open in Another App"
					}
					return "Download"
				}, func() {
					a.startOrOpenAttachment(cx, msgAt())
				}),
				a.adwContextMenuItem(lucide.Copy, "Copy File Name", func() {
					if m := msgAt(); m != nil && m.Body != "" {
						cx.SetClipboard(m.Body)
						a.showToast("Copied file name")
					}
				}),
			)
		},
		Else: func(cx *core.Scope) core.Node {
			// Invisible spacer to keep the last partial row aligned to 3 columns.
			return core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						Height:    core.Pt(tileHeight()),
					}
				},
			}
		},
	}
}

// attachmentFileRow renders a file/audio/video attachment in the exact inline
// file row style, without an outer card border.
func (a *App) attachmentFileRow(cx *core.Scope, msgAt func() *state.Message) core.Node {
	dlState := func() (downloadItem, bool) {
		m := msgAt()
		if m == nil {
			return downloadItem{}, false
		}
		return a.downloadForMXC(m.MediaMXC)
	}
	isDownloading := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadActive
	}
	isSaved := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadDone && dl.Path != ""
	}

	row := core.View{
		LabelFunc: func() string {
			if isSaved() {
				return "Open in another app"
			}
			if isDownloading() {
				return "Downloading attachment"
			}
			return "Download attachment"
		},
		Tooltip: a.tooltipFunc(func() string {
			if isSaved() {
				return "Open in another app"
			}
			if isDownloading() {
				return "Downloading..."
			}
			return "Download"
		}),
		OnPress: func(core.PressEvent) {
			a.startOrOpenAttachment(cx, msgAt())
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          12,
				Padding:      edgesXY(10, 9),
				CornerRadius: 10,
				Background:   core.Transparent,
				Hover:        &core.Style{Background: a.palette().HoverBG},
			}
		},
		Children: []core.Node{
			// Leading 36x36 neutral file-type icon
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(36),
						Height:         core.Pt(36),
						FlexShrink:     core.NoShrink,
						CornerRadius:   8,
						Background:     a.palette().HoverBG,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG {
							if m := msgAt(); m != nil {
								switch m.MsgType {
								case string(event.MsgAudio):
									return lucide.Music()
								case string(event.MsgVideo):
									return lucide.Film()
								}
							}
							return lucide.FileText()
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 17, Color: a.palette().Subtext1}
						},
					},
				},
			},
			// Filename + metadata / live download progress
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return attachmentTitle(msgAt()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if dl, ok := dlState(); ok {
								switch dl.Status {
								case downloadActive:
									if dl.Total > 0 {
										return fmt.Sprintf("Downloading %s / %s (%.0f%%)", formatByteSize(dl.Downloaded), formatByteSize(dl.Total), dl.progressPct())
									}
									return "Downloading..."
								case downloadDone:
									if meta := attachmentMeta(msgAt()); meta != "" {
										return "Saved · " + meta
									}
									return "Saved"
								}
							}
							return attachmentMeta(msgAt())
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							p := a.palette()
							c := p.Subtext0
							if isDownloading() {
								c = p.Blue
							}
							return core.Style{FontSize: 11.5, Color: c}
						},
					},
				},
			},
			// Trailing download / live progress ring / open-in-another-app icon
			core.View{
				Style: core.Style{
					Width:          core.Pt(28),
					Height:         core.Pt(28),
					FlexShrink:     core.NoShrink,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Show{
						When: isDownloading,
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
								Size:      18,
								LineWidth: 2.2,
								Tint:      func() core.Color { return a.palette().Blue },
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: isSaved,
								Then: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.ExternalLink(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 15, Color: a.palette().Text}
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Download(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 15, Color: a.palette().Subtext1}
										},
									}
								},
							}
						},
					},
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		a.adwContextMenuItemFunc(lucide.Download, func() string {
			if isSaved() {
				return "Open in Another App"
			}
			return "Download"
		}, func() {
			a.startOrOpenAttachment(cx, msgAt())
		}),
		a.adwContextMenuItem(lucide.Copy, "Copy File Name", func() {
			if m := msgAt(); m != nil && m.Body != "" {
				cx.SetClipboard(m.Body)
				a.showToast("Copied file name")
			}
		}),
	)
}
