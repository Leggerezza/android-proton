// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/leggerezza/android-proton/core/socks5"
	"github.com/leggerezza/android-proton/core/stealth"
	"github.com/leggerezza/android-proton/core/tunnel"
)

// Timing constants. A dropped tunnel is retried immediately with the entries
// that just worked; only repeated failures back off (2s, 5s, 15s, 30s, 60s).
// The health check runs every 15s, so two misses are caught within 30s instead
// of a minute.
const (
	healthCheckInterval = 15 * time.Second
	// A single probe can lose a race with a slow network; three consecutive
	// failures (45 s) is where the tunnel is really gone. Two was too eager and
	// caused reconnect storms on a shaky link.
	healthFailuresBeforeDead = 3
	// gameLockRounds is how many consecutive failures to the SAME entry are
	// retried before switching servers while gameLock is on (PROMPT.md 7:
	// switching servers kills every game session, so it is the last resort).
	gameLockRounds = 3
	// connectAttemptBudget caps one full selection + handshake + data check
	// cycle, so a chain of slow API calls, scans and handshakes can never make a
	// single "connect" take minutes.
	connectAttemptBudget = 90 * time.Second
	// Per-stage caps inside that budget.
	stageServersBudget = 20 * time.Second
	stageScanBudget    = 30 * time.Second
	stageCertBudget    = 15 * time.Second
	// dataCheckTimeout is how long one post-handshake traffic probe may take;
	// dataCheckAttempts gives a fresh tunnel a second chance because the first
	// request after the handshake can be lost while the path settles.
	dataCheckTimeout  = 8 * time.Second
	dataCheckAttempts = 2
	// stableTunnel: only a tunnel that stayed up this long resets the reconnect
	// failure counter. A tunnel that dies immediately must not cause an
	// immediate reconnect loop.
	stableTunnel = 30 * time.Second
)

// startConfig is the JSON accepted by Start(). Zero values pick the defaults
// documented on each field.
type startConfig struct {
	// Mode is "normal" or "game". Game mode forbids Secure Core and defaults to
	// the low-latency country order (PROMPT.md 7).
	Mode string `json:"mode,omitempty"`
	// Server pins one logical server by name, e.g. "JP#377".
	Server string `json:"server,omitempty"`
	// Country restricts the exit country (ISO code, e.g. "JP").
	Country string `json:"country,omitempty"`
	// Prefer is the country preference order used when neither Server nor
	// Country is set. Defaults to US,CA,NL (game mode: JP,HK,KR,SG,US).
	Prefer []string `json:"prefer,omitempty"`
	// SecureCore prefers two-hop servers (never allowed in game mode).
	SecureCore bool `json:"secureCore,omitempty"`
	// LockServer keeps the current server across reconnects; nil means the
	// default (true in game mode, false otherwise).
	LockServer *bool `json:"lockServer,omitempty"`
	// SocksPort is the loopback SOCKS5 port (default 1080).
	SocksPort int `json:"socksPort,omitempty"`
	// MTU is the tunnel MTU (default 1320; PROMPT.md 7 says start at 1280).
	MTU int `json:"mtu,omitempty"`
	// SNI overrides the TLS server name of the entry (default: rotated pool).
	SNI string `json:"sni,omitempty"`
	// Fingerprint selects the utls ClientHello: chrome|firefox|safari|edge|golang.
	Fingerprint string `json:"fingerprint,omitempty"`
	// HandshakeTimeoutSec bounds the WireGuard handshake (default 25).
	HandshakeTimeoutSec int `json:"handshakeTimeoutSec,omitempty"`
	// ProbeTimeoutMs bounds each L1 TCP probe (default 4000).
	ProbeTimeoutMs int `json:"probeTimeoutMs,omitempty"`
	// MaxProbe is how many reachable entries to try before giving up on this
	// round (default 3).
	MaxProbe int `json:"maxProbe,omitempty"`
	// Transport selects the outer transport: "stealth" (WireGuard in TLS/TCP,
	// default) or "udp" (plain WireGuard, much faster where UDP is allowed).
	Transport string `json:"transport,omitempty"`
	// IPv6 adds Proton's fixed IPv6 address to the interface, so applications can
	// reach IPv6 destinations (only on servers that advertise the IPv6 feature).
	IPv6 bool `json:"ipv6,omitempty"`
	// ExcludeCountries lists exit countries that must never be connected.
	ExcludeCountries []string `json:"excludeCountries,omitempty"`
	// ScanLevel is the verification depth used for automatic selection:
	// 3 (default; PROMPT.md 5.5: only a real WireGuard handshake counts),
	// 2 or 1 to trade correctness for speed.
	ScanLevel int `json:"scanLevel,omitempty"`
}

