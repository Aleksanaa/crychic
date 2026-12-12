// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/state"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

func (a *App) chatComposer(cx *core.Scope, cs *composerState, currentRoom func() state.Room, canSend func() bool, sendCurrent func(formatted bool)) core.Node {
	composerInputRef := new(core.Ref)
	composerFocused := core.NewSignal(cx, false)
	composing := core.NewSignal(cx, false)
	composerHeight := core.NewSignal(cx, composerMinH)
	emojiPickerOpen := core.NewSignal(cx, false)
	isFileDragging := func() bool { return a.fileDragOver != nil && a.fileDragOver.Get() }
	cx.Effect(func() {
		if cs.replyTo.Get() != nil || cs.editing.Get() != nil {
			cx.Post(func() {
				if cs.replyTo.GetUntracked() != nil || cs.editing.GetUntracked() != nil {
					composerInputRef.Focus()
				}
			})
		}
	})
	suggest := core.NewSuggest(cx, core.SuggestOptions{
		Triggers: []core.SuggestTrigger{
			{Text: "/", AtStart: true, AllowSpaces: true},
			{Text: "@"},
			{Text: "#"},
		},
	})
	cx.OnKeyWith("ctrl+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		if composerFocused.Get() {
			sendCurrent(false)
		}
	})
	// The composer keeps the focus while the user reads, so Page Up and Page
	// Down page the timeline from it instead of moving its caret.
	if cs.isMain() {
		pageKey := core.KeyOptions{When: core.KeyAlways, FocusWithin: composerInputRef, Repeat: true}
		cx.OnKeyWith("pageup", pageKey, func() { a.chatView.PageScroll(cx, -1) })
		cx.OnKeyWith("pagedown", pageKey, func() { a.chatView.PageScroll(cx, 1) })
	}
	cx.OnKey("ctrl+v", func() {
		if !cs.isMain() || a.threadPageOpen() || composerFocused.Get() || a.selectedRoom.Get() == "" {
			return
		}
		if a.createRoomOpen.Get() || a.globalSearchOpen.Get() || a.settingsOpen.Get() || a.deleteTarget.Get() != nil || a.forwardTarget.Get() != nil || a.saveEmojiTarget.Get() != nil || a.leaveRoomTarget.Get() != "" {
			return
		}
		a.pasteClipboardMediaIfPresent(cx, cs)
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: composerInputRef}, func() {
		if !composerFocused.Get() || suggest.Open() {
			return
		}
		if cs.editing.Get() != nil {
			cs.editing.Set(nil)
			cs.text.Set("")
			composerHeight.Set(composerMinH)
			return
		}
		if cs.replyTo.Get() != nil {
			cs.replyTo.Set(nil)
			return
		}
		if cs.isMain() {
			a.escapeChat()
		}
	})
	return core.View{
		TestID: "chat-composer",
		Style: core.Style{
			FlexShrink: core.NoShrink,
			Padding:    core.Edges{Left: 18, Top: 6, Right: 18, Bottom: 16},
		},
		Children: []core.Node{
			// Unified Libadwaita composer card (Drop zone + Reply/Edit banner + uploads + single-row bar)
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					bc := p.CardBorder
					if isFileDragging() || composerFocused.Get() {
						bc = p.Blue
					}
					return core.Style{
						FlexShrink:   core.NoShrink,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  bc,
						CornerRadius: 14,
						Overflow:     core.Hidden,
					}
				},
				Children: []core.Node{
					// Expanded drag-and-drop prompt when files are dragged into the window
					core.Show{
						When: isFileDragging,
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID: "composer-drop-zone",
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										MinHeight:      core.Pt(144),
										Padding:        edgesXY(20, 24),
										Gap:            8,
										Background:     p.SidebarBG,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Upload(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 26, Color: a.palette().Subtext1}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ChatDropTitle(cx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   15,
												FontWeight: core.FontWeightSemibold,
												Color:      a.palette().Text,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ChatDropDesc(cx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: 12.5,
												Color:    a.palette().Subtext0,
											}
										},
									},
								},
							}
						},
					},
					// Reply banner (seamlessly integrated with 1px bottom hairline)
					core.Show{
						When: func() bool { return cs.replyTo.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(12, 7),
										Background:     p.SidebarBG,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        6,
											FlexGrow:   1,
											MinWidth:   core.Pt(0),
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ChatReplyingTo(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.NoShrink,
														FontSize:   12.5,
														Color:      a.palette().Subtext0,
													}
												},
											},
											core.Show{
												When: func() bool {
													r := cs.replyTo.Get()
													return r != nil && r.Sender != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return a.adwUserPill(cx, adwUserPillOptions{
														UserID: func() id.UserID {
															if r := cs.replyTo.Get(); r != nil {
																return r.Sender
															}
															return ""
														},
														FallbackName: func() string {
															if r := cs.replyTo.Get(); r != nil {
																return formatReplySenderName(locales.For(cx), r)
															}
															return ""
														},
														FallbackAbbr: func() string {
															if r := cs.replyTo.Get(); r != nil {
																return r.SenderAbbr
															}
															return ""
														},
														FallbackMXC: func() id.ContentURIString {
															if r := cs.replyTo.Get(); r != nil {
																return r.SenderAvatarMXC
															}
															return ""
														},
														FallbackColor: func() int {
															if r := cs.replyTo.Get(); r != nil {
																return r.ColorIndex
															}
															return 0
														},
														LabelFormat: func(name string) string { return locales.ChatReplyingToLabel(cx, name) },
													})
												},
											},
											a.adwReplySnippetContextMenu(
												cx,
												core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
												core.View{
													LabelFunc: func() string { return locales.ChatJumpToReplied(cx) },
													Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
													OnPress: func(core.PressEvent) {
														if r := cs.replyTo.Get(); r != nil && r.EventID != "" {
															a.jumpToMessage(a.selectedRoom.Get(), r.EventID)
														}
													},
													StyleFunc: func() core.Style {
														return core.Style{
															Width:        core.Pct(100),
															Padding:      edgesXY(6, 2),
															CornerRadius: 6,
															Cursor:       core.CursorPointer,
															Hover:        &core.Style{Background: a.palette().HoverBG},
														}
													},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string {
																r := cs.replyTo.Get()
																if r == nil {
																	return ""
																}
																if target, ok := a.resolveReplyTargetMessage(a.selectedRoom.Get(), r); ok {
																	r = state.ReplyRefFromMessage(target)
																}
																return formatReplyRefSnippet(locales.For(cx), r)
															},
															MaxLines: 1,
															StyleFunc: func() core.Style {
																return core.Style{
																	FlexGrow: 1,
																	MinWidth: core.Pt(0),
																	FontSize: 12.5,
																	Color:    a.palette().Subtext0,
																}
															},
														},
													},
												},
												func() (*state.Message, bool) {
													return a.resolveReplyTargetMessage(a.selectedRoom.Get(), cs.replyTo.Get())
												},
											),
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatCancelReply(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatCancelReply(cx) }),
										OnPress:   func(core.PressEvent) { cs.replyTo.Set(nil) },
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(24),
												Height:         core.Pt(24),
												CornerRadius:   999,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.palette().HoverBG},
											}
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

					// Editing banner (seamlessly integrated with 1px bottom hairline)
					core.Show{
						When: func() bool { return cs.editing.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(12, 7),
										Background:     p.SidebarBG,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
									}
								},
								Children: []core.Node{
									core.View{
										LabelFunc: func() string { return locales.ChatJumpToEdited(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
										OnPress: func(core.PressEvent) {
											if e := cs.editing.Get(); e != nil && e.EventID != "" {
												a.jumpToMessage(a.selectedRoom.Get(), e.EventID)
											}
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:     1,
												MinWidth:     core.Pt(0),
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          6,
												Padding:      edgesXY(6, 2),
												CornerRadius: 6,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: a.palette().HoverBG},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Pencil(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Subtext0, FlexShrink: core.NoShrink}
												},
											},
											core.Text{
												ContentFunc: func() string {
													e := cs.editing.Get()
													if e == nil {
														return ""
													}
													return locales.ChatEditingMessage(cx, strings.ReplaceAll(strings.TrimSpace(e.OrigBody), "\n", " "))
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
										LabelFunc: func() string { return locales.ChatCancelEdit(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatCancelEditTooltip(cx) }),
										OnPress: func(core.PressEvent) {
											cs.editing.Set(nil)
											cs.text.Set("")
											composerHeight.Set(composerMinH)
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(24),
												Height:         core.Pt(24),
												CornerRadius:   999,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.palette().HoverBG},
											}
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

					// Expanded upward area for active/pending file & image uploads
					a.composerUploadsTray(cx, cs),

					a.composerLinkPreview(cx, cs),

					// Compact single-row bar: [Attach] [Multiline input] [Emoji] [Send]
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignEnd,
							Padding:    edgesXY(8, 6),
							Gap:        4,
						},
						Children: []core.Node{
							// Attach file or image (.flat circular)
							core.View{
								LabelFunc: func() string { return locales.UploadPickerButton(cx) },
								Tooltip:   a.tooltipFunc(func() string { return locales.ChatAttachTooltip(cx) }),
								OnPress:   func(core.PressEvent) { a.pickAndUploadFiles(cx, cs) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										FlexShrink:     core.NoShrink,
										CornerRadius:   999,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Paperclip(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 16, Color: a.palette().Subtext1}
										},
									},
								},
							},
							// Multiline message input
							core.Input{
								Ref:            composerInputRef,
								Value:          cs.text.Get,
								Suggest:        suggest,
								Multiline:      true,
								SubmitBehavior: core.SubmitBehaviorSubmit,
								ReturnKeyType:  core.ReturnKeySend,
								PlaceholderFunc: func() string {
									if !cs.isMain() {
										return locales.ThreadReplyPlaceholder(cx)
									}
									if r := currentRoom(); r.Name != "" {
										return locales.ChatMessagePlaceholder(cx, r.Name)
									}
									return locales.ChatWriteMessage(cx)
								},
								OnChange: func(s string) {
									a.noteInput()
									cs.text.Set(s)
									if s == "" {
										composerHeight.Set(composerMinH)
									}
									if a.matrix != nil && a.selectedRoom.Get() != "" {
										a.matrix.SetTyping(context.Background(), a.selectedRoom.Get(), len(s) > 0)
									}
								},
								OnContentSizeChange: func(sz core.Size) {
									if cs.text.Get() == "" {
										composerHeight.Set(composerMinH)
										return
									}
									composerHeight.Set(composerHeightForContent(sz.Height))
								},
								OnFocus:             func() { composerFocused.Set(true) },
								OnBlur:              func() { composerFocused.Set(false) },
								OnCompositionChange: func(c core.Composition) { composing.Set(c.Composing) },
								OnPaste:             func(pe core.PasteEvent) { a.handleComposerPaste(cx, cs, pe) },
								OnSubmit:            func(string) { sendCurrent(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									h := composerMinH
									if cs.text.Get() != "" {
										h = composerHeight.Get()
									}
									return core.Style{
										FlexGrow:          1,
										FlexShrink:        core.Shrink(1),
										MinWidth:          core.Pt(0),
										Height:            core.Pt(h),
										Padding:           core.Edges{Left: 4, Top: 6, Right: 4, Bottom: 6},
										FontSize:          14,
										LineHeight:        composerLineH,
										TextAlignVertical: core.TextAlignVerticalTop,
										Color:             p.Text,
										SelectionColor:    p.SelectionBG,
									}
								},
							},
							// Emojis & stickers picker (.flat circular, right-anchored)
							a.composerEmojiButton(cx, cs, emojiPickerOpen),
							// Circular Send / Save Edit button (.suggested-action when active, calm .flat when empty)
							core.View{
								LabelFunc: func() string {
									if cs.editing.Get() != nil {
										return locales.ChatSaveEdit(cx)
									}
									return locales.ChatSendMessage(cx)
								},
								Tooltip: a.tooltipFunc(func() string { return locales.ChatSendTooltip(cx) }),
								OnPress: func(core.PressEvent) { sendCurrent(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									active := canSend()
									st := core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										FlexShrink:     core.NoShrink,
										CornerRadius:   999,
										Background:     core.Transparent,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
									if active {
										st.Background = p.Blue
										st.Cursor = core.CursorPointer
										st.Hover = &core.Style{Opacity: core.Alpha(0.90)}
									}
									return st
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return cs.editing.Get() != nil },
										Then: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Check(),
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Overlay0
													if canSend() {
														c = p.AccentFG
													}
													return core.Style{FontSize: 15, Color: c}
												},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.SendHorizontal(),
												StyleFunc: func() core.Style {
													p := a.palette()
													c := p.Overlay0
													if canSend() {
														c = p.AccentFG
													}
													return core.Style{FontSize: 15, Color: c}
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
			// Up in an empty composer edits the newest own message. Bound only
			// while empty so it never steals caret movement from typed text.
			core.Show{When: func() bool {
				return composerFocused.Get() && !composing.Get() && cs.text.Get() == "" && cs.editing.Get() == nil
			}, Then: func(cx *core.Scope) core.Node {
				cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() {
					a.startEditMessage(cs, a.lastEditableMessage(a.selectedRoom.Get(), cs.threadRoot()))
				})
				return nil
			}},
			a.composerSuggestPopup(cx, suggest, func(trigger, query string) []composerSuggestItem {
				switch trigger {
				case "/":
					return a.slashSuggestItems(cx, a.selectedRoom.Get(), query)
				case "@":
					return a.mentionSuggestItems(a.selectedRoom.Get(), query)
				case "#":
					return a.roomSuggestItems(cx, query)
				default:
					return nil
				}
			}),
		},
	}
}
