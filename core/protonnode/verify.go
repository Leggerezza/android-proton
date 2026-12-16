// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// dataProbeAddr is the target used to prove that traffic really crosses the
// tunnel: plain HTTP/1.1 on port 80, so no TLS is involved and the check also
// works when the exit blocks 443.
const dataProbeAddr = "www.gstatic.com:80"

// probeTunnelData sends one real request through dial and succeeds only if at
// least one byte comes back. It is used right after the WireGuard handshake
// (the tunnel is not reported as connected before this passes) and by the
// periodic health loop.
func probeTunnelData(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error), timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := dial(pctx, "tcp", dataProbeAddr)
	if err != nil {
		return fmt.Errorf("data probe: dial: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	req := "HEAD /generate_204 HTTP/1.1\r\nHost: www.gstatic.com\r\nConnection: close\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		return fmt.Errorf("data probe: write: %w", err)
	}
	buf := make([]byte, 1)
	n, err := conn.Read(buf)
	if n > 0 {
		return nil
	}
	if err == nil {
		err = errors.New("no bytes received")
	}
	return fmt.Errorf("data probe: read: %w", err)
}
