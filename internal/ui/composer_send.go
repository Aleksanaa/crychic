// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/uiprof"
)

// composerCanSend reports whether cs holds something to send to the selected room.
func (a *App) composerCanSend(cs *composerState) bool {
	rid := a.selectedRoom.Get()
	if rid == "" {
		return false
	}
	if cs.editing.Get() != nil {
		return strings.TrimSpace(cs.text.Get()) != ""
	}
	total, active, failed := a.roomUploadReadiness(composerTarget{Room: rid, Thread: cs.threadRoot()})
	if active > 0 || failed > 0 {
		return false
	}
	return total > 0 || strings.TrimSpace(cs.text.Get()) != ""
}

// sendComposer sends cs's draft to the selected room, or applies its edit;
// onSent runs once a new message is on its way.
func (a *App) sendComposer(cx *core.Scope, cs *composerState, formatted bool, onSent func(id.RoomID)) {
	rid := a.selectedRoom.Get()
	text := strings.TrimSpace(cs.text.Get())
	if rid == "" || a.matrix == nil {
		return
	}
	if edit := cs.editing.Get(); edit != nil {
		if text == "" {
			return
		}
		previews := cs.takeLinkPreviews(text)
		cs.editing.Set(nil)
		cs.text.Set("")
		if text == strings.TrimSpace(edit.OrigBody) {
			return
		}
		targetID := edit.EventID
		editRoom := edit.RoomID
		if editRoom == "" {
			editRoom = rid
		}
		go func() {
			if err := a.matrix.EditMessage(context.Background(), editRoom, targetID, text, formatted, previews); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.ChatEditFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			}
		}()
		return
	}
	total, active, failed := a.roomUploadReadiness(composerTarget{Room: rid, Thread: cs.threadRoot()})
	if failed > 0 {
		a.showToast(locales.ChatUploadFailedFirst(cx))
		return
	}
	if active > 0 {
		a.showToast(locales.ChatUploadWait(cx))
		return
	}
	if text == "" && total == 0 {
		return
	}
	rel := cs.relation(cs.replyTo.Get())
	uploads := a.takeRoomReadyUploads(cx, composerTarget{Room: rid, Thread: cs.threadRoot()})
	previews := cs.takeLinkPreviews(text)
	cs.text.Set("")
	cs.replyTo.Set(nil)
	a.prof.Record(uiprof.ActorUser, "user.send_message", string(rid), map[string]any{
		"has_text":     text != "",
		"upload_count": len(uploads),
		"formatted":    formatted,
	})
	onSent(rid)
	go func() {
		ctx := context.Background()
		switch len(uploads) {
		case 0:
			if strings.HasPrefix(text, "//") {
				text = text[1:]
			} else if _, _, isCmd := matrix.ParseSlashCommand(text); isCmd {
				res, err := a.matrix.ExecuteSlashCommand(ctx, rid, text, rel)
				if err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(formatMatrixError(locales.For(cx), errCopy)) })
					return
				}
				if res.FeedbackKind != matrix.CmdFeedbackNone {
					resCopy := res
					cx.Post(func() { a.showToast(formatCommandFeedback(locales.For(cx), resCopy)) })
				}
				if res.JoinedRoom != "" {
					joined := res.JoinedRoom
					cx.Post(func() { a.navigateRoom(joined) })
				}
				return
			}
			if err := a.matrix.SendText(ctx, rid, text, rel, formatted, previews); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			} else {
				a.recordEmojiUse(emojisInText(text)...)
			}
		case 1:
			if err := a.matrix.SendMedia(ctx, rid, uploads[0], text, rel); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			} else {
				a.recordEmojiUse(emojisInText(text)...)
			}
		default:
			for i, u := range uploads {
				r := cs.relation(nil)
				if i == 0 {
					r = rel
				}
				if err := a.matrix.SendMedia(ctx, rid, u, "", r); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
					return
				}
			}
			if text != "" {
				if err := a.matrix.SendText(ctx, rid, text, cs.relation(nil), formatted, previews); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				} else {
					a.recordEmojiUse(emojisInText(text)...)
				}
			}
		}
	}()
}
