// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"errors"
	"testing"
	"time"
)

func TestServerRefreshGateCoalesces(t *testing.T) {
	var g serverRefreshGate
	now := time.Now()
	if !g.tryStart(now) {
		t.Fatal("first start must be allowed")
	}
	if g.tryStart(now) {
		t.Fatal("a second start while one is running must be refused")
	}
	if w := g.finish(now, nil); w != 0 {
		t.Fatalf("success backoff = %s, want 0", w)
	}
	if !g.tryStart(now) {
		t.Fatal("start after a success must be allowed")
	}
}

func TestServerRefreshGateBacksOff(t *testing.T) {
	var g serverRefreshGate
	now := time.Now()
	if !g.tryStart(now) {
		t.Fatal("start")
	}
	if w := g.finish(now, errors.New("api down")); w != 30*time.Second {
		t.Fatalf("first backoff = %s, want 30s", w)
	}
	if g.tryStart(now.Add(10 * time.Second)) {
		t.Fatal("must not start inside the backoff")
	}
	if !g.tryStart(now.Add(31 * time.Second)) {
		t.Fatal("must start after the backoff")
	}
	if w := g.finish(now.Add(31*time.Second), errors.New("still down")); w != time.Minute {
		t.Fatalf("second backoff = %s, want 1m", w)
	}
	if !g.tryStart(now.Add(2*time.Minute + time.Second)) {
		t.Fatal("must start after the second backoff")
	}
	if w := g.finish(now.Add(2*time.Minute+time.Second), nil); w != 0 {
		t.Fatalf("success must clear the backoff, got %s", w)
	}
	if !g.tryStart(now.Add(2*time.Minute + time.Second)) {
		t.Fatal("must start immediately after success")
	}
}
