// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"errors"
	"github.com/leggerezza/android-proton/core/store"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
)

// serverRow is what ListServers returns (a trimmed LogicalServer: the raw API
// object is far too large for a UI list and carries fields the app never uses).
type serverRow struct {
	Name         string  `json:"name"`
	ExitCountry  string  `json:"exitCountry"`
	EntryCountry string  `json:"entryCountry,omitempty"`
	City         string  `json:"city,omitempty"`
	Load         int     `json:"load"`
	Score        float64 `json:"score"`
	SecureCore   bool    `json:"secureCore"`
	P2P          bool    `json:"p2p,omitempty"`
	Tor          bool    `json:"tor,omitempty"`
	Streaming    bool    `json:"streaming,omitempty"`
	IPv6         bool    `json:"ipv6,omitempty"`
	EntryIP      string  `json:"entryIP,omitempty"`
	RTTMs        int64   `json:"rttMs,omitempty"`
	RTTSource    string  `json:"rttSource,omitempty"`
	Tier         int     `json:"tier"`
}

func serverRowOf(s *proton.LogicalServer) serverRow {
	row := serverRow{
		Name:         s.Name,
		ExitCountry:  s.ExitCountry,
		EntryCountry: s.EntryCountry,
		City:         s.City,
		Load:         s.Load,
		Score:        s.Score,
		SecureCore:   s.IsSecureCore(),
		P2P:          s.IsP2P(),
		Tor:          s.IsTor(),
		Streaming:    s.IsStreaming(),
		IPv6:         s.IsIPv6Supported(),
		Tier:         s.EffectiveTier(),
	}
	if ps := s.BestPhysical(); ps != nil {
		row.EntryIP = ps.EntryIP
	}
	return row
}

const (
	serverCacheFile = "servers.json"
	// serverCacheVersion is bumped whenever the stored shape changes. A cache
	// written by a newer build is ignored instead of being misread.
	serverCacheVersion = 1
	// The logical server list is not secret; caching it lets the node start
	// when Proton's API is unreachable (a routine event behind the GFW). The
	// 30-minute TTL from PROMPT.md 5.5 applies to *scan results*, not here; the
	// server list itself stays usable for a week, and beyond that only as a
	// clearly logged degraded fallback.
	serverCacheMaxAge = 7 * 24 * time.Hour
	// maxCandidates caps the probe list so a fresh start stays bounded.
	maxCandidates = 120
)

type serverCache struct {
	Version int                    `json:"version,omitempty"`
	At      time.Time              `json:"at"`
	Source  string                 `json:"source,omitempty"`
	List    []proton.LogicalServer `json:"list"`
}

// readServerCache loads the cached list and rejects a cache from a newer,
// unknown format. Missing/corrupt files are not errors (there simply is no
// cache yet).
func readServerCache(st *store.Store, logf func(string, ...any)) (serverCache, bool) {
	var c serverCache
	if st == nil {
		return serverCache{}, false
	}
	if err := st.ReadJSON(serverCacheFile, &c); err != nil {
		return serverCache{}, false
	}
	if c.Version > serverCacheVersion {
		if logf != nil {
			logf("servers: ignoring cache v%d written by a newer build", c.Version)
		}
		return serverCache{}, false
	}
	if len(c.List) == 0 {
		return serverCache{}, false
	}
	return c, true
}

