// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type downloadStatus uint8

const (
	downloadActive downloadStatus = iota
	downloadDone
	downloadFailed
)

type downloadItem struct {
	MXC           id.ContentURIString
	Filename      string
	MIME          string
	Path          string
	RoomID        id.RoomID
	RoomName      string
	RoomAbbr      string
	RoomAvatarMXC id.ContentURIString
	RoomColorIdx  int
	Downloaded    int64
	Total         int64
	Status        downloadStatus
	Error         string
}

func (d downloadItem) progressPct() float32 {
	if d.Total <= 0 {
		return 0
	}
	pct := float32(d.Downloaded) * 100 / float32(d.Total)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (a *App) bumpDownloads() {
	if a.dlRev != nil {
		a.dlRev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (a *App) downloadForMXC(mxc id.ContentURIString) (downloadItem, bool) {
	if mxc == "" {
		return downloadItem{}, false
	}
	if a.dlRev != nil {
		_ = a.dlRev.Get()
	}
	a.dlMu.RLock()
	defer a.dlMu.RUnlock()
	for _, it := range a.downloads {
		if it.MXC == mxc {
			return it, true
		}
	}
	return downloadItem{}, false
}

func (a *App) activeDownloadSummary() (active int, pct float32, indeterminate bool) {
	if a.dlRev != nil {
		_ = a.dlRev.Get()
	}
	a.dlMu.RLock()
	defer a.dlMu.RUnlock()
	var sumDown, sumTotal int64
	allKnown := true
	for _, it := range a.downloads {
		if it.Status == downloadActive {
			active++
			sumDown += it.Downloaded
			if it.Total > 0 {
				sumTotal += it.Total
			} else {
				allKnown = false
			}
		}
	}
	if active == 0 {
		return 0, 0, false
	}
	if !allKnown || sumTotal <= 0 {
		return active, 0, true
	}
	p := float32(sumDown) * 100 / float32(sumTotal)
	if p > 100 {
		p = 100
	}
	return active, p, false
}

func (a *App) listDownloads() []downloadItem {
	if a.dlRev != nil {
		_ = a.dlRev.Get()
	}
	a.dlMu.RLock()
	out := make([]downloadItem, len(a.downloads))
	copy(out, a.downloads)
	a.dlMu.RUnlock()
	return out
}

func (a *App) upsertDownload(it downloadItem) {
	a.dlMu.Lock()
	found := false
	for i := range a.downloads {
		if a.downloads[i].MXC == it.MXC {
			a.downloads[i] = it
			found = true
			break
		}
	}
	if !found {
		// Prepend newest download to top of list.
		a.downloads = append([]downloadItem{it}, a.downloads...)
	}
	a.dlMu.Unlock()
	a.bumpDownloads()
}

func (a *App) removeDownload(mxc id.ContentURIString) {
	a.dlMu.Lock()
	for i := range a.downloads {
		if a.downloads[i].MXC == mxc {
			a.downloads = append(a.downloads[:i], a.downloads[i+1:]...)
			break
		}
	}
	a.dlMu.Unlock()
	a.bumpDownloads()
}

func (a *App) clearFinishedDownloads() {
	a.dlMu.Lock()
	kept := a.downloads[:0]
	for _, it := range a.downloads {
		if it.Status == downloadActive {
			kept = append(kept, it)
		}
	}
	a.downloads = kept
	a.dlMu.Unlock()
	a.bumpDownloads()
}

func (a *App) openSavedFile(cx *core.Scope, path, mime string) {
	cx.OpenFile(core.SharedFile{Path: path, MIME: mime}, func(opened bool, err error) {
		if err != nil {
			a.showToast("Could not open file: " + err.Error())
		} else if !opened {
			a.showToast("No application available to open this file")
		}
	})
}

func (a *App) startOrOpenAttachment(cx *core.Scope, m *state.Message) {
	if !isAttachmentMessage(m) || a.matrix == nil {
		return
	}
	mxc := m.MediaMXC
	if dl, ok := a.downloadForMXC(mxc); ok {
		if dl.Status == downloadActive {
			return
		}
		if dl.Status == downloadDone && dl.Path != "" {
			if _, err := os.Stat(dl.Path); err == nil {
				a.openSavedFile(cx, dl.Path, dl.MIME)
				return
			}
			a.removeDownload(mxc)
		}
	}

	name := attachmentTitle(m)
	encFile := m.MediaFile
	mime := m.MediaMime
	expected := m.MediaSize

	var roomName, roomAbbr string
	var roomAvatar id.ContentURIString
	var roomColor int
	a.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[m.RoomID]; ok {
			roomName = r.Name
			roomAbbr = r.Abbr
			roomAvatar = r.AvatarMXC
			roomColor = r.ColorIndex
		}
	})
	if roomName == "" {
		roomName = string(m.RoomID)
		roomAbbr = state.AbbrFor(roomName)
		roomColor = state.ColorIndexFor(roomName)
	}

	baseItem := downloadItem{
		MXC:           mxc,
		Filename:      name,
		MIME:          mime,
		RoomID:        m.RoomID,
		RoomName:      roomName,
		RoomAbbr:      roomAbbr,
		RoomAvatarMXC: roomAvatar,
		RoomColorIdx:  roomColor,
		Total:         expected,
		Status:        downloadActive,
	}
	a.upsertDownload(baseItem)

	go func() {
		saved, err := a.matrix.Media().DownloadAttachment(
			context.Background(),
			mxc,
			encFile,
			name,
			"",
			expected,
			func(downloaded, total int64) {
				cx.Post(func() {
					cur := baseItem
					cur.Downloaded = downloaded
					cur.Total = total
					cur.Status = downloadActive
					a.upsertDownload(cur)
				})
			},
		)
		cx.Post(func() {
			if err != nil {
				cur := baseItem
				cur.Status = downloadFailed
				cur.Error = err.Error()
				a.upsertDownload(cur)
				a.showToast("Download failed: " + err.Error())
				return
			}
			finalSize := expected
			if info, statErr := os.Stat(saved); statErr == nil {
				finalSize = info.Size()
			}
			cur := baseItem
			cur.Filename = filepath.Base(saved)
			cur.Path = saved
			cur.Downloaded = finalSize
			cur.Total = finalSize
			cur.Status = downloadDone
			a.upsertDownload(cur)
			a.showToast("Saved " + filepath.Base(saved))
		})
	}()
}

// downloadsDialog presents active and completed file downloads in a popup panel.
func (a *App) downloadsDialog(cx *core.Scope) core.Node {
	hasFinished := func() bool {
		for _, it := range a.listDownloads() {
			if it.Status != downloadActive {
				return true
			}
		}
		return false
	}

	return nsui.Dialog{
		Open: a.downloadsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.downloadsOpen.Set(open)
		},
		Label: "Downloads",
		Bare:  true,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:       core.Pt(420),
				Height:      core.Pt(460),
				Direction:   core.Column,
				Background:  p.SidebarBG,
				BorderColor: p.CardBorder,
			}
		},
		Children: []core.Node{
			// Header bar: Title + Clear + Close
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(48),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 8},
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: "Downloads",
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   14.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.Show{
								When: hasFinished,
								Then: func(cx *core.Scope) core.Node {
									return a.adwCompactButton(cx, func() string { return "Clear" }, adwButtonRegular, func() {
										a.clearFinishedDownloads()
									})
								},
							},
							a.adwIconButton(cx, lucide.X, "Close", nil, func() {
								a.downloadsOpen.Set(false)
							}),
						},
					},
				},
			},

			// Scrollable download list or empty state
			core.Show{
				When: func() bool { return len(a.listDownloads()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Padding: core.All(12), Gap: 8},
								Children: []core.Node{
									core.Each(a.listDownloads, func(it downloadItem) id.ContentURIString { return it.MXC }, func(cx *core.Scope, item func() downloadItem, _ func() int) core.Node {
										return a.downloadRow(cx, item)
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
							a.adwStatusPage(cx, lucide.Download, "No Downloads", "Files you download from rooms will appear here."),
						},
					}
				},
			},
		},
	}
}

