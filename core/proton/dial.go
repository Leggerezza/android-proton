// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
)

// hostDialer remembers the last address that worked for each host. On the
// networks Proton is used from, DNS lookups fail routinely (poisoned resolver,
// local fake-ip DNS) while the previously resolved API address still works, so
// a cached IP is tried before asking the resolver again.
type hostDialer struct {
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	lookup func(ctx context.Context, host string) ([]string, error)

	mu   sync.Mutex
	last map[string]string
}

func newHostDialer(
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
	lookup func(ctx context.Context, host string) ([]string, error),
) *hostDialer {
	return &hostDialer{dial: dial, lookup: lookup, last: map[string]string{}}
}

func (d *hostDialer) cached(host string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.last[strings.ToLower(host)]
}

func (d *hostDialer) remember(host, ip string) {
	d.mu.Lock()
	d.last[strings.ToLower(host)] = ip
	d.mu.Unlock()
}

// DialContext dials literal addresses directly; for host names it tries the
// last known good address first, then resolves and tries every answer.
func (d *hostDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return d.dial(ctx, network, addr)
	}
	if net.ParseIP(host) != nil {
		return d.dial(ctx, network, addr)
	}
	if ip := d.cached(host); ip != "" {
		if c, derr := d.dial(ctx, network, net.JoinHostPort(ip, port)); derr == nil {
			return c, nil
		}
		// The cached address stopped working: fall through to a fresh lookup.
	}
	ips, lerr := d.lookup(ctx, host)
	if lerr != nil {
		return nil, lerr
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("proton: no addresses for %s", host)
	}
	var lastErr error
	for _, ip := range ips {
		c, derr := d.dial(ctx, network, net.JoinHostPort(ip, port))
		if derr == nil {
			d.remember(host, ip)
			return c, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}
