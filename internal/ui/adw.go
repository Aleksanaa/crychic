// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

// snappyCurve is a fast-out exponential cubic Bézier (snappy launch, crisp settle).
var snappyCurve = core.Curve{X1: 0.16, Y1: 1, X2: 0.3, Y2: 1}

func (a *App) isRoomFavourite(roomID id.RoomID) bool {
	if roomID == "" || a.store == nil {
		return false
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var fav bool
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			fav = r.IsFavourite
		}
	})
	return fav
}

func (a *App) toggleRoomFavourite(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" || a.store == nil {
		return
	}
	next := !a.isRoomFavourite(roomID)
	if a.matrix == nil {
		a.store.WithLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				r.IsFavourite = next
			}
		})
		a.NotifyStateChanged()
		return
	}
	go func() {
		err := a.matrix.SetRoomFavourite(context.Background(), roomID, next)
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.RoomFavUpdateFailed(cx, err.Error()))
				return
			}
			if next {
				a.showToast(locales.RoomFavAdded(cx))
			} else {
				a.showToast(locales.RoomFavRemoved(cx))
			}
		})
	}()
}

// adwRoomFavoriteMenuItem renders "[heart] Set Favorite" or "[heart-off] Unset Favorite"
// for a joined room.
func (a *App) adwRoomFavoriteMenuItem(cx *core.Scope, roomID func() id.RoomID) core.Node {
	return core.Show{
		When: func() bool { return a.isRoomFavourite(roomID()) },
		Then: func(cx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.HeartOff, func() string { return locales.RoomFavUnset(cx) }, func() {
				a.toggleRoomFavourite(cx, roomID())
			})
		},
		Else: func(cx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Heart, func() string { return locales.RoomFavSet(cx) }, func() {
				a.toggleRoomFavourite(cx, roomID())
			})
		},
	}
}

func (a *App) isRoomLowPriority(roomID id.RoomID) bool {
	if roomID == "" || a.store == nil {
		return false
	}
	_ = a.rev.Get()
	var low bool
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			low = r.IsLowPriority
		}
	})
	return low
}

func (a *App) toggleRoomLowPriority(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" || a.store == nil {
		return
	}
	next := !a.isRoomLowPriority(roomID)
	if a.matrix == nil {
		a.store.WithLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				r.IsLowPriority = next
				if next {
					r.IsFavourite = false
				}
			}
		})
		a.NotifyStateChanged()
		return
	}
	go func() {
		err := a.matrix.SetRoomLowPriority(context.Background(), roomID, next)
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.RoomLowPrioUpdateFailed(cx, err.Error()))
				return
			}
			if next {
				a.showToast(locales.RoomLowPrioMoved(cx))
			} else {
				a.showToast(locales.RoomLowPrioRemoved(cx))
			}
		})
	}()
}

func (a *App) adwRoomLowPriorityMenuItem(cx *core.Scope, roomID func() id.RoomID) core.Node {
	return core.Show{
		When: func() bool { return a.isRoomLowPriority(roomID()) },
		Then: func(cx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.ArrowUp, func() string { return locales.RoomLowPrioUnset(cx) }, func() {
				a.toggleRoomLowPriority(cx, roomID())
			})
		},
		Else: func(cx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.ArrowDown, func() string { return locales.RoomLowPrioSet(cx) }, func() {
				a.toggleRoomLowPriority(cx, roomID())
			})
		},
	}
}

// roomNotifyChoice is one room notification level as the menu and the
// details panel show it.
type roomNotifyChoice struct {
	level state.RoomNotifyLevel
	icon  func() *core.SVG
	menu  func(*core.Scope) string
	short func(*core.Scope) string
}

var roomNotifyChoices = []roomNotifyChoice{
	{state.RoomNotifyDefault, lucide.Bell, locales.RoomNotifyDefault, locales.RoomNotifyDefault},
	{state.RoomNotifyAll, lucide.BellRing, locales.RoomNotifyAll, locales.RoomNotifyAllShort},
	{state.RoomNotifyMentions, lucide.AtSign, locales.RoomNotifyMentions, locales.RoomNotifyMentionsShort},
	{state.RoomNotifyMute, lucide.BellOff, locales.RoomNotifyMute, locales.RoomNotifyMute},
}

func (a *App) roomNotifyLevel(roomID id.RoomID) state.RoomNotifyLevel {
	if roomID == "" || a.store == nil {
		return state.RoomNotifyDefault
	}
	_ = a.rev.Get()
	level := state.RoomNotifyDefault
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			level = r.NotifyLevel
		}
	})
	return level
}

func (a *App) setRoomNotifyLevel(cx *core.Scope, roomID id.RoomID, choice roomNotifyChoice) {
	if roomID == "" || a.store == nil || a.roomNotifyLevel(roomID) == choice.level {
		return
	}
	if a.matrix == nil {
		a.store.WithLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				r.NotifyLevel = choice.level
			}
		})
		a.NotifyStateChanged()
		return
	}
	go func() {
		err := a.matrix.SetRoomNotifyLevel(context.Background(), roomID, choice.level)
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.RoomNotifyUpdateFailed(cx, err.Error()))
				return
			}
			a.showToast(locales.RoomNotifyToast(cx, choice.menu(cx)))
		})
	}()
}

// adwRoomNotifyMenuItems renders the room notification levels as radio items.
func (a *App) adwRoomNotifyMenuItems(cx *core.Scope, roomID func() id.RoomID) core.Node {
	items := make([]core.Node, 0, len(roomNotifyChoices))
	for _, c := range roomNotifyChoices {
		choice := c
		items = append(items, a.adwContextMenuRadioItemFunc(
			choice.icon,
			func() string { return choice.menu(cx) },
			func() bool { return a.roomNotifyLevel(roomID()) == choice.level },
			func() { a.setRoomNotifyLevel(cx, roomID(), choice) },
		))
	}
	return core.Group(items)
}

var roomNotifyOverrideChoices = []struct {
	override config.RoomNotifyOverride
	label    func(*core.Scope) string
}{
	{config.RoomNotifyFollow, locales.RoomNotifyOverrideFollow},
	{config.RoomNotifyMentions, locales.RoomNotifyMentionsShort},
	{config.RoomNotifyOff, locales.RoomNotifyOverrideOff},
}

