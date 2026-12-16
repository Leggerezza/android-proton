// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"sync"
	"time"
)

// serverRefreshGate coalesces background server-list refreshes and backs off
// after a failure, so a dead API is not hammered by every connect or list
// refresh.
type serverRefreshGate struct {
	mu      sync.Mutex
	running bool
	next    time.Time
	fails   int
}

// tryStart reports whether a refresh may start at now.
func (g *serverRefreshGate) tryStart(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running || now.Before(g.next) {
		return false
	}
	g.running = true
	return true
}

// finish marks the running refresh as done. On failure it returns the backoff
// that must pass before the next attempt (30s, 60s, 2m, … capped at 10m).
func (g *serverRefreshGate) finish(now time.Time, err error) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = false
	if err == nil {
		g.fails = 0
		g.next = time.Time{}
		return 0
	}
	g.fails++
	wait := 30 * time.Second
	for i := 1; i < g.fails && wait < 10*time.Minute; i++ {
		wait *= 2
	}
	if wait > 10*time.Minute {
		wait = 10 * time.Minute
	}
	g.next = now.Add(wait)
	return wait
}
