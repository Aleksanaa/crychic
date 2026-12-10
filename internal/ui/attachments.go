// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type mediaGridRow struct {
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
		TitleFunc: func() string { return locales.AttachTitle(cx) },
		Width:     460,
		Height:    540,
		Body:      a.attachmentsPaneBody(cx, func() core.Points { return 138 }),
	})
}

// attachmentsPaneBody builds the shared Images/Files content used in both the
// right sidebar and the narrow-window popup.
func (a *App) attachmentsPaneBody(cx *core.Scope, tileHeight func() core.Points) []core.Node {
	activeTab := core.NewSignal(cx, "media") // "media" or "files"

	type attachSnap struct {
		roomID id.RoomID
		rev    uint64
		media  []*state.Message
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
				if isViewerMessage(m) {
					out.media = append(out.media, m)
				} else if isAttachmentMessage(m) {
					out.files = append(out.files, m)
				}
			}
		})
		return out
	}, func(x, y attachSnap) bool {
		return x.roomID == y.roomID && x.rev == y.rev
	})

	mediaRows := func() []mediaGridRow {
		imgs := snapMemo.Get().media
		rows := make([]mediaGridRow, 0, (len(imgs)+2)/3)
		for i := 0; i < len(imgs); i += 3 {
			var r mediaGridRow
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

	tabButton := func(tabID string, label func() string, countFn func() int) core.Node {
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
						l := label()
						if c := countFn(); c > 0 {
							return locales.AttachTabCount(cx, l, strconv.Itoa(c))
						}
						return l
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
				tabButton("media", func() string { return locales.AttachTabMedia(cx) }, func() int { return len(snapMemo.Get().media) }),
				tabButton("files", func() string { return locales.AttachTabFiles(cx) }, func() int { return len(snapMemo.Get().files) }),
			},
		},
		// Content area
		core.Show{
			When: func() bool { return activeTab.Get() == "media" },
			Then: func(cx *core.Scope) core.Node {
				return core.Show{
					When: func() bool { return len(snapMemo.Get().media) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.Scroll{
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Style: core.Style{Padding: core.All(12), Gap: 6},
									Children: []core.Node{
										core.Each(mediaRows, func(r mediaGridRow) string { return r.key }, func(cx *core.Scope, rowAt func() mediaGridRow, _ func() int) core.Node {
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
								a.adwStatusPageFunc(cx, lucide.Image, func() string { return locales.AttachNoMediaTitle(cx) }, func() string { return locales.AttachNoMediaDesc(cx) }),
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
								a.adwStatusPageFunc(cx, lucide.FileText, func() string { return locales.AttachNoFilesTitle(cx) }, func() string { return locales.AttachNoFilesDesc(cx) }),
							},
						}
					},
				}
			},
		},
	}
}

func (a *App) attachmentImageTile(cx *core.Scope, msgAt func() *state.Message, tileHeight func() core.Points) core.Node {
	const tileMaxEdge = 320
	ref := func(size int) matrix.MediaRef {
		m := msgAt()
		switch {
		case m == nil || !a.mediaShown(m):
			return matrix.MediaRef{}
		case isVideoMessage(m):
			return videoThumbRef(m, size)
		}
		return matrix.MediaRef{
			MXC: m.MediaMXC, File: m.MediaFile, Use: matrix.MediaInline, Size: size,
			ThumbMXC: m.MediaThumbMXC, ThumbFile: m.MediaThumbFile,
		}
	}
	// The timeline's picture is good enough for a tile, so a cached one is
	// shown instead of fetching the tile's size.
	picture := a.trackMedia(cx, func() matrix.MediaRef { return ref(tileMaxEdge) }, func() matrix.MediaRef { return ref(inlineImageMaxEdge) })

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
			shown := func() bool { return a.mediaShown(msgAt()) }
			tile := core.View{
				LabelFunc: func() string {
					switch {
					case !shown():
						return locales.MediaShowHidden(cx)
					case isVideoMessage(msgAt()):
						return locales.AttachPlayVideoLabel(cx)
					}
					return locales.AttachViewImageLabel(cx)
				},
				OnPress: func(core.PressEvent) {
					if m := msgAt(); !a.mediaShown(m) {
						a.revealMedia(m)
						return
					}
					openLightbox()
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pct(100),
						Height:         core.Pt(tileHeight()),
						Position:       core.Relative,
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
						When: shown,
						Then: func(*core.Scope) core.Node {
							return picture.View(mediaViewSpec{
								Fit:      core.Cover,
								Style:    fillBox,
								Backdrop: func() bool { return true },
								Placeholder: func(*core.Scope) core.Node {
									if isVideoMessage(msgAt()) && !picture.Loading() {
										return core.Group{}
									}
									return nsui.Spinner{
										Size:      18,
										LineWidth: 2,
										Tint:      func() core.Color { return a.palette().Overlay1 },
									}
								},
							})
						},
						Else: a.hiddenMediaPlaceholder,
					},
					core.Show{
						When: func() bool { return shown() && isVideoMessage(msgAt()) },
						Then: func(*core.Scope) core.Node {
							return a.videoBadges(func() time.Duration {
								if m := msgAt(); m != nil {
									return m.MediaDuration
								}
								return 0
							}, 32)
						},
					},
				},
			}
			return a.adwContextMenu(
				core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				nil,
				tile,
				a.adwContextMenuItemFunc(func() *core.SVG {
					if isVideoMessage(msgAt()) {
						return lucide.Play()
					}
					return lucide.Maximize2()
				}, func() string {
					if isVideoMessage(msgAt()) {
						return locales.AttachPlayVideo(cx)
					}
					return locales.AttachViewImage(cx)
				}, openLightbox),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyImage(cx) }, func() {
					a.copyImageFromMessage(cx, msgAt())
				}),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if isSaved() {
						return locales.AttachOpenInApp(cx)
					}
					return locales.AttachDownload(cx)
				}, func() {
					a.startOrOpenAttachment(cx, msgAt())
				}),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
					if m := msgAt(); m != nil && m.Body != "" {
						cx.SetClipboard(m.Body)
						a.showToast(locales.AttachCopiedFileName(cx))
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
				return locales.AttachOpenInAppLower(cx)
			}
			if isDownloading() {
				return locales.AttachDownloadingLabel(cx)
			}
			return locales.AttachDownloadLabel(cx)
		},
		Tooltip: a.tooltipFunc(func() string {
			if isSaved() {
				return locales.AttachOpenInAppLower(cx)
			}
			if isDownloading() {
				return locales.AttachDownloading(cx)
			}
			return locales.AttachDownload(cx)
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
						ContentFunc: func() string { return attachmentTitle(locales.For(cx), msgAt()) },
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
										return locales.AttachDownloadingProgress(cx, formatByteSize(dl.Downloaded), formatByteSize(dl.Total), fmt.Sprintf("%.0f", dl.progressPct()))
									}
									return locales.AttachDownloading(cx)
								case downloadDone:
									if meta := attachmentMeta(locales.For(cx), msgAt()); meta != "" {
										return locales.AttachSavedWithMeta(cx, meta)
									}
									return locales.AttachSaved(cx)
								}
							}
							return attachmentMeta(locales.For(cx), msgAt())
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
				return locales.AttachOpenInApp(cx)
			}
			return locales.AttachDownload(cx)
		}, func() {
			a.startOrOpenAttachment(cx, msgAt())
		}),
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
			if m := msgAt(); m != nil && m.Body != "" {
				cx.SetClipboard(m.Body)
				a.showToast(locales.AttachCopiedFileName(cx))
			}
		}),
	)
}
