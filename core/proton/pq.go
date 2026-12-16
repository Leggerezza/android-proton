// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"context"
	"crypto/tls"
	"net"
	"time"
)

// MeasureAPIKeyExchange completes a TLS handshake with the Proton API and
// reports the negotiated group. It needs no session, so the setting screen can
// show a measured value before anyone signs in. Certificate validation stays on:
// this is the real API host, not the rotating Stealth entry.
func MeasureAPIKeyExchange(ctx context.Context, host string) (string, error) {
	if host == "" {
		host = "api.protonmail.ch"
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
	}
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 8 * time.Second},
		Config: &tls.Config{
			ServerName:       host,
			MinVersion:       tls.VersionTLS13,
			CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256},
		},
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, "443"))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	cs := conn.(*tls.Conn).ConnectionState()
	if perr := verifySPKIPin(cs); perr != nil {
		return "", perr
	}
	group := GroupName(cs.CurveID)
	apilastgroup.Store(group)
	return group, nil
}
