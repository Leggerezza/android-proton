// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"testing"
	"time"
)

func TestReconnectWaitRange(t *testing.T) {
	if got := reconnectWait(0); got != 0 {
		t.Fatalf("reconnectWait(0) = %s, want 0", got)
	}
	for attempt := 1; attempt <= len(reconnectBackoff)+3; attempt++ {
		idx := attempt
		if idx >= len(reconnectBackoff) {
			idx = len(reconnectBackoff) - 1
		}
		base := reconnectBackoff[idx]
		for i := 0; i < 50; i++ {
			got := reconnectWait(attempt)
			lo := base - base/5
			hi := base + base/5
			if got < lo || got > hi {
				t.Fatalf("reconnectWait(%d) = %s, want within [%s, %s]", attempt, got, lo, hi)
			}
		}
	}
}

func TestReconnectBackoffIsMonotonic(t *testing.T) {
	for i := 1; i+1 < len(reconnectBackoff); i++ {
		if reconnectBackoff[i+1] <= reconnectBackoff[i] {
			t.Fatalf("backoff is not increasing at index %d: %v", i, reconnectBackoff)
		}
	}
	if reconnectBackoff[0] != 0 {
		t.Fatalf("index 0 must be immediate, got %s", reconnectBackoff[0])
	}
	if reconnectBackoff[len(reconnectBackoff)-1] != 60*time.Second {
		t.Fatalf("last backoff = %s, want 60s", reconnectBackoff[len(reconnectBackoff)-1])
	}
}
