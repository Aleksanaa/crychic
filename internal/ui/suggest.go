// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// composerSuggestItem represents a single entry in the reusable composer
// autocomplete popup (used for slash commands and @user mentions).
type composerSuggestItem struct {
	ID          string
	Label       string
	Usage       string
	Description string
	Insert      string
	Icon        func() *core.SVG
	// Optional avatar fields for user/room/space rows.
	AvatarAbbr  string
	AvatarMXC   id.ContentURIString
	AvatarColor int
	HasAvatar   bool
	IsSpace     bool
}

// slashSuggestItems lists the built-in slash commands and the commands of
// the room's bots that match query. Built-in commands come first, as they
// take precedence when both share a name.
func (a *App) slashSuggestItems(cx *core.Scope, roomID id.RoomID, query string) []composerSuggestItem {
	q := strings.ToLower(strings.TrimSpace(query))
	prefix, other := builtinSlashSuggestItems(cx, q)
	botPrefix, botOther := a.botCommandSuggestItems(roomID, q)
	return slices.Concat(prefix, botPrefix, other, botOther)
}

func builtinSlashSuggestItems(cx *core.Scope, q string) (prefix, other []composerSuggestItem) {
	msgs := locales.For(cx)
	for _, cmd := range matrix.SlashCommands {
		usage, desc := formatSlashCommandMeta(msgs, cmd.Name)
		ins := "/" + cmd.Name
		if cmd.TakesArgs {
			ins += " "
		}
		item := composerSuggestItem{
			ID:          "cmd:" + cmd.Name,
			Label:       "/" + cmd.Name,
			Usage:       usage,
			Description: desc,
			Insert:      ins,
			Icon:        lucide.Terminal,
		}
		if q == "" {
			prefix = append(prefix, item)
			continue
		}
		name := strings.ToLower(cmd.Name)
		if strings.HasPrefix(name, q) {
			prefix = append(prefix, item)
		} else if strings.Contains(name, q) || strings.Contains(strings.ToLower(desc), q) {
			other = append(other, item)
		}
	}
	return prefix, other
}

func (a *App) mentionSuggestItems(roomID id.RoomID, query string) []composerSuggestItem {
	if roomID == "" {
		return nil
	}
	var members []state.Member
	a.store.WithRLock(func(st *state.Store) {
		if ms := st.Members[roomID]; len(ms) > 0 {
			members = append([]state.Member(nil), ms...)
			return
		}
		// Fallback to recent senders in the timeline if full member list hasn't loaded yet.
		seen := make(map[id.UserID]struct{})
		tl := st.Timelines[roomID]
		for i := len(tl) - 1; i >= 0; i-- {
			m := tl[i]
			if m == nil || m.Sender == "" {
				continue
			}
			if _, dup := seen[m.Sender]; dup {
				continue
			}
			seen[m.Sender] = struct{}{}
			name := m.SenderName
			if name == "" {
				name = string(m.Sender)
			}
			members = append(members, state.Member{
				UserID:      m.Sender,
				DisplayName: name,
				Abbr:        state.AbbrFor(name),
				AvatarMXC:   m.SenderAvatarMXC,
				ColorIndex:  m.SenderColorIdx,
			})
		}
	})
	if len(members) == 0 {
		return nil
	}

	slices.SortFunc(members, func(a, b state.Member) int {
		if c := strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); c != 0 {
			return c
		}
		return cmp.Compare(a.UserID, b.UserID)
	})

	q := strings.ToLower(strings.TrimSpace(query))
	var prefix, other []state.Member
	for _, m := range members {
		name := strings.ToLower(m.DisplayName)
		uid := strings.ToLower(string(m.UserID))
		local := strings.TrimPrefix(uid, "@")
		if q == "" {
			prefix = append(prefix, m)
			continue
		}
		if strings.HasPrefix(name, q) || strings.HasPrefix(local, q) || strings.HasPrefix(uid, q) {
			prefix = append(prefix, m)
		} else if strings.Contains(name, q) || strings.Contains(uid, q) {
			other = append(other, m)
		}
	}
	matched := append(prefix, other...)
	const maxMentionResults = 25
	if len(matched) > maxMentionResults {
		matched = matched[:maxMentionResults]
	}
	out := make([]composerSuggestItem, 0, len(matched))
	for _, m := range matched {
		name := m.DisplayName
		if name == "" {
			name = string(m.UserID)
		}
		abbr := m.Abbr
		if abbr == "" {
			abbr = state.AbbrFor(name)
		}
		out = append(out, composerSuggestItem{
			ID:          "user:" + string(m.UserID),
			Label:       name,
			Description: string(m.UserID),
			Insert:      string(m.UserID) + " ",
			AvatarAbbr:  abbr,
			AvatarMXC:   m.AvatarMXC,
			AvatarColor: m.ColorIndex,
			HasAvatar:   true,
		})
	}
	return out
}

