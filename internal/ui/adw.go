// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

// snappyCurve is a fast-out exponential cubic Bézier (snappy launch, crisp settle).
var snappyCurve = core.Curve{X1: 0.16, Y1: 1, X2: 0.3, Y2: 1}

// adwTitledToggleRow renders a boxed-list row with a title above a
// full-width toggle group. Use it when titles or option labels are long.
func (a *App) adwTitledToggleRow(cx *core.Scope, title func() string, opts []adwToggleOption) core.Node {
	return core.View{
		LabelFunc: title,
		Style:     core.Style{Padding: edgesXY(14, 12), Gap: 8},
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

// adwInlineToggleRow renders a boxed-list row with a title and an inline
// toggle group at its end. Use it only for groups whose rows all fit on one
// line at the usual container width, so sibling rows share one layout; on
// narrower containers the toggle group wraps under the title.
func (a *App) adwInlineToggleRow(cx *core.Scope, title func() string, opts []adwToggleOption) core.Node {
	return core.View{
		LabelFunc: title,
		Style: core.Style{
			Direction:      core.Row,
			Wrap:           core.Wrap,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(52),
			Padding:        edgesXY(14, 10),
			ColumnGap:      12,
			RowGap:         8,
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
				},
			},
			a.adwInlineToggleGroup(cx, title, opts...),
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
				st.Background = p.Red.Faded(0.16)
				st.Hover = &core.Style{Background: p.Red.Faded(0.24)}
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
				st.Background = p.Red.Faded(0.16)
				st.Hover = &core.Style{Background: p.Red.Faded(0.24)}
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

func (a *App) adwExternalLinkIcon() core.Node {
	return adwRowTrailingIcon(core.Icon{
		SVG: lucide.ExternalLink(),
		StyleFunc: func() core.Style {
			return core.Style{FontSize: 15, Color: a.palette().Subtext1}
		},
	})
}

type adwToggleOption struct {
	Label     string
	LabelFunc func() string
	Active    func() bool
	OnPress   func()
}

// adwToggleGroup renders a Libadwaita-style exclusive segmented toggle group
// (borderless translucent ActiveBG track with a raised toggleSelectedBG segment) whose
// segments share the full available width.
func (a *App) adwToggleGroup(cx *core.Scope, options ...adwToggleOption) core.Node {
	return a.adwToggleGroupNode(nil, false, options)
}

// adwInlineToggleGroup renders a compact, content-sized toggle group for use
// inside a row (the inline AdwToggleGroup appearance), e.g. a variant picker
// in an AdwActionRow suffix.
func (a *App) adwInlineToggleGroup(cx *core.Scope, label func() string, options ...adwToggleOption) core.Node {
	return a.adwToggleGroupNode(label, true, options)
}

func (a *App) adwToggleGroupNode(label func() string, inline bool, options []adwToggleOption) core.Node {
	// Track inset and radii stay concentric: segment radius = track radius - inset.
	segHeight, segPadX, radius := core.Pt(30), core.Points(8), core.Points(6)
	trackPad, trackRadius := core.Points(3), core.Points(9)
	if inline {
		segHeight, segPadX = core.Pt(28), 12
	}
	segs := make([]core.Node, 0, len(options))
	for _, opt := range options {
		o := opt
		segs = append(segs, core.View{
			Role:    core.RoleRadio,
			Checked: o.Active,
			OnPress: func(core.PressEvent) {
				if o.OnPress != nil {
					o.OnPress()
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				active := o.Active != nil && o.Active()
				st := core.Style{
					Height:         segHeight,
					Padding:        edgesXY(segPadX, 0),
					CornerRadius:   radius,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
				}
				if inline {
					st.FlexShrink = core.NoShrink
					st.MinWidth = core.Pt(48)
				} else {
					st.FlexGrow = 1
					st.FlexShrink = core.Shrink(1)
					st.FlexBasis = core.Pt(0)
				}
				if active {
					st.Background = toggleSelectedBG(p)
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
						if inline {
							// Content-sized segments must not change width
							// with the selection, so both states share a weight.
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: c}
						}
						return core.Style{FontSize: 12.5, FontWeight: w, Color: c}
					},
				},
			},
		})
	}
	return core.View{
		Role:      core.RoleRadioGroup,
		LabelFunc: label,
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				Direction:    core.Row,
				Gap:          2,
				Padding:      core.All(trackPad),
				CornerRadius: trackRadius,
				Background:   p.ActiveBG,
			}
			if inline {
				st.FlexShrink = core.NoShrink
			}
			return st
		},
		Children: segs,
	}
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
func (a *App) adwContextMenu(style core.Style, onOpenChange func(bool, base.Reason), trigger core.Node, items ...core.Node) base.ContextMenu {
	var trackedOpen bool
	return base.ContextMenu{
		Style:  style,
		Offset: 4,
		Margin: 8,
		OnOpenChange: func(open bool, r base.Reason) {
			if open != trackedOpen {
				trackedOpen = open
				a.noteContextMenuOpenChange(open, r)
			}
			if onOpenChange != nil {
				onOpenChange(open, r)
			}
		},
		StartingStyle:  core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: -4}},
		EndingStyle:    core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: a.adwMenuPopupStyle,
		Trigger:        trigger,
		Children:       items,
	}
}

