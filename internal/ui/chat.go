// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

const maxNewMsgAvatars = 6

type newMsgSender struct {
	UserID     id.UserID
	Abbr       string
	AvatarMXC  id.ContentURIString
	ColorIndex int
}

type timelineSnapshot struct {
	roomID         id.RoomID
	focusedSession uint64
	focusTargetID  id.EventID
	hasEndFooter   bool
	rev            uint64
	msgs           []*state.Message
}

func recentUnreadSenders(msgs []*state.Message, lastReadIdx int, selfID id.UserID, limit int) []newMsgSender {
	if len(msgs) == 0 || limit <= 0 {
		return nil
	}
	start := lastReadIdx + 1
	if start < 0 {
		start = 0
	}
	if start >= len(msgs) {
		return nil
	}
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]newMsgSender, 0, limit)
	for i := len(msgs) - 1; i >= start && len(out) < limit; i-- {
		m := msgs[i]
		if m == nil || m.IsPending || m.Sender == "" || (selfID != "" && m.Sender == selfID) {
			continue
		}
		if _, dup := seen[m.Sender]; dup {
			continue
		}
		seen[m.Sender] = struct{}{}
		abbr := m.SenderAbbr
		if abbr == "" {
			abbr = state.AbbrFor(m.SenderName)
		}
		out = append(out, newMsgSender{
			UserID:     m.Sender,
			Abbr:       abbr,
			AvatarMXC:  m.SenderAvatarMXC,
			ColorIndex: m.SenderColorIdx,
		})
	}
	return out
}

func formatNewMessagesLabel(msgs locales.Messages, count int) string {
	return msgs.ChatNewMessages(count)
}

// formatRoomSubtitle collapses multi-line room topics into a single line
// joined by " | " so the header bar subtitle never wraps across lines.
func formatRoomSubtitle(topic string) string {
	if topic == "" {
		return ""
	}
	normalized := strings.ReplaceAll(topic, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.ContainsRune(normalized, '\n') {
		return strings.TrimSpace(normalized)
	}
	rawLines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " | ")
}

func (a *App) chatPane(cx *core.Scope) core.Node {
	currentRoom := func() state.Room {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var out state.Room
		a.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[rid]; ok {
				out = *r
			}
		})
		return out
	}

	timelineMemo := core.NewMemoFunc(cx, func() timelineSnapshot {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		snap := timelineSnapshot{roomID: rid}
		a.store.WithRLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[rid]; ft != nil {
				snap.focusedSession = ft.Session
				snap.focusTargetID = ft.TargetEventID
				snap.hasEndFooter = ft.LoadingNewer || ft.HistoryEnd != state.HistoryReached
				snap.rev = ft.Rev
				snap.msgs = groupConsecutiveStatusMessages(ft.Messages)
				return
			}
			snap.rev = st.TimelineRev[rid]
			snap.msgs = groupConsecutiveStatusMessages(st.Timelines[rid])
		})
		return snap
	}, func(x, y timelineSnapshot) bool {
		return x.roomID == y.roomID && x.focusedSession == y.focusedSession && x.hasEndFooter == y.hasEndFooter && x.rev == y.rev
	})

	messagesFn := func() []*state.Message {
		return timelineMemo.Get().msgs
	}

	newMessagesCount := func() int {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		if rid == "" {
			return 0
		}
		var count int
		a.store.WithRLock(func(st *state.Store) {
			count, _ = st.UnreadCountAfterReadLocked(rid)
		})
		return count
	}

	newMsgSenders := func() []newMsgSender {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		if rid == "" {
			return nil
		}
		var out []newMsgSender
		a.store.WithRLock(func(st *state.Store) {
			count, lastReadIdx := st.UnreadCountAfterReadLocked(rid)
			if count <= 0 {
				return
			}
			out = recentUnreadSenders(st.Timelines[rid], lastReadIdx, st.Account.UserID, maxNewMsgAvatars)
		})
		return out
	}

	a.chatScroll.BindSignals(cx)
	a.chatScroll.vlist.SetOnLoadMoreAtStart(func(rid id.RoomID) {
		if a.matrix == nil {
			return
		}
		var focused bool
		a.store.WithRLock(func(st *state.Store) {
			focused = st.FocusedTimelines[rid] != nil
		})
		go func() {
			var err error
			if focused {
				err = a.matrix.PaginateFocusedOlder(context.Background(), rid)
			} else {
				err = a.matrix.PaginateOlder(context.Background(), rid)
			}
			if err != nil {
				a.chatScroll.vlist.RearmLoadMoreAtStart(rid)
			}
		}()
	})
	a.chatScroll.vlist.SetOnLoadMoreAtEnd(func(rid id.RoomID) {
		if a.matrix == nil {
			return
		}
		go func() {
			if err := a.matrix.PaginateFocusedNewer(context.Background(), rid); err != nil {
				a.chatScroll.vlist.RearmLoadMoreAtEnd(rid)
			}
		}()
	})
	a.bindChatAutoFollowEffects(cx, timelineMemo)

	typingText := func() string {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var names []string
		a.store.WithRLock(func(st *state.Store) {
			names = append(names, st.Typing[rid]...)
		})
		switch len(names) {
		case 0:
			return ""
		case 1:
			return locales.ChatTypingOne(cx, names[0])
		case 2:
			return locales.ChatTypingTwo(cx, names[0], names[1])
		default:
			return locales.ChatTypingMany(cx)
		}
	}

	canSend := func() bool {
		rid := a.selectedRoom.Get()
		if rid == "" {
			return false
		}
		if a.editingMsg.Get() != nil {
			return strings.TrimSpace(a.composerText.Get()) != ""
		}
		total, active, failed := a.roomUploadReadiness(rid)
		if active > 0 || failed > 0 {
			return false
		}
		return total > 0 || strings.TrimSpace(a.composerText.Get()) != ""
	}

	sendCurrent := func(formatted bool) {
		rid := a.selectedRoom.Get()
		text := strings.TrimSpace(a.composerText.Get())
		if rid == "" || a.matrix == nil {
			return
		}
		if edit := a.editingMsg.Get(); edit != nil {
			if text == "" {
				return
			}
			a.editingMsg.Set(nil)
			a.composerText.Set("")
			if text == strings.TrimSpace(edit.OrigBody) {
				return
			}
			targetID := edit.EventID
			editRoom := edit.RoomID
			if editRoom == "" {
				editRoom = rid
			}
			go func() {
				if err := a.matrix.EditMessage(context.Background(), editRoom, targetID, text, formatted); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.ChatEditFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				}
			}()
			return
		}
		total, active, failed := a.roomUploadReadiness(rid)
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
		reply := a.replyTo.Get()
		uploads := a.takeRoomReadyUploads(cx, rid)
		a.composerText.Set("")
		a.replyTo.Set(nil)
		a.prof.Record(uiprof.ActorUser, "user.send_message", string(rid), map[string]any{
			"has_text":     text != "",
			"upload_count": len(uploads),
			"formatted":    formatted,
		})
		a.chatScroll.ScrollToBottomAndMarkRead(cx, rid, true)
		go func() {
			ctx := context.Background()
			switch len(uploads) {
			case 0:
				if strings.HasPrefix(text, "//") {
					text = text[1:]
				} else if _, _, isCmd := matrix.ParseSlashCommand(text); isCmd {
					res, err := a.matrix.ExecuteSlashCommand(ctx, rid, text, reply)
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
						cx.Post(func() { a.selectRoom(joined) })
					}
					return
				}
				if err := a.matrix.SendText(ctx, rid, text, reply, formatted); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				}
			case 1:
				if err := a.matrix.SendMedia(ctx, rid, uploads[0].Content, text, reply); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				}
			default:
				for i, u := range uploads {
					var r *state.ReplyRef
					if i == 0 {
						r = reply
					}
					if err := a.matrix.SendMedia(ctx, rid, u.Content, "", r); err != nil {
						errCopy := err
						cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
						return
					}
				}
				if text != "" {
					if err := a.matrix.SendText(ctx, rid, text, nil, formatted); err != nil {
						errCopy := err
						cx.Post(func() { a.showToast(locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
					}
				}
			}
		}()
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.palette().ViewBG,
			}
		},
		Children: []core.Node{
			a.chatHeaderBar(cx, currentRoom),
			a.pinnedMessageBar(cx),
			a.chatTimeline(cx, currentRoom, timelineMemo, messagesFn, newMessagesCount, newMsgSenders),
			a.chatTypingStrip(typingText),
			a.chatComposer(cx, currentRoom, canSend, sendCurrent),
		},
	}
}

