// SPDX-License-Identifier: GPL-3.0-or-later
package stealth

import (
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
)

type fakeStats struct {
	ok, fail map[string]int
	recorded []string
}

func (f *fakeStats) Score(sni, hello string) (int, int) {
	return f.ok[sni], f.fail[sni]
}
func (f *fakeStats) Record(sni, hello string, ok bool) {
	if ok {
		f.ok[sni]++
	} else {
		f.fail[sni]++
	}
	f.recorded = append(f.recorded, sni+"/"+hello+"/"+map[bool]string{true: "ok", false: "fail"}[ok])
}

func newStatsBind(t *testing.T, names []string, stats SNIStats) *Bind {
	t.Helper()
	b, err := NewBind(Config{ServerIP: "192.0.2.10", ServerNames: names, Hello: DefaultHello, SNIStats: stats})
	if err != nil {
		t.Fatalf("NewBind: %v", err)
	}
	return b
}

func TestRotateSNIWithoutStatsUsesPoolOrder(t *testing.T) {
	b := newStatsBind(t, []string{"a.example", "b.example", "c.example"}, nil)
	if got := b.ServerName(); got != "a.example" {
		t.Fatalf("initial SNI = %q, want a.example", got)
	}
	b.rotateSNI()
	if got := b.ServerName(); got != "b.example" {
		t.Fatalf("after rotate SNI = %q, want b.example", got)
	}
	b.noteSNIFailure("b.example")
	b.rotateSNI()
	if got := b.ServerName(); got != "c.example" {
		t.Fatalf("after failing b, SNI = %q, want c.example", got)
	}
}

func TestRotateSNIPrefersHistoricallySuccessfulSNI(t *testing.T) {
	fs := &fakeStats{ok: map[string]int{"c.example": 3}, fail: map[string]int{"b.example": 2}}
	b := newStatsBind(t, []string{"a.example", "b.example", "c.example"}, fs)
	b.rotateSNI()
	if got := b.ServerName(); got != "c.example" {
		t.Fatalf("SNI = %q, want the one with the best history (c.example)", got)
	}
}

func TestRotateSNISkipsOneThatAlreadyFailedHere(t *testing.T) {
	fs := &fakeStats{ok: map[string]int{"c.example": 5}}
	b := newStatsBind(t, []string{"a.example", "b.example", "c.example"}, fs)
	b.noteSNIFailure("c.example")
	b.rotateSNI()
	if got := b.ServerName(); got != "b.example" {
		t.Fatalf("SNI = %q, want b.example (c already failed in this connection)", got)
	}
}

func TestRecordSNIReportsHelloAndOutcome(t *testing.T) {
	fs := &fakeStats{ok: map[string]int{}, fail: map[string]int{}}
	b := newStatsBind(t, []string{"a.example"}, fs)
	b.recordSNI("a.example", true)
	b.recordSNI("a.example", false)
	if len(fs.recorded) != 2 {
		t.Fatalf("recorded %d outcomes, want 2", len(fs.recorded))
	}
	if fs.recorded[0] != "a.example/"+DefaultHello.Str()+"/ok" {
		t.Fatalf("first record = %q", fs.recorded[0])
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestClassifyHandshakeError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"eof", io.EOF, "eof"},
		{"unexpected eof", io.ErrUnexpectedEOF, "eof"},
		{"reset", &net.OpError{Op: "read", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}}, "reset"},
		{"timeout", timeoutErr{}, "timeout"},
		{"alert", errors.New("remote error: tls: handshake failure"), "tls-alert"},
		{"not tls", errors.New("tls: first record does not look like a TLS handshake"), "not-tls"},
		{"other", errors.New("boom"), "other"},
		{"nil", nil, "ok"},
	}
	for _, c := range cases {
		if got := classifyHandshakeError(c.err); got != c.want {
			t.Errorf("%s: classifyHandshakeError = %q, want %q", c.name, got, c.want)
		}
	}
}