func (c *startConfig) applyDefaults() error {
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Mode == "" {
		c.Mode = "normal"
	}
	switch c.Mode {
	case "normal", "game":
	default:
		return fmt.Errorf("protonnode: unknown mode %q (normal|game)", c.Mode)
	}
	if c.Mode == "game" {
		if c.SecureCore {
			return errors.New("protonnode: Secure Core is not available in game mode")
		}
		if len(c.Prefer) == 0 {
			c.Prefer = []string{"JP", "HK", "KR", "SG", "US"}
		}
		if c.LockServer == nil {
			v := true
			c.LockServer = &v
		}
	}
	// No default country order outside game mode: a fixed list pins the user to
	// whatever the list author had in mind (US/CA/NL put an Asia user 150 ms+
	// away from every exit). With no preference the scan covers many countries
	// and the RTT pre-pass picks the nearest entry.
	for i := range c.Prefer {
		c.Prefer[i] = strings.ToUpper(strings.TrimSpace(c.Prefer[i]))
	}
	if c.SocksPort == 0 {
		c.SocksPort = 1080
	}
	if c.SocksPort < 1024 || c.SocksPort > 65535 {
		return fmt.Errorf("protonnode: socksPort %d out of range", c.SocksPort)
	}
	if c.MTU == 0 {
		c.MTU = tunnel.DefaultMTU
	}
	if c.MTU < 576 || c.MTU > 1500 {
		return fmt.Errorf("protonnode: mtu %d out of range", c.MTU)
	}
	if c.Fingerprint == "" {
		c.Fingerprint = "chrome"
	}
	if _, err := stealth.HelloFromName(c.Fingerprint); err != nil {
		return err
	}
	if c.HandshakeTimeoutSec <= 0 {
		c.HandshakeTimeoutSec = 25
	}
	if c.ProbeTimeoutMs <= 0 {
		c.ProbeTimeoutMs = 4000
	}
	if c.MaxProbe <= 0 {
		c.MaxProbe = 3
	}
	c.Transport = strings.ToLower(strings.TrimSpace(c.Transport))
	if c.Transport == "" {
		c.Transport = tunnel.TransportStealth
	}
	if c.Transport != tunnel.TransportStealth && c.Transport != tunnel.TransportUDP {
		return fmt.Errorf("protonnode: unknown transport %q (stealth|udp)", c.Transport)
	}
	for i := range c.ExcludeCountries {
		c.ExcludeCountries[i] = strings.ToUpper(strings.TrimSpace(c.ExcludeCountries[i]))
	}
	if c.ScanLevel == 0 {
		c.ScanLevel = 3
	}
	if c.ScanLevel < 1 || c.ScanLevel > 3 {
		return fmt.Errorf("protonnode: scanLevel %d out of range (1..3)", c.ScanLevel)
	}
	return nil
}

// runState is one Start()..Stop() window.
type runState struct {
	cfg    startConfig
	cancel context.CancelFunc
	done   chan struct{}

	mu          sync.Mutex
	tun         *tunnel.Tunnel
	socks       *socks5.Server
	socksAddr   string
	server      string
	entryIP     string
	sni         string
	handshakeMS int64
	startedAt   time.Time
	reconnects  int
	lastError   string
	exitIP      string
	// seq numbers the current connect attempt (trace id for logs).
	seq uint64
}