// adwRoomNotifyRows renders a room's notification settings as segmented
// toggles: the level every device shares, then this device's narrowing.
func (a *App) adwRoomNotifyRows(cx *core.Scope, roomID id.RoomID) []core.Node {
	shared := make([]adwToggleOption, 0, len(roomNotifyChoices))
	for _, c := range roomNotifyChoices {
		choice := c
		shared = append(shared, adwToggleOption{
			LabelFunc: func() string { return choice.short(cx) },
			Active:    func() bool { return a.roomNotifyLevel(roomID) == choice.level },
			OnPress:   func() { a.setRoomNotifyLevel(cx, roomID, choice) },
		})
	}
	local := make([]adwToggleOption, 0, len(roomNotifyOverrideChoices))
	for _, c := range roomNotifyOverrideChoices {
		choice := c
		local = append(local, adwToggleOption{
			LabelFunc: func() string { return choice.label(cx) },
			Active:    func() bool { return a.roomNotifyOverride(roomID) == choice.override },
			OnPress:   func() { a.setRoomNotifyOverride(roomID, choice.override) },
		})
	}
	return []core.Node{
		a.adwTitledToggleRow(cx, func() string { return locales.RoomNotifyAllDevices(cx) }, shared),
		a.adwTitledToggleRow(cx, func() string { return locales.RoomNotifyThisDevice(cx) }, local),
	}
}

func (a *App) adwTitledToggleRow(cx *core.Scope, title func() string, opts []adwToggleOption) core.Node {
	return core.View{
		Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
				},
			},
			a.adwToggleGroup(cx, opts...),
		},
	}
}

func (a *App) isRoomUnread(roomID id.RoomID) bool {
	if roomID == "" || a.store == nil {
		return false
	}
	_ = a.rev.Get()
	var unread bool
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			unread = r.MarkedUnread || r.UnreadMessages > 0 || r.UnreadNotifs > 0
		}
	})
	return unread
}

func (a *App) toggleRoomUnread(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" || a.store == nil {
		return
	}
	next := !a.isRoomUnread(roomID)
	if a.matrix == nil {
		a.store.WithLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				r.MarkedUnread = next
				if !next {
					r.UnreadMessages = 0
					r.UnreadNotifs = 0
					r.UnreadHighlights = 0
				}
			}
		})
		a.NotifyStateChanged()
		return
	}
	go func() {
		err := a.matrix.SetRoomMarkedUnread(context.Background(), roomID, next)
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.RoomReadUpdateFailed(cx, err.Error()))
				return
			}
			if next {
				a.showToast(locales.RoomMarkedUnread(cx))
			} else {
				a.showToast(locales.RoomMarkedRead(cx))
			}
		})
	}()
}

func (a *App) adwRoomUnreadMenuItem(cx *core.Scope, roomID func() id.RoomID) core.Node {
	return core.Show{
		When: func() bool { return a.isRoomUnread(roomID()) },
		Then: func(cx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.MailOpen, func() string { return locales.RoomMarkRead(cx) }, func() {
				a.toggleRoomUnread(cx, roomID())
			})
		},
		Else: func(cx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Mail, func() string { return locales.RoomMarkUnread(cx) }, func() {
				a.toggleRoomUnread(cx, roomID())
			})
		},
	}
}

// adwButtonKind selects a Libadwaita button style class.
type adwButtonKind uint8

const (
	adwButtonRegular adwButtonKind = iota
	adwButtonSuggested
	adwButtonDestructive
	adwButtonFlat
)

// adwBoxedList renders a GNOME HIG .boxed-list container with 1px internal hairlines.
func (a *App) adwBoxedList(cx *core.Scope, rows ...core.Node) core.Node {
	children := make([]core.Node, 0, len(rows)*2)
	for i, r := range rows {
		if r == nil {
			continue
		}
		if len(children) > 0 {
			children = append(children, core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Height:     core.Pt(1),
						Background: a.palette().Hairline,
					}
				},
			})
		}
		children = append(children, r)
		_ = i
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Background:   p.CardBG,
				CornerRadius: 12,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				Overflow:     core.Hidden,
			}
		},
		Children: children,
	}
}

// adwPreferencesGroup renders a GNOME HIG AdwPreferencesGroup (heading + boxed list).
func (a *App) adwPreferencesGroup(cx *core.Scope, title, description string, rows ...core.Node) core.Node {
	var titleFn, descFn func() string
	if title != "" {
		titleFn = func() string { return title }
	}
	if description != "" {
		descFn = func() string { return description }
	}
	return a.adwPreferencesGroupFunc(cx, titleFn, descFn, rows...)
}

// adwPreferencesGroupFunc renders an AdwPreferencesGroup whose heading and
// description update reactively (e.g. on language changes).
func (a *App) adwPreferencesGroupFunc(cx *core.Scope, title, description func() string, rows ...core.Node) core.Node {
	var children []core.Node
	if title != nil {
		children = append(children, core.Text{
			ContentFunc: title,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize:   13,
					FontWeight: core.FontWeightBold,
					Color:      a.palette().Text,
					Margin:     core.Edges{Left: 2, Bottom: 2},
				}
			},
		})
	}
	if description != nil {
		children = append(children, core.Text{
			ContentFunc: description,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize: 12,
					Color:    a.palette().Subtext0,
					Margin:   core.Edges{Left: 2, Bottom: 6},
				}
			},
		})
	}
	children = append(children, a.adwBoxedList(cx, rows...))
	return core.View{
		Style:    core.Style{Gap: 6},
		Children: children,
	}
}

// adwEntryRow renders a GNOME HIG AdwEntryRow inside a boxed list.
func (a *App) adwEntryRow(cx *core.Scope, title, placeholder string, sig *core.Signal[string], password bool, onSubmit func()) core.Node {
	return a.adwEntryRowWithSuffixFunc(cx, func() string { return title }, func() string { return placeholder }, sig, password, onSubmit, nil)
}

// adwEntryRowFunc renders an AdwEntryRow with reactive title and placeholder.
func (a *App) adwEntryRowFunc(cx *core.Scope, title, placeholder func() string, sig *core.Signal[string], password bool, onSubmit func()) core.Node {
	return a.adwEntryRowWithSuffixFunc(cx, title, placeholder, sig, password, onSubmit, nil)
}

