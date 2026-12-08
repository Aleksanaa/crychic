// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"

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
	scrollProgress := core.NewSignal[float32](cx, 0)
	addressesExpanded := core.NewSignal(cx, false)
	generalCtrl := core.NewSignal[*roomGeneralController](cx, nil)
	var scrollRef core.Ref

	getDetails := func() *matrix.RoomDetails {
		return a.detailsData.Get()
	}

	cx.Effect(func() {
		rid := a.detailsRoom.Get()
		scrollProgress.Set(0)
		confirmLeave.Set(false)
		addressesExpanded.Set(false)
		if rid == "" {
			generalCtrl.Set(nil)
		}
	})

	refreshDetails := func() {
		if a.matrix == nil {
			return
		}
		if rid := a.detailsRoom.Get(); rid != "" {
			a.detailsData.Set(a.matrix.GetRoomDetails(context.Background(), rid))
		}
	}

	copyValue := func(label, val string) {
		if val == "" {
			return
		}
		cx.SetClipboard(val)
		a.showToast("Copied " + label)
	}

	closePopup := func() {
		confirmLeave.Set(false)
		leaving.Set(false)
		scrollProgress.Set(0)
		a.detailsRoom.Set("")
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
					a.showToast("Could not leave: " + err.Error())
					return
				}
				a.detailsRoom.Set("")
				if isSpace {
					a.showToast("Left space " + name)
				} else {
					a.showToast("Left room " + name)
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
		Label:     "Details",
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
											func() id.ContentURIString { return d.AvatarMXC },
											func() string { return d.Abbr },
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
											Content:  d.Name,
											MaxLines: 1,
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
							generalCtrl.Set(nil)
							return core.View{
								Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										Content: "No details available.",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
										},
									},
								},
							}
						}

						rs := a.buildRoomSettingsSections(cx, d, refreshDetails, copyValue, func(ctrl roomGeneralController) {
							c := ctrl
							generalCtrl.Set(&c)
						})

						var sections []core.Node

						// 1. Hero header: avatar + name + primary subtitle + compact stats
						var avatarNode core.Node
						if d.IsSpace {
							avatarNode = a.adwAvatar(
								cx,
								func() id.ContentURIString { return d.AvatarMXC },
								func() string { return d.Abbr },
								func() int { return d.ColorIndex },
								56, 14, 20,
							)
						} else {
							avatarNode = a.adwAvatarWithPresence(
								cx,
								func() id.UserID { return d.DMUserID },
								func() id.ContentURIString { return d.AvatarMXC },
								func() string { return d.Abbr },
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
							primarySub = "Space"
						default:
							primarySub = "Room"
						}

						roomIDForMembers := d.ID
						openMembers := func() {
							closePopup()
							if a.selectedRoom.Get() != roomIDForMembers {
								a.selectRoom(roomIDForMembers)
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
								if d.ChildRooms == 1 {
									stats = append(stats, "1 room")
								} else {
									stats = append(stats, fmt.Sprintf("%d rooms", d.ChildRooms))
								}
							}
							if d.ChildSpaces > 0 {
								if d.ChildSpaces == 1 {
									stats = append(stats, "1 sub-space")
								} else {
									stats = append(stats, fmt.Sprintf("%d sub-spaces", d.ChildSpaces))
								}
							}
						}
						if len(memberItems) == 0 && d.JoinedMembers > 0 {
							if d.JoinedMembers == 1 {
								stats = append(stats, "1 member")
							} else {
								stats = append(stats, fmt.Sprintf("%d members", d.JoinedMembers))
							}
						}
						if !d.IsSpace && d.IsEncrypted {
							stats = append(stats, "Encrypted")
						}

						heroMeta := []core.Node{
							core.Text{
								Content:    d.Name,
								Selectable: core.SelectableOn,
								MaxLines:   2,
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
									TestID:  "details-hero-members",
									Label:   "View members",
									Tooltip: a.tooltip("View members"),
									Role:    core.RoleButton,
									OnPress: func(core.PressEvent) { openMembers() },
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
							msg := d.TombstoneBody
							if msg == "" {
								msg = "This room has been upgraded."
							}
							tombChildren := []core.Node{
								core.Text{
									Content: msg,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, Color: a.palette().Text}
									},
								},
							}
							if d.TombstoneReplacement != "" {
								rep := d.TombstoneReplacement
								tombChildren = append(tombChildren, a.adwCompactButton(cx, func() string { return "Open New Room" }, adwButtonRegular, func() {
									closePopup()
									a.selectRoom(rep)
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
								sections = append(sections, a.adwPreferencesGroup(cx, "About", "",
									core.View{
										Style: core.Style{Padding: edgesXY(14, 12)},
										Children: []core.Node{
											textview.TextView{
												Document: doc,
												CustomSpan: func(c textview.Custom) core.Span {
													return a.linkCustomSpan(cx, c, nil, nil)
												},
												Selectable:  true,
												OpenLinks:   true,
												Highlighter: highlighter,
												StyleOf: func(part textview.Part) core.Style {
													return a.messageTextViewStyle(part, nil)
												},
											},
										},
									},
								))
							}
						}

						if !d.IsSpace {
							sections = append(sections, a.adwPreferencesGroup(cx, "Notifications", "", a.adwRoomNotifyRows(cx, d.ID)...))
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
												Content: "Primary",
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
									actions = append(actions, a.adwIconButton(cx, lucide.Star, "Set as primary address", nil, func() {
										rs.setPrimaryAlias(al)
									}))
								}
								actions = append(actions, a.adwIconButton(cx, lucide.Copy, "Copy address", nil, func() {
									copyValue("address", alStr)
								}))
								if rs.removeAlias != nil {
									al := item.alias
									actions = append(actions, a.adwIconButton(cx, lucide.Trash, "Remove address", nil, func() {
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
								toggleTitle := fmt.Sprintf("Show %d more addresses", moreCount)
								chevron := lucide.ChevronDown()
								if moreCount == 1 {
									toggleTitle = "Show 1 more address"
								}
								if expanded {
									toggleTitle = "Show fewer addresses"
									chevron = lucide.ChevronUp()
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
											Content: toggleTitle,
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
						idLabel := "Room ID"
						if d.IsSpace {
							idLabel = "Space ID"
						}
						idStr := string(d.ID)
						idRows = append(idRows, a.adwMonoActionRow(
							cx,
							idLabel,
							func() string { return idStr },
							a.adwIconButton(cx, lucide.Copy, "Copy ID", nil, func() {
								copyValue("ID", idStr)
							}),
							nil,
						))
						if !d.IsSpace && (len(d.ParentSpaceIDs) > 0 || len(d.ParentSpaces) > 0) {
							if len(d.ParentSpaceIDs) > 0 {
								pills := make([]core.Node, 0, len(d.ParentSpaceIDs))
								for _, sid := range d.ParentSpaceIDs {
									spaceID := sid
									pills = append(pills, a.adwRoomPill(cx, adwRoomPillOptions{
										Target: func() string { return string(spaceID) },
									}))
								}
								idRows = append(idRows, a.adwActionRow(
									cx,
									"Spaces",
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
								idRows = append(idRows, a.adwActionRow(
									cx,
									"Spaces",
									func() string { return parentText },
									nil,
									nil,
								))
							}
						}
						sections = append(sections, a.adwPreferencesGroup(cx, "Addresses", "", idRows...))

						// 6. Access & Privacy (interactive controls first, deduplicated with read-only fields)
						var accessRows []core.Node
						if rs.joinRuleRow != nil {
							accessRows = append(accessRows, rs.joinRuleRow)
						} else if d.JoinRule != "" {
							jr := d.JoinRule
							accessRows = append(accessRows, a.adwActionRow(cx, "Who Can Join", func() string { return formatJoinRuleLabel(locales.For(cx), jr) }, nil, nil))
						}
						if rs.directoryRow != nil {
							accessRows = append(accessRows, rs.directoryRow)
						}
						if !d.IsSpace {
							isEnc := d.IsEncrypted
							alg := d.EncryptionAlg
							accessRows = append(accessRows, a.adwActionRow(cx, "Encryption", func() string {
								if !isEnc {
									return "Not encrypted"
								}
								return formatEncryptionLabel(locales.For(cx), alg)
							}, nil, nil))
						}
						if d.HistoryVisibility != "" {
							hv := d.HistoryVisibility
							accessRows = append(accessRows, a.adwActionRow(cx, "History Visibility", func() string { return formatHistoryVisibilityLabel(locales.For(cx), hv) }, nil, nil))
						}
						if ga := d.GuestAccess; ga != "" && formatGuestAccessLabel(locales.For(cx), ga) != "" {
							accessRows = append(accessRows, a.adwActionRow(cx, "Guest Access", func() string { return formatGuestAccessLabel(locales.For(cx), ga) }, nil, nil))
						}
						if d.HasFederateFlag {
							fedText := "Enabled"
							if !d.Federated {
								fedText = "Disabled (local server only)"
							}
							accessRows = append(accessRows, a.adwActionRow(cx, "Federation", func() string { return fedText }, nil, nil))
						}
						if len(accessRows) > 0 {
							sections = append(sections, a.adwPreferencesGroup(cx, "Access & Privacy", "", accessRows...))
						}

						// 7. Custom emoji & sticker packs published in this room
						if a.matrix != nil && !d.IsSpace {
							if packs := a.matrix.GetRoomEmotePacks(context.Background(), d.ID); len(packs) > 0 {
								roomID := d.ID
								packRows := make([]core.Node, 0, len(packs))
								for _, pk := range packs {
									pack := pk
									watched := core.NewSignal(cx, pack.Watched)
									toggling := core.NewSignal(cx, false)
									sub := fmt.Sprintf("%d items", pack.Count)
									if pack.Count == 1 {
										sub = "1 item"
									}
									avatarMXC := pack.AvatarMXC
									previewRes := core.NewResource(
										cx,
										func() (id.ContentURIString, bool) {
											if a.matrix == nil || avatarMXC == "" {
												return "", false
											}
											if a.matrix.Media().PeekImage(avatarMXC, stickerThumbMaxEdge) != nil {
												return "", false
											}
											return avatarMXC, true
										},
										func(ctx context.Context, mxc id.ContentURIString, _ core.ResourceInfo) (*image.RGBA, error) {
											return a.matrix.Media().FetchImage(ctx, mxc, nil, stickerThumbMaxEdge)
										},
									)
									previewPixels := func() *image.RGBA {
										if a.matrix == nil || avatarMXC == "" {
											return nil
										}
										if rgba := a.matrix.Media().PeekImage(avatarMXC, stickerThumbMaxEdge); rgba != nil {
											return rgba
										}
										if got, ok := previewRes.Get(); ok && got != nil {
											return got
										}
										return nil
									}
									packPreview := core.View{
										StyleFunc: func() core.Style {
											bg := core.Transparent
											if previewPixels() == nil {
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
											core.Show{
												When: func() bool { return previewPixels() != nil },
												Then: func(*core.Scope) core.Node {
													return core.Image{
														SourceFunc: func() core.ImageSource {
															rgba := previewPixels()
															if rgba == nil {
																return core.ImageSource{}
															}
															return core.ImageSource{Pixels: rgba, Version: 1}
														},
														ResizeMode: core.Contain,
														Style: core.Style{
															Width:  core.Pt(36),
															Height: core.Pt(36),
														},
													}
												},
												Else: func(*core.Scope) core.Node {
													return core.Show{
														When: previewRes.Loading,
														Then: func(*core.Scope) core.Node {
															return nsui.Spinner{
																Size:      14,
																LineWidth: 1.8,
																Tint:      func() core.Color { return a.palette().Overlay1 },
															}
														},
														Else: func(*core.Scope) core.Node {
															return core.Icon{
																SVG: lucide.Sticker(),
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 18, Color: a.palette().Subtext0}
																},
															}
														},
													}
												},
											},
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
													a.showToast("Could not update pack: " + err.Error())
													return
												}
												watched.Set(next)
												if next {
													a.showToast("Loaded " + pack.Name)
												} else {
													a.showToast("Unloaded " + pack.Name)
												}
											})
										}()
									}
									packRows = append(packRows, a.adwActionRowWithPrefix(
										cx,
										packPreview,
										pack.Name,
										func() string {
											if watched.Get() {
												return sub + " · Loaded"
											}
											return sub
										},
										core.Show{
											When: watched.Get,
											Then: func(c *core.Scope) core.Node {
												return a.adwCompactButton(c, func() string {
													if toggling.Get() {
														return "Unloading..."
													}
													return "Unload"
												}, adwButtonDestructive, togglePack)
											},
											Else: func(c *core.Scope) core.Node {
												return a.adwCompactButton(c, func() string {
													if toggling.Get() {
														return "Loading..."
													}
													return "Load"
												}, adwButtonRegular, togglePack)
											},
										},
										nil,
									))
								}
								sections = append(sections, a.adwPreferencesGroup(cx, "Custom Emoji Packs", "", packRows...))
							}
						}

						// 8. Technical & Membership Details (with inline Room Version upgrade when permitted)
						var metaRows []core.Node
						if d.HasYourRole {
							pl := d.YourPowerLevel
							metaRows = append(metaRows, a.adwActionRow(cx, "Your Role", func() string { return formatPowerLevelRole(locales.For(cx), pl) }, nil, nil))
						}
						if d.JoinedMembers > 0 || d.InvitedMembers > 0 {
							memText := fmt.Sprintf("%d joined", d.JoinedMembers)
							if d.InvitedMembers > 0 {
								memText = fmt.Sprintf("%d joined, %d invited", d.JoinedMembers, d.InvitedMembers)
							}
							metaRows = append(metaRows, a.adwActionRow(
								cx,
								"Members",
								func() string { return memText },
								a.adwIconButton(cx, lucide.Users, "View members", nil, openMembers),
								openMembers,
							))
						}
						if d.Creator != "" {
							creatorID := d.Creator
							creatorName := d.CreatorName
							creatorMXC := d.CreatorAvatarMXC
							roomID := d.ID
							metaRows = append(metaRows, a.adwActionRow(
								cx,
								"Creator",
								nil,
								a.adwUserPill(cx, adwUserPillOptions{
									UserID:       func() id.UserID { return creatorID },
									RoomID:       func() id.RoomID { return roomID },
									FallbackName: func() string { return creatorName },
									FallbackMXC:  func() id.ContentURIString { return creatorMXC },
									LabelPrefix:  "Creator ",
									TestID:       "details-creator-pill",
								}),
								nil,
							))
						}
						if !d.CreatedAt.IsZero() {
							created := d.CreatedAt.Local().Format("Jan 2, 2006")
							metaRows = append(metaRows, a.adwActionRow(cx, "Created", func() string { return created }, nil, nil))
						}
						if d.RoomVersion != "" || rs.upgradeButton != nil {
							curVer := d.RoomVersion
							if curVer == "" {
								curVer = "Unknown"
							}
							ver := "Version " + curVer
							metaRows = append(metaRows, a.adwActionRow(cx, "Room Version", func() string { return ver }, rs.upgradeButton, nil))
						}
						if len(metaRows) > 0 {
							sections = append(sections, a.adwPreferencesGroup(cx, "Details", "", metaRows...))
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
			a.adwCompactButton(cx, func() string {
				if leaving.Get() {
					return "Leaving..."
				}
				if confirmLeave.Get() {
					return "Confirm Leave"
				}
				if d := getDetails(); d != nil && d.IsSpace {
					return "Leave Space"
				}
				return "Leave Room"
			}, adwButtonDestructive, doLeave),
			core.Show{
				When: confirmLeave.Get,
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonRegular, func() {
						confirmLeave.Set(false)
					})
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{
				When: func() bool {
					ctrl := generalCtrl.Get()
					return ctrl != nil && ctrl.canSave != nil && ctrl.canSave()
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						OnPress: func(core.PressEvent) {
							if ctrl := generalCtrl.Get(); ctrl != nil && ctrl.hasChanges != nil && ctrl.hasChanges() && ctrl.save != nil {
								ctrl.save()
							}
						},
						StyleFunc: func() core.Style {
							p := a.palette()
							ctrl := generalCtrl.Get()
							dirty := ctrl != nil && ctrl.hasChanges != nil && ctrl.hasChanges()
							st := core.Style{
								Height:         core.Pt(34),
								Padding:        edgesXY(16, 0),
								CornerRadius:   8,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
							if dirty {
								st.Background = p.Blue
								st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
							} else {
								st.Background = p.HoverBG
							}
							return st
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if ctrl := generalCtrl.Get(); ctrl != nil && ctrl.saving != nil && ctrl.saving() {
										return "Saving..."
									}
									return "Save Changes"
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									ctrl := generalCtrl.Get()
									dirty := ctrl != nil && ctrl.hasChanges != nil && ctrl.hasChanges()
									c := p.Subtext0
									if dirty {
										c = p.AccentFG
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
				},
			},
		},
	})
}

// isSelfUser reports whether uid matches the currently signed-in account.
func (a *App) isSelfUser(uid id.UserID) bool {
	if uid == "" || a.store == nil {
		return false
	}
	var self id.UserID
	a.store.WithRLock(func(st *state.Store) {
		self = st.Account.UserID
	})
	return self != "" && self == uid
}

// mentionUser inserts a Matrix user ID mention into the active composer.
func (a *App) mentionUser(uid id.UserID) {
	if uid == "" {
		return
	}
	cur := a.composerText.Get()
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	a.composerText.Set(cur + string(uid) + " ")
}

// startDirectChat opens an existing DM with uid or creates a new one.
func (a *App) startDirectChat(cx *core.Scope, uid id.UserID) {
	if uid == "" || a.isSelfUser(uid) || a.matrix == nil {
		return
	}
	var existing id.RoomID
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			for rid, r := range st.Rooms {
				if r.DMUserID == uid {
					existing = rid
					break
				}
			}
		})
	}
	if existing != "" {
		a.selectRoom(existing)
		return
	}
	a.showToast("Starting direct chat...")
	go func() {
		rid, err := a.matrix.OpenOrCreateDM(context.Background(), uid)
		cx.Post(func() {
			if err != nil {
				a.showToast("Could not start chat: " + err.Error())
				return
			}
			a.selectRoom(rid)
		})
	}()
}

func (a *App) openUserDetails(cx *core.Scope, userID id.UserID, roomID id.RoomID) {
	if userID == "" || a.userDetailsID == nil {
		return
	}
	if a.rightPopup != nil && a.rightPopup.Get() != "" {
		a.rightPopup.Set("")
	}
	a.userDetailsID.Set(userID)
	if a.matrix == nil {
		a.userDetailsData.Set(nil)
		return
	}
	d := a.matrix.GetUserDetails(context.Background(), userID, roomID)
	a.userDetailsData.Set(d)
}

func (a *App) userDetailsDialog(cx *core.Scope) core.Node {
	startingDM := core.NewSignal(cx, false)
	encInfo := core.NewSignal[*matrix.UserEncryptionInfo](cx, nil)
	encUser := core.NewSignal[id.UserID](cx, "")
	encLoading := core.NewSignal(cx, false)
	resettingTOFU := core.NewSignal(cx, false)
	devicesExpanded := core.NewSignal(cx, false)
	scrollProgress := core.NewSignal[float32](cx, 0)
	var scrollRef core.Ref

	getUser := func() *matrix.UserDetails {
		return a.userDetailsData.Get()
	}

	cx.Effect(func() {
		uid := a.userDetailsID.Get()
		scrollProgress.Set(0)
		devicesExpanded.Set(false)
		if uid == "" || a.matrix == nil {
			encInfo.Set(nil)
			encUser.Set("")
			encLoading.Set(false)
			return
		}
		if encUser.GetUntracked() == uid {
			return
		}
		encUser.Set(uid)
		encInfo.Set(nil)
		encLoading.Set(true)
		go func() {
			info, err := a.matrix.GetUserEncryptionInfo(context.Background(), uid)
			cx.Post(func() {
				if a.userDetailsID.GetUntracked() != uid {
					return
				}
				encLoading.Set(false)
				if err == nil {
					encInfo.Set(info)
				}
			})
		}()
	})

	closePopup := func() {
		startingDM.Set(false)
		resettingTOFU.Set(false)
		devicesExpanded.Set(false)
		scrollProgress.Set(0)
		a.userDetailsID.Set("")
	}

	mentionUser := func() {
		d := getUser()
		if d == nil {
			return
		}
		mention := string(d.UserID)
		cur := a.composerText.Get()
		if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
			cur += " "
		}
		a.composerText.Set(cur + mention + " ")
		closePopup()
	}

	openDM := func() {
		d := getUser()
		if d == nil || d.IsSelf || a.matrix == nil || startingDM.Get() {
			return
		}
		if d.ExistingDM != "" {
			rid := d.ExistingDM
			closePopup()
			a.selectRoom(rid)
			return
		}
		startingDM.Set(true)
		uid := d.UserID
		go func() {
			rid, err := a.matrix.OpenOrCreateDM(context.Background(), uid)
			cx.Post(func() {
				startingDM.Set(false)
				if err != nil {
					a.showToast("Could not start chat: " + err.Error())
					return
				}
				closePopup()
				a.selectRoom(rid)
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.userDetailsID.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		Label:     "User Details",
		Width:     420,
		Height:    480,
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
						d := getUser()
						if d == nil {
							return core.View{}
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
											func() id.ContentURIString { return d.AvatarMXC },
											func() string { return d.Abbr },
											func() int { return d.ColorIndex },
											28, 999, 11,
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
											Content:  d.DisplayName,
											MaxLines: 1,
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
						d := getUser()
						if d == nil {
							return core.View{
								Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										Content: "No user details available.",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
										},
									},
								},
							}
						}

						heroMeta := []core.Node{
							core.Text{
								Content:    d.DisplayName,
								Selectable: core.SelectableOn,
								MaxLines:   2,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   17,
										FontWeight: core.FontWeightBold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								Content:    string(d.UserID),
								Selectable: core.SelectableOn,
								MaxLines:   1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   12.5,
										Color:      a.palette().Subtext0,
									}
								},
							},
						}

						presenceLabel := ""
						switch a.userPresence(d.UserID) {
						case state.PresenceOnline:
							presenceLabel = "Online"
						case state.PresenceUnavailable:
							presenceLabel = "Idle"
						case state.PresenceOffline:
							presenceLabel = "Offline"
						}
						if presenceLabel != "" {
							uid := d.UserID
							heroMeta = append(heroMeta, core.Text{
								ContentFunc: func() string {
									switch a.userPresence(uid) {
									case state.PresenceOnline:
										return "Online"
									case state.PresenceUnavailable:
										return "Idle"
									case state.PresenceOffline:
										return "Offline"
									default:
										return ""
									}
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext0
									switch a.userPresence(uid) {
									case state.PresenceOnline:
										c = p.Green
									case state.PresenceUnavailable:
										c = p.Yellow
									}
									return core.Style{
										FontSize:   12,
										FontWeight: core.FontWeightMedium,
										Color:      c,
									}
								},
							})
						}

						uidStr := string(d.UserID)
						rows := []core.Node{
							a.adwMonoActionRow(
								cx,
								"User ID",
								func() string { return uidStr },
								a.adwIconButton(cx, lucide.Copy, "Copy user ID", nil, func() {
									cx.SetClipboard(uidStr)
									a.showToast("Copied user ID")
								}),
								nil,
							),
						}
						if d.HasRoomRole {
							pl := d.PowerLevel
							rows = append(rows, a.adwActionRow(cx, "Role in Room", func() string { return formatPowerLevelRole(locales.For(cx), pl) }, nil, nil))
						}
						if d.SharedRooms > 0 {
							sharedText := fmt.Sprintf("%d rooms", d.SharedRooms)
							if d.SharedRooms == 1 {
								sharedText = "1 room"
							}
							rows = append(rows, a.adwActionRow(cx, "Shared Rooms", func() string { return sharedText }, nil, nil))
						}

						groups := []core.Node{
							core.View{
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
										Children: []core.Node{
											a.adwAvatarWithPresence(
												cx,
												func() id.UserID { return d.UserID },
												func() id.ContentURIString { return d.AvatarMXC },
												func() string { return d.Abbr },
												func() int { return d.ColorIndex },
												56, 20,
												func() core.Color { return a.palette().SidebarBG },
											),
										},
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
							},
							a.adwPreferencesGroup(cx, "Profile", "", rows...),
						}

						// Power-level gated moderation controls when viewing another member in a room.
						if d.RoomID != "" && !d.IsSelf && a.matrix != nil {
							caps := a.roomModerationCaps(d.RoomID)
							var modRows []core.Node
							if caps.CanChangeUserLevel(d.PowerLevel) {
								type roleChoice struct {
									label string
									level int
								}
								choices := []roleChoice{
									{label: "Member", level: 0},
									{label: "Moderator", level: 50},
									{label: "Admin", level: 100},
								}
								roleBtns := make([]core.Node, 0, len(choices))
								for _, ch := range choices {
									choice := ch
									if choice.level > caps.OwnPowerLevel {
										continue
									}
									active := (choice.level == 0 && d.PowerLevel < 50) ||
										(choice.level == 50 && d.PowerLevel >= 50 && d.PowerLevel < 100) ||
										(choice.level == 100 && d.PowerLevel >= 100)
									roleBtns = append(roleBtns, core.View{
										OnPress: func(core.PressEvent) {
											if active || a.matrix == nil {
												return
											}
											rid, uid := d.RoomID, d.UserID
											go func() {
												err := a.matrix.SetMemberPowerLevel(context.Background(), rid, uid, choice.level)
												cx.Post(func() {
													if err != nil {
														a.showToast("Could not update role: " + err.Error())
														return
													}
													a.showToast(fmt.Sprintf("Set %s to %s", d.DisplayName, choice.label))
													a.userDetailsData.Set(a.matrix.GetUserDetails(context.Background(), uid, rid))
												})
											}()
										},
										StyleFunc: func() core.Style {
											p := a.palette()
											bg := p.HoverBG
											fg := p.Subtext1
											if active {
												bg = p.ActiveBG
												fg = p.Text
											}
											return core.Style{
												Padding:      edgesXY(10, 5),
												CornerRadius: 6,
												Background:   bg,
												Hover:        &core.Style{Background: p.ActiveBG},
												Color:        fg,
											}
										},
										Children: []core.Node{
											core.Text{
												Content: choice.label,
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Subtext1
													w := core.FontWeightMedium
													if active {
														c = p.Text
														w = core.FontWeightBold
													}
													return core.Style{FontSize: 12, FontWeight: w, Color: c}
												},
											},
										},
									})
								}
								modRows = append(modRows, core.View{
									Style: core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Gap:            8,
										Padding:        edgesXY(14, 10),
									},
									Children: []core.Node{
										core.Text{
											Content: "Role",
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
											},
										},
										core.View{
											Style:    core.Style{Direction: core.Row, Gap: 4},
											Children: roleBtns,
										},
									},
								})
							}
							if caps.CanKickUser(d.PowerLevel) {
								modRows = append(modRows, a.adwActionRow(
									cx,
									"Kick from Room",
									func() string { return "Remove this member from the room" },
									adwRowTrailingIcon(core.Icon{
										SVG: lucide.UserMinus(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Subtext0}
										},
									}),
									func() { a.openModerationConfirm(d.RoomID, d.UserID, d.DisplayName, "kick") },
								))
							}
							if caps.CanBanUser(d.PowerLevel) {
								modRows = append(modRows, a.adwActionRow(
									cx,
									"Ban from Room",
									func() string { return "Remove and prevent from rejoining" },
									adwRowTrailingIcon(core.Icon{
										SVG: lucide.Ban(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Red}
										},
									}),
									func() { a.openModerationConfirm(d.RoomID, d.UserID, d.DisplayName, "ban") },
								))
							}
							if len(modRows) > 0 {
								groups = append(groups, a.adwPreferencesGroup(cx, "Moderation", "", modRows...))
							}
						}

						// Encryption & TOFU security section
						if a.matrix != nil {
							groups = append(groups, core.Dynamic(func(cx *core.Scope) core.Node {
								if encLoading.Get() {
									return a.adwPreferencesGroup(cx, "Encryption & Security", "",
										a.adwActionRow(cx, "Verification Status", func() string { return "Checking devices..." }, nil, nil),
									)
								}
								enc := encInfo.Get()
								if enc == nil {
									return core.View{}
								}
								statusLabel := "Unverified"
								switch {
								case enc.KeyChanged:
									statusLabel = "Identity key changed"
								case enc.UserTrusted:
									statusLabel = "Verified"
								case enc.MasterKey != "":
									statusLabel = "Trusted (TOFU)"
								}
								var secRows []core.Node
								secRows = append(secRows, a.adwActionRow(
									cx,
									"Identity Status",
									func() string { return statusLabel },
									adwRowTrailingIcon(core.Icon{
										SVG: func() *core.SVG {
											if enc.KeyChanged {
												return lucide.ShieldAlert()
											}
											if enc.UserTrusted || enc.MasterKey != "" {
												return lucide.ShieldCheck()
											}
											return lucide.Shield()
										}(),
										StyleFunc: func() core.Style {
											p := a.palette()
											c := p.Subtext0
											if enc.KeyChanged {
												c = p.Red
											} else if enc.UserTrusted {
												c = p.Green
											}
											return core.Style{FontSize: 16, Color: c}
										},
									}),
									nil,
								))
								if enc.MasterKey != "" {
									mk := enc.MasterKey
									secRows = append(secRows, a.adwMonoActionRow(
										cx,
										"Master Key",
										func() string { return mk },
										a.adwIconButton(cx, lucide.Copy, "Copy master key", nil, func() {
											cx.SetClipboard(mk)
											a.showToast("Copied master key")
										}),
										nil,
									))
								}
								if enc.KeyChanged {
									uid := d.UserID
									mk := enc.MasterKey
									secRows = append(secRows, a.adwActionRow(
										cx,
										"Identity Key Changed",
										func() string { return "Reset trust if you verified this user's new key" },
										a.adwCompactButton(cx, func() string {
											if resettingTOFU.Get() {
												return "Resetting..."
											}
											return "Trust New Key"
										}, adwButtonDestructive, func() {
											if resettingTOFU.Get() || a.matrix == nil {
												return
											}
											resettingTOFU.Set(true)
											go func() {
												updated, err := a.matrix.ResetUserMasterKeyTOFU(context.Background(), uid, mk)
												cx.Post(func() {
													resettingTOFU.Set(false)
													if err != nil {
														a.showToast("Could not reset key trust: " + err.Error())
														return
													}
													encInfo.Set(updated)
													a.showToast("Trusted updated identity key")
												})
											}()
										}),
										nil,
									))
								}
								if len(enc.Devices) > 0 {
									verifiedCount := 0
									for _, dev := range enc.Devices {
										if dev.Verified {
											verifiedCount++
										}
									}
									devSummary := fmt.Sprintf("%d of %d devices verified", verifiedCount, len(enc.Devices))
									expanded := devicesExpanded.Get()
									chevronSVG := lucide.ChevronDown()
									if expanded {
										chevronSVG = lucide.ChevronUp()
									}
									secRows = append(secRows, a.adwActionRow(
										cx,
										"Devices",
										func() string { return devSummary },
										adwRowTrailingIcon(core.Icon{
											SVG: chevronSVG,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 16, Color: a.palette().Subtext0}
											},
										}),
										func() {
											devicesExpanded.Set(!devicesExpanded.GetUntracked())
										},
									))
									if expanded {
										for _, dev := range enc.Devices {
											devSub := fmt.Sprintf("%s · %s", dev.DeviceID, dev.TrustLabel)
											secRows = append(secRows, a.adwMonoActionRow(
												cx,
												dev.Name,
												func() string { return devSub },
												adwRowTrailingIcon(core.Icon{
													SVG: func() *core.SVG {
														if dev.Verified {
															return lucide.ShieldCheck()
														}
														return lucide.ShieldAlert()
													}(),
													StyleFunc: func() core.Style {
														p := a.palette()
														c := p.Overlay1
														if dev.Verified {
															c = p.Green
														}
														return core.Style{FontSize: 15, Color: c}
													},
												}),
												nil,
											))
										}
									}
								}
								return a.adwPreferencesGroup(cx, "Encryption & Security", "", secRows...)
							}))
						}

						return core.View{
							Style:    core.Style{Padding: core.Edges{Left: 16, Top: 2, Right: 16, Bottom: 16}, Gap: 16},
							Children: groups,
						}
					}),
				},
			},
		},
		Footer: []core.Node{
			core.Show{
				When: func() bool { return a.selectedRoom.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return "Mention" }, adwButtonRegular, mentionUser)
				},
			},
			core.Show{
				When: func() bool {
					d := getUser()
					return d != nil && !d.IsSelf
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string {
						if startingDM.Get() {
							return "Starting..."
						}
						if d := getUser(); d != nil && d.ExistingDM != "" {
							return "Direct Message"
						}
						return "Start Direct Chat"
					}, adwButtonSuggested, openDM)
				},
			},
		},
	})
}