func (a *App) bindChatAutoFollowEffects(cx *core.Scope, timelineMemo *core.Memo[timelineSnapshot]) {
	cx.Effect(func() {
		a.chatScroll.OnTimelineChanged(cx, timelineMemo.Get())
	})

	prevFocused := true
	cx.Effect(func() {
		rid := a.selectedRoom.Get()
		focused := a.chatScroll.isChatFocused(cx, rid)
		wasFocused := prevFocused
		prevFocused = focused
		if focused && !wasFocused && rid != "" {
			a.chatScroll.OnFocusRegained(cx, rid)
		}
	})

	firstLang := true
	cx.Effect(func() {
		_ = a.language.Get()
		if firstLang {
			firstLang = false
			return
		}
		a.chatScroll.OnLanguageChanged()
	})
}

func (a *App) roomPinnedMessages(roomID id.RoomID) []state.PinnedMessage {
	if roomID == "" || a.store == nil {
		return nil
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var out []state.PinnedMessage
	a.store.WithRLock(func(st *state.Store) {
		if ps := st.PinnedMessages[roomID]; len(ps) > 0 {
			out = append([]state.PinnedMessage(nil), ps...)
		}
	})
	return out
}

func (a *App) isMessagePinned(roomID id.RoomID, eventID id.EventID) bool {
	if roomID == "" || eventID == "" {
		return false
	}
	for _, p := range a.roomPinnedMessages(roomID) {
		if p.EventID == eventID {
			return true
		}
	}
	return false
}

func (a *App) canPinInRoom(roomID id.RoomID) bool {
	if roomID == "" {
		return false
	}
	if a.matrix == nil {
		return true
	}
	return a.matrix.CanPinMessages(context.Background(), roomID)
}

func (a *App) togglePinMessage(cx *core.Scope, roomID id.RoomID, eventID id.EventID) {
	if roomID == "" || eventID == "" {
		return
	}
	pinned := a.isMessagePinned(roomID, eventID)
	if a.matrix == nil {
		a.store.WithLock(func(st *state.Store) {
			if pinned {
				list := st.PinnedMessages[roomID]
				out := list[:0]
				for _, p := range list {
					if p.EventID != eventID {
						out = append(out, p)
					}
				}
				if len(out) == 0 {
					delete(st.PinnedMessages, roomID)
				} else {
					st.PinnedMessages[roomID] = out
				}
				return
			}
			pm := state.PinnedMessage{
				EventID:  eventID,
				Preview:  state.MessagePreview{Kind: state.PreviewMessage},
				Resolved: true,
			}
			for _, m := range st.ActiveTimelineLocked(roomID) {
				if m != nil && m.EventID == eventID {
					pm.Sender = m.Sender
					pm.SenderName = m.SenderName
					if prev := matrix.BuildMessagePreview(m, "", true); prev.HasContent() {
						pm.Preview = prev
					}
					pm.Timestamp = m.Timestamp
					break
				}
			}
			st.PinnedMessages[roomID] = append([]state.PinnedMessage{pm}, st.PinnedMessages[roomID]...)
		})
		a.NotifyStateChanged()
		return
	}
	go func() {
		var err error
		if pinned {
			err = a.matrix.UnpinMessage(context.Background(), roomID, eventID)
		} else {
			err = a.matrix.PinMessage(context.Background(), roomID, eventID)
		}
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.ChatPinUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if pinned {
				a.showToast(locales.ChatMessageUnpinned(cx))
			} else {
				a.showToast(locales.ChatMessagePinned(cx))
			}
		})
	}()
}