// adwEntryRowWithSuffixFunc renders a GNOME HIG AdwEntryRow with reactive title,
// placeholder, and an optional trailing widget (such as a submit button or
// in-place spinner). Clicking anywhere on the row focuses the input.
func (a *App) adwEntryRowWithSuffixFunc(cx *core.Scope, title, placeholder func() string, sig *core.Signal[string], password bool, onSubmit func(), suffix core.Node) core.Node {
	revealed := core.NewSignal(cx, false)
	inputRef := new(core.Ref)

	children := []core.Node{
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
			Children: []core.Node{
				core.Text{
					ContentFunc: title,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   11.5,
							FontWeight: core.FontWeightMedium,
							Color:      a.palette().Subtext0,
						}
					},
				},
				core.Dynamic(func(cx *core.Scope) core.Node {
					masked := password && !revealed.Get()
					return core.Input{
						Ref:             inputRef,
						Value:           sig.Get,
						PlaceholderFunc: placeholder,
						Masked:          masked,
						OnChange:        func(s string) { sig.Set(s) },
						OnSubmit:        func(string) { onSubmit() },
						StyleFunc: func() core.Style {
							return core.Style{
								Height:   core.Pt(24),
								FontSize: 14,
								Color:    a.palette().Text,
							}
						},
					}
				}),
			},
		},
	}
	if password {
		children = append(children, core.View{
			OnPress: func(core.PressEvent) { revealed.Set(!revealed.Get()) },
			StyleFunc: func() core.Style {
				return core.Style{
					Width:          core.Pt(30),
					Height:         core.Pt(30),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: a.palette().ActiveBG},
				}
			},
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					ic := lucide.Eye()
					if revealed.Get() {
						ic = lucide.EyeOff()
					}
					return core.Icon{
						SVG: ic,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 15, Color: a.palette().Subtext0}
						},
					}
				}),
			},
		})
	}
	if suffix != nil {
		children = append(children, suffix)
	}

	return core.View{
		NoFocus: true,
		OnPress: func(core.PressEvent) { inputRef.Focus() },
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				MinHeight:  core.Pt(54),
				Padding:    core.Edges{Left: 14, Right: 10, Top: 7, Bottom: 7},
				Gap:        8,
				Hover:      &core.Style{Background: a.palette().HoverBG},
			}
		},
		Children: children,
	}
}

// adwActionRow renders a GNOME HIG AdwActionRow inside a boxed list.
func (a *App) adwActionRow(cx *core.Scope, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwActionRowWithPrefixFunc(cx, nil, func() string { return title }, subtitle, suffix, onPress)
}

// adwActionRowWithPrefix renders a GNOME HIG AdwActionRow with an optional
// leading prefix widget (e.g. an icon or thumbnail preview) before the title
// and subtitle column.
func (a *App) adwActionRowWithPrefix(cx *core.Scope, prefix core.Node, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwActionRowWithPrefixFunc(cx, prefix, func() string { return title }, subtitle, suffix, onPress)
}

// adwActionRowFunc renders an AdwActionRow with a reactive title.
func (a *App) adwActionRowFunc(cx *core.Scope, title func() string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwActionRowWithPrefixFunc(cx, nil, title, subtitle, suffix, onPress)
}

// adwActionRowWithPrefixFunc renders an AdwActionRow with an optional leading
// prefix widget and a reactive title.
func (a *App) adwActionRowWithPrefixFunc(cx *core.Scope, prefix core.Node, title func() string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	children := make([]core.Node, 0, 3)
	if prefix != nil {
		children = append(children, prefix)
	}
	children = append(children,
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
			Children: []core.Node{
				core.Text{
					ContentFunc: title,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   14,
							FontWeight: core.FontWeightMedium,
							Color:      a.palette().Text,
						}
					},
				},
				core.Show{
					When: func() bool { return subtitle != nil && subtitle() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.Text{
							ContentFunc: subtitle,
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize: 12,
									Color:    a.palette().Subtext0,
								}
							},
						}
					},
				},
			},
		},
		suffix,
	)
	v := core.View{
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(52),
				Padding:        edgesXY(14, 10),
				Gap:            12,
			}
			if onPress != nil {
				st.Hover = &core.Style{Background: a.palette().HoverBG}
			}
			return st
		},
		Children: children,
	}
	if onPress != nil {
		v.OnPress = func(core.PressEvent) { onPress() }
	}
	return v
}

// adwMonoActionRow renders an adwActionRow whose subtitle is a monospace,
// single-line technical value (e.g. Matrix ID, homeserver URL, device ID, key).
func (a *App) adwMonoActionRow(cx *core.Scope, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwMonoActionRowFunc(cx, func() string { return title }, subtitle, suffix, onPress)
}

// adwMonoActionRowFunc renders an adwMonoActionRow with a reactive title.
func (a *App) adwMonoActionRowFunc(cx *core.Scope, title func() string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	v := core.View{
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(52),
				Padding:        edgesXY(14, 10),
				Gap:            12,
			}
			if onPress != nil {
				st.Hover = &core.Style{Background: a.palette().HoverBG}
			}
			return st
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   14,
								FontWeight: core.FontWeightMedium,
								Color:      a.palette().Text,
							}
						},
					},
					core.Show{
						When: func() bool { return subtitle != nil && subtitle() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: subtitle,
								Selectable:  core.SelectableOn,
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   12,
										Color:      a.palette().Subtext0,
									}
								},
							}
						},
					},
				},
			},
			suffix,
		},
	}
	if onPress != nil {
		v.OnPress = func(core.PressEvent) { onPress() }
	}
	return v
}

// adwPillButton renders a GNOME HIG .pill button sized to its label.
func (a *App) adwPillButton(cx *core.Scope, label func() string, kind adwButtonKind, onPress func()) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				Height:         core.Pt(38),
				MinWidth:       core.Pt(140),
				Padding:        edgesXY(24, 0),
				CornerRadius:   999,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
			switch kind {
			case adwButtonSuggested:
				st.Background = p.Blue
				st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
				st.Active = &core.Style{Opacity: core.Alpha(0.8)}
			case adwButtonDestructive:
				st.Background = core.RGBA(0xf38ba8, 0.16)
				st.Hover = &core.Style{Background: core.RGBA(0xf38ba8, 0.24)}
			case adwButtonFlat:
				st.Background = core.Transparent
				st.Hover = &core.Style{Background: p.HoverBG}
			default:
				st.Background = p.Surface0
				st.Hover = &core.Style{Background: p.Surface1}
			}
			return st
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				StyleFunc: func() core.Style {
					p := a.palette()
					c := p.Text
					switch kind {
					case adwButtonSuggested:
						c = p.AccentFG
					case adwButtonDestructive:
						c = p.Red
					case adwButtonFlat:
						c = p.Subtext1
					}
					return core.Style{
						Color:      c,
						FontSize:   14,
						FontWeight: core.FontWeightBold,
					}
				},
			},
		},
	}
}

