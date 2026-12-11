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
// original sender and room (MSC4553). When the original room differs from
// this room the room pill opens it (jumping to the original message); a
// separate trailing symbol always jumps to the original message when the
// forward names it. Everything on the line is the forwarding user's claim,
// so nothing marks it as verified.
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
			senderPill := core.Node(nil)
			if fw.Sender != "" {
				senderPill = a.adwUserPill(cx, adwUserPillOptions{
					TestID: "forward-sender-pill",
					UserID: func() id.UserID { return fw.Sender },
					RoomID: func() id.RoomID { return a.joinedRoomOr(fw.RoomID, m.RoomID) },
					FallbackName: func() string {
						if name := forwardAt().SenderName; name != "" {
							return name
						}
						return string(fw.Sender)
					},
				})
			}
			// The source room is named only when it adds something: the
			// header already names the current room, and a DM's name is
			// its other member, which repeats a person instead of a place.
			nameRoom := fw.RoomID != "" && fw.RoomID != m.RoomID && a.roomDMUser(fw.RoomID) == ""
			var roomPill core.Node
			if nameRoom {
				roomPill = a.adwRoomPill(cx, adwRoomPillOptions{
					TestID:        "forward-room-pill",
					Target:        func() string { return string(fw.RoomID) },
					FallbackLabel: func() string { return fw.RoomName },
					LabelFormat:   func(name string) string { return name },
					EventID:       fw.EventID,
					Via:           matrix.ForwardVia(&m),
				})
			}
			// One localized sentence holds both pills, so they never
			// sit side by side as two unrelated chips.
			appendSegment := func(seg string) {
				if seg = strings.TrimSpace(seg); seg != "" {
					children = append(children, text(func() string { return seg }))
				}
			}
			appendSegments := func(tmpl string) {
				rest := tmpl
				for rest != "" {
					nextA := strings.Index(rest, pillTokenA)
					nextB := strings.Index(rest, pillTokenB)
					next, tok := nextA, pillTokenA
					if nextB >= 0 && (next < 0 || nextB < next) {
						next, tok = nextB, pillTokenB
					}
					if next < 0 {
						appendSegment(rest)
						return
					}
					appendSegment(rest[:next])
					if tok == pillTokenA {
						if senderPill != nil {
							children = append(children, senderPill)
						}
					} else if roomPill != nil {
						children = append(children, roomPill)
					}
					rest = rest[next+len(tok):]
				}
			}
			switch {
			case fw.Sender != "" && nameRoom:
				appendSegments(locales.MsgForwardedFromRoom(cx, pillTokenA, pillTokenB))
			case fw.Sender != "":
				appendSegments(locales.MsgForwardedFrom(cx, pillTokenA))
			case nameRoom:
				appendSegments(locales.MsgForwardedFromRoom(cx, pillTokenA, pillTokenB))
				children = append(children, text(func() string { return locales.MsgForwardedMessage(cx) }))
			default:
				appendSegment(locales.MsgForwardedMessage(cx))
			}
			if fw.RoomID != "" && fw.EventID != "" {
				children = append(children, core.View{
					TestID:    "forward-jump",
					LabelFunc: func() string { return locales.MsgJumpToMessage(cx) },
					Tooltip:   a.tooltipFunc(func() string { return locales.MsgJumpToMessage(cx) }),
					OnPress: func(core.PressEvent) {
						a.jumpToMessage(fw.RoomID, fw.EventID)
					},
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Width:          core.Pt(22),
							Height:         core.Pt(22),
							FlexShrink:     core.NoShrink,
							CornerRadius:   6,
							Cursor:         core.CursorPointer,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Hover:          &core.Style{Background: p.HoverBG},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.ArrowUpRight(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, Color: a.palette().Subtext0}
							},
						},
					},
				})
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
