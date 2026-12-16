// SPDX-License-Identifier: GPL-3.0-or-later
// certpin prints the SHA-256 SPKI pin (base64) of every certificate in the
// chain served for a host, to compare against Proton's published pins.
package main

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: certpin host")
		return
	}
	host := os.Args[1]
	conn, err := tls.Dial("tcp", host+":443", &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer conn.Close()
	for i, c := range conn.ConnectionState().PeerCertificates {
		h := sha256.Sum256(c.RawSubjectPublicKeyInfo)
		fmt.Printf("%d %s pin=sha256/%s subject=%s issuer=%s\n", i, c.Subject.CommonName, base64.StdEncoding.EncodeToString(h[:]), c.Subject.CommonName, c.Issuer.CommonName)
	}
}
