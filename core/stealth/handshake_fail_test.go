// SPDX-License-Identifier: GPL-3.0-or-later
package stealth

import (
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// A peer that accepts TCP and closes during the TLS handshake makes every
// attempt fail with EOF. The bind must classify the failure, remember it per
// SNI, rotate the SNI and stop after maxTLSFailsPerEntry attempts.
func TestHandshakeEOFIsClassifiedRecordedAndCapped(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	var accepted int32
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			atomic.AddInt32(&accepted, 1)
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 4096)
				_, _ = c.Read(buf) // read the ClientHello, then close without replying
			}(c)
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	fs := &fakeStats{ok: map[string]int{}, fail: map[string]int{}}
	b, err := NewBind(Config{
		ServerIP:         "127.0.0.1",
		Port:             port,
		ServerNames:      []string{"a.example", "b.example", "c.example", "d.example"},
		Hello:            DefaultHello,
		SNIStats:         fs,
		DialTimeout:      2 * time.Second,
		HandshakeTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewBind: %v", err)
	}

	var snis []string
	for i := 0; i < maxTLSFailsPerEntry; i++ {
		snis = append(snis, b.ServerName())
		if _, herr := b.getConn(); herr == nil {
			t.Fatalf("attempt %d: handshake unexpectedly succeeded", i)
		}
	}
	if int(atomic.LoadInt32(&accepted)) != maxTLSFailsPerEntry {
		t.Fatalf("accepted %d connections, want %d", accepted, maxTLSFailsPerEntry)
	}
	if b.tlsFails != maxTLSFailsPerEntry {
		t.Fatalf("tlsFails = %d, want %d", b.tlsFails, maxTLSFailsPerEntry)
	}
	seen := map[string]bool{}
	total := 0
	for s, n := range fs.fail {
		total += n
		if seen[s] {
			t.Fatalf("SNI %q recorded more than once", s)
		}
		seen[s] = true
	}
	if total != maxTLSFailsPerEntry {
		t.Fatalf("recorded %d failures, want %d", total, maxTLSFailsPerEntry)
	}
	used := map[string]bool{}
	for _, s := range snis {
		if used[s] {
			t.Fatalf("SNI %q was reused inside one connection", s)
		}
		used[s] = true
	}
}
