// SPDX-License-Identifier: GPL-3.0-or-later
package stealth

import (
	"crypto/tls"
	"fmt"
	"time"
)

// ProbeKeyExchange opens a plain TLS 1.3 connection to addr with the same SNI and
// reports the group the server picks. uTLS does not expose the negotiated curve,
// so this side probe is how the client can state the truth instead of assuming.
// It is a diagnostic: the real connection keeps the Chrome fingerprint.
func ProbeKeyExchange(addr, sni string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	d := &tls.Dialer{Config: &tls.Config{
		InsecureSkipVerify: true, // the Stealth entry rotates certificates; TOFU pins it
		ServerName:         sni,
		MinVersion:         tls.VersionTLS13,
		CurvePreferences:   []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256},
	}}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	cs := conn.(*tls.Conn).ConnectionState()
	switch cs.CurveID {
	case tls.X25519MLKEM768:
		return "X25519MLKEM768 (PQ hybrid)", nil
	case tls.X25519:
		return "X25519 (classical)", nil
	default:
		return fmt.Sprintf("curve %d", uint16(cs.CurveID)), nil
	}
}
