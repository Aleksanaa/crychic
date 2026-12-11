// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"sync"
	"time"
)

// debouncer owns the afterFunc timer shared by the debounced writers
// (read positions, recent emoji). Callers hold mu while touching their
// pending state, exactly as they did when the timer lived beside it:
//
//   - schedule is called with mu held; it stops any pending timer and
//     arms a new one. When it fires, the callback takes mu, takes the
//     pending state via drain, releases mu, then runs fire.
//   - cancel is called with mu held (drain, discard, flush); it stops
//     the timer so a queued callback cannot fire afterwards.
//
// A callback that already passed the stop check may still run after
// cancel; it then drains whatever is pending at that point, which is
// empty or newer work, never the batch the caller just took. That races
// identically in the hand-written versions this replaces.
type debouncer struct {
	mu    *sync.Mutex
	timer *time.Timer
}

func newDebouncer(mu *sync.Mutex) *debouncer {
	return &debouncer{mu: mu}
}

// schedule (re)arms the timer to run drain then fire after delay.
func (d *debouncer) schedule(delay time.Duration, drain func() any, fire func(any)) {
	if d.timer != nil {
		d.timer.Stop()
	}
	d.timer = time.AfterFunc(delay, func() {
		d.mu.Lock()
		batch := drain()
		d.mu.Unlock()
		fire(batch)
	})
}

// cancel stops a pending timer, if any. mu must be held.
func (d *debouncer) cancel() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}
