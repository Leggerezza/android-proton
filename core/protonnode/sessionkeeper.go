// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
	"github.com/leggerezza/android-proton/core/tunnel"
)

// refreshEvery is how often the keeper looks at the session while a tunnel is
// up. Proton's access tokens last hours, so this is cheap and leaves plenty of
// room to renew before expiry.
const refreshEvery = 10 * time.Minute

// refreshThroughTunnel renews the access token with the API request itself sent
// through the tunnel (proton.Options.Dialer = tunnel.DialContext). That is the
// only way to refresh on a network that blocks Proton's API: the request leaves
// from the Proton exit, not from the campus Wi-Fi.
func (e *engine) refreshThroughTunnel(ctx context.Context, t *tunnel.Tunnel) error {
	// Resolve the API where the tunnel cannot help: the system resolver.
	apiIP := ""
	if ips, lerr := net.LookupHost("api.protonmail.ch"); lerr == nil && len(ips) > 0 {
		apiIP = ips[0]
	} else {
		// The system resolver is flaky on the networks this node targets; reuse
		// the last address that worked instead of letting the tunnel resolver
		// (which cannot see Proton's API) answer.
		e.mu.Lock()
		apiIP = e.apiIP
		e.mu.Unlock()
		if apiIP != "" {
			e.logfOrNil("session: API lookup failed (%v), reusing last known IP %s", lerr, apiIP)
		}
	}
	cl, err := proton.NewClient(proton.Options{
		Dialer:  t.DialContext,
		APIIP:   apiIP,
		Timeout: 25 * time.Second,
	})
	if err != nil {
		return err
	}
	cl.SetTokens(e.session.tokens())
	if err := cl.Refresh(ctx); err != nil {
		return err
	}
	tokens := cl.Tokens()
	e.mu.Lock()
	// Keep the direct client in step, otherwise its next call uses the rotated
	// token and triggers a second, competing refresh.
	e.session.setTokens(tokens)
	if e.client != nil {
		e.client.SetTokens(tokens)
	}
	if apiIP != "" && apiIP != e.apiIP {
		e.apiIP = apiIP
	}
	e.mu.Unlock()
	e.session.UpdatedAt = time.Now()
	e.markSessionDirty()
	e.markAuthValid()
	e.logfOrNil("session: access token refreshed through the tunnel")
	// The certificate has its own lifetime (days); renewing it here keeps it
	// from ever expiring while the tunnel is the only way out.
	if err := e.ensureCertificateWith(ctx, cl); err != nil {
		e.logfOrNil("certificate: renewal through the tunnel failed: %v", err)
	}
	return nil
}

// refreshRetryMin is the first retry after a transient refresh failure; it
// doubles up to refreshEvery so a dead network does not trigger a tight loop.
const refreshRetryMin = time.Minute

// refreshRetryDelay is 1m, 2m, 4m, 8m then the normal 10m cadence.
func refreshRetryDelay(failures int) time.Duration {
	if failures <= 1 {
		return refreshRetryMin
	}
	d := refreshRetryMin << (failures - 1)
	if d > refreshEvery || d <= 0 {
		d = refreshEvery
	}
	return d
}

// isUnrecoverableRefresh separates "sign in again" from "try later".
func isUnrecoverableRefresh(err error) bool {
	if err == nil {
		return false
	}
	if proton.IsRefreshTokenRejected(err) {
		return true
	}
	return strings.Contains(err.Error(), "no refresh token")
}

// keepSession runs while a tunnel is up and renews the token on its own, so an
// expired session no longer forces the user to sign in again by hand. A
// rejected refresh token ends the loop and marks the session expired; transient
// failures retry with backoff instead of hammering Proton every tick.
func (e *engine) keepSession(ctx context.Context, t *tunnel.Tunnel) {
	wait := refreshEvery
	failures := 0
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := e.refreshThroughTunnel(rctx, t)
		cancel()
		if err == nil {
			failures = 0
			wait = refreshEvery
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if isUnrecoverableRefresh(err) {
			e.logfOrNil("auth: refresh token rejected (%v); sign-in required", err)
			e.markAuthExpired(fmt.Errorf("refresh token rejected: %w", err))
			return
		}
		failures++
		wait = refreshRetryDelay(failures)
		e.logfOrNil("session: refresh through the tunnel failed (%d): %v; retrying in %s",
			failures, err, wait)
	}
}