func (r *runState) setError(err error) {
	r.mu.Lock()
	if err != nil {
		r.lastError = err.Error()
	} else {
		r.lastError = ""
	}
	r.mu.Unlock()
}

func (r *runState) setConnected(server, entryIP, sni string, handshakeMS int64) {
	r.mu.Lock()
	r.server = server
	r.entryIP = entryIP
	r.sni = sni
	r.handshakeMS = handshakeMS
	r.startedAt = time.Now()
	r.lastError = ""
	r.mu.Unlock()
}

func (r *runState) setSocks(addr string) {
	r.mu.Lock()
	r.socksAddr = addr
	r.mu.Unlock()
}

func (r *runState) setTunnel(t *tunnel.Tunnel, s *socks5.Server) {
	r.mu.Lock()
	r.tun = t
	r.socks = s
	r.mu.Unlock()
}

func (r *runState) setAttemptSeq(n uint64) {
	r.mu.Lock()
	r.seq = n
	r.mu.Unlock()
}

func (r *runState) attemptSeq() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seq
}

func (r *runState) bumpReconnects() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reconnects++
	return r.reconnects
}

// Start connects in the background and returns immediately. Progress is
// observable through Status() and RecentLogs(); a failure to reach any server
// is retried every reconnectDelay seconds, it does not make Start() fail.
func Start(cfgJSON string) (string, error) {
	var cfg startConfig
	if cfgJSON != "" {
		if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
			return "", fmt.Errorf("protonnode: parse start config: %w", err)
		}
	}
	if err := cfg.applyDefaults(); err != nil {
		return "", err
	}

	eng.mu.Lock()
	if eng.client == nil {
		eng.mu.Unlock()
		return "", errNotInitialized
	}
	if eng.run != nil {
		eng.mu.Unlock()
		return "", errAlreadyRunning
	}
	if eng.session.Access == "" && eng.session.Refresh == "" {
		eng.mu.Unlock()
		return "", errNoSession
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &runState{cfg: cfg, cancel: cancel, done: make(chan struct{})}
	eng.run = run
	eng.runCfg = cfg
	eng.lastError = ""
	eng.state = stateScanning
	eng.mu.Unlock()

	eng.logfOrNil("start: mode %s, socks 127.0.0.1:%d, mtu %d, fingerprint %s",
		cfg.Mode, cfg.SocksPort, cfg.MTU, cfg.Fingerprint)
	go eng.supervise(ctx, run)
	return "", nil
}

// Stop tears the tunnel down. It is idempotent and bounded by 5s (PROMPT.md
// 5.2: stop SOCKS -> close active connections -> close UDP associations ->
// close WireGuard -> wait for goroutines).
func Stop() error {
	eng.mu.Lock()
	run := eng.run
	eng.mu.Unlock()
	if run == nil {
		return nil
	}
	eng.logfOrNil("stop: requested")
	run.cancel()
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		eng.logfOrNil("stop: goroutines did not finish within 5s")
	}
	run.mu.Lock()
	socks, tun := run.socks, run.tun
	run.mu.Unlock()
	if socks != nil && socks.Listener != nil {
		_ = socks.Listener.Close()
	}
	if tun != nil {
		_ = tun.Close()
	}
	eng.mu.Lock()
	if eng.run == run {
		eng.run = nil
	}
	eng.state = stateIdle
	eng.mu.Unlock()
	eng.logfOrNil("stop: done")
	return nil
}

