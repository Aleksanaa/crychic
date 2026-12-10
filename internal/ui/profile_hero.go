// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// adwMatrixIDHandle renders a Matrix ID or alias as "@user : [server]" with the
// server as a neutral badge. Pressing it copies the full value.
func (a *App) adwMatrixIDHandle(cx *core.Scope, uid string, copyLabel, copiedLabel func() string) core.Node {
	localpart, server := uid, ""
	if idx := strings.IndexByte(uid, ':'); idx > 0 {
		localpart = uid[:idx]
		server = uid[idx+1:]
	}
	nodes := []core.Node{
		core.Text{
			Content:  localpart,
			MaxLines: 1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 12, FontWeight: core.FontWeightMedium, Color: a.palette().Subtext1}
			},
		},
	}
	if server != "" {
		nodes = append(nodes,
			core.Text{
				Content: ":",
				StyleFunc: func() core.Style {
					return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: a.palette().Overlay1, FlexShrink: core.NoShrink}
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Padding:      edgesXY(6, 1),
						CornerRadius: 5,
						Background:   a.palette().HoverBG,
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(0),
					}
				},
				Children: []core.Node{
					core.Text{
						Content:  server,
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: a.palette().Subtext0}
						},
					},
				},
			},
		)
	}
	return core.View{
		LabelFunc: func() string { return uid },
		Tooltip:   a.tooltipFunc(copyLabel),
		OnPress: func(core.PressEvent) {
			if uid != "" {
				cx.SetClipboard(uid)
				a.showToast(copiedLabel())
			}
		},
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)},
		Children: nodes,
	}
}

// adwProfileStatusLine renders "● label · status · trailing…" under a profile
// name: a colored dot with a short state label (connection or presence), the
// user's custom status message, then optional trailing facts (already
// separated, e.g. a member avatar stack and "Encrypted"). Any part may be
// empty; the line disappears when all are.
func (a *App) adwProfileStatusLine(label func() string, dot func(Palette) core.Color, status func() string, trailing ...core.Node) core.Node {
	hasLabel := func() bool { return label() != "" }
	hasStatus := func() bool { return strings.TrimSpace(status()) != "" }
	children := []core.Node{
		core.Show{
			When: hasLabel,
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pt(7),
								Height:       core.Pt(7),
								CornerRadius: 4,
								Background:   dot(a.palette()),
								FlexShrink:   core.NoShrink,
							}
						},
					},
					core.Text{
						ContentFunc: label,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: a.palette().Subtext0, FlexShrink: core.NoShrink}
						},
					},
				}
			},
		},
		core.Show{
			When: func() bool { return hasLabel() && hasStatus() },
			Then: func(cx *core.Scope) core.Node { return a.adwMetaSeparator() },
		},
		core.Show{
			When: hasStatus,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Tooltip: a.tooltipFunc(status),
					Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return strings.TrimSpace(status()) },
							MaxLines:    1,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: a.palette().Subtext1}
							},
						},
					},
				}
			},
		},
	}
	if len(trailing) > 0 {
		children = append(children, core.Show{
			When: func() bool { return hasLabel() || hasStatus() },
			Then: func(cx *core.Scope) core.Node { return a.adwMetaSeparator() },
		})
		children = append(children, trailing...)
	}
	return core.Show{
		When: func() bool { return len(trailing) > 0 || hasLabel() || hasStatus() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
				Children: children,
			}
		},
	}
}

// presenceLabel names a user's Matrix presence, or "" when it is unknown.
func presenceLabel(cx *core.Scope, p state.PresenceState) string {
	switch p {
	case state.PresenceOnline:
		return locales.DetailsPresenceOnline(cx)
	case state.PresenceUnavailable:
		return locales.DetailsPresenceIdle(cx)
	case state.PresenceOffline:
		return locales.DetailsPresenceOffline(cx)
	default:
		return ""
	}
}

// presenceColor is the indicator color for a user's Matrix presence.
func presenceColor(p Palette, s state.PresenceState) core.Color {
	switch s {
	case state.PresenceOnline:
		return p.Green
	case state.PresenceUnavailable:
		return p.Yellow
	default:
		return p.Subtext0
	}
}

// userPresenceLabel and userPresenceDot bind presence helpers to uid.
func (a *App) userPresenceLabel(cx *core.Scope, uid id.UserID) func() string {
	return func() string { return presenceLabel(cx, a.userPresence(uid)) }
}

func (a *App) userPresenceDot(uid id.UserID) func(Palette) core.Color {
	return func(p Palette) core.Color { return presenceColor(p, a.userPresence(uid)) }
}

// adwMetaSeparator is the "·" between items on a profile header meta line.
func (a *App) adwMetaSeparator() core.Node {
	return core.Text{
		Content: "·",
		StyleFunc: func() core.Style {
			return core.Style{FontSize: 12, Color: a.palette().Overlay1, FlexShrink: core.NoShrink}
		},
	}
}

// adwMetaText is a short muted fact on a profile header meta line.
func (a *App) adwMetaText(text string) core.Node {
	return core.Text{
		Content:  text,
		MaxLines: 1,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: 12, Color: a.palette().Subtext0, FlexShrink: core.NoShrink}
		},
	}
}

// adwProfileHero lays out a profile header shared by the Settings profile,
// user details, and room/space details: a 60pt avatar next to a column of
// name and meta lines. progress (0..1, may be nil) is the dialog's scroll
// progress, which fades and shrinks the header as it scrolls away;
// trailingInset reserves room for a dialog close button.
func (a *App) adwProfileHero(avatar core.Node, meta []core.Node, trailingInset core.Points, progress func() float32) core.Node {
	prog := func() float32 {
		if progress == nil {
			return 0
		}
		return progress()
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        16,
			Padding:    core.Edges{Right: trailingInset},
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					p := prog()
					return core.Style{
						FlexShrink: core.NoShrink,
						Opacity:    core.Alpha(clamp01(1 - p*1.4)),
						Transform:  core.Transform{Scale: 1 - 0.22*p},
					}
				},
				Children: []core.Node{avatar},
			},
			core.View{
				StyleFunc: func() core.Style {
					p := prog()
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FlexBasis:  core.Pt(0),
						MinWidth:   core.Pt(0),
						Gap:        4,
						Opacity:    core.Alpha(clamp01(1 - p*1.4)),
						Transform:  core.Transform{TranslateY: core.Points(-4 * p)},
					}
				},
				Children: meta,
			},
		},
	}
}

// adwProfileName is the selectable display name at the top of a profile
// header.
func (a *App) adwProfileName(name func() string) core.Node {
	return core.Text{
		ContentFunc: name,
		Selectable:  core.SelectableOn,
		MaxLines:    2,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: 17, FontWeight: core.FontWeightBold, Color: a.palette().Text}
		},
	}
}
