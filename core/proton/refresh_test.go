// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Two callers reaching a 401 together must cause one refresh, not an error from
// the 10-second guard or a second one-time-token redemption.
func TestRefreshCoalescesConcurrentCallers(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/refresh" {
			http.NotFound(w, r)
			return
		}
		atomic.AddInt32(&hits, 1)
		time.Sleep(150 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Code":         1000,
			"AccessToken":  "new-access",
			"RefreshToken": "new-refresh",
			"UID":          "uid-1",
		})
	}))
	defer srv.Close()

	c, err := NewClient(Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.CoreBase = srv.URL
	c.VPNBase = srv.URL
	c.SetTokens(Tokens{UID: "uid-1", Access: "old-access", Refresh: "old-refresh"})

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- c.Refresh(context.Background())
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent refresh failed: %v", err)
		}
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("refresh hit the server %d times, want 1", n)
	}
	if got := c.Tokens().Access; got != "new-access" {
		t.Fatalf("access token = %q, want new-access", got)
	}
	if got := c.Tokens().Refresh; got != "new-refresh" {
		t.Fatalf("refresh token = %q, want new-refresh", got)
	}
}

func TestIsRefreshTokenRejected(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"401", &APIError{Status: 401}, true},
		{"400", &APIError{Status: 400}, true},
		{"422", &APIError{Status: 422}, true},
		{"400/2001", &APIError{Status: 400, Code: 2001}, true},
		{"500", &APIError{Status: 500}, false},
		{"transport", errors.New("timeout"), false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		if got := IsRefreshTokenRejected(c.err); got != c.want {
			t.Errorf("%s: IsRefreshTokenRejected = %v, want %v", c.name, got, c.want)
		}
	}
}
