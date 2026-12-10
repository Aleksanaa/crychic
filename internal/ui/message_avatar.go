// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/locales"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// messageSenderAvatar renders the clickable sender avatar of a message group.
func (a *App) messageSenderAvatar(cx *core.Scope, headFn func() chatHeadSnapshot) core.Node {
	senderIDFn := func() id.UserID { return headFn().Sender }
	msgRoomIDFn := func() id.RoomID { return headFn().RoomID }
	return a.adwUserContextMenu(
		cx,
		core.Style{},
		senderIDFn,
		msgRoomIDFn,
		core.View{
			LabelFunc: func() string { return locales.MsgViewUserDetails(cx) },
			OnPress: func(core.PressEvent) {
				if h := headFn(); h.Sender != "" {
					a.openUserDetails(cx, h.Sender, h.RoomID)
				}
			},
			Style: core.Style{
				CornerRadius: 999,
				Hover:        &core.Style{Opacity: core.Alpha(0.88)},
			},
			Children: []core.Node{
				a.adwAvatarWithPresence(
					cx,
					senderIDFn,
					func() id.ContentURIString { return headFn().AvatarMXC },
					func() string { return headFn().Abbr },
					func() int { return headFn().ColorIdx },
					messageAvatarSize, 14,
					func() core.Color { return a.palette().ViewBG },
				),
			},
		},
	)
}

// messageGroupAvatarGutter positions a message group's sender avatar in the
// left gutter aligned with avatarTop. When stickyKey is non-empty, the avatar
// sticks while scrolling through tall message groups.
func (a *App) messageGroupAvatarGutter(
	cx *core.Scope,
	avatarTop *core.Signal[core.Points],
	stickyKey string,
	headFn func() chatHeadSnapshot,
) core.Node {
	child := a.messageSenderAvatar(cx, headFn)
	if stickyKey != "" {
		child = core.View{
			TestID: "sticky-avatar:" + stickyKey,
			Style: core.Style{
				Position: core.Sticky,
				Top:      core.Pt(chatAvatarStickyInset),
			},
			Children: []core.Node{child},
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			st := core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(avatarTop.Get()),
				Bottom:        core.Pt(messageRowPadBottom),
				Left:          core.Pt(messageRowPadLeft),
				Width:         core.Pt(messageAvatarSize),
				PointerEvents: core.PointerEventsBoxNone,
			}
			// In selection mode the avatar is part of the selectable row.
			if a.hasSelectedMessages() {
				st.PointerEvents = core.PointerEventsNone
			}
			return st
		},
		Children: []core.Node{child},
	}
}
