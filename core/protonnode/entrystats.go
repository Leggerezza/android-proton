// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"sort"
	"sync"
	"time"

	"github.com/leggerezza/android-proton/core/scan"
	"github.com/leggerezza/android-proton/core/store"
)

const (
	// entryStatsFile persists per-entry history across runs. The in-memory
	// badEntries map only survives one process; a restart used to forget that an
	// entry just failed.
	entryStatsFile = "entry_stats.json"
	maxEntryStats  = 500
	// entryFailureCooldown is how long an entry whose last connect failed is
	// skipped in favour of others (the in-memory badEntries cooldown is longer,
	// 10 minutes, for the process that saw the failure).
	entryFailureCooldown = 5 * time.Minute
	// entryRecentSuccessWindow: an entry that carried a verified tunnel in this
	// window is preferred when choosing candidates.
	entryRecentSuccessWindow = 24 * time.Hour
)

type entryStat struct {
	OK       int       `json:"ok"`
	Fail     int       `json:"fail"`
	LastOK   time.Time `json:"lastOk,omitempty"`
	LastFail time.Time `json:"lastFail,omitempty"`
}

// entryStatsStore is the history behind node scoring: which entries recently
// completed a real tunnel, which ones failed, and which are in a cooldown.
type entryStatsStore struct {
	mu sync.Mutex
	m  map[string]*entryStat
	st *store.Store
}

func newEntryStats(st *store.Store) *entryStatsStore {
	return &entryStatsStore{m: map[string]*entryStat{}, st: st}
}

func (s *entryStatsStore) load() {
	if s == nil || s.st == nil {
		return
	}
	var m map[string]*entryStat
	if err := s.st.ReadJSON(entryStatsFile, &m); err != nil || len(m) == 0 {
		return
	}
	s.mu.Lock()
	s.m = m
	s.mu.Unlock()
}

func (s *entryStatsStore) record(ip string, ok bool) {
	if s == nil || ip == "" {
		return
	}
	now := time.Now()
	s.mu.Lock()
	e := s.m[ip]
	if e == nil {
		e = &entryStat{}
		s.m[ip] = e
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

// cooling reports whether the entry's last connect failed recently. A success
// after the failure clears it.
func (s *entryStatsStore) cooling(ip string, now time.Time) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[ip]
	if e == nil || e.LastFail.IsZero() || now.Sub(e.LastFail) > entryFailureCooldown {
		return false
	}
	return !e.LastOK.After(e.LastFail)
}

// recentlyOK reports whether the entry completed a tunnel recently and has not
// failed since.
func (s *entryStatsStore) recentlyOK(ip string, now time.Time) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[ip]
	if e == nil || e.LastOK.IsZero() || now.Sub(e.LastOK) > entryRecentSuccessWindow {
		return false
	}
	return e.LastFail.IsZero() || e.LastOK.After(e.LastFail)
}

// summary reports how much history exists and how many entries are in the
// recent-success or cooling state right now.
func (s *entryStatsStore) summary() map[string]int {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	everOK, everFail, recent, cooling := 0, 0, 0, 0
	for _, e := range s.m {
		if e.OK > 0 {
			everOK++
		}
		if e.Fail > 0 {
			everFail++
		}
		if !e.LastOK.IsZero() && now.Sub(e.LastOK) <= entryRecentSuccessWindow &&
			(e.LastFail.IsZero() || e.LastOK.After(e.LastFail)) {
			recent++
		}
		if !e.LastFail.IsZero() && now.Sub(e.LastFail) <= entryFailureCooldown &&
			!e.LastOK.After(e.LastFail) {
			cooling++
		}
	}
	return map[string]int{
		"entries": len(s.m), "everSucceeded": everOK, "everFailed": everFail,
		"recentlyOK": recent, "cooling": cooling,
	}
}

func (s *entryStatsStore) save() {
	if s == nil || s.st == nil {
		return
	}
	s.mu.Lock()
	if len(s.m) > maxEntryStats {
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
		for _, x := range all[maxEntryStats:] {
			delete(s.m, x.k)
		}
	}
	payload := make(map[string]entryStat, len(s.m))
	for k, v := range s.m {
		payload[k] = *v
	}
	s.mu.Unlock()
	_ = s.st.WriteJSON(entryStatsFile, payload)
}

// engine helpers -------------------------------------------------------------

func (e *engine) markEntryGood(ip string) {
	if ip == "" {
		return
	}
	e.mu.Lock()
	delete(e.badEntries, ip)
	e.mu.Unlock()
	if e.entryStats != nil {
		e.entryStats.record(ip, true)
	}
}

func (e *engine) entryRecentlyOK(ip string) bool {
	return e.entryStats != nil && e.entryStats.recentlyOK(ip, time.Now())
}

// preferRecentSuccess puts entries that recently carried a verified tunnel
// first, keeping the relative order inside each group (RTT or scan order).
func preferRecentSuccess(results []scan.Result, recent func(entryIP string) bool) {
	if recent == nil {
		return
	}
	sort.SliceStable(results, func(i, j int) bool {
		hi, hj := recent(results[i].EntryIP), recent(results[j].EntryIP)
		if hi == hj {
			return false
		}
		return hi
	})
}
