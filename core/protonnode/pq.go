// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"encoding/json"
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

// MeasureNow performs the API TLS probe and refreshes the cached state.
func MeasureNow() string {
	if eng == nil {
		return "{}"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	group, err := proton.MeasureAPIKeyExchange(ctx, "api.protonmail.ch")
	if err != nil {
		eng.logfOrNil("pq: api probe failed: %v", err)
	} else {
		eng.mu.Lock()
		eng.apiGroup = group
		eng.mu.Unlock()
		eng.saveSecurityState()
		eng.logfOrNil("pq: api negotiated %s (probe)", group)
	}
	return SecurityState()
}

// securityStateFile keeps the last measured groups so a restart (and an
// exported log) still shows evidence instead of "—".
const securityStateFile = "security.json"

func (e *engine) saveSecurityState() {
	e.mu.Lock()
	st := e.store
	api, entry, ip := e.apiGroup, e.entryGroup, e.entryGroupIP
	e.mu.Unlock()
	if st == nil {
		return
	}
	payload := map[string]string{"api": api, "entry": entry, "entryIP": ip}
	if b, err := json.Marshal(payload); err == nil {
		_ = st.WriteBytes(securityStateFile, b)
	}
}

// loadSecurityState is called from Init while e.mu is already held; it must not
// take the lock again (that deadlocked the whole engine at startup).
func (e *engine) loadSecurityState() {
	st := e.store
	if st == nil {
		return
	}
	var payload struct {
		API     string `json:"api"`
		Entry   string `json:"entry"`
		EntryIP string `json:"entryIP"`
	}
	if err := st.ReadJSON(securityStateFile, &payload); err != nil {
		return
	}
	if e.apiGroup == "" {
		e.apiGroup = payload.API
	}
	if e.entryGroup == "" {
		e.entryGroup = payload.Entry
		e.entryGroupIP = payload.EntryIP
	}
}

// SecurityState reports the measured key-exchange state of every surface, for
// the settings screen. Values are empty until a measurement happened; nothing
// here is assumed.
func SecurityState() string {
	if eng == nil {
		return "{}"
	}
	eng.mu.Lock()
	api, entry, ip := eng.apiGroup, eng.entryGroup, eng.entryGroupIP
	eng.mu.Unlock()
	out := map[string]string{
		"wireguard": "X25519 (Noise IK, server-side)",
		"note":      "entry group is measured with a side probe; the tunnel keeps the Chrome TLS fingerprint",
	}
	if api != "" {
		out["api"] = api
	}
	if entry != "" {
		out["entry"] = entry
		out["entryIP"] = ip
	}
	b, _ := json.Marshal(out)
	return string(b)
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
		e.entryGroup = group
		e.entryGroupIP = ip
		e.mu.Unlock()
		e.saveSecurityState()
		if strings.Contains(group, "PQ") {
			e.logfOrNil("pq: entry %s negotiates %s", ip, group)
			return
		}
		e.logfOrNil("pq: entry %s negotiates %s (server offers no hybrid group; client still offers X25519MLKEM768)",
			ip, group)
	}()
}
