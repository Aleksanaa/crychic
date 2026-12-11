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

	"crychic/internal/config"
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
	// globalSearchAddress joins the room address or ID typed in the search.
	globalSearchAddress
	globalSearchUser
	// globalSearchStatus closes the directory results while they load, fail
	// or match nothing.
	globalSearchStatus
)

type globalSearchScope int

const (
	globalSearchScopeRooms globalSearchScope = iota
	globalSearchScopePeople
	globalSearchScopeMessages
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
	user    matrix.DirectoryUser
	address string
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
	case globalSearchUser:
		return "user:" + string(r.user.UserID)
	case globalSearchAddress:
		return "address:" + r.address
	}
	return "status"
}

func (r globalSearchRow) selectable() bool {
	return r.kind != globalSearchHeader && r.kind != globalSearchStatus
}

func (r globalSearchRow) title() string {
	switch r.kind {
	case globalSearchJoined:
		return r.room.Name
	case globalSearchPublic:
		return publicRoomName(r.public)
	case globalSearchUser:
		if r.user.DisplayName != "" {
			return r.user.DisplayName
		}
		return string(r.user.UserID)
	case globalSearchAddress:
		return r.address
	}
	return ""
}

func (r globalSearchRow) avatarMXC() id.ContentURIString {
	switch r.kind {
	case globalSearchJoined:
		return r.room.AvatarMXC
	case globalSearchPublic:
		return r.public.AvatarMXC
	}
	return r.user.AvatarMXC
}

func (r globalSearchRow) abbr() string {
	if r.kind == globalSearchJoined && r.room.Abbr != "" {
		return r.room.Abbr
	}
	return state.AbbrFor(r.title())
}

func (r globalSearchRow) colorIndex() int {
	switch r.kind {
	case globalSearchJoined:
		return r.room.ColorIndex
	case globalSearchPublic:
		return state.ColorIndexFor(string(r.public.RoomID))
	case globalSearchAddress:
		return state.ColorIndexFor(r.address)
	}
	return state.ColorIndexFor(string(r.user.UserID))
}

// joinedRoomsMatching lists the joined rooms query matches, none without a
// query: the sidebar already lists them, and the directory is what an empty
// search browses.
func joinedRoomsMatching(rooms []state.Room, query string) []state.Room {
	if strings.TrimSpace(query) == "" {
		return nil
	}
	joined := roomsMatching(rooms, query, func(id.RoomID) bool { return true })
	if len(joined) > globalSearchJoinedLimit {
		joined = joined[:globalSearchJoinedLimit]
	}
	return joined
}

// roomAddress returns query as a room address (#alias:server) or room ID
// (!id), or "" when it is neither.
func roomAddress(query string) string {
	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "#") && strings.Contains(q, ":") && !strings.ContainsAny(q, " 	"):
		return q
	case strings.HasPrefix(q, "!") && len(q) > 1 && !strings.ContainsAny(q, " 	"):
		return q
	}
	return ""
}

