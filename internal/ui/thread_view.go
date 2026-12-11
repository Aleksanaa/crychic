// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// openThread shows the thread at root in roomID: in the right sidebar on wide
// windows, else in place of the chat.
func (a *App) openThread(roomID id.RoomID, root id.EventID) {
	if roomID == "" || root == "" {
		return
	}
	if a.selectedRoom.GetUntracked() != roomID {
		a.navigateRoom(roomID)
	}
	if a.threadRoot.GetUntracked() == root {
		a.rightPane.Set("thread")
		return
	}
	a.closeThread()
	cs := a.threadComposer
	cs.text.Set(a.threadDrafts[composerTarget{Room: roomID, Thread: root}])
	cs.replyTo.Set(nil)
	cs.editing.Set(nil)
	a.threadRoot.Set(root)
	a.rightPane.Set("thread")
	if a.matrix != nil {
		go func() {
			_ = a.matrix.OpenThread(context.Background(), roomID, root)
		}()
	}
}

// closeThread closes the selected room's open thread, keeping its draft.
// escapeChat closes an open thread, else leaves the open room for the room
// list. It reports whether there was either to leave.
func (a *App) escapeChat() bool {
	if a.threadPageOpen() {
		a.closeThread()
		return true
	}
	if a.selectedRoom.Get() == "" {
		return false
	}
	if a.isCompact() {
		a.mobilePane.Set("rooms")
	}
	a.deselectRoom()
	return true
}

func (a *App) closeThread() {
	root := a.threadRoot.GetUntracked()
	if root == "" {
		return
	}
	rid := a.selectedRoom.GetUntracked()
	key := composerTarget{Room: rid, Thread: root}
	if text := a.threadComposer.text.GetUntracked(); text != "" {
		a.threadDrafts[key] = text
	} else {
		delete(a.threadDrafts, key)
	}
	a.threadRoot.Set("")
	if a.rightPane.GetUntracked() == "thread" {
		a.rightPane.Set("")
	}
	if a.matrix != nil {
		a.matrix.CloseThread(rid)
	}
}

// threadPageOpen reports whether the open thread replaces the chat, as it
// does on windows too narrow for the right sidebar.
func (a *App) threadPageOpen() bool {
	return a.threadRoot.Get() != "" && !a.isWide()
}

// threadPage is the open thread shown in place of the chat, with a header
// that leads back to it.
func (a *App) threadPage(cx *core.Scope) core.Node {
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
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Height:      core.Pt(48),
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         8,
						Padding:     core.Edges{Left: 8, Right: 16},
						Borders:     core.Edges{Bottom: 1},
						BorderColor: a.palette().Hairline,
					}
				},
				Children: []core.Node{
					a.adwIconButtonFunc(cx,
						func() *core.SVG { return lucide.ArrowLeft() },
						func() string { return locales.ThreadBack(cx) },
						nil,
						a.closeThread),
					core.Text{
						ContentFunc: func() string { return locales.ThreadTitle(cx) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								MinWidth:   core.Pt(0),
								FontSize:   14.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
				},
			},
			a.threadPaneBody(cx),
		},
	}
}

// threadGroup is one sender group of the thread view.
type threadGroup struct {
	Key       string
	RowKeys   []string
	HasAvatar bool
}

func threadGroupsEqual(a, b []threadGroup) bool {
	return slices.EqualFunc(a, b, func(x, y threadGroup) bool {
		return x.Key == y.Key && x.HasAvatar == y.HasAvatar && slices.Equal(x.RowKeys, y.RowKeys)
	})
}

