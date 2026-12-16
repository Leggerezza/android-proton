// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestProbeTunnelDataSuccess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 256)
		_, _ = c.Read(buf)
		_, _ = c.Write([]byte("HTTP/1.1 204 No Content\r\n\r\n"))
	}()
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}
	if err := probeTunnelData(context.Background(), dial, 2*time.Second); err != nil {
		t.Fatalf("probe failed against a working listener: %v", err)
	}
}

func TestProbeTunnelDataNoResponse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		// Accept and never answer: the probe must time out, not hang.
		time.Sleep(2 * time.Second)
		_ = c.Close()
	}()
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}
	start := time.Now()
	err = probeTunnelData(context.Background(), dial, 200*time.Millisecond)
	if err == nil {
		t.Fatal("probe succeeded without any response")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("probe took %s, want it bounded by the timeout", d)
	}
}

func TestProbeTunnelDataDialError(t *testing.T) {
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("dial through the tunnel failed")
	}
	if err := probeTunnelData(context.Background(), dial, time.Second); err == nil {
		t.Fatal("probe succeeded with a failing dialer")
	}
}
