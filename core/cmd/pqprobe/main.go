// SPDX-License-Identifier: GPL-3.0-or-later
// pqprobe measures which TLS key-exchange group a Proton Stealth entry picks.
// It exists only as a diagnostic: it is not part of the Android build.
package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"strings"
	"sync"
	"time"
)

func groupName(id tls.CurveID) string {
	switch id {
	case tls.X25519MLKEM768:
		return "X25519MLKEM768 (PQ hybrid)"
	case tls.X25519:
		return "X25519 (classical)"
	case tls.CurveP256:
		return "P-256"
	case tls.CurveP384:
		return "P-384"
	default:
		return fmt.Sprintf("curve %d", id)
	}
}

func probe(addr, sni string) string {
	d := tls.Dialer{
		Config: &tls.Config{
			InsecureSkipVerify: true, // Proton rotates entry certs; see stealth TOFU
			ServerName:         sni,
			MinVersion:         tls.VersionTLS13,
			CurvePreferences:   []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256},
		},
		NetDialer: nil,
	}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return fmt.Sprintf("%s via sni %q: ERROR %v", addr, sni, err)
	}
	defer conn.Close()
	st := conn.(*tls.Conn).ConnectionState()
	return fmt.Sprintf("%s via sni %q: tls=0x%04x group=%s", addr, sni, st.Version, groupName(st.CurveID))
}

func main() {
	var entries, snis string
	flag.StringVar(&entries, "entries", "", "comma separated ip:port")
	flag.StringVar(&snis, "snis", "www.microsoft.com", "comma separated SNI names")
	flag.Parse()
	if entries == "" {
		fmt.Println("usage: pqprobe -entries ip:443,... [-snis cn1,cn2]")
		return
	}
	var wg sync.WaitGroup
	for _, addr := range strings.Split(entries, ",") {
		for _, sni := range strings.Split(snis, ",") {
			wg.Add(1)
			go func(a, s string) {
				defer wg.Done()
				fmt.Println(probe(a, s))
			}(strings.TrimSpace(addr), strings.TrimSpace(sni))
		}
	}
	wg.Wait()
	time.Sleep(50 * time.Millisecond)
}
