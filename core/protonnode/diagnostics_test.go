// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
	"github.com/leggerezza/android-proton/core/scan"
	"github.com/leggerezza/android-proton/core/store"
)

func TestDiagnosticsStateReportsCachesAndHistory(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	if err := st.WriteJSON(serverCacheFile, &serverCache{
		Version: serverCacheVersion, At: time.Now().Add(-2 * time.Hour), Source: "api",
		List: []proton.LogicalServer{{Name: "A#1"}},
	}); err != nil {
		t.Fatalf("write servers: %v", err)
	}
	if err := scan.SaveCache(st, &scan.Cache{
		Fingerprint: "wifi-A", Level: 3, At: time.Now().Add(-10 * time.Minute),
		Results: []scan.Result{{EntryIP: "192.0.2.1"}},
	}); err != nil {
		t.Fatalf("save scan cache: %v", err)
	}
	es := newEntryStats(st)
	es.record("192.0.2.1", true)
	es.record("192.0.2.2", false)
	ss := newSNIStats(st)
	ss.record("192.0.2.1", "a.example", "Chrome-Auto", true)

	eng.mu.Lock()
	oldStore, oldES, oldSS, oldFP := eng.store, eng.entryStats, eng.sniStats, eng.networkFingerprint
	eng.store, eng.entryStats, eng.sniStats, eng.networkFingerprint = st, es, ss, "wifi-A"
	eng.mu.Unlock()
	t.Cleanup(func() {
		eng.mu.Lock()
		eng.store, eng.entryStats, eng.sniStats, eng.networkFingerprint = oldStore, oldES, oldSS, oldFP
		eng.mu.Unlock()
	})

	var out map[string]any
	if err := json.Unmarshal([]byte(DiagnosticsState()), &out); err != nil {
		t.Fatalf("DiagnosticsState is not JSON: %v", err)
	}
	for _, key := range []string{"serversCache", "scanCache", "entryHistory", "sniHistory"} {
		if _, ok := out[key]; !ok {
			t.Errorf("missing %q in %v", key, out)
		}
	}
	sc, _ := out["serversCache"].(map[string]any)
	if sc == nil || sc["count"].(float64) != 1 || sc["version"].(float64) != 1 || sc["source"] != "api" {
		t.Fatalf("serversCache = %v", sc)
	}
	if out["networkFingerprint"] != "wifi-A" {
		t.Fatalf("networkFingerprint = %v", out["networkFingerprint"])
	}
	eh, _ := out["entryHistory"].(map[string]any)
	if eh == nil || eh["entries"].(float64) != 2 {
		t.Fatalf("entryHistory = %v", eh)
	}
}