// adwCompactButton renders a standard inline Libadwaita button for action rows & dialog footers.
func (a *App) adwCompactButton(cx *core.Scope, label func() string, kind adwButtonKind, onPress func()) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				Height:         core.Pt(34),
				Padding:        edgesXY(16, 0),
				CornerRadius:   8,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
			switch kind {
			case adwButtonSuggested:
				st.Background = p.Blue
				st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
			case adwButtonDestructive:
				st.Background = core.RGBA(0xf38ba8, 0.16)
				st.Hover = &core.Style{Background: core.RGBA(0xf38ba8, 0.24)}
			case adwButtonFlat:
				st.Background = core.Transparent
				st.Hover = &core.Style{Background: p.HoverBG}
			default:
				st.Background = p.HoverBG
				st.Hover = &core.Style{Background: p.ActiveBG}
			}
			return st
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				StyleFunc: func() core.Style {
					p := a.palette()
					c := p.Text
					switch kind {
					case adwButtonSuggested:
						c = p.AccentFG
					case adwButtonDestructive:
						c = p.Red
					case adwButtonFlat:
						c = p.Subtext1
					}
					return core.Style{
						Color:      c,
						FontSize:   13,
						FontWeight: core.FontWeightSemibold,
					}
				},
			},
		},
	}
}

// adwCloseButton renders the unified 32x32 close button with a persistent
// neutral Surface0 background that transitions to palette red on hover/press.
func (a *App) adwCloseButton(cx *core.Scope, onPress func()) core.Node {
	hovered := core.NewSignal(cx, false)
	pressed := core.NewSignal(cx, false)
	closeLabel := func() string { return locales.CommonClose(cx) }
	return core.View{
		LabelFunc: closeLabel,
		Tooltip:   a.tooltipFunc(closeLabel),
		OnMouseEnter: func(core.MouseEvent) {
			hovered.Set(true)
		},
		OnMouseLeave: func(core.MouseEvent) {
			hovered.Set(false)
			pressed.Set(false)
		},
		OnMouseDown: func(core.MouseButtonEvent) {
			pressed.Set(true)
		},
		OnMouseUp: func(core.MouseButtonEvent) {
			pressed.Set(false)
		},
		OnPress: func(core.PressEvent) {
			hovered.Set(false)
			pressed.Set(false)
			if onPress != nil {
				onPress()
			}
		},
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := p.Surface0
			if pressed.Get() {
				bg = p.Maroon
			} else if hovered.Get() {
				bg = p.Red
			}
			return core.Style{
				Width:          core.Pt(32),
				Height:         core.Pt(32),
				CornerRadius:   8,
				Background:     bg,
				FlexShrink:     core.NoShrink,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Transition: core.Transition{
					Duration:   120 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionBackground,
				},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.X(),
				StyleFunc: func() core.Style {
					p := a.palette()
					fg := p.Text
					if hovered.Get() || pressed.Get() {
						fg = p.AccentFG
					}
					return core.Style{FontSize: 15, Color: fg}
				},
			},
		},
	}
}

// adwRowTrailingIcon centers a non-interactive trailing icon inside a 32x32
// slot so it aligns vertically with adwIconButton controls in sibling rows.
func adwRowTrailingIcon(icon core.Node) core.Node {
	return core.View{
		Style: core.Style{
			Width:          core.Pt(32),
			Height:         core.Pt(32),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{icon},
	}
}

type adwToggleOption struct {
	Label     string
	LabelFunc func() string
	Active    func() bool
	OnPress   func()
}

// adwToggleGroup renders a Libadwaita-style exclusive segmented toggle group
// (recessed EntryBG track with a raised Surface1/CardBG active segment).
func (a *App) adwToggleGroup(cx *core.Scope, options ...adwToggleOption) core.Node {
	segs := make([]core.Node, 0, len(options))
	for _, opt := range options {
		o := opt
		segs = append(segs, core.View{
			OnPress: func(core.PressEvent) {
				if o.OnPress != nil {
					o.OnPress()
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				active := o.Active != nil && o.Active()
				st := core.Style{
					FlexGrow:       1,
					FlexShrink:     core.Shrink(1),
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(30),
					Padding:        edgesXY(8, 0),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					if p.Mode == config.ThemeLatte {
						st.Background = p.CardBG
					} else {
						st.Background = p.Surface1
					}
					st.Shadows = []core.BoxShadow{{Offset: core.Point{Y: 1}, Blur: 3, Color: p.ShadowColor}}
				} else {
					st.Background = core.Transparent
					st.Hover = &core.Style{Background: p.HoverBG}
				}
				return st
			},
			Children: []core.Node{
				core.Text{
					Content:     o.Label,
					ContentFunc: o.LabelFunc,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := a.palette()
						active := o.Active != nil && o.Active()
						c := p.Subtext0
						w := core.FontWeightMedium
						if active {
							c = p.Text
							w = core.FontWeightBold
						}
						return core.Style{FontSize: 12.5, FontWeight: w, Color: c}
					},
				},
			},
		})
	}
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				Gap:          2,
				Padding:      core.All(3),
				CornerRadius: 9,
				Background:   p.EntryBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: segs,
	}
}

// adwStatusPage renders a GNOME HIG AdwStatusPage (placeholder / empty state).
func (a *App) adwStatusPage(cx *core.Scope, icon func() *core.SVG, title, description string) core.Node {
	return a.adwStatusPageFunc(cx, icon, func() string { return title }, func() string { return description })
}

// adwStatusPageFunc renders an AdwStatusPage with reactive title and description.
func (a *App) adwStatusPageFunc(cx *core.Scope, icon func() *core.SVG, title, description func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(36),
			Gap:            10,
		},
		Children: []core.Node{
			core.Icon{
				SVG: icon(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 48, Color: a.palette().Overlay0}
				},
			},
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   20,
						FontWeight: core.FontWeightBold,
						Color:      a.palette().Text,
						Margin:     core.Edges{Top: 6},
					}
				},
			},
			core.Text{
				ContentFunc: description,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: 13.5,
						Color:    a.palette().Subtext0,
					}
				},
			},
		},
	}
}

func (a *App) adwMenuPopupStyle() core.Style {
	p := a.palette()
	return core.Style{
		MinWidth:     core.Pt(184),
		Padding:      core.All(5),
		CornerRadius: 10,
		Background:   p.PopoverBG,
		BorderWidth:  1,
		BorderColor:  p.CardBorder,
		Color:        p.Text,
		Gap:          2,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
		Transition: core.Transition{
			Duration:   140 * time.Millisecond,
			Easing:     snappyCurve,
			Properties: core.TransitionOpacity | core.TransitionTransform,
		},
	}
}

