// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import "sync"

// connectStats accumulates connect outcomes for the current process: how many
// attempts succeeded and how many failed at each stage. It feeds the exported
// diagnostic snapshot (prompt §11: per-stage success rates and failure reasons).
type connectStats struct {
	mu        sync.Mutex
	attempts  int
	succeeded int
	failures  map[string]int
}

func (s *connectStats) result(ok bool, stage string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts++
	if ok {
		s.succeeded++
		return
	}
	if s.failures == nil {
		s.failures = map[string]int{}
	}
	if stage == "" {
		stage = "error"
	}
	s.failures[stage]++
}

func (s *connectStats) snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	fails := make(map[string]int, len(s.failures))
	for k, v := range s.failures {
		fails[k] = v
	}
	return map[string]any{
		"attempts": s.attempts, "succeeded": s.succeeded, "failuresByStage": fails,
	}
}
