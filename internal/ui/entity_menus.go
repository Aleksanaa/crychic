// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"crychic/internal/config"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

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
				a.showToast(locales.RoomFavUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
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

func (a *App) isServerNoticeRoom(roomID id.RoomID) bool {
	if roomID == "" || a.store == nil {
		return false
	}
	_ = a.rev.Get()
	var notice bool
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			notice = r.IsServerNotice
		}
	})
	return notice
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
				a.showToast(locales.RoomLowPrioUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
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

type pendingRoomNotify struct {
	level    state.RoomNotifyLevel
	inflight int
}

func (a *App) pendingRoomNotifyLevel(roomID id.RoomID) (state.RoomNotifyLevel, bool) {
	if a.roomNotifyRev != nil {
		_ = a.roomNotifyRev.Get()
	}
	if p, ok := a.roomNotifyPending[roomID]; ok && p.inflight > 0 {
		return p.level, true
	}
	return state.RoomNotifyDefault, false
}

func (a *App) roomNotifyLevel(roomID id.RoomID) state.RoomNotifyLevel {
	if roomID == "" || a.store == nil {
		return state.RoomNotifyDefault
	}
	if pending, ok := a.pendingRoomNotifyLevel(roomID); ok {
		return pending
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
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
	applyFn := a.setRoomNotifyLevelFn
	if applyFn == nil && a.matrix != nil {
		applyFn = a.matrix.SetRoomNotifyLevel
	}
	if applyFn == nil {
		a.store.WithLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				r.NotifyLevel = choice.level
			}
		})
		a.NotifyStateChanged()
		return
	}
	if a.roomNotifyPending == nil {
		a.roomNotifyPending = make(map[id.RoomID]pendingRoomNotify)
	}
	p := a.roomNotifyPending[roomID]
	p.level = choice.level
	p.inflight++
	a.roomNotifyPending[roomID] = p
	if a.roomNotifyRev != nil {
		a.roomNotifyRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	go func() {
		err := applyFn(context.Background(), roomID, choice.level)
		a.postToRoot(func(rootCx *core.Scope) {
			if cur, ok := a.roomNotifyPending[roomID]; ok {
				cur.inflight--
				if cur.inflight <= 0 {
					delete(a.roomNotifyPending, roomID)
				} else {
					a.roomNotifyPending[roomID] = cur
				}
				if a.roomNotifyRev != nil {
					a.roomNotifyRev.Update(func(n uint64) uint64 { return n + 1 })
				}
			}
			if err != nil {
				a.showToast(locales.RoomNotifyUpdateFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				return
			}
			a.showToast(locales.RoomNotifyToast(rootCx, choice.menu(rootCx)))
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
				a.showToast(locales.RoomReadUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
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
				return uid != "" && !a.isSelfUser(uid)
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Flag, func() string { return locales.ReportUser(cx) }, func() {
					a.openReportUser(userID())
				})
			},
		},
		core.Show{
			When: func() bool {
				uid := userID()
				return uid != "" && !a.isSelfUser(uid)
			},
			Then: func(cx *core.Scope) core.Node {
				ignored := func() bool { return a.isUserIgnored(userID()) }
				icon := func() *core.SVG {
					if ignored() {
						return lucide.Eye()
					}
					return lucide.EyeOff()
				}
				return a.adwContextMenuItemFunc(icon, func() string {
					if ignored() {
						return locales.UserUnignore(cx)
					}
					return locales.UserIgnore(cx)
				}, func() {
					uid := userID()
					if a.isUserIgnored(uid) {
						a.unignoreUser(cx, uid)
						return
					}
					a.openIgnoreUserConfirm(uid)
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
	LabelFormat   func(name string) string
	TestID        string
}

const (
	entityPillMaxWidth      = core.Points(160)
	entityPillTextMaxWidth  = core.Points(130)
	entityPillAvatarSize    = core.Points(16)
	entityPillCapsuleRadius = core.Points(999)
	entityPillSpaceRadius   = core.Points(6) // concentric with 16pt space icon (radius 4)
	spacePillAvatarRadius   = core.Points(4)
)

type adwEntityPillOptions struct {
	TestID      string
	LabelFunc   func() string
	Tooltip     func() string
	OnPress     func()
	TextFunc    func() string
	RoundedRect func() bool // rounded rectangle matching small space icon instead of capsule
	Leading     core.Node
}

// adwEntityPill renders the shared interactive pill chrome used by user, room,
// and space pills (16pt leading avatar/icon + truncated label, 160pt max).
func (a *App) adwEntityPill(opts adwEntityPillOptions) core.Node {
	return core.View{
		TestID:    opts.TestID,
		LabelFunc: opts.LabelFunc,
		Tooltip:   a.tooltipFunc(opts.Tooltip),
		Role:      core.RoleButton,
		OnPress: func(core.PressEvent) {
			if opts.OnPress != nil {
				opts.OnPress()
			}
		},
		StyleFunc: func() core.Style {
			p := a.palette()
			radius := entityPillCapsuleRadius
			if opts.RoundedRect != nil && opts.RoundedRect() {
				radius = entityPillSpaceRadius
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				MaxWidth:     core.Pt(entityPillMaxWidth),
				Padding:      core.Edges{Left: 3, Top: 1, Right: 7, Bottom: 1},
				CornerRadius: radius,
				Overflow:     core.Hidden,
				Background:   p.Surface0,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Surface1},
			}
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{opts.Leading},
			},
			core.Text{
				ContentFunc: opts.TextFunc,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						MaxWidth:   core.Pt(entityPillTextMaxWidth),
						FontSize:   13,
						FontWeight: core.FontWeightSemibold,
						Color:      a.palette().Text,
					}
				},
			},
		},
	}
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

	pill := a.adwEntityPill(adwEntityPillOptions{
		TestID: opts.TestID,
		LabelFunc: func() string {
			_, name, _, _, _ := resolveUser()
			if opts.LabelFormat != nil {
				return opts.LabelFormat(name)
			}
			return name
		},
		Tooltip: func() string {
			uid, name, _, _, _ := resolveUser()
			if name != "" && uid != "" && name != string(uid) {
				return name + "\n" + string(uid)
			}
			return string(uid)
		},
		OnPress: func() {
			if uid := userIDFn(); uid != "" {
				a.openUserDetails(cx, uid, roomIDFn())
			}
		},
		TextFunc: func() string {
			_, name, _, _, _ := resolveUser()
			return name
		},
		Leading: a.adwAvatar(
			cx,
			func() id.ContentURIString { _, _, _, mxc, _ := resolveUser(); return mxc },
			func() string { _, _, abbr, _, _ := resolveUser(); return abbr },
			func() int { _, _, _, _, idx := resolveUser(); return idx },
			entityPillAvatarSize,
			entityPillCapsuleRadius,
			8,
		),
	})
	return a.adwUserContextMenu(
		cx,
		core.Style{MaxWidth: core.Pt(entityPillMaxWidth), FlexShrink: core.NoShrink},
		userIDFn,
		roomIDFn,
		pill,
	)
}

// adwRoomPillOptions configures an interactive Libadwaita room or space pill.
type adwRoomPillOptions struct {
	Target        func() string // Matrix room/space alias (#alias:server) or room ID (!id:server)
	FallbackLabel func() string
	LabelFormat   func(name string) string
	TestID        string
	// EventID turns the pill into a link to that message in the room.
	EventID id.EventID
	// Via lists servers to join through when the target is not joined.
	Via []string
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
// Left-click opens a joined room/space (jumping to EventID when set) or opens
// Join Room pre-filled for an unjoined target; right-click opens the
// room/space context menu.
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

	openTarget := func(jump bool) {
		r := resolveRoom()
		if a.detailsRoom != nil && a.detailsRoom.Get() != "" {
			a.detailsRoom.Set("")
		}
		if r.joined && r.roomID != "" {
			switch {
			case r.isSpace:
				a.navigateSpace(r.roomID)
			case jump && opts.EventID != "":
				a.jumpToMessage(r.roomID, opts.EventID)
			default:
				a.navigateRoom(r.roomID)
			}
			return
		}
		if r.target != "" {
			a.openUnjoinedDetails(cx, r.target, opts.Via)
		}
	}
	openRoom := func() { openTarget(false) }

	// displayName is the visible pill text: the room name, or "Message in
	// <room>" for message links.
	displayName := func(r resolvedRoomPill) string {
		if opts.EventID != "" {
			return locales.RoomMessageLabel(cx, r.name)
		}
		return r.name
	}

	pill := a.adwEntityPill(adwEntityPillOptions{
		TestID: opts.TestID,
		LabelFunc: func() string {
			r := resolveRoom()
			if opts.LabelFormat != nil {
				return opts.LabelFormat(r.name)
			}
			if opts.EventID != "" {
				return displayName(r)
			}
			if r.isSpace {
				return locales.SpaceLabel(cx, r.name)
			}
			return locales.RoomLabel(cx, r.name)
		},
		Tooltip: func() string {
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
		},
		OnPress:  func() { openTarget(true) },
		TextFunc: func() string { return displayName(resolveRoom()) },
		RoundedRect: func() bool {
			r := resolveRoom()
			return r.joined && r.isSpace
		},
		Leading: core.Show{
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
							entityPillAvatarSize,
							spacePillAvatarRadius,
							8,
						)
					},
					Else: func(cx *core.Scope) core.Node {
						return a.adwAvatar(
							cx,
							func() id.ContentURIString { return resolveRoom().mxc },
							func() string { return resolveRoom().abbr },
							func() int { return resolveRoom().colorIdx },
							entityPillAvatarSize,
							entityPillCapsuleRadius,
							8,
						)
					},
				}
			},
			Else: func(*core.Scope) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(entityPillAvatarSize),
							Height:         core.Pt(entityPillAvatarSize),
							CornerRadius:   entityPillCapsuleRadius,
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
	})

	return a.adwContextMenu(
		core.Style{MaxWidth: core.Pt(entityPillMaxWidth), FlexShrink: core.NoShrink},
		nil,
		pill,
		core.Show{
			When: func() bool { return resolveRoom().joined },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Show{
						When: func() bool { return opts.EventID != "" && !resolveRoom().isSpace },
						Then: func(menuCx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string { return locales.MsgJumpToMessage(menuCx) }, func() { openTarget(true) })
						},
					},
					a.adwContextMenuItemFunc(
						lucide.ArrowUpRight,
						func() string {
							if resolveRoom().isSpace {
								return locales.SpaceOpen(cx)
							}
							return locales.RoomOpen(cx)
						},
						openRoom,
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
					a.adwContextMenuItemFunc(lucide.Flag, func() string { return reportRoomLabel(cx, resolveRoom().isSpace) }, func() {
						r := resolveRoom()
						a.openReportRoom(r.roomID, r.isSpace)
					}),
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
					a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.RoomJoin(menuCx) }, openRoom),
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