// pinnedMessageBar renders a Telegram-style pinned message strip directly below
// the room header bar. Clicking jumps to the displayed pinned message (and
// cycles through multiple pins); the Pin button opens the full list dialog;
// the X button hides the bar locally until a new message is pinned.
func (a *App) pinnedMessageBar(cx *core.Scope) core.Node {
	pinIdx := core.NewSignal(cx, 0)

	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		cx.Untrack(func() {
			pinIdx.Set(0)
		})
	})

	visiblePins := func() []state.PinnedMessage {
		rid := a.selectedRoom.Get()
		pins := a.roomPinnedMessages(rid)
		if len(pins) == 0 {
			return nil
		}
		if a.dismissedPinRev != nil {
			_ = a.dismissedPinRev.Get()
		}
		a.dismissedPinMu.Lock()
		dismissedTop := a.dismissedPin[rid]
		a.dismissedPinMu.Unlock()
		if dismissedTop != "" && dismissedTop == pins[0].EventID {
			return nil
		}
		return pins
	}

	currentPin := func() (state.PinnedMessage, int, int) {
		pins := visiblePins()
		if len(pins) == 0 {
			return state.PinnedMessage{}, 0, 0
		}
		idx := pinIdx.Get()
		if idx < 0 || idx >= len(pins) {
			idx = 0
		}
		return pins[idx], idx, len(pins)
	}

	return core.Show{
		When: func() bool { return len(visiblePins()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "pinned-message-bar",
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Edges{Left: 16, Top: 6, Right: 10, Bottom: 6},
						Gap:         10,
						Background:  p.ViewBG,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					// Left Telegram-style vertical accent indicator (segmented when multiple pins)
					core.Dynamic(func(*core.Scope) core.Node {
						_, idx, total := currentPin()
						segs := total
						if segs < 1 {
							segs = 1
						}
						if segs > 4 {
							segs = 4
						}
						activeSeg := idx % segs
						bars := make([]core.Node, 0, segs)
						for i := 0; i < segs; i++ {
							isActive := i == activeSeg
							bars = append(bars, core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									bg := p.Surface2
									if isActive {
										bg = p.Blue
									}
									return core.Style{
										Width:        core.Pt(3),
										FlexGrow:     1,
										CornerRadius: 999,
										Background:   bg,
									}
								},
							})
						}
						return core.View{
							Style: core.Style{
								Width:      core.Pt(3),
								Height:     core.Pt(32),
								Gap:        2,
								FlexShrink: core.NoShrink,
							},
							Children: bars,
						}
					}),
					// Clickable title + snippet area
					core.View{
						LabelFunc: func() string { return locales.ChatJumpToPinned(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToPinned(cx) }),
						OnPress: func(core.PressEvent) {
							pm, idx, total := currentPin()
							if pm.EventID == "" {
								return
							}
							a.jumpToMessage(a.selectedRoom.Get(), pm.EventID)
							if total > 1 {
								pinIdx.Set((idx + 1) % total)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:     1,
								FlexShrink:   core.Shrink(1),
								MinWidth:     core.Pt(0),
								Gap:          1,
								Padding:      edgesXY(4, 2),
								CornerRadius: 6,
								Cursor:       core.CursorPointer,
								Hover:        &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									_, idx, total := currentPin()
									if total > 1 {
										return locales.ChatPinnedTitleOf(cx, strconv.Itoa(idx+1), strconv.Itoa(total))
									}
									return locales.ChatPinnedTitle(cx)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   12.5,
										FontWeight: core.FontWeightBold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									pm, _, _ := currentPin()
									msgs := locales.For(cx)
									snippet := formatPinnedSnippet(msgs, pm)
									if pm.SenderName != "" && snippet != "" {
										return msgs.PreviewSenderColon(pm.SenderName) + snippet
									}
									return snippet
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: 12.5,
										Color:    a.palette().Subtext0,
									}
								},
							},
						},
					},
					// View all pinned messages button (when > 1 pinned)
					core.Show{
						When: func() bool {
							_, _, total := currentPin()
							return total > 1
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Pin, func() string { return locales.ChatAllPinned(cx) }, nil, func() {
								a.pinnedOpen.Set(true)
							})
						},
					},
					// Dismiss pinned bar locally
					core.View{
						LabelFunc: func() string { return locales.ChatHidePinned(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatHidePinned(cx) }),
						OnPress: func(core.PressEvent) {
							rid := a.selectedRoom.Get()
							pins := a.roomPinnedMessages(rid)
							if rid != "" && len(pins) > 0 {
								a.dismissedPinMu.Lock()
								a.dismissedPin[rid] = pins[0].EventID
								a.dismissedPinMu.Unlock()
								a.dismissedPinRev.Update(func(v uint64) uint64 { return v + 1 })
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(28),
								Height:         core.Pt(28),
								FlexShrink:     core.NoShrink,
								CornerRadius:   7,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Hover:          &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.X(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 15, Color: a.palette().Subtext0}
								},
							},
						},
					},
				},
			}
		},
	}
}

func (a *App) chatHeaderBar(cx *core.Scope, currentRoom func() state.Room) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Height:         core.Pt(48),
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Edges{Left: 16, Right: 12},
				Gap:            12,
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    p.Hairline,
			}
		},
		Children: []core.Node{
			// Left: Back button (compact) + Room avatar + title + lock + topic
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					MinWidth:   core.Pt(0),
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        10,
				},
				Children: []core.Node{
					core.Show{
						When: a.isCompact,
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.ChatBackToRooms(cx) }, nil, func() {
								a.mobilePane.Set("rooms")
							})
						},
					},
					// Clickable room title area (avatar + title + lock + subtitle) -> Room Details
					core.View{
						LabelFunc: func() string { return locales.ChatRoomDetails(cx) },
						OnPress: func(core.PressEvent) {
							if rid := a.selectedRoom.Get(); rid != "" {
								a.openDetails(cx, rid)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:     1,
								MinWidth:     core.Pt(0),
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          10,
								Padding:      edgesXY(6, 4),
								CornerRadius: 8,
								Cursor:       core.CursorPointer,
								Hover:        &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							a.adwAvatarWithPresence(
								cx,
								func() id.UserID { return currentRoom().DMUserID },
								func() id.ContentURIString { return currentRoom().AvatarMXC },
								func() string {
									if r := currentRoom(); r.Abbr != "" {
										return r.Abbr
									}
									return "#"
								},
								func() int { return currentRoom().ColorIndex },
								32, 13,
								func() core.Color { return a.palette().ViewBG },
							),
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if r := currentRoom(); r.Name != "" {
														return r.Name
													}
													return locales.ChatSelectRoom(cx)
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   14.5,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().Text,
													}
												},
											},
											core.Show{
												When: func() bool { return currentRoom().IsEncrypted },
												Then: func(cx *core.Scope) core.Node {
													return core.Icon{
														SVG: lucide.Lock(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: 12.5, Color: a.palette().Green}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool { return formatRoomSubtitle(currentRoom().Topic) != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return formatRoomSubtitle(currentRoom().Topic) },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12,
														Color:    a.palette().Subtext0,
													}
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},

			// Right: Toolbar icons (Search, Members, Attachments — right sidebar when wide, popup when narrow)
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					a.adwIconButtonFunc(cx, lucide.Search, func() string { return locales.ChatSearchMessages(cx) }, func() bool {
						return a.isRightPaneActive("search")
					}, func() {
						a.toggleRightPane("search")
					}),
					a.adwIconButtonFunc(cx, lucide.Users, func() string { return locales.MembersTitle(cx) }, func() bool {
						return a.isRightPaneActive("members")
					}, func() {
						a.toggleRightPane("members")
					}),
					a.adwIconButtonFunc(cx, lucide.Paperclip, func() string { return locales.AttachTitle(cx) }, func() bool {
						return a.isRightPaneActive("attachments")
					}, func() {
						a.toggleRightPane("attachments")
					}),
				},
			},
		},
	}
}

