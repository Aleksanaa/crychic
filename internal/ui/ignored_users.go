// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) ignoredUsers() []id.UserID {
	_ = a.rev.Get()
	var users []id.UserID
	a.store.WithRLock(func(st *state.Store) { users = st.Account.IgnoredUsers })
	return users
}

func (a *App) isUserIgnored(uid id.UserID) bool {
	for _, u := range a.ignoredUsers() {
		if u == uid {
			return true
		}
	}
	return false
}

// userDisplayName returns the best locally known name for uid, or uid itself.
func (a *App) userDisplayName(uid id.UserID) string {
	if a.matrix != nil {
		if d := a.matrix.GetUserDetails(context.Background(), uid, ""); d != nil && d.DisplayName != "" {
			return d.DisplayName
		}
	}
	return string(uid)
}

func (a *App) ignoreUserFunc() func(context.Context, id.UserID) error {
	if a.ignoreUserFn != nil {
		return a.ignoreUserFn
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.IgnoreUser
}

func (a *App) openIgnoreUserConfirm(uid id.UserID) {
	if uid == "" || a.isSelfUser(uid) {
		return
	}
	a.ignoreTarget.Set(uid)
}

// unignoreUser runs one unignore at a time; a.unignoringUser marks the user
// in flight so every entry point shows the same loading state.
func (a *App) unignoreUser(cx *core.Scope, uid id.UserID) {
	do := a.unignoreUserFn
	if do == nil && a.matrix != nil {
		do = a.matrix.UnignoreUser
	}
	if uid == "" || do == nil || a.unignoringUser.Get() != "" {
		return
	}
	name := a.userDisplayName(uid)
	a.unignoringUser.Set(uid)
	go func() {
		err := do(context.Background(), uid)
		cx.Post(func() {
			a.unignoringUser.Set("")
			if err != nil {
				a.showToast(locales.UserUnignoreFailed(cx, name, formatMatrixError(locales.For(cx), err)))
				return
			}
			a.showToast(locales.UserUnignoredToast(cx, name))
		})
	}()
}

// ignoreActionRow is the Ignore / Unignore row in user details.
func (a *App) ignoreActionRow(cx *core.Scope, uid id.UserID) core.Node {
	ignored := func() bool { return a.isUserIgnored(uid) }
	return a.adwActionRowFunc(
		cx,
		func() string {
			if ignored() {
				return locales.UserUnignore(cx)
			}
			return locales.UserIgnore(cx)
		},
		nil,
		adwRowTrailingIcon(core.Show{
			When: func() bool { return a.unignoringUser.Get() == uid },
			Then: func(cx *core.Scope) core.Node {
				return nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.Icon{
					SVGFunc: func() *core.SVG {
						if ignored() {
							return lucide.Eye()
						}
						return lucide.EyeOff()
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 16, Color: a.palette().Subtext0}
					},
				}
			},
		}),
		func() {
			if ignored() {
				a.unignoreUser(cx, uid)
				return
			}
			a.openIgnoreUserConfirm(uid)
		},
	)
}

func (a *App) ignoreUserConfirmDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID:       a.ignoreTarget.Get,
		FallbackName: func() string { return a.userDisplayName(a.ignoreTarget.Get()) },
		TestID:       "ignore-user-pill",
	})

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.ignoreTarget.Set("")
		errText.Set("")
	}

	confirm := func() {
		uid := a.ignoreTarget.Get()
		do := a.ignoreUserFunc()
		if busy.Get() || uid == "" || do == nil {
			return
		}
		name := a.userDisplayName(uid)
		busy.Set(true)
		errText.Set("")
		go func() {
			err := do(context.Background(), uid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.ignoreTarget.Set("")
				a.showToast(locales.UserIgnoredToast(cx, name))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.ignoreTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.UserIgnoreTitle(cx) },
		Width:     380,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							uid := a.ignoreTarget.Get()
							if uid == "" {
								return nil
							}
							msgs := locales.For(cx)
							return userWithIDSpans(msgs, msgs.UserIgnoreBody, uid, a.userDisplayName(uid), targetPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, LineHeight: 20, Color: a.palette().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Text{
								ContentFunc: errText.Get,
								StyleFunc: func() core.Style {
									return core.Style{Color: a.palette().Red, FontSize: 12.5}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.UserIgnoring(cx)
				}
				return locales.UserIgnore(cx)
			}, adwButtonDestructive, confirm),
		},
	})
}

// ignoredUsersGroup lists ignored users on the Privacy settings page.
func (a *App) ignoredUsersGroup(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		users := a.ignoredUsers()
		title := func() string { return locales.SettingsPrivacyGroupIgnored(cx) }
		if len(users) == 0 {
			return a.adwPreferencesGroupFunc(cx, title, nil,
				a.adwActionRowFunc(cx, func() string { return locales.SettingsPrivacyNoIgnored(cx) }, nil, nil, nil),
			)
		}
		rows := make([]core.Node, 0, len(users))
		for _, uid := range users {
			rows = append(rows, a.ignoredUserRow(cx, uid))
		}
		return a.adwPreferencesGroupFunc(cx, title, nil, rows...)
	})
}

func (a *App) ignoredUserRow(cx *core.Scope, uid id.UserID) core.Node {
	var name, abbr string
	var mxc id.ContentURIString
	color := state.ColorIndexFor(string(uid))
	if a.matrix != nil {
		if d := a.matrix.GetUserDetails(context.Background(), uid, ""); d != nil {
			name, mxc, abbr, color = d.DisplayName, d.AvatarMXC, d.Abbr, d.ColorIndex
		}
	}
	if name == "" {
		name = string(uid)
	}
	if abbr == "" {
		abbr = state.AbbrFor(name)
	}
	var subtitle func() string
	if name != string(uid) {
		subtitle = func() string { return string(uid) }
	}
	return a.adwActionRowWithPrefixFunc(
		cx,
		a.adwAvatar(cx,
			func() id.ContentURIString { return mxc },
			func() string { return abbr },
			func() int { return color },
			32, 999, 12,
		),
		func() string { return name },
		subtitle,
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(16),
						Height:         core.Pt(16),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return a.unignoringUser.Get() == uid },
							Then: func(cx *core.Scope) core.Node {
								return nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
							},
						},
					},
				},
				a.adwCompactButton(cx, func() string { return locales.UserUnignore(cx) }, adwButtonRegular, func() {
					a.unignoreUser(cx, uid)
				}),
			},
		},
		nil,
	)
}
