// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"net"
	"strings"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
	"github.com/leggerezza/android-proton/core/stealth"
)

// logAPIKeyExchange reports the group the Proton API actually negotiated. It is
// logged once per distinct result so the claim stays tied to a measurement.
func (e *engine) logAPIKeyExchange() {
	group := proton.LastAPIGroup()
	if group == "" {
		return
	}
	e.mu.Lock()
	changed := e.apiGroup != group
	e.apiGroup = group
	e.mu.Unlock()
	if changed {
		e.logfOrNil("pq: api negotiated %s", group)
	}
}

// logEntryKeyExchange probes an entry once and states what it negotiates. uTLS
// does not expose the curve, so this side probe is the only honest source.
func (e *engine) logEntryKeyExchange(ip, sni string) {
	e.mu.Lock()
	if e.kexLogged == nil {
		e.kexLogged = map[string]bool{}
	}
	done := e.kexLogged[ip]
	e.mu.Unlock()
	if done {
		return
	}
	go func() {
		addr := net.JoinHostPort(ip, "443")
		group, err := stealth.ProbeKeyExchange(addr, sni, 6*time.Second)
		if err != nil {
			e.logfOrNil("pq: cannot probe %s: %v", ip, err)
			return
		}
		e.mu.Lock()
		e.kexLogged[ip] = true
		e.mu.Unlock()
		if strings.Contains(group, "PQ") {
			e.logfOrNil("pq: entry %s negotiates %s", ip, group)
			return
		}
		e.logfOrNil("pq: entry %s negotiates %s (server offers no hybrid group; client still offers X25519MLKEM768)",
			ip, group)
	}()
}
