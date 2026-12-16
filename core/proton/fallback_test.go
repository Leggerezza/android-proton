// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A 5xx (or transport failure) on the primary host must be retried once on the
// canonical host, and that must work for core API paths like /auth too.
func TestDoFallsBackToAlternateHost(t *testing.T) {
	var primaryHits, altHits int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&primaryHits, 1)
		http.Error(w, "upstream down", http.StatusBadGateway)
	}))
	defer primary.Close()
	alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&altHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Code":1000,"X":"ok"}`))
	}))
	defer alt.Close()

	c, err := NewClient(Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.retryBackoff = time.Millisecond
	c.CoreBase = primary.URL
	c.VPNBase = primary.URL
	c.AltBase = alt.URL

	var out struct {
		Code int    `json:"Code"`
		X    string `json:"X"`
	}
	if err := c.CoreGet(context.Background(), "/some/core/path", &out, true); err != nil {
		t.Fatalf("CoreGet via alternate host failed: %v", err)
	}
	if out.X != "ok" {
		t.Fatalf("response X = %q, want ok", out.X)
	}
	if atomic.LoadInt32(&primaryHits) != 3 {
		t.Fatalf("primary hits = %d, want 3 attempts", primaryHits)
	}
	if atomic.LoadInt32(&altHits) != 1 {
		t.Fatalf("alt hits = %d, want 1", altHits)
	}
}

// A connection that is closed before any response is a transport error; it must
// take the same alternate-host path as a 5xx.
func TestDoFallsBackAfterTransportError(t *testing.T) {
	var primaryHits, altHits int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&primaryHits, 1)
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, herr := hj.Hijack(); herr == nil {
				_ = conn.Close()
				return
			}
		}
		http.Error(w, "no answer", http.StatusBadGateway)
	}))
	defer primary.Close()
	alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&altHits, 1)
		_, _ = w.Write([]byte("{\"Code\":1000,\"X\":\"ok\"}"))
	}))
	defer alt.Close()

	c, err := NewClient(Options{Timeout: 5 * time.Second, RetryBackoff: time.Millisecond})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.CoreBase = primary.URL
	c.VPNBase = primary.URL
	c.AltBase = alt.URL

	var out struct {
		X string `json:"X"`
	}
	if err := c.CoreGet(context.Background(), "/path", &out, true); err != nil {
		t.Fatalf("CoreGet: %v", err)
	}
	if out.X != "ok" {
		t.Fatalf("X = %q, want ok", out.X)
	}
	if atomic.LoadInt32(&primaryHits) != 3 {
		t.Fatalf("primary hits = %d, want 3", primaryHits)
	}
	if atomic.LoadInt32(&altHits) != 1 {
		t.Fatalf("alt hits = %d, want 1", altHits)
	}
}
