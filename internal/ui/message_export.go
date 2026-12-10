// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"crychic/internal/locales"
	"crychic/internal/state"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

type messageExportGroup struct {
	Key       string
	HasAvatar bool
	Head      chatHeadSnapshot
	Rows      []chatRowSnapshot
	DateLabel string
}

type messageExportJob struct {
	RoomID        id.RoomID
	RoomName      string
	RoomAbbr      string
	RoomAvatarMXC id.ContentURIString
	RoomColorIdx  int
	DateSummary   string
	Groups        []messageExportGroup
	Filename      string
}

func sameLocalCalendarDay(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return false
	}
	la, lb := a.Local(), b.Local()
	return la.Year() == lb.Year() && la.Month() == lb.Month() && la.Day() == lb.Day()
}

// buildExportMessageGroups compiles the selected messages into standalone
// message groups for image export. Grouping is recomputed from scratch so a
// selected continuation message regains its avatar and header, and any gap of
// unselected messages between two selected messages breaks grouping.
func buildExportMessageGroups(tl []*state.Message, selected map[id.EventID]bool) []messageExportGroup {
	if len(tl) == 0 || len(selected) == 0 {
		return nil
	}

	var groups []messageExportGroup
	var (
		headSender id.UserID
		headTS     time.Time
		lastOrig   = -2
		lastDay    time.Time
		seenFirst  bool
	)

	for i, m := range tl {
		if m == nil || m.EventID == "" || !selected[m.EventID] {
			continue
		}

		msg := cloneMessageSnapshot(m)
		key := chatMessageKey(msg)
		if key == "" {
			key = fmt.Sprintf("export-%d", i)
		}

		dateLabel := ""
		if !msg.Timestamp.IsZero() {
			if seenFirst && !sameLocalCalendarDay(lastDay, msg.Timestamp) {
				dateLabel = msg.Timestamp.Local().Format("2006-01-02")
			}
			lastDay = msg.Timestamp
			seenFirst = true
		}

		if msg.IsStatus {
			headSender = ""
			headTS = time.Time{}
			lastOrig = i
			groups = append(groups, messageExportGroup{
				Key:       key,
				HasAvatar: false,
				DateLabel: dateLabel,
				Rows: []chatRowSnapshot{{
					Key:  key,
					Kind: chatRowStatus,
					Msg:  msg,
				}},
			})
			continue
		}

		canCompact := len(groups) > 0 &&
			lastOrig == i-1 &&
			dateLabel == "" &&
			canCompactChatMessage(msg, headSender, headTS)

		if canCompact {
			lastOrig = i
			g := &groups[len(groups)-1]
			g.Rows = append(g.Rows, chatRowSnapshot{
				Key:     key,
				Kind:    chatRowMessage,
				Compact: true,
				Msg:     msg,
			})
			continue
		}

		headSender = msg.Sender
		headTS = msg.Timestamp
		lastOrig = i
		groups = append(groups, messageExportGroup{
			Key:       key,
			HasAvatar: true,
			DateLabel: dateLabel,
			Head:      snapshotChatHead(chatRow{Key: key, Msg: msg}),
			Rows: []chatRowSnapshot{{
				Key:     key,
				Kind:    chatRowMessage,
				Compact: false,
				Msg:     msg,
			}},
		})
	}
	return groups
}

func formatExportDateSummary(msgs []*state.Message) string {
	var first, last time.Time
	for _, m := range msgs {
		if m == nil || m.Timestamp.IsZero() {
			continue
		}
		if first.IsZero() {
			first = m.Timestamp
		}
		last = m.Timestamp
	}
	if first.IsZero() {
		return ""
	}
	d1 := first.Local().Format("2006-01-02")
	d2 := last.Local().Format("2006-01-02")
	if d1 == d2 {
		return d1
	}
	return d1 + " - " + d2
}

func sanitizeExportFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "messages"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		case r < 0x20:
			continue
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "messages"
	}
	if runes := []rune(out); len(runes) > 40 {
		out = string(runes[:40])
	}
	return out
}

