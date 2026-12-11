// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

// Message row geometry shared by the row and the sticky avatar layer, which
// places each group's avatar over the row gutter.
const (
	messageRowPadLeft      = core.Points(20)
	messageRowPadTop       = core.Points(8)
	messageRowPadBottom    = core.Points(2)
	messageAvatarSize      = core.Points(36)
	messageAvatarMarginTop = core.Points(2)
)

// messageRow builds a reusable virtualized list cell once and binds all fields
// reactively so scrolling and history pagination never tear down rows or jump.
func (a *App) selfUserID() id.UserID {
	if a.store == nil {
		return ""
	}
	var uid id.UserID
	a.store.WithRLock(func(st *state.Store) {
		uid = st.Account.UserID
	})
	return uid
}

func (a *App) canEditMessage(m *state.Message) bool {
	return messageEditableBy(m, a.selfUserID())
}

func messageEditableBy(m *state.Message, uid id.UserID) bool {
	if m == nil || m.IsStatus || !m.AcceptsEdits() || m.IsPending || m.EventID == "" {
		return false
	}
	if isImageMessage(m) || isVideoMessage(m) || isAttachmentMessage(m) || isLocationMessage(m) {
		return false
	}
	return uid != "" && m.Sender == uid
}

// lastEditableMessage returns a copy of the newest loaded message in roomID's
// main timeline, or in its open thread at thread, that the user can edit.
func (a *App) lastEditableMessage(roomID id.RoomID, thread id.EventID) *state.Message {
	var found *state.Message
	a.store.WithRLock(func(st *state.Store) {
		uid := st.Account.UserID
		tl := st.Timelines[roomID]
		if thread != "" {
			tl = nil
			if tt := st.ThreadTimelines[roomID]; tt != nil && tt.RootID == thread {
				tl = tt.Messages
			}
		}
		for i := len(tl) - 1; i >= 0; i-- {
			if messageEditableBy(tl[i], uid) {
				cp := *tl[i]
				found = &cp
				return
			}
		}
	})
	return found
}

func (a *App) canDeleteMessage(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.IsPending || m.EventID == "" {
		return false
	}
	uid := a.selfUserID()
	if uid != "" && m.Sender == uid {
		return true
	}
	return a.matrix != nil && a.matrix.CanRedactMessage(context.Background(), m.RoomID, m.Sender)
}

func (a *App) startReplyToMessage(cs *composerState, m *state.Message) {
	if m == nil {
		return
	}
	snippet := ""
	switch {
	case m.IsRedacted:
	case m.Location != nil:
		snippet = m.Location.Description
	default:
		snippet = formatRoomSubtitle(m.Body)
		if runes := []rune(snippet); len(runes) > 80 {
			snippet = string(runes[:80]) + "…"
		}
	}
	cs.editing.Set(nil)
	cs.replyTo.Set(&state.ReplyRef{
		EventID:         m.EventID,
		Sender:          m.Sender,
		SenderName:      m.SenderName,
		SenderAbbr:      m.SenderAbbr,
		SenderAvatarMXC: m.SenderAvatarMXC,
		Snippet:         snippet,
		MsgType:         m.MsgType,
		IsSticker:       m.IsSticker,
		IsRedacted:      m.IsRedacted,
		ColorIndex:      m.SenderColorIdx,
		Resolved:        true,
	})
}

func (a *App) startEditMessage(cs *composerState, m *state.Message) {
	if !a.canEditMessage(m) {
		return
	}
	cs.replyTo.Set(nil)
	cs.editing.Set(&state.EditRef{
		EventID:  m.EventID,
		RoomID:   m.RoomID,
		OrigBody: m.Body,
	})
	cs.text.Set(m.Body)
}

// composerForMessage is the composer that replies to or edits m: the thread
// composer for thread events, else the main one.
func (a *App) composerForMessage(m *state.Message) *composerState {
	if m != nil && m.ThreadRoot != "" {
		return a.threadComposer
	}
	return a.composer
}

func (a *App) startDeleteMessage(m *state.Message) {
	if !a.canDeleteMessage(m) {
		return
	}
	cp := *m
	a.deleteTarget.Set(&cp)
}