func cacheSource(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// servers returns the logical server list: API first, then the cached copy.
func (e *engine) servers(ctx context.Context) ([]proton.LogicalServer, error) {
	e.mu.Lock()
	c := e.client
	st := e.store
	e.mu.Unlock()
	if c == nil {
		return nil, errNotInitialized
	}
	// The API is routinely unreachable on the networks this node is built for.
	// Waiting out its 30 s timeout before falling back made Connect look frozen,
	// so a usable cache is served immediately and refreshed in the background.
	if st != nil {
		if cached, ok := readServerCache(st, e.logfOrNil); ok && time.Since(cached.At) < serverCacheMaxAge {
			if e.serversGate.tryStart(time.Now()) {
				e.logfOrNil("servers: %d cached servers (%s old, v%d, source %s), refreshing in the background",
					len(cached.List), time.Since(cached.At).Truncate(time.Minute),
					cached.Version, cacheSource(cached.Source))
				go e.refreshServersAsync(c, st)
			}
			return cached.List, nil
		}
	}
	list, err := c.Logicals(ctx)
	if err == nil && len(list) > 0 {
		e.markAuthValid()
		if st != nil {
			if werr := st.WriteJSON(serverCacheFile, &serverCache{
				Version: serverCacheVersion, At: time.Now(), Source: "api", List: list,
			}); werr != nil {
				e.logfOrNil("servers: cannot cache list: %v", werr)
			}
		}
		e.logfOrNil("servers: %d logical servers from the API", len(list))
		e.logAPIKeyExchange()
		e.saveSecurityState()
		return list, nil
	}
	if err == nil {
		err = errors.New("the API returned an empty server list")
	}
	if isAuthError(err) {
		e.markAuthExpired(err)
	}
	if st != nil {
		// Degraded mode: a structurally valid cache is served even after its
		// normal lifetime, because the alternative is no server list at all.
		if cached, ok := readServerCache(st, e.logfOrNil); ok {
			age := time.Since(cached.At)
			stale := ""
			if age > serverCacheMaxAge {
				stale = "stale "
			}
			e.logfOrNil("servers: API unavailable (%v); using %s%d cached servers from %s (v%d, source %s)",
				err, stale, len(cached.List), cached.At.Format(time.RFC3339),
				cached.Version, cacheSource(cached.Source))
			return cached.List, nil
		}
	}
	return nil, err
}

// selectCandidates turns the server list into an ordered candidate list for
// one connection attempt.
func selectCandidates(servers []proton.LogicalServer, cfg *startConfig, tier int) []proton.LogicalServer {
	// The exclusion list is a hard rule: a server in an excluded country is never
	// a candidate, not even when the user pinned that country explicitly.
	if len(cfg.ExcludeCountries) > 0 {
		banned := make(map[string]struct{}, len(cfg.ExcludeCountries))
		for _, cc := range cfg.ExcludeCountries {
			banned[strings.ToUpper(strings.TrimSpace(cc))] = struct{}{}
		}
		kept := make([]proton.LogicalServer, 0, len(servers))
		for _, s := range servers {
			if _, bad := banned[strings.ToUpper(s.ExitCountry)]; bad {
				continue
			}
			kept = append(kept, s)
		}
		servers = kept
	}
	// "US-CA" pins a region rather than a country: the exit country is still US,
	// but the logical server names carry the state (US-CA#12), so a prefix match
	// gives the user a west-coast exit about 60 ms closer than US-CO/US-NY.
	country, prefix := cfg.Country, ""
	if i := strings.IndexByte(country, '-'); i > 0 {
		prefix, country = country[:i+3], country[:i]
	}
	base := proton.Filter{
		Country:    country,
		NamePrefix: prefix,
		SecureCore: cfg.SecureCore,
		Name:       cfg.Server,
		TrustTier:  tier,
	}
	if cfg.Server != "" || cfg.Country != "" {
		return proton.Select(servers, base)
	}
	var out []proton.LogicalServer
	seen := map[string]bool{}
	for _, cc := range cfg.Prefer {
		f := base
		f.Country = cc
		part := proton.Select(servers, f)
		for i := range part {
			if seen[part[i].Name] {
				continue
			}
			seen[part[i].Name] = true
			out = append(out, part[i])
			if len(out) >= maxCandidates {
				return out
			}
		}
	}
	if len(out) == 0 {
		// Preferred countries are all unavailable: fall back to the whole list.
		return proton.Select(servers, base)
	}
	return out
}

// candidate pairs a logical server with the physical machine that will be
// dialled.
type candidate struct {
	server *proton.LogicalServer
	phys   *proton.PhysicalServer
}

// probeCandidates runs the L1 check (TCP connect to the entry IP) exactly like
// the Windows baseline: dedupe by entry IP, probe 12 at a time, keep the first
// maxProbe reachable entries. Server-side scan levels L2/L3 are P3.
func (e *engine) probeCandidates(ctx context.Context, servers []proton.LogicalServer, port int, cfg startConfig) []candidate {
	timeout := time.Duration(cfg.ProbeTimeoutMs) * time.Millisecond
	var cands []candidate
	var cooled []candidate
	seen := map[string]bool{}
	for i := range servers {
		s := &servers[i]
		for j := range s.Servers {
			ps := &s.Servers[j]
			if ps.Status != 1 || ps.X25519PublicKey == "" || seen[ps.EntryIP] {
				continue
			}
			seen[ps.EntryIP] = true
			c := candidate{server: s, phys: ps}
			if e.entryBad(ps.EntryIP) {
				cooled = append(cooled, c)
			} else {
				cands = append(cands, c)
			}
			if len(cands)+len(cooled) >= maxCandidates {
				break
			}
		}
		if len(cands)+len(cooled) >= maxCandidates {
			break
		}
	}
	if len(cands) == 0 {
		// Every entry is cooling down; a cooldown is a preference, not a ban.
		cands = cooled
		if len(cands) > 0 {
			e.logfOrNil("entry probe: every candidate is cooling down; trying them anyway")
		}
	}
	if len(cands) == 0 {
		return nil
	}
	var out []candidate
	const batch = 12
	for start := 0; start < len(cands) && len(out) < cfg.MaxProbe; start += batch {
		end := start + batch
		if end > len(cands) {
			end = len(cands)
		}
		errs := make([]error, end-start)
		var wg sync.WaitGroup
		for i := start; i < end; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i-start] = probeTCP(ctx, net.JoinHostPort(cands[i].phys.EntryIP, strconv.Itoa(port)), timeout)
			}(i)
		}
		wg.Wait()
		for i := start; i < end; i++ {
			if errs[i-start] != nil {
				continue
			}
			e.logfOrNil("entry %s (%s) reachable", cands[i].phys.EntryIP, cands[i].server.Name)
			out = append(out, cands[i])
			if len(out) >= cfg.MaxProbe {
				break
			}
		}
	}
	if len(out) == 0 {
		e.logfOrNil("entry probe: nothing reachable, trying %s anyway", cands[0].server.Name)
		out = append(out, cands[0])
	}
	return out
}

