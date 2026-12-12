// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"crychic/internal/config"
)

// inputActivity is the auto-away fallback where the system idle time is
// unreadable: input handlers only stamp last, and one timer per timeout
// decides idleness. idle and wake are touched on the graph goroutine only.
type inputActivity struct {
	last atomic.Int64 // UnixNano of the latest in-app input
	idle bool
	wake func()
}

// noteInput records in-app input. It runs on every pointer move, so it only
// stamps the time unless the user is coming back from idle.
func (a *App) noteInput() {
	a.activity.last.Store(time.Now().UnixNano())
	if a.activity.idle && a.activity.wake != nil {
		a.activity.wake()
	}
}

func (a *App) setPresencePrefs(mode config.PresenceMode, autoAwayMinutes int) {
	snap := a.prefsStore.Save(func(p *config.Preferences) {
		p.PresenceMode = mode
		p.AutoAwayMinutes = autoAwayMinutes
	})
	a.presenceMode.Set(snap.PresenceMode)
	a.autoAwayMinutes.Set(snap.AutoAwayMinutes)
}

// trackIdle reports the user away to matrix after the auto-away timeout
// without input. Where the system idle time is unreadable it falls back to
// input in the app's window.
func (a *App) trackIdle(cx *core.Scope) {
	cx.Effect(func() {
		if a.startupState != nil {
			_ = a.startupState.Get()
		}
		if a.matrix == nil {
			return
		}
		minutes := a.autoAwayMinutes.Get()
		a.matrix.SetIdle(false)
		if a.presenceMode.Get() != config.PresenceAutomatic || minutes == 0 {
			return
		}
		threshold := time.Duration(minutes) * time.Minute
		if desktop.CanReadIdleTime(cx) {
			cx.Cleanup(desktop.WatchIdle(cx, threshold, a.matrix.SetIdle))
			return
		}

		var stop func() bool
		var check func()
		// check runs once per timeout, rescheduled from the latest input.
		check = func() {
			since := time.Duration(time.Now().UnixNano() - a.activity.last.Load())
			if since < threshold {
				stop = cx.AfterFunc(threshold-since, check)
				return
			}
			a.activity.idle = true
			a.matrix.SetIdle(true)
		}
		a.activity.wake = func() {
			a.activity.idle = false
			a.matrix.SetIdle(false)
			stop = cx.AfterFunc(threshold, check)
		}
		a.activity.last.Store(time.Now().UnixNano())
		stop = cx.AfterFunc(threshold, check)
		cx.Cleanup(func() {
			stop()
			a.activity.idle = false
			a.activity.wake = nil
		})
	})
}
