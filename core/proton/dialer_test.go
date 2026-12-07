// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"context"
	"errors"
	"net"
	"testing"
)

// The session keeper depends on Options.Dialer replacing the direct dialer, so
// an API call can be forced through the tunnel.
func TestTransportUsesCustomDialer(t *testing.T) {
	called := 0
	opts := Options{
		Dialer: func(ctx context.Context, network, address string) (net.Conn, error) {
			called++
			return nil, errors.New("dialer reached")
		},
	}
	tr, err := Transport(opts)
	if err != nil {
		t.Fatalf("Transport: %v", err)
	}
	if tr.DialContext == nil {
		t.Fatal("Transport did not install a DialContext")
	}
	if _, err := tr.DialContext(context.Background(), "tcp", "api.protonmail.ch:443"); err == nil {
		t.Fatal("expected the custom dialer error")
	}
	if called != 1 {
		t.Fatalf("custom dialer called %d times, want 1", called)
	}
}
