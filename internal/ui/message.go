// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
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
	if m == nil || m.IsStatus || m.IsRedacted || m.IsPending || m.EventID == "" {
		return false
	}
	if isImageMessage(m) || isVideoMessage(m) || isAttachmentMessage(m) || isLocationMessage(m) {
		return false
	}
	return uid != "" && m.Sender == uid
}

// lastEditableMessage returns a copy of the newest loaded message in roomID
// that the user can edit, or nil.
func (a *App) lastEditableMessage(roomID id.RoomID) *state.Message {
	var found *state.Message
	a.store.WithRLock(func(st *state.Store) {
		uid := st.Account.UserID
		tl := st.Timelines[roomID]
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

func (a *App) startReplyToMessage(m *state.Message) {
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
	a.editingMsg.Set(nil)
	a.replyTo.Set(&state.ReplyRef{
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

func (a *App) startEditMessage(m *state.Message) {
	if !a.canEditMessage(m) {
		return
	}
	a.replyTo.Set(nil)
	a.editingMsg.Set(&state.EditRef{
		EventID:  m.EventID,
		RoomID:   m.RoomID,
		OrigBody: m.Body,
	})
	a.composerText.Set(m.Body)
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
			a.startReplyToMessage(targetMsgAt())
		}),
		core.Show{
			When: func() bool {
				m, full := resolveTarget()
				return full && a.canEditMessage(m)
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Pencil, func() string { return locales.MsgEdit(menuCx) }, func() {
					if m, full := resolveTarget(); full {
						a.startEditMessage(m)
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
			return core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(avatarTop.Get()),
				Bottom:        core.Pt(messageRowPadBottom),
				Left:          core.Pt(messageRowPadLeft),
				Width:         core.Pt(messageAvatarSize),
				PointerEvents: core.PointerEventsBoxNone,
			}
		},
		Children: []core.Node{child},
	}
}

type statusGroupActor struct {
	UserID     id.UserID
	AvatarMXC  id.ContentURIString
	Abbr       string
	ColorIndex int
}

func uniqueStatusGroupActors(items []*state.Message, limit int) []statusGroupActor {
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]statusGroupActor, 0, limit)
	for _, it := range items {
		if it == nil || it.Sender == "" {
			continue
		}
		if _, ok := seen[it.Sender]; ok {
			continue
		}
		seen[it.Sender] = struct{}{}
		abbr := it.SenderAbbr
		if abbr == "" {
			abbr = state.AbbrFor(it.SenderName)
		}
		out = append(out, statusGroupActor{
			UserID:     it.Sender,
			AvatarMXC:  it.SenderAvatarMXC,
			Abbr:       abbr,
			ColorIndex: it.SenderColorIdx,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func callStatusIcon(kind state.StatusKind) *core.SVG {
	switch kind {
	case state.StatusCallVoiceInvite, state.StatusCallAnswered:
		return lucide.Phone()
	case state.StatusCallVideoInvite:
		return lucide.Video()
	case state.StatusCallMissed:
		return lucide.PhoneMissed()
	default:
		return lucide.PhoneOff()
	}
}

func (a *App) statusLineNode(cx *core.Scope, m *state.Message, roomIDFn func() id.RoomID) core.Node {
	if m == nil {
		return core.View{}
	}
	var actorPill, targetPill core.Node
	if m.Sender != "" {
		senderID := m.Sender
		senderFallback := statusActorFallback(m)
		actorPill = a.adwUserPill(cx, adwUserPillOptions{
			UserID:       func() id.UserID { return senderID },
			RoomID:       roomIDFn,
			FallbackName: func() string { return senderFallback },
		})
	}
	if m.StatusTarget != "" {
		targetID := m.StatusTarget
		targetFallback := statusTargetFallback(m)
		targetPill = a.adwUserPill(cx, adwUserPillOptions{
			UserID:       func() id.UserID { return targetID },
			RoomID:       roomIDFn,
			FallbackName: func() string { return targetFallback },
		})
	}

	var tip core.Node
	if !m.Timestamp.IsZero() {
		ts := m.Timestamp.Local()
		tip = a.tooltipFunc(func() string { return locales.DateTimeFull(cx, ts) })
	}

	isCall := m.StatusKind.IsCall()
	textNode := core.Text{
		SpansFunc: func() []core.Span {
			return buildStatusSpans(locales.For(cx), m, actorPill, targetPill)
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				MaxWidth:   core.Pct(100),
				FontSize:   12.5,
				LineHeight: 20,
				Color:      a.palette().Subtext0,
				TextAlign:  core.TextAlignCenter,
			}
			if isCall {
				st.FlexShrink = core.Shrink(1)
				st.MinWidth = core.Pt(0)
			}
			return st
		},
	}

	var rowChildren []core.Node
	if isCall {
		iconSVG := callStatusIcon(m.StatusKind)
		rowChildren = []core.Node{
			core.View{
				Style: core.Style{
					MaxWidth:       core.Pct(100),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            6,
				},
				Children: []core.Node{
					core.Icon{
						TestID: "status-call-icon",
						SVG:    iconSVG,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								Color:      a.palette().Subtext0,
								FlexShrink: core.NoShrink,
							}
						},
					},
					textNode,
				},
			},
		}
	} else {
		rowChildren = []core.Node{textNode}
	}

	rowNode := core.View{
		TestID:  "status-message-row",
		Tooltip: tip,
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: 12, Right: 12, Top: 4, Bottom: 4},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: rowChildren,
	}

	if m.EventID == "" {
		return rowNode
	}

	msgCopy := *m
	return a.adwContextMenu(
		core.Style{Width: core.Pct(100)},
		nil,
		rowNode,
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(cx) }, func() {
			if txt := formatStatusPlainText(locales.For(cx), &msgCopy); txt != "" {
				cx.SetClipboard(txt)
				a.showToast(locales.MsgCopiedMessage(cx))
			}
		}),
		core.Show{
			When: func() bool {
				rid := msgCopy.RoomID
				if rid == "" {
					rid = roomIDFn()
				}
				return matrix.FormatMessageLink(rid, msgCopy.EventID) != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
					rid := msgCopy.RoomID
					if rid == "" {
						rid = roomIDFn()
					}
					if link := matrix.FormatMessageLink(rid, msgCopy.EventID); link != "" {
						menuCx.SetClipboard(link)
						a.showToast(locales.MsgCopiedMessageLink(menuCx))
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				return a.showMessageProperties != nil && a.showMessageProperties.Get() && msgCopy.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
					target := msgCopy
					if target.RoomID == "" {
						target.RoomID = roomIDFn()
					}
					a.openMessageProperties(&target)
				})
			},
		},
	)
}

