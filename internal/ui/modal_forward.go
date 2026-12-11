// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// forwardRequest is what the forward dialog sends on: messages of one room in
// the order they were sent.
type forwardRequest struct {
	From   id.RoomID
	Events []id.EventID
	// EvtTypes are the distinct event types among Events, each of which a
	// target room must accept.
	EvtTypes []string
	// Preview summarizes the message when there is only one.
	Preview *state.ReplyRef
}

// canForwardMessage reports whether m is a sent message or sticker that can
// be read, so its content can be forwarded.
func canForwardMessage(m *state.Message) bool {
	return isRealPersistableEvent(m) && m.SendError == "" && !m.IsRedacted && m.DecryptionError == "" && !m.IsStatus
}

func forwardEventType(m *state.Message) string {
	if m.IsSticker {
		return event.EventSticker.Type
	}
	return event.EventMessage.Type
}

// newForwardRequest makes a request for msgs, which are in timeline order.
// It returns nil unless every message can be forwarded and all come from
// one room.
func newForwardRequest(msgs []*state.Message) *forwardRequest {
	if len(msgs) == 0 {
		return nil
	}
	req := &forwardRequest{From: msgs[0].RoomID}
	for _, m := range msgs {
		if !canForwardMessage(m) || m.RoomID != req.From {
			return nil
		}
		req.Events = append(req.Events, m.EventID)
		if t := forwardEventType(m); !slices.Contains(req.EvtTypes, t) {
			req.EvtTypes = append(req.EvtTypes, t)
		}
	}
	if len(msgs) == 1 {
		req.Preview = state.ReplyRefFromMessage(msgs[0])
	}
	return req
}

func (a *App) openForward(m *state.Message) {
	if req := newForwardRequest([]*state.Message{m}); req != nil && a.forwardTarget != nil {
		a.forwardTarget.Set(req)
	}
}

// selectedForwardRequest is the forward of the selected messages, or nil
// unless every one of them can be forwarded.
func (a *App) selectedForwardRequest() *forwardRequest {
	if a.selectedMsgs == nil || a.store == nil || len(a.selectedMsgs.Get()) == 0 {
		return nil
	}
	return newForwardRequest(a.selectedMessagesChronological(a.selectedRoom.Get()))
}

func (a *App) canForwardSelectedMessages() bool { return a.selectedForwardRequest() != nil }

// forwardSelectedMessages leaves selection and opens the forward dialog for
// what was selected.
func (a *App) forwardSelectedMessages() {
	req := a.selectedForwardRequest()
	if req == nil || a.forwardTarget == nil {
		return
	}
	a.clearMessageSelection()
	a.forwardTarget.Set(req)
}

// forwardTargetRooms lists the rooms a forward can go to: rooms that are not
// spaces and that sendable accepts, matching query by name, address, direct
// chat partner or room ID. Without a query they come in the sidebar's
// activity order; with one, rooms whose name or address starts with it come
// first.
func forwardTargetRooms(rooms []state.Room, query string, sendable func(id.RoomID) bool) []state.Room {
	var out []state.Room
	for _, r := range rooms {
		if !r.IsSpace && sendable(r.ID) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(x, y state.Room) int {
		if c := y.SortingTimestamp.Compare(x.SortingTimestamp); c != 0 {
			return c
		}
		if c := cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); c != 0 {
			return c
		}
		return cmp.Compare(x.ID, y.ID)
	})
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return out
	}
	var prefix, other []state.Room
	for _, r := range out {
		name := strings.ToLower(r.Name)
		alias := strings.ToLower(string(r.CanonicalAlias))
		dm := strings.ToLower(string(r.DMUserID))
		switch {
		case strings.HasPrefix(name, q),
			alias != "" && (strings.HasPrefix(alias, q) || strings.HasPrefix(strings.TrimPrefix(alias, "#"), q)),
			dm != "" && (strings.HasPrefix(dm, q) || strings.HasPrefix(strings.TrimPrefix(dm, "@"), q)):
			prefix = append(prefix, r)
		case strings.Contains(name, q), strings.Contains(alias, q), strings.Contains(dm, q),
			strings.Contains(strings.ToLower(string(r.ID)), q):
			other = append(other, r)
		}
	}
	return append(prefix, other...)
}

// forwardRoomSubtitle is the line under a room's name: the partner of a
// direct chat, else the room's address.
func forwardRoomSubtitle(r state.Room) string {
	if r.DMUserID != "" {
		return string(r.DMUserID)
	}
	return string(r.CanonicalAlias)
}

// forwardSendable reports which of rooms accept every type in evtTypes and
// were not replaced by an upgrade.
func (a *App) forwardSendable(ctx context.Context, rooms []id.RoomID, evtTypes []string) map[id.RoomID]bool {
	ok := make(map[id.RoomID]bool, len(rooms))
	if a.forwardSendableFn == nil && a.matrix == nil {
		return ok
	}
	for _, rid := range rooms {
		if a.forwardSendableFn != nil {
			ok[rid] = a.forwardSendableFn(ctx, rid, evtTypes)
			continue
		}
		if a.matrix.IsRoomReplaced(ctx, rid) {
			continue
		}
		ok[rid] = !slices.ContainsFunc(evtTypes, func(t string) bool { return !a.matrix.CanSendEvent(ctx, rid, t) })
	}
	return ok
}

