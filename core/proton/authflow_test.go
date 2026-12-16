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

// When Proton rejects both the access token and the refresh token with 401,
// the caller must be able to tell that this needs a fresh sign-in instead of
// retrying forever (the session keeper checks IsRefreshTokenRejected).
func TestAuthFailureSurfacesAsUnrecoverableRefresh(t *testing.T) {
	var refreshes int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			atomic.AddInt32(&refreshes, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Code":401,"Error":"Invalid access token"}`))
	}))
	defer srv.Close()

	c, err := NewClient(Options{Timeout: 5 * time.Second, RetryBackoff: time.Millisecond})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.CoreBase = srv.URL
	c.VPNBase = srv.URL
	c.AltBase = srv.URL
	c.SetTokens(Tokens{UID: "uid-1", Access: "old-access", Refresh: "old-refresh"})

	var out struct {
		Code int `json:"Code"`
	}
	gerr := c.CoreGet(context.Background(), "/vpn/v2/logicals", &out, true)
	if gerr == nil {
		t.Fatal("401 should fail the call")
	}
	if !IsRefreshTokenRejected(gerr) {
		t.Fatalf("error is not classified as a rejected refresh token: %v", gerr)
	}
	if n := atomic.LoadInt32(&refreshes); n != 1 {
		t.Fatalf("refresh attempts = %d, want 1", n)
	}
}
