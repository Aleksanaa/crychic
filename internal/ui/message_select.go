// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) hasSelectedMessages() bool {
	return a.selectionActive != nil && a.selectionActive.Get()
}

// messageContentPointerEvents keeps a message row's content (reply preview,
// sender, body, attachments) from taking the pointer in selection mode, so
// clicks and right-clicks anywhere on the row reach the selection overlay or
// the message's own context menu instead of the entity underneath.
func (a *App) messageContentPointerEvents() core.PointerEvents {
	if a.hasSelectedMessages() {
		return core.PointerEventsNone
	}
	return core.PointerEventsAuto
}

func (a *App) setSelectedMessages(next map[id.EventID]bool) {
	if a.selectedMsgs != nil {
		a.selectedMsgs.Set(next)
	}
	if a.selectionActive != nil {
		a.selectionActive.Set(len(next) > 0)
	}
}

func (a *App) isMessageSelected(evID id.EventID) bool {
	if evID == "" || a.selectedMsgs == nil {
		return false
	}
	return a.selectedMsgs.Get()[evID]
}

func (a *App) selectedMessageCount() int {
	if a.selectedMsgs == nil {
		return 0
	}
	return len(a.selectedMsgs.Get())
}

func (a *App) clearMessageSelection() {
	a.selectAnchor = ""
	a.selectDownAnchor = ""
	a.selectPendingAnchor = ""
	a.selectDragActive = false
	a.selectDragValue = false
	a.selectDragBase = nil
	a.stopSelectionAutoScroll()
	if a.selectedMsgs != nil && len(a.selectedMsgs.GetUntracked()) > 0 {
		a.setSelectedMessages(nil)
	} else if a.selectionActive != nil && a.selectionActive.GetUntracked() {
		a.selectionActive.Set(false)
	}
}

func (a *App) toggleMessageSelection(evID id.EventID) {
	if evID == "" || a.selectedMsgs == nil {
		return
	}
	a.selectDragActive = false
	a.selectDragBase = nil
	cur := a.selectedMsgs.GetUntracked()
	next := make(map[id.EventID]bool, len(cur)+1)
	maps.Copy(next, cur)
	if next[evID] {
		delete(next, evID)
	} else {
		next[evID] = true
		a.selectAnchor = evID
	}
	if len(next) == 0 {
		a.clearMessageSelection()
		return
	}
	a.setSelectedMessages(next)
}

func (a *App) startMessageSelection(cx *core.Scope, evID id.EventID) {
	if evID == "" || a.selectedMsgs == nil {
		return
	}
	if cx != nil {
		cx.ClearTextSelection()
	}
	a.selectAnchor = evID
	a.selectDragActive = false
	a.selectDragBase = nil
	a.setSelectedMessages(map[id.EventID]bool{evID: true})
}

// beginSelectionDrag starts a press-and-drag selection gesture in selection
// mode. Toggling an unselected message paints selection ON across dragged rows;
// toggling an already-selected message paints selection OFF.
func (a *App) beginSelectionDrag(roomID id.RoomID, evID id.EventID) {
	if evID == "" || a.selectedMsgs == nil {
		return
	}
	cur := a.selectedMsgs.GetUntracked()
	base := make(map[id.EventID]bool, len(cur))
	maps.Copy(base, cur)

	a.selectAnchor = evID
	a.selectDragActive = true
	a.selectDragValue = !base[evID]
	a.selectDragBase = base
	a.applySelectionDragRange(roomID, evID)
}

func (a *App) endSelectionDrag() {
	a.selectDownAnchor = ""
	a.selectPendingAnchor = ""
	a.selectDragActive = false
	a.selectDragBase = nil
	a.stopSelectionAutoScroll()
	if a.selectedMsgs != nil && len(a.selectedMsgs.GetUntracked()) == 0 {
		a.clearMessageSelection()
	}
}

func (a *App) stopSelectionAutoScroll() {
	a.selectScrollSpeed = 0
	a.selectScrollGen++
}

