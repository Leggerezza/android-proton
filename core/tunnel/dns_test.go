// SPDX-License-Identifier: GPL-3.0-or-later
package tunnel

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func packReply(t *testing.T, id uint16, rcode dnsmessage.RCode, answers ...dnsmessage.Resource) []byte {
	t.Helper()
	name := dnsmessage.MustNewName("example.com.")
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, Response: true, RCode: rcode, RecursionAvailable: true},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
		Answers:   answers,
	}
	buf, err := msg.Pack()
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	return buf
}

func TestParseDNSAnswerA(t *testing.T) {
	name := dnsmessage.MustNewName("example.com.")
	reply := packReply(t, 0x1234, dnsmessage.RCodeSuccess,
		dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, 10}},
		},
	)
	got, err := parseDNSAnswer(reply, 0x1234, dnsmessage.TypeA)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got) != 1 || got[0] != netip.MustParseAddr("192.0.2.10") {
		t.Fatalf("addrs = %v, want 192.0.2.10", got)
	}
}

func TestParseDNSAnswerAAAA(t *testing.T) {
	name := dnsmessage.MustNewName("example.com.")
	ip := netip.MustParseAddr("2001:db8::1").As16()
	reply := packReply(t, 7, dnsmessage.RCodeSuccess,
		dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AAAAResource{AAAA: ip},
		},
	)
	got, err := parseDNSAnswer(reply, 7, dnsmessage.TypeAAAA)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got) != 1 || got[0].String() != "2001:db8::1" {
		t.Fatalf("addrs = %v, want 2001:db8::1", got)
	}
	// Asking for A when the reply has only AAAA gives no addresses, no error.
	if got, err := parseDNSAnswer(reply, 7, dnsmessage.TypeA); err != nil || len(got) != 0 {
		t.Fatalf("A query against AAAA-only reply = %v, %v", got, err)
	}
}

func TestParseDNSAnswerNXDOMAIN(t *testing.T) {
	reply := packReply(t, 9, dnsmessage.RCodeNameError)
	_, err := parseDNSAnswer(reply, 9, dnsmessage.TypeA)
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
		t.Fatalf("NXDOMAIN must be a not-found DNSError, got %v", err)
	}
}

func TestParseDNSAnswerRejectsWrongID(t *testing.T) {
	reply := packReply(t, 1, dnsmessage.RCodeSuccess)
	if _, err := parseDNSAnswer(reply, 2, dnsmessage.TypeA); err == nil {
		t.Fatal("a reply with a different transaction id must be rejected")
	}
}

func TestResolveHostLiteralIPWithoutNetwork(t *testing.T) {
	tun := &Tunnel{dnsServer: netip.MustParseAddr("10.2.0.1")}
	got, err := tun.ResolveHost(context.Background(), "192.0.2.7")
	if err != nil || len(got) != 1 || got[0].String() != "192.0.2.7" {
		t.Fatalf("ResolveHost(IP) = %v, %v", got, err)
	}
}
