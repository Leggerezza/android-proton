// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"testing"
	"time"

	"github.com/leggerezza/android-proton/core/scan"
	"github.com/leggerezza/android-proton/core/store"
)

func TestEntryStatsCoolingAndRecovery(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	s := newEntryStats(st)
	now := time.Now()
	if s.cooling("192.0.2.1", now) {
		t.Fatal("unknown entry must not be cooling")
	}
	s.record("192.0.2.1", false)
	if !s.cooling("192.0.2.1", now) {
		t.Fatal("entry that just failed must be cooling")
	}
	if !s.cooling("192.0.2.1", now.Add(entryFailureCooldown/2)) {
		t.Fatal("entry must stay cooling inside the window")
	}
	if s.cooling("192.0.2.1", now.Add(entryFailureCooldown+time.Minute)) {
		t.Fatal("cooldown must expire")
	}
	s.record("192.0.2.1", true)
	if s.cooling("192.0.2.1", now) {
		t.Fatal("a success after the failure must clear the cooldown")
	}
}

func TestEntryStatsRecentSuccessWindow(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	s := newEntryStats(st)
	s.record("192.0.2.2", true)
	if !s.recentlyOK("192.0.2.2", time.Now()) {
		t.Fatal("entry that just succeeded must be recent")
	}
	if s.recentlyOK("192.0.2.2", time.Now().Add(entryRecentSuccessWindow+time.Hour)) {
		t.Fatal("success outside the window must not count")
	}
	// A later failure cancels the recent-success status.
	s.record("192.0.2.2", false)
	if s.recentlyOK("192.0.2.2", time.Now().Add(-time.Second)) {
		t.Fatal("a failure after the success must clear recent success")
	}
}

func TestEntryStatsPersistAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	s := newEntryStats(st)
	s.record("192.0.2.3", false)
	s.record("192.0.2.4", true)

	st2, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New(2): %v", err)
	}
	s2 := newEntryStats(st2)
	s2.load()
	if !s2.cooling("192.0.2.3", time.Now()) {
		t.Fatal("failure history was not persisted")
	}
	if !s2.recentlyOK("192.0.2.4", time.Now()) {
		t.Fatal("success history was not persisted")
	}
}

func TestPreferRecentSuccessIsStable(t *testing.T) {
	results := []scan.Result{
		{EntryIP: "192.0.2.1", Server: "A"},
		{EntryIP: "192.0.2.2", Server: "B"},
		{EntryIP: "192.0.2.3", Server: "C"},
	}
	preferRecentSuccess(results, func(ip string) bool { return ip == "192.0.2.3" })
	if results[0].EntryIP != "192.0.2.3" || results[1].EntryIP != "192.0.2.1" || results[2].EntryIP != "192.0.2.2" {
		t.Fatalf("unexpected order: %v %v %v", results[0].EntryIP, results[1].EntryIP, results[2].EntryIP)
	}
	// No history: order must be untouched.
	results2 := []scan.Result{{EntryIP: "192.0.2.9"}, {EntryIP: "192.0.2.8"}}
	preferRecentSuccess(results2, func(string) bool { return false })
	if results2[0].EntryIP != "192.0.2.9" {
		t.Fatalf("order changed with no history: %v", results2[0].EntryIP)
	}
}