// adwDropdownMenu renders a Libadwaita-styled press-triggered popover menu.
func (a *App) adwDropdownMenu(style core.Style, align core.Align, labelFunc func() string, testID string, trigger core.Node, items ...core.Node) core.Node {
	return base.Menu{
		Style:          style,
		Align:          align,
		Offset:         4,
		Margin:         8,
		LabelFunc:      labelFunc,
		TestID:         testID,
		StartingStyle:  core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: -4}},
		EndingStyle:    core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: a.adwMenuPopupStyle,
		Trigger:        trigger,
		Children:       items,
	}
}

// adwContextMenu renders a Libadwaita-styled right-click popover menu.
func (a *App) adwContextMenu(style core.Style, onOpenChange func(bool, base.Reason), trigger core.Node, items ...core.Node) core.Node {
	return base.ContextMenu{
		Style:          style,
		Offset:         4,
		Margin:         8,
		OnOpenChange:   onOpenChange,
		StartingStyle:  core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: -4}},
		EndingStyle:    core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: a.adwMenuPopupStyle,
		Trigger:        trigger,
		Children:       items,
	}
}

// adwContextMenuItem renders a Libadwaita popover menu item.
func (a *App) adwContextMenuItem(icon func() *core.SVG, text string, onSelect func()) core.Node {
	var children []core.Node
	if icon != nil {
		children = append(children, core.Icon{
			SVG: icon(),
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize: 14,
					Color:    a.palette().Subtext1,
				}
			},
		})
	}
	children = append(children, core.Text{
		Content:  text,
		MaxLines: 1,
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FontSize:   13.5,
				Color:      a.palette().Text,
			}
		},
	})
	return base.MenuItem{
		Label:    text,
		OnSelect: onSelect,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(32),
				Padding:      edgesXY(10, 4),
				Gap:          9,
				CornerRadius: 7,
				Hover:        &core.Style{Background: p.HoverBG},
				Active:       &core.Style{Background: p.ActiveBG},
			}
		},
		Children: children,
	}
}

// adwContextMenuRadioItemFunc renders a radio menu item with a reactive label.
// icon may be nil when items do not need a leading glyph.
func (a *App) adwContextMenuRadioItemFunc(icon func() *core.SVG, textFunc func() string, checked func() bool, onSelect func()) core.Node {
	var children []core.Node
	if icon != nil {
		children = append(children, core.Icon{
			SVG: icon(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 14, Color: a.palette().Subtext1}
			},
		})
	}
	children = append(children,
		core.Text{
			ContentFunc: textFunc,
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					FontSize:   13.5,
					Color:      a.palette().Text,
				}
			},
		},
		core.Icon{
			SVG: lucide.Check(),
			StyleFunc: func() core.Style {
				st := core.Style{FontSize: 14, Color: a.palette().Text, FlexShrink: core.NoShrink}
				if !checked() {
					st.Opacity = core.Alpha(0)
				}
				return st
			},
		},
	)
	return base.MenuItem{
		LabelFunc: textFunc,
		OnSelect:  onSelect,
		Checked:   checked,
		Role:      core.RoleMenuItemRadio,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(32),
				Padding:      edgesXY(10, 4),
				Gap:          9,
				CornerRadius: 7,
				Hover:        &core.Style{Background: p.HoverBG},
				Active:       &core.Style{Background: p.ActiveBG},
			}
		},
		Children: children,
	}
}

// adwContextMenuDestructiveItem renders a destructive Libadwaita popover menu item.
func (a *App) adwContextMenuDestructiveItem(icon func() *core.SVG, text string, onSelect func()) core.Node {
	return a.adwContextMenuDestructiveItemFunc(icon, func() string { return text }, onSelect)
}

// adwContextMenuDestructiveItemFunc renders a destructive popover menu item with a reactive label.
func (a *App) adwContextMenuDestructiveItemFunc(icon func() *core.SVG, textFunc func() string, onSelect func()) core.Node {
	var children []core.Node
	if icon != nil {
		children = append(children, core.Icon{
			SVG: icon(),
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize: 14,
					Color:    a.palette().Red,
				}
			},
		})
	}
	children = append(children, core.Text{
		ContentFunc: textFunc,
		MaxLines:    1,
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FontSize:   13.5,
				Color:      a.palette().Red,
			}
		},
	})
	return base.MenuItem{
		LabelFunc: textFunc,
		OnSelect:  onSelect,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(32),
				Padding:      edgesXY(10, 4),
				Gap:          9,
				CornerRadius: 7,
				Hover:        &core.Style{Background: p.HoverBG},
				Active:       &core.Style{Background: p.ActiveBG},
			}
		},
		Children: children,
	}
}

// adwContextMenuItemFunc renders a Libadwaita popover menu item with a reactive label.
func (a *App) adwContextMenuItemFunc(icon func() *core.SVG, textFunc func() string, onSelect func()) core.Node {
	var children []core.Node
	if icon != nil {
		children = append(children, core.Icon{
			SVG: icon(),
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize: 14,
					Color:    a.palette().Subtext1,
				}
			},
		})
	}
	children = append(children, core.Text{
		ContentFunc: textFunc,
		MaxLines:    1,
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FontSize:   13.5,
				Color:      a.palette().Text,
			}
		},
	})
	return base.MenuItem{
		LabelFunc: textFunc,
		OnSelect:  onSelect,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(32),
				Padding:      edgesXY(10, 4),
				Gap:          9,
				CornerRadius: 7,
				Hover:        &core.Style{Background: p.HoverBG},
				Active:       &core.Style{Background: p.ActiveBG},
			}
		},
		Children: children,
	}
}

// adwContextMenuSeparator renders a subtle 1px horizontal divider inside a context menu.
func (a *App) adwContextMenuSeparator() core.Node {
	return base.MenuSeparator{
		StyleFunc: func() core.Style {
			return core.Style{
				Height:     core.Pt(1),
				Margin:     edgesXY(8, 3),
				Background: a.palette().Hairline,
			}
		},
	}
}