func (a *App) downloadRow(cx *core.Scope, item func() downloadItem) core.Node {
	statusSubtitle := func() string {
		it := item()
		switch it.Status {
		case downloadActive:
			if it.Total > 0 {
				return fmt.Sprintf("%s / %s (%.0f%%)", formatByteSize(it.Downloaded), formatByteSize(it.Total), it.progressPct())
			}
			if it.Downloaded > 0 {
				return formatByteSize(it.Downloaded)
			}
			return "Downloading..."
		case downloadFailed:
			if it.Error != "" {
				return it.Error
			}
			return "Download failed"
		default:
			if it.Total > 0 {
				return formatByteSize(it.Total) + " · Saved"
			}
			return "Saved"
		}
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Padding:      edgesXY(12, 10),
				CornerRadius: 10,
				Background:   p.CardBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
			}
		},
		Children: []core.Node{
			// File icon badge
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:          core.Pt(34),
						Height:         core.Pt(34),
						CornerRadius:   8,
						Background:     p.AccentSoft,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.FileText(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 16, Color: a.palette().Blue}
						},
					},
				},
			},
			// Filename + "From <room icon> <room name>" + live progress / status
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Filename },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Show{
						When: func() bool { return item().RoomName != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								OnPress: func(core.PressEvent) {
									if rid := item().RoomID; rid != "" {
										a.selectRoom(rid)
										a.downloadsOpen.Set(false)
									}
								},
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        5,
								},
								Children: []core.Node{
									core.Text{
										Content: "From",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 11.5, Color: a.palette().Overlay1}
										},
									},
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return item().RoomAvatarMXC },
										func() string { return item().RoomAbbr },
										func() int { return item().RoomColorIdx },
										15, 999, 8.5,
									),
									core.Text{
										ContentFunc: func() string { return item().RoomName },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:   1,
												MinWidth:   core.Pt(0),
												FontSize:   11.5,
												FontWeight: core.FontWeightMedium,
												Color:      a.palette().Subtext1,
											}
										},
									},
								},
							}
						},
					},
					core.Text{
						ContentFunc: statusSubtitle,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							p := a.palette()
							c := p.Subtext0
							if item().Status == downloadFailed {
								c = p.Red
							}
							return core.Style{FontSize: 11.5, Color: c}
						},
					},
				},
			},
			// Trailing controls: ProgressRing while active, Open + Show in folder when done
			core.Show{
				When: func() bool { return item().Status == downloadActive },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							nsui.ProgressRing{
								Value:         func() float32 { return item().progressPct() },
								Indeterminate: func() bool { return item().Total <= 0 },
								Size:          20,
								LineWidth:     2.2,
								Tint:          func() core.Color { return a.palette().Blue },
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return item().Status == downloadDone && item().Path != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
								Children: []core.Node{
									a.adwIconButton(cx, lucide.ExternalLink, "Open in another app", nil, func() {
										it := item()
										a.openSavedFile(cx, it.Path, it.MIME)
									}),
									a.adwIconButton(cx, lucide.FolderOpen, "Show in folder", nil, func() {
										it := item()
										if dir := filepath.Dir(it.Path); dir != "" {
											a.openSavedFile(cx, dir, "")
										}
									}),
								},
							}
						},
					}
				},
			},
		},
	}
}