// updateSelectionEdgeScroll starts, adjusts, or stops smooth edge
// auto-scrolling when the user holds left-click near the top or bottom margin
// of the timeline during multi-message drag selection.
func (a *App) updateSelectionEdgeScroll(cx *core.Scope, localY, viewportH core.Points, pressed core.MouseButton) {
	if !a.selectDragActive {
		if a.selectScrollSpeed != 0 {
			a.stopSelectionAutoScroll()
		}
		return
	}
	if pressed != core.MouseButtonLeft {
		a.endSelectionDrag()
		return
	}
	const (
		edgeMargin core.Points = 48
		minStep    core.Points = 4
		maxStep    core.Points = 18
	)
	var speed core.Points
	if viewportH > 0 {
		if localY < edgeMargin {
			ratio := min((edgeMargin-localY)/edgeMargin, 1.5)
			speed = -(minStep + (maxStep-minStep)*ratio)
		} else if localY > viewportH-edgeMargin {
			ratio := min((localY-(viewportH-edgeMargin))/edgeMargin, 1.5)
			speed = minStep + (maxStep-minStep)*ratio
		}
	}
	if speed == 0 {
		if a.selectScrollSpeed != 0 {
			a.stopSelectionAutoScroll()
		}
		return
	}
	wasRunning := a.selectScrollSpeed != 0
	a.selectScrollSpeed = speed
	if wasRunning || cx == nil {
		return
	}
	a.selectScrollGen++
	gen := a.selectScrollGen
	var tick func()
	tick = func() {
		if a.selectScrollGen != gen || !a.selectDragActive || a.selectScrollSpeed == 0 {
			return
		}
		if a.chatView != nil {
			a.chatView.NudgeScroll(a.selectScrollSpeed)
		}
		cx.AfterFunc(16*time.Millisecond, tick)
	}
	cx.AfterFunc(16*time.Millisecond, tick)
}

func (a *App) clearMessageSelectionPress() {
	a.selectDownAnchor = ""
	a.selectPendingAnchor = ""
}

// handleMessageRowMouseDown records the message row where a left click-down
// originated. Drag-to-select only arms when the pointer leaves that same row,
// so drags originating elsewhere (scrollbars, context menus, sidebars, inputs,
// or empty space) never trigger message selection.
func (a *App) handleMessageRowMouseDown(roomID id.RoomID, evID id.EventID, e core.MouseButtonEvent) {
	a.noteInput()
	if e.Button != core.MouseButtonLeft || evID == "" || a.selectedMsgs == nil {
		return
	}
	if a.selectionActive != nil && a.selectionActive.GetUntracked() {
		return
	}
	a.selectDownAnchor = evID
	a.selectPendingAnchor = ""
}

func (a *App) handleMessageRowMouseUp(e core.MouseButtonEvent) {
	if e.Button != core.MouseButtonLeft {
		return
	}
	a.clearMessageSelectionPress()
	if a.selectDragActive {
		a.endSelectionDrag()
	}
}

// handleMessageRowMouseLeave arms drag-to-select when a left-button drag that
// began on this message row leaves its hover boundary. Selection mode activates
// once the pointer actually crosses into another row so synthetic mouse-leave
// events (such as clicking an image or link that opens a modal) never trigger it.
func (a *App) handleMessageRowMouseLeave(roomID id.RoomID, evID id.EventID, e core.MouseEvent) {
	if e.PressedButton != core.MouseButtonLeft {
		a.clearMessageSelectionPress()
		return
	}
	if evID == "" || a.selectedMsgs == nil || a.selectDragActive {
		return
	}
	if a.selectionActive != nil && a.selectionActive.GetUntracked() {
		return
	}
	if a.selectDownAnchor != evID {
		return
	}
	a.selectPendingAnchor = evID
}

func (a *App) handleMessageRowMouseEnter(cx *core.Scope, roomID id.RoomID, evID id.EventID, e core.MouseEvent) {
	if e.PressedButton != core.MouseButtonLeft {
		a.clearMessageSelectionPress()
		if a.selectDragActive {
			a.endSelectionDrag()
		}
		return
	}
	if evID == "" {
		return
	}
	if !a.selectDragActive && a.selectPendingAnchor != "" && a.selectDownAnchor == a.selectPendingAnchor && evID != a.selectPendingAnchor {
		if a.selectionActive == nil || !a.selectionActive.GetUntracked() {
			if cx != nil {
				cx.ClearTextSelection()
			}
			a.selectAnchor = a.selectPendingAnchor
			a.selectDownAnchor = ""
			a.selectPendingAnchor = ""
			a.selectDragActive = true
			a.selectDragValue = true
			a.selectDragBase = nil
			a.applySelectionDragRange(roomID, evID)
			return
		}
		a.clearMessageSelectionPress()
	}
	if a.selectDragActive && a.selectAnchor != "" {
		a.applySelectionDragRange(roomID, evID)
	}
}