// adwUserContextMenu wraps any user avatar, name, or member row with a shared right-click menu.
func (a *App) adwUserContextMenu(cx *core.Scope, style core.Style, userID func() id.UserID, roomID func() id.RoomID, trigger core.Node) core.Node {
	return a.adwContextMenu(
		style,
		nil,
		trigger,
		a.adwContextMenuItemFunc(lucide.User, func() string { return locales.UserDetails(cx) }, func() {
			if uid := userID(); uid != "" {
				rid := id.RoomID("")
				if roomID != nil {
					rid = roomID()
				}
				a.openUserDetails(cx, uid, rid)
			}
		}),
		core.Show{
			When: func() bool {
				uid := userID()
				return uid != "" && !a.isSelfUser(uid)
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.MessageCircle, func() string { return locales.UserDirectChat(cx) }, func() {
					if uid := userID(); uid != "" {
						a.startDirectChat(cx, uid)
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				return userID() != "" && a.selectedRoom.Get() != ""
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.AtSign, func() string { return locales.UserMention(cx) }, func() {
					if uid := userID(); uid != "" {
						a.mentionUser(uid)
					}
				})
			},
		},
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.UserCopyID(cx) }, func() {
			if uid := userID(); uid != "" {
				cx.SetClipboard(string(uid))
				a.showToast(locales.UserCopiedID(cx))
			}
		}),
		core.Show{
			When: func() bool {
				uid := userID()
				if uid == "" || a.isSelfUser(uid) || roomID == nil {
					return false
				}
				rid := roomID()
				if rid == "" {
					return false
				}
				caps := a.roomModerationCaps(rid)
				targetLvl := a.memberPowerLevel(rid, uid)
				return caps.CanKickUser(targetLvl) || caps.CanBanUser(targetLvl)
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuSeparator()
			},
		},
		core.Show{
			When: func() bool {
				uid := userID()
				if uid == "" || a.isSelfUser(uid) || roomID == nil {
					return false
				}
				rid := roomID()
				if rid == "" {
					return false
				}
				return a.roomModerationCaps(rid).CanKickUser(a.memberPowerLevel(rid, uid))
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.UserMinus, func() string { return locales.UserKickFromRoom(cx) }, func() {
					if uid := userID(); uid != "" && roomID != nil {
						rid := roomID()
						name := string(uid)
						if a.matrix != nil {
							if ud := a.matrix.GetUserDetails(context.Background(), uid, rid); ud != nil && ud.DisplayName != "" {
								name = ud.DisplayName
							}
						}
						a.openModerationConfirm(rid, uid, name, "kick")
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				uid := userID()
				if uid == "" || a.isSelfUser(uid) || roomID == nil {
					return false
				}
				rid := roomID()
				if rid == "" {
					return false
				}
				return a.roomModerationCaps(rid).CanBanUser(a.memberPowerLevel(rid, uid))
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuDestructiveItemFunc(lucide.Ban, func() string { return locales.UserBanFromRoom(cx) }, func() {
					if uid := userID(); uid != "" && roomID != nil {
						rid := roomID()
						name := string(uid)
						if a.matrix != nil {
							if ud := a.matrix.GetUserDetails(context.Background(), uid, rid); ud != nil && ud.DisplayName != "" {
								name = ud.DisplayName
							}
						}
						a.openModerationConfirm(rid, uid, name, "ban")
					}
				})
			},
		},
	)
}

// adwUserPillOptions configures an interactive Libadwaita user pill (avatar + name).
type adwUserPillOptions struct {
	UserID        func() id.UserID
	RoomID        func() id.RoomID
	FallbackName  func() string
	FallbackAbbr  func() string
	FallbackMXC   func() id.ContentURIString
	FallbackColor func() int
	LabelPrefix   string
	TestID        string
}

// adwUserPill renders a unified interactive user pill with a 16pt avatar and
// display name. Left-click opens User Details; right-click opens the shared
// user context menu (User Details, Direct Chat, Mention, Copy User ID).
func (a *App) adwUserPill(cx *core.Scope, opts adwUserPillOptions) core.Node {
	userIDFn := opts.UserID
	if userIDFn == nil {
		userIDFn = func() id.UserID { return "" }
	}
	roomIDFn := opts.RoomID
	if roomIDFn == nil {
		roomIDFn = func() id.RoomID {
			if a.selectedRoom != nil {
				return a.selectedRoom.Get()
			}
			return ""
		}
	}

	resolveUser := func() (uid id.UserID, name, abbr string, mxc id.ContentURIString, colorIdx int) {
		if a.rev != nil {
			_ = a.rev.Get()
		}
		uid = userIDFn()
		rid := roomIDFn()
		if opts.FallbackName != nil {
			name = opts.FallbackName()
		}
		if opts.FallbackAbbr != nil {
			abbr = opts.FallbackAbbr()
		}
		if opts.FallbackMXC != nil {
			mxc = opts.FallbackMXC()
		}
		if opts.FallbackColor != nil {
			colorIdx = opts.FallbackColor()
		} else {
			colorIdx = state.ColorIndexFor(string(uid))
		}

		if a.store != nil && uid != "" {
			a.store.WithRLock(func(st *state.Store) {
				if rid != "" {
					for _, m := range st.Members[rid] {
						if m.UserID == uid {
							if m.DisplayName != "" {
								name = m.DisplayName
							}
							if m.AvatarMXC != "" {
								mxc = m.AvatarMXC
							}
							colorIdx = m.ColorIndex
							if m.Abbr != "" {
								abbr = m.Abbr
							}
							return
						}
					}
					tl := st.Timelines[rid]
					for i := len(tl) - 1; i >= 0; i-- {
						if msg := tl[i]; msg != nil && msg.Sender == uid {
							if msg.SenderName != "" {
								name = msg.SenderName
							}
							if msg.SenderAvatarMXC != "" {
								mxc = msg.SenderAvatarMXC
							}
							colorIdx = msg.SenderColorIdx
							if msg.SenderAbbr != "" {
								abbr = msg.SenderAbbr
							}
							return
						}
					}
				}
				if st.Account.UserID == uid {
					if (name == "" || name == string(uid)) && st.Account.DisplayName != "" {
						name = st.Account.DisplayName
					}
					if mxc == "" && st.Account.AvatarMXC != "" {
						mxc = st.Account.AvatarMXC
					}
				}
				if name == "" || name == string(uid) || mxc == "" {
					for _, members := range st.Members {
						for _, m := range members {
							if m.UserID == uid {
								if (name == "" || name == string(uid)) && m.DisplayName != "" {
									name = m.DisplayName
								}
								if mxc == "" && m.AvatarMXC != "" {
									mxc = m.AvatarMXC
								}
								if abbr == "" && m.Abbr != "" {
									abbr = m.Abbr
								}
								return
							}
						}
					}
				}
			})
		}

		if name == "" {
			name = string(uid)
		}
		if abbr == "" {
			abbr = state.AbbrFor(name)
		}
		return uid, name, abbr, mxc, colorIdx
	}

	const (
		userPillMaxWidth     = core.Points(160)
		userPillTextMaxWidth = core.Points(130)
	)

	pill := core.View{
		TestID: opts.TestID,
		LabelFunc: func() string {
			_, name, _, _, _ := resolveUser()
			if opts.LabelPrefix != "" {
				return opts.LabelPrefix + name
			}
			return name
		},
		Tooltip: a.tooltipFunc(func() string {
			uid, name, _, _, _ := resolveUser()
			if name != "" && uid != "" && name != string(uid) {
				return name + "\n" + string(uid)
			}
			return string(uid)
		}),
		Role: core.RoleButton,
		OnPress: func(core.PressEvent) {
			if uid := userIDFn(); uid != "" {
				a.openUserDetails(cx, uid, roomIDFn())
			}
		},
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				MaxWidth:     core.Pt(userPillMaxWidth),
				Padding:      core.Edges{Left: 3, Top: 1, Right: 7, Bottom: 1},
				CornerRadius: 999,
				Overflow:     core.Hidden,
				Background:   p.Surface0,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Surface1},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { _, _, _, mxc, _ := resolveUser(); return mxc },
						func() string { _, _, abbr, _, _ := resolveUser(); return abbr },
						func() int { _, _, _, _, idx := resolveUser(); return idx },
						16,
						999,
						8,
					),
				},
			},
			core.Text{
				ContentFunc: func() string {
					_, name, _, _, _ := resolveUser()
					return name
				},
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						MaxWidth:   core.Pt(userPillTextMaxWidth),
						FontSize:   13,
						FontWeight: core.FontWeightSemibold,
						Color:      a.palette().Text,
					}
				},
			},
		},
	}
	return a.adwUserContextMenu(
		cx,
		core.Style{MaxWidth: core.Pt(userPillMaxWidth), FlexShrink: core.NoShrink},
		userIDFn,
		roomIDFn,
		pill,
	)
}