// globalSearchRows lists the typed address unless a joined room has it, the
// joined rooms, then the public rooms not already listed among them, then a
// status row when status is set or no public room is left.
func globalSearchRows(address string, joined []state.Room, public []matrix.DirectoryRoom, status bool) []globalSearchRow {
	var rows []globalSearchRow
	listed := make(map[id.RoomID]bool, len(joined))
	if address != "" && !slices.ContainsFunc(joined, func(r state.Room) bool {
		return string(r.ID) == address || strings.EqualFold(string(r.CanonicalAlias), address)
	}) {
		rows = append(rows, globalSearchRow{kind: globalSearchAddress, address: address})
	}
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

// globalSearchPeopleRows lists the user typed as a full user ID, then the
// local members matching query, then the directory's users not already
// listed, then a status row when status is set or a query found no one.
func globalSearchPeopleRows(query string, local []matrix.DirectoryUser, found []matrix.DirectoryUser, status bool) []globalSearchRow {
	var rows []globalSearchRow
	listed := make(map[id.UserID]bool)
	add := func(u matrix.DirectoryUser) {
		if u.UserID == "" || listed[u.UserID] {
			return
		}
		listed[u.UserID] = true
		rows = append(rows, globalSearchRow{kind: globalSearchUser, user: u})
	}
	q := strings.TrimSpace(query)
	typed := id.UserID(q)
	if _, _, err := typed.ParseAndValidateRelaxed(); err == nil && strings.HasPrefix(q, "@") {
		all := slices.Concat(local, found)
		u := matrix.DirectoryUser{UserID: typed}
		if i := slices.IndexFunc(all, func(u matrix.DirectoryUser) bool { return u.UserID == typed }); i >= 0 {
			u = all[i]
		}
		add(u)
	}
	for _, u := range local {
		add(u)
	}
	for _, u := range found {
		add(u)
	}
	if status || (q != "" && len(rows) == 0) {
		rows = append(rows, globalSearchRow{kind: globalSearchStatus})
	}
	return rows
}

// localPeopleMatching lists the members of joined rooms other than self whose
// name or user ID contains query, those starting with it first.
func localPeopleMatching(st *state.Store, query string, limit int) []matrix.DirectoryUser {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	seen := make(map[id.UserID]bool)
	var prefix, other []matrix.DirectoryUser
	for _, members := range st.Members {
		for _, m := range members {
			if m.UserID == "" || m.UserID == st.Account.UserID || seen[m.UserID] {
				continue
			}
			name := strings.ToLower(m.DisplayName)
			uid := strings.ToLower(string(m.UserID))
			u := matrix.DirectoryUser{UserID: m.UserID, DisplayName: m.DisplayName, AvatarMXC: m.AvatarMXC}
			switch {
			case strings.HasPrefix(name, q), strings.HasPrefix(uid, q), strings.HasPrefix(strings.TrimPrefix(uid, "@"), q):
				prefix = append(prefix, u)
			case strings.Contains(name, q), strings.Contains(uid, q):
				other = append(other, u)
			default:
				continue
			}
			seen[m.UserID] = true
		}
	}
	byName := func(x, y matrix.DirectoryUser) int {
		if c := strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName)); c != 0 {
			return c
		}
		return strings.Compare(string(x.UserID), string(y.UserID))
	}
	slices.SortFunc(prefix, byName)
	slices.SortFunc(other, byName)
	out := append(prefix, other...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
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

func (a *App) openGlobalSearch() { a.openGlobalSearchIn(globalSearchScopeRooms) }

func (a *App) openGlobalSearchIn(scope globalSearchScope) {
	if a.globalSearchOpen == nil {
		return
	}
	a.globalSearchScope.Set(scope)
	a.globalSearchOpen.Set(true)
}

func (a *App) globalSearchDialog(cx *core.Scope) core.Node {
	open := a.globalSearchOpen
	scope := a.globalSearchScope
	// server is the other server whose directory is searched, "" for the
	// user's own.
	server := core.NewSignal(cx, a.prefsStore.Get().LastDirectoryServer)
	serverDraft := core.NewSignal(cx, "")
	network := core.NewSignal(cx, matrix.DirectoryNetworkFilter{})
	// networks are those bridged into the user's homeserver, loaded once
	// per opening.
	networks := core.NewSignalFunc[[]matrix.DirectoryNetwork](cx, nil, nil)
	savedServers := core.NewSignalFunc(cx, a.prefsStore.Get().DirectoryServers, nil)
	saveServers := func(edit func([]string) []string) {
		p := a.prefsStore.Save(func(p *config.Preferences) { p.DirectoryServers = edit(p.DirectoryServers) })
		savedServers.Set(p.DirectoryServers)
	}
	query := core.NewSignal(cx, "")
	// people is nil until the user directory answers the current query.
	people := core.NewSignal[*[]matrix.DirectoryUser](cx, nil)
	selected := core.NewSignal(cx, "")
	page := core.NewSignal[*globalSearchPage](cx, nil)
	loading := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	// joining is the key of the row being joined.
	joining := core.NewSignal(cx, "")
	listRef := new(core.Ref)
	var gen uint64
	var stopTimer func() bool
	// pendingFetch is the search stopTimer will start, which Enter starts
	// at once.
	var pendingFetch func()
	// cancelFetch abandons the request of a search a newer one replaced.
	var cancelFetch context.CancelFunc
	newFetchContext := func() context.Context {
		if cancelFetch != nil {
			cancelFetch()
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancelFetch = cancel
		return ctx
	}
	schedule := func(f func()) {
		pendingFetch = f
		stopTimer = cx.AfterFunc(globalSearchDebounce, func() {
			pendingFetch = nil
			f()
		})
	}

	cx.OnKeyWith("mod+k", core.KeyOptions{When: core.KeyAlways}, func() {
		var ready bool
		a.store.WithRLock(func(st *state.Store) { ready = st.Account.LoggedIn && st.Account.Verified })
		if ready {
			open.Set(!open.GetUntracked())
		}
	})

	fetchPeople := func(q string, myGen uint64) {
		if a.matrix == nil || q == "" {
			loading.Set(false)
			return
		}
		ctx := newFetchContext()
		go func() {
			res, err := a.matrix.SearchUserDirectory(ctx, q)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				loading.Set(false)
				if err != nil {
					errText.Set(locales.GlobalSearchPeopleFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				people.Set(&res.Users)
			})
		}()
	}
	// The server picked last is where the next opening starts.
	cx.Effect(func() {
		srv := server.Get()
		cx.Untrack(func() {
			if a.prefsStore.Get().LastDirectoryServer != srv {
				a.prefsStore.Save(func(p *config.Preferences) { p.LastDirectoryServer = srv })
			}
		})
	})
	// A bridged network belongs to the user's own server, so another
	// server starts again from Matrix rooms.
	cx.Effect(func() {
		_ = server.Get()
		cx.Untrack(func() { network.Set(matrix.DirectoryNetworkFilter{}) })
	})
	cx.Effect(func() {
		if !open.Get() || a.matrix == nil {
			return
		}
		cx.Untrack(func() {
			go func() {
				// The menu shows only Matrix and every network when the
				// list fails, as when none is bridged.
				list, _ := a.matrix.DirectoryNetworks(context.Background())
				cx.Post(func() {
					if open.GetUntracked() {
						networks.Set(list)
					}
				})
			}()
		})
	})
	fetchRooms := func(q, server string, network matrix.DirectoryNetworkFilter, since string, myGen uint64) {
		if a.matrix == nil {
			loading.Set(false)
			return
		}
		loading.Set(true)
		errText.Set("")
		ctx := newFetchContext()
		go func() {
			res, err := a.matrix.SearchRoomDirectory(ctx, q, server, network, since)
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
		sc := scope.Get()
		srv := server.Get()
		net := network.Get()
		q := strings.TrimSpace(query.Get())
		cx.Untrack(func() {
			if stopTimer != nil {
				stopTimer()
				stopTimer, pendingFetch = nil, nil
			}
			gen++
			errText.Set("")
			if !isOpen {
				page.Set(nil)
				people.Set(nil)
				loading.Set(false)
				return
			}
			myGen := gen
			if sc == globalSearchScopeMessages {
				loading.Set(false)
				return
			}
			if sc == globalSearchScopePeople {
				if q == "" {
					people.Set(nil)
					loading.Set(false)
					return
				}
				loading.Set(true)
				schedule(func() { fetchPeople(q, myGen) })
				return
			}
			loading.Set(true)
			schedule(func() { fetchRooms(q, srv, net, "", myGen) })
		})
	})
	cx.Cleanup(func() {
		if stopTimer != nil {
			stopTimer()
		}
		if cancelFetch != nil {
			cancelFetch()
		}
	})

	rowsMemo := core.NewMemoFunc(cx, func() []globalSearchRow {
		_ = a.rev.Get()
		if !open.Get() {
			return nil
		}
		status := loading.Get() || errText.Get() != ""
		if scope.Get() == globalSearchScopePeople {
			var local []matrix.DirectoryUser
			a.store.WithRLock(func(st *state.Store) {
				local = localPeopleMatching(st, query.Get(), globalSearchJoinedLimit)
			})
			var found []matrix.DirectoryUser
			if p := people.Get(); p != nil {
				found = *p
			}
			return globalSearchPeopleRows(query.Get(), local, found, status)
		}
		var rooms []state.Room
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil {
					rooms = append(rooms, *r)
				}
			}
		})
		joined := joinedRoomsMatching(rooms, query.Get())
		var public []matrix.DirectoryRoom
		if p := page.Get(); p != nil {
			public = p.rooms
		}
		return globalSearchRows(roomAddress(query.Get()), joined, public, status)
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
		serverDraft.Set("")
		network.Set(matrix.DirectoryNetworkFilter{})
		networks.Set(nil)
		query.Set("")
		selected.Set("")
		joining.Set("")
	}
	// join joins target through the server whose directory is searched,
	// showing progress on the row keyed key.
	join := func(key, target, name string, isSpace bool) {
		if joining.GetUntracked() != "" || a.matrix == nil {
			return
		}
		joining.Set(key)
		var via []string
		if srv := server.GetUntracked(); srv != "" {
			via = []string{srv}
		}
		go func() {
			rid, err := a.matrix.JoinRoom(context.Background(), target, via)
			cx.Post(func() {
				if joining.GetUntracked() != key {
					return
				}
				joining.Set("")
				if err != nil {
					a.showToast(locales.GlobalSearchJoinFailed(cx, name, formatMatrixError(locales.For(cx), err)))
					return
				}
				closeDialog()
				if isSpace {
					a.navigateSpace(rid)
				} else {
					a.navigateRoom(rid)
				}
				a.showToast(locales.ModalJoinedTarget(cx, name))
			})
		}()
	}
	activate := func(r globalSearchRow) {
		switch r.kind {
		case globalSearchUser:
			closeDialog()
			a.openUserDetails(cx, r.user.UserID, "")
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
			target := string(d.RoomID)
			if d.Alias != "" {
				target = string(d.Alias)
			}
			join(r.key(), target, publicRoomName(d), d.IsSpace)
		case globalSearchAddress:
			join(r.key(), r.address, r.address, false)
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
	// Enter opens the row picked with the arrow keys, or else searches at
	// once instead of after the pause in typing.
	submit := func() {
		if i := core.Untracked(cx, selectedIndex); i >= 0 {
			activate(rowsMemo.GetUntracked()[i])
			return
		}
		if f := pendingFetch; f != nil && stopTimer != nil && stopTimer() {
			stopTimer, pendingFetch = nil, nil
			f()
		}
	}
	loadMore := func() {
		p := page.GetUntracked()
		if scope.GetUntracked() != globalSearchScopeRooms || p == nil || p.next == "" || loading.GetUntracked() || errText.GetUntracked() != "" {
			return
		}
		fetchRooms(strings.TrimSpace(query.GetUntracked()), server.GetUntracked(), network.GetUntracked(), p.next, gen)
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
				Ref:       searchRef,
				AutoFocus: true,
				TestID:    "global-search-input",
				Value:     query.Get,
				PlaceholderFunc: func() string {
					if scope.Get() == globalSearchScopePeople {
						return locales.GlobalSearchPeoplePlaceholder(cx)
					}
					return locales.GlobalSearchPlaceholder(cx)
				},
				OnChange: func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FontSize: 13.5, Color: a.palette().Text}
				},
			},
		},
	}

	keys := core.Show{
		When: open.Get,
		Then: func(cx *core.Scope) core.Node {
			// Bound to the search field, so Enter in the server field
			// picks that server instead.
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, FocusWithin: searchRef, Repeat: true}, func() { step(1) })
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, FocusWithin: searchRef, Repeat: true}, func() { step(-1) })
			cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways, FocusWithin: searchRef}, submit)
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
				return a.globalSearchStatusRow(cx, loading.Get, errText.Get, func() string {
					if scope.Get() == globalSearchScopePeople {
						return locales.GlobalSearchNoPeople(cx)
					}
					return locales.GlobalSearchNoPublic(cx)
				})
			}
			return a.globalSearchEntryRow(cx, item, selected.Get, joining.Get, activate)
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
				Style: core.Style{FlexShrink: core.NoShrink, Gap: 8, Padding: core.Edges{Left: 16, Top: 12, Right: 16, Bottom: 8}},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 4},
						Children: []core.Node{
							a.globalSearchScopeTab(cx, scope, globalSearchScopeRooms, func() string { return locales.GlobalSearchScopeRooms(cx) }),
							a.globalSearchScopeTab(cx, scope, globalSearchScopePeople, func() string { return locales.GlobalSearchScopePeople(cx) }),
							a.globalSearchScopeTab(cx, scope, globalSearchScopeMessages, func() string { return locales.GlobalSearchScopeMessages(cx) }),
						},
					},
					core.Show{
						When: func() bool { return scope.Get() != globalSearchScopeMessages },
						Then: func(cx *core.Scope) core.Node { return searchBox },
					},
					core.Show{
						When: func() bool { return scope.Get() == globalSearchScopeRooms },
						Then: func(cx *core.Scope) core.Node {
							return a.globalSearchServerBar(cx, server, serverDraft, savedServers.Get, saveServers, network, networks.Get)
						},
					},
					keys,
				},
			},
			core.Show{
				When: func() bool { return scope.Get() == globalSearchScopeMessages },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: a.searchPaneBody(cx, nil),
					}
				},
				Else: func(cx *core.Scope) core.Node { return list },
			},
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

