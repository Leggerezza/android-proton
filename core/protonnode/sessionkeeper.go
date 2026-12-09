// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"net"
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
	e.session.setTokens(cl.Tokens())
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

// keepSession runs while a tunnel is up and renews the token on its own, so an
// expired session no longer forces the user to sign in again by hand.
func (e *engine) keepSession(ctx context.Context, t *tunnel.Tunnel, done <-chan struct{}) {
	ticker := time.NewTicker(refreshEvery)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := e.refreshThroughTunnel(rctx, t)
			cancel()
			if err != nil {
				e.logfOrNil("session: refresh through the tunnel failed: %v", err)
			}
		}
	}
}