func (a *App) statusGroupRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	expanded := core.NewSignal(cx, false)
	groupItemsFn := func() []*state.Message {
		return snapAt().StatusItems
	}
	roomIDFn := func() id.RoomID {
		if items := groupItemsFn(); len(items) > 0 && items[0] != nil && items[0].RoomID != "" {
			return items[0].RoomID
		}
		return a.selectedRoom.Get()
	}
	actorsFn := func() []statusGroupActor {
		return uniqueStatusGroupActors(groupItemsFn(), 3)
	}
	summaryTextFn := func() string {
		return locales.MsgRoomUpdates(cx, len(groupItemsFn()))
	}
	avatarStack := func(stackCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.Each(actorsFn, func(ac statusGroupActor) id.UserID { return ac.UserID }, func(itemCx *core.Scope, item func() statusGroupActor, idxFn func() int) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							marginLeft := core.Points(0)
							if idxFn() > 0 {
								marginLeft = -4
							}
							return core.Style{
								Width:        core.Pt(17),
								Height:       core.Pt(17),
								CornerRadius: 999,
								BorderWidth:  1.5,
								BorderColor:  p.Surface0,
								Margin:       core.Edges{Left: marginLeft},
								Overflow:     core.Hidden,
							}
						},
						Children: []core.Node{
							a.adwAvatar(
								itemCx,
								func() id.ContentURIString { return item().AvatarMXC },
								func() string { return item().Abbr },
								func() int { return item().ColorIndex },
								14, 999, 8.5,
							),
						},
					}
				}),
			},
		}
	}
	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Height:     core.Pt(1),
					FlexGrow:   1,
					MaxWidth:   core.Pt(72),
					Background: a.palette().Surface1,
					Opacity:    core.Alpha(0.7),
				}
			},
		}
	}

	return core.View{
		TestID: "status-group-row",
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: 24, Right: 24, Top: 6, Bottom: 6},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !expanded.Get() },
				Then: func(cCx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Width:          core.Pct(100),
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            10,
						},
						Children: []core.Node{
							hairline(),
							core.View{
								TestID:    "status-group-toggle",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgExpandRoomUpdates(cCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          6,
										Padding:      edgesXY(10, 4),
										CornerRadius: 999,
										Background:   p.Surface0,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.Surface1},
									}
								},
								Children: []core.Node{
									avatarStack(cCx),
									core.Text{
										ContentFunc: summaryTextFn,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: 12.5,
												Color:    a.palette().Subtext0,
											}
										},
									},
									core.Icon{
										SVG: lucide.ChevronDown(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   12,
												Color:      a.palette().Subtext0,
												FlexShrink: core.NoShrink,
											}
										},
									},
								},
							},
							hairline(),
						},
					}
				},
				Else: func(eCx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pct(100),
								MaxWidth:     core.Pt(560),
								CornerRadius: 12,
								Background:   a.palette().Surface0,
								Padding:      core.Edges{Left: 8, Right: 8, Top: 6, Bottom: 8},
								Gap:          2,
							}
						},
						Children: []core.Node{
							core.View{
								TestID:    "status-group-collapse",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgCollapseRoomUpdates(eCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(false) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Width:          core.Pct(100),
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(8, 4),
										CornerRadius:   8,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											avatarStack(eCx),
											core.Text{
												ContentFunc: summaryTextFn,
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   12,
														FontWeight: core.FontWeightSemibold,
														Color:      a.palette().Subtext0,
													}
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.MsgHide(eCx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12,
														Color:    a.palette().Subtext0,
													}
												},
											},
											core.Icon{
												SVG: lucide.ChevronUp(),
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   12,
														Color:      a.palette().Subtext0,
														FlexShrink: core.NoShrink,
													}
												},
											},
										},
									},
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:      core.Pct(100),
										Height:     core.Pt(1),
										Background: a.palette().Surface1,
										Margin:     core.Edges{Top: 2, Bottom: 4},
										Opacity:    core.Alpha(0.7),
									}
								},
							},
							core.Each(groupItemsFn, func(it *state.Message) id.EventID { return it.EventID }, func(rowCx *core.Scope, itemFn func() *state.Message, _ func() int) core.Node {
								return a.statusLineNode(rowCx, itemFn(), roomIDFn)
							}),
						},
					}
				},
			},
		},
	}
}

func (a *App) statusMessageRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	snap := snapAt()
	if snap.Kind == chatRowStatusGroup {
		return a.statusGroupRow(cx, snapAt)
	}
	m := snap.Msg
	if m == nil {
		return core.View{}
	}
	roomIDFn := func() id.RoomID {
		if cur := snapAt().Msg; cur != nil && cur.RoomID != "" {
			return cur.RoomID
		}
		return a.selectedRoom.Get()
	}
	return core.View{
		Style: core.Style{
			Width:   core.Pct(100),
			Padding: core.Edges{Left: 12, Right: 12, Top: 1, Bottom: 1},
		},
		Children: []core.Node{
			a.statusLineNode(cx, m, roomIDFn),
		},
	}
}