// normalizeServerName turns a server typed by the user into its name,
// dropping a scheme and a trailing slash.
func normalizeServerName(s string) string {
	name := strings.TrimSpace(s)
	name = strings.TrimPrefix(strings.TrimPrefix(name, "https://"), "http://")
	return strings.TrimSuffix(name, "/")
}

// addServerName appends name to list unless list has it in any case.
func addServerName(list []string, name string) []string {
	if slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, name) }) {
		return list
	}
	return append(slices.Clone(list), name)
}

func removeServerName(list []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return strings.EqualFold(s, name) })
}

// ownServerName is the server part of the user's ID.
func (a *App) ownServerName() string {
	var uid id.UserID
	a.store.WithRLock(func(st *state.Store) { uid = st.Account.UserID })
	_, srv, _ := uid.Parse()
	return srv
}

// globalSearchServerBar picks whose room directory is searched: the user's
// own server, a recent one, or one typed in.
func (a *App) globalSearchServerBar(
	cx *core.Scope,
	server, draft *core.Signal[string],
	saved func() []string,
	save func(func([]string) []string),
	network *core.Signal[matrix.DirectoryNetworkFilter],
	networks func() []matrix.DirectoryNetwork,
) core.Node {
	own := a.ownServerName()
	chip := func(name string, removable bool) core.Node {
		value := name
		if strings.EqualFold(name, own) {
			value = ""
		}
		children := []core.Node{
			core.Text{
				Content:  name,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12.5, Color: a.palette().Text}
				},
			},
		}
		if removable {
			children = append(children, core.View{
				LabelFunc: func() string { return locales.GlobalSearchRemoveServer(cx, name) },
				OnPress: func(core.PressEvent) {
					save(func(list []string) []string { return removeServerName(list, name) })
					if server.GetUntracked() == name {
						server.Set("")
					}
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:          core.Pt(18),
						Height:         core.Pt(18),
						CornerRadius:   9,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.X(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: a.palette().Subtext0}
						},
					},
				},
			})
		}
		padding := edgesXY(10, 0)
		if removable {
			padding = core.Edges{Left: 10, Right: 4}
		}
		return core.View{
			Label:    name,
			Selected: func() bool { return server.Get() == value },
			OnPress:  func(core.PressEvent) { server.Set(value) },
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Height:         core.Pt(26),
					Padding:        padding,
					CornerRadius:   13,
					Direction:      core.Row,
					Gap:            4,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
					Selected:       &core.Style{Background: p.ActiveBG, Hover: &core.Style{Background: p.ActiveBG}},
				}
			},
			Children: children,
		}
	}
	submit := func(s string) {
		name := normalizeServerName(s)
		if name == "" {
			return
		}
		draft.Set("")
		if strings.EqualFold(name, own) {
			server.Set("")
			return
		}
		save(func(list []string) []string { return addServerName(list, name) })
		server.Set(name)
	}
	draftRef := new(core.Ref)
	return core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Server(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 14, Color: a.palette().Subtext0, Margin: core.Edges{Right: 4}}
				},
			},
			chip(own, false),
			core.Each(func() []string {
				var out []string
				for _, s := range saved() {
					if !strings.EqualFold(s, own) {
						out = append(out, s)
					}
				}
				return out
			}, func(s string) string { return s }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
				return chip(item(), true)
			}),
			core.View{
				NoFocus: true,
				OnPress: func(core.PressEvent) { draftRef.Focus() },
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:        core.Pt(150),
						Height:       core.Pt(26),
						Padding:      edgesXY(8, 0),
						CornerRadius: 13,
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Background:   p.EntryBG,
						BorderWidth:  1,
						BorderColor:  p.Hairline,
					}
				},
				Children: []core.Node{
					core.Input{
						Ref:             draftRef,
						TestID:          "global-search-server",
						Value:           draft.Get,
						PlaceholderFunc: func() string { return locales.GlobalSearchOtherServer(cx) },
						OnChange:        func(s string) { draft.Set(s) },
						OnSubmit:        submit,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FontSize: 12.5, Color: a.palette().Text}
						},
					},
				},
			},
			core.Show{
				// Another server's directory can list every network, but
				// only the user's own names its bridged networks.
				When: func() bool { return server.Get() != "" || len(networks()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return a.globalSearchNetworkMenu(cx, network, func() []matrix.DirectoryNetwork {
						if server.Get() != "" {
							return nil
						}
						return networks()
					})
				},
			},
		},
	}
}