// supervise is the reconnect loop: connect, serve, and on any failure retry
// after reconnectDelay. Every attempt re-runs server selection unless the
// game-lock policy says the current entry must be kept.
func (e *engine) supervise(ctx context.Context, run *runState) {
	defer close(run.done)
	attempt := 0
	sameServerFailures := 0
	lockedServer := run.cfg.Server
	for {
		if ctx.Err() != nil {
			e.setState(stateIdle)
			return
		}
		if attempt > 0 {
			e.setState(stateReconnecting)
			wait := reconnectWait(attempt)
			if wait > 0 {
				e.logfOrNil("reconnect: attempt %d in %s", attempt+1, wait)
				if !sleepCtx(ctx, wait) {
					e.setState(stateIdle)
					return
				}
			} else {
				e.logfOrNil("reconnect: attempt %d immediately", attempt+1)
			}
		}
		attempt++

		// While game-lock is on and the previous server still has retry budget,
		// keep hammering the same logical server instead of picking a new exit
		// (PROMPT.md 7: a server switch drops every game session).
		lock := run.cfg.LockServer != nil && *run.cfg.LockServer
		if lock && lockedServer != "" && sameServerFailures < gameLockRounds {
			run.cfg.Server = lockedServer
		} else if sameServerFailures >= gameLockRounds {
			e.logfOrNil("reconnect: %d failed rounds on %s, allowing a server switch", sameServerFailures, lockedServer)
			run.cfg.Server = ""
			lockedServer = ""
		}

		seq := e.nextAttemptSeq()
		run.setAttemptSeq(seq)
		if err := e.connectOnce(ctx, run); err != nil {
			if ctx.Err() != nil {
				e.setState(stateIdle)
				return
			}
			run.setError(err)
			code := failureCode(err)
			e.mu.Lock()
			e.lastError = err.Error()
			e.lastFailureStage = code
			e.mu.Unlock()
			e.connStats.result(false, code)
			e.logfOrNil("connect #%d failed [%s]: %v", seq, code, err)
			run.bumpReconnects()
			sameServerFailures++
			// A network that drops UDP cannot be fixed by retrying it: fall back to
			// Stealth (TCP/TLS) once the first round has failed.
			// A pinned server that keeps failing (its entry timed out at TLS) must not
			// trap the app: after a few rounds the run falls back to automatic
			// selection, while the preference itself is left untouched.
			if run.cfg.Server != "" && sameServerFailures >= gameLockRounds {
				e.logfOrNil("pinned server %s unreachable, falling back to automatic selection", run.cfg.Server)
				run.cfg.Server = ""
			}
			// The two transports fail for different reasons (UDP is blocked on some
			// networks, TCP/TLS on others), so switch in both directions instead of
			// retrying the same one forever.
			switch run.cfg.Transport {
			case tunnel.TransportUDP:
				e.logfOrNil("transport: UDP handshake failed, falling back to Stealth")
				run.cfg.Transport = tunnel.TransportStealth
			case tunnel.TransportStealth:
				if sameServerFailures >= 2 {
					e.logfOrNil("transport: Stealth handshakes keep failing, trying UDP")
					run.cfg.Transport = tunnel.TransportUDP
				}
			}
			continue
		}
		sameServerFailures = 0
		e.connStats.result(true, "")
		e.mu.Lock()
		e.lastFailureStage = ""
		e.mu.Unlock()
		e.setState(stateConnected)
		upStart := time.Now()
		if err := e.serve(ctx, run); err != nil {
			run.setError(err)
			e.logfOrNil("tunnel lost after %s: %v", time.Since(upStart).Truncate(time.Second), err)
		}
		e.teardown(run)
		if ctx.Err() != nil {
			e.setState(stateIdle)
			return
		}
		// Only a tunnel that stayed up resets the failure counter. A tunnel that
		// dies right after coming up keeps the counter, so the backoff grows
		// instead of reconnecting in a tight loop.
		if up := time.Since(upStart); up >= stableTunnel {
			attempt = 0
		} else {
			e.logfOrNil("reconnect: tunnel was up only %s, keeping the failure counter at %d",
				up.Truncate(time.Second), attempt)
		}
	}
}

