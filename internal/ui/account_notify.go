// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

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
					a.showToast("Could not update notifications: " + err.Error())
				}
			})
		}()
	}
	switchRow := func(title string, checked func() bool, disabled func() bool, onChange func(bool)) core.Node {
		return a.adwActionRow(cx, title, nil, nsui.Switch{
			Label:    title,
			Checked:  checked,
			Disabled: disabled,
			OnChange: onChange,
		}, nil)
	}
	levelRow := func(title string, all func(matrix.AccountNotifySettings) bool, set func(*matrix.AccountNotifySettings, bool)) core.Node {
		option := func(label string, wantAll bool) adwToggleOption {
			return adwToggleOption{
				Label:  label,
				Active: func() bool { return all(current()) == wantAll },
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
					option("All Messages", true),
					option("Mentions & Keywords", false),
				}),
			},
		}
	}

	shared := a.adwPreferencesGroup(cx, "All Devices", "",
		switchRow("Account Notifications",
			func() bool { return !current().Muted }, nil,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.Muted = !on }) }),
		levelRow("Group Chats",
			func(s matrix.AccountNotifySettings) bool { return s.GroupsAll },
			func(s *matrix.AccountNotifySettings, v bool) { s.GroupsAll = v }),
		levelRow("Direct Messages",
			func(s matrix.AccountNotifySettings) bool { return s.DMsAll },
			func(s *matrix.AccountNotifySettings, v bool) { s.DMsAll = v }),
		switchRow("Mentions",
			func() bool { return current().UserMentions }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.UserMentions = on }) }),
		switchRow("Room Mentions",
			func() bool { return current().RoomMentions }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.RoomMentions = on }) }),
		switchRow("Invitations",
			func() bool { return current().Invites }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.Invites = on }) }),
		switchRow("Sound for Direct Messages",
			func() bool { return current().SoundDMs }, muted,
			func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.SoundDMs = on }) }),
		switchRow("Sound for Mentions",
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
			a.showToast("Keywords cannot contain slashes")
			return
		}
		go func() {
			err := a.matrix.AddNotifyKeyword(context.Background(), kw)
			cx.Post(func() {
				if err != nil {
					a.showToast("Could not add keyword: " + err.Error())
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
				cx.Post(func() { a.showToast("Could not remove keyword: " + err.Error()) })
			}
		}()
	}
	keywordList := core.NewMemo(cx, func() string { return strings.Join(current().Keywords, "\x00") })
	keywords := core.Dynamic(func(cx *core.Scope) core.Node {
		joined := keywordList.Get()
		rows := []core.Node{
			switchRow("Keywords",
				func() bool { return current().KeywordsOn },
				func() bool { return muted() || joined == "" },
				func(on bool) { apply(func(s *matrix.AccountNotifySettings) { s.KeywordsOn = on }) }),
		}
		if joined != "" {
			for _, k := range strings.Split(joined, "\x00") {
				kw := k
				rows = append(rows, a.adwActionRow(cx, kw, nil,
					a.adwIconButton(cx, lucide.Trash, "Remove keyword", nil, func() { removeKeyword(kw) }), nil))
			}
		}
		rows = append(rows, a.adwEntryRow(cx, "Add Keyword", "", newKeyword, false, addKeyword))
		return a.adwPreferencesGroup(cx, "Keywords", "", rows...)
	})
	return []core.Node{shared, keywords}
}