func (a *App) toggleMessageReaction(cx *core.Scope, m *state.Message, key string) {
	if m == nil || key == "" {
		return
	}
	if !messageHasOwnReaction(m, key) {
		a.recordRecentReaction(key)
		a.recordEmojiUse(key)
	}
	if a.matrix != nil {
		roomID, evtID := m.RoomID, m.EventID
		go func() {
			if err := a.matrix.ToggleReaction(context.Background(), roomID, evtID, key); err != nil {
				errCopy := err
				cx.Post(func() {
					a.showToast(locales.MsgReactionUpdateFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
				})
			}
		}()
	}
}

// resolveReplyTargetMessage resolves the replied-to message from the room's
// timeline when loaded, or synthesizes a lightweight fallback from ref.
// The second return value reports whether the full timeline message was found.
func (a *App) resolveReplyTargetMessage(roomID id.RoomID, ref *state.ReplyRef) (*state.Message, bool) {
	if ref == nil || ref.EventID == "" {
		return nil, false
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if roomID == "" && a.selectedRoom != nil {
		roomID = a.selectedRoom.Get()
	}
	if a.store != nil && roomID != "" {
		var found *state.Message
		a.store.WithRLock(func(st *state.Store) {
			for _, tl := range [][]*state.Message{st.ActiveTimelineLocked(roomID), st.Timelines[roomID]} {
				for i := len(tl) - 1; i >= 0; i-- {
					if tl[i] != nil && tl[i].EventID == ref.EventID {
						found = tl[i]
						return
					}
				}
			}
		})
		if found != nil {
			return found, true
		}
	}
	return &state.Message{
		EventID:         ref.EventID,
		RoomID:          roomID,
		Sender:          ref.Sender,
		SenderName:      ref.SenderName,
		SenderAbbr:      ref.SenderAbbr,
		SenderAvatarMXC: ref.SenderAvatarMXC,
		SenderColorIdx:  ref.ColorIndex,
		Body:            ref.Snippet,
	}, false
}

// adwReplySnippetContextMenu wraps a reply snippet control with a message
// context menu bound to the replied-to message's context.
func (a *App) adwReplySnippetContextMenu(
	cx *core.Scope,
	style core.Style,
	trigger core.Node,
	resolveTarget func() (*state.Message, bool),
) core.Node {
	targetMsgAt := func() *state.Message {
		m, _ := resolveTarget()
		return m
	}
	return a.adwMessageContextMenu(
		cx,
		style,
		nil,
		trigger,
		targetMsgAt,
		func(key string) {
			a.toggleMessageReaction(cx, targetMsgAt(), key)
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && m.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string { return locales.MsgJumpToMessage(menuCx) }, func() {
					if m := targetMsgAt(); m != nil && m.EventID != "" {
						a.jumpToMessage(m.RoomID, m.EventID)
					}
				})
			},
		},
		a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, func() {
			m := targetMsgAt()
			a.startReplyToMessage(a.composerForMessage(m), m)
		}),
		core.Show{
			When: func() bool {
				m, full := resolveTarget()
				return full && a.canEditMessage(m)
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Pencil, func() string { return locales.MsgEdit(menuCx) }, func() {
					if m, full := resolveTarget(); full {
						a.startEditMessage(a.composerForMessage(m), m)
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && m.Body != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(menuCx) }, func() {
					if m := targetMsgAt(); m != nil && m.Body != "" {
						menuCx.SetClipboard(m.Body)
						a.showToast(locales.MsgCopiedMessage(menuCx))
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && matrix.FormatMessageLink(m.RoomID, m.EventID) != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
					if m := targetMsgAt(); m != nil {
						if link := matrix.FormatMessageLink(m.RoomID, m.EventID); link != "" {
							menuCx.SetClipboard(link)
							a.showToast(locales.MsgCopiedMessageLink(menuCx))
						}
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				if a.showMessageProperties == nil || !a.showMessageProperties.Get() {
					return false
				}
				m := targetMsgAt()
				return m != nil && m.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
					a.openMessageProperties(targetMsgAt())
				})
			},
		},
		core.Show{
			When: func() bool { return a.canReportMessage(targetMsgAt()) },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Flag, func() string { return locales.ReportMessage(menuCx) }, func() {
					a.openReportMessage(targetMsgAt())
				})
			},
		},
		core.Show{
			When: func() bool {
				return a.canDeleteMessage(targetMsgAt())
			},
			Then: func(menuCx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuSeparator(),
					a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.MsgDelete(menuCx) }, func() {
						a.startDeleteMessage(targetMsgAt())
					}),
				}
			},
		},
	)
}