// linkCustomSpan renders the custom nodes rewriteDocumentLinks makes: pills,
// emoticons and links. msgAt, when set, is the message holding them, and a
// link tells hoveredLink, when set, whether the pointer is on it, for the
// context menu around the text.
func (a *App) linkCustomSpan(cx *core.Scope, c textview.Custom, msgAt func() *state.Message, hoveredLink *core.Signal[string]) core.Span {
	roomIDFn := func() id.RoomID {
		if msgAt != nil {
			if m := msgAt(); m != nil && m.RoomID != "" {
				return m.RoomID
			}
		}
		return a.selectedRoom.Get()
	}
	if c.Name == "mx_mention" {
		uid := id.UserID(c.Attributes["user_id"])
		fallbackLabel := strings.TrimSpace(c.Attributes["label"])
		if fallbackLabel == "" {
			fallbackLabel = string(uid)
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: a.adwUserPill(cx, adwUserPillOptions{
				UserID:       func() id.UserID { return uid },
				RoomID:       roomIDFn,
				FallbackName: func() string { return fallbackLabel },
				LabelFormat:  func(name string) string { return locales.MsgMentionLabel(cx, name) },
			}),
		}
	}
	if c.Name == "mx_emote_actor" {
		uid := id.UserID(c.Attributes["user_id"])
		fallbackLabel := c.Text
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: a.adwUserPill(cx, adwUserPillOptions{
				UserID:       func() id.UserID { return uid },
				RoomID:       roomIDFn,
				FallbackName: func() string { return fallbackLabel },
			}),
		}
	}
	if c.Name == "mx_room" {
		target := strings.TrimSpace(c.Attributes["target"])
		eventID := id.EventID(c.Attributes["event_id"])
		var via []string
		if v := c.Attributes["via"]; v != "" {
			via = strings.Split(v, ",")
		}
		fallbackLabel := strings.TrimSpace(c.Attributes["label"])
		if _, isLink := matrix.ParseMatrixLink(fallbackLabel); fallbackLabel == "" || isLink || eventID != "" {
			fallbackLabel = target
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: a.adwRoomPill(cx, adwRoomPillOptions{
				Target:        func() string { return target },
				FallbackLabel: func() string { return fallbackLabel },
				EventID:       eventID,
				Via:           via,
			}),
		}
	}
	if c.Name == "mx_emoticon" {
		mxc := id.ContentURIString(c.Attributes["src"])
		alt := c.Attributes["alt"]
		if alt == "" {
			alt = c.Text
		}
		tip := c.Attributes["title"]
		if tip == "" {
			tip = alt
		}
		emoji := a.trackMedia(cx, func() matrix.MediaRef {
			return matrix.MediaRef{MXC: mxc, Use: matrix.MediaEmoji, Size: customEmojiThumbMaxEdge}
		}, nil)
		attachment := core.View{
			Label:   alt,
			Tooltip: a.tooltip(tip),
			Style: core.Style{
				Width:          core.Pt(24),
				Height:         core.Pt(24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				emoji.View(mediaViewSpec{
					Fit:   core.Contain,
					Style: fillBox,
					Placeholder: func(*core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Image(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 15, Color: a.palette().Subtext0}
							},
						}
					},
				}),
			},
		}
		return core.Span{
			Content:    alt,
			Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: attachment,
		}
	}
	if c.Name != "link" {
		return core.Span{Content: c.Text}
	}
	rawURL := c.Attributes["url"]
	label := c.Text
	if label == "" {
		label = rawURL
	}
	span := core.Span{
		Content: label,
		StyleFunc: func() core.Style {
			return core.Style{
				Color:          a.palette().Blue,
				TextDecoration: core.TextDecorationUnderline,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Opacity: core.Alpha(0.82)},
			}
		},
		Tooltip: a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), rawURL) }),
	}
	if isSafeExternalURL(rawURL) {
		span.OnPress = func(core.PressEvent) { cx.OpenURL(rawURL, nil) }
	}
	if hoveredLink != nil {
		span.OnMouseEnter = func(core.MouseEvent) { hoveredLink.Set(rawURL) }
		span.OnMouseLeave = func(core.MouseEvent) { hoveredLink.Set("") }
	}
	return span
}

