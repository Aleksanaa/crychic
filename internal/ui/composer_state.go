// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/state"
)

// composerState is the draft of one message composer: its text and the
// message it replies to or edits.
type composerState struct {
	text    *core.Signal[string]
	replyTo *core.Signal[*state.ReplyRef]
	editing *core.Signal[*state.EditRef]
}

func newComposerState(cx *core.Scope) *composerState {
	return &composerState{
		text:    core.NewSignal(cx, ""),
		replyTo: core.NewSignal[*state.ReplyRef](cx, nil),
		editing: core.NewSignal[*state.EditRef](cx, nil),
	}
}