func (a *App) chatTimeline(
	cx *core.Scope,
	currentRoom func() state.Room,
	timelineMemo *core.Memo[timelineSnapshot],
	messagesFn func() []*state.Message,
	newMessagesCount func() int,
	newMsgSenders func() []newMsgSender,
) core.Node {
	highlighter := highlight.New(cx)
	cx.OnKeyWith("pageup", core.KeyOptions{Repeat: true}, func() { a.chatScroll.PageScroll(cx, -1) })
	cx.OnKeyWith("pagedown", core.KeyOptions{Repeat: true}, func() { a.chatScroll.PageScroll(cx, 1) })
	return core.View{
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			FlexBasis:  core.Pt(0),
			MinHeight:  core.Pt(0),
			Position:   core.Relative,
		},
		Children: []core.Node{
			core.Scroll{
				TestID:        "chat-timeline-scroll",
				Ref:           &a.chatScroll.ref,
				AnchorContent: true,
				Style:         core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
				OnLayout: func(b core.Bounds) {
					a.chatScroll.OnLayout(cx, b)
				},
				OnScroll: func(ev core.ScrollEvent) {
					a.chatScroll.OnScroll(cx, a.selectedRoom.Get(), timelineMemo.Get().msgs, ev)
				},
				OnScrollDragStart: func(core.ScrollEvent) {
					a.chatScroll.OnDragStart(a.selectedRoom.Get())
				},
				OnScrollDragEnd: func(ev core.ScrollEvent) {
					a.chatScroll.OnDragEnd(a.selectedRoom.Get(), ev)
				},
				OnMomentumStart: func(core.ScrollEvent) {
					a.chatScroll.OnMomentumStart()
				},
				OnMomentumEnd: func(core.ScrollEvent) {
					a.chatScroll.OnMomentumEnd()
				},
				OnScrollEnd: func(core.ScrollEvent) {
					a.chatScroll.OnScrollEnd()
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(messagesFn()) == 0 },
						Then: func(emptyCx *core.Scope) core.Node {
							return a.adwStatusPageFunc(emptyCx, lucide.MessageCircle, func() string { return locales.ChatNoMessagesTitle(emptyCx) }, func() string { return locales.ChatNoMessagesDesc(emptyCx) })
						},
					},
					// Content wrapper with MinHeight = totalH (no bottomSpacer!)
					// so fast scrollbar drags past the overscan rows anchor on
					// this wrapper (Origin.Y == 0) instead of chasing a moving
					// bottomSpacer into blank space via AnchorContent.
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:      core.Pct(100),
								MinHeight:  core.Pt(a.chatScroll.vlist.totalHSig.Get()),
								Direction:  core.Column,
								FlexShrink: core.NoShrink,
								Position:   core.Relative,
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(messagesFn()) > 0 },
								Then: func(hdrCx *core.Scope) core.Node {
									hasMore := func() bool {
										_ = a.rev.Get()
										rid := a.selectedRoom.Get()
										var more bool
										a.store.WithRLock(func(st *state.Store) {
											if ft := st.FocusedTimelines[rid]; ft != nil {
												more = ft.LoadingOlder || ft.HistoryStart != state.HistoryReached
												return
											}
											if r := st.Rooms[rid]; r != nil {
												more = r.LoadingOlder || r.HistoryStart != state.HistoryReached
											}
										})
										return more
									}
									return core.View{
										NoScrollAnchor: true,
										Style: core.Style{
											Width:          core.Pct(100),
											Height:         core.Pt(vlistPadTop),
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Gap:            8,
											FlexShrink:     core.NoShrink,
										},
										Children: []core.Node{
											core.Show{
												When: hasMore,
												Then: func(*core.Scope) core.Node {
													return nsui.Spinner{
														Size:      14,
														LineWidth: 1.8,
														Tint:      func() core.Color { return a.palette().Subtext0 },
													}
												},
											},
											core.Text{
												ContentFunc: func() string {
													if hasMore() {
														return locales.ChatLoadingEarlier(cx)
													}
													return locales.ChatNoEarlier(cx)
												},
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12.5,
														Color:    a.palette().Subtext0,
													}
												},
											},
										},
									}
								},
							},
							core.View{
								NoScrollAnchor: true,
								OnLayout: func(b core.Bounds) {
									a.prof.NoteSpacerLayout(string(a.selectedRoom.Get()), "top", float32(b.Origin.Y), float32(b.Size.Height))
									a.chatScroll.vlist.OnTopSpacerLayout(b.Size.Height)
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Width:      core.Pct(100),
										Height:     core.Pt(a.chatScroll.vlist.topSpacerSig.Get()),
										FlexShrink: core.NoShrink,
									}
								},
							},
							core.Each(
								func() []visibleGroup { return a.chatScroll.vlist.visibleGroupsSig.Get() },
								func(g visibleGroup) string { return g.key },
								func(groupCx *core.Scope, group func() visibleGroup, _ func() int) core.Node {
									return a.chatMessageGroup(groupCx, messagesFn, group, highlighter)
								},
							),
							core.Show{
								When: func() bool { return timelineMemo.Get().hasEndFooter },
								Then: func(ftrCx *core.Scope) core.Node {
									return core.View{
										NoScrollAnchor: true,
										Style: core.Style{
											Position:       core.Absolute,
											Left:           core.Pt(0),
											Right:          core.Pt(0),
											Bottom:         core.Pt(0),
											Height:         core.Pt(vlistPadTop),
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Gap:            8,
										},
										Children: []core.Node{
											nsui.Spinner{
												Size:      14,
												LineWidth: 1.8,
												Tint:      func() core.Color { return a.palette().Subtext0 },
											},
											core.Text{
												ContentFunc: func() string { return locales.ChatLoadingNewer(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12.5,
														Color:    a.palette().Subtext0,
													}
												},
											},
										},
									}
								},
							},
						},
					},
				},
			},
			a.chatNewMessagesPill(cx, func() bool { return timelineMemo.Get().focusedSession != 0 }, newMessagesCount, newMsgSenders),
		},
	}
}