func (a *App) startExportSelectedMessagesImage(cx *core.Scope) {
	if a.exportJob == nil || a.exportJob.GetUntracked() != nil {
		return
	}
	rid := a.selectedRoom.GetUntracked()
	if rid == "" || a.selectedMsgs == nil {
		return
	}
	sel := a.selectedMsgs.GetUntracked()
	if len(sel) == 0 {
		return
	}

	var (
		tl        []*state.Message
		roomName  string
		roomAbbr  string
		roomMXC   id.ContentURIString
		roomColor int
	)
	a.store.WithRLock(func(st *state.Store) {
		tl = append([]*state.Message(nil), st.Timelines[rid]...)
		if r := st.Rooms[rid]; r != nil {
			roomName = r.Name
			roomAbbr = r.Abbr
			roomMXC = r.AvatarMXC
			roomColor = r.ColorIndex
		}
	})
	if roomName == "" {
		roomName = string(rid)
	}
	if roomAbbr == "" {
		if runes := []rune(roomName); len(runes) > 0 {
			roomAbbr = strings.ToUpper(string(runes[:1]))
		}
	}

	groups := buildExportMessageGroups(tl, sel)
	if len(groups) == 0 {
		return
	}

	var selectedList []*state.Message
	for _, g := range groups {
		for _, r := range g.Rows {
			if r.Msg != nil {
				selectedList = append(selectedList, r.Msg)
			}
		}
	}

	job := &messageExportJob{
		RoomID:        rid,
		RoomName:      roomName,
		RoomAbbr:      roomAbbr,
		RoomAvatarMXC: roomMXC,
		RoomColorIdx:  roomColor,
		DateSummary:   formatExportDateSummary(selectedList),
		Groups:        groups,
		Filename:      fmt.Sprintf("%s-%s.png", sanitizeExportFilename(roomName), time.Now().Format("20060102-150405")),
	}

	// Exit selection mode so messageRow renders cleanly without checkboxes or selection tint.
	a.clearMessageSelection()
	a.exportJob.Set(job)
}

func stitchExportPNGSlices(slices [][]byte) ([]byte, int, int, error) {
	if len(slices) == 0 {
		return nil, 0, 0, fmt.Errorf("no captured slices")
	}
	if len(slices) == 1 {
		cfg, err := png.DecodeConfig(bytes.NewReader(slices[0]))
		if err != nil {
			return nil, 0, 0, err
		}
		return slices[0], cfg.Width, cfg.Height, nil
	}

	imgs := make([]image.Image, 0, len(slices))
	width := 0
	totalH := 0
	for _, data := range slices {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, 0, 0, err
		}
		b := img.Bounds()
		if b.Dx() > width {
			width = b.Dx()
		}
		totalH += b.Dy()
		imgs = append(imgs, img)
	}
	if width <= 0 || totalH <= 0 {
		return nil, 0, 0, fmt.Errorf("empty stitched image")
	}

	out := image.NewRGBA(image.Rect(0, 0, width, totalH))
	y := 0
	for _, img := range imgs {
		b := img.Bounds()
		dst := image.Rect(0, y, b.Dx(), y+b.Dy())
		draw.Draw(out, dst, img, b.Min, draw.Src)
		y += b.Dy()
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), width, totalH, nil
}

