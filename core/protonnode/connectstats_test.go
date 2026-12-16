// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import "testing"

func TestConnectStatsSnapshot(t *testing.T) {
	var s connectStats
	s.result(true, "")
	s.result(true, "")
	s.result(false, "scan")
	s.result(false, "handshake")
	s.result(false, "handshake")
	s.result(false, "")
	snap := s.snapshot()
	if snap["attempts"].(int) != 6 || snap["succeeded"].(int) != 2 {
		t.Fatalf("snapshot = %v", snap)
	}
	fails, _ := snap["failuresByStage"].(map[string]int)
	if fails["scan"] != 1 || fails["handshake"] != 2 || fails["error"] != 1 {
		t.Fatalf("failuresByStage = %v", fails)
	}
}
