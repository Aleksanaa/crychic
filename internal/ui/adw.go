// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// snappyCurve is a fast-out exponential cubic Bézier (snappy launch, crisp settle).
var snappyCurve = core.Curve{X1: 0.16, Y1: 1, X2: 0.3, Y2: 1}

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
	var children []core.Node
	if title != "" {
		children = append(children, core.Text{
			Content: title,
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
	if description != "" {
		children = append(children, core.Text{
			Content: description,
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
	revealed := core.NewSignal(cx, false)

	return core.View{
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
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						Content: title,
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
							Value:       sig.Get,
							Placeholder: placeholder,
							Masked:      masked,
							OnChange:    func(s string) { sig.Set(s) },
							OnSubmit:    func(string) { onSubmit() },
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
			core.Show{
				When: func() bool { return password },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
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
					}
				},
			},
		},
	}
}

// adwActionRow renders a GNOME HIG AdwActionRow inside a boxed list.
func (a *App) adwActionRow(cx *core.Scope, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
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
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						Content: title,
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

// adwStatusPage renders a GNOME HIG AdwStatusPage (placeholder / empty state).
func (a *App) adwStatusPage(cx *core.Scope, icon func() *core.SVG, title, description string) core.Node {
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
				Content: title,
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
				Content: description,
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

// adwContextMenu renders a Libadwaita-styled right-click popover menu.
func (a *App) adwContextMenu(style core.Style, onOpenChange func(bool, base.Reason), trigger core.Node, items ...core.Node) core.Node {
	return base.ContextMenu{
		Style:         style,
		Offset:        4,
		Margin:        8,
		OnOpenChange:  onOpenChange,
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: -4}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: func() core.Style {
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
		},
		Trigger:  trigger,
		Children: items,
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

// adwContextMenuDestructiveItem renders a destructive Libadwaita popover menu item.
func (a *App) adwContextMenuDestructiveItem(icon func() *core.SVG, text string, onSelect func()) core.Node {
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
		Content:  text,
		MaxLines: 1,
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
		a.adwContextMenuItem(lucide.User, "User Details", func() {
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
				return a.adwContextMenuItem(lucide.MessageCircle, "Direct Chat", func() {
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
				return a.adwContextMenuItem(lucide.AtSign, "Mention", func() {
					if uid := userID(); uid != "" {
						a.mentionUser(uid)
					}
				})
			},
		},
		a.adwContextMenuSeparator(),
		a.adwContextMenuItem(lucide.Copy, "Copy User ID", func() {
			if uid := userID(); uid != "" {
				cx.SetClipboard(string(uid))
				a.showToast("Copied user ID")
			}
		}),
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
