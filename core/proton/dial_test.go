// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
)

func pipeConn() (net.Conn, error) {
	a, b := net.Pipe()
	go func() { _ = b.Close() }()
	return a, nil
}

func TestHostDialerUsesCacheWhenDNSServerFails(t *testing.T) {
	var mu sync.Mutex
	var dialed []string
	lookups := 0
	lookup := func(ctx context.Context, host string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		lookups++
		if lookups == 1 {
			return []string{"192.0.2.10"}, nil
		}
		return nil, errors.New("dns down")
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, addr)
		mu.Unlock()
		return pipeConn()
	}
	d := newHostDialer(dial, lookup)
	c1, err := d.DialContext(context.Background(), "tcp", "api.example.test:443")
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	c1.Close()
	if len(dialed) != 1 || dialed[0] != "192.0.2.10:443" {
		t.Fatalf("dialed %v, want [192.0.2.10:443]", dialed)
	}
	// The resolver now fails, but the remembered address still works.
	c2, err := d.DialContext(context.Background(), "tcp", "api.example.test:443")
	if err != nil {
		t.Fatalf("dial through cached address failed: %v", err)
	}
	c2.Close()
	if lookups != 1 {
		t.Fatalf("lookups = %d, want 1 (cached address used)", lookups)
	}
}

func TestHostDialerRefreshesStaleCache(t *testing.T) {
	var mu sync.Mutex
	lookups := 0
	lookup := func(ctx context.Context, host string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		lookups++
		return []string{"192.0.2.1", "192.0.2.2"}, nil
	}
	working := "192.0.2.1"
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		good := addr == working+":443"
		mu.Unlock()
		if !good {
			return nil, errors.New("connection refused")
		}
		return pipeConn()
	}
	d := newHostDialer(dial, lookup)
	c, err := d.DialContext(context.Background(), "tcp", "api.example.test:443")
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	c.Close()
	if d.cached("api.example.test") != "192.0.2.1" {
		t.Fatalf("cache = %q, want 192.0.2.1", d.cached("api.example.test"))
	}
	// The old address stops answering; a new lookup finds the other one.
	working = "192.0.2.2"
	c2, err := d.DialContext(context.Background(), "tcp", "api.example.test:443")
	if err != nil {
		t.Fatalf("second dial: %v", err)
	}
	c2.Close()
	if d.cached("api.example.test") != "192.0.2.2" {
		t.Fatalf("cache after failover = %q, want 192.0.2.2", d.cached("api.example.test"))
	}
	if lookups != 2 {
		t.Fatalf("lookups = %d, want 2", lookups)
	}
}

func TestHostDialerPassesLiteralIPsThrough(t *testing.T) {
	looked := false
	d := newHostDialer(func(ctx context.Context, network, addr string) (net.Conn, error) {
		return pipeConn()
	}, func(ctx context.Context, host string) ([]string, error) {
		looked = true
		return nil, nil
	})
	c, err := d.DialContext(context.Background(), "tcp", "192.0.2.5:443")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c.Close()
	if looked {
		t.Fatal("literal IP must not trigger a DNS lookup")
	}
}
