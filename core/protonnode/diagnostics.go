// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"encoding/json"
	"time"

	"github.com/leggerezza/android-proton/core/scan"
)

// DiagnosticsState is a structured snapshot for the exported diagnostic log:
// cache ages, history sizes and SOCKS counters. It reports measurements, not
// claims; every value is read from the same stores the node uses.
func DiagnosticsState() string {
	eng.mu.Lock()
	st := eng.store
	run := eng.run
	fp := eng.networkFingerprint
	apiIP := eng.apiIP
	es := eng.entryStats
	ss := eng.sniStats
	stage := eng.lastFailureStage
	eng.mu.Unlock()

	out := map[string]any{"networkFingerprint": fp}
	if stage != "" {
		out["lastFailureStage"] = stage
	}
	out["connects"] = eng.connStats.snapshot()
	if apiIP != "" {
		out["apiIP"] = apiIP
	}
	if st != nil {
		if cache, ok := readServerCache(st, nil); ok {
			out["serversCache"] = map[string]any{
				"count":      len(cache.List),
				"at":         cache.At.UTC().Format(time.RFC3339),
				"ageMinutes": int(time.Since(cache.At).Minutes()),
				"version":    cache.Version,
				"source":     cacheSource(cache.Source),
			}
		}
		if sc := scan.LoadCache(st); sc != nil {
			out["scanCache"] = map[string]any{
				"at":         sc.At.UTC().Format(time.RFC3339),
				"ageMinutes": int(time.Since(sc.At).Minutes()),
				"level":      sc.Level,
				"version":    sc.Version,
				"source":     sc.Source,
				"results":    len(sc.Results),
			}
		}
	}
	if h := es.summary(); h != nil {
		out["entryHistory"] = h
	}
	if h := ss.summary(); h != nil {
		out["sniHistory"] = h
	}
	if run != nil {
		run.mu.Lock()
		srv := run.socks
		run.mu.Unlock()
		if srv != nil {
			ok, fails, avg := srv.Stats()
			out["socks"] = map[string]any{"ok": ok, "failuresByClass": fails, "avgDialMs": avg}
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}
