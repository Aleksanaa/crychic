// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// serverRow names the server of a user or room and opens its details.
func (a *App) serverRow(cx *core.Scope, serverName string) core.Node {
	return a.adwMonoActionRowFunc(cx,
		func() string { return locales.DetailsServer(cx) },
		func() string { return serverName },
		adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 15, Color: a.palette().Subtext1}
			},
		}),
		func() { a.openServerDetails(serverName) },
	)
}

// openServerDetails shows the account's own server on the Server settings
// tab and any other server in its own dialog. Only the latter contacts the
// server directly from this device.
func (a *App) openServerDetails(serverName string) {
	var own string
	a.store.WithRLock(func(st *state.Store) { own = st.Account.UserID.Homeserver() })
	if serverName == own {
		a.userDetailsID.Set("")
		a.detailsRoom.Set("")
		a.roomSourceTarget.Set(nil)
		a.openSettingsTab("server")
		return
	}
	a.serverDetailsName.Set(serverName)
}

func (a *App) serverDetailsDialog(cx *core.Scope) core.Node {
	v := newServerInfoView(cx)
	cx.Effect(func() {
		serverName := a.serverDetailsName.Get()
		cx.Untrack(func() {
			v.reset(serverName)
			if serverName != "" {
				a.refreshServerInfo(cx, v)
			}
		})
	})
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.serverDetailsName.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				a.serverDetailsName.Set("")
			}
		},
		TitleFunc: a.serverDetailsName.Get,
		Width:     560,
		Height:    640,
		HeaderExtra: []core.Node{
			core.Show{
				When: v.loading.Get,
				Then: func(cx *core.Scope) core.Node {
					return adwRowTrailingIcon(nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
				},
				Else: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.RefreshCw, func() string { return locales.SettingsServerRefresh(cx) }, nil, func() {
						a.refreshServerInfo(cx, v)
					})
				},
			},
		},
		Body: []core.Node{
			core.Scroll{
				Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{a.serverInfoPage(cx, v)},
			},
		},
	})
}
