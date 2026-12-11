// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type roomSourceKind uint8

const (
	roomSourceServers roomSourceKind = iota + 1
	roomSourceState
)

// roomSourceTarget is the room and the list of it that developer mode shows.
type roomSourceTarget struct {
	RoomID id.RoomID
	Kind   roomSourceKind
}

// roomSourceItem is one row of a room source list. Open is nil for a row
// that only summarizes.
type roomSourceItem struct {
	Key      string
	Title    string
	Subtitle string
	Open     func()
}

func (a *App) openRoomSource(roomID id.RoomID, kind roomSourceKind) {
	a.roomSourceTarget.Set(&roomSourceTarget{RoomID: roomID, Kind: kind})
}

func (a *App) getRoomSource(ctx context.Context, roomID id.RoomID) (*matrix.RoomSource, error) {
	if a.getRoomSourceFn != nil {
		return a.getRoomSourceFn(ctx, roomID)
	}
	if a.matrix == nil {
		return nil, matrix.ErrClientUnavailable
	}
	return a.matrix.GetRoomSource(ctx, roomID)
}

// roomSourceRows renders the developer rows of the room details dialog.
func (a *App) roomSourceRows(cx *core.Scope, roomID id.RoomID) core.Node {
	row := func(title func(*core.Scope) string, kind roomSourceKind) core.Node {
		return a.adwActionRowFunc(cx, func() string { return title(cx) }, nil,
			adwRowTrailingIcon(core.Icon{
				SVG: lucide.ChevronRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 15, Color: a.palette().Subtext1}
				},
			}),
			func() { a.openRoomSource(roomID, kind) },
		)
	}
	return a.adwPreferencesGroupFunc(cx, nil, nil,
		row(locales.DetailsServers, roomSourceServers),
		row(locales.DetailsRoomState, roomSourceState),
	)
}

func (a *App) roomSourceItems(cx *core.Scope, target *roomSourceTarget, src *matrix.RoomSource) []roomSourceItem {
	if target == nil || src == nil {
		return nil
	}
	var items []roomSourceItem
	if target.Kind == roomSourceServers {
		for _, srv := range src.Servers {
			var facts []string
			if srv.Joined > 0 {
				facts = append(facts, locales.DetailsServerJoined(cx, srv.Joined))
			}
			if srv.Alias {
				facts = append(facts, locales.DetailsServerAlias(cx))
			}
			name := srv.Name
			items = append(items, roomSourceItem{
				Key:      name,
				Title:    name,
				Subtitle: strings.Join(facts, " · "),
				Open:     func() { a.openServerDetails(name) },
			})
		}
		return items
	}
	// Memberships are counted rather than listed, in their sorted place.
	membersPending := src.Members > 0
	members := roomSourceItem{Key: event.StateMember.Type, Title: event.StateMember.Type, Subtitle: locales.DetailsStateEvents(cx, src.Members)}
	for _, entry := range src.State {
		if membersPending && entry.Type > event.StateMember.Type {
			items = append(items, members)
			membersPending = false
		}
		eventID := entry.EventID
		items = append(items, roomSourceItem{
			Key:      entry.Type + "\x00" + entry.StateKey,
			Title:    entry.Type,
			Subtitle: entry.StateKey,
			Open:     func() { a.openStateSource(target.RoomID, eventID) },
		})
	}
	if membersPending {
		items = append(items, members)
	}
	return items
}

func (a *App) openStateSource(roomID id.RoomID, eventID id.EventID) {
	if a.matrix == nil {
		return
	}
	if src := a.matrix.GetMessageSource(context.Background(), roomID, eventID); src != nil {
		a.msgPropsData.Set(src)
	}
}

func (a *App) roomSourceDialog(cx *core.Scope) core.Node {
	data := core.NewSignal[*matrix.RoomSource](cx, nil)
	loadErr := core.NewSignal(cx, "")
	cx.Effect(func() {
		target := a.roomSourceTarget.Get()
		cx.Untrack(func() {
			data.Set(nil)
			loadErr.Set("")
			if target == nil {
				return
			}
			go func() {
				src, err := a.getRoomSource(context.Background(), target.RoomID)
				cx.Post(func() {
					if a.roomSourceTarget.GetUntracked() != target {
						return
					}
					if err != nil {
						loadErr.Set(formatMatrixError(locales.For(cx), err))
						return
					}
					data.Set(src)
				})
			}()
		})
	})
	items := core.NewMemoFunc(cx, func() []roomSourceItem {
		return a.roomSourceItems(cx, a.roomSourceTarget.Get(), data.Get())
	}, nil)
	itemAt := func(i int) (roomSourceItem, bool) {
		list := items.Get()
		if i < 0 || i >= len(list) {
			return roomSourceItem{}, false
		}
		return list[i], true
	}
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.roomSourceTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				a.roomSourceTarget.Set(nil)
			}
		},
		TitleFunc: func() string {
			if t := a.roomSourceTarget.Get(); t != nil && t.Kind == roomSourceState {
				return locales.DetailsRoomState(cx)
			}
			return locales.DetailsServers(cx)
		},
		Width:  480,
		Height: 560,
		Body: []core.Node{
			core.Show{
				When: func() bool { return data.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return core.List{
						TestID:        "room-source-list",
						Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(10, 8)},
						EstimatedSize: 48,
						Count:         func() int { return len(items.Get()) },
						Key: func(i int) any {
							if it, ok := itemAt(i); ok {
								return it.Key
							}
							return i
						},
						Row: func(cx *core.Scope, row core.ListRow) core.Node {
							item := func() roomSourceItem {
								it, _ := itemAt(row.Index())
								return it
							}
							return a.roomSourceRow(cx, item)
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return loadErr.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: loadErr.Get,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13, Color: a.palette().Red}
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return nsui.Spinner{Size: 22, LineWidth: 2.5, Tint: func() core.Color { return a.palette().Blue }}
								},
							},
						},
					}
				},
			},
		},
	})
}

func (a *App) roomSourceRow(cx *core.Scope, item func() roomSourceItem) core.Node {
	opens := func() bool { return item().Open != nil }
	return core.View{
		OnPress: func(core.PressEvent) {
			if open := item().Open; open != nil {
				open()
			}
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Padding:      edgesXY(10, 7),
				CornerRadius: 8,
			}
			if opens() {
				st.Hover = &core.Style{Background: a.palette().HoverBG}
				st.Cursor = core.CursorPointer
			}
			return st
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Title },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: core.FontMonospace, FontSize: 13, Color: a.palette().Text}
						},
					},
					core.Show{
						When: func() bool { return item().Subtitle != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return item().Subtitle },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: a.palette().Subtext0}
								},
							}
						},
					},
				},
			},
			core.Show{
				When: opens,
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.ChevronRight(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 15, Color: a.palette().Subtext1, FlexShrink: core.NoShrink}
						},
					}
				},
			},
		},
	}
}
