// SPDX-License-Identifier: GPL-3.0-or-later
package scan

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type memStore struct {
	m map[string][]byte
}

var errMissing = errors.New("missing")

func (s *memStore) ReadJSON(name string, v any) error {
	raw, ok := s.m[name]
	if !ok {
		return errMissing
	}
	return json.Unmarshal(raw, v)
}

func (s *memStore) WriteJSON(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.m[name] = raw
	return nil
}

func TestSaveCacheStampsVersionAndSource(t *testing.T) {
	st := &memStore{m: map[string][]byte{}}
	c := &Cache{
		Level:   int(LevelTunnel),
		At:      time.Now(),
		Results: []Result{{EntryIP: "192.0.2.1", Server: "X#1"}},
	}
	if err := SaveCache(st, c); err != nil {
		t.Fatalf("SaveCache: %v", err)
	}
	got := LoadCache(st)
	if got == nil {
		t.Fatal("cache did not load")
	}
	if got.Version != cacheVersion {
		t.Fatalf("Version = %d, want %d", got.Version, cacheVersion)
	}
	if got.Source != "scan" {
		t.Fatalf("Source = %q, want scan", got.Source)
	}
}

func TestLoadCacheRejectsNewerVersion(t *testing.T) {
	st := &memStore{m: map[string][]byte{}}
	raw, _ := json.Marshal(&Cache{
		Version: cacheVersion + 1,
		At:      time.Now(),
		Level:   int(LevelTunnel),
		Results: []Result{{EntryIP: "192.0.2.1"}},
	})
	st.m[cacheFile] = raw
	if got := LoadCache(st); got != nil {
		t.Fatalf("a newer cache version must be ignored, got %+v", got)
	}
}

func TestLoadCacheAcceptsLegacyVersionZero(t *testing.T) {
	st := &memStore{m: map[string][]byte{}}
	raw, _ := json.Marshal(&Cache{
		At:      time.Now(),
		Level:   int(LevelTunnel),
		Results: []Result{{EntryIP: "192.0.2.1"}},
	})
	st.m[cacheFile] = raw
	if got := LoadCache(st); got == nil {
		t.Fatal("legacy cache without a version must still load")
	}
}
