// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"fmt"
	"testing"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
	"github.com/leggerezza/android-proton/core/store"
)

func TestReadServerCache(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	var logs []string
	logf := func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if _, ok := readServerCache(st, logf); ok {
		t.Fatal("empty directory must have no cache")
	}

	// A cache from a newer build is ignored with an explicit log line.
	if err := st.WriteJSON(serverCacheFile, &serverCache{
		Version: serverCacheVersion + 5,
		At:      time.Now(),
		List:    []proton.LogicalServer{{Name: "Future#1"}},
	}); err != nil {
		t.Fatalf("write newer: %v", err)
	}
	if _, ok := readServerCache(st, logf); ok {
		t.Fatal("a newer cache version must be ignored")
	}
	if len(logs) == 0 || !contains(logs[0], "newer build") {
		t.Fatalf("expected a newer-build log, got %v", logs)
	}

	// A legacy (version 0) cache is accepted; a v1 cache has metadata.
	if err := st.WriteJSON(serverCacheFile, &serverCache{
		At:   time.Now(),
		List: []proton.LogicalServer{{Name: "Legacy#1"}},
	}); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	c, ok := readServerCache(st, logf)
	if !ok || c.List[0].Name != "Legacy#1" || c.Version != 0 {
		t.Fatalf("legacy cache = %+v, ok=%v", c, ok)
	}
	if err := st.WriteJSON(serverCacheFile, &serverCache{
		Version: serverCacheVersion,
		At:      time.Now(),
		Source:  "api",
		List:    []proton.LogicalServer{{Name: "Current#1"}},
	}); err != nil {
		t.Fatalf("write v1: %v", err)
	}
	c, ok = readServerCache(st, logf)
	if !ok || c.List[0].Name != "Current#1" || c.Source != "api" || c.Version != serverCacheVersion {
		t.Fatalf("v1 cache = %+v, ok=%v", c, ok)
	}

	// An empty list is never a usable cache.
	if err := st.WriteJSON(serverCacheFile, &serverCache{
		Version: serverCacheVersion,
		At:      time.Now(),
		List:    nil,
	}); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	if _, ok := readServerCache(st, logf); ok {
		t.Fatal("empty server list must not be accepted as a cache")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