func probeTCP(ctx context.Context, addr string, timeout time.Duration) error {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	_ = c.Close()
	return nil
}

// sortByScore is kept for the L2/L3 ranking that P3 adds; proton.Select
// already sorts by Score then Load, this helper only documents the intent.
func sortByScore(list []proton.LogicalServer) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Score != list[j].Score {
			return list[i].Score < list[j].Score
		}
		return list[i].Load < list[j].Load
	})
}

var _ = strings.TrimSpace

// refreshServersAsync refreshes the cached list without blocking connect.
func (e *engine) refreshServersAsync(c *proton.Client, st *store.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list, err := c.Logicals(ctx)
	if err == nil && len(list) == 0 {
		err = errors.New("empty server list")
	}
	if err != nil {
		if wait := e.serversGate.finish(time.Now(), err); wait > 0 {
			e.logfOrNil("servers: background refresh failed (%v); next attempt in %s", err, wait)
		}
		return
	}
	e.markAuthValid()
	if werr := st.WriteJSON(serverCacheFile, &serverCache{
		Version: serverCacheVersion, At: time.Now(), Source: "api", List: list,
	}); werr == nil {
		e.logfOrNil("servers: background refresh stored %d servers", len(list))
	}
	e.serversGate.finish(time.Now(), nil)
}
