// SPDX-License-Identifier: GPL-3.0-or-later
package stealth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"
)

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("cert: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// If a server does offer the hybrid group, the Chrome-fingerprinted client must
// actually negotiate it, proving the client side is ready before Proton ships it.
func TestChromeHelloNegotiatesPQWhenServerSupportsIt(t *testing.T) {
	cert := selfSignedCert(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates:     []tls.Certificate{cert},
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.X25519MLKEM768},
	})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	got := make(chan tls.CurveID, 1)
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			got <- 0
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_ = c.(*tls.Conn).Handshake()
		got <- c.(*tls.Conn).ConnectionState().CurveID
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	cfg := &utls.Config{ServerName: "example.com", InsecureSkipVerify: true}
	uc := utls.UClient(conn, cfg, utls.HelloChrome_Auto)
	_ = uc.SetDeadline(time.Now().Add(5 * time.Second))
	go func() { _ = uc.Handshake() }()

	select {
	case curve := <-got:
		if curve != 4588 {
			t.Fatalf("server negotiated %d, want 4588 (X25519MLKEM768)", curve)
		}
		t.Log("uTLS Chrome hello negotiated X25519MLKEM768 with a PQ-capable server")
	case <-time.After(6 * time.Second):
		t.Fatal("timeout")
	}
}
