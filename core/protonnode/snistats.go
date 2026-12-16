// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"sort"
	"sync"
	"time"

	"github.com/leggerezza/android-proton/core/stealth"
	"github.com/leggerezza/android-proton/core/store"
)

const (
	// sniStatsFile keeps TLS parameter-combination outcomes across runs.
	sniStatsFile = "sni_stats.json"
	// maxSNIStatsEntries bounds the file; old combinations are dropped first.
	maxSNIStatsEntries = 400
)

type sniStatEntry struct {
	OK       int       `json:"ok"`
	Fail     int       `json:"fail"`
	LastOK   time.Time `json:"lastOk,omitempty"`
	LastFail time.Time `json:"lastFail,omitempty"`
}

// sniStatsStore learns which (entry IP, SNI, ClientHello) combinations complete
// a TLS handshake. It answers the prompt's "record parameter-combination
// success rates" requirement without changing protocol behaviour: selection
// only reorders the existing safe SNI pool.
type sniStatsStore struct {
	mu sync.Mutex
	m  map[string]*sniStatEntry
	st *store.Store
}

func newSNIStats(st *store.Store) *sniStatsStore {
	return &sniStatsStore{m: map[string]*sniStatEntry{}, st: st}
}

func sniStatsKey(entry, sni, hello string) string {
	return entry + "|" + sni + "|" + hello
}

func (s *sniStatsStore) load() {
	if s == nil || s.st == nil {
		return
	}
	var m map[string]*sniStatEntry
	if err := s.st.ReadJSON(sniStatsFile, &m); err != nil || len(m) == 0 {
		return
	}
	s.mu.Lock()
	s.m = m
	s.mu.Unlock()
}

func (s *sniStatsStore) score(entry, sni, hello string) (int, int) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[sniStatsKey(entry, sni, hello)]; e != nil {
		return e.OK, e.Fail
	}
	return 0, 0
}

func (s *sniStatsStore) record(entry, sni, hello string, ok bool) {
	if s == nil {
		return
	}
	now := time.Now()
	s.mu.Lock()
	key := sniStatsKey(entry, sni, hello)
	e := s.m[key]
	if e == nil {
		e = &sniStatEntry{}
		s.m[key] = e
	}
	if ok {
		e.OK++
		e.LastOK = now
	} else {
		e.Fail++
		e.LastFail = now
	}
	s.mu.Unlock()
	s.save()
}

func (s *sniStatsStore) summary() map[string]int {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ok, fail := 0, 0
	for _, e := range s.m {
		ok += e.OK
		fail += e.Fail
	}
	return map[string]int{"combinations": len(s.m), "ok": ok, "fail": fail}
}

func (s *sniStatsStore) save() {
	if s == nil || s.st == nil {
		return
	}
	s.mu.Lock()
	// Prune the least recently used combinations before writing.
	if len(s.m) > maxSNIStatsEntries {
		type kv struct {
			k string
			t time.Time
		}
		all := make([]kv, 0, len(s.m))
		for k, v := range s.m {
			t := v.LastOK
			if v.LastFail.After(t) {
				t = v.LastFail
			}
			all = append(all, kv{k, t})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].t.After(all[j].t) })
		for _, x := range all[maxSNIStatsEntries:] {
			delete(s.m, x.k)
		}
	}
	payload := make(map[string]sniStatEntry, len(s.m))
	for k, v := range s.m {
		payload[k] = *v
	}
	s.mu.Unlock()
	_ = s.st.WriteJSON(sniStatsFile, payload)
}

// forEntry returns the stealth.SNIStats view for one entry IP.
func (s *sniStatsStore) forEntry(entry string) stealth.SNIStats {
	return entrySNIStats{s: s, entry: entry}
}

type entrySNIStats struct {
	s     *sniStatsStore
	entry string
}

func (e entrySNIStats) Score(sni, hello string) (int, int) { return e.s.score(e.entry, sni, hello) }
func (e entrySNIStats) Record(sni, hello string, ok bool)  { e.s.record(e.entry, sni, hello, ok) }