func (a *App) applySelectionDragRange(roomID id.RoomID, toID id.EventID) {
	fromID := a.selectAnchor
	if roomID == "" || fromID == "" || toID == "" || a.selectedMsgs == nil || a.store == nil {
		return
	}
	var rangeIDs []id.EventID
	a.store.WithRLock(func(st *state.Store) {
		var tl []*state.Message
		if ft := st.FocusedTimelines[roomID]; ft != nil {
			tl = ft.Messages
		} else {
			tl = st.Timelines[roomID]
		}
		fromIdx, toIdx := -1, -1
		for i, m := range tl {
			if m == nil || m.EventID == "" {
				continue
			}
			if m.EventID == fromID {
				fromIdx = i
			}
			if m.EventID == toID {
				toIdx = i
			}
		}
		if fromIdx < 0 || toIdx < 0 {
			rangeIDs = append(rangeIDs, fromID)
			if toID != fromID {
				rangeIDs = append(rangeIDs, toID)
			}
			return
		}
		if fromIdx > toIdx {
			fromIdx, toIdx = toIdx, fromIdx
		}
		for i := fromIdx; i <= toIdx; i++ {
			m := tl[i]
			if m == nil || m.EventID == "" || m.IsStatus {
				continue
			}
			rangeIDs = append(rangeIDs, m.EventID)
		}
	})
	next := make(map[id.EventID]bool, len(a.selectDragBase)+len(rangeIDs))
	maps.Copy(next, a.selectDragBase)
	for _, eid := range rangeIDs {
		if a.selectDragValue {
			next[eid] = true
		} else {
			delete(next, eid)
		}
	}
	if maps.Equal(a.selectedMsgs.GetUntracked(), next) {
		return
	}
	if len(next) == 0 && !a.selectDragActive {
		a.clearMessageSelection()
		return
	}
	a.selectedMsgs.Set(next)
	if a.selectionActive != nil && len(next) > 0 {
		a.selectionActive.Set(true)
	}
}

func (a *App) selectedMessagesChronological(roomID id.RoomID) []*state.Message {
	if a.selectedMsgs == nil || a.store == nil || roomID == "" {
		return nil
	}
	sel := a.selectedMsgs.GetUntracked()
	if len(sel) == 0 {
		return nil
	}
	var out []*state.Message
	a.store.WithRLock(func(st *state.Store) {
		var tl []*state.Message
		if ft := st.FocusedTimelines[roomID]; ft != nil {
			tl = ft.Messages
		} else {
			tl = st.Timelines[roomID]
		}
		for _, m := range tl {
			if m != nil && m.EventID != "" && sel[m.EventID] {
				cp := *m
				out = append(out, &cp)
			}
		}
	})
	return out
}

func (a *App) canDeleteSelectedMessages() bool {
	if a.selectedMsgs == nil || a.store == nil || len(a.selectedMsgs.Get()) == 0 {
		return false
	}
	msgs := a.selectedMessagesChronological(a.selectedRoom.Get())
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		if !a.canDeleteMessage(m) {
			return false
		}
	}
	return true
}

func (a *App) deleteSelectedMessages(cx *core.Scope) {
	msgs := a.selectedMessagesChronological(a.selectedRoom.GetUntracked())
	if len(msgs) == 0 {
		return
	}
	for _, m := range msgs {
		if !a.canDeleteMessage(m) {
			return
		}
	}
	a.clearMessageSelection()
	if len(msgs) == 1 {
		a.startDeleteMessage(msgs[0])
		return
	}
	if a.matrix == nil {
		return
	}
	go func() {
		var firstErr error
		for _, m := range msgs {
			if err := a.matrix.RedactMessage(context.Background(), m.RoomID, m.EventID, ""); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if firstErr != nil {
			errCopy := firstErr
			cx.Post(func() {
				a.showToast(locales.ModalDeleteFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
			})
		}
	}()
}

func (a *App) copySelectedConversation(cx *core.Scope) {
	msgs := a.selectedMessagesChronological(a.selectedRoom.GetUntracked())
	if len(msgs) == 0 {
		return
	}
	loc := locales.For(cx)
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		sender := m.SenderName
		if sender == "" {
			sender = string(m.Sender)
		}
		ts := locales.TimeShort(cx, m.Timestamp.Local())
		body := strings.TrimSpace(formatMessageBodyText(loc, m))
		if body == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s [%s]: %s", sender, ts, body))
	}
	if len(lines) > 0 {
		cx.SetClipboard(strings.Join(lines, "\n"))
		a.showToast(locales.MsgSelectCopied(cx, len(msgs)))
	}
	a.clearMessageSelection()
}

func (p Palette) messageSelectedBG() core.Color {
	if !p.ViewBG.Dark() {
		return p.Blue.Faded(0.11)
	}
	return p.Blue.Faded(0.14)
}

func (p Palette) messageSelectedHoverBG() core.Color {
	if !p.ViewBG.Dark() {
		return p.Blue.Faded(0.16)
	}
	return p.Blue.Faded(0.19)
}

// adwMessageSelectCheckbox renders a Libadwaita-style circular checkbox on
// the right side of every message row while multi-message selection is active.
func (a *App) adwMessageSelectCheckbox(cx *core.Scope, selected func() bool) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				Width:          core.Pt(20),
				Height:         core.Pt(20),
				CornerRadius:   999,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			}
			if selected() {
				st.Background = p.Blue
			} else {
				st.Background = core.Transparent
				st.BorderWidth = 1.5
				st.BorderColor = p.Overlay0
			}
			return st
		},
		Children: []core.Node{
			core.Show{
				When: selected,
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   12,
								Color:      a.palette().AccentFG,
								FlexShrink: core.NoShrink,
							}
						},
					}
				},
			},
		},
	}
}

