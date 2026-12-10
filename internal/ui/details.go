// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (a *App) openDetails(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" || a.detailsRoom == nil {
		return
	}
	a.detailsRoom.Set(roomID)
	if a.matrix == nil {
		a.detailsData.Set(nil)
		return
	}
	// Load synchronously from local matrix.db (microseconds) so the popup opens
	// immediately with full details and zero layout shift.
	d := a.matrix.GetRoomDetails(context.Background(), roomID)
	a.detailsData.Set(d)
}

func roomDetailsFromSpaceChild(ch state.SpaceChildRoom) *matrix.RoomDetails {
	target := string(ch.CanonicalAlias)
	if target == "" {
		target = string(ch.ID)
	}
	name := strings.TrimSpace(ch.Name)
	if name == "" {
		name = target
	}
	abbr := ch.Abbr
	if abbr == "" {
		abbr = state.AbbrFor(name)
	}
	colorIdx := ch.ColorIndex
	if colorIdx == 0 && target != "" {
		colorIdx = state.ColorIndexFor(target)
	}
	return &matrix.RoomDetails{
		ID:             ch.ID,
		IsSpace:        ch.IsSpace,
		Name:           name,
		Abbr:           abbr,
		Topic:          strings.TrimSpace(ch.Topic),
		AvatarMXC:      ch.AvatarMXC,
		ColorIndex:     colorIdx,
		CanonicalAlias: ch.CanonicalAlias,
		JoinedMembers:  ch.NumJoinedMembers,
		IsEncrypted:    ch.Encryption != "",
		EncryptionAlg:  ch.Encryption,
		JoinRule:       ch.JoinRule,
		RoomVersion:    ch.RoomVersion,
		Unjoined:       true,
		JoinTarget:     target,
		JoinVia:        slices.Clone(ch.Via),
	}
}

// openUnjoinedRoomDetails opens the immersive room details card for an
// unjoined room whose metadata is already known (e.g. from space hierarchy).
func (a *App) openUnjoinedRoomDetails(cx *core.Scope, ch state.SpaceChildRoom) {
	if a.detailsRoom == nil {
		return
	}
	d := roomDetailsFromSpaceChild(ch)
	if d.JoinTarget == "" {
		return
	}
	key := d.ID
	if key == "" {
		key = id.RoomID(d.JoinTarget)
	}
	a.detailsData.Set(d)
	a.detailsRoom.Set(key)
}

