// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// composerState is the draft of one message composer: its text and the
// message it replies to or edits.
type composerState struct {
	text    *core.Signal[string]
	replyTo *core.Signal[*state.ReplyRef]
	editing *core.Signal[*state.EditRef]
	// thread returns the root of the thread the composer posts into; nil for
	// the main timeline's composer.
	thread func() id.EventID
}

func newComposerState(cx *core.Scope) *composerState {
	return &composerState{
		text:    core.NewSignal(cx, ""),
		replyTo: core.NewSignal[*state.ReplyRef](cx, nil),
		editing: core.NewSignal[*state.EditRef](cx, nil),
	}
}

// isMain reports whether cs is the main timeline's composer, which owns the
// window-wide paste and paging keys.
func (cs *composerState) isMain() bool { return cs.thread == nil }

func (cs *composerState) threadRoot() id.EventID {
	if cs.thread == nil {
		return ""
	}
	return cs.thread()
}

// relation is where cs sends a message replying to reply.
func (cs *composerState) relation(reply *state.ReplyRef) matrix.Relation {
	return matrix.Relation{ReplyTo: reply, Thread: cs.threadRoot()}
}

// composerTarget is where a composer posts, and where its drafts and uploads
// belong: a room's main timeline or one of its threads.
type composerTarget struct {
	Room   id.RoomID
	Thread id.EventID
}

func (u *pendingUpload) target() composerTarget {
	return composerTarget{Room: u.RoomID, Thread: u.Thread}
}

func (a *App) composerTargetOf(cs *composerState) composerTarget {
	return composerTarget{Room: a.selectedRoom.Get(), Thread: cs.threadRoot()}
}