// adwContextMenuRadioItemFunc renders a radio menu item with a reactive label.
// icon may be nil when items do not need a leading glyph.
func (a *App) adwContextMenuRadioItemFunc(icon func() *core.SVG, textFunc func() string, checked func() bool, onSelect func()) core.Node {
	return a.adwContextMenuCheckedItemFunc(core.RoleMenuItemRadio, icon, textFunc, checked, onSelect)
}

// adwContextMenuCheckItemFunc renders a checkbox menu item with a reactive label.
func (a *App) adwContextMenuCheckItemFunc(textFunc func() string, checked func() bool, onSelect func()) core.Node {
	return a.adwContextMenuCheckedItemFunc(core.RoleMenuItemCheckbox, nil, textFunc, checked, onSelect)
}

func (a *App) adwContextMenuCheckedItemFunc(role core.Role, icon func() *core.SVG, textFunc func() string, checked func() bool, onSelect func()) core.Node {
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
		Role:      role,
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

// adwContextMenuHeading names the group of menu items below it.
func (a *App) adwContextMenuHeading(textFunc func() string) core.Node {
	return core.Text{
		ContentFunc: textFunc,
		MaxLines:    1,
		Role:        core.RoleHeader,
		StyleFunc: func() core.Style {
			return core.Style{
				FontSize:   12,
				FontWeight: core.FontWeightBold,
				Color:      a.palette().Subtext1,
				Padding:    edgesXY(10, 4),
			}
		},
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

const (
	adwSwitchWidth  core.Points = 46
	adwSwitchHeight core.Points = 26
	adwSwitchPad    core.Points = 3
	adwSwitchKnob   core.Points = adwSwitchHeight - 2*adwSwitchPad
	adwSwitchTravel core.Points = adwSwitchWidth - 2*adwSwitchPad - adwSwitchKnob
)

var adwSwitchTiming = core.TimingConfig{
	Duration: 200 * time.Millisecond,
	Easing:   core.Easing{Kind: core.EasingCubic, Mode: core.EaseModeInOut},
}

// adwSwitch renders a Libadwaita-style pill toggle switch with a circular
// shadowed knob and Catppuccin palette track colors.
func (a *App) adwSwitch(cx *core.Scope, label func() string, checked, disabled func() bool, onChange func(bool)) core.Node {
	start := 0.0
	shown := checked != nil && core.Untracked(cx, checked)
	if shown {
		start = 1
	}
	t := core.NewAnimatedValue(cx, start)
	x := core.Interpolate(t, core.Interpolation{
		Input:  []float64{0, 1},
		Output: []float64{0, float64(adwSwitchTravel)},
	})
	env := cx.Env()
	value := core.NewMemo(cx, func() bool {
		return checked != nil && checked()
	})
	cx.Effect(func() {
		next := value.Get()
		if next == shown {
			return
		}
		shown = next
		to := 0.0
		if next {
			to = 1
		}
		if env.ReduceMotion() {
			t.Set(to)
		} else {
			cx.StartAnimation(core.Timing(t, to, adwSwitchTiming), nil)
		}
	})

	return base.Switch{
		LabelFunc: label,
		Checked:   checked,
		Disabled:  disabled,
		OnChange:  onChange,
		HitSlop:   core.All(6),
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				FlexShrink:   core.NoShrink,
				CornerRadius: adwSwitchHeight / 2,
				FocusVisible: &core.Style{OutlineWidth: 2, OutlineColor: p.FocusRing, OutlineOffset: 2},
			}
			if disabled != nil && disabled() {
				st.Opacity = core.Alpha(0.5)
			} else {
				st.Hover = &core.Style{Opacity: core.Alpha(0.92)}
				st.Active = &core.Style{Opacity: core.Alpha(0.85)}
			}
			return st
		},
		TrackStyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:        core.Pt(adwSwitchWidth),
				Height:       core.Pt(adwSwitchHeight),
				CornerRadius: adwSwitchHeight / 2,
				Padding:      core.All(adwSwitchPad),
				Background:   p.Surface1,
				Animated: &core.AnimatedStyle{
					Background: core.Interpolate(t, core.Interpolation{
						Input:  []float64{0, 1},
						Colors: []core.Color{p.Surface1, p.Blue},
					}),
				},
			}
		},
		ThumbStyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:        core.Pt(adwSwitchKnob),
				Height:       core.Pt(adwSwitchKnob),
				CornerRadius: adwSwitchKnob / 2,
				Background:   core.RGB(0xffffff),
				Shadows: []core.BoxShadow{
					{Offset: core.Point{X: 0, Y: 1}, Blur: 3, Color: p.ShadowColor},
				},
				Animated: &core.AnimatedStyle{
					TranslateX: x,
				},
			}
		},
	}
}

