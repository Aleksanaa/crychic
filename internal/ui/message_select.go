// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) hasSelectedMessages() bool {
	return a.selectionActive != nil && a.selectionActive.Get()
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

func (a *App) hasOpenModal() bool {
	return (a.lightbox != nil && a.lightbox.GetUntracked() != nil) ||
		(a.exportJob != nil && a.exportJob.GetUntracked() != nil) ||
		(a.detailsRoom != nil && a.detailsRoom.GetUntracked() != "") ||
		(a.userDetailsID != nil && a.userDetailsID.GetUntracked() != "") ||
		(a.deleteTarget != nil && a.deleteTarget.GetUntracked() != nil) ||
		(a.msgPropsData != nil && a.msgPropsData.GetUntracked() != nil) ||
		(a.saveEmojiTarget != nil && a.saveEmojiTarget.GetUntracked() != nil) ||
		(a.settingsOpen != nil && a.settingsOpen.GetUntracked()) ||
		(a.downloadsOpen != nil && a.downloadsOpen.GetUntracked()) ||
		(a.pinnedOpen != nil && a.pinnedOpen.GetUntracked()) ||
		(a.joinOpen != nil && a.joinOpen.GetUntracked()) ||
		(a.leaveRoomTarget != nil && a.leaveRoomTarget.GetUntracked() != "") ||
		(a.blockInviteRoom != nil && a.blockInviteRoom.GetUntracked() != "") ||
		(a.inviteRoomTarget != nil && a.inviteRoomTarget.GetUntracked() != "") ||
		(a.modActionTarget != nil && a.modActionTarget.GetUntracked() != nil) ||
		(a.bannedRoomTarget != nil && a.bannedRoomTarget.GetUntracked() != "")
}

// handleMessageRowMouseLeave activates multi-message selection as soon as a
// left-button drag leaves a message row's hover boundary, clearing any active
// text selection in the process.
func (a *App) handleMessageRowMouseLeave(cx *core.Scope, roomID id.RoomID, evID id.EventID, e core.MouseEvent) {
	if evID == "" || a.selectedMsgs == nil || a.selectDragActive || e.PressedButton != core.MouseButtonLeft {
		return
	}
	if a.selectionActive != nil && a.selectionActive.GetUntracked() {
		return
	}
	if a.hasOpenModal() {
		return
	}
	if cx != nil {
		cx.ClearTextSelection()
	}
	a.selectAnchor = evID
	a.selectDragActive = true
	a.selectDragValue = true
	a.selectDragBase = nil
	a.setSelectedMessages(map[id.EventID]bool{evID: true})
}

func (a *App) handleMessageRowMouseEnter(roomID id.RoomID, evID id.EventID, e core.MouseEvent) {
	if evID == "" {
		return
	}
	if e.PressedButton != core.MouseButtonLeft {
		if a.selectDragActive {
			a.endSelectionDrag()
		}
		return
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
	if p.Mode == config.ThemeLatte {
		return core.RGBA(0x1e66f5, 0.11)
	}
	return core.RGBA(0x89b4fa, 0.14)
}

func (p Palette) messageSelectedHoverBG() core.Color {
	if p.Mode == config.ThemeLatte {
		return core.RGBA(0x1e66f5, 0.16)
	}
	return core.RGBA(0x89b4fa, 0.19)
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
		if p.Mode == config.ThemeLatte {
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

		cp := *m
		msg := &cp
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
			headSender != "" &&
			msg.Sender == headSender &&
			!headTS.IsZero() &&
			!msg.Timestamp.IsZero() &&
			msg.Timestamp.Sub(headTS) <= chatGroupWindow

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
			Head: chatHeadSnapshot{
				HeadKey:   key,
				RoomID:    msg.RoomID,
				Sender:    msg.Sender,
				Abbr:      msg.SenderAbbr,
				AvatarMXC: msg.SenderAvatarMXC,
				ColorIdx:  msg.SenderColorIdx,
			},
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
					groupChildren = append(groupChildren, core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Position:      core.Absolute,
								Top:           core.Pt(avatarTop.Get()),
								Bottom:        core.Pt(messageRowPadBottom),
								Left:          core.Pt(messageRowPadLeft),
								Width:         core.Pt(messageAvatarSize),
								PointerEvents: core.PointerEventsBoxNone,
							}
						},
						Children: []core.Node{a.messageSenderAvatar(ovCx, headFn)},
					})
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
