// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
	"github.com/leggerezza/android-proton/core/store"
)

func TestServersServesStaleCacheWhenAPIFails(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatalf("Init: %v", err)
	}
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	staleAt := time.Now().Add(-(serverCacheMaxAge + 24*time.Hour))
	if err := st.WriteJSON(serverCacheFile, &serverCache{
		Version: serverCacheVersion,
		At:      staleAt,
		Source:  "api",
		List:    []proton.LogicalServer{{Name: "Stale#1"}},
	}); err != nil {
		t.Fatalf("write stale cache: %v", err)
	}
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "api down", http.StatusBadGateway)
	}))
	defer dead.Close()
	c, err := proton.NewClient(proton.Options{Timeout: 2 * time.Second, RetryBackoff: time.Millisecond})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.CoreBase = dead.URL
	c.VPNBase = dead.URL
	c.AltBase = dead.URL

	eng.mu.Lock()
	oldClient, oldStore := eng.client, eng.store
	eng.client, eng.store = c, st
	eng.mu.Unlock()
	t.Cleanup(func() {
		eng.mu.Lock()
		eng.client, eng.store = oldClient, oldStore
		eng.mu.Unlock()
	})

	list, err := eng.servers(context.Background())
	if err != nil {
		t.Fatalf("servers() should fall back to the stale cache: %v", err)
	}
	if len(list) != 1 || list[0].Name != "Stale#1" {
		t.Fatalf("servers() = %+v, want the stale list", list)
	}
	// The fallback must be visible in the log.
	if logs := RecentLogs(50); !strings.Contains(logs, "stale 1 cached servers") {
		t.Fatalf("stale fallback was not logged; logs:\n%s", logs)
	}
}
