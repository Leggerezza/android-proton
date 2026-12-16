// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"testing"

	"github.com/leggerezza/android-proton/core/store"
)

func TestSNIStatsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	s := newSNIStats(st)
	s.record("192.0.2.1", "a.example", "Chrome-131", true)
	s.record("192.0.2.1", "a.example", "Chrome-131", false)
	s.record("192.0.2.1", "b.example", "Chrome-131", false)
	if ok, fail := s.score("192.0.2.1", "a.example", "Chrome-131"); ok != 1 || fail != 1 {
		t.Fatalf("score = %d/%d, want 1/1", ok, fail)
	}

	// A fresh store reading the same directory must see the persisted outcome.
	st2, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New(2): %v", err)
	}
	s2 := newSNIStats(st2)
	s2.load()
	if ok, fail := s2.score("192.0.2.1", "a.example", "Chrome-131"); ok != 1 || fail != 1 {
		t.Fatalf("after reload score = %d/%d, want 1/1", ok, fail)
	}
	if ok, fail := s2.score("192.0.2.1", "b.example", "Chrome-131"); ok != 0 || fail != 1 {
		t.Fatalf("after reload b score = %d/%d, want 0/1", ok, fail)
	}
	if ok, fail := s2.score("192.0.2.1", "a.example", "Firefox-120"); ok != 0 || fail != 0 {
		t.Fatalf("different hello must be a separate combination, got %d/%d", ok, fail)
	}
}

func TestSNIStatsForEntryImplementsStealthInterface(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	s := newSNIStats(st)
	view := s.forEntry("198.51.100.7")
	view.Record("a.example", "Chrome-131", true)
	if ok, _ := view.Score("a.example", "Chrome-131"); ok != 1 {
		t.Fatalf("score after Record = %d, want 1", ok)
	}
	// Another entry's view must not see it.
	if ok, fail := s.forEntry("198.51.100.8").Score("a.example", "Chrome-131"); ok != 0 || fail != 0 {
		t.Fatalf("other entry saw %d/%d", ok, fail)
	}
}