// chatMessageGroup renders a message group's mounted rows in one box. The
// sender avatar sits in that box's gutter as a sticky view, so the core pins
// it to the viewport top while any of the group shows and the group's end
// pushes it out.
func (a *App) chatMessageGroup(cx *core.Scope, messagesFn func() []*state.Message, group func() visibleGroup, highlighter textview.Highlighter) core.Node {
	// avatarTop is where the head row shows its avatar, below any reply
	// preview. Until the head row lays out, the group's head is above the
	// mounted window, where the avatar pins anyway.
	avatarTop := core.NewSignal(cx, messageRowPadTop+messageAvatarMarginTop)
	headAt := func() *state.Message {
		list, idx := messagesFn(), group().head
		if idx < 0 || idx >= len(list) {
			return nil
		}
		return list[idx]
	}
	return core.View{
		Style: core.Style{
			Width:      core.Pct(100),
			FlexShrink: core.NoShrink,
			Position:   core.Relative,
		},
		Children: []core.Node{
			core.Each(
				func() []visibleRow { return group().rows },
				func(r visibleRow) string { return r.key },
				func(rowCx *core.Scope, itemFn func() visibleRow, _ func() int) core.Node {
					onHeadBodyLayout := func(y core.Points) {
						if itemFn().index != group().head {
							return
						}
						if top := y + messageAvatarMarginTop; avatarTop.GetUntracked() != top {
							avatarTop.Set(top)
						}
					}
					return core.View{
						OnLayout: func(b core.Bounds) {
							a.chatScroll.OnRowMeasured(itemFn().key, b.Origin.Y, b.Size.Height)
						},
						Style: core.Style{
							Width:      core.Pct(100),
							FlexShrink: core.NoShrink,
						},
						Children: []core.Node{
							a.messageRow(rowCx, messagesFn, func() int { return itemFn().index }, highlighter, onHeadBodyLayout),
						},
					}
				},
			),
			core.Show{
				When: func() bool { return group().head >= 0 },
				Then: func(avatarCx *core.Scope) core.Node {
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
						Children: []core.Node{
							core.View{
								TestID: "sticky-avatar:" + group().key,
								Style: core.Style{
									Position: core.Sticky,
									Top:      core.Pt(avatarStickyInset),
								},
								Children: []core.Node{a.messageSenderAvatar(avatarCx, headAt)},
							},
						},
					}
				},
			},
		},
	}
}

func (a *App) chatNewMessagesPill(cx *core.Scope, isFocused func() bool, newMessagesCount func() int, newMsgSenders func() []newMsgSender) core.Node {
	hasUnread := func() bool { return newMessagesCount() > 0 }
	return core.Show{
		When: func() bool { return isFocused() || hasUnread() || a.chatScroll.IsAwayFromBottom() },
		Then: func(pillCx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Position:      core.Absolute,
					Left:          core.Pt(0),
					Right:         core.Pt(0),
					Bottom:        core.Pt(12),
					ZIndex:        10,
					AlignItems:    core.AlignCenter,
					PointerEvents: core.PointerEventsBoxNone,
				},
				Children: []core.Node{
					core.View{
						LabelFunc: func() string {
							if hasUnread() {
								return locales.ChatJumpToNew(cx)
							}
							if isFocused() {
								return locales.ChatJumpToLatest(cx)
							}
							return locales.ChatGoToBottom(cx)
						},
						Tooltip: a.tooltipFunc(func() string {
							if hasUnread() || isFocused() {
								return locales.ChatJumpToLatest(cx)
							}
							return locales.ChatGoToBottom(cx)
						}),
						OnPress: func(core.PressEvent) {
							if rid := a.selectedRoom.Get(); rid != "" {
								a.prof.Record(uiprof.ActorUser, "user.click_new_messages_pill", string(rid), map[string]any{
									"unread": newMessagesCount(),
								})
								a.chatScroll.ScrollToBottomAndMarkRead(cx, rid, true)
							}
						},
						StyleFunc: func() core.Style {
							p := a.palette()
							bg := p.PopoverBG
							bw := core.Points(1)
							bc := p.CardBorder
							hover := &core.Style{Background: p.Surface0}
							active := &core.Style{Background: p.Surface1}
							if hasUnread() {
								bg = p.Blue
								bw = 0
								bc = core.Transparent
								hover = &core.Style{Opacity: core.Alpha(0.92)}
								active = &core.Style{Opacity: core.Alpha(0.84)}
							}
							return core.Style{
								Height:         core.Pt(36),
								Padding:        edgesXY(13, 0),
								CornerRadius:   999,
								Background:     bg,
								BorderWidth:    bw,
								BorderColor:    bc,
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            8,
								Cursor:         core.CursorPointer,
								Shadows:        []core.BoxShadow{{Offset: core.Point{Y: 4}, Blur: 14, Color: p.ShadowColor}},
								Hover:          hover,
								Active:         active,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.ArrowDown(),
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext1
									if hasUnread() {
										c = p.AccentFG
									}
									return core.Style{
										FontSize: 14,
										Color:    c,
									}
								},
							},
							// Half-overlapped avatars of up to 6 recent active users (only when unread > 0)
							core.Show{
								When: func() bool { return hasUnread() && len(newMsgSenders()) > 0 },
								Then: func(avCx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
										},
										Children: []core.Node{
											core.Each(newMsgSenders, func(s newMsgSender) id.UserID { return s.UserID }, func(itemCx *core.Scope, item func() newMsgSender, idxFn func() int) core.Node {
												return core.View{
													StyleFunc: func() core.Style {
														p := a.palette()
														idx := idxFn()
														marginLeft := core.Points(0)
														if idx > 0 {
															marginLeft = -10
														}
														return core.Style{
															Position:     core.Relative,
															ZIndex:       maxNewMsgAvatars - idx,
															Width:        core.Pt(23),
															Height:       core.Pt(23),
															CornerRadius: 999,
															BorderWidth:  1.5,
															BorderColor:  p.Blue,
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
															20, 999, 10,
														),
													},
												}
											}),
										},
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									if hasUnread() {
										return formatNewMessagesLabel(locales.For(cx), newMessagesCount())
									}
									if isFocused() {
										return locales.ChatJumpToLatest(cx)
									}
									return locales.ChatGoToBottom(cx)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									p := a.palette()
									if hasUnread() {
										return core.Style{
											FontSize:   13,
											FontWeight: core.FontWeightBold,
											Color:      p.AccentFG,
										}
									}
									return core.Style{
										FontSize:   13,
										FontWeight: core.FontWeightSemibold,
										Color:      p.Text,
									}
								},
							},
						},
					},
				},
			}
		},
	}
}

