// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// formatRoomSubtitle collapses multi-line room topics into a single line
// joined by " | " so the header bar subtitle never wraps across lines.
func formatRoomSubtitle(topic string) string {
	if topic == "" {
		return ""
	}
	normalized := strings.ReplaceAll(topic, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.ContainsRune(normalized, '\n') {
		return strings.TrimSpace(normalized)
	}
	rawLines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " | ")
}

func (a *App) chatPane(cx *core.Scope) core.Node {
	currentRoom := func() state.Room {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var out state.Room
		a.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[rid]; ok {
				out = *r
			}
		})
		return out
	}

	type timelineSnapshot struct {
		roomID id.RoomID
		rev    uint64
		msgs   []*state.Message
	}

	timelineMemo := core.NewMemoFunc(cx, func() timelineSnapshot {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		snap := timelineSnapshot{roomID: rid}
		a.store.WithRLock(func(st *state.Store) {
			snap.rev = st.TimelineRev[rid]
			snap.msgs = append([]*state.Message(nil), st.Timelines[rid]...)
		})
		return snap
	}, func(x, y timelineSnapshot) bool {
		return x.roomID == y.roomID && x.rev == y.rev
	})

	messagesFn := func() []*state.Message {
		return timelineMemo.Get().msgs
	}

	typingText := func() string {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var names []string
		a.store.WithRLock(func(st *state.Store) {
			names = append(names, st.Typing[rid]...)
		})
		switch len(names) {
		case 0:
			return ""
		case 1:
			return names[0] + " is typing..."
		case 2:
			return names[0] + " and " + names[1] + " are typing..."
		default:
			return "Several people are typing..."
		}
	}

	canSend := func() bool {
		rid := a.selectedRoom.Get()
		if rid == "" {
			return false
		}
		total, active, failed := a.roomUploadReadiness(rid)
		if active > 0 || failed > 0 {
			return false
		}
		return total > 0 || strings.TrimSpace(a.composerText.Get()) != ""
	}

	sendCurrent := func() {
		rid := a.selectedRoom.Get()
		text := strings.TrimSpace(a.composerText.Get())
		if rid == "" || a.matrix == nil {
			return
		}
		total, active, failed := a.roomUploadReadiness(rid)
		if failed > 0 {
			a.showToast("Remove or retry failed uploads first")
			return
		}
		if active > 0 {
			a.showToast("Wait for upload to finish")
			return
		}
		if text == "" && total == 0 {
			return
		}
		reply := a.replyTo.Get()
		uploads := a.takeRoomReadyUploads(cx, rid)
		a.composerText.Set("")
		a.replyTo.Set(nil)
		go func() {
			ctx := context.Background()
			switch len(uploads) {
			case 0:
				if err := a.matrix.SendText(ctx, rid, text, reply); err != nil {
					a.showToast("Failed to send: " + err.Error())
				}
			case 1:
				if err := a.matrix.SendMedia(ctx, rid, uploads[0].Content, text, reply); err != nil {
					a.showToast("Failed to send: " + err.Error())
				}
			default:
				for i, u := range uploads {
					var r *state.ReplyRef
					if i == 0 {
						r = reply
					}
					if err := a.matrix.SendMedia(ctx, rid, u.Content, "", r); err != nil {
						a.showToast("Failed to send: " + err.Error())
						return
					}
				}
				if text != "" {
					if err := a.matrix.SendText(ctx, rid, text, nil); err != nil {
						a.showToast("Failed to send: " + err.Error())
					}
				}
			}
		}()
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.palette().ViewBG,
			}
		},
		Children: []core.Node{
			// AdwHeaderBar for active room
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(48),
						FlexShrink:     core.NoShrink,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 12},
						Gap:            12,
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					// Left: Back button (compact) + Room avatar + title + lock + topic
					core.View{
						Style: core.Style{
							FlexGrow:   1,
							MinWidth:   core.Pt(0),
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        10,
						},
						Children: []core.Node{
							core.Show{
								When: a.isCompact,
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButton(cx, lucide.ArrowLeft, "Back to rooms", nil, func() {
										a.mobilePane.Set("rooms")
									})
								},
							},
							// Clickable room title area (avatar + title + lock + subtitle) -> Room Details
							core.View{
								Label: "Room details",
								OnPress: func(core.PressEvent) {
									if rid := a.selectedRoom.Get(); rid != "" {
										a.openDetails(cx, rid)
									}
								},
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:     1,
										MinWidth:     core.Pt(0),
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          10,
										Padding:      edgesXY(6, 4),
										CornerRadius: 8,
										Hover:        &core.Style{Background: a.palette().HoverBG},
									}
								},
								Children: []core.Node{
									a.adwAvatarWithPresence(
										cx,
										func() id.UserID { return currentRoom().DMUserID },
										func() id.ContentURIString { return currentRoom().AvatarMXC },
										func() string {
											if r := currentRoom(); r.Abbr != "" {
												return r.Abbr
											}
											return "#"
										},
										func() int { return currentRoom().ColorIndex },
										32, 13,
										func() core.Color { return a.palette().ViewBG },
									),
									core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if r := currentRoom(); r.Name != "" {
																return r.Name
															}
															return "Select a room"
														},
														MaxLines: 1,
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:   14.5,
																FontWeight: core.FontWeightBold,
																Color:      a.palette().Text,
															}
														},
													},
													core.Show{
														When: func() bool { return currentRoom().IsEncrypted },
														Then: func(cx *core.Scope) core.Node {
															return core.Icon{
																SVG: lucide.Lock(),
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 12.5, Color: a.palette().Green}
																},
															}
														},
													},
												},
											},
											core.Show{
												When: func() bool { return formatRoomSubtitle(currentRoom().Topic) != "" },
												Then: func(cx *core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string { return formatRoomSubtitle(currentRoom().Topic) },
														MaxLines:    1,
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
								},
							},
						},
					},

					// Right: Toolbar icons (Search, Members, Attachments — right sidebar when wide, popup when narrow)
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							a.adwIconButton(cx, lucide.Search, "Search messages", func() bool {
								return a.isRightPaneActive("search")
							}, func() {
								a.toggleRightPane("search")
							}),
							a.adwIconButton(cx, lucide.Users, "Members", func() bool {
								return a.isRightPaneActive("members")
							}, func() {
								a.toggleRightPane("members")
							}),
							a.adwIconButton(cx, lucide.Paperclip, "Attachments", func() bool {
								return a.isRightPaneActive("attachments")
							}, func() {
								a.toggleRightPane("attachments")
							}),
						},
					},
				},
			},

			// Virtualized Message Timeline (bottom-aligned like Telegram / Discord)
			core.List{
				Ref:           &a.chatListRef,
				Style:         core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinHeight: core.Pt(0), Padding: edgesXY(0, 10)},
				Alignment:     core.ListAlignEnd,
				EstimatedSize: 72,
				Count:         func() int { return len(messagesFn()) },
				Key: func(i int) any {
					list := messagesFn()
					if i < 0 || i >= len(list) {
						return i
					}
					if list[i].EventID != "" {
						return string(list[i].EventID)
					}
					return list[i].TransactionID
				},
				OnLoadMoreAtStart: func() {
					rid := a.selectedRoom.Get()
					if rid != "" && a.matrix != nil {
						go a.matrix.PaginateOlder(context.Background(), rid)
					}
				},
				LoadMoreAtStartThreshold: 1.5,
				Empty:                    a.adwStatusPage(cx, lucide.MessageCircle, "No Messages", "Messages in this room will appear here."),
				Row: func(cx *core.Scope, row core.ListRow) core.Node {
					return a.messageRow(cx, messagesFn, row)
				},
			},

			// Typing indicator strip
			core.Show{
				When: func() bool { return typingText() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexShrink: core.NoShrink, Padding: core.Edges{Left: 22, Top: 2, Right: 22, Bottom: 2}},
						Children: []core.Node{
							core.Text{
								ContentFunc: typingText,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: 12,
										Color:    a.palette().Subtext0,
									}
								},
							},
						},
					}
				},
			},

			// Composer (AdwCard style)
			core.View{
				Style: core.Style{
					FlexShrink: core.NoShrink,
					Padding:    core.Edges{Left: 18, Top: 6, Right: 18, Bottom: 16},
				},
				Children: []core.Node{
					// Reply banner
					core.Show{
						When: func() bool { return a.replyTo.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(14, 7),
										Background:     p.SidebarBG,
										BorderWidth:    1,
										BorderColor:    p.CardBorder,
										CornerRadii:    core.Corners{TopLeft: 12, TopRight: 12},
									}
								},
								Children: []core.Node{
									core.View{
										Label:   "Jump to replied message",
										Tooltip: a.tooltip("Jump to message"),
										OnPress: func(core.PressEvent) {
											if r := a.replyTo.Get(); r != nil && r.EventID != "" {
												a.jumpToMessage(a.selectedRoom.Get(), r.EventID)
											}
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:     1,
												MinWidth:     core.Pt(0),
												Padding:      edgesXY(6, 2),
												CornerRadius: 6,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: a.palette().HoverBG},
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													r := a.replyTo.Get()
													if r == nil {
														return ""
													}
													return "Replying to " + r.SenderName + ": " + r.Snippet
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow: 1,
														FontSize: 12.5,
														Color:    a.palette().Subtext0,
													}
												},
											},
										},
									},
									core.View{
										OnPress: func(core.PressEvent) { a.replyTo.Set(nil) },
										Style: core.Style{
											Width:          core.Pt(22),
											Height:         core.Pt(22),
											CornerRadius:   6,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Subtext0}
												},
											},
										},
									},
								},
							}
						},
					},

					// Main composer card
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							radii := core.Corners{TopLeft: 12, TopRight: 12, BottomLeft: 12, BottomRight: 12}
							if a.replyTo.Get() != nil {
								radii.TopLeft = 0
								radii.TopRight = 0
							}
							return core.Style{
								FlexShrink:  core.NoShrink,
								Background:  p.CardBG,
								BorderWidth: 1,
								BorderColor: p.CardBorder,
								CornerRadii: radii,
								Padding:     core.Edges{Left: 8, Top: 8, Right: 10, Bottom: 8},
								Gap:         8,
							}
						},
						Children: []core.Node{
							// Expanded upward area for active/pending file & image uploads
							a.composerUploadsTray(cx),
							// Upload button + Multiline input + bottom-anchored Send pill
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignEnd,
									Gap:        8,
								},
								Children: []core.Node{
									// Single Upload button (handles both images and files)
									core.View{
										Label:   "Upload",
										Tooltip: a.tooltip("Upload"),
										OnPress: func(core.PressEvent) { a.pickAndUploadFiles(cx) },
										StyleFunc: func() core.Style {
											p := a.palette()
											return core.Style{
												Width:          core.Pt(32),
												Height:         core.Pt(32),
												FlexShrink:     core.NoShrink,
												CornerRadius:   8,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Hover:          &core.Style{Background: p.HoverBG},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Upload(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 16, Color: a.palette().Subtext1}
												},
											},
										},
									},
									core.Input{
										Value:          a.composerText.Get,
										Multiline:      true,
										SubmitBehavior: core.SubmitBehaviorSubmit,
										ReturnKeyType:  core.ReturnKeySend,
										PlaceholderFunc: func() string {
											if r := currentRoom(); r.Name != "" {
												return "Message " + r.Name
											}
											return "Write a message"
										},
										OnChange: func(s string) {
											a.composerText.Set(s)
											if a.matrix != nil && a.selectedRoom.Get() != "" {
												a.matrix.SetTyping(context.Background(), a.selectedRoom.Get(), len(s) > 0)
											}
										},
										OnSubmit: func(string) { sendCurrent() },
										StyleFunc: func() core.Style {
											p := a.palette()
											return core.Style{
												FlexGrow:          1,
												FlexShrink:        core.Shrink(1),
												MinWidth:          core.Pt(0),
												MinHeight:         core.Pt(32),
												MaxHeight:         core.Pt(160),
												Padding:           core.Edges{Top: 6, Bottom: 6},
												FontSize:          14,
												LineHeight:        20,
												TextAlignVertical: core.TextAlignVerticalTop,
												Color:             p.Text,
												SelectionColor:    p.SelectionBG,
											}
										},
									},
									// Libadwaita .suggested-action pill Send button (anchored at bottom)
									core.View{
										Label:   "Send message",
										Tooltip: a.tooltip("Send message"),
										OnPress: func(core.PressEvent) { sendCurrent() },
										StyleFunc: func() core.Style {
											p := a.palette()
											bg := p.HoverBG
											if canSend() {
												bg = p.Blue
											}
											return core.Style{
												Height:         core.Pt(32),
												FlexShrink:     core.NoShrink,
												Padding:        edgesXY(14, 0),
												CornerRadius:   999,
												Background:     bg,
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Hover:          &core.Style{Opacity: core.Alpha(0.92)},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.SendHorizontal(),
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Overlay0
													if canSend() {
														c = p.AccentFG
													}
													return core.Style{FontSize: 14.5, Color: c}
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}
