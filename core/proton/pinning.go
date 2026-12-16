// SPDX-License-Identifier: GPL-3.0-or-later
package proton

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Proton publishes SPKI pins (SHA-256 of the leaf certificate's
// SubjectPublicKeyInfo, base64) in ProtonCore:
//
//	network/data/src/main/kotlin/me/proton/core/network/data/di/Constants.kt
//	  DEFAULT_SPKI_PINS
//
// Each service has a current pin plus a hot and a cold backup, so Proton can
// rotate the certificate without forcing every client to update at once.
// Regular TLS validation still runs first; the pin is an additional check on
// top of the system trust store (an evil CA cannot mint a matching key).
var spkiPinGroups = map[string][]string{
	// api.[protonmail|protonvpn].ch, [verify|verify-api].[protonmail|protonvpn].com
	"api.proton": {
		"drtmcR2kFkM8qJClsuWgUzxgBkePfRCkRpqUesyDmeE=", // current
		"YRGlaY0jyJ4Jw2/4M8FIftwbDIQfh8Sdro96CeEel54=", // hot backup
		"AfMENBVvOS8MnISprtvyPsjKlPooqh8nMB/pvCrpJpw=", // cold backup
	},
	// proton.me (vpn-api.proton.me, account.proton.me, verify.proton.me)
	"proton.me": {
		"CT56BhOTmj5ZIPgb/xD5mH8rY3BLo/MlhP7oPyJUEDo=", // current
		"35Dx28/uzN3LeltkCBQ8RHK0tlNSa2kCpCRGNp34Gxc=", // hot backup
		"qYIukVc63DEITct8sFT7ebIq5qsWmuscaIKeJx+5J5A=", // cold backup
	},
}

// pinsForHost maps a host name to Proton's published pin group. Unknown hosts
// get no extra pin (TLS chain validation still applies), so this only tightens
// checks for Proton's own domains.
func pinsForHost(host string) []string {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	switch {
	case h == "api.protonmail.ch" || h == "api.protonvpn.ch" ||
		strings.HasSuffix(h, ".protonmail.com") || strings.HasSuffix(h, ".protonvpn.com") ||
		strings.HasSuffix(h, ".protonmail.ch") || strings.HasSuffix(h, ".protonvpn.ch"):
		return spkiPinGroups["api.proton"]
	case h == "proton.me" || strings.HasSuffix(h, ".proton.me"):
		return spkiPinGroups["proton.me"]
	}
	return nil
}

// leafSPKIPin is the base64 SHA-256 of a certificate's SubjectPublicKeyInfo,
// the value Proton publishes as its pin.
func leafSPKIPin(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// verifySPKIPinFor checks certificate chain pins for host. It must run after
// the normal chain verification.
func verifySPKIPinFor(host string, certs []*x509.Certificate) error {
	pins := pinsForHost(host)
	if len(pins) == 0 {
		return nil
	}
	if len(certs) == 0 {
		return errors.New("proton: TLS peer sent no certificate")
	}
	got := leafSPKIPin(certs[0])
	for _, p := range pins {
		if subtle.ConstantTimeCompare([]byte(got), []byte(p)) == 1 {
			return nil
		}
	}
	return fmt.Errorf("proton: SPKI pin mismatch for %s (got sha256/%s); "+
		"if Proton rotated its certificate, update the app", host, got)
}

// verifySPKIPin is the VerifyConnection hook used by the API transport.
func verifySPKIPin(state tls.ConnectionState) error {
	return verifySPKIPinFor(state.ServerName, state.PeerCertificates)
}