func (a *App) chatTypingStrip(typingText func() string) core.Node {
	// Fixed height avoids vertical timeline shift when typing state toggles.
	return core.View{
		Style: core.Style{
			Height:         core.Pt(18),
			FlexShrink:     core.NoShrink,
			JustifyContent: core.JustifyCenter,
			Padding:        core.Edges{Left: 22, Right: 22},
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return typingText() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: typingText,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize: 12,
								Color:    a.palette().Subtext0,
							}
						},
					}
				},
			},
		},
	}
}

const (
	composerLineH = core.Points(20)
	composerPadV  = core.Points(12)
	composerMinH  = core.Points(32)
	composerMaxH  = core.Points(160)
)

// composerHeightForContent quantizes the multiline input's reported content
// height into whole-line steps so CJK/emoji/Latin fallback font-metric
// differences never cause single-line height jitter.
func composerHeightForContent(contentH core.Points) core.Points {
	if contentH <= composerLineH*1.45 {
		return composerMinH
	}
	lines := int(math.Round(float64(contentH) / float64(composerLineH)))
	if lines < 2 {
		lines = 2
	}
	return min(composerMaxH, composerPadV+core.Points(lines)*composerLineH)
}

func appendComposerCustomEmoji(existing, shortcode string) string {
	token := ":" + shortcode + ":"
	if strings.HasSuffix(existing, " ") || strings.HasSuffix(existing, "\n") || strings.HasSuffix(existing, "\t") {
		return existing + token + " "
	}
	return existing + " " + token + " "
}