// networkMenuEntry is one row of the network menu: a protocol heading, or a
// network to pick when heading is empty.
type networkMenuEntry struct {
	heading string
	network matrix.DirectoryNetwork
}

// networkMenuEntries groups networks, which come sorted by protocol, under
// a heading per protocol.
func networkMenuEntries(networks []matrix.DirectoryNetwork) []networkMenuEntry {
	var out []networkMenuEntry
	for i, n := range networks {
		if i == 0 || networks[i-1].Protocol != n.Protocol {
			out = append(out, networkMenuEntry{heading: n.Protocol})
		}
		out = append(out, networkMenuEntry{network: n})
	}
	return out
}

func (e networkMenuEntry) key() string {
	if e.heading != "" {
		return "heading:" + e.heading
	}
	return "network:" + e.network.InstanceID
}

// globalSearchNetworkMenu picks the networks whose rooms the directory
// lists: Matrix rooms, every network, or one of networks.
func (a *App) globalSearchNetworkMenu(cx *core.Scope, network *core.Signal[matrix.DirectoryNetworkFilter], networks func() []matrix.DirectoryNetwork) core.Node {
	label := func() string {
		n := network.Get()
		switch {
		case n.All:
			return locales.GlobalSearchNetworkAll(cx)
		case n.InstanceID != "":
			for _, d := range networks() {
				if d.InstanceID == n.InstanceID {
					return d.Desc
				}
			}
		}
		return locales.GlobalSearchNetworkMatrix(cx)
	}
	pick := func(f matrix.DirectoryNetworkFilter) func() { return func() { network.Set(f) } }
	trigger := core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Height:       core.Pt(26),
				Padding:      core.Edges{Left: 10, Right: 6},
				CornerRadius: 13,
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				Hover:        &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12.5, Color: a.palette().Text}
				},
			},
			core.Icon{
				SVG: lucide.ChevronDown(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: a.palette().Subtext0}
				},
			},
		},
	}
	return a.adwDropdownMenu(core.Style{}, core.AlignStart, func() string { return locales.GlobalSearchNetwork(cx) }, "global-search-network", trigger,
		a.adwContextMenuRadioItemFunc(nil, func() string { return locales.GlobalSearchNetworkMatrix(cx) },
			func() bool { return network.Get() == matrix.DirectoryNetworkFilter{} }, pick(matrix.DirectoryNetworkFilter{})),
		a.adwContextMenuRadioItemFunc(nil, func() string { return locales.GlobalSearchNetworkAll(cx) },
			func() bool { return network.Get() == matrix.DirectoryNetworkFilter{All: true} }, pick(matrix.DirectoryNetworkFilter{All: true})),
		core.Each(func() []networkMenuEntry { return networkMenuEntries(networks()) }, networkMenuEntry.key,
			func(cx *core.Scope, item func() networkMenuEntry, _ func() int) core.Node {
				if e := item(); e.heading != "" {
					return core.View{Children: []core.Node{
						a.adwContextMenuSeparator(),
						a.adwContextMenuHeading(func() string { return item().heading }),
					}}
				}
				return a.adwContextMenuRadioItemFunc(nil, func() string { return item().network.Desc },
					func() bool { return network.Get().InstanceID == item().network.InstanceID },
					func() { network.Set(matrix.DirectoryNetworkFilter{InstanceID: item().network.InstanceID}) })
			}),
	)
}

