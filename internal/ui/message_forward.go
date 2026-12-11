// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// forwardRowHeight estimates the attribution line of a forward, with the gap
// above it.
const forwardRowHeight = 22

// forwardAttribution is the line above a forward's content that names its
// original sender and room (MSC4553). The room pill jumps to the original
// message when the forward names it. Everything on the line is the
// forwarding user's claim, so nothing marks it as verified.
func (a *App) forwardAttribution(msgAt func() *state.Message) core.Node {
	forwardAt := func() state.Forward {
		if m := msgAt(); m != nil && m.Forward != nil {
			return *m.Forward
		}
		return state.Forward{}
	}
	textStyle := func() core.Style {
		return core.Style{FlexShrink: core.NoShrink, FontSize: 12.5, Color: a.palette().Subtext0}
	}
	text := func(content func() string) core.Node {
		return core.Text{ContentFunc: content, MaxLines: 1, StyleFunc: textStyle}
	}
	return core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.Forward != nil
		},
		Then: func(cx *core.Scope) core.Node {
			// What a forward links to never changes, and the pills take
			// it as fixed options.
			var m state.Message
			cx.Untrack(func() {
				if cur := msgAt(); cur != nil {
					m = *cur
				}
			})
			if m.Forward == nil {
				return core.Group{}
			}
			fw := *m.Forward
			children := []core.Node{
				core.Icon{
					SVG: lucide.Forward(),
					StyleFunc: func() core.Style {
						return core.Style{FlexShrink: core.NoShrink, FontSize: 12.5, Color: a.palette().Subtext0}
					},
				},
			}
			if fw.Sender != "" {
				// The pill sits where the template puts the sender, so any
				// word order works; the gap stands in for the spaces.
				before, after, _ := strings.Cut(locales.MsgForwardedFrom(cx, pillTokenA), pillTokenA)
				if before = strings.TrimSpace(before); before != "" {
					children = append(children, text(func() string { return before }))
				}
				children = append(children,
					a.adwUserPill(cx, adwUserPillOptions{
						TestID: "forward-sender-pill",
						UserID: func() id.UserID { return fw.Sender },
						RoomID: func() id.RoomID { return a.joinedRoomOr(fw.RoomID, m.RoomID) },
						FallbackName: func() string {
							if name := forwardAt().SenderName; name != "" {
								return name
							}
							return string(fw.Sender)
						},
					}),
				)
				if after = strings.TrimSpace(after); after != "" {
					children = append(children, text(func() string { return after }))
				}
			} else {
				children = append(children, text(func() string { return locales.MsgForwardedMessage(cx) }))
			}
			if fw.RoomID != "" {
				children = append(children, a.adwRoomPill(cx, adwRoomPillOptions{
					TestID:        "forward-room-pill",
					Target:        func() string { return string(fw.RoomID) },
					FallbackLabel: func() string { return fw.RoomName },
					EventID:       fw.EventID,
					Via:           matrix.ForwardVia(&m),
				}))
			}
			var tooltip core.Node
			if !fw.OriginTS.IsZero() {
				tooltip = a.tooltipFunc(func() string {
					return locales.MsgForwardOriginallySent(cx, locales.DateTimeFull(cx, fw.OriginTS.Local()))
				})
			}
			return core.View{
				TestID:  "forward-attribution",
				Tooltip: tooltip,
				StyleFunc: func() core.Style {
					return core.Style{
						Direction:     core.Row,
						Wrap:          core.Wrap,
						AlignItems:    core.AlignCenter,
						Gap:           4,
						PointerEvents: a.messageContentPointerEvents(),
					}
				},
				Children: children,
			}
		},
	}
}
