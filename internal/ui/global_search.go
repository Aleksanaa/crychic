// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	// globalSearchJoinedLimit caps the joined rooms listed above the public
	// rooms, so the directory stays in view.
	globalSearchJoinedLimit = 8
	globalSearchDebounce    = 300 * time.Millisecond
)

type globalSearchRowKind int

const (
	globalSearchHeader globalSearchRowKind = iota
	globalSearchJoined
	globalSearchPublic
	// globalSearchStatus closes the public rooms while they load, fail or
	// match nothing.
	globalSearchStatus
)

type globalSearchSection int

const (
	globalSearchSectionJoined globalSearchSection = iota
	globalSearchSectionPublic
)

type globalSearchRow struct {
	kind    globalSearchRowKind
	section globalSearchSection
	room    state.Room
	public  matrix.DirectoryRoom
}

func (r globalSearchRow) key() string {
	switch r.kind {
	case globalSearchHeader:
		if r.section == globalSearchSectionJoined {
			return "header-joined"
		}
		return "header-public"
	case globalSearchJoined:
		return "joined:" + string(r.room.ID)
	case globalSearchPublic:
		return "public:" + string(r.public.RoomID)
	}
	return "status"
}

func (r globalSearchRow) selectable() bool {
	return r.kind == globalSearchJoined || r.kind == globalSearchPublic
}

// globalSearchRows lists the joined rooms, then the public rooms not already
// listed among them, then a status row when status is set or no public room
// is left.
func globalSearchRows(joined []state.Room, public []matrix.DirectoryRoom, status bool) []globalSearchRow {
	var rows []globalSearchRow
	listed := make(map[id.RoomID]bool, len(joined))
	if len(joined) > 0 {
		rows = append(rows, globalSearchRow{kind: globalSearchHeader, section: globalSearchSectionJoined})
		for _, r := range joined {
			listed[r.ID] = true
			rows = append(rows, globalSearchRow{kind: globalSearchJoined, room: r})
		}
	}
	rows = append(rows, globalSearchRow{kind: globalSearchHeader, section: globalSearchSectionPublic})
	n := 0
	for _, d := range public {
		if listed[d.RoomID] {
			continue
		}
		listed[d.RoomID] = true
		rows = append(rows, globalSearchRow{kind: globalSearchPublic, public: d})
		n++
	}
	if status || n == 0 {
		rows = append(rows, globalSearchRow{kind: globalSearchStatus})
	}
	return rows
}

func publicRoomName(d matrix.DirectoryRoom) string {
	switch {
	case d.Name != "":
		return d.Name
	case d.Alias != "":
		return string(d.Alias)
	}
	return string(d.RoomID)
}

// globalSearchPage is the public rooms loaded so far for one query.
type globalSearchPage struct {
	rooms []matrix.DirectoryRoom
	next  string
}

func (a *App) openGlobalSearch() {
	if a.globalSearchOpen != nil {
		a.globalSearchOpen.Set(true)
	}
}