func (a *App) globalSearchScopeTab(cx *core.Scope, scope *core.Signal[globalSearchScope], value globalSearchScope, label func() string) core.Node {
	return core.View{
		LabelFunc: label,
		Selected:  func() bool { return scope.Get() == value },
		OnPress:   func(core.PressEvent) { scope.Set(value) },
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				FlexGrow:       1,
				Height:         core.Pt(28),
				CornerRadius:   7,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.HoverBG},
				Selected:       &core.Style{Background: p.ActiveBG, Hover: &core.Style{Background: p.ActiveBG}},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				StyleFunc: func() core.Style {
					p := a.palette()
					if scope.Get() == value {
						return core.Style{FontSize: 12.5, FontWeight: core.FontWeightBold, Color: p.Text}
					}
					return core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: p.Subtext0}
				},
			},
		},
	}
}

func (a *App) globalSearchStatusRow(cx *core.Scope, loading func() bool, errText func() string, empty func() string) core.Node {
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
							return empty()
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

func (a *App) globalSearchEntryRow(
	cx *core.Scope,
	item func() globalSearchRow,
	selected func() string,
	joining func() string,
	activate func(globalSearchRow),
) core.Node {
	name := func() string { return item().title() }
	subtitle := func() string {
		r := item()
		switch r.kind {
		case globalSearchJoined:
			return forwardRoomSubtitle(r.room)
		case globalSearchUser:
			if r.user.DisplayName == "" {
				return ""
			}
			return string(r.user.UserID)
		case globalSearchAddress:
			return locales.GlobalSearchJoinAddress(cx)
		}
		members := locales.MembersCount(cx, r.public.Members)
		if r.public.Alias != "" {
			return string(r.public.Alias) + " · " + members
		}
		return members
	}
	avatarMXC := func() id.ContentURIString { return item().avatarMXC() }
	abbr := func() string { return item().abbr() }
	color := func() int { return item().colorIndex() }
	isJoining := func() bool {
		r := item()
		return r.key() == joining()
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