// openUnjoinedDetails opens the immersive room details card for an unjoined
// room or space referenced by room ID or alias (e.g. from a pill). If cached
// space hierarchy metadata exists it renders immediately; otherwise it shows
// what is known and enriches in place via GetRoomSummary.
func (a *App) openUnjoinedDetails(cx *core.Scope, target string, via []string) {
	target = strings.TrimSpace(target)
	if target == "" || a.detailsRoom == nil {
		return
	}
	if a.store != nil {
		if ch, ok := a.store.FindSpaceChildRoom(target); ok {
			if len(ch.Via) == 0 && len(via) > 0 {
				ch.Via = via
			}
			a.openUnjoinedRoomDetails(cx, ch)
			return
		}
	}
	var roomID id.RoomID
	var alias id.RoomAlias
	if strings.HasPrefix(target, "!") {
		roomID = id.RoomID(target)
	} else if strings.HasPrefix(target, "#") {
		alias = id.RoomAlias(target)
	}
	d := roomDetailsFromSpaceChild(state.SpaceChildRoom{
		ID:             roomID,
		CanonicalAlias: alias,
		Name:           target,
		Abbr:           state.AbbrFor(target),
		ColorIndex:     state.ColorIndexFor(target),
		Via:            via,
	})
	key := id.RoomID(target)
	a.detailsData.Set(d)
	a.detailsRoom.Set(key)

	if a.matrix == nil || cx == nil {
		return
	}
	go func() {
		reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		summary, err := a.matrix.GetRoomSummary(reqCtx, target, via)
		if err != nil || summary == nil {
			return
		}
		cx.Post(func() {
			if a.detailsRoom.GetUntracked() != key {
				return
			}
			next := roomDetailsFromSpaceChild(*summary)
			if next.JoinTarget == "" {
				next.JoinTarget = target
			}
			if len(next.JoinVia) == 0 {
				next.JoinVia = slices.Clone(via)
			}
			a.detailsData.Set(next)
		})
	}()
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (a *App) detailsDialog(cx *core.Scope) core.Node {
	confirmLeave := core.NewSignal(cx, false)
	leaving := core.NewSignal(cx, false)
	joining := core.NewSignal(cx, false)
	scrollProgress := core.NewSignal[float32](cx, 0)
	addressesExpanded := core.NewSignal(cx, false)
	var scrollRef core.Ref

	getDetails := func() *matrix.RoomDetails {
		return a.detailsData.Get()
	}

	liveIdentity := func(d *matrix.RoomDetails) (name, abbr string, avatarMXC id.ContentURIString) {
		if d == nil {
			return "", "", ""
		}
		name, abbr, avatarMXC = d.Name, d.Abbr, d.AvatarMXC
		if d.Unjoined || d.ID == "" || a.store == nil {
			return name, abbr, avatarMXC
		}
		if a.rev != nil {
			_ = a.rev.Get()
		}
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[d.ID]; r != nil {
				if r.Name != "" {
					name = r.Name
				}
				if r.Abbr != "" {
					abbr = r.Abbr
				}
				avatarMXC = r.AvatarMXC
			}
		})
		return name, abbr, avatarMXC
	}

	cx.Effect(func() {
		_ = a.detailsRoom.Get()
		scrollProgress.Set(0)
		confirmLeave.Set(false)
		joining.Set(false)
		addressesExpanded.Set(false)
	})

	refreshDetails := func() {
		if a.matrix == nil {
			return
		}
		if rid := a.detailsRoom.Get(); rid != "" {
			a.detailsData.Set(a.matrix.GetRoomDetails(context.Background(), rid))
		}
	}

	copyValue := func(toast, val string) {
		if val == "" {
			return
		}
		cx.SetClipboard(val)
		a.showToast(toast)
	}

	closePopup := func() {
		confirmLeave.Set(false)
		leaving.Set(false)
		joining.Set(false)
		scrollProgress.Set(0)
		a.detailsRoom.Set("")
	}

	doJoin := func() {
		d := getDetails()
		if d == nil || !d.Unjoined || a.matrix == nil || joining.Get() {
			return
		}
		target := d.JoinTarget
		if target == "" {
			if d.CanonicalAlias != "" {
				target = string(d.CanonicalAlias)
			} else {
				target = string(d.ID)
			}
		}
		if target == "" {
			return
		}
		via := slices.Clone(d.JoinVia)
		isSpace := d.IsSpace
		displayName := d.Name
		if displayName == "" {
			displayName = target
		}
		joining.Set(true)
		go func() {
			rid, err := a.matrix.JoinRoom(context.Background(), target, via)
			cx.Post(func() {
				joining.Set(false)
				if err != nil {
					a.showToast(formatMatrixError(locales.For(cx), err))
					return
				}
				closePopup()
				if isSpace {
					a.navigateSpace(rid)
				} else {
					a.navigateRoom(rid)
				}
				a.showToast(locales.ModalJoinedTarget(cx, displayName))
			})
		}()
	}

	doLeave := func() {
		d := getDetails()
		if d == nil || a.matrix == nil || leaving.Get() {
			return
		}
		if !confirmLeave.Get() {
			confirmLeave.Set(true)
			return
		}
		leaving.Set(true)
		rid := d.ID
		isSpace := d.IsSpace
		name := d.Name
		go func() {
			err := a.matrix.LeaveRoom(context.Background(), rid)
			cx.Post(func() {
				leaving.Set(false)
				confirmLeave.Set(false)
				if err != nil {
					a.showToast(locales.DetailsLeaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				a.detailsRoom.Set("")
				if isSpace {
					a.showToast(locales.DetailsLeftSpace(cx, name))
				} else {
					a.showToast(locales.DetailsLeftRoom(cx, name))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.detailsRoom.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		LabelFunc: func() string { return locales.DetailsTitle(cx) },
		Width:     460,
		Height:    500,
		Immersive: true,
		Overlay: []core.Node{
			core.View{
				OnPress: func(core.PressEvent) {
					if scrollProgress.Get() > 0.1 {
						scrollRef.ScrollTo(core.Point{Y: 0}, true)
					}
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					prog := scrollProgress.Get()
					pe := core.PointerEventsAuto
					if prog < 0.05 {
						pe = core.PointerEventsNone
					}
					return core.Style{
						Position:      core.Absolute,
						Top:           core.Pt(0),
						Left:          core.Pt(0),
						Right:         core.Pt(0),
						Height:        core.Pt(48),
						Direction:     core.Row,
						AlignItems:    core.AlignCenter,
						Gap:           10,
						Padding:       core.Edges{Left: 16, Right: 52},
						Background:    p.SidebarBG,
						Borders:       core.Edges{Bottom: 1},
						BorderColor:   p.Hairline,
						Opacity:       core.Alpha(prog),
						PointerEvents: pe,
					}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						d := getDetails()
						if d == nil {
							return core.View{}
						}
						radius := core.Points(999)
						if d.IsSpace {
							radius = 7
						}
						return core.View{
							Style: core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								FlexBasis:  core.Pt(0),
								MinWidth:   core.Pt(0),
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        10,
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										prog := scrollProgress.Get()
										return core.Style{
											FlexShrink: core.NoShrink,
											Transform: core.Transform{
												Scale:      1.22 - 0.22*prog,
												TranslateY: core.Points((1 - prog) * 10),
											},
										}
									},
									Children: []core.Node{
										a.adwAvatar(
											cx,
											func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
											func() string { _, abbr, _ := liveIdentity(d); return abbr },
											func() int { return d.ColorIndex },
											28, radius, 11,
										),
									},
								},
								core.View{
									StyleFunc: func() core.Style {
										prog := scrollProgress.Get()
										nameProg := clamp01((prog - 0.15) / 0.85)
										return core.Style{
											FlexGrow:   1,
											FlexShrink: core.Shrink(1),
											FlexBasis:  core.Pt(0),
											MinWidth:   core.Pt(0),
											Opacity:    core.Alpha(nameProg),
											Transform: core.Transform{
												TranslateY: core.Points((1 - nameProg) * 8),
											},
										}
									},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string { name, _, _ := liveIdentity(d); return name },
											MaxLines:    1,
											StyleFunc: func() core.Style {
												return core.Style{
													FontSize:   14,
													FontWeight: core.FontWeightBold,
													Color:      a.palette().Text,
												}
											},
										},
									},
								},
							},
						}
					}),
				},
			},
		},
		Body: []core.Node{
			core.Scroll{
				Ref:   &scrollRef,
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Margin: core.Edges{Top: 14}},
				OnScroll: func(ev core.ScrollEvent) {
					next := clamp01(float32(ev.Offset.Y-28) / 48)
					cur := scrollProgress.GetUntracked()
					if next != cur && (next == 0 || next == 1 || math.Abs(float64(next-cur)) >= 0.005) {
						scrollProgress.Set(next)
					}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						d := getDetails()
						if d == nil {
							return core.View{
								Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.DetailsUnavailable(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
										},
									},
								},
							}
						}

						var rs roomSettingsSections
						if !d.Unjoined {
							rs = a.buildRoomSettingsSections(cx, d, refreshDetails)
						}

						var sections []core.Node

						// 1. Hero header: avatar + name + primary subtitle + compact stats
						var avatarNode core.Node
						if d.IsSpace {
							avatarNode = a.adwAvatar(
								cx,
								func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
								func() string { _, abbr, _ := liveIdentity(d); return abbr },
								func() int { return d.ColorIndex },
								56, 14, 20,
							)
						} else {
							avatarNode = a.adwAvatarWithPresence(
								cx,
								func() id.UserID { return d.DMUserID },
								func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
								func() string { _, abbr, _ := liveIdentity(d); return abbr },
								func() int { return d.ColorIndex },
								56, 20,
								func() core.Color { return a.palette().SidebarBG },
							)
						}

						primarySub := ""
						primarySubMono := false
						switch {
						case d.CanonicalAlias != "":
							primarySub = string(d.CanonicalAlias)
							primarySubMono = true
						case d.DMUserID != "":
							primarySub = string(d.DMUserID)
							primarySubMono = true
						case d.IsSpace:
							primarySub = locales.DetailsKindSpace(cx)
						default:
							primarySub = locales.DetailsKindRoom(cx)
						}

						roomIDForMembers := d.ID
						openMembers := func() {
							closePopup()
							if a.selectedRoom.Get() != roomIDForMembers {
								a.navigateRoom(roomIDForMembers)
							}
							a.openRightPane("members")
						}

						var memberItems []adwAvatarStackItem
						a.store.WithRLock(func(st *state.Store) {
							for _, m := range st.Members[d.ID] {
								memberItems = append(memberItems, adwAvatarStackItem{
									Key:        string(m.UserID),
									AvatarMXC:  m.AvatarMXC,
									Abbr:       m.Abbr,
									ColorIndex: m.ColorIndex,
								})
							}
						})

						var stats []string
						if d.IsSpace {
							if d.ChildRooms > 0 {
								stats = append(stats, locales.DetailsCountRooms(cx, d.ChildRooms))
							}
							if d.ChildSpaces > 0 {
								stats = append(stats, locales.DetailsCountSubSpaces(cx, d.ChildSpaces))
							}
						}
						if len(memberItems) == 0 && d.JoinedMembers > 0 {
							stats = append(stats, locales.MembersCount(cx, d.JoinedMembers))
						}
						if !d.IsSpace && d.IsEncrypted {
							stats = append(stats, locales.DetailsEncrypted(cx))
						}

						heroMeta := []core.Node{
							core.Text{
								ContentFunc: func() string { name, _, _ := liveIdentity(d); return name },
								Selectable:  core.SelectableOn,
								MaxLines:    2,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   17,
										FontWeight: core.FontWeightBold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								Content:    primarySub,
								Selectable: core.SelectableOn,
								MaxLines:   1,
								StyleFunc: func() core.Style {
									st := core.Style{
										FontSize: 12.5,
										Color:    a.palette().Subtext0,
									}
									if primarySubMono {
										st.FontFamily = core.FontMonospace
									}
									return st
								},
							},
						}

						if len(memberItems) > 0 || len(stats) > 0 {
							var metaRowChildren []core.Node
							if len(memberItems) > 0 {
								metaRowChildren = append(metaRowChildren, core.View{
									TestID:    "details-hero-members",
									LabelFunc: func() string { return locales.DetailsViewMembers(cx) },
									Tooltip:   a.tooltipFunc(func() string { return locales.DetailsViewMembers(cx) }),
									Role:      core.RoleButton,
									OnPress:   func(core.PressEvent) { openMembers() },
									StyleFunc: func() core.Style {
										return core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Margin:       core.Edges{Left: -3},
											Padding:      core.Edges{Left: 3, Right: 4, Top: 2, Bottom: 2},
											CornerRadius: 999,
											Cursor:       core.CursorPointer,
											Hover:        &core.Style{Background: a.palette().HoverBG},
										}
									},
									Children: []core.Node{
										a.adwAvatarStack(cx, memberItems, d.JoinedMembers, 10, func() core.Color {
											return a.palette().SidebarBG
										}),
									},
								})
							}
							if len(stats) > 0 {
								statText := strings.Join(stats, " · ")
								if len(memberItems) > 0 {
									statText = "· " + statText
								}
								metaRowChildren = append(metaRowChildren, core.Text{
									Content:  statText,
									MaxLines: 1,
									StyleFunc: func() core.Style {
										return core.Style{
											FontSize: 12,
											Color:    a.palette().Overlay1,
										}
									},
								})
							}
							heroMeta = append(heroMeta, core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        6,
									Margin:     core.Edges{Top: 2},
								},
								Children: metaRowChildren,
							})
						}

						sections = append(sections, core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        14,
								Padding:    core.Edges{Right: 40},
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										prog := scrollProgress.Get()
										fade := clamp01(1 - prog*1.4)
										return core.Style{
											FlexShrink: core.NoShrink,
											Opacity:    core.Alpha(fade),
											Transform:  core.Transform{Scale: 1 - 0.22*prog},
										}
									},
									Children: []core.Node{avatarNode},
								},
								core.View{
									StyleFunc: func() core.Style {
										prog := scrollProgress.Get()
										fade := clamp01(1 - prog*1.4)
										return core.Style{
											FlexGrow:   1,
											FlexShrink: core.Shrink(1),
											FlexBasis:  core.Pt(0),
											MinWidth:   core.Pt(0),
											Gap:        2,
											Opacity:    core.Alpha(fade),
											Transform:  core.Transform{TranslateY: core.Points(-4 * prog)},
										}
									},
									Children: heroMeta,
								},
							},
						})

						// 2. Tombstone banner (if this room/space was upgraded)
						if d.TombstoneReplacement != "" || d.TombstoneBody != "" {
							customMsg := d.TombstoneBody
							tombChildren := []core.Node{
								core.Text{
									ContentFunc: func() string {
										if customMsg != "" {
											return customMsg
										}
										return locales.DetailsRoomUpgraded(cx)
									},
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, Color: a.palette().Text}
									},
								},
							}
							if d.TombstoneReplacement != "" {
								rep := d.TombstoneReplacement
								tombChildren = append(tombChildren, a.adwCompactButton(cx, func() string { return locales.DetailsOpenNewRoom(cx) }, adwButtonRegular, func() {
									closePopup()
									a.navigateRoom(rep)
								}))
							}
							sections = append(sections, core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Padding:      edgesXY(12, 10),
										CornerRadius: 10,
										Background:   p.CardBG,
										BorderWidth:  1,
										BorderColor:  p.Yellow,
										Gap:          8,
										AlignItems:   core.AlignStart,
									}
								},
								Children: tombChildren,
							})
						}

						// 3. Settings first when the user can edit avatar/name/topic
						sections = append(sections, rs.general...)

						// 4. About / Topic (shown when topic is read-only to avoid duplicating the editable Topic field)
						if !rs.caps.CanEditTopic {
							if topic := strings.TrimSpace(d.Topic); topic != "" {
								doc := rewriteDocumentLinks(textview.ParseWith(topic, textview.Options{NoHTML: true}))
								highlighter := highlight.New(cx)
								hoveredLink := core.NewSignal(cx, "")
								sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsAbout(cx) }, nil,
									core.View{
										Style: core.Style{Padding: edgesXY(14, 12)},
										Children: []core.Node{
											a.adwLinkContextMenu(cx, textview.TextView{
												Document: doc,
												CustomSpan: func(c textview.Custom) core.Span {
													return a.linkCustomSpan(cx, c, nil, hoveredLink)
												},
												Selectable:  true,
												OpenLinks:   true,
												Highlighter: highlighter,
												StyleOf: func(part textview.Part) core.Style {
													return a.messageTextViewStyle(part, nil)
												},
											}, hoveredLink),
										},
									},
								))
							}
						}

						if !d.IsSpace && !d.Unjoined {
							sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsTabNotifications(cx) }, nil, a.adwRoomNotifyRows(cx, d.ID)...))
							sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsPrivacyGroupMedia(cx) }, nil, a.roomMediaPreviewRow(cx, d.ID)))
						}

						// 5. Addresses & Identity (expressive unified list: Primary badge + all addresses copyable + Room/Space ID)
						type addressItem struct {
							alias     id.RoomAlias
							isPrimary bool
						}
						var allAddrs []addressItem
						if d.CanonicalAlias != "" {
							allAddrs = append(allAddrs, addressItem{alias: d.CanonicalAlias, isPrimary: true})
						}
						for _, alt := range d.AltAliases {
							if alt == "" || alt == d.CanonicalAlias {
								continue
							}
							allAddrs = append(allAddrs, addressItem{alias: alt, isPrimary: false})
						}

						var idRows []core.Node
						if len(allAddrs) > 0 {
							const maxVisibleAddrs = 3
							expanded := addressesExpanded.Get()
							showCount := len(allAddrs)
							if !expanded && showCount > maxVisibleAddrs {
								showCount = maxVisibleAddrs
							}
							for i := range showCount {
								item := allAddrs[i]
								alStr := string(item.alias)

								labelNodes := []core.Node{
									core.Text{
										Content:    alStr,
										Selectable: core.SelectableOn,
										MaxLines:   1,
										StyleFunc: func() core.Style {
											p := a.palette()
											c := p.Subtext1
											w := core.FontWeightNormal
											if item.isPrimary {
												c = p.Text
												w = core.FontWeightSemibold
											}
											return core.Style{
												FlexShrink: core.Shrink(1),
												MinWidth:   core.Pt(0),
												FontFamily: core.FontMonospace,
												FontSize:   12.5,
												FontWeight: w,
												Color:      c,
											}
										},
									},
								}
								if item.isPrimary {
									labelNodes = append(labelNodes, core.View{
										StyleFunc: func() core.Style {
											return core.Style{
												Padding:      edgesXY(6, 1),
												CornerRadius: 999,
												Background:   a.palette().ActiveBG,
												FlexShrink:   core.NoShrink,
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.DetailsPrimaryBadge(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   10.5,
														FontWeight: core.FontWeightSemibold,
														Color:      a.palette().Subtext1,
													}
												},
											},
										},
									})
								}

								actions := make([]core.Node, 0, 3)
								if !item.isPrimary && rs.setPrimaryAlias != nil {
									al := item.alias
									actions = append(actions, a.adwIconButtonFunc(cx, lucide.Star, func() string { return locales.DetailsSetPrimaryAddress(cx) }, nil, func() {
										rs.setPrimaryAlias(al)
									}))
								}
								actions = append(actions, a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyAddress(cx) }, nil, func() {
									copyValue(locales.RoomCopiedAddress(cx), alStr)
								}))
								if rs.removeAlias != nil {
									al := item.alias
									actions = append(actions, a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.DetailsRemoveAddress(cx) }, nil, func() {
										rs.removeAlias(al)
									}))
								}

								idRows = append(idRows, core.View{
									Style: core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										MinHeight:      core.Pt(46),
										Padding:        edgesXY(14, 8),
										Gap:            8,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												FlexGrow:   1,
												FlexShrink: core.Shrink(1),
												FlexBasis:  core.Pt(0),
												MinWidth:   core.Pt(0),
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        8,
											},
											Children: labelNodes,
										},
										core.View{
											Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
											Children: actions,
										},
									},
								})
							}
							if len(allAddrs) > maxVisibleAddrs {
								moreCount := len(allAddrs) - maxVisibleAddrs
								chevron := lucide.ChevronDown()
								if expanded {
									chevron = lucide.ChevronUp()
								}
								toggleTitle := func() string {
									if expanded {
										return locales.DetailsShowFewerAddresses(cx)
									}
									return locales.DetailsShowMoreAddresses(cx, moreCount)
								}
								idRows = append(idRows, core.View{
									OnPress: func(core.PressEvent) {
										addressesExpanded.Set(!addressesExpanded.GetUntracked())
									},
									StyleFunc: func() core.Style {
										return core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Height:         core.Pt(40),
											Padding:        edgesXY(14, 0),
											Hover:          &core.Style{Background: a.palette().HoverBG},
										}
									},
									Children: []core.Node{
										core.Text{
											ContentFunc: toggleTitle,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: a.palette().Subtext0}
											},
										},
										adwRowTrailingIcon(core.Icon{
											SVG: chevron,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 15, Color: a.palette().Subtext0}
											},
										}),
									},
								})
							}
						}
						if rs.aliasAddRow != nil {
							idRows = append(idRows, rs.aliasAddRow)
						}
						isSpace := d.IsSpace
						idStr := string(d.ID)
						if idStr != "" {
							idRows = append(idRows, a.adwMonoActionRowFunc(
								cx,
								func() string {
									if isSpace {
										return locales.DetailsSpaceID(cx)
									}
									return locales.DetailsRoomID(cx)
								},
								func() string { return idStr },
								a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyID(cx) }, nil, func() {
									copyValue(locales.DetailsCopiedID(cx), idStr)
								}),
								nil,
							))
						}
						if !d.IsSpace && (len(d.ParentSpaceIDs) > 0 || len(d.ParentSpaces) > 0) {
							if len(d.ParentSpaceIDs) > 0 {
								pills := make([]core.Node, 0, len(d.ParentSpaceIDs))
								for _, sid := range d.ParentSpaceIDs {
									spaceID := sid
									pills = append(pills, a.adwRoomPill(cx, adwRoomPillOptions{
										Target: func() string { return string(spaceID) },
									}))
								}
								idRows = append(idRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.DetailsSpaces(cx) },
									nil,
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											Wrap:           core.Wrap,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyEnd,
											Gap:            6,
											MaxWidth:       core.Pt(260),
										},
										Children: pills,
									},
									nil,
								))
							} else {
								parentText := strings.Join(d.ParentSpaces, ", ")
								idRows = append(idRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.DetailsSpaces(cx) },
									func() string { return parentText },
									nil,
									nil,
								))
							}
						}
						if len(idRows) > 0 {
							sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsAddresses(cx) }, nil, idRows...))
						}

						// 6. Access & Privacy (interactive controls first, deduplicated with read-only fields)
						var accessRows []core.Node
						if rs.joinRuleRow != nil {
							accessRows = append(accessRows, rs.joinRuleRow)
						} else if d.JoinRule != "" {
							jr := d.JoinRule
							accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.RoomSettingsWhoCanJoin(cx) }, func() string { return formatJoinRuleLabel(locales.For(cx), jr) }, nil, nil))
						}
						if rs.directoryRow != nil {
							accessRows = append(accessRows, rs.directoryRow)
						}
						if !d.IsSpace && (!d.Unjoined || d.IsEncrypted) {
							isEnc := d.IsEncrypted
							alg := d.EncryptionAlg
							accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsEncryption(cx) }, func() string {
								if !isEnc {
									return locales.DetailsNotEncrypted(cx)
								}
								return formatEncryptionLabel(locales.For(cx), alg)
							}, nil, nil))
						}
						if d.HistoryVisibility != "" {
							hv := d.HistoryVisibility
							accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsHistoryVisibility(cx) }, func() string { return formatHistoryVisibilityLabel(locales.For(cx), hv) }, nil, nil))
						}
						if ga := d.GuestAccess; ga != "" && formatGuestAccessLabel(locales.For(cx), ga) != "" {
							accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsGuestAccess(cx) }, func() string { return formatGuestAccessLabel(locales.For(cx), ga) }, nil, nil))
						}
						if d.HasFederateFlag {
							federated := d.Federated
							accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsFederation(cx) }, func() string {
								if !federated {
									return locales.DetailsFederationDisabled(cx)
								}
								return locales.DetailsFederationEnabled(cx)
							}, nil, nil))
						}
						if len(accessRows) > 0 {
							sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsAccessPrivacy(cx) }, nil, accessRows...))
						}

						// 7. Custom emoji & sticker packs published in this room
						if a.matrix != nil && !d.IsSpace && !d.Unjoined {
							if packs := a.matrix.GetRoomEmotePacks(context.Background(), d.ID); len(packs) > 0 {
								roomID := d.ID
								packRows := make([]core.Node, 0, len(packs))
								for _, pk := range packs {
									pack := pk
									watched := core.NewSignal(cx, pack.Watched)
									toggling := core.NewSignal(cx, false)
									avatarMXC := pack.AvatarMXC
									preview := a.trackMedia(cx, func() matrix.MediaRef {
										return matrix.MediaRef{MXC: avatarMXC, Use: matrix.MediaInline, Size: stickerThumbMaxEdge}
									}, nil)
									packPreview := core.View{
										StyleFunc: func() core.Style {
											bg := core.Transparent
											if preview.Current() == nil {
												bg = a.palette().HoverBG
											}
											return core.Style{
												Width:          core.Pt(36),
												Height:         core.Pt(36),
												CornerRadius:   8,
												Background:     bg,
												FlexShrink:     core.NoShrink,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											}
										},
										Children: []core.Node{
											preview.View(mediaViewSpec{
												Fit:   core.Contain,
												Style: core.Style{Width: core.Pt(36), Height: core.Pt(36)},
												Loading: func(*core.Scope) core.Node {
													return nsui.Spinner{
														Size:      14,
														LineWidth: 1.8,
														Tint:      func() core.Color { return a.palette().Overlay1 },
													}
												},
												Placeholder: func(*core.Scope) core.Node {
													return core.Icon{
														SVG: lucide.Sticker(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: 18, Color: a.palette().Subtext0}
														},
													}
												},
											}),
										},
									}
									togglePack := func() {
										if toggling.Get() || a.matrix == nil {
											return
										}
										next := !watched.Get()
										toggling.Set(true)
										go func() {
											err := a.matrix.SetRoomPackWatched(context.Background(), roomID, pack.StateKey, next)
											cx.Post(func() {
												toggling.Set(false)
												if err != nil {
													a.showToast(locales.DetailsPackUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
													return
												}
												watched.Set(next)
												if next {
													a.showToast(locales.DetailsPackLoadedToast(cx, pack.Name))
												} else {
													a.showToast(locales.DetailsPackUnloadedToast(cx, pack.Name))
												}
											})
										}()
									}
									packRows = append(packRows, a.adwActionRowWithPrefix(
										cx,
										packPreview,
										pack.Name,
										func() string {
											sub := locales.DetailsPackItems(cx, pack.Count)
											if watched.Get() {
												return locales.DetailsPackItemsLoaded(cx, sub)
											}
											return sub
										},
										core.Show{
											When: watched.Get,
											Then: func(c *core.Scope) core.Node {
												return a.adwCompactButton(c, func() string {
													if toggling.Get() {
														return locales.DetailsPackUnloading(c)
													}
													return locales.DetailsPackUnload(c)
												}, adwButtonDestructive, togglePack)
											},
											Else: func(c *core.Scope) core.Node {
												return a.adwCompactButton(c, func() string {
													if toggling.Get() {
														return locales.ModalLoading(c)
													}
													return locales.DetailsPackLoad(c)
												}, adwButtonRegular, togglePack)
											},
										},
										nil,
									))
								}
								sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsCustomEmojiPacks(cx) }, nil, packRows...))
							}
						}

						// 8. Technical & Membership Details (with inline Room Version upgrade when permitted)
						var metaRows []core.Node
						if d.HasYourRole {
							pl := d.YourPowerLevel
							metaRows = append(metaRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsYourRole(cx) }, func() string { return formatPowerLevelRole(locales.For(cx), pl) }, nil, nil))
						}
						if d.JoinedMembers > 0 || d.InvitedMembers > 0 {
							joined := d.JoinedMembers
							invited := d.InvitedMembers
							var trailing core.Node
							var onPress func()
							if !d.Unjoined {
								trailing = a.adwIconButtonFunc(cx, lucide.Users, func() string { return locales.DetailsViewMembers(cx) }, nil, openMembers)
								onPress = openMembers
							}
							metaRows = append(metaRows, a.adwActionRowFunc(
								cx,
								func() string { return locales.MembersTitle(cx) },
								func() string {
									if invited > 0 {
										return locales.DetailsMembersJoinedInvited(cx, strconv.Itoa(joined), strconv.Itoa(invited))
									}
									return locales.DetailsMembersJoined(cx, strconv.Itoa(joined))
								},
								trailing,
								onPress,
							))
						}
						if d.Creator != "" {
							creatorID := d.Creator
							creatorName := d.CreatorName
							creatorMXC := d.CreatorAvatarMXC
							roomID := d.ID
							metaRows = append(metaRows, a.adwActionRowFunc(
								cx,
								func() string { return locales.DetailsCreator(cx) },
								nil,
								a.adwUserPill(cx, adwUserPillOptions{
									UserID:       func() id.UserID { return creatorID },
									RoomID:       func() id.RoomID { return roomID },
									FallbackName: func() string { return creatorName },
									FallbackMXC:  func() id.ContentURIString { return creatorMXC },
									LabelFormat:  func(name string) string { return locales.DetailsCreatorLabel(cx, name) },
									TestID:       "details-creator-pill",
								}),
								nil,
							))
						}
						if !d.CreatedAt.IsZero() {
							createdAt := d.CreatedAt.Local()
							metaRows = append(metaRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsCreated(cx) }, func() string { return locales.DateYearMonthDay(cx, createdAt) }, nil, nil))
						}
						if d.RoomVersion != "" || rs.upgradeButton != nil {
							curVer := d.RoomVersion
							metaRows = append(metaRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsRoomVersion(cx) }, func() string {
								v := curVer
								if v == "" {
									v = locales.DetailsVersionUnknown(cx)
								}
								return locales.DetailsVersionValue(cx, v)
							}, rs.upgradeButton, nil))
						}
						if len(metaRows) > 0 {
							sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsTitle(cx) }, nil, metaRows...))
						}
						if d.ID != "" {
							roomID := d.ID
							isSpace := d.IsSpace
							sections = append(sections, a.adwPreferencesGroupFunc(cx, nil, nil, a.adwActionRowFunc(
								cx,
								func() string { return reportRoomLabel(cx, isSpace) },
								nil,
								adwRowTrailingIcon(core.Icon{
									SVG: lucide.Flag(),
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 16, Color: a.palette().Subtext0}
									},
								}),
								func() { a.openReportRoom(roomID, isSpace) },
							)))
						}

						return core.View{
							Style:    core.Style{Padding: core.Edges{Left: 16, Top: 2, Right: 16, Bottom: 16}, Gap: 16},
							Children: sections,
						}
					}),
				},
			},
		},
		Footer: []core.Node{
			core.Show{
				When: func() bool {
					d := getDetails()
					return d != nil && !d.Unjoined
				},
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						a.adwCompactButton(cx, func() string {
							if leaving.Get() {
								return locales.DetailsLeaving(cx)
							}
							if confirmLeave.Get() {
								return locales.DetailsConfirmLeave(cx)
							}
							if d := getDetails(); d != nil && d.IsSpace {
								return locales.DetailsLeaveSpace(cx)
							}
							return locales.RoomLeave(cx)
						}, adwButtonDestructive, doLeave),
						core.Show{
							When: confirmLeave.Get,
							Then: func(cx *core.Scope) core.Node {
								return a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, func() {
									confirmLeave.Set(false)
								})
							},
						},
					}
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{
				When: func() bool {
					d := getDetails()
					return d != nil && d.Unjoined
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string {
						if joining.Get() {
							return locales.ModalJoining(cx)
						}
						return locales.ModalJoinButton(cx)
					}, adwButtonSuggested, doJoin)
				},
			},
		},
	})
}