func (a *App) globalSearchDialog(cx *core.Scope) core.Node {
	open := a.globalSearchOpen
	query := core.NewSignal(cx, "")
	selected := core.NewSignal(cx, "")
	page := core.NewSignal[*globalSearchPage](cx, nil)
	loading := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	joining := core.NewSignal[id.RoomID](cx, "")
	listRef := new(core.Ref)
	var gen uint64
	var stopTimer func() bool

	cx.OnKeyWith("mod+k", core.KeyOptions{When: core.KeyAlways}, func() {
		var ready bool
		a.store.WithRLock(func(st *state.Store) { ready = st.Account.LoggedIn && st.Account.Verified })
		if ready {
			open.Set(!open.GetUntracked())
		}
	})

	fetch := func(q, since string, myGen uint64) {
		if a.matrix == nil {
			loading.Set(false)
			return
		}
		loading.Set(true)
		errText.Set("")
		go func() {
			res, err := a.matrix.SearchRoomDirectory(context.Background(), q, "", since)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				loading.Set(false)
				if err != nil {
					errText.Set(locales.GlobalSearchPublicFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				next := &globalSearchPage{next: res.NextBatch}
				if prev := page.GetUntracked(); since != "" && prev != nil {
					next.rooms = slices.Clone(prev.rooms)
				}
				next.rooms = append(next.rooms, res.Rooms...)
				page.Set(next)
			})
		}()
	}

	// Typing keeps the public rooms of the last query until those of the new
	// one arrive, so the list does not empty and refill on every key.
	cx.Effect(func() {
		isOpen := open.Get()
		q := strings.TrimSpace(query.Get())
		cx.Untrack(func() {
			if stopTimer != nil {
				stopTimer()
				stopTimer = nil
			}
			gen++
			if !isOpen {
				page.Set(nil)
				loading.Set(false)
				errText.Set("")
				return
			}
			loading.Set(true)
			myGen := gen
			stopTimer = cx.AfterFunc(globalSearchDebounce, func() { fetch(q, "", myGen) })
		})
	})
	cx.Cleanup(func() {
		if stopTimer != nil {
			stopTimer()
		}
	})

	rowsMemo := core.NewMemoFunc(cx, func() []globalSearchRow {
		_ = a.rev.Get()
		if !open.Get() {
			return nil
		}
		var rooms []state.Room
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil {
					rooms = append(rooms, *r)
				}
			}
		})
		joined := roomsMatching(rooms, query.Get(), func(id.RoomID) bool { return true })
		if len(joined) > globalSearchJoinedLimit {
			joined = joined[:globalSearchJoinedLimit]
		}
		var public []matrix.DirectoryRoom
		if p := page.Get(); p != nil {
			public = p.rooms
		}
		return globalSearchRows(joined, public, loading.Get() || errText.Get() != "")
	}, nil)
	rowAt := func(i int) (globalSearchRow, bool) {
		rows := rowsMemo.Get()
		if i < 0 || i >= len(rows) {
			return globalSearchRow{}, false
		}
		return rows[i], true
	}

	closeDialog := func() {
		open.Set(false)
		query.Set("")
		selected.Set("")
		joining.Set("")
	}
	activate := func(r globalSearchRow) {
		switch r.kind {
		case globalSearchJoined:
			closeDialog()
			a.navigateRoom(r.room.ID)
		case globalSearchPublic:
			d := r.public
			if d.Joined {
				closeDialog()
				if d.IsSpace {
					a.navigateSpace(d.RoomID)
				} else {
					a.navigateRoom(d.RoomID)
				}
				return
			}
			if joining.GetUntracked() != "" || a.matrix == nil {
				return
			}
			joining.Set(d.RoomID)
			target := string(d.RoomID)
			if d.Alias != "" {
				target = string(d.Alias)
			}
			name := publicRoomName(d)
			go func() {
				rid, err := a.matrix.JoinRoom(context.Background(), target, nil)
				cx.Post(func() {
					if joining.GetUntracked() != d.RoomID {
						return
					}
					joining.Set("")
					if err != nil {
						a.showToast(locales.GlobalSearchJoinFailed(cx, name, formatMatrixError(locales.For(cx), err)))
						return
					}
					closeDialog()
					if d.IsSpace {
						a.navigateSpace(rid)
					} else {
						a.navigateRoom(rid)
					}
					a.showToast(locales.ModalJoinedTarget(cx, name))
				})
			}()
		}
	}
	selectedIndex := func() int {
		sel := selected.Get()
		return slices.IndexFunc(rowsMemo.Get(), func(r globalSearchRow) bool { return r.key() == sel })
	}
	step := func(delta int) {
		rows := rowsMemo.GetUntracked()
		i := core.Untracked(cx, selectedIndex)
		if i < 0 && delta < 0 {
			i = len(rows)
		}
		for j := i + delta; j >= 0 && j < len(rows); j += delta {
			if rows[j].selectable() {
				selected.Set(rows[j].key())
				listRef.ScrollToIndex(j, false)
				return
			}
		}
	}
	submit := func() {
		rows := rowsMemo.GetUntracked()
		if i := core.Untracked(cx, selectedIndex); i >= 0 {
			activate(rows[i])
			return
		}
		if i := slices.IndexFunc(rows, globalSearchRow.selectable); i >= 0 {
			activate(rows[i])
		}
	}
	loadMore := func() {
		p := page.GetUntracked()
		if p == nil || p.next == "" || loading.GetUntracked() || errText.GetUntracked() != "" {
			return
		}
		fetch(strings.TrimSpace(query.GetUntracked()), p.next, gen)
	}

	// The selection stays only while its row is listed.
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
				Height:       core.Pt(34),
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
					return core.Style{FontSize: 14, Color: a.palette().Overlay0}
				},
			},
			core.Input{
				Ref:             searchRef,
				AutoFocus:       true,
				TestID:          "global-search-input",
				Value:           query.Get,
				PlaceholderFunc: func() string { return locales.GlobalSearchPlaceholder(cx) },
				OnChange:        func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FontSize: 13.5, Color: a.palette().Text}
				},
			},
		},
	}

	keys := core.Show{
		When: open.Get,
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(1) })
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(-1) })
			cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, submit)
			return core.View{}
		},
	}

	list := core.List{
		Ref:           listRef,
		TestID:        "global-search-list",
		Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Edges{Left: 10, Right: 10, Bottom: 10}},
		EstimatedSize: 44,
		Count:         func() int { return len(rowsMemo.Get()) },
		Key: func(i int) any {
			if r, ok := rowAt(i); ok {
				return r.key()
			}
			return i
		},
		RowType: func(i int) any {
			r, _ := rowAt(i)
			return r.kind
		},
		OnLoadMore: loadMore,
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			item := func() globalSearchRow {
				r, _ := rowAt(row.Index())
				return r
			}
			switch row.Type() {
			case globalSearchHeader:
				return a.globalSearchHeaderRow(cx, item)
			case globalSearchStatus:
				return a.globalSearchStatusRow(cx, loading.Get, errText.Get)
			}
			return a.globalSearchRoomRow(cx, item, selected.Get, joining.Get, activate)
		},
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: open.Get,
		OnOpenChange: func(isOpen bool, _ base.Reason) {
			if !isOpen {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.GlobalSearchTitle(cx) },
		Width:     520,
		Height:    560,
		Body: []core.Node{
			core.View{
				Style:    core.Style{FlexShrink: core.NoShrink, Padding: core.Edges{Left: 16, Top: 12, Right: 16, Bottom: 8}},
				Children: []core.Node{searchBox, keys},
			},
			list,
		},
	})
}