func (a *App) messageExportOverlay(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.exportJob != nil && a.exportJob.Get() != nil },
		Then: func(ovCx *core.Scope) core.Node {
			job := a.exportJob.GetUntracked()
			if job == nil {
				return nil
			}

			highlighter := highlight.New(ovCx)
			viewportRef := &core.Ref{}

			winSize := core.NewSignal(ovCx, core.Size{Width: 960, Height: 640})
			sliceH := core.NewSignal[core.Points](ovCx, 560)
			scrollOffset := core.NewSignal[core.Points](ovCx, 0)

			var (
				cardH      core.Points
				started    bool
				cancelled  bool
				settle     *time.Timer
				sliceTimer *time.Timer
			)

			ovCx.Cleanup(func() {
				cancelled = true
				if settle != nil {
					settle.Stop()
				}
				if sliceTimer != nil {
					sliceTimer.Stop()
				}
			})

			failExport := func() {
				if cancelled {
					return
				}
				a.exportJob.Set(nil)
				a.showToast(locales.MsgSelectExportFailed(ovCx))
			}

			finishExport := func(captured [][]byte) {
				go func() {
					pngBytes, w, h, err := stitchExportPNGSlices(captured)
					if err != nil {
						ovCx.Post(failExport)
						return
					}
					f, err := os.CreateTemp("", "crychic-export-*.png")
					if err != nil {
						ovCx.Post(failExport)
						return
					}
					path := f.Name()
					if _, err := f.Write(pngBytes); err != nil {
						_ = f.Close()
						_ = os.Remove(path)
						ovCx.Post(failExport)
						return
					}
					if err := f.Close(); err != nil {
						_ = os.Remove(path)
						ovCx.Post(failExport)
						return
					}
					ovCx.Post(func() {
						if cancelled {
							_ = os.Remove(path)
							return
						}
						a.exportJob.Set(nil)
						a.lightbox.Set(&lightboxTarget{
							RoomID:    job.RoomID,
							LocalPath: path,
							Filename:  filepath.Base(job.Filename),
							MIME:      "image/png",
							Size:      int64(len(pngBytes)),
							Width:     w,
							Height:    h,
							Timestamp: time.Now(),
						})
					})
				}()
			}

			type captureSlice struct {
				offset core.Points
				height core.Points
			}

			beginCapture := func() {
				if cancelled || started || cardH <= 0 {
					return
				}
				started = true

				ws := winSize.GetUntracked()
				maxH := core.Points(math.Floor(float64(ws.Height - exportCardMarginY)))
				if maxH < 200 {
					maxH = 200
				}
				totalH := core.Points(math.Ceil(float64(cardH)))
				if totalH > exportCardMaxHeight {
					totalH = exportCardMaxHeight
				}

				var plan []captureSlice
				for off := core.Points(0); off < totalH; {
					h := totalH - off
					if h > maxH {
						h = maxH
					}
					plan = append(plan, captureSlice{offset: off, height: h})
					off += h
				}

				captured := make([][]byte, 0, len(plan))
				var captureAt func(idx int)
				captureAt = func(idx int) {
					if cancelled {
						return
					}
					if idx >= len(plan) {
						finishExport(captured)
						return
					}
					s := plan[idx]
					scrollOffset.Set(s.offset)
					sliceH.Set(s.height)
					if sliceTimer != nil {
						sliceTimer.Stop()
					}
					sliceTimer = time.AfterFunc(60*time.Millisecond, func() {
						ovCx.Post(func() {
							if cancelled {
								return
							}
							ovCx.Capture(viewportRef, func(pngBytes []byte, err error) {
								if cancelled {
									return
								}
								if err != nil || len(pngBytes) == 0 {
									failExport()
									return
								}
								captured = append(captured, pngBytes)
								captureAt(idx + 1)
							})
						})
					})
				}
				captureAt(0)
			}

			scheduleStart := func() {
				if cancelled || started || cardH <= 0 {
					return
				}
				if settle != nil {
					settle.Stop()
				}
				settle = time.AfterFunc(120*time.Millisecond, func() {
					ovCx.Post(beginCapture)
				})
			}

			cardWidth := func() core.Points {
				w := core.Points(math.Floor(float64(winSize.Get().Width - exportCardMarginX)))
				if w > exportCardMaxWidth {
					w = exportCardMaxWidth
				}
				if w < exportCardMinWidth {
					w = exportCardMinWidth
				}
				return w
			}

			groupNodes := make([]core.Node, 0, len(job.Groups))
			for _, grp := range job.Groups {
				g := grp
				if g.DateLabel != "" {
					dateText := g.DateLabel
					groupNodes = append(groupNodes, core.View{
						Style: core.Style{
							Width:          core.Pct(100),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Padding:        edgesXY(16, 8),
							FlexShrink:     core.NoShrink,
						},
						Children: []core.Node{
							core.Text{
								Content:  dateText,
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   11.5,
										FontWeight: core.FontWeightMedium,
										Color:      a.palette().Overlay1,
									}
								},
							},
						},
					})
				}

				avatarTop := core.NewSignal(ovCx, messageRowPadTop+messageAvatarMarginTop)
				head := g.Head
				headFn := func() chatHeadSnapshot { return head }

				rowNodes := make([]core.Node, 0, len(g.Rows))
				for _, rowSnap := range g.Rows {
					rs := rowSnap
					rowSlot := &chatRowSlot{sig: core.NewSignalFunc(ovCx, rs, chatRowSnapshotEqual)}
					rowKey := rs.Key
					onHeadBodyLayout := func(y core.Points) {
						if rowKey != head.HeadKey {
							return
						}
						if top := y + messageAvatarMarginTop; avatarTop.GetUntracked() != top {
							avatarTop.Set(top)
						}
					}
					rowNodes = append(rowNodes, a.messageRow(ovCx, rowSlot, highlighter, onHeadBodyLayout))
				}

				groupChildren := rowNodes
				if g.HasAvatar {
					groupChildren = append(groupChildren, a.messageGroupAvatarGutter(ovCx, avatarTop, "", headFn))
				}

				groupNodes = append(groupNodes, core.View{
					Style: core.Style{
						Width:      core.Pct(100),
						FlexShrink: core.NoShrink,
						Position:   core.Relative,
					},
					Children: groupChildren,
				})
			}

			header := core.View{
				Style: core.Style{
					Width:      core.Pct(100),
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        10,
							Width:      core.Pct(100),
							Padding:    core.Edges{Top: 14, Bottom: 12, Left: 20, Right: 20},
						},
						Children: []core.Node{
							a.adwAvatar(
								ovCx,
								func() id.ContentURIString { return job.RoomAvatarMXC },
								func() string { return job.RoomAbbr },
								func() int { return job.RoomColorIdx },
								24, 999, 11,
							),
							core.Text{
								Content:       job.RoomName,
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   14,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().Text,
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
									}
								},
							},
							core.Show{
								When: func() bool { return job.DateSummary != "" },
								Then: func(dateCx *core.Scope) core.Node {
									return core.Text{
										Content:  job.DateSummary,
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   11.5,
												Color:      a.palette().Overlay1,
												FlexShrink: core.NoShrink,
											}
										},
									}
								},
							},
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:      core.Pct(100),
								Height:     core.Pt(1),
								Background: a.palette().Surface0,
							}
						},
					},
				},
			}

			card := core.View{
				OnLayout: func(b core.Bounds) {
					if h := core.Points(math.Ceil(float64(b.Size.Height))); h > 0 && h != cardH {
						cardH = h
						scheduleStart()
					}
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Position:   core.Absolute,
						Left:       core.Pt(0),
						Right:      core.Pt(0),
						Top:        core.Pt(-scrollOffset.Get()),
						Background: a.palette().ViewBG,
						Padding:    core.Edges{Bottom: 12},
					}
				},
				Children: append([]core.Node{header}, groupNodes...),
			}

			return core.View{
				TestID: "message-export-overlay",
				OnLayout: func(b core.Bounds) {
					if b.Size.Width > 0 && b.Size.Height > 0 {
						prev := winSize.GetUntracked()
						if prev != b.Size {
							winSize.Set(b.Size)
							if !started {
								maxH := core.Points(math.Floor(float64(b.Size.Height - exportCardMarginY)))
								if maxH < 200 {
									maxH = 200
								}
								sliceH.Set(maxH)
							}
						}
					}
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Position:   core.Absolute,
						Top:        core.Pt(0),
						Left:       core.Pt(0),
						Right:      core.Pt(0),
						Bottom:     core.Pt(0),
						Background: core.RGBA(0x000000, 0.55),
					}
				},
				Children: []core.Node{
					core.View{
						Ref: viewportRef,
						StyleFunc: func() core.Style {
							ws := winSize.Get()
							w := cardWidth()
							h := sliceH.Get()
							left := core.Points(math.Floor(max(float64(ws.Width-w)/2, 0)))
							top := core.Points(math.Floor(max(float64(ws.Height-h)/2, 0)))
							return core.Style{
								Position:   core.Absolute,
								Left:       core.Pt(left),
								Top:        core.Pt(top),
								Width:      core.Pt(w),
								Height:     core.Pt(h),
								Overflow:   core.Hidden,
								Background: a.palette().ViewBG,
							}
						},
						Children: []core.Node{card},
					},
				},
			}
		},
	}
}
