// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"encoding/json"
	"sync"
	"time"
)

const certPinsFile = "cert_pins.json"

// certPins is a trust-on-first-use store: entry IP -> SHA-256 of its certificate.
// Proton rotates certificates, so a CA check is impossible; pinning still catches
// a silent swap by whoever terminates the outer TLS.
type certPins struct {
	mu   sync.Mutex
	m    map[string]string
	path string // "" = memory only
}

func (p *certPins) load(raw []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]string{}
	}
	_ = json.Unmarshal(raw, &p.m)
}

func (p *certPins) snapshot() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		return nil
	}
	b, _ := json.Marshal(p.m)
	return b
}

func (p *certPins) reset() {
	p.mu.Lock()
	p.m = map[string]string{}
	p.mu.Unlock()
}

func (p *certPins) Lookup(host string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.m[host]
	return v, ok
}

func (p *certPins) Store(host, fingerprint string) error {
	p.mu.Lock()
	if p.m == nil {
		p.m = map[string]string{}
	}
	p.m[host] = fingerprint
	p.mu.Unlock()
	return nil
}

// save writes the pins through the store when one is attached.
func (p *certPins) save(e *engine) {
	e.mu.Lock()
	st := e.store
	e.mu.Unlock()
	if st == nil {
		return
	}
	if data := p.snapshot(); len(data) > 0 {
		_ = st.WriteJSON(certPinsFile, json.RawMessage(data))
	}
	_ = time.Now
}
