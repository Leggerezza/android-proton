// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"math/big"
	"strings"
	"testing"
	"time"
)

func testCert(t *testing.T, dnsName string) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{dnsName},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("cert: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return cert
}

func TestPinsForHost(t *testing.T) {
	cases := []struct {
		host string
		want int
	}{
		{"api.protonmail.ch", 3},
		{"api.protonvpn.ch", 3},
		{"vpn-api.proton.me", 3},
		{"verify.proton.me", 3},
		{"example.com", 0},
		{"protonmail.ch.evil.example", 0},
	}
	for _, c := range cases {
		if got := len(pinsForHost(c.host)); got != c.want {
			t.Errorf("pinsForHost(%q) = %d pins, want %d", c.host, got, c.want)
		}
	}
}

func TestVerifySPKIPinRejectsForeignCert(t *testing.T) {
	cert := testCert(t, "api.protonmail.ch")
	err := verifySPKIPinFor("api.protonmail.ch", []*x509.Certificate{cert})
	if err == nil {
		t.Fatal("foreign certificate must not match Proton's published pins")
	}
	if !strings.Contains(err.Error(), "SPKI pin mismatch") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestVerifySPKIPinAcceptsPublishedPin(t *testing.T) {
	cert := testCert(t, "api.protonmail.ch")
	old := spkiPinGroups["api.proton"]
	spkiPinGroups["api.proton"] = []string{leafSPKIPin(cert)}
	t.Cleanup(func() { spkiPinGroups["api.proton"] = old })
	if err := verifySPKIPinFor("api.protonmail.ch", []*x509.Certificate{cert}); err != nil {
		t.Fatalf("matching pin rejected: %v", err)
	}
}

func TestVerifySPKIPinIgnoresUnknownHost(t *testing.T) {
	cert := testCert(t, "example.com")
	if err := verifySPKIPinFor("example.com", []*x509.Certificate{cert}); err != nil {
		t.Fatalf("non-Proton host should only require normal validation: %v", err)
	}
}