// linkMenuItems returns the context menu items for the link url returns,
// shown while it returns one.
func (a *App) linkMenuItems(url func() string) []core.Node {
	return []core.Node{
		core.Show{
			When: func() bool { return isSafeExternalURL(url()) },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.ExternalLink, func() string { return formatLinkMenuOpenLabel(locales.For(menuCx), url()) }, func() {
					menuCx.OpenURL(url(), nil)
				})
			},
		},
		core.Show{
			When: func() bool { return url() != "" },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyLink(menuCx) }, func() {
					menuCx.SetClipboard(url())
					a.showToast(locales.MsgCopiedLink(menuCx))
				})
			},
		},
	}
}

// adwLinkContextMenu wraps trigger, a text whose links report the one
// under the pointer to hoveredLink, in a menu for the link a secondary
// click lands on; elsewhere the click opens nothing.
func (a *App) adwLinkContextMenu(cx *core.Scope, trigger core.Node, hoveredLink *core.Signal[string]) core.Node {
	open := core.NewSignal(cx, false)
	menuLink := core.NewSignal(cx, "")
	menu := a.adwContextMenu(core.Style{}, func(o bool, _ base.Reason) {
		if o {
			link := hoveredLink.Get()
			if link == "" {
				return
			}
			menuLink.Set(link)
		}
		open.Set(o)
	}, trigger, a.linkMenuItems(menuLink.Get)...)
	menu.Open = open.Get
	return menu
}