// connectOnce performs one full selection + handshake cycle.
func (e *engine) connectOnce(parent context.Context, run *runState) error {
	ctx, budgetCancel := context.WithTimeout(parent, connectAttemptBudget)
	defer budgetCancel()
	e.setState(stateScanning)
	seq := run.attemptSeq()
	e.logfOrNil("connect #%d: selecting a server (transport %s, mode %s)", seq, run.cfg.Transport, run.cfg.Mode)
	e.mu.Lock()
	c := e.client
	tier := e.tier
	eng.mu.Unlock()
	if c == nil {
		return errNotInitialized
	}
	sctx, scancel := context.WithTimeout(ctx, stageServersBudget)
	servers, err := e.servers(sctx)
	scancel()
	if err != nil {
		return stageErr("servers", err)
	}
	candidates := selectCandidates(servers, &run.cfg, tier)
	if len(candidates) == 0 {
		return stageErr("scan", errors.New("no server matches the configured filter"))
	}
	port := stealthPort()
	if run.cfg.Transport == tunnel.TransportUDP {
		port = wireGuardUDPPort()
	}
	pctx, pcancel := context.WithTimeout(ctx, stageScanBudget)
	picks, err := e.pickCandidates(pctx, servers, candidates, run.cfg, port)
	pcancel()
	if err != nil {
		return stageErr("scan", err)
	}
	if len(picks) == 0 {
		return stageErr("scan", errors.New("no reachable Proton entry"))
	}
	cctx, ccancel := context.WithTimeout(ctx, stageCertBudget)
	certErr := e.ensureCertificate(cctx)
	ccancel()
	if certErr != nil {
		return stageErr("cert", certErr)
	}
	e.mu.Lock()
	kp, kperr := e.session.keyPair()
	e.mu.Unlock()
	if kperr != nil {
		return stageErr("local", kperr)
	}
	hello, err := stealth.HelloFromName(run.cfg.Fingerprint)
	if err != nil {
		return stageErr("local", err)
	}
	var lastErr error
	for i, cand := range picks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if cand.phys == nil || cand.phys.X25519PublicKey == "" {
			continue
		}
		e.setState(stateConnecting)
		e.logfOrNil("connect #%d: server %d/%d: %s (%s, %s) entry %s load %d%% secure-core=%v",
			seq, i+1, len(picks), cand.server.Name, cand.server.ExitCountry, cand.server.City,
			cand.phys.EntryIP, cand.server.Load, cand.server.IsSecureCore())
		// Proton only routes the fixed IPv6 /128 on servers that advertise the
		// feature; on the others adding the address would make IPv6 dials hang
		// instead of failing fast, so it is decided per server.
		enableIPv6 := run.cfg.IPv6 && cand.server.IsIPv6Supported()
		var sniStats stealth.SNIStats
		if e.sniStats != nil {
			sniStats = e.sniStats.forEntry(cand.phys.EntryIP)
		}
		tun, terr := tunnel.New(tunnel.Config{
			ServerIP:   cand.phys.EntryIP,
			Port:       port,
			ServerKey:  cand.phys.X25519PublicKey,
			PrivateKey: kp.X25519PrivateKey(),
			MTU:        run.cfg.MTU,
			SNI:        run.cfg.SNI,
			Hello:      hello,
			Transport:  run.cfg.Transport,
			EnableIPv6: enableIPv6,
			Logf:       e.logfOrNil,
			Pins:       &e.pins,
			SNIStats:   sniStats,
		})
		if terr != nil {
			e.markBadEntry(cand.phys.EntryIP)
			lastErr = stageErr("handshake", terr)
			e.logfOrNil("connect #%d: attempt failed [handshake]: %v", seq, terr)
			continue
		}
		start := time.Now()
		hsSec := run.cfg.HandshakeTimeoutSec
		if run.cfg.Transport == tunnel.TransportUDP {
			// UDP either answers quickly or the network drops it; waiting the full
			// Stealth timeout only delays the fallback.
			if hsSec > 8 {
				hsSec = 8
			}
		}
		hctx, hcancel := context.WithTimeout(ctx, time.Duration(hsSec)*time.Second)
		herr := tun.Start(hctx, time.Duration(hsSec)*time.Second)
		hcancel()
		if herr != nil {
			_ = tun.Close()
			e.markBadEntry(cand.phys.EntryIP)
			lastErr = stageErr("handshake", herr)
			e.logfOrNil("connect #%d: attempt failed [handshake]: %v", seq, herr)
			continue
		}
		handshake := time.Since(start).Milliseconds()
		// A completed WireGuard handshake is not yet proof that data crosses the
		// tunnel. Make one real HTTP request through it; only then is the tunnel
		// reported as connected.
		checkStart := time.Now()
		if derr := verifyTunnelData(ctx, tun); derr != nil {
			_ = tun.Close()
			// Do not mark the entry bad here: the WireGuard handshake succeeded,
			// so the entry itself is fine; the data path may still be warming up
			// or the exit temporarily blocked the probe. A hard 10-minute
			// cooldown for that would throw away a working server.
			lastErr = stageErr("data", derr)
			e.logfOrNil("connect #%d: %s completed the WireGuard handshake but carries no traffic: %v",
				seq, cand.phys.EntryIP, derr)
			continue
		}
		dataMS := time.Since(checkStart).Milliseconds()
		e.logfOrNil("connect #%d: data check passed in %dms", seq, dataMS)
		e.markEntryGood(cand.phys.EntryIP)
		run.setTunnel(tun, nil)
		run.setConnected(cand.server.Name, cand.phys.EntryIP, tun.ServerName(), handshake)
		e.mu.Lock()
		e.session.LastServer = cand.server.Name
		e.mu.Unlock()
		e.savePrefs()
		e.pins.save(e)
		e.logEntryKeyExchange(cand.phys.EntryIP, tun.ServerName())
		e.logfOrNil("connect #%d: tunnel up in %dms (handshake %dms, data %dms, sni %s)",
			seq, handshake+dataMS, handshake, dataMS, tun.ServerName())
		// The tunnel is the only reliable path to Proton on an intercepted
		// network, so keep the session alive from inside it.
		e.stopKeeper()
		keeperCtx, keeperCancel := context.WithCancel(ctx)
		e.mu.Lock()
		e.keeperCancel = keeperCancel
		e.mu.Unlock()
		go e.keepSession(keeperCtx, tun)
		return nil
	}
	if lastErr == nil {
		lastErr = stageErr("handshake", errors.New("no candidate had a usable WireGuard key"))
	}
	return lastErr
}

