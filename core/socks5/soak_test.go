// SPDX-License-Identifier: GPL-3.0-or-later
package socks5

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// socksEchoOnce opens one SOCKS5 CONNECT to target, sends a short payload and
// expects it echoed back. It is the client side of the concurrency test.
func socksEchoOnce(socksAddr, target string) error {
	c, err := net.DialTimeout("tcp", socksAddr, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	greet := make([]byte, 2)
	if _, err := io.ReadFull(c, greet); err != nil {
		return err
	}
	if greet[0] != 5 || greet[1] != 0 {
		return fmt.Errorf("greeting reply %v", greet)
	}
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		return err
	}
	req := []byte{5, 1, 0, 1, 127, 0, 0, 1}
	if host != "127.0.0.1" {
		req = []byte{5, 1, 0, 3, byte(len(host))}
		req = append(req, []byte(host)...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		return err
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(c, reply); err != nil {
		return err
	}
	if reply[1] != 0 {
		return fmt.Errorf("CONNECT reply %#x", reply[1])
	}
	payload := []byte("concurrency-check")
	if _, err := c.Write(payload); err != nil {
		return err
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(c, buf); err != nil {
		return err
	}
	if string(buf) != string(payload) {
		return fmt.Errorf("echo mismatch")
	}
	return nil
}

// Many clients connecting at once must all succeed and every CONNECT must be
// counted; nothing may be leaked or wedge the listener.
func TestConcurrentConnectsStayStable(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &Server{
		Listener:        ln,
		SummaryInterval: time.Hour,
		MaxConns:        64,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}
	go func() { _ = srv.ListenAndServe(ctx) }()
	defer ln.Close()

	const clients = 40
	const perClient = 10
	var wg sync.WaitGroup
	var failures int32
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perClient; j++ {
				if err := socksEchoOnce(ln.Addr().String(), echoLn.Addr().String()); err != nil {
					atomic.AddInt32(&failures, 1)
				}
			}
		}()
	}
	wg.Wait()
	if n := atomic.LoadInt32(&failures); n != 0 {
		t.Fatalf("%d of %d concurrent CONNECTs failed", n, clients*perClient)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		ok, fails, _ := srv.Stats()
		if ok == clients*perClient && len(fails) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stats after concurrency run: ok=%d fails=%v, want %d/0", ok, fails, clients*perClient)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
