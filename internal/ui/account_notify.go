// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// accountNotifyGroups renders the notification settings every device of the
// account shares. A change shows at once and stays shown until the writes
// it started finish and the rules are read back.
func (a *App) accountNotifyGroups(cx *core.Scope) []core.Node {
	pending := core.NewSignal[*matrix.AccountNotifySettings](cx, nil)
	inflight := 0
	current := func() matrix.AccountNotifySettings {
		if p := pending.Get(); p != nil {
			return *p
		}
		_ = a.rev.Get()
		if a.matrix == nil {
			return matrix.AccountNotifySettings{}
		}
		return a.matrix.AccountNotifySettings()
	}
	muted := func() bool { return current().Muted }
	apply := func(edit func(*matrix.AccountNotifySettings)) {
		if a.matrix == nil {
			return
		}
		next := current()
		edit(&next)
		pending.Set(&next)
		inflight++
		go func() {
			err := a.matrix.SetAccountNotifySettings(context.Background(), next)
			cx.Post(func() {
				inflight--
				if inflight == 0 {
					pending.Set(nil)
				}
				if err != nil {
					a.showToast(locales.RoomNotifyUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
				}
			})
		}()
	}
	switchRow := func(title func() string, checked func() bool, disabled func() bool, onChange func(bool)) core.Node {
		return a.adwActionRowFunc(cx, title, nil, nsui.Switch{
			LabelFunc: title,
			Checked:   checked,
			Disabled:  disabled,
			OnChange:  onChange,
		}, nil)
	}
	levelRow := func(title func() string, all func(matrix.AccountNotifySettings) bool, set func(*matrix.AccountNotifySettings, bool)) core.Node {
		option := func(label func() string, wantAll bool) adwToggleOption {
			return adwToggleOption{
				LabelFunc: label,
				Active:    func() bool { return all(current()) == wantAll },
				OnPress: func() {
					if !muted() && all(current()) != wantAll {
						apply(func(s *matrix.AccountNotifySettings) { set(s, wantAll) })
					}
				},
			}
		}
		return core.View{
			StyleFunc: func() core.Style {
				st := core.Style{}
				if muted() {
					st.Opacity = core.Alpha(0.5)
				}
				return st
			},
			Children: []core.Node{
				a.adwTitledToggleRow(cx, title, []adwToggleOption{
					option(func() string { return locales.RoomNotifyAll(cx) }, true),
					option(func() string { return locales.RoomNotifyMentions(cx) }, false),
				}),
			},
		}
	}

	shared := a.adwPreferencesGroupFunc(cx, func() string { return locales.RoomNotifyAllDevices(cx) }, nil,
		switchRow(func() string { return locales.SettingsNotifAccount(cx) },
			func() bool { return !current().Muted }, nil,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.Muted = !on }) }),
		levelRow(func() string { return locales.SettingsNotifGroupChats(cx) },
			func(s matrix.AccountNotifySettings) bool { return s.GroupsAll },
			func(s *matrix.AccountNotifySettings, v bool) { s.GroupsAll = v }),
		levelRow(func() string { return locales.SettingsNotifDirectMessages(cx) },
			func(s matrix.AccountNotifySettings) bool { return s.DMsAll },
			func(s *matrix.AccountNotifySettings, v bool) { s.DMsAll = v }),
		switchRow(func() string { return locales.SettingsNotifMentions(cx) },
			func() bool { return current().UserMentions }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.UserMentions = on }) }),
		switchRow(func() string { return locales.SettingsNotifRoomMentions(cx) },
			func() bool { return current().RoomMentions }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.RoomMentions = on }) }),
		switchRow(func() string { return locales.SettingsNotifInvitations(cx) },
			func() bool { return current().Invites }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.Invites = on }) }),
		switchRow(func() string { return locales.SettingsNotifSoundDMs(cx) },
			func() bool { return current().SoundDMs }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.SoundDMs = on }) }),
		switchRow(func() string { return locales.SettingsNotifSoundMentions(cx) },
			func() bool { return current().SoundMentions }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.SoundMentions = on }) }),
	)

	newKeyword := core.NewSignal(cx, "")
	addKeyword := func() {
		kw := strings.TrimSpace(newKeyword.Get())
		if kw == "" || a.matrix == nil {
			return
		}
		if !matrix.ValidNotifyKeyword(kw) {
			a.showToast(locales.SettingsNotifKeywordSlash(cx))
			return
		}
		go func() {
			err := a.matrix.AddNotifyKeyword(context.Background(), kw)
			cx.Post(func() {
				if err != nil {
					a.showToast(locales.SettingsNotifKeywordAddFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				if strings.TrimSpace(newKeyword.Get()) == kw {
					newKeyword.Set("")
				}
			})
		}()
	}
	removeKeyword := func(kw string) {
		go func() {
			if err := a.matrix.RemoveNotifyKeyword(context.Background(), kw); err != nil {
				cx.Post(func() {
					a.showToast(locales.SettingsNotifKeywordRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
				})
			}
		}()
	}
	keywordList := core.NewMemo(cx, func() string { return strings.Join(current().Keywords, "\x00") })
	keywords := core.Dynamic(func(cx *core.Scope) core.Node {
		joined := keywordList.Get()
		rows := []core.Node{
			switchRow(func() string { return locales.SettingsNotifKeywords(cx) },
				func() bool { return current().KeywordsOn },
				func() bool { return muted() || joined == "" },
				func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.KeywordsOn = on }) }),
		}
		if joined != "" {
			for _, k := range strings.Split(joined, "\x00") {
				kw := k
				rows = append(rows, a.adwActionRow(cx, kw, nil,
					a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsNotifKeywordRemove(cx) }, nil, func() { removeKeyword(kw) }), nil))
			}
		}
		rows = append(rows, a.adwEntryRowFunc(cx, func() string { return locales.SettingsNotifKeywordAdd(cx) }, nil, newKeyword, false, addKeyword))
		return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsNotifKeywords(cx) }, nil, rows...)
	})
	return []core.Node{shared, keywords}
}
