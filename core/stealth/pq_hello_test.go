// SPDX-License-Identifier: GPL-3.0-or-later
package stealth

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"
)

// offeredGroups parses a ClientHello captured from a raw TCP connection and
// returns the supported_groups list (extension 0x000a).
func offeredGroups(t *testing.T, hello []byte) []uint16 {
	t.Helper()
	// TLS record: type(1) version(2) length(2)
	if len(hello) < 5+4 {
		t.Fatalf("short hello: %d", len(hello))
	}
	body := hello[5:]
	// Handshake: type(1) length(3)
	body = body[4:]
	if len(body) < 34 {
		t.Fatalf("short client hello body")
	}
	body = body[2+32:] // legacy_version + random
	if len(body) < 1 {
		t.Fatalf("no session id")
	}
	sidLen := int(body[0])
	body = body[1+sidLen:]
	if len(body) < 2 {
		t.Fatalf("no cipher suites")
	}
	csLen := int(binary.BigEndian.Uint16(body))
	body = body[2+csLen:]
	if len(body) < 1 {
		t.Fatalf("no compression")
	}
	compLen := int(body[0])
	body = body[1+compLen:]
	if len(body) < 2 {
		t.Fatalf("no extensions")
	}
	extLen := int(binary.BigEndian.Uint16(body))
	body = body[2:]
	if extLen > len(body) {
		extLen = len(body)
	}
	body = body[:extLen]
	for len(body) >= 4 {
		typ := binary.BigEndian.Uint16(body)
		l := int(binary.BigEndian.Uint16(body[2:]))
		if 4+l > len(body) {
			break
		}
		data := body[4 : 4+l]
		if typ == 0x000a && len(data) >= 2 {
			listLen := int(binary.BigEndian.Uint16(data))
			data = data[2:]
			if listLen > len(data) {
				listLen = len(data)
			}
			var groups []uint16
			for i := 0; i+2 <= listLen; i += 2 {
				groups = append(groups, binary.BigEndian.Uint16(data[i:]))
			}
			return groups
		}
		body = body[4+l:]
	}
	return nil
}

// The Stealth handshake must offer the post-quantum hybrid group. Proton's
// terminator does not accept it yet, but the client side is ready and must not
// silently drop it from the Chrome fingerprint.
func TestChromeHelloOffersPQ(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	got := make(chan []uint16, 1)
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		hdr := make([]byte, 5)
		if _, rerr := io.ReadFull(c, hdr); rerr != nil {
			got <- nil
			return
		}
		n := int(binary.BigEndian.Uint16(hdr[3:]))
		payload := make([]byte, n)
		if _, rerr := io.ReadFull(c, payload); rerr != nil {
			got <- nil
			return
		}
		full := append(append([]byte{}, hdr...), payload...)
		got <- offeredGroups(t, full)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	cfg := &utls.Config{ServerName: "www.microsoft.com", InsecureSkipVerify: true}
	uc := utls.UClient(conn, cfg, utls.HelloChrome_Auto)
	_ = uc.SetDeadline(time.Now().Add(5 * time.Second))
	go func() { _ = uc.Handshake() }()

	select {
	case groups := <-got:
		if groups == nil {
			t.Fatal("no client hello captured")
		}
		found := false
		for _, g := range groups {
			if g == 4588 {
				found = true
			}
		}
		if !found {
			t.Fatalf("supported_groups %v do not include 4588 (X25519MLKEM768)", groups)
		}
		t.Logf("supported_groups includes 4588 (X25519MLKEM768); total %d groups", len(groups))
	case <-time.After(6 * time.Second):
		t.Fatal("timed out waiting for the client hello")
	}
}