func (a *App) globalSearchHeaderRow(cx *core.Scope, item func() globalSearchRow) core.Node {
	return core.Text{
		ContentFunc: func() string {
			if item().section == globalSearchSectionJoined {
				return locales.GlobalSearchJoined(cx)
			}
			return locales.GlobalSearchPublic(cx)
		},
		MaxLines: 1,
		StyleFunc: func() core.Style {
			return core.Style{
				Padding:    core.Edges{Left: 8, Top: 10, Right: 8, Bottom: 4},
				FontSize:   12,
				FontWeight: core.FontWeightBold,
				Color:      a.palette().Subtext0,
			}
		},
	}
}

func (a *App) globalSearchStatusRow(cx *core.Scope, loading func() bool, errText func() string) core.Node {
	return core.View{
		Style: core.Style{Height: core.Pt(56), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: edgesXY(8, 0)},
		Children: []core.Node{
			core.Show{
				When: loading,
				Then: func(cx *core.Scope) core.Node {
					return nsui.ProgressRing{
						Indeterminate: func() bool { return true },
						Size:          20,
						LineWidth:     2,
						Tint:          func() core.Color { return a.palette().Overlay1 },
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							if e := errText(); e != "" {
								return e
							}
							return locales.GlobalSearchNoPublic(cx)
						},
						MaxLines: 2,
						StyleFunc: func() core.Style {
							c := a.palette().Overlay1
							if errText() != "" {
								c = a.palette().Red
							}
							return core.Style{FontSize: 13, Color: c}
						},
					}
				},
			},
		},
	}
}

func (a *App) globalSearchRoomRow(
	cx *core.Scope,
	item func() globalSearchRow,
	selected func() string,
	joining func() id.RoomID,
	activate func(globalSearchRow),
) core.Node {
	name := func() string {
		if r := item(); r.kind == globalSearchJoined {
			return r.room.Name
		}
		return publicRoomName(item().public)
	}
	subtitle := func() string {
		r := item()
		if r.kind == globalSearchJoined {
			return forwardRoomSubtitle(r.room)
		}
		members := locales.MembersCount(cx, r.public.Members)
		if r.public.Alias != "" {
			return string(r.public.Alias) + " · " + members
		}
		return members
	}
	avatarMXC := func() id.ContentURIString {
		if r := item(); r.kind == globalSearchJoined {
			return r.room.AvatarMXC
		}
		return item().public.AvatarMXC
	}
	abbr := func() string {
		if r := item(); r.kind == globalSearchJoined {
			return r.room.Abbr
		}
		return state.AbbrFor(name())
	}
	color := func() int {
		if r := item(); r.kind == globalSearchJoined {
			return r.room.ColorIndex
		}
		return state.ColorIndexFor(string(item().public.RoomID))
	}
	isJoining := func() bool {
		r := item()
		return r.kind == globalSearchPublic && r.public.RoomID == joining()
	}
	return core.View{
		LabelFunc: name,
		Selected:  func() bool { return item().key() == selected() },
		OnPress:   func(core.PressEvent) { activate(item()) },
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
			}
		},
		Children: []core.Node{
			a.adwAvatar(cx, avatarMXC, abbr, color, 32, 999, 13),
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
				Children: []core.Node{
					core.Text{
						ContentFunc:   name,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
						},
					},
					core.Show{
						When: func() bool { return subtitle() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc:   subtitle,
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
			// The trailing slot keeps its width, so a join in progress
			// moves nothing.
			core.View{
				Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Show{
						When: isJoining,
						Then: func(cx *core.Scope) core.Node {
							return nsui.ProgressRing{
								Indeterminate: func() bool { return true },
								Size:          16,
								LineWidth:     1.8,
								Tint:          func() core.Color { return a.palette().Overlay1 },
							}
						},
					},
				},
			},
		},
	}
}