// adwRoomPillOptions configures an interactive Libadwaita room or space pill.
type adwRoomPillOptions struct {
	Target        func() string // Matrix room/space alias (#alias:server) or room ID (!id:server)
	FallbackLabel func() string
	LabelPrefix   string
	TestID        string
}

type resolvedRoomPill struct {
	joined   bool
	roomID   id.RoomID
	alias    id.RoomAlias
	isSpace  bool
	name     string
	abbr     string
	mxc      id.ContentURIString
	colorIdx int
	target   string
}

// adwRoomPill renders a unified interactive room or space pill matching
// adwUserPill (16pt avatar or neutral # badge + truncated name, 160pt max).
// Left-click opens a joined room/space or opens Join Room pre-filled for an
// unjoined target; right-click opens the room/space context menu.
func (a *App) adwRoomPill(cx *core.Scope, opts adwRoomPillOptions) core.Node {
	targetFn := opts.Target
	if targetFn == nil {
		targetFn = func() string { return "" }
	}

	resolveRoom := func() resolvedRoomPill {
		if a.rev != nil {
			_ = a.rev.Get()
		}
		target := strings.TrimSpace(targetFn())
		res := resolvedRoomPill{
			target:   target,
			colorIdx: state.ColorIndexFor(target),
		}
		if opts.FallbackLabel != nil {
			res.name = strings.TrimSpace(opts.FallbackLabel())
		}
		if strings.HasPrefix(target, "#") {
			res.alias = id.RoomAlias(target)
		} else if strings.HasPrefix(target, "!") {
			res.roomID = id.RoomID(target)
		}

		if a.store != nil && target != "" {
			a.store.WithRLock(func(st *state.Store) {
				if r, ok := st.Rooms[id.RoomID(target)]; ok && r != nil {
					res.joined = true
					res.roomID = r.ID
					res.alias = r.CanonicalAlias
					res.isSpace = r.IsSpace
					res.name = r.Name
					res.abbr = r.Abbr
					res.mxc = r.AvatarMXC
					res.colorIdx = r.ColorIndex
					return
				}
				for _, r := range st.Rooms {
					if r != nil && r.CanonicalAlias != "" && strings.EqualFold(string(r.CanonicalAlias), target) {
						res.joined = true
						res.roomID = r.ID
						res.alias = r.CanonicalAlias
						res.isSpace = r.IsSpace
						res.name = r.Name
						res.abbr = r.Abbr
						res.mxc = r.AvatarMXC
						res.colorIdx = r.ColorIndex
						return
					}
				}
			})
		}

		if res.name == "" {
			res.name = target
		}
		if res.abbr == "" {
			res.abbr = state.AbbrFor(res.name)
		}
		return res
	}

	openTarget := func() {
		r := resolveRoom()
		if a.detailsRoom != nil && a.detailsRoom.Get() != "" {
			a.detailsRoom.Set("")
		}
		if r.joined && r.roomID != "" {
			if r.isSpace {
				a.selectSpace(r.roomID)
				return
			}
			a.selectRoom(r.roomID)
			return
		}
		if r.target != "" {
			a.openJoinRoom(r.target)
		}
	}

	const (
		roomPillMaxWidth     = core.Points(160)
		roomPillTextMaxWidth = core.Points(130)
	)

	pill := core.View{
		TestID: opts.TestID,
		LabelFunc: func() string {
			r := resolveRoom()
			if opts.LabelPrefix != "" {
				return opts.LabelPrefix + r.name
			}
			if r.isSpace {
				return locales.SpaceLabel(cx, r.name)
			}
			return locales.RoomLabel(cx, r.name)
		},
		Tooltip: a.tooltipFunc(func() string {
			r := resolveRoom()
			if r.joined {
				idLine := string(r.alias)
				if idLine == "" {
					idLine = string(r.roomID)
				}
				title := r.name
				if r.isSpace {
					title = locales.SpaceNameWithKind(cx, r.name)
				}
				if idLine != "" && idLine != r.name {
					return title + "\n" + idLine
				}
				return title
			}
			if r.target != "" {
				return locales.RoomClickToJoin(cx, r.target)
			}
			return r.name
		}),
		Role:    core.RoleButton,
		OnPress: func(core.PressEvent) { openTarget() },
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				MaxWidth:     core.Pt(roomPillMaxWidth),
				Padding:      core.Edges{Left: 3, Top: 1, Right: 7, Bottom: 1},
				CornerRadius: 999,
				Overflow:     core.Hidden,
				Background:   p.Surface0,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Surface1},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return resolveRoom().joined },
						Then: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return resolveRoom().isSpace },
								Then: func(cx *core.Scope) core.Node {
									return a.adwAvatar(
										cx,
										func() id.ContentURIString { return resolveRoom().mxc },
										func() string { return resolveRoom().abbr },
										func() int { return resolveRoom().colorIdx },
										16,
										4,
										8,
									)
								},
								Else: func(cx *core.Scope) core.Node {
									return a.adwAvatar(
										cx,
										func() id.ContentURIString { return resolveRoom().mxc },
										func() string { return resolveRoom().abbr },
										func() int { return resolveRoom().colorIdx },
										16,
										999,
										8,
									)
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(16),
										Height:         core.Pt(16),
										CornerRadius:   999,
										Background:     a.palette().Surface1,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Hash(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 10, Color: a.palette().Subtext1}
										},
									},
								},
							}
						},
					},
				},
			},
			core.Text{
				ContentFunc: func() string { return resolveRoom().name },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						MaxWidth:   core.Pt(roomPillTextMaxWidth),
						FontSize:   13,
						FontWeight: core.FontWeightSemibold,
						Color:      a.palette().Text,
					}
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{MaxWidth: core.Pt(roomPillMaxWidth), FlexShrink: core.NoShrink},
		nil,
		pill,
		core.Show{
			When: func() bool { return resolveRoom().joined },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuItemFunc(
						lucide.ArrowUpRight,
						func() string {
							if resolveRoom().isSpace {
								return locales.SpaceOpen(cx)
							}
							return locales.RoomOpen(cx)
						},
						openTarget,
					),
					a.adwContextMenuItemFunc(
						lucide.Info,
						func() string {
							if resolveRoom().isSpace {
								return locales.SpaceDetails(cx)
							}
							return locales.RoomDetails(cx)
						},
						func() {
							if r := resolveRoom(); r.roomID != "" {
								a.openDetails(cx, r.roomID)
							}
						},
					),
					core.Show{
						When: func() bool { return !resolveRoom().isSpace },
						Then: func(cx *core.Scope) core.Node {
							return a.adwRoomFavoriteMenuItem(cx, func() id.RoomID { return resolveRoom().roomID })
						},
					},
					a.adwContextMenuSeparator(),
					core.Show{
						When: func() bool { return resolveRoom().alias != "" },
						Then: func(menuCx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.RoomCopyAddress(menuCx) }, func() {
								if r := resolveRoom(); r.alias != "" {
									menuCx.SetClipboard(string(r.alias))
									a.showToast(locales.RoomCopiedAddress(menuCx))
								}
							})
						},
					},
					a.adwContextMenuItemFunc(
						lucide.Copy,
						func() string {
							if resolveRoom().isSpace {
								return locales.SpaceCopyID(cx)
							}
							return locales.RoomCopyID(cx)
						},
						func() {
							if r := resolveRoom(); r.roomID != "" {
								cx.SetClipboard(string(r.roomID))
								if r.isSpace {
									a.showToast(locales.SpaceCopiedID(cx))
								} else {
									a.showToast(locales.RoomCopiedID(cx))
								}
							}
						},
					),
					core.Show{
						When: func() bool { return !resolveRoom().isSpace },
						Then: func(menuCx *core.Scope) core.Node {
							return core.Group{
								a.adwContextMenuSeparator(),
								a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.RoomLeave(menuCx) }, func() {
									if r := resolveRoom(); r.roomID != "" {
										a.leaveRoomTarget.Set(r.roomID)
									}
								}),
							}
						},
					},
				}
			},
			Else: func(menuCx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.RoomJoin(menuCx) }, openTarget),
					a.adwContextMenuSeparator(),
					a.adwContextMenuItemFunc(
						lucide.Copy,
						func() string {
							if strings.HasPrefix(resolveRoom().target, "#") {
								return locales.RoomCopyAddress(menuCx)
							}
							return locales.RoomCopyID(menuCx)
						},
						func() {
							if r := resolveRoom(); r.target != "" {
								menuCx.SetClipboard(r.target)
								if strings.HasPrefix(r.target, "#") {
									a.showToast(locales.RoomCopiedAddress(menuCx))
								} else {
									a.showToast(locales.RoomCopiedID(menuCx))
								}
							}
						},
					),
				}
			},
		},
	)
}