// serve runs SOCKS5 on the loopback interface and watches the tunnel. It
// returns when the tunnel is judged dead or ctx is cancelled.
func (e *engine) serve(ctx context.Context, run *runState) error {
	defer e.stopKeeper()
	run.mu.Lock()
	tun := run.tun
	port := run.cfg.SocksPort
	run.mu.Unlock()
	if tun == nil {
		return errors.New("serve: no tunnel")
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	srv := &socks5.Server{
		Addr: addr,
		Dial: func(dctx context.Context, network, address string) (net.Conn, error) {
			return tun.DialContext(dctx, network, address)
		},
		// UDP ASSOCIATE is served through the same tunnel: the dst domain is
		// resolved by 10.2.0.1, never on the host (PROMPT.md 5.4 / 5.6).
		DialUDP: func(dctx context.Context, address string) (net.Conn, error) {
			return tun.DialUDP(dctx, address)
		},
		Logf: e.logfOrNil,
	}
	run.mu.Lock()
	run.socks = srv
	run.socksAddr = addr
	run.mu.Unlock()
	e.logfOrNil("SOCKS5 listening on %s (TCP CONNECT + UDP ASSOCIATE)", addr)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go e.healthLoop(runCtx, tun, cancel, run.attemptSeq())

	err := srv.ListenAndServe(runCtx)
	if ctx.Err() != nil || runCtx.Err() != nil {
		if err == nil {
			return nil
		}
		return errors.New("health check failed twice in a row")
	}
	return err
}

// healthLoop probes through the tunnel every healthCheckInterval and cancels
// the run after two consecutive failures (PROMPT.md 2: 30s probe x2).
func (e *engine) healthLoop(ctx context.Context, tun *tunnel.Tunnel, cancel context.CancelFunc, seq uint64) {
	tick := time.NewTicker(healthCheckInterval)
	defer tick.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if probeThroughTunnel(ctx, tun) {
				if failures > 0 {
					e.logfOrNil("health #%d: recovered after %d failure(s)", seq, failures)
				}
				failures = 0
				continue
			}
			failures++
			e.logfOrNil("health #%d: check failed (%d/%d)", seq, failures, healthFailuresBeforeDead)
			if failures >= healthFailuresBeforeDead {
				e.logfOrNil("health #%d: tunnel judged dead", seq)
				cancel()
				return
			}
		}
	}
}

