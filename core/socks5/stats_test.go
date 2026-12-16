// SPDX-License-Identifier: GPL-3.0-or-later
package socks5

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestErrorClassStructured(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"deadline", context.DeadlineExceeded, "timeout"},
		{"dns type", &net.DNSError{Err: "no such host", Name: "target.invalid"}, "dns"},
		{"refused errno", refused, "refused"},
		{"wrapped dns text", errors.New("tunnel: resolve \"target.invalid\": lookup failed"), "dns"},
		{"unknown", errors.New("something odd"), "error"},
		{"nil", nil, "ok"},
	}
	for _, c := range cases {
		if got := errorClass(c.err); got != c.want {
			t.Errorf("%s: errorClass = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestReplyForErrorUsesClasses(t *testing.T) {
	if got := replyForError(context.DeadlineExceeded); got != repHostUnreachable {
		t.Fatalf("timeout reply = %#x, want %#x", got, repHostUnreachable)
	}
	if got := replyForError(&net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}); got != repConnectionRefused {
		t.Fatalf("refused reply = %#x, want %#x", got, repConnectionRefused)
	}
	if got := replyForError(errors.New("odd")); got != repGeneralFailure {
		t.Fatalf("unknown reply = %#x, want %#x", got, repGeneralFailure)
	}
}

// socksRequest performs the greeting and a CONNECT request, returning the reply
// code and whether the server accepted.
func socksRequest(t *testing.T, c net.Conn, target string) byte {
	t.Helper()
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	greet := make([]byte, 2)
	if _, err := io.ReadFull(c, greet); err != nil {
		t.Fatalf("greeting reply: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(target)
	port := 0
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	req := []byte{5, 1, 0, 3, byte(len(host))}
	req = append(req, []byte(host)...)
	req = append(req, byte(port>>8), byte(port))
	if _, err := c.Write(req); err != nil {
		t.Fatalf("request: %v", err)
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(c, reply); err != nil {
		t.Fatalf("reply: %v", err)
	}
	return reply[1]
}

func TestConnectFailureCounters(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &Server{
		Listener:        ln,
		SummaryInterval: time.Hour, // keep the summary out of this test
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
		},
	}
	go func() { _ = srv.ListenAndServe(ctx) }()
	defer ln.Close()

	c, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if rep := socksRequest(t, c, "target.invalid:80"); rep != repConnectionRefused {
		t.Fatalf("reply = %#x, want refused", rep)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		ok, fails, _ := srv.Stats()
		if ok == 0 && fails["refused"] == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stats = ok %d, fails %v; want one refused failure", ok, fails)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSummaryLoopLogsConnectAndLatency(t *testing.T) {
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
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()

	var logMu sync.Mutex
	var logs []string
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &Server{
		Listener: ln,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
		SummaryInterval: 40 * time.Millisecond,
		Logf: func(format string, args ...any) {
			logMu.Lock()
			logs = append(logs, strings.TrimSpace(fmt.Sprintf(format, args...)))
			logMu.Unlock()
		},
	}
	go func() { _ = srv.ListenAndServe(ctx) }()
	defer ln.Close()

	c, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if rep := socksRequest(t, c, echoLn.Addr().String()); rep != 0 {
		t.Fatalf("CONNECT reply = %#x", rep)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		logMu.Lock()
		found := false
		for _, l := range logs {
			if strings.Contains(l, "summary:") && strings.Contains(l, "CONNECT ok") {
				found = true
			}
		}
		logMu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summary log within 3s; logs: %v", logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