func (a *App) roomPinnedMessages(roomID id.RoomID) []state.PinnedMessage {
	if roomID == "" || a.store == nil {
		return nil
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var out []state.PinnedMessage
	a.store.WithRLock(func(st *state.Store) {
		if ps := st.PinnedMessages[roomID]; len(ps) > 0 {
			out = append([]state.PinnedMessage(nil), ps...)
		}
	})
	return out
}

// splitRoomPins separates the active server notices of the server notices room
// from the pins the normal pinned bar shows.
func (a *App) splitRoomPins(roomID id.RoomID) (pinned, notices []state.PinnedMessage) {
	pins := a.roomPinnedMessages(roomID)
	if !a.isServerNoticeRoom(roomID) {
		return pins, nil
	}
	for _, p := range pins {
		if p.ServerNotice != nil {
			notices = append(notices, p)
		} else {
			pinned = append(pinned, p)
		}
	}
	return pinned, notices
}

func (a *App) isMessagePinned(roomID id.RoomID, eventID id.EventID) bool {
	if roomID == "" || eventID == "" {
		return false
	}
	for _, p := range a.roomPinnedMessages(roomID) {
		if p.EventID == eventID {
			return true
		}
	}
	return false
}

func (a *App) canPinInRoom(roomID id.RoomID) bool {
	if roomID == "" {
		return false
	}
	if a.matrix == nil {
		return true
	}
	return a.matrix.CanPinMessages(context.Background(), roomID)
}

func (a *App) togglePinMessage(cx *core.Scope, roomID id.RoomID, eventID id.EventID) {
	if roomID == "" || eventID == "" {
		return
	}
	pinned := a.isMessagePinned(roomID, eventID)
	if a.matrix == nil {
		a.store.WithLock(func(st *state.Store) {
			if pinned {
				list := st.PinnedMessages[roomID]
				out := list[:0]
				for _, p := range list {
					if p.EventID != eventID {
						out = append(out, p)
					}
				}
				if len(out) == 0 {
					delete(st.PinnedMessages, roomID)
				} else {
					st.PinnedMessages[roomID] = out
				}
				return
			}
			pm := state.PinnedMessage{
				EventID:  eventID,
				Preview:  state.MessagePreview{Kind: state.PreviewMessage},
				Resolved: true,
			}
			for _, m := range st.ActiveTimelineLocked(roomID) {
				if m != nil && m.EventID == eventID {
					pm.Sender = m.Sender
					pm.SenderName = m.SenderName
					if prev := matrix.BuildMessagePreview(m, "", true); prev.HasContent() {
						pm.Preview = prev
					}
					pm.Timestamp = m.Timestamp
					break
				}
			}
			st.PinnedMessages[roomID] = append([]state.PinnedMessage{pm}, st.PinnedMessages[roomID]...)
		})
		a.NotifyStateChanged()
		return
	}
	go func() {
		var err error
		if pinned {
			err = a.matrix.UnpinMessage(context.Background(), roomID, eventID)
		} else {
			err = a.matrix.PinMessage(context.Background(), roomID, eventID)
		}
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.ChatPinUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if pinned {
				a.showToast(locales.ChatMessageUnpinned(cx))
			} else {
				a.showToast(locales.ChatMessagePinned(cx))
			}
		})
	}()
}