// inlineError reserves a fixed-height slot so appearing errors never shift the layout.
func (a *App) inlineError(errMsg *core.Signal[string]) core.Node {
	return core.View{
		Style: core.Style{
			MinHeight:      core.Pt(20),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return errMsg.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: errMsg.Get,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:  12.5,
								Color:     a.palette().Red,
								TextAlign: core.TextAlignCenter,
							}
						},
					}
				},
			},
		},
	}
}

type adwAvatarStackItem struct {
	Key        string
	AvatarMXC  id.ContentURIString
	Abbr       string
	ColorIndex int
}

// adwAvatarStack renders overlapping circular mini-avatars with an optional
// "+N" overflow pill badge, matching the read-receipt stack style.
func (a *App) adwAvatarStack(
	cx *core.Scope,
	items []adwAvatarStackItem,
	totalCount int,
	maxShown int,
	ringColor func() core.Color,
) core.Node {
	if maxShown <= 0 {
		maxShown = 3
	}
	shown := items
	if len(shown) > maxShown {
		shown = shown[:maxShown]
	}
	overflow := totalCount - len(shown)
	if len(items)-len(shown) > overflow {
		overflow = len(items) - len(shown)
	}

	children := make([]core.Node, 0, len(shown)+1)
	for i, it := range shown {
		item := it
		idx := i
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				marginLeft := core.Points(0)
				if idx > 0 {
					marginLeft = -4
				}
				rc := a.palette().CardBG
				if ringColor != nil {
					rc = ringColor()
				}
				return core.Style{
					Width:        core.Pt(19),
					Height:       core.Pt(19),
					CornerRadius: 999,
					BorderWidth:  1.5,
					BorderColor:  rc,
					Margin:       core.Edges{Left: marginLeft},
					Overflow:     core.Hidden,
				}
			},
			Children: []core.Node{
				a.adwAvatar(
					cx,
					func() id.ContentURIString { return item.AvatarMXC },
					func() string { return item.Abbr },
					func() int { return item.ColorIndex },
					16, 999, 9,
				),
			},
		})
	}
	if overflow > 0 {
		overflowText := fmt.Sprintf("+%d", overflow)
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Height:         core.Pt(19),
					Padding:        edgesXY(6, 0),
					Margin:         core.Edges{Left: 4},
					CornerRadius:   999,
					Background:     p.Surface0,
					BorderWidth:    1,
					BorderColor:    p.CardBorder,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: overflowText,
					StyleFunc: func() core.Style {
						return core.Style{
							Color:      a.palette().Subtext0,
							FontSize:   10.5,
							FontWeight: core.FontWeightSemibold,
						}
					},
				},
			},
		})
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			FlexShrink: core.NoShrink,
		},
		Children: children,
	}
}