// messageSelectionBar replaces the chat composer with an accent-colored
// action bar while one or more messages are selected.
func (a *App) messageSelectionBar(cx *core.Scope) core.Node {
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.clearMessageSelection)
	cx.OnKeyWith("mod+c", core.KeyOptions{When: core.KeyAlways}, func() {
		a.copySelectedConversation(cx)
	})

	barHover := func(p Palette) core.Color {
		if p.Blue.Dark() {
			return core.RGBA(0xffffff, 0.18)
		}
		return core.RGBA(0x000000, 0.14)
	}

	barIconButton := func(icon func() *core.SVG, label func() string, onPress func()) core.Node {
		return core.View{
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			Role:      core.RoleButton,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Width:          core.Pt(32),
					Height:         core.Pt(32),
					CornerRadius:   8,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: barHover(p)},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 15, Color: a.palette().AccentFG}
					},
				},
			},
		}
	}

	barActionButton := func(icon func() *core.SVG, label func() string, onPress func()) core.Node {
		return core.View{
			LabelFunc: label,
			Role:      core.RoleButton,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Height:         core.Pt(32),
					Padding:        edgesXY(10, 0),
					CornerRadius:   8,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            6,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: barHover(p)},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 14, Color: a.palette().AccentFG}
					},
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   13.5,
							FontWeight: core.FontWeightBold,
							Color:      a.palette().AccentFG,
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "message-selection-bar",
		Style: core.Style{
			FlexShrink: core.NoShrink,
			Padding:    core.Edges{Left: 18, Top: 6, Right: 18, Bottom: 16},
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Height:         core.Pt(46),
						CornerRadius:   12,
						Background:     a.palette().Blue,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        edgesXY(8, 0),
						Gap:            8,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							barIconButton(lucide.X, func() string { return locales.CommonClose(cx) }, a.clearMessageSelection),
							core.Text{
								ContentFunc: func() string {
									return locales.MsgSelectCount(cx, a.selectedMessageCount())
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   13.5,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().AccentFG,
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							core.Show{
								When: a.canDeleteSelectedMessages,
								Then: func(delCx *core.Scope) core.Node {
									return barIconButton(lucide.Trash, func() string { return locales.MsgDelete(delCx) }, func() {
										a.deleteSelectedMessages(delCx)
									})
								},
							},
							barActionButton(lucide.Image, func() string { return locales.MsgSelectExportImage(cx) }, func() {
								a.startExportSelectedMessagesImage(cx)
							}),
							core.Show{
								When: a.canForwardSelectedMessages,
								Then: func(fwdCx *core.Scope) core.Node {
									return barActionButton(lucide.Forward, func() string { return locales.MsgForward(fwdCx) }, a.forwardSelectedMessages)
								},
							},
							barActionButton(lucide.Copy, func() string { return locales.MsgSelectCopy(cx) }, func() {
								a.copySelectedConversation(cx)
							}),
						},
					},
				},
			},
		},
	}
}

const (
	exportCardMinWidth  core.Points = 360
	exportCardMaxWidth  core.Points = 640
	exportCardMaxHeight core.Points = 12000
	exportCardMarginY   core.Points = 48
	exportCardMarginX   core.Points = 64
)