// probeThroughTunnel is the health-loop wrapper around the shared data probe.
func probeThroughTunnel(ctx context.Context, tun *tunnel.Tunnel) bool {
	return probeTunnelData(ctx, tun.DialContext, 10*time.Second) == nil
}

// teardown closes the SOCKS listener and the tunnel of the current attempt.
func (e *engine) teardown(run *runState) {
	run.mu.Lock()
	socks, tun := run.socks, run.tun
	run.socks, run.tun = nil, nil
	run.mu.Unlock()
	if socks != nil && socks.Listener != nil {
		_ = socks.Listener.Close()
	}
	if tun != nil {
		_ = tun.Close()
	}
}

// stealthPort is the TCP port Proton serves Stealth on. 443 is the default and
// the only one the baseline ever observed; /vpn/v2/clientconfig can override
// it and is consulted lazily in P3 (scanning) to keep P1's startup offline-safe.
func stealthPort() int { return 443 }

// wireGuardUDPPort is Proton's plain-WireGuard UDP port. 51820 is the standard
// value and the fallback when /vpn/v2/clientconfig cannot be read.
func wireGuardUDPPort() int {
	eng.mu.Lock()
	c := eng.client
	eng.mu.Unlock()
	if c == nil {
		return 51820
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if p := c.WireGuardUDPPort(ctx); p > 0 {
		return p
	}
	return 51820
}

// reconnectBackoff is indexed by consecutive failures; index 0 means "retry
// right away", which is what happens after a stable tunnel drops.
var reconnectBackoff = []time.Duration{0, 2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

// reconnectWait returns the backoff for the given failure count with ±20%
// jitter, so many devices (or repeated runs on one device) do not retry in
// lockstep against the same entry.
func reconnectWait(attempt int) time.Duration {
	if attempt <= 0 {
		return 0
	}
	idx := attempt
	if idx >= len(reconnectBackoff) {
		idx = len(reconnectBackoff) - 1
	}
	base := reconnectBackoff[idx]
	if base == 0 {
		return 0
	}
	span := int64(base) / 5
	if span <= 0 {
		return base
	}
	return base - time.Duration(span) + time.Duration(rand.Int63n(2*span+1))
}

// verifyTunnelData tries the real-traffic probe up to dataCheckAttempts times
// (one second apart, within the attempt context).
func verifyTunnelData(ctx context.Context, tun *tunnel.Tunnel) error {
	var err error
	for attempt := 1; attempt <= dataCheckAttempts; attempt++ {
		err = probeTunnelData(ctx, tun.DialContext, dataCheckTimeout)
		if err == nil {
			return nil
		}
		if attempt < dataCheckAttempts && !sleepCtx(ctx, time.Second) {
			return ctx.Err()
		}
	}
	return err
}
