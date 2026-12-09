// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import "testing"

func TestCertPinsStoreAndReset(t *testing.T) {
	var p certPins
	p.load(nil)
	if _, ok := p.Lookup("1.2.3.4"); ok {
		t.Fatal("empty store reported a pin")
	}
	if err := p.Store("1.2.3.4", "aa"); err != nil {
		t.Fatalf("store: %v", err)
	}
	if got, ok := p.Lookup("1.2.3.4"); !ok || got != "aa" {
		t.Fatalf("lookup = %q,%v", got, ok)
	}
	p.reset()
	if _, ok := p.Lookup("1.2.3.4"); ok {
		t.Fatal("reset kept a pin")
	}
}

func TestCertPinsRoundTripJSON(t *testing.T) {
	var p certPins
	p.load(nil)
	_ = p.Store("5.6.7.8", "bb")
	var q certPins
	q.load(p.snapshot())
	if got, ok := q.Lookup("5.6.7.8"); !ok || got != "bb" {
		t.Fatalf("round-trip = %q,%v", got, ok)
	}
}