// threadPaneBody lists the open thread's root and replies above its composer.
func (a *App) threadPaneBody(cx *core.Scope) core.Node {
	highlighter := highlight.New(cx)
	scrollRef := new(core.Ref)
	groups := core.NewSignalFunc(cx, []threadGroup(nil), threadGroupsEqual)
	loadingOlder := core.NewSignal(cx, false)
	hasOlder := core.NewSignal(cx, false)
	rowSlots := make(map[string]*chatRowSlot)
	heads := make(map[string]*core.Signal[chatHeadSnapshot])
	nearBottom := true
	var lastSession, lastRev uint64
	var lastRead id.EventID
	// markRead sends a thread receipt for the newest reply while the user is
	// at the end of the thread.
	markRead := func(rid id.RoomID, root id.EventID, msgs []*state.Message) {
		if !nearBottom || a.matrix == nil {
			return
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			m := msgs[i]
			if m == nil || m.ThreadRoot != root || !isRealPersistableEvent(m) {
				continue
			}
			if m.EventID != lastRead {
				lastRead = m.EventID
				a.matrix.MarkThreadRead(context.Background(), rid, root, m.EventID)
			}
			return
		}
	}
	var lastMsgs []*state.Message

	cx.Effect(func() {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		root := a.threadRoot.Get()
		var msgs []*state.Message
		var session, rev uint64
		var loading, more bool
		a.store.WithRLock(func(st *state.Store) {
			tt := st.ThreadTimelines[rid]
			if tt == nil || tt.RootID != root {
				return
			}
			session, rev = tt.Session, tt.Rev
			msgs = slices.Clone(tt.Messages)
			loading = tt.LoadingOlder
			more = tt.HistoryStart != state.HistoryReached
		})
		cx.Untrack(func() {
			loadingOlder.Set(loading)
			hasOlder.Set(more)
			if session == lastSession && rev == lastRev {
				return
			}
			fresh := session != lastSession
			lastSession, lastRev = session, rev
			if fresh {
				clear(rowSlots)
				clear(heads)
				lastRead = ""
			}
			model := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs})
			var next []threadGroup
			for i, row := range model.Rows {
				snap := snapshotChatRow(row)
				if slot := rowSlots[row.Key]; slot != nil {
					slot.sig.Set(snap)
				} else {
					rowSlots[row.Key] = &chatRowSlot{sig: core.NewSignalFunc(cx, snap, chatRowSnapshotEqual), inThread: true}
				}
				if row.Kind == chatRowMessage && row.GroupHead >= 0 && row.GroupHead != i && len(next) > 0 {
					last := &next[len(next)-1]
					last.RowKeys = append(last.RowKeys, row.Key)
					continue
				}
				g := threadGroup{Key: row.Key, RowKeys: []string{row.Key}, HasAvatar: row.Kind == chatRowMessage}
				if g.HasAvatar {
					head := snapshotChatHead(row)
					if sig := heads[row.Key]; sig != nil {
						sig.Set(head)
					} else {
						heads[row.Key] = core.NewSignal(cx, head)
					}
				}
				next = append(next, g)
			}
			groups.Set(next)
			lastMsgs = msgs
			if fresh || nearBottom {
				cx.Post(func() { scrollRef.ScrollToEnd(false) })
			}
			markRead(rid, root, msgs)
		})
	})

	loadOlder := func() {
		if !hasOlder.GetUntracked() || loadingOlder.GetUntracked() || a.matrix == nil {
			return
		}
		rid := a.selectedRoom.GetUntracked()
		go func() { _ = a.matrix.PaginateThreadOlder(context.Background(), rid) }()
	}

	sendCurrent := func(formatted bool) {
		a.sendComposer(cx, a.threadComposer, formatted, func(id.RoomID) {
			nearBottom = true
			scrollRef.ScrollToEnd(true)
		})
	}
	currentRoom := func() state.Room {
		_ = a.rev.Get()
		var out state.Room
		a.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[a.selectedRoom.Get()]; ok {
				out = *r
			}
		})
		return out
	}

	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
		Children: []core.Node{
			core.Scroll{
				Ref:           scrollRef,
				AnchorContent: true,
				Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				OnScroll: func(ev core.ScrollEvent) {
					nearBottom = ev.ContentSize.Height-ev.Offset.Y-ev.Size.Height < 48
					markRead(a.selectedRoom.GetUntracked(), a.threadRoot.GetUntracked(), lastMsgs)
					if ev.Offset.Y < 200 {
						loadOlder()
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), Padding: core.Edges{Top: 8, Bottom: 8}},
						Children: []core.Node{
							core.Show{
								When: func() bool { return loadingOlder.Get() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:    core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(0, 8)},
										Children: []core.Node{nsui.Spinner{Size: 16, LineWidth: 2, Tint: func() core.Color { return a.palette().Subtext0 }}},
									}
								},
							},
							core.Each(groups.Get, func(g threadGroup) string { return g.Key },
								func(gcx *core.Scope, item func() threadGroup, _ func() int) core.Node {
									return a.threadMessageGroup(gcx, item, rowSlots, heads, highlighter)
								}),
						},
					},
				},
			},
			a.chatComposer(cx, a.threadComposer, currentRoom, func() bool { return a.composerCanSend(a.threadComposer) }, sendCurrent),
		},
	}
}

func (a *App) threadMessageGroup(
	cx *core.Scope,
	item func() threadGroup,
	rowSlots map[string]*chatRowSlot,
	heads map[string]*core.Signal[chatHeadSnapshot],
	highlighter textview.Highlighter,
) core.Node {
	groupKey := item().Key
	avatarTop := core.NewSignal(cx, messageRowPadTop+messageAvatarMarginTop)
	headFn := func() chatHeadSnapshot {
		if sig := heads[groupKey]; sig != nil {
			return sig.Get()
		}
		return chatHeadSnapshot{HeadKey: groupKey, Abbr: "?"}
	}
	children := []core.Node{
		core.Each(func() []string { return item().RowKeys }, func(k string) string { return k },
			func(rowCx *core.Scope, keyFn func() string, _ func() int) core.Node {
				rowKey := keyFn()
				slot := rowSlots[rowKey]
				if slot == nil {
					return nil
				}
				return a.messageRow(rowCx, slot, highlighter, func(y core.Points) {
					if rowKey != groupKey {
						return
					}
					if top := y + messageAvatarMarginTop; avatarTop.GetUntracked() != top {
						avatarTop.Set(top)
					}
				})
			}),
	}
	if item().HasAvatar {
		children = append(children, a.messageGroupAvatarGutter(cx, avatarTop, "", headFn))
	}
	return core.View{
		Style:    core.Style{Width: core.Pct(100), FlexShrink: core.NoShrink, Position: core.Relative},
		Children: children,
	}
}