func (a *App) roomSuggestItems(cx *core.Scope, query string) []composerSuggestItem {
	if a.store == nil {
		return nil
	}
	var rooms []*state.Room
	a.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			if r == nil || r.DMUserID != "" {
				continue
			}
			rooms = append(rooms, r)
		}
	})
	if len(rooms) == 0 {
		return nil
	}

	slices.SortFunc(rooms, func(a, b *state.Room) int {
		if a.IsSpace != b.IsSpace {
			if a.IsSpace {
				return 1 // rooms first, then spaces
			}
			return -1
		}
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	q := strings.ToLower(strings.TrimSpace(query))
	var prefix, other []*state.Room
	for _, r := range rooms {
		name := strings.ToLower(r.Name)
		alias := strings.ToLower(string(r.CanonicalAlias))
		localAlias := strings.TrimPrefix(alias, "#")
		rid := strings.ToLower(string(r.ID))
		if q == "" {
			prefix = append(prefix, r)
			continue
		}
		if strings.HasPrefix(name, q) || (alias != "" && (strings.HasPrefix(localAlias, q) || strings.HasPrefix(alias, q))) {
			prefix = append(prefix, r)
		} else if strings.Contains(name, q) || (alias != "" && strings.Contains(alias, q)) || strings.Contains(rid, q) {
			other = append(other, r)
		}
	}
	matched := append(prefix, other...)
	const maxRoomResults = 25
	if len(matched) > maxRoomResults {
		matched = matched[:maxRoomResults]
	}
	out := make([]composerSuggestItem, 0, len(matched))
	for _, r := range matched {
		name := r.Name
		if name == "" {
			if r.CanonicalAlias != "" {
				name = string(r.CanonicalAlias)
			} else {
				name = string(r.ID)
			}
		}
		abbr := r.Abbr
		if abbr == "" {
			abbr = state.AbbrFor(name)
		}
		desc := string(r.CanonicalAlias)
		insert := string(r.CanonicalAlias)
		if insert == "" {
			desc = string(r.ID)
			insert = "https://matrix.to/#/" + string(r.ID)
		}
		if r.IsSpace {
			desc = locales.SuggestSpaceDesc(cx, desc)
		}
		out = append(out, composerSuggestItem{
			ID:          "room:" + string(r.ID),
			Label:       name,
			Description: desc,
			Insert:      insert + " ",
			AvatarAbbr:  abbr,
			AvatarMXC:   r.AvatarMXC,
			AvatarColor: r.ColorIndex,
			HasAvatar:   true,
			IsSpace:     r.IsSpace,
		})
	}
	return out
}

// composerSuggestPopup renders a reusable Libadwaita autocomplete popup
// anchored to suggest's caret. Tab / Shift+Tab (and Down / Up) iterate through
// suggestions, Enter accepts the highlighted item, and Escape dismisses it.
func (a *App) composerSuggestPopup(
	cx *core.Scope,
	suggest *core.Suggest,
	itemsFn func(trigger, query string) []composerSuggestItem,
) core.Node {
	itemsMemo := core.NewMemoFunc(cx, func() []composerSuggestItem {
		if !suggest.Open() || itemsFn == nil {
			return nil
		}
		return itemsFn(suggest.Trigger(), suggest.Query())
	}, nil)

	highlight := core.NewSignal(cx, 0)
	shown := func() bool {
		return suggest.Open() && len(itemsMemo.Get()) > 0
	}

	var previousItems []composerSuggestItem
	var previousQuery, previousTrigger string
	cx.Effect(func() {
		query, trigger := suggest.Query(), suggest.Trigger()
		items := itemsMemo.Get()
		cx.Untrack(func() {
			next := 0
			index := highlight.GetUntracked()
			if query == previousQuery && trigger == previousTrigger && index < len(previousItems) {
				id := previousItems[index].ID
				if found := slices.IndexFunc(items, func(item composerSuggestItem) bool { return item.ID == id }); found >= 0 {
					next = found
				}
			}
			highlight.Set(next)
		})
		previousItems, previousQuery, previousTrigger = items, query, trigger
	})

	stepHighlight := func(delta int) {
		items := itemsMemo.GetUntracked()
		if len(items) == 0 {
			return
		}
		cur := highlight.GetUntracked()
		next := (cur + delta) % len(items)
		if next < 0 {
			next += len(items)
		}
		highlight.Set(next)
	}

	acceptAt := func(idx int) {
		items := itemsMemo.GetUntracked()
		if idx < 0 || idx >= len(items) {
			return
		}
		suggest.Accept(items[idx].Insert)
	}

	keys := core.Show{
		When: func() bool { return shown() && !suggest.Composing() },
		Then: func(keyCx *core.Scope) core.Node {
			keyCx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepHighlight(1) })
			keyCx.OnKeyWith("shift+tab", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepHighlight(-1) })
			keyCx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepHighlight(1) })
			keyCx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepHighlight(-1) })
			keyCx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() { acceptAt(highlight.GetUntracked()) })
			keyCx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { suggest.Close() })
			return nil
		},
	}

	popup := core.Show{
		When: shown,
		Then: func(popCx *core.Scope) core.Node {
			return core.Overlay{
				AnchorBounds: suggest.Anchor,
				Placement:    core.PlaceTop,
				Align:        core.AlignStart,
				Offset:       6,
				Margin:       8,
				HoldToRoom:   true,
				TestID:       "composer-suggest-popup",
				Role:         core.RoleListbox,
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:        core.Pt(340),
						MaxHeight:    core.Pt(248),
						Padding:      core.All(5),
						CornerRadius: 10,
						Background:   p.PopoverBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
						Overflow:     core.Hidden,
						Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
						Transition: core.Transition{
							Duration:   120 * time.Millisecond,
							Easing:     snappyCurve,
							Properties: core.TransitionOpacity | core.TransitionTransform,
						},
					}
				},
				Children: []core.Node{
					core.Scroll{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Behavior: core.ScrollBehavior{KeyboardShouldPersistTaps: core.KeyboardTapsHandled},
						Children: []core.Node{
							core.Each(
								itemsMemo.Get,
								func(it composerSuggestItem) string { return it.ID },
								func(rowCx *core.Scope, itemFn func() composerSuggestItem, idxFn func() int) core.Node {
									var rowRef core.Ref
									rowCx.Effect(func() {
										if highlight.Get() == idxFn() {
											rowRef.Reveal(core.RevealOptions{Vertical: core.ScrollAlignNearest})
										}
									})
									desktop := core.Untracked(rowCx, rowCx.Env().Desktop)
									downed := false
									return core.View{
										Ref:       &rowRef,
										LabelFunc: func() string { return itemFn().Label },
										Role:      core.RoleOption,
										NoFocus:   true,
										OnPressDown: func(core.PressEvent) {
											if desktop {
												downed = true
												acceptAt(idxFn())
											}
										},
										OnPress: func(core.PressEvent) {
											if !downed {
												acceptAt(idxFn())
											}
											downed = false
										},
										StyleFunc: func() core.Style {
											p := a.palette()
											bg := core.Transparent
											if highlight.Get() == idxFn() {
												bg = p.ActiveBG
											}
											return core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          9,
												Padding:      edgesXY(10, 6),
												CornerRadius: 7,
												Background:   bg,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: p.HoverBG},
											}
										},
										Children: []core.Node{
											core.Show{
												When: func() bool { return itemFn().HasAvatar },
												Then: func(avCx *core.Scope) core.Node {
													return core.Show{
														When: func() bool { return itemFn().IsSpace },
														Then: func(cx *core.Scope) core.Node {
															return a.adwAvatar(
																cx,
																func() id.ContentURIString { return itemFn().AvatarMXC },
																func() string { return itemFn().AvatarAbbr },
																func() int { return itemFn().AvatarColor },
																24,
																6,
																10,
															)
														},
														Else: func(cx *core.Scope) core.Node {
															return a.adwAvatar(
																cx,
																func() id.ContentURIString { return itemFn().AvatarMXC },
																func() string { return itemFn().AvatarAbbr },
																func() int { return itemFn().AvatarColor },
																24,
																999,
																10,
															)
														},
													}
												},
												Else: func(*core.Scope) core.Node {
													return core.Show{
														When: func() bool { return itemFn().Icon != nil },
														Then: func(*core.Scope) core.Node {
															return core.Icon{
																SVG: itemFn().Icon(),
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   14,
																		Color:      a.palette().Subtext1,
																		FlexShrink: core.NoShrink,
																	}
																},
															}
														},
													}
												},
											},
											core.View{
												Style: core.Style{
													Direction:  core.Column,
													FlexGrow:   1,
													FlexShrink: core.Shrink(1),
													MinWidth:   core.Pt(0),
													Gap:        1,
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Direction:  core.Row,
															AlignItems: core.AlignCenter,
															Gap:        6,
														},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return itemFn().Label },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   13,
																		FontWeight: core.FontWeightSemibold,
																		Color:      a.palette().Text,
																		FlexShrink: core.NoShrink,
																	}
																},
															},
															core.Show{
																When: func() bool { return itemFn().Usage != "" },
																Then: func(*core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return itemFn().Usage },
																		MaxLines:    1,
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FontSize:   12,
																				Color:      a.palette().Subtext0,
																				FlexShrink: core.Shrink(1),
																				MinWidth:   core.Pt(0),
																			}
																		},
																	}
																},
															},
														},
													},
													core.Show{
														When: func() bool { return itemFn().Description != "" },
														Then: func(*core.Scope) core.Node {
															return core.Text{
																ContentFunc: func() string { return itemFn().Description },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize: 11.5,
																		Color:    a.palette().Overlay1,
																	}
																},
															}
														},
													},
												},
											},
										},
									}
								},
							),
						},
					},
				},
			}
		},
	}

	return core.Group{keys, popup}
}
