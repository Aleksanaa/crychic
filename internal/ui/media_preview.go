// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// mediaPreviewPolicy is the part of matrix.Service that decides and stores
// media preview preferences.
type mediaPreviewPolicy interface {
	ShouldShowMedia(roomID id.RoomID, eventID id.EventID) bool
	ShouldShowInviteAvatars() bool
	RevealMedia(roomID id.RoomID, eventID id.EventID)
	RoomMediaPreview(roomID id.RoomID) state.MediaPreviewConfig
	SetMediaPreviews(ctx context.Context, v state.MediaPreviewValue) error
	SetInviteAvatars(ctx context.Context, v state.MediaPreviewValue) error
	SetRoomMediaPreviews(ctx context.Context, roomID id.RoomID, v state.MediaPreviewValue) error
}

func (a *App) mediaPreviewPolicy() mediaPreviewPolicy {
	if a.mediaPreviewHook != nil {
		return a.mediaPreviewHook
	}
	if a.matrix != nil {
		return a.matrix
	}
	return nil
}

// mediaShown reports whether a message's media may render and download.
func (a *App) mediaShown(m *state.Message) bool {
	if m == nil {
		return false
	}
	_ = a.rev.Get()
	p := a.mediaPreviewPolicy()
	return p == nil || p.ShouldShowMedia(m.RoomID, m.EventID)
}

func (a *App) revealMedia(m *state.Message) {
	if m == nil {
		return
	}
	if p := a.mediaPreviewPolicy(); p != nil {
		p.RevealMedia(m.RoomID, m.EventID)
	}
}

func (a *App) inviteAvatarsShown() bool {
	_ = a.rev.Get()
	p := a.mediaPreviewPolicy()
	return p == nil || p.ShouldShowInviteAvatars()
}

// hiddenMediaPlaceholder fills a media box whose preview is hidden.
func (a *App) hiddenMediaPlaceholder(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.All(8)},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.EyeOff(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 20, Color: a.palette().Subtext1}
				},
			},
			core.Text{
				ContentFunc: func() string { return locales.MediaShowHidden(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12.5, Color: a.palette().Subtext1}
				},
			},
		},
	}
}

func effectiveMediaPreviews(v state.MediaPreviewValue) state.MediaPreviewValue {
	if v == state.MediaPreviewUnset {
		return state.MediaPreviewOn
	}
	return v
}

// mediaPreviewSettingRows builds the global media preview controls of the
// Privacy page.
func (a *App) mediaPreviewSettingRows(cx *core.Scope, account func() state.AccountState) []core.Node {
	pendingPreviews := core.NewSignal[*state.MediaPreviewValue](cx, nil)
	pendingAvatars := core.NewSignal[*bool](cx, nil)
	saving := core.NewSignal(cx, false)

	previews := func() state.MediaPreviewValue {
		if p := pendingPreviews.Get(); p != nil {
			return *p
		}
		return effectiveMediaPreviews(account().MediaPreview.MediaPreviews)
	}
	avatars := func() bool {
		if p := pendingAvatars.Get(); p != nil {
			return *p
		}
		return effectiveMediaPreviews(account().MediaPreview.InviteAvatars) == state.MediaPreviewOn
	}
	save := func(write func(mediaPreviewPolicy) error, clear func()) {
		p := a.mediaPreviewPolicy()
		if p == nil {
			clear()
			return
		}
		saving.Set(true)
		go func() {
			err := write(p)
			cx.Post(func() {
				saving.Set(false)
				clear()
				if err != nil {
					a.showToast(locales.SettingsMediaPreviewFailed(cx, formatMatrixError(locales.For(cx), err)))
				}
			})
		}()
	}

	type choice struct {
		label func(*core.Scope) string
		value state.MediaPreviewValue
	}
	choices := []choice{
		{locales.SettingsMediaPreviewOn, state.MediaPreviewOn},
		{locales.SettingsMediaPreviewPrivate, state.MediaPreviewPrivate},
		{locales.SettingsMediaPreviewOff, state.MediaPreviewOff},
	}
	opts := make([]adwToggleOption, 0, len(choices))
	for _, c := range choices {
		ch := c
		opts = append(opts, adwToggleOption{
			LabelFunc: func() string { return ch.label(cx) },
			Active:    func() bool { return previews() == ch.value },
			OnPress: func() {
				if saving.Get() || previews() == ch.value {
					return
				}
				v := ch.value
				pendingPreviews.Set(&v)
				save(func(p mediaPreviewPolicy) error {
					return p.SetMediaPreviews(context.Background(), v)
				}, func() { pendingPreviews.Set(nil) })
			},
		})
	}
	return []core.Node{
		a.adwTitledToggleRow(cx, func() string { return locales.SettingsMediaPreviews(cx) }, opts),
		a.adwSwitchRowFunc(
			cx,
			func() string { return locales.SettingsInviteAvatars(cx) },
			func() string { return locales.SettingsInviteAvatarsDesc(cx) },
			avatars,
			saving.Get,
			func(on bool) {
				v := state.MediaPreviewOff
				if on {
					v = state.MediaPreviewOn
				}
				pendingAvatars.Set(&on)
				save(func(p mediaPreviewPolicy) error {
					return p.SetInviteAvatars(context.Background(), v)
				}, func() { pendingAvatars.Set(nil) })
			},
		),
	}
}

// roomMediaPreviewRow builds the per-room media preview override.
func (a *App) roomMediaPreviewRow(cx *core.Scope, roomID id.RoomID) core.Node {
	pending := core.NewSignal[*state.MediaPreviewValue](cx, nil)
	saving := core.NewSignal(cx, false)
	current := func() state.MediaPreviewValue {
		if p := pending.Get(); p != nil {
			return *p
		}
		_ = a.rev.Get()
		if p := a.mediaPreviewPolicy(); p != nil {
			return p.RoomMediaPreview(roomID).MediaPreviews
		}
		return state.MediaPreviewUnset
	}
	type choice struct {
		label func(*core.Scope) string
		value state.MediaPreviewValue
	}
	choices := []choice{
		{locales.RoomMediaPreviewDefault, state.MediaPreviewUnset},
		{locales.RoomMediaPreviewShow, state.MediaPreviewOn},
		{locales.RoomMediaPreviewHide, state.MediaPreviewOff},
	}
	opts := make([]adwToggleOption, 0, len(choices))
	for _, c := range choices {
		ch := c
		opts = append(opts, adwToggleOption{
			LabelFunc: func() string { return ch.label(cx) },
			Active:    func() bool { return current() == ch.value },
			OnPress: func() {
				p := a.mediaPreviewPolicy()
				if p == nil || saving.Get() || current() == ch.value {
					return
				}
				v := ch.value
				pending.Set(&v)
				saving.Set(true)
				go func() {
					err := p.SetRoomMediaPreviews(context.Background(), roomID, v)
					cx.Post(func() {
						saving.Set(false)
						pending.Set(nil)
						if err != nil {
							a.showToast(locales.SettingsMediaPreviewFailed(cx, formatMatrixError(locales.For(cx), err)))
						}
					})
				}()
			},
		})
	}
	return a.adwInlineToggleRow(cx, func() string { return locales.SettingsMediaPreviews(cx) }, opts)
}