// adwSwitchRowFunc renders a GNOME HIG AdwSwitchRow inside a boxed list.
func (a *App) adwSwitchRowFunc(cx *core.Scope, title, subtitle func() string, checked, disabled func() bool, onChange func(bool)) core.Node {
	return a.adwActionRowFunc(cx, title, subtitle, a.adwSwitch(cx, title, checked, disabled, onChange), nil)
}

// adwRoleShieldBadge renders a compact monochrome shield icon for room admins
// (>= 100) and moderators (50–99), differentiated via its localized tooltip.
func (a *App) adwRoleShieldBadge(cx *core.Scope, levelFn func() int) core.Node {
	roleLabel := func() string {
		return formatPowerLevelRole(locales.For(cx), levelFn())
	}
	return core.Show{
		When: func() bool { return levelFn() >= 50 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				LabelFunc: roleLabel,
				Tooltip:   a.tooltipFunc(roleLabel),
				Style: core.Style{
					AlignSelf:      core.AlignCenter,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.NoShrink,
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Shield(),
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   12,
								Color:      a.palette().Subtext0,
								FlexShrink: core.NoShrink,
							}
						},
					},
				},
			}
		},
	}
}

// withTestID tags a button built as a core.View for UI tests.
func withTestID(n core.Node, testID string) core.Node {
	if v, ok := n.(core.View); ok {
		v.TestID = testID
		return v
	}
	return n
}

// adwEntrySaveSuffix is the trailing save button of an entry row. It shows a
// spinner while saving and appears only when the entry has unsaved changes.
func (a *App) adwEntrySaveSuffix(testID string, hasChanges, saving func() bool, onSave func()) core.Node {
	return core.View{
		Style: core.Style{
			Width:          core.Pt(32),
			Height:         core.Pt(32),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{
			core.Show{
				When: saving,
				Then: func(cx *core.Scope) core.Node {
					return nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: hasChanges,
						Then: func(cx *core.Scope) core.Node {
							return withTestID(a.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.DetailsSaveChanges(cx) }, nil, onSave), testID)
						},
					}
				},
			},
		},
	}
}
