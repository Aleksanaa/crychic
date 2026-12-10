// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func (s *settingsState) notificationsPage(cx *core.Scope) core.Node {
	permission := core.NewSignal(cx, core.NotificationsNotAsked)
	// Check once when opened, and again whenever the window comes back, as
	// the user may have changed it in the system's settings meanwhile.
	firstCheck := true
	cx.Effect(func() {
		active := cx.Env().Lifecycle() == core.LifecycleActive
		if !firstCheck && !active {
			return
		}
		firstCheck = false
		cx.NotificationPermission(func(p core.NotificationPermission) {
			cx.Post(func() { permission.Set(p) })
		})
	})
	prefs := s.app.notifyPrefs.Get
	blocked := func() bool {
		p := permission.Get()
		return p == core.NotificationsDenied || p == core.NotificationsUnavailable
	}
	enabled := func() bool { return prefs().Enabled && !blocked() }
	disabled := func() bool { return !enabled() }
	update := func(edit func(*config.NotificationPrefs)) {
		next := prefs()
		edit(&next)
		s.app.setNotificationPrefs(next)
	}
	notificationSwitch := func(title func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
		return s.app.adwSwitch(cx, title, checked, isDisabled, onChange)
	}
	switchRow := func(title func() string, subtitle func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
		return s.app.adwSwitchRowFunc(cx, title, subtitle, checked, isDisabled, onChange)
	}
	openSystemSettings := func() {
		cx.OpenPermissionSettings(core.PermissionNotifications, func(opened bool) {
			if !opened {
				cx.Post(func() { s.app.showToast(locales.SettingsNotifOpenSettingsFailed(cx)) })
			}
		})
	}
	showNotifTitle := func() string { return locales.SettingsNotifShow(cx) }
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsNotifGroupThisDevice(cx) }, nil,
				s.app.adwActionRowFunc(cx, showNotifTitle,
					func() string {
						switch permission.Get() {
						case core.NotificationsDenied:
							return locales.SettingsNotifBlocked(cx)
						case core.NotificationsUnavailable:
							return locales.SettingsNotifUnavailable(cx)
						default:
							return ""
						}
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return permission.Get() == core.NotificationsDenied },
								Then: func(cx *core.Scope) core.Node {
									return s.app.adwCompactButton(cx, func() string { return locales.SettingsNotifOpenSettings(cx) }, adwButtonRegular, openSystemSettings)
								},
							},
							notificationSwitch(showNotifTitle, enabled, blocked, func(on bool) {
								if !on {
									s.app.setNotificationsEnabled(cx, false)
									return
								}
								cx.RequestNotificationPermission(func(p core.NotificationPermission) {
									cx.Post(func() {
										permission.Set(p)
										if p == core.NotificationsGranted {
											s.app.setNotificationsEnabled(cx, true)
										}
									})
								})
							}),
						},
					},
					nil,
				),
				switchRow(func() string { return locales.SettingsNotifShowContent(cx) }, nil,
					func() bool { return prefs().ShowContent },
					disabled,
					func(on bool) { update(func(p *config.NotificationPrefs) { p.ShowContent = on }) },
				),
				switchRow(func() string { return locales.SettingsNotifPlaySound(cx) }, nil,
					func() bool { return prefs().Sound },
					disabled,
					func(on bool) { update(func(p *config.NotificationPrefs) { p.Sound = on }) },
				),
			),
			core.Group(s.app.accountNotifyGroups(cx)),
		},
	}
}
