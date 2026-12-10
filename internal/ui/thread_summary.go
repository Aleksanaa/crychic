// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// threadSummaryRowHeight is the estimated height of a thread summary row,
// including its top margin.
const threadSummaryRowHeight = core.Points(37)

// threadSummaryRow shows a thread root's reply count and latest reply under
// the root message, and opens the thread when pressed.
func (a *App) threadSummaryRow(cx *core.Scope, threadAt func() *state.ThreadSummary, unreadAt func() state.UnreadCounts, msgAt func() *state.Message) core.Node {
	return core.Show{
		When: func() bool { return threadAt() != nil },
		Then: func(cx *core.Scope) core.Node {
			latest := func() state.ReplyRef {
				if t := threadAt(); t != nil {
					return t.Latest
				}
				return state.ReplyRef{}
			}
			return core.View{
				LabelFunc: func() string { return threadReplyCountText(cx, threadAt()) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ThreadOpen(cx) }),
				OnPress: func(core.PressEvent) {
					if m := msgAt(); m != nil {
						a.openThread(m.RoomID, m.EventID)
					}
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: p.HoverBG},
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Margin:       core.Edges{Top: 5},
						Padding:      edgesXY(8, 6),
						CornerRadius: 8,
						MinWidth:     core.Pt(0),
						MaxWidth:     core.Pct(100),
						Background:   p.Surface0,
					}
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						func() id.ContentURIString { return latest().SenderAvatarMXC },
						func() string { return latest().SenderAbbr },
						func() int { return latest().ColorIndex },
						20, 999, 10),
					core.Show{
						When: func() bool { return unreadAt().Messages > 0 },
						Then: func(*core.Scope) core.Node { return a.threadUnreadDot(unreadAt) },
					},
					core.Text{
						ContentFunc: func() string { return threadReplyCountText(cx, threadAt()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.NoShrink,
								FontSize:   12.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							ref := latest()
							return formatReplySenderName(locales.For(cx), &ref)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.NoShrink,
								MaxWidth:   core.Pt(160),
								FontSize:   12.5,
								Color:      a.palette().Subtext1,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							ref := latest()
							return formatReplyRefSnippet(locales.For(cx), &ref)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow: 1,
								MinWidth: core.Pt(0),
								FontSize: 12.5,
								Color:    a.palette().Subtext0,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							t := threadAt()
							if t == nil || t.LatestAt.IsZero() {
								return ""
							}
							return formatSidebarTimestamp(locales.For(cx), t.LatestAt)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.NoShrink,
								FontSize:   11.5,
								Color:      a.palette().Subtext0,
							}
						},
					},
				},
			}
		},
	}
}

// threadUnreadDot marks a thread with unread replies in the colors of the
// room list's unread badges.
func (a *App) threadUnreadDot(unreadAt func() state.UnreadCounts) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			u := unreadAt()
			c := p.Subtext1
			switch {
			case u.Highlights > 0:
				c = p.Red
			case u.Notifications > 0:
				c = p.Blue
			}
			return core.Style{
				Width:        core.Pt(8),
				Height:       core.Pt(8),
				FlexShrink:   core.NoShrink,
				CornerRadius: 999,
				Background:   c,
			}
		},
	}
}

func threadReplyCountText(cx *core.Scope, t *state.ThreadSummary) string {
	if t == nil {
		return ""
	}
	return locales.ThreadReplyCount(cx, t.Count)
}