// messageRow renders one timeline row bound solely to its per-row snapshot
// signal. onHeadBodyLayout hears where a group head row's body, which its
// avatar aligns to, starts below any reply preview.
func (a *App) messageRow(cx *core.Scope, slot *chatRowSlot, highlighter textview.Highlighter, onHeadBodyLayout func(core.Points)) core.Node {
	snapAt := func() chatRowSnapshot { return slot.sig.Get() }
	msgAt := func() *state.Message { return slot.sig.Get().Msg }
	if initSnap := slot.sig.GetUntracked(); initSnap.Kind == chatRowStatus || initSnap.Kind == chatRowStatusGroup {
		return a.statusMessageRow(cx, snapAt)
	}
	isCompact := func() bool { return slot.sig.Get().Compact }

	canEditMsg := a.canEditMessage
	canDeleteMsg := a.canDeleteMessage
	editAction := func() { a.startEditMessage(msgAt()) }
	deleteAction := func() { a.startDeleteMessage(msgAt()) }

	retrySendAction := func() {
		m := msgAt()
		if m == nil || m.SendError == "" || m.TransactionID == "" || a.matrix == nil {
			return
		}
		roomID, txnID := m.RoomID, m.TransactionID
		go func() {
			if err := a.matrix.ResendMessage(context.Background(), roomID, txnID); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.MsgRetryFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			}
		}()
	}

	cancelSendAction := func() {
		m := msgAt()
		if m == nil || m.SendError == "" {
			return
		}
		roomID, evtID, txnID := m.RoomID, m.EventID, m.TransactionID
		if a.matrix != nil {
			go func() {
				if err := a.matrix.CancelFailedMessage(context.Background(), roomID, evtID, txnID); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.MsgCancelFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				}
			}()
			return
		}
		a.store.WithLock(func(st *state.Store) {
			tl := st.Timelines[roomID]
			out := tl[:0]
			for _, item := range tl {
				if item != nil && ((txnID != "" && item.TransactionID == txnID) || (evtID != "" && item.EventID == evtID)) {
					continue
				}
				out = append(out, item)
			}
			st.Timelines[roomID] = out
			st.TimelineRev[roomID]++
		})
		a.NotifyStateChanged()
	}

	retryMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != "" && m.TransactionID != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.RotateCw, func() string { return locales.MsgRetrySend(menuCx) }, retrySendAction)
		},
	}

	cancelFailedMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuDestructiveItemFunc(lucide.X, func() string { return locales.MsgCancelSend(menuCx) }, cancelSendAction)
		},
	}

	sendingBadge := func(showLabel bool) core.Node {
		children := []core.Node{
			nsui.Spinner{
				Size:      11,
				LineWidth: 1.5,
				Tint:      func() core.Color { return a.palette().Overlay1 },
			},
		}
		if showLabel {
			children = append(children, core.Text{
				ContentFunc: func() string { return locales.MsgSending(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						// The label's baseline, not the spinner's bottom, lines the badge up with the header timestamp.
						AlignSelf:  core.AlignBaseline,
						FontSize:   11.5,
						Color:      a.palette().Overlay1,
						FlexShrink: core.NoShrink,
					}
				},
			})
		}
		return core.View{
			LabelFunc: func() string { return locales.MsgSending(cx) },
			Tooltip:   a.tooltipFunc(func() string { return locales.MsgSendingEllipsis(cx) }),
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        4,
				FlexShrink: core.NoShrink,
			},
			Children: children,
		}
	}

	sendErrorBar := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != "" && !m.IsRedacted
		},
		Then: func(errCx *core.Scope) core.Node {
			actionChip := func(icon func() *core.SVG, label func() string, destructive bool, onPress func()) core.Node {
				return core.View{
					LabelFunc: label,
					Role:      core.RoleButton,
					OnPress:   func(core.PressEvent) { onPress() },
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          4,
							Padding:      edgesXY(8, 3),
							CornerRadius: 6,
							Background:   p.Surface0,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.Surface1},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: icon(),
							StyleFunc: func() core.Style {
								p := a.palette()
								c := p.Text
								if destructive {
									c = p.Red
								}
								return core.Style{FontSize: 11.5, Color: c, FlexShrink: core.NoShrink}
							},
						},
						core.Text{
							ContentFunc: label,
							MaxLines:    1,
							StyleFunc: func() core.Style {
								p := a.palette()
								c := p.Text
								if destructive {
									c = p.Red
								}
								return core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: c}
							},
						},
					},
				}
			}
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Margin:     core.Edges{Top: 4},
				},
				Children: []core.Node{
					core.View{
						Tooltip: a.tooltipFunc(func() string {
							if m := msgAt(); m != nil && m.SendError != "" {
								return m.SendError
							}
							return locales.MsgFailedToSend(errCx)
						}),
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        5,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.CircleAlert(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.palette().Red, FlexShrink: core.NoShrink}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.MsgFailedToSend(errCx) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   12,
										FontWeight: core.FontWeightMedium,
										Color:      a.palette().Red,
									}
								},
							},
						},
					},
					actionChip(lucide.RotateCw, func() string { return locales.MsgRetry(errCx) }, false, retrySendAction),
					actionChip(lucide.X, func() string { return locales.CommonCancel(errCx) }, true, cancelSendAction),
				},
			}
		},
	}

	editMenuItem := core.Show{
		When: func() bool { return canEditMsg(msgAt()) },
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Pencil, func() string { return locales.MsgEdit(menuCx) }, editAction)
		},
	}

	deleteMenuItem := core.Show{
		When: func() bool { return canDeleteMsg(msgAt()) },
		Then: func(menuCx *core.Scope) core.Node {
			return core.Group{
				a.adwContextMenuSeparator(),
				a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.MsgDelete(menuCx) }, deleteAction),
			}
		},
	}

	reportMenuItem := core.Show{
		When: func() bool { return a.canReportMessage(msgAt()) },
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Flag, func() string { return locales.ReportMessage(menuCx) }, func() {
				a.openReportMessage(msgAt())
			})
		},
	}

	copyMessageLinkMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && matrix.FormatMessageLink(m.RoomID, m.EventID) != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
				if m := msgAt(); m != nil {
					if link := matrix.FormatMessageLink(m.RoomID, m.EventID); link != "" {
						menuCx.SetClipboard(link)
						a.showToast(locales.MsgCopiedMessageLink(menuCx))
					}
				}
			})
		},
	}

	propertiesMenuItem := core.Show{
		When: func() bool {
			if a.showMessageProperties == nil || !a.showMessageProperties.Get() {
				return false
			}
			m := msgAt()
			return m != nil && m.EventID != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
				a.openMessageProperties(msgAt())
			})
		},
	}

	pinMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && !m.IsRedacted && !m.IsPending && m.EventID != "" && a.canPinInRoom(m.RoomID)
		},
		Then: func(menuCx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && a.isMessagePinned(m.RoomID, m.EventID)
				},
				Then: func(*core.Scope) core.Node {
					return a.adwContextMenuItemFunc(lucide.PinOff, func() string { return locales.MsgUnpin(menuCx) }, func() {
						if m := msgAt(); m != nil {
							a.togglePinMessage(menuCx, m.RoomID, m.EventID)
						}
					})
				},
				Else: func(*core.Scope) core.Node {
					return a.adwContextMenuItemFunc(lucide.Pin, func() string { return locales.MsgPin(menuCx) }, func() {
						if m := msgAt(); m != nil {
							a.togglePinMessage(menuCx, m.RoomID, m.EventID)
						}
					})
				},
			}
		},
	}

	editedTooltip := func() string {
		if m := msgAt(); m != nil && !m.EditedAt.IsZero() {
			return locales.MsgEditedAt(cx, locales.TimeShort(cx, m.EditedAt.Local()))
		}
		return locales.MsgEdited(cx)
	}

	editedBadge := func() core.Node {
		children := []core.Node{
			core.Icon{
				SVG: lucide.Pencil(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   11,
						Color:      a.palette().Overlay1,
						FlexShrink: core.NoShrink,
					}
				},
			},
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && !m.EditedAt.IsZero()
				},
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							if m := msgAt(); m != nil && !m.EditedAt.IsZero() {
								return locales.TimeShort(cx, m.EditedAt.Local())
							}
							return ""
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								// The time's baseline, not the icon's bottom, lines the badge up with the header timestamp.
								AlignSelf:  core.AlignBaseline,
								FontSize:   11.5,
								Color:      a.palette().Overlay1,
								FlexShrink: core.NoShrink,
							}
						},
					}
				},
			},
		}
		return core.View{
			LabelFunc: func() string { return locales.MsgEdited(cx) },
			Tooltip:   a.tooltipFunc(editedTooltip),
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        3,
				FlexShrink: core.NoShrink,
			},
			Children: children,
		}
	}

	insecureDeviceBadge := func() core.Node {
		return core.View{
			LabelFunc: func() string { return locales.MsgSenderDeviceInsecure(cx) },
			Tooltip:   a.tooltipFunc(func() string { return locales.MsgSenderDeviceInsecure(cx) }),
			OnPress: func(core.PressEvent) {
				if m := msgAt(); m != nil && m.Sender != "" {
					a.openUserDetails(cx, m.Sender, m.RoomID)
				}
			},
			Style: core.Style{
				AlignSelf:  core.AlignCenter,
				FlexShrink: core.NoShrink,
				Hover:      &core.Style{Opacity: core.Alpha(0.82)},
			},
			Children: []core.Node{
				core.Icon{
					SVG: lucide.ShieldAlert(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: a.palette().Overlay1}
					},
				},
			},
		}
	}
	showInsecureDevice := func(inBody bool) bool {
		m := msgAt()
		return m != nil && m.SenderDeviceInsecure && !m.IsRedacted && (isCompact() || isEmoteMessage(m)) == inBody
	}

	replyAction := func() { a.startReplyToMessage(msgAt()) }
	reactWith := func(key string) { a.toggleMessageReaction(cx, msgAt(), key) }
	senderIDFn := func() id.UserID {
		if m := msgAt(); m != nil {
			return m.Sender
		}
		return ""
	}
	msgRoomIDFn := func() id.RoomID {
		if m := msgAt(); m != nil {
			return m.RoomID
		}
		return ""
	}
	senderPowerLevel := core.NewMemo(cx, func() int {
		m := msgAt()
		if m == nil || m.RoomID == "" || m.Sender == "" {
			return 0
		}
		_ = a.rev.Get()
		var pl int
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[m.RoomID]; r == nil || r.DMUserID != "" {
				return
			}
			for _, mem := range st.Members[m.RoomID] {
				if mem.UserID == m.Sender {
					pl = mem.PowerLevel
					return
				}
			}
		})
		return pl
	})

	const maxReceipts = 3

	visibleReceipts := func() []state.Receipt {
		m := msgAt()
		if m == nil || len(m.Receipts) == 0 {
			return nil
		}
		if len(m.Receipts) > maxReceipts {
			return m.Receipts[:maxReceipts]
		}
		return m.Receipts
	}

	reactionsFn := func() []state.Reaction {
		m := msgAt()
		if m == nil || len(m.Reactions) == 0 {
			return nil
		}
		return m.Reactions
	}

	replyNode := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.ReplyTo != nil
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        7,
					Margin:     core.Edges{Left: 18, Bottom: 4},
				},
				Children: []core.Node{
					// Curved reply spine
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Width:       core.Pt(22),
								Height:      core.Pt(10),
								Borders:     core.Edges{Left: 2, Top: 2},
								BorderColor: p.Surface1,
								CornerRadii: core.Corners{TopLeft: 7},
								Margin:      core.Edges{Top: 5},
								FlexShrink:  core.NoShrink,
							}
						},
					},
					// Individual interactive pill for the replied-to user
					core.Show{
						When: func() bool {
							m := msgAt()
							return m != nil && m.ReplyTo != nil && m.ReplyTo.Sender != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwUserPill(cx, adwUserPillOptions{
								UserID: func() id.UserID {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.Sender
									}
									return ""
								},
								RoomID: func() id.RoomID {
									if m := msgAt(); m != nil {
										return m.RoomID
									}
									return a.selectedRoom.Get()
								},
								FallbackName: func() string {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return formatReplySenderName(locales.For(cx), m.ReplyTo)
									}
									return ""
								},
								FallbackAbbr: func() string {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.SenderAbbr
									}
									return ""
								},
								FallbackMXC: func() id.ContentURIString {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.SenderAvatarMXC
									}
									return ""
								},
								FallbackColor: func() int {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.ColorIndex
									}
									return 0
								},
								LabelFormat: func(name string) string { return locales.MsgRepliedUserLabel(cx, name) },
							})
						},
					},
					// Clickable replied-to snippet (left-click jumps to original message;
					// right-click opens the replied-to message's context menu)
					a.adwReplySnippetContextMenu(
						cx,
						core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						core.View{
							LabelFunc: func() string { return locales.ChatJumpToReplied(cx) },
							Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
							OnPress: func(core.PressEvent) {
								if m := msgAt(); m != nil && m.ReplyTo != nil && m.ReplyTo.EventID != "" {
									a.jumpToMessage(m.RoomID, m.ReplyTo.EventID)
								}
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									Width:        core.Pct(100),
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Padding:      edgesXY(6, 2),
									CornerRadius: 6,
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: p.HoverBG},
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										if m := msgAt(); m != nil && m.ReplyTo != nil {
											return formatReplyRefSnippet(locales.For(cx), m.ReplyTo)
										}
										return ""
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
							},
						},
						func() (*state.Message, bool) {
							if m := msgAt(); m != nil && m.ReplyTo != nil {
								return a.resolveReplyTargetMessage(m.RoomID, m.ReplyTo)
							}
							return nil, false
						},
					),
				},
			}
		},
	}

	receiptsRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, AutoMargin: core.SideLeft},
		Children: []core.Node{
			core.Each(visibleReceipts, func(r state.Receipt) id.UserID { return r.UserID }, func(cx *core.Scope, item func() state.Receipt, idxFn func() int) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						p := a.palette()
						marginLeft := core.Points(0)
						if idxFn() > 0 {
							marginLeft = -4
						}
						return core.Style{
							Width:        core.Pt(17),
							Height:       core.Pt(17),
							CornerRadius: 999,
							BorderWidth:  1.5,
							BorderColor:  p.ViewBG,
							Margin:       core.Edges{Left: marginLeft},
							Overflow:     core.Hidden,
						}
					},
					Children: []core.Node{
						a.adwAvatar(
							cx,
							func() id.ContentURIString { return item().AvatarMXC },
							func() string { return item().Abbr },
							func() int { return item().ColorIndex },
							14, 999, 8.5,
						),
					},
				}
			}),
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && len(m.Receipts) > maxReceipts
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Height:         core.Pt(17),
								Padding:        edgesXY(5, 0),
								Margin:         core.Edges{Left: 3},
								CornerRadius:   999,
								Background:     p.CardBG,
								BorderWidth:    1,
								BorderColor:    p.CardBorder,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if m := msgAt(); m != nil && len(m.Receipts) > maxReceipts {
										return fmt.Sprintf("+%d", len(m.Receipts)-maxReceipts)
									}
									return ""
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().Subtext0,
										FontSize:   10,
										FontWeight: core.FontWeightSemibold,
									}
								},
							},
						},
					}
				},
			},
		},
	}

	const (
		customReactionMaxEdge = 64
		reactionPillHeight    = core.Points(24) // 18pt custom emoji + 2pt*2 padding + 1pt*2 border
		reactionPillMaxWidth  = core.Points(180)
	)
	reactionsRow := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && len(m.Reactions) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Direction: core.Row,
					Wrap:      core.Wrap,
					Gap:       6,
					Margin:    core.Edges{Top: 5},
					MinWidth:  core.Pt(0),
					MaxWidth:  core.Pct(100),
				},
				Children: []core.Node{
					core.Each(reactionsFn, func(r state.Reaction) string { return r.Key }, func(cx *core.Scope, item func() state.Reaction, _ func() int) core.Node {
						isCustom := func() bool { return isMXCReactionKey(item().Key) }
						emoji := a.trackMedia(cx, func() matrix.MediaRef {
							r := item()
							if !isMXCReactionKey(r.Key) {
								return matrix.MediaRef{}
							}
							return matrix.MediaRef{MXC: id.ContentURIString(r.Key), Use: matrix.MediaEmoji, Size: customReactionMaxEdge}
						}, nil)

						pill := core.View{
							LabelFunc: func() string {
								r := item()
								if isMXCReactionKey(r.Key) {
									return locales.MsgCustomReactionCount(cx, strconv.Itoa(r.Count))
								}
								return locales.MsgReactionCount(cx, r.Key, strconv.Itoa(r.Count))
							},
							OnPress: func(core.PressEvent) {
								a.toggleMessageReaction(cx, msgAt(), item().Key)
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								r := item()
								bg := p.CardBG
								bc := p.CardBorder
								if r.Reacted {
									bg = p.ActiveBG
									bc = p.CardBorder
								}
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          4,
									Height:       core.Pt(reactionPillHeight),
									MinWidth:     core.Pt(0),
									MaxWidth:     core.Pt(reactionPillMaxWidth),
									FlexShrink:   core.Shrink(1),
									Padding:      edgesXY(8, 2),
									CornerRadius: 999,
									Overflow:     core.Hidden,
									Background:   bg,
									BorderWidth:  1,
									BorderColor:  bc,
									Hover:        &core.Style{Opacity: core.Alpha(0.88)},
								}
							},
							Children: []core.Node{
								core.Show{
									When: isCustom,
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{
												Width:          core.Pt(18),
												Height:         core.Pt(18),
												FlexShrink:     core.NoShrink,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											},
											Children: []core.Node{
												emoji.View(mediaViewSpec{
													Fit:   core.Contain,
													Style: fillBox,
													Loading: func(*core.Scope) core.Node {
														return nsui.Spinner{
															Size:      12,
															LineWidth: 1.5,
															Tint:      func() core.Color { return a.palette().Overlay1 },
														}
													},
													Placeholder: func(*core.Scope) core.Node {
														return core.Icon{
															SVG: lucide.Image(),
															StyleFunc: func() core.Style {
																return core.Style{FontSize: 13, Color: a.palette().Overlay0}
															},
														}
													},
												}),
											},
										}
									},
								},
								core.Show{
									When: func() bool { return !isCustom() },
									Then: func(cx *core.Scope) core.Node {
										return core.Text{
											ContentFunc: func() string {
												return formatReactionKeyText(item().Key)
											},
											MaxLines:      1,
											EllipsizeMode: core.EllipsizeTail,
											StyleFunc: func() core.Style {
												p := a.palette()
												c := p.Subtext1
												if item().Reacted {
													c = p.Text
												}
												return core.Style{
													FlexShrink: core.Shrink(1),
													MinWidth:   core.Pt(0),
													FontSize:   12,
													FontWeight: core.FontWeightSemibold,
													Color:      c,
												}
											},
										}
									},
								},
								core.Text{
									ContentFunc: func() string {
										return strconv.Itoa(item().Count)
									},
									MaxLines: 1,
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if item().Reacted {
											c = p.Text
										}
										return core.Style{
											FlexShrink: core.NoShrink,
											FontSize:   12,
											FontWeight: core.FontWeightSemibold,
											Color:      c,
										}
									},
								},
							},
						}
						return a.adwReactionPillContextMenu(cx, pill, msgAt, item)
					}),
				},
			}
		},
	}

	// Inline image, sticker or video thumbnail block (zero layout shift via
	// precomputed aspect-ratio box)
	isInlineMedia := func(m *state.Message) bool { return isImageMessage(m) || isVideoMessage(m) }
	inlineImageNode := core.Show{
		When: func() bool { return isInlineMedia(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			shown := func() bool { return a.mediaShown(msgAt()) }
			picture := a.trackMedia(cx, func() matrix.MediaRef {
				m := msgAt()
				if !isInlineMedia(m) || !a.mediaShown(m) {
					return matrix.MediaRef{}
				}
				return messageMediaRef(m, inlineImageMaxEdge)
			}, nil)

			isImageSaved := func() bool {
				m := msgAt()
				if m == nil || m.MediaMXC == "" {
					return false
				}
				dl, ok := a.downloadForMXC(m.MediaMXC)
				return ok && dl.Status == downloadDone && dl.Path != ""
			}

			stickerDetailsSig := core.NewSignal[*matrix.ReactionDetails](cx, nil)
			getStickerDetails := func() matrix.ReactionDetails {
				if d := stickerDetailsSig.Get(); d != nil {
					return *d
				}
				return matrix.ReactionDetails{}
			}
			refreshStickerDetails := func() {
				m := msgAt()
				if m == nil || !m.IsSticker || m.MediaMXC == "" {
					stickerDetailsSig.Set(nil)
					return
				}
				if a.reactionDetailsFn != nil {
					d := a.reactionDetailsFn(m.RoomID, m.EventID, string(m.MediaMXC))
					stickerDetailsSig.Set(&d)
					return
				}
				if a.matrix != nil {
					d := a.matrix.GetStickerEventDetails(context.Background(), m.RoomID, m.EventID, m.MediaMXC)
					stickerDetailsSig.Set(&d)
				}
			}

			return a.adwMessageContextMenu(
				cx,
				core.Style{AlignSelf: core.AlignStart},
				func(open bool, _ base.Reason) {
					if open {
						refreshStickerDetails()
					}
				},
				core.View{
					LabelFunc: func() string {
						if !shown() {
							return locales.MediaShowHidden(cx)
						}
						m := msgAt()
						switch {
						case m != nil && m.IsSticker:
							return locales.MsgViewStickerLabel(cx)
						case isVideoMessage(m):
							return locales.AttachPlayVideoLabel(cx)
						}
						return locales.AttachViewImageLabel(cx)
					},
					OnPress: func(core.PressEvent) {
						m := msgAt()
						if !isInlineMedia(m) {
							return
						}
						if !a.mediaShown(m) {
							a.revealMedia(m)
							return
						}
						a.lightbox.Set(lightboxTargetFromMessage(m))
					},
					StyleFunc: func() core.Style {
						p := a.palette()
						m := msgAt()
						w, h := core.Points(240), core.Points(160)
						bg := p.CardBG
						bw := core.Points(1)
						if m != nil {
							w, h = inlineImageBoxSize(m.MediaWidth, m.MediaHeight, m.IsSticker)
							if m.IsSticker && shown() {
								bg = core.Transparent
								bw = 0
							}
						}
						return core.Style{
							Width:          core.Pt(w),
							Height:         core.Pt(h),
							Margin:         core.Edges{Top: 4, Bottom: 2},
							Position:       core.Relative,
							CornerRadius:   10,
							Overflow:       core.Hidden,
							Background:     bg,
							BorderWidth:    bw,
							BorderColor:    p.CardBorder,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Show{
							When: shown,
							Then: func(*core.Scope) core.Node {
								return picture.View(mediaViewSpec{
									Fit:   core.Contain,
									Style: fillBox,
									Backdrop: func() bool {
										m := msgAt()
										return m != nil && !m.IsSticker
									},
									Loading: func(*core.Scope) core.Node {
										return nsui.Spinner{
											Size:      20,
											LineWidth: 2,
											Tint:      func() core.Color { return a.palette().Overlay1 },
										}
									},
									Placeholder: func(*core.Scope) core.Node {
										if isVideoMessage(msgAt()) {
											// The play button marks a video without a thumbnail.
											return core.Group{}
										}
										return core.Icon{
											SVG: lucide.Image(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 22, Color: a.palette().Overlay0}
											},
										}
									},
								})
							},
							Else: a.hiddenMediaPlaceholder,
						},
						core.Show{
							When: func() bool { return shown() && isVideoMessage(msgAt()) },
							Then: func(*core.Scope) core.Node {
								return a.videoBadges(func() time.Duration {
									if m := msgAt(); m != nil {
										return m.MediaDuration
									}
									return 0
								}, 44)
							},
						},
					},
				},
				msgAt,
				reactWith,
				a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
				a.adwContextMenuSeparator(),
				core.Show{
					When: func() bool {
						m := msgAt()
						return m != nil && m.IsSticker && m.MediaMXC != "" && !getStickerDetails().InPersonal
					},
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.ReactionSavePersonalPack(menuCx) }, func() {
							m := msgAt()
							if m == nil || m.MediaMXC == "" {
								return
							}
							suggested := ""
							if d := getStickerDetails(); d.SourcePack != nil && d.SourcePack.Shortcode != "" {
								suggested = d.SourcePack.Shortcode
							} else if b := strings.TrimSpace(m.Body); b != "" && !strings.Contains(b, "://") {
								suggested = matrix.SanitizeEmojiShortcode(b)
							}
							a.saveEmojiTarget.Set(&saveEmojiTarget{
								MXC:                m.MediaMXC,
								SuggestedShortcode: suggested,
								IsSticker:          true,
								MIME:               m.MediaMime,
								Width:              m.MediaWidth,
								Height:             m.MediaHeight,
								Size:               m.MediaSize,
							})
						})
					},
				},
				core.Show{
					When: func() bool {
						m := msgAt()
						d := getStickerDetails()
						return m != nil && m.IsSticker && d.SourcePack != nil && d.SourcePack.RoomID != "" && !d.Subscribed
					},
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Layers, func() string { return locales.ReactionAddPack(menuCx) }, func() {
							d := getStickerDetails()
							if d.SourcePack == nil || d.SourcePack.RoomID == "" || a.matrix == nil {
								return
							}
							ref := *d.SourcePack
							a.showToast(locales.MsgAddingStickerPack(cx))
							go func() {
								err := a.matrix.SubscribeToRoomPack(context.Background(), ref)
								cx.Post(func() {
									if err != nil {
										a.showToast(locales.ReactionAddPackFailed(cx, formatMatrixError(locales.For(cx), err)))
										return
									}
									a.showToast(locales.MsgAddedStickerPack(cx))
								})
							}()
						})
					},
				},
				core.Show{
					When: func() bool {
						m := msgAt()
						d := getStickerDetails()
						return m != nil && m.IsSticker && d.SourcePack != nil && d.SourcePack.RoomID != ""
					},
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string { return locales.ReactionOpenPackRoom(menuCx) }, func() {
							d := getStickerDetails()
							if d.SourcePack == nil || d.SourcePack.RoomID == "" {
								return
							}
							rid := d.SourcePack.RoomID
							var joined bool
							if a.store != nil {
								a.store.WithRLock(func(st *state.Store) {
									_, joined = st.Rooms[rid]
								})
							}
							if joined {
								a.navigateRoom(rid)
							} else {
								a.openUnjoinedDetails(cx, string(rid), d.SourcePack.Via)
							}
						})
					},
				},
				a.adwContextMenuItemFunc(func() *core.SVG {
					if isVideoMessage(msgAt()) {
						return lucide.Play()
					}
					return lucide.Maximize2()
				}, func() string {
					m := msgAt()
					switch {
					case m != nil && m.IsSticker:
						return locales.MsgViewSticker(cx)
					case isVideoMessage(m):
						return locales.AttachPlayVideo(cx)
					}
					return locales.AttachViewImage(cx)
				}, func() {
					if m := msgAt(); isInlineMedia(m) {
						a.lightbox.Set(lightboxTargetFromMessage(m))
					}
				}),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyImage(cx) }, func() {
					a.copyImageFromMessage(cx, msgAt())
				}),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if isImageSaved() {
						return locales.AttachOpenInApp(cx)
					}
					return locales.AttachDownload(cx)
				}, func() {
					a.startOrOpenAttachment(cx, msgAt())
				}),
				copyMessageLinkMenuItem,
				propertiesMenuItem,
				reportMenuItem,
				deleteMenuItem,
			)
		},
	}

	serverNoticeAt := func() *state.ServerNotice {
		m := msgAt()
		if m == nil || m.IsRedacted || m.ServerNotice == nil || !a.isServerNoticeRoom(m.RoomID) {
			return nil
		}
		return m.ServerNotice
	}
	serverNoticeLimit := func() string {
		limit, _ := serverNoticeCard(locales.For(cx), serverNoticeAt())
		return limit
	}
	serverNoticeContact := func() string {
		_, contact := serverNoticeCard(locales.For(cx), serverNoticeAt())
		return contact
	}
	serverNoticeNode := core.Show{
		When: func() bool { return serverNoticeLimit() != "" || serverNoticeContact() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "server-notice-card",
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						MaxWidth:     core.Pt(360),
						Padding:      edgesXY(4, 4),
						Margin:       core.Edges{Top: 4, Bottom: 2},
						CornerRadius: 10,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return serverNoticeLimit() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: edgesXY(7, 7)},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.TriangleAlert(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Subtext1}
										},
									},
									core.Text{
										ContentFunc: serverNoticeLimit,
										StyleFunc: func() core.Style {
											return core.Style{FlexShrink: core.Shrink(1), FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
										},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return serverNoticeContact() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID:    "server-notice-contact",
								LabelFunc: func() string { return locales.MsgServerNoticeContactAdmin(cx) },
								Tooltip:   a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), serverNoticeContact()) }),
								OnPress: func(core.PressEvent) {
									if u := serverNoticeContact(); u != "" {
										cx.OpenURL(u, nil)
									}
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          10,
										Padding:      edgesXY(7, 7),
										CornerRadius: 7,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if strings.HasPrefix(strings.ToLower(serverNoticeContact()), "mailto:") {
												return lucide.Mail()
											}
											return lucide.ExternalLink()
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Subtext1}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.MsgServerNoticeContactAdmin(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FlexShrink: core.Shrink(1), FontSize: 13.5, Color: a.palette().Blue}
										},
									},
								},
							}
						},
					},
				},
			}
		},
	}

	locationNode := core.Show{
		When: func() bool { return isLocationMessage(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			openMap := func() {
				if m := msgAt(); isLocationMessage(m) {
					cx.OpenURL(locationMapURL(m.Location), nil)
				}
			}
			isSelf := func() bool {
				m := msgAt()
				return isLocationMessage(m) && m.Location.Self
			}
			senderPill := a.adwUserPill(cx, adwUserPillOptions{
				UserID: senderIDFn,
				RoomID: msgRoomIDFn,
				FallbackName: func() string {
					if m := msgAt(); m != nil {
						return m.SenderName
					}
					return ""
				},
				TestID: "location-sender-pill",
			})
			title := func() string {
				m := msgAt()
				if !isLocationMessage(m) {
					return ""
				}
				if m.Location.Self {
					name := m.SenderName
					if name == "" {
						name = string(m.Sender)
					}
					return locales.MsgLocationOfUser(cx, name)
				}
				if m.Location.Description != "" {
					return m.Location.Description
				}
				return locales.MsgLocation(cx)
			}
			thumbNode := core.Show{
				When: func() bool {
					m := msgAt()
					return isLocationMessage(m) && m.Location.ThumbMXC != ""
				},
				Then: func(cx *core.Scope) core.Node {
					shown := func() bool { return a.mediaShown(msgAt()) }
					picture := a.trackMedia(cx, func() matrix.MediaRef {
						m := msgAt()
						if !isLocationMessage(m) || m.Location.ThumbMXC == "" || !a.mediaShown(m) {
							return matrix.MediaRef{}
						}
						loc := m.Location
						return matrix.MediaRef{MXC: loc.ThumbMXC, File: loc.ThumbFile, MIME: loc.ThumbMime, Use: matrix.MediaInline, Size: inlineImageMaxEdge}
					}, nil)
					return core.View{
						LabelFunc: func() string {
							if !shown() {
								return locales.MediaShowHidden(cx)
							}
							return locales.MsgLocationOpenMapLabel(cx, title())
						},
						OnPress: func(core.PressEvent) {
							if m := msgAt(); !a.mediaShown(m) {
								a.revealMedia(m)
								return
							}
							openMap()
						},
						StyleFunc: func() core.Style {
							w, h := core.Points(240), core.Points(160)
							if m := msgAt(); isLocationMessage(m) {
								w, h = inlineImageBoxSize(m.Location.ThumbWidth, m.Location.ThumbHeight, false)
							}
							p := a.palette()
							return core.Style{
								Width:          core.Pt(w),
								Height:         core.Pt(h),
								Margin:         core.Edges{Top: 4, Bottom: 2},
								CornerRadius:   10,
								Overflow:       core.Hidden,
								Background:     p.CardBG,
								BorderWidth:    1,
								BorderColor:    p.CardBorder,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Show{
								When: shown,
								Then: func(*core.Scope) core.Node {
									return picture.View(mediaViewSpec{
										Fit:   core.Contain,
										Style: fillBox,
										Loading: func(*core.Scope) core.Node {
											return nsui.Spinner{
												Size:      20,
												LineWidth: 2,
												Tint:      func() core.Color { return a.palette().Overlay1 },
											}
										},
										Placeholder: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.MapPin(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 22, Color: a.palette().Overlay0}
												},
											}
										},
									})
								},
								Else: a.hiddenMediaPlaceholder,
							},
						},
					}
				},
			}
			coords := func() string {
				if m := msgAt(); isLocationMessage(m) {
					return formatCoordinates(m.Location)
				}
				return ""
			}
			subtitle := func() string {
				m := msgAt()
				if !isLocationMessage(m) {
					return ""
				}
				if m.Location.Self && m.Location.Description != "" {
					return locales.MsgLocationDescriptionCoordinates(cx, m.Location.Description, formatCoordinates(m.Location))
				}
				return formatCoordinates(m.Location)
			}
			card := core.View{
				LabelFunc: func() string { return locales.MsgLocationOpenMapLabel(cx, title()) },
				Tooltip:   a.tooltipFunc(func() string { return locales.MsgLocationOpenMap(cx) }),
				OnPress:   func(core.PressEvent) { openMap() },
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						MaxWidth:     core.Pt(360),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      edgesXY(11, 9),
						Margin:       core.Edges{Top: 4, Bottom: 2},
						CornerRadius: 10,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
						Hover:        &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					core.Show{
						When: isSelf,
						Then: func(cx *core.Scope) core.Node {
							return a.adwAvatar(
								cx,
								func() id.ContentURIString {
									if m := msgAt(); m != nil {
										return m.SenderAvatarMXC
									}
									return ""
								},
								func() string {
									if m := msgAt(); m != nil {
										return m.SenderAbbr
									}
									return ""
								},
								func() int {
									if m := msgAt(); m != nil {
										return m.SenderColorIdx
									}
									return 0
								},
								36, 999, 14,
							)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(36),
										Height:         core.Pt(36),
										CornerRadius:   8,
										Background:     a.palette().HoverBG,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.MapPin(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 17, Color: a.palette().Subtext1}
										},
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.Text{
								SpansFunc: func() []core.Span {
									if isSelf() {
										return spliceTemplateSpans(locales.MsgLocationOfUser(cx, pillTokenA), pillSlot{Token: pillTokenA, Text: title(), Pill: senderPill})
									}
									return []core.Span{{Content: title()}}
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   13.5,
										LineHeight: 20,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								ContentFunc: subtitle,
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 11.5, Color: a.palette().Subtext0}
								},
							},
						},
					},
					core.View{
						Style: core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.ExternalLink(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 15, Color: a.palette().Subtext1}
								},
							},
						},
					},
				},
			}
			return a.adwMessageContextMenu(
				cx,
				core.Style{AlignSelf: core.AlignStart},
				nil,
				core.View{Children: []core.Node{thumbNode, card}},
				msgAt,
				reactWith,
				a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
				a.adwContextMenuSeparator(),
				a.adwContextMenuItemFunc(lucide.ExternalLink, func() string { return locales.MsgLocationOpenMap(cx) }, openMap),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgLocationCopyCoordinates(cx) }, func() {
					if c := coords(); c != "" {
						cx.SetClipboard(c)
						a.showToast(locales.MsgLocationCopiedCoordinates(cx))
					}
				}),
				copyMessageLinkMenuItem,
				propertiesMenuItem,
				reportMenuItem,
				deleteMenuItem,
			)
		},
	}

	// File / audio / video attachment card (zero layout shift with live ProgressRing)
	attachmentNode := core.Show{
		When: func() bool { return isAttachmentMessage(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			dlState := func() (downloadItem, bool) {
				m := msgAt()
				if m == nil {
					return downloadItem{}, false
				}
				return a.downloadForMXC(m.MediaMXC)
			}
			isDownloading := func() bool {
				dl, ok := dlState()
				return ok && dl.Status == downloadActive
			}
			isSaved := func() bool {
				dl, ok := dlState()
				return ok && dl.Status == downloadDone && dl.Path != ""
			}
			card := core.View{
				LabelFunc: func() string {
					if isSaved() {
						return locales.AttachOpenInAppLower(cx)
					}
					if isDownloading() {
						return locales.AttachDownloadingLabel(cx)
					}
					return locales.AttachDownloadLabel(cx)
				},
				Tooltip: a.tooltipFunc(func() string {
					if isSaved() {
						return locales.AttachOpenInAppLower(cx)
					}
					if isDownloading() {
						return locales.AttachDownloading(cx)
					}
					return locales.AttachDownload(cx)
				}),
				OnPress: func(core.PressEvent) {
					a.startOrOpenAttachment(cx, msgAt())
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						MaxWidth:     core.Pt(360),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      edgesXY(11, 9),
						Margin:       core.Edges{Top: 4, Bottom: 2},
						CornerRadius: 10,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
						Hover:        &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					// Leading file-type icon
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(36),
								Height:         core.Pt(36),
								CornerRadius:   8,
								Background:     a.palette().HoverBG,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVGFunc: func() *core.SVG {
									if m := msgAt(); m != nil {
										switch m.MsgType {
										case string(event.MsgAudio):
											return lucide.Music()
										}
									}
									return lucide.FileText()
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 17, Color: a.palette().Subtext1}
								},
							},
						},
					},
					// Filename + size/MIME metadata
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return attachmentTitle(locales.For(cx), msgAt()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   13.5,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return attachmentMeta(locales.For(cx), msgAt()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: 11.5,
										Color:    a.palette().Subtext0,
									}
								},
							},
						},
					},
					// Trailing download icon / live circular progress ring / Open in another app
					core.View{
						Style: core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Show{
								When: isDownloading,
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											dl, _ := dlState()
											return dl.progressPct()
										},
										Indeterminate: func() bool {
											dl, _ := dlState()
											return dl.Total <= 0
										},
										Size:      18,
										LineWidth: 2.2,
										Tint:      func() core.Color { return a.palette().Blue },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: isSaved,
										Then: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.ExternalLink(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.palette().Text}
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Download(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.palette().Subtext1}
												},
											}
										},
									}
								},
							},
						},
					},
				},
			}
			return a.adwMessageContextMenu(
				cx,
				core.Style{AlignSelf: core.AlignStart},
				nil,
				card,
				msgAt,
				reactWith,
				a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
				a.adwContextMenuSeparator(),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if isSaved() {
						return locales.AttachOpenInApp(cx)
					}
					return locales.AttachDownload(cx)
				}, func() {
					a.startOrOpenAttachment(cx, msgAt())
				}),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
					if m := msgAt(); m != nil && m.Body != "" {
						cx.SetClipboard(m.Body)
						a.showToast(locales.AttachCopiedFileName(cx))
					}
				}),
				copyMessageLinkMenuItem,
				propertiesMenuItem,
				reportMenuItem,
				deleteMenuItem,
			)
		},
	}

	selectedText := core.NewSignal(cx, "")
	rowSelected := core.NewMemo(cx, func() bool {
		if m := msgAt(); m != nil {
			return a.isMessageSelected(m.EventID)
		}
		return false
	})
	isMsgSelected := rowSelected.Get
	// hoveredLink is the link under the pointer, which the context menu
	// snapshots as it opens, as the pointer leaves the link for the menu.
	hoveredLink := core.NewSignal(cx, "")
	menuLink := core.NewSignal(cx, "")
	// Snapshot the selection when the context menu opens because
	// left-clicking a MenuItem clears the active text selection
	// on mouse-down before MenuItem.OnSelect runs on mouse-up.
	menuSelection := core.NewSignal(cx, "")

	rowMouseEnter := func(e core.MouseEvent) {
		if m := msgAt(); m != nil && m.EventID != "" {
			a.handleMessageRowMouseEnter(cx, m.RoomID, m.EventID, e)
		}
	}
	rowMouseLeave := func(e core.MouseEvent) {
		if m := msgAt(); m != nil && m.EventID != "" {
			a.handleMessageRowMouseLeave(m.RoomID, m.EventID, e)
		}
	}

	rowView := core.View{
		OnMouseEnter: rowMouseEnter,
		OnMouseLeave: rowMouseLeave,
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			hoverBG := p.HoverBG
			if isMsgSelected() {
				bg = p.messageSelectedBG()
				hoverBG = p.messageSelectedHoverBG()
			} else if m := msgAt(); m != nil && m.EventID != "" && a.highlightedEvent != nil && a.highlightedEvent.Get() == m.EventID {
				bg = p.ActiveBG
			}
			pad := core.Edges{Left: messageRowPadLeft, Right: 20, Top: messageRowPadTop, Bottom: messageRowPadBottom}
			if isCompact() {
				pad.Top = 2
			}
			return core.Style{
				Width:      core.Pct(100),
				Position:   core.Relative,
				Padding:    pad,
				Background: bg,
				Hover:      &core.Style{Background: hoverBG},
				Transition: core.Transition{
					Duration:   220 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionBackground,
				},
			}
		},
		Children: []core.Node{
			replyNode,
			core.View{
				OnLayout: func(b core.Bounds) {
					if !isCompact() {
						onHeadBodyLayout(b.Origin.Y)
					}
				},
				StyleFunc: func() core.Style {
					s := core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignStart,
						Gap:        12,
					}
					// A headerless emote head row still holds its avatar.
					if !isCompact() && isEmoteMessage(msgAt()) {
						s.MinHeight = core.Pt(messageAvatarMarginTop + messageAvatarSize)
					}
					return s
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:      core.Pt(messageAvatarSize),
							FlexShrink: core.NoShrink,
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							// Header: Sender + Timestamp (only for the first message in a group)
							core.Show{
								When: func() bool { return !isCompact() && !isEmoteMessage(msgAt()) },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignBaseline,
											Gap:        8,
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        5,
													FlexShrink: core.Shrink(1),
													MinWidth:   core.Pt(0),
												},
												Children: []core.Node{
													a.adwUserContextMenu(
														cx,
														core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														senderIDFn,
														msgRoomIDFn,
														core.View{
															LabelFunc: func() string { return locales.MsgViewUserDetails(cx) },
															OnPress: func(core.PressEvent) {
																if m := msgAt(); m != nil && m.Sender != "" {
																	a.openUserDetails(cx, m.Sender, m.RoomID)
																}
															},
															Style: core.Style{
																FlexShrink:   core.Shrink(1),
																MinWidth:     core.Pt(0),
																MaxWidth:     core.Pct(100),
																CornerRadius: 4,
																Hover:        &core.Style{Opacity: core.Alpha(0.82)},
															},
															Children: []core.Node{
																core.Text{
																	ContentFunc: func() string {
																		if m := msgAt(); m != nil {
																			return m.SenderName
																		}
																		return ""
																	},
																	MaxLines:      1,
																	EllipsizeMode: core.EllipsizeTail,
																	StyleFunc: func() core.Style {
																		idx := 0
																		if m := msgAt(); m != nil {
																			idx = m.SenderColorIdx
																		}
																		return core.Style{
																			FlexShrink: core.Shrink(1),
																			MinWidth:   core.Pt(0),
																			FontSize:   14,
																			FontWeight: core.FontWeightBold,
																			Color:      a.palette().UserColor(idx),
																		}
																	},
																},
															},
														},
													),
													a.adwRoleShieldBadge(cx, senderPowerLevel.Get),
												},
											},
											core.Show{
												When: func() bool { return !a.hasSelectedMessages() },
												Then: func(*core.Scope) core.Node {
													return core.Group{
														core.Text{
															ContentFunc: func() string {
																if m := msgAt(); m != nil {
																	return locales.TimeShort(cx, m.Timestamp.Local())
																}
																return ""
															},
															MaxLines: 1,
															StyleFunc: func() core.Style {
																return core.Style{
																	FlexShrink: core.NoShrink,
																	AutoMargin: core.SideLeft,
																	FontSize:   11.5,
																	Color:      a.palette().Overlay1,
																}
															},
														},
														core.Show{
															When: func() bool { return showInsecureDevice(false) },
															Then: func(*core.Scope) core.Node {
																return insecureDeviceBadge()
															},
														},
														core.Show{
															When: func() bool {
																m := msgAt()
																return m != nil && m.IsPending && m.SendError == "" && !m.IsRedacted
															},
															Then: func(*core.Scope) core.Node {
																return sendingBadge(true)
															},
														},
														core.Show{
															When: func() bool {
																m := msgAt()
																return m != nil && m.IsEdited && !m.IsRedacted
															},
															Then: func(*core.Scope) core.Node {
																return editedBadge()
															},
														},
													}
												},
											},
										},
									}
								},
							},
							// Inline image / sticker or file attachment (when applicable)
							inlineImageNode,
							attachmentNode,
							locationNode,
							serverNoticeNode,
							// Body + Read Receipts
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignEnd,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            12,
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return showMessageBodyText(msgAt()) },
										Then: func(cx *core.Scope) core.Node {
											return core.Show{
												When: func() bool { return usesRichMessageBody(msgAt()) },
												Then: func(cx *core.Scope) core.Node {
													var cachedDocReady bool
													var cachedDocFormatted bool
													var cachedDocSrc string
													var cachedDocEmote string
													var cachedDoc textview.Document
													return textview.TextView{
														DocumentFunc: func() textview.Document {
															m := msgAt()
															if m == nil {
																return textview.Document{}
															}
															formatted := isFormattedMessage(m)
															src := m.Body
															if formatted {
																src = m.FormattedBody
															}
															emote := ""
															if isEmoteMessage(m) {
																emote = locales.MsgEmote(cx, pillTokenA, emoteActionToken)
															}
															if cachedDocReady && cachedDocFormatted == formatted && cachedDocSrc == src && cachedDocEmote == emote {
																return cachedDoc
															}
															if formatted {
																cachedDoc = rewriteDocumentLinks(textview.ParseHTML(src))
															} else {
																cachedDoc = rewriteDocumentLinks(plainTextLinksDocument(src))
															}
															if emote != "" {
																cachedDoc = emoteDocument(emote, m, cachedDoc)
															}
															cachedDocReady = true
															cachedDocFormatted = formatted
															cachedDocSrc = src
															cachedDocEmote = emote
															return cachedDoc
														},
														CustomSpan: func(c textview.Custom) core.Span {
															return a.linkCustomSpan(cx, c, msgAt, hoveredLink)
														},
														Selectable: true,
														OnTextSelection: func(sel core.TextSelection) {
															selectedText.Set(sel.Text)
														},
														OpenLinks:   true,
														Highlighter: highlighter,
														StyleOf: func(part textview.Part) core.Style {
															return a.messageTextViewStyle(part, msgAt())
														},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Show{
														When: func() bool {
															m := msgAt()
															return m != nil && m.IsRedacted
														},
														Then: func(redCx *core.Scope) core.Node {
															redactorPill := a.adwUserPill(redCx, adwUserPillOptions{
																UserID: func() id.UserID {
																	if m := msgAt(); m != nil {
																		return m.RedactedBySender
																	}
																	return ""
																},
																RoomID: msgRoomIDFn,
																FallbackName: func() string {
																	if m := msgAt(); m != nil {
																		return m.RedactedByName
																	}
																	return ""
																},
															})
															senderPill := a.adwUserPill(redCx, adwUserPillOptions{
																UserID: senderIDFn,
																RoomID: msgRoomIDFn,
																FallbackName: func() string {
																	if m := msgAt(); m != nil {
																		return m.SenderName
																	}
																	return ""
																},
															})
															return core.View{
																Style: core.Style{
																	FlexGrow:   1,
																	MinWidth:   core.Pt(0),
																	Direction:  core.Row,
																	AlignItems: core.AlignCenter,
																	Gap:        6,
																},
																Children: []core.Node{
																	core.Icon{
																		SVG: lucide.Trash(),
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FontSize:   13,
																				Color:      a.palette().Overlay1,
																				FlexShrink: core.NoShrink,
																			}
																		},
																	},
																	core.Text{
																		SpansFunc: func() []core.Span {
																			return buildRedactedSpans(locales.For(redCx), msgAt(), redactorPill, senderPill)
																		},
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FlexGrow:   1,
																				MinWidth:   core.Pt(0),
																				FontSize:   13.5,
																				LineHeight: 20,
																				FontStyle:  core.FontStyleItalic,
																				Color:      a.palette().Overlay1,
																			}
																		},
																	},
																},
															}
														},
														Else: func(bodyCx *core.Scope) core.Node {
															return core.View{
																Selectable: true,
																OnTextSelection: func(sel core.TextSelection) {
																	selectedText.Set(sel.Text)
																},
																Style: core.Style{
																	FlexGrow: 1,
																	MinWidth: core.Pt(0),
																	Cursor:   core.CursorText,
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: func() string {
																			if m := msgAt(); m != nil {
																				return formatMessageBodyText(locales.For(bodyCx), m)
																			}
																			return ""
																		},
																		Selectable: core.SelectableOn,
																		StyleFunc: func() core.Style {
																			p := a.palette()
																			c := p.Text
																			if m := msgAt(); m != nil {
																				if m.DecryptionError != "" {
																					c = p.Overlay1
																				} else if m.IsPending {
																					c = p.Subtext0
																				}
																			}
																			return core.Style{
																				FlexGrow:       1,
																				FontSize:       14,
																				LineHeight:     21,
																				FontStyle:      noticeFontStyle(msgAt()),
																				Color:          c,
																				SelectionColor: p.SelectionBG,
																				Cursor:         core.CursorText,
																			}
																		},
																	},
																},
															}
														},
													}
												},
											}
										},
									},
									core.Show{
										When: func() bool { return !a.hasSelectedMessages() },
										Then: func(*core.Scope) core.Node {
											return core.Group{
												core.Show{
													When: func() bool {
														m := msgAt()
														return m != nil && m.IsPending && m.SendError == "" && !m.IsRedacted && isCompact()
													},
													Then: func(*core.Scope) core.Node {
														return sendingBadge(false)
													},
												},
												core.Show{
													When: func() bool {
														m := msgAt()
														return m != nil && m.IsEdited && !m.IsRedacted && isCompact()
													},
													Then: func(*core.Scope) core.Node {
														return editedBadge()
													},
												},
												core.Show{
													When: func() bool { return showInsecureDevice(true) },
													Then: func(*core.Scope) core.Node {
														return insecureDeviceBadge()
													},
												},
												receiptsRow,
											}
										},
									},
								},
							},
							sendErrorBar,
							reactionsRow,
						},
					},
					core.Show{
						When: a.hasSelectedMessages,
						Then: func(cbCx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									AlignSelf:      core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									AlignItems:     core.AlignCenter,
									FlexShrink:     core.NoShrink,
									Margin:         core.Edges{Left: 8},
								},
								Children: []core.Node{
									a.adwMessageSelectCheckbox(cbCx, isMsgSelected),
								},
							}
						},
					},
				},
			},
			core.Show{
				When: a.hasSelectedMessages,
				Then: func(ovCx *core.Scope) core.Node {
					downed := false
					return core.View{
						OnPressDown: func(core.PressEvent) {
							if m := msgAt(); m != nil && m.EventID != "" {
								downed = true
								a.beginSelectionDrag(m.RoomID, m.EventID)
							}
						},
						OnPressUp: func(core.PressEvent) {
							a.endSelectionDrag()
						},
						OnPress: func(core.PressEvent) {
							if !downed {
								if m := msgAt(); m != nil && m.EventID != "" {
									a.toggleMessageSelection(m.EventID)
								}
							}
							downed = false
						},
						OnMouseEnter: rowMouseEnter,
						OnMouseLeave: func(core.MouseEvent) { downed = false },
						Style: core.Style{
							Position: core.Absolute,
							Top:      core.Pt(0),
							Right:    core.Pt(0),
							Bottom:   core.Pt(0),
							Left:     core.Pt(0),
							Cursor:   core.CursorPointer,
						},
					}
				},
			},
		},
	}

	menuItems := append(a.linkMenuItems(menuLink.Get),
		core.Show{
			When: func() bool { return menuLink.Get() != "" },
			Then: func(*core.Scope) core.Node { return a.adwContextMenuSeparator() },
		},
		a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
		core.Show{
			When: func() bool {
				m := msgAt()
				return m != nil && m.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.CircleCheck, func() string { return locales.MsgSelect(menuCx) }, func() {
					if m := msgAt(); m != nil && m.EventID != "" {
						a.startMessageSelection(menuCx, m.EventID)
					}
				})
			},
		},
		retryMenuItem,
		cancelFailedMenuItem,
		editMenuItem,
		core.Show{
			When: func() bool {
				m := msgAt()
				return m != nil && m.Body != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(menuCx) }, func() {
					sel := menuSelection.Get()
					if sel == "" {
						sel = selectedText.Get()
					}
					if sel != "" {
						menuCx.SetClipboard(sel)
						a.showToast(locales.MsgCopied(menuCx))
						return
					}
					if m := msgAt(); m != nil && m.Body != "" {
						menuCx.SetClipboard(m.Body)
						a.showToast(locales.MsgCopiedMessage(menuCx))
					}
				})
			},
		},
		copyMessageLinkMenuItem,
		pinMenuItem,
		propertiesMenuItem,
		reportMenuItem,
		deleteMenuItem,
	)
	return a.adwMessageContextMenu(
		cx,
		core.Style{Width: core.Pct(100)},
		func(open bool, _ base.Reason) {
			if open {
				menuSelection.Set(selectedText.Get())
				menuLink.Set(hoveredLink.Get())
			}
		},
		rowView,
		msgAt,
		reactWith,
		menuItems...,
	)
}