func (a *App) chatComposer(cx *core.Scope, currentRoom func() state.Room, canSend func() bool, sendCurrent func(formatted bool)) core.Node {
	composerInputRef := new(core.Ref)
	composerFocused := core.NewSignal(cx, false)
	composing := core.NewSignal(cx, false)
	composerHeight := core.NewSignal(cx, composerMinH)
	emojiPickerOpen := core.NewSignal(cx, false)
	dragOver := core.NewSignal(cx, false)
	cx.Effect(func() {
		if a.replyTo.Get() != nil || a.editingMsg.Get() != nil {
			cx.Post(func() {
				if a.replyTo.GetUntracked() != nil || a.editingMsg.GetUntracked() != nil {
					composerInputRef.Focus()
				}
			})
		}
	})
	suggest := core.NewSuggest(cx, core.SuggestOptions{
		Triggers: []core.SuggestTrigger{
			{Text: "/", AtStart: true},
			{Text: "@"},
			{Text: "#"},
		},
	})
	cx.OnKeyWith("ctrl+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		if composerFocused.Get() {
			sendCurrent(false)
		}
	})
	// The composer keeps the focus while the user reads, so Page Up and Page
	// Down page the timeline from it instead of moving its caret.
	pageKey := core.KeyOptions{When: core.KeyAlways, FocusWithin: composerInputRef, Repeat: true}
	cx.OnKeyWith("pageup", pageKey, func() { a.chatScroll.PageScroll(cx, -1) })
	cx.OnKeyWith("pagedown", pageKey, func() { a.chatScroll.PageScroll(cx, 1) })
	cx.OnKey("ctrl+v", func() {
		if composerFocused.Get() || a.selectedRoom.Get() == "" {
			return
		}
		if a.joinOpen.Get() || a.settingsOpen.Get() || a.deleteTarget.Get() != nil || a.saveEmojiTarget.Get() != nil || a.leaveRoomTarget.Get() != "" {
			return
		}
		a.pasteClipboardMediaIfPresent(cx)
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if !composerFocused.Get() || suggest.Open() {
			return
		}
		if a.editingMsg.Get() != nil {
			a.editingMsg.Set(nil)
			a.composerText.Set("")
			composerHeight.Set(composerMinH)
			return
		}
		if a.replyTo.Get() != nil {
			a.replyTo.Set(nil)
		}
	})
	return core.View{
		TestID: "chat-composer",
		OnFileDragEnter: func() {
			dragOver.Set(true)
		},
		OnFileDragLeave: func() {
			dragOver.Set(false)
		},
		OnFileDrop: func(uris []string) {
			dragOver.Set(false)
			a.enqueueDroppedURIs(cx, a.selectedRoom.Get(), uris)
		},
		Style: core.Style{
			FlexShrink: core.NoShrink,
			Padding:    core.Edges{Left: 18, Top: 6, Right: 18, Bottom: 16},
		},
		Children: []core.Node{
			// Unified Libadwaita composer card (Drop zone + Reply/Edit banner + uploads + single-row bar)
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					bc := p.CardBorder
					if dragOver.Get() || composerFocused.Get() {
						bc = p.Blue
					}
					return core.Style{
						FlexShrink:   core.NoShrink,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  bc,
						CornerRadius: 14,
						Overflow:     core.Hidden,
					}
				},
				Children: []core.Node{
					// Expanded drag-and-drop prompt when files are dragged over the composer
					core.Show{
						When: dragOver.Get,
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID: "composer-drop-zone",
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										MinHeight:      core.Pt(96),
										Padding:        edgesXY(16, 16),
										Gap:            6,
										Background:     p.SidebarBG,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Upload(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 22, Color: a.palette().Subtext1}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ChatDropTitle(cx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   14,
												FontWeight: core.FontWeightSemibold,
												Color:      a.palette().Text,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ChatDropDesc(cx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: 12,
												Color:    a.palette().Subtext0,
											}
										},
									},
								},
							}
						},
					},
					// Reply banner (seamlessly integrated with 1px bottom hairline)
					core.Show{
						When: func() bool { return a.replyTo.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(12, 7),
										Background:     p.SidebarBG,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        6,
											FlexGrow:   1,
											MinWidth:   core.Pt(0),
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ChatReplyingTo(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.NoShrink,
														FontSize:   12.5,
														Color:      a.palette().Subtext0,
													}
												},
											},
											core.Show{
												When: func() bool {
													r := a.replyTo.Get()
													return r != nil && r.Sender != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return a.adwUserPill(cx, adwUserPillOptions{
														UserID: func() id.UserID {
															if r := a.replyTo.Get(); r != nil {
																return r.Sender
															}
															return ""
														},
														FallbackName: func() string {
															if r := a.replyTo.Get(); r != nil {
																return formatReplySenderName(locales.For(cx), r)
															}
															return ""
														},
														FallbackAbbr: func() string {
															if r := a.replyTo.Get(); r != nil {
																return r.SenderAbbr
															}
															return ""
														},
														FallbackMXC: func() id.ContentURIString {
															if r := a.replyTo.Get(); r != nil {
																return r.SenderAvatarMXC
															}
															return ""
														},
														FallbackColor: func() int {
															if r := a.replyTo.Get(); r != nil {
																return r.ColorIndex
															}
															return 0
														},
														LabelFormat: func(name string) string { return locales.ChatReplyingToLabel(cx, name) },
													})
												},
											},
											a.adwReplySnippetContextMenu(
												cx,
												core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
												core.View{
													LabelFunc: func() string { return locales.ChatJumpToReplied(cx) },
													Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
													OnPress: func(core.PressEvent) {
														if r := a.replyTo.Get(); r != nil && r.EventID != "" {
															a.jumpToMessage(a.selectedRoom.Get(), r.EventID)
														}
													},
													StyleFunc: func() core.Style {
														return core.Style{
															Width:        core.Pct(100),
															Padding:      edgesXY(6, 2),
															CornerRadius: 6,
															Cursor:       core.CursorPointer,
															Hover:        &core.Style{Background: a.palette().HoverBG},
														}
													},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string {
																r := a.replyTo.Get()
																if r == nil {
																	return ""
																}
																return formatReplyRefSnippet(locales.For(cx), r)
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
													return a.resolveReplyTargetMessage(a.selectedRoom.Get(), a.replyTo.Get())
												},
											),
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatCancelReply(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatCancelReply(cx) }),
										OnPress:   func(core.PressEvent) { a.replyTo.Set(nil) },
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(24),
												Height:         core.Pt(24),
												CornerRadius:   999,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.palette().HoverBG},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Subtext0}
												},
											},
										},
									},
								},
							}
						},
					},

					// Editing banner (seamlessly integrated with 1px bottom hairline)
					core.Show{
						When: func() bool { return a.editingMsg.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(12, 7),
										Background:     p.SidebarBG,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
									}
								},
								Children: []core.Node{
									core.View{
										LabelFunc: func() string { return locales.ChatJumpToEdited(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
										OnPress: func(core.PressEvent) {
											if e := a.editingMsg.Get(); e != nil && e.EventID != "" {
												a.jumpToMessage(a.selectedRoom.Get(), e.EventID)
											}
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:     1,
												MinWidth:     core.Pt(0),
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          6,
												Padding:      edgesXY(6, 2),
												CornerRadius: 6,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: a.palette().HoverBG},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Pencil(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Subtext0, FlexShrink: core.NoShrink}
												},
											},
											core.Text{
												ContentFunc: func() string {
													e := a.editingMsg.Get()
													if e == nil {
														return ""
													}
													return locales.ChatEditingMessage(cx, strings.ReplaceAll(strings.TrimSpace(e.OrigBody), "\n", " "))
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow: 1,
														FontSize: 12.5,
														Color:    a.palette().Subtext0,
													}
												},
											},
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatCancelEdit(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatCancelEditTooltip(cx) }),
										OnPress: func(core.PressEvent) {
											a.editingMsg.Set(nil)
											a.composerText.Set("")
											composerHeight.Set(composerMinH)
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(24),
												Height:         core.Pt(24),
												CornerRadius:   999,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.palette().HoverBG},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Subtext0}
												},
											},
										},
									},
								},
							}
						},
					},

					// Expanded upward area for active/pending file & image uploads
					a.composerUploadsTray(cx),

					// Compact single-row bar: [Attach] [Multiline input] [Emoji] [Send]
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignEnd,
							Padding:    edgesXY(8, 6),
							Gap:        4,
						},
						Children: []core.Node{
							// Attach file or image (.flat circular)
							core.View{
								LabelFunc: func() string { return locales.UploadPickerButton(cx) },
								Tooltip:   a.tooltipFunc(func() string { return locales.ChatAttachTooltip(cx) }),
								OnPress:   func(core.PressEvent) { a.pickAndUploadFiles(cx) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										FlexShrink:     core.NoShrink,
										CornerRadius:   999,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Paperclip(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Subtext1}
										},
									},
								},
							},
							// Multiline message input
							core.Input{
								Ref:            composerInputRef,
								Value:          a.composerText.Get,
								Suggest:        suggest,
								Multiline:      true,
								SubmitBehavior: core.SubmitBehaviorSubmit,
								ReturnKeyType:  core.ReturnKeySend,
								PlaceholderFunc: func() string {
									if r := currentRoom(); r.Name != "" {
										return locales.ChatMessagePlaceholder(cx, r.Name)
									}
									return locales.ChatWriteMessage(cx)
								},
								OnChange: func(s string) {
									a.composerText.Set(s)
									if s == "" {
										composerHeight.Set(composerMinH)
									}
									if a.matrix != nil && a.selectedRoom.Get() != "" {
										a.matrix.SetTyping(context.Background(), a.selectedRoom.Get(), len(s) > 0)
									}
								},
								OnContentSizeChange: func(sz core.Size) {
									if a.composerText.Get() == "" {
										composerHeight.Set(composerMinH)
										return
									}
									composerHeight.Set(composerHeightForContent(sz.Height))
								},
								OnFocus:             func() { composerFocused.Set(true) },
								OnBlur:              func() { composerFocused.Set(false) },
								OnCompositionChange: func(c core.Composition) { composing.Set(c.Composing) },
								OnPaste:             func(pe core.PasteEvent) { a.handleComposerPaste(cx, pe) },
								OnSubmit:            func(string) { sendCurrent(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									h := composerMinH
									if a.composerText.Get() != "" {
										h = composerHeight.Get()
									}
									return core.Style{
										FlexGrow:          1,
										FlexShrink:        core.Shrink(1),
										MinWidth:          core.Pt(0),
										Height:            core.Pt(h),
										Padding:           core.Edges{Left: 4, Top: 6, Right: 4, Bottom: 6},
										FontSize:          14,
										LineHeight:        composerLineH,
										TextAlignVertical: core.TextAlignVerticalTop,
										Color:             p.Text,
										SelectionColor:    p.SelectionBG,
									}
								},
							},
							// Emojis & stickers picker (.flat circular, right-anchored)
							base.Popover{
								Open: emojiPickerOpen.Get,
								OnOpenChange: func(open bool, _ base.Reason) {
									emojiPickerOpen.Set(open)
								},
								Placement:     core.PlaceTop,
								Align:         core.AlignEnd,
								Offset:        8,
								Margin:        8,
								LabelFunc:     func() string { return locales.ChatEmojisStickers(cx) },
								TestID:        "composer-emoji-button",
								Tooltip:       a.tooltipFunc(func() string { return locales.ChatEmojisStickers(cx) }),
								StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: 6}},
								EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
								StyleFunc: func() core.Style {
									p := a.palette()
									bg := core.Transparent
									if emojiPickerOpen.Get() {
										bg = p.ActiveBG
									}
									return core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										FlexShrink:     core.NoShrink,
										CornerRadius:   999,
										Background:     bg,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								PopupStyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Padding:      core.All(0),
										CornerRadius: 10,
										Background:   p.PopoverBG,
										BorderWidth:  1,
										BorderColor:  p.CardBorder,
										Overflow:     core.Hidden,
										Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
										Transition: core.Transition{
											Duration:   140 * time.Millisecond,
											Easing:     snappyCurve,
											Properties: core.TransitionOpacity | core.TransitionTransform,
										},
									}
								},
								Trigger: core.Icon{
									SVG: lucide.FaceSlightlySmiling(),
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if emojiPickerOpen.Get() {
											c = p.Text
										}
										return core.Style{FontSize: 16, Color: c}
									},
								},
								Children: []core.Node{
									core.Show{
										When: emojiPickerOpen.Get,
										Then: func(pickerCx *core.Scope) core.Node {
											return a.emojiPickerPanel(pickerCx, emojiPickerOptions{
												RoomID:           a.selectedRoom.Get,
												AllowFreeform:    false,
												AllowCustomPacks: true,
												AllowStickers:    true,
												OnCancel:         func() { emojiPickerOpen.Set(false) },
												OnSelect: func(emoji string) {
													a.composerText.Set(a.composerText.Get() + emoji)
													emojiPickerOpen.Set(false)
												},
												OnSelectCustom: func(em state.CustomEmoji) {
													a.composerText.Set(appendComposerCustomEmoji(a.composerText.Get(), em.Shortcode))
													emojiPickerOpen.Set(false)
												},
												OnSelectSticker: func(pack state.CustomEmojiPack, em state.CustomEmoji) {
													emojiPickerOpen.Set(false)
													rid := a.selectedRoom.Get()
													if rid == "" || a.matrix == nil {
														return
													}
													var replyEvtID id.EventID
													if r := a.replyTo.Get(); r != nil {
														replyEvtID = r.EventID
														a.replyTo.Set(nil)
													}
													var srcRef *matrix.ImageSourcePackRef
													if pack.RoomID != "" {
														srcRef = &matrix.ImageSourcePackRef{
															RoomID:    pack.RoomID,
															StateKey:  pack.StateKey,
															Shortcode: em.Shortcode,
														}
													}
													go func() {
														if err := a.matrix.SendSticker(context.Background(), rid, em, srcRef, replyEvtID); err != nil {
															errCopy := err
															cx.Post(func() { a.showToast(locales.ChatSendStickerFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
														}
													}()
												},
											})
										},
									},
								},
							},
							// Circular Send / Save Edit button (.suggested-action when active, calm .flat when empty)
							core.View{
								LabelFunc: func() string {
									if a.editingMsg.Get() != nil {
										return locales.ChatSaveEdit(cx)
									}
									return locales.ChatSendMessage(cx)
								},
								Tooltip: a.tooltipFunc(func() string { return locales.ChatSendTooltip(cx) }),
								OnPress: func(core.PressEvent) { sendCurrent(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									active := canSend()
									st := core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										FlexShrink:     core.NoShrink,
										CornerRadius:   999,
										Background:     core.Transparent,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
									if active {
										st.Background = p.Blue
										st.Cursor = core.CursorPointer
										st.Hover = &core.Style{Opacity: core.Alpha(0.90)}
									}
									return st
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return a.editingMsg.Get() != nil },
										Then: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Check(),
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Overlay0
													if canSend() {
														c = p.AccentFG
													}
													return core.Style{FontSize: 15, Color: c}
												},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.SendHorizontal(),
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Overlay0
													if canSend() {
														c = p.AccentFG
													}
													return core.Style{FontSize: 15, Color: c}
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},
			// Up in an empty composer edits the newest own message. Bound only
			// while empty so it never steals caret movement from typed text.
			core.Show{When: func() bool {
				return composerFocused.Get() && !composing.Get() && a.composerText.Get() == "" && a.editingMsg.Get() == nil
			}, Then: func(cx *core.Scope) core.Node {
				cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() {
					a.startEditMessage(a.lastEditableMessage(a.selectedRoom.Get()))
				})
				return nil
			}},
			a.composerSuggestPopup(cx, suggest, func(trigger, query string) []composerSuggestItem {
				switch trigger {
				case "/":
					return slashCommandSuggestItems(cx, query)
				case "@":
					return a.mentionSuggestItems(a.selectedRoom.Get(), query)
				case "#":
					return a.roomSuggestItems(cx, query)
				default:
					return nil
				}
			}),
		},
	}
}