func (a *App) sendForward(ctx context.Context, to id.RoomID, req *forwardRequest) error {
	if a.forwardMessagesFn != nil {
		return a.forwardMessagesFn(ctx, to, req.From, req.Events)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.ForwardMessages(ctx, to, req.From, req.Events)
}

func (a *App) forwardDialog(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	selected := core.NewSignal[id.RoomID](cx, "")
	// sendable is nil until the rooms a forward can go to are known.
	sendable := core.NewSignal[*map[id.RoomID]bool](cx, nil)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	listRef := new(core.Ref)
	var gen uint64

	cx.Effect(func() {
		req := a.forwardTarget.Get()
		cx.Untrack(func() {
			gen++
			query.Set("")
			selected.Set("")
			sendable.Set(nil)
			busy.Set(false)
			errText.Set("")
			if req == nil {
				return
			}
			var ids []id.RoomID
			a.store.WithRLock(func(st *state.Store) {
				for rid, r := range st.Rooms {
					if r != nil && !r.IsSpace {
						ids = append(ids, rid)
					}
				}
			})
			myGen, types := gen, req.EvtTypes
			go func() {
				ok := a.forwardSendable(context.Background(), ids, types)
				cx.Post(func() {
					if gen == myGen {
						sendable.Set(&ok)
					}
				})
			}()
		})
	})

	roomsMemo := core.NewMemoFunc(cx, func() []state.Room {
		_ = a.rev.Get()
		set := sendable.Get()
		if set == nil {
			return nil
		}
		ok := *set
		var rooms []state.Room
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil {
					rooms = append(rooms, *r)
				}
			}
		})
		return forwardTargetRooms(rooms, query.Get(), func(rid id.RoomID) bool { return ok[rid] })
	}, nil)
	roomAt := func(i int) (state.Room, bool) {
		rooms := roomsMemo.Get()
		if i < 0 || i >= len(rooms) {
			return state.Room{}, false
		}
		return rooms[i], true
	}
	selectedIndex := func() int {
		sel := selected.Get()
		return slices.IndexFunc(roomsMemo.Get(), func(r state.Room) bool { return r.ID == sel })
	}

	closeDialog := func() { a.forwardTarget.Set(nil) }
	submit := func() {
		req := a.forwardTarget.GetUntracked()
		to := selected.GetUntracked()
		if req == nil || to == "" || busy.GetUntracked() {
			return
		}
		room, ok := roomAt(core.Untracked(cx, selectedIndex))
		if !ok {
			return
		}
		busy.Set(true)
		errText.Set("")
		myGen := gen
		go func() {
			err := a.sendForward(context.Background(), to, req)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				closeDialog()
				a.showToast(locales.ModalForwardedTo(cx, room.Name))
			})
		}()
	}
	step := func(delta int) {
		rooms := roomsMemo.GetUntracked()
		if len(rooms) == 0 || busy.GetUntracked() {
			return
		}
		i := core.Untracked(cx, selectedIndex)
		switch {
		case i < 0 && delta > 0:
			i = 0
		case i < 0:
			i = len(rooms) - 1
		default:
			i = min(max(i+delta, 0), len(rooms)-1)
		}
		selected.Set(rooms[i].ID)
		listRef.ScrollToIndex(i, false)
	}

	// The selection stays only while its room is listed.
	cx.Effect(func() {
		if selected.Get() != "" && selectedIndex() < 0 {
			cx.Untrack(func() { selected.Set("") })
		}
	})

	searchRef := new(core.Ref)
	searchBox := core.View{
		NoFocus: true,
		OnPress: func(core.PressEvent) { searchRef.Focus() },
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Height:       core.Pt(32),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          7,
				Padding:      edgesXY(10, 0),
				CornerRadius: 8,
				Background:   p.EntryBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Search(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13.5, Color: a.palette().Overlay0}
				},
			},
			core.Input{
				Ref:             searchRef,
				AutoFocus:       true,
				TestID:          "forward-search",
				Value:           query.Get,
				PlaceholderFunc: func() string { return locales.ModalForwardSearchPlaceholder(cx) },
				OnChange:        func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FontSize: 13, Color: a.palette().Text}
				},
			},
		},
	}

	preview := core.Show{
		When: func() bool {
			req := a.forwardTarget.Get()
			return req != nil && req.Preview != nil
		},
		Then: func(cx *core.Scope) core.Node {
			ref := func() *state.ReplyRef {
				if req := a.forwardTarget.Get(); req != nil && req.Preview != nil {
					return req.Preview
				}
				return &state.ReplyRef{}
			}
			return core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Padding:      edgesXY(10, 7),
						CornerRadius: 10,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
					}
				},
				Children: []core.Node{
					a.adwUserPill(cx, adwUserPillOptions{
						UserID:        func() id.UserID { return ref().Sender },
						RoomID:        func() id.RoomID { return a.forwardTarget.Get().From },
						FallbackName:  func() string { return ref().SenderName },
						FallbackAbbr:  func() string { return ref().SenderAbbr },
						FallbackMXC:   func() id.ContentURIString { return ref().SenderAvatarMXC },
						FallbackColor: func() int { return ref().ColorIndex },
						TestID:        "forward-sender-pill",
					}),
					core.Text{
						ContentFunc: func() string { return formatReplyRefSnippet(locales.For(cx), ref()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 12.5, Color: a.palette().Subtext0}
						},
					},
				},
			}
		},
	}

	list := core.List{
		Ref:           listRef,
		TestID:        "forward-room-list",
		Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(10, 4)},
		EstimatedSize: 44,
		Count:         func() int { return len(roomsMemo.Get()) },
		Key: func(i int) any {
			if r, ok := roomAt(i); ok {
				return string(r.ID)
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			item := func() state.Room {
				r, _ := roomAt(row.Index())
				return r
			}
			isSelected := func() bool {
				rid := item().ID
				return rid != "" && rid == selected.Get()
			}
			return core.View{
				LabelFunc: func() string { return item().Name },
				Selected:  isSelected,
				Disabled:  busy.Get,
				OnPress:   func(core.PressEvent) { selected.Set(item().ID) },
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      edgesXY(8, 6),
						CornerRadius: 8,
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: p.HoverBG},
						Selected:     &core.Style{Background: p.ActiveBG, Hover: &core.Style{Background: p.ActiveBG}},
						Disabled:     &core.Style{Cursor: core.CursorDefault},
					}
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						32, 999, 13),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{
								ContentFunc:   func() string { return item().Name },
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
								},
							},
							core.Show{
								When: func() bool { return forwardRoomSubtitle(item()) != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc:   func() string { return forwardRoomSubtitle(item()) },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, Color: a.palette().Overlay1}
										},
									}
								},
							},
						},
					},
					core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							st := core.Style{FontSize: 15, FlexShrink: core.NoShrink, Color: a.palette().Text}
							if !isSelected() {
								st.Opacity = core.Alpha(0)
							}
							return st
						},
					},
				},
			}
		},
	}

	listArea := core.Show{
		When: func() bool { return sendable.Get() == nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					nsui.ProgressRing{
						Indeterminate: func() bool { return true },
						Size:          22,
						LineWidth:     2.2,
						Tint:          func() core.Color { return a.palette().Overlay1 },
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return len(roomsMemo.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.ModalForwardNoRooms(cx) },
								StyleFunc:   func() core.Style { return core.Style{FontSize: 13, Color: a.palette().Overlay1} },
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node { return list },
			}
		},
	}

	// The error line keeps its height when empty, so nothing moves when an
	// error shows.
	errorLine := core.Text{
		ContentFunc: errText.Get,
		MaxLines:    1,
		TestID:      "forward-error",
		StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(18), FlexShrink: core.NoShrink, FontSize: 12.5, Color: a.palette().Red}
		},
	}

	keys := core.Show{
		When: func() bool { return a.forwardTarget.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(1) })
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(-1) })
			cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, submit)
			return core.View{}
		},
	}

	forwardButton := core.View{
		LabelFunc: func() string { return locales.ModalForwardButton(cx) },
		Disabled:  func() bool { return selected.Get() == "" || busy.Get() },
		OnPress:   func(core.PressEvent) { submit() },
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Height:         core.Pt(34),
				Padding:        edgesXY(16, 0),
				CornerRadius:   8,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     p.Blue,
				Hover:          &core.Style{Opacity: core.Alpha(0.9)},
				Disabled:       &core.Style{Opacity: core.Alpha(0.5), Cursor: core.CursorDefault},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if busy.Get() {
						return locales.ModalForwarding(cx)
					}
					return locales.ModalForwardButton(cx)
				},
				StyleFunc: func() core.Style {
					return core.Style{Color: a.palette().AccentFG, FontSize: 13, FontWeight: core.FontWeightSemibold}
				},
			},
		},
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.forwardTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if req := a.forwardTarget.Get(); req != nil && len(req.Events) > 1 {
				return locales.ModalForwardTitleCount(cx, len(req.Events))
			}
			return locales.ModalForwardTitle(cx)
		},
		Width:  420,
		Height: 520,
		Body: []core.Node{
			core.View{
				Style:    core.Style{Direction: core.Column, Gap: 10, Padding: core.Edges{Left: 16, Top: 12, Right: 16, Bottom: 4}, FlexShrink: core.NoShrink},
				Children: []core.Node{preview, searchBox, keys},
			},
			listArea,
			core.View{
				Style:    core.Style{Padding: core.Edges{Left: 16, Right: 16, Bottom: 6}, FlexShrink: core.NoShrink},
				Children: []core.Node{errorLine},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			forwardButton,
		},
	})
}
