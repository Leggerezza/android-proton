// SPDX-License-Identifier: GPL-3.0-or-later
// Package proton speaks the Proton VPN API: token handling, server
// (logicals) discovery and WireGuard certificate provisioning.
package proton

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// VPNBase serves /vpn/v2/logicals, /vpn/v1/certificate, ...
	//
	// api.protonmail.ch is used instead of vpn-api.proton.me because mainland
	// China resets TLS connections whose SNI is vpn-api.proton.me or
	// account.proton.me, while api.protonmail.ch is reachable and serves both
	// the core and the VPN API (GET /vpn/v2 answers 401 there, not 404).
	VPNBase = "https://api.protonmail.ch"
	// CoreBase serves authentication (/auth/v4/refresh, /auth/v4, 2FA).
	CoreBase = "https://api.protonmail.ch"
	// AltVPNBase is Proton's canonical host, reachable outside the GFW.
	AltVPNBase = "https://vpn-api.proton.me"

	// DefaultAppVersion is what Proton's client sends as x-pm-appversion.
	// Proton rejects app versions below its per-app floor (API code 5003).
	DefaultAppVersion = "windows-vpn@5.1.9"
	// ChromeUserAgent is the default: Proton's risks engine treats the VPN CLI
	// agent as an unknown client and asks for a CAPTCHA, while a mainstream
	// browser fingerprint is allowed straight through.
	ChromeUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	DefaultUserAgent = ChromeUserAgent
)

// Tokens is the session material needed to call the API.
type Tokens struct {
	UID     string
	Access  string
	Refresh string
}

// Valid reports whether an access token is present.
func (t Tokens) Valid() bool { return t.Access != "" }

// APIError is a Proton API failure.
type APIError struct {
	Status  int
	Code    int
	Message string
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("proton api: http %d, code %d: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("proton api: http %d: %s", e.Status, e.Message)
}

func (e *APIError) IsAuth() bool {
	return e.Status == 401 || e.Code == 10013 || e.Code == 2027
}

// Client is a minimal Proton API client with token refresh.
type Client struct {
	HTTP     *http.Client
	VPNBase  string
	CoreBase string
	// AltBase is the canonical Proton API host used as a fallback when the
	// primary host cannot be reached (defaults to AltVPNBase).
	AltBase    string
	AppVersion string
	UserAgent  string

	mu     sync.Mutex
	tokens Tokens
	// OnTokens is called whenever the token pair is rotated (refresh) so the
	// caller can persist it.
	OnTokens func(Tokens)
	// Logf receives human readable progress messages.
	Logf func(format string, args ...any)

	refreshMu   sync.Mutex
	lastRefresh time.Time
	// retryBackoff is the first retry delay in do(); tests set it small.
	retryBackoff time.Duration

	// authCookie is the browser session cookie (AUTH-<uid>=…) harvested from
	// the in-app WebView; Proton accepts it where a Bearer token would go.
	authCookie string
	// hvToken is the human-verification token solved in the WebView; Proton wants
	// it on the retried /auth request as X-PM-Human-Verification-Token.
	hvToken string
	hvType  string
}

// Options configures the API client.
type Options struct {
	// RetryBackoff is the first retry delay in do() (default 2s). Tests set it
	// small; the default is what production uses.
	RetryBackoff time.Duration
	// APIIP pins the TCP destination while the URL keeps its host name, so the
	// TLS handshake still validates api.protonmail.ch's certificate. A poisoned
	// or fake-ip DNS therefore cannot redirect the API.
	APIIP string
	// Dialer, when set, replaces the direct dialer for every API request. The
	// node passes the tunnel here so token refreshes leave through Proton
	// instead of the (possibly blocked) local network.
	Dialer func(ctx context.Context, network, address string) (net.Conn, error)
	// DNSServer ("1.1.1.1:53") replaces the system resolver for API lookups.
	// Android's system resolver is not always usable from a Go process (and a
	// local mihomo fake-ip DNS would hand us an unroutable address), so the
	// node may pin the DNS server that ConnectivityManager reports.
	DNSServer string
	// Timeout bounds one API call (default 30s).
	Timeout time.Duration
}

// NewClient builds a client that talks to Proton directly.
//
// There is no proxy support on purpose: on Android the app is excluded from
// FlClash's VPN and must reach the API itself (PROMPT.md 5.6, role 3).
func NewClient(opts Options) (*Client, error) {
	tr, err := Transport(opts)
	if err != nil {
		return nil, err
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	c := &Client{
		HTTP:         &http.Client{Transport: tr, Timeout: timeout},
		VPNBase:      VPNBase,
		CoreBase:     CoreBase,
		AltBase:      AltVPNBase,
		AppVersion:   DefaultAppVersion,
		UserAgent:    DefaultUserAgent,
		Logf:         func(string, ...any) {},
		retryBackoff: opts.RetryBackoff,
	}
	return c, nil
}

// Transport returns the http.Transport used for the Proton API.
//
// Certificate validation stays ON (PROMPT.md 0.4): only the Stealth entry TLS
// is allowed to skip it, and that happens in internal/stealth, not here.
// HTTP/1.1 only: Proton negotiates h2, and a transport with HTTP/2 disabled
// then dies with an EOF on the first read.
func Transport(opts Options) (*http.Transport, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = false
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 4
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	} else {
		tr.TLSClientConfig = tr.TLSClientConfig.Clone()
	}
	tr.TLSClientConfig.NextProtos = []string{"http/1.1"}
	// Prefer the post-quantum hybrid group. Proton's API negotiates it today
	// (probe: api.protonmail.ch -> X25519MLKEM768), and Go falls back cleanly on
	// servers that do not offer it.
	tr.TLSClientConfig.CurvePreferences = []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256}
	tr.TLSClientConfig.VerifyConnection = func(cs tls.ConnectionState) error {
		apilastgroup.Store(GroupName(cs.CurveID))
		// Chain validation already ran; this additionally requires Proton's
		// published SPKI pin (current/hot/cold backup).
		return verifySPKIPin(cs)
	}

	if opts.Dialer != nil {
		// The tunnel cannot resolve Proton's API when the tunnel itself is down, so
		// pin the address that the caller resolved outside it.
		pin := opts.APIIP
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if pin != "" && strings.HasSuffix(addr, ":443") {
				addr = net.JoinHostPort(pin, "443")
			}
			return opts.Dialer(ctx, network, addr)
		}
		return tr, nil
	}

	dialer := &net.Dialer{Timeout: 15 * time.Second}
	resolver := net.DefaultResolver
	if opts.DNSServer != "" {
		dns := opts.DNSServer
		if _, _, err := net.SplitHostPort(dns); err != nil {
			dns = net.JoinHostPort(dns, "53")
		}
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(ctx, "udp", dns)
			},
		}
	}
	hosts := newHostDialer(dialer.DialContext, func(ctx context.Context, host string) ([]string, error) {
		return resolver.LookupHost(ctx, host)
	})
	pin := opts.APIIP
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if pin != "" && strings.HasSuffix(addr, ":443") {
			addr = net.JoinHostPort(pin, "443")
		}
		return hosts.DialContext(ctx, network, addr)
	}
	return tr, nil
}

// SetTokens installs a session.
func (c *Client) SetTokens(t Tokens) {
	c.mu.Lock()
	c.tokens = t
	c.mu.Unlock()
}

// Tokens returns the current session.
func (c *Client) Tokens() Tokens {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tokens
}

func (c *Client) setTokens(t Tokens) {
	c.mu.Lock()
	c.tokens = t
	cb := c.OnTokens
	c.mu.Unlock()
	if cb != nil {
		cb(t)
	}
}

// Get performs an authenticated GET against the VPN API.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, c.VPNBase+path, nil, out, true)
}

// Post performs an authenticated POST against the VPN API.
func (c *Client) Post(ctx context.Context, path string, body, out any) error {
	return c.do(ctx, http.MethodPost, c.VPNBase+path, body, out, true)
}

// CorePost performs a POST against the account API (auth endpoints).
func (c *Client) CorePost(ctx context.Context, path string, body, out any, auth bool) error {
	return c.do(ctx, http.MethodPost, c.CoreBase+path, body, out, auth)
}

// CoreGet performs a GET against the account API.
func (c *Client) CoreGet(ctx context.Context, path string, out any, auth bool) error {
	return c.do(ctx, http.MethodGet, c.CoreBase+path, nil, out, auth)
}

func (c *Client) do(ctx context.Context, method, url string, body, out any, auth bool) error {
	// The GFW resets Proton's front door in bursts (a request that worked a
	// minute ago can fail with EOF), so transport errors and 5xx are retried
	// with backoff before giving up.
	var err error
	backoff := c.retryBackoff
	if backoff <= 0 {
		backoff = 2 * time.Second
	}
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
			backoff *= 2
		}
		err = c.doOnce(ctx, method, url, body, out, auth)
		if err == nil {
			return nil
		}
		apiErr, ok := err.(*APIError)
		if !ok {
			// transport error (EOF, reset, timeout): retry
			c.Logf("retry %d after transport error: %v", attempt+1, err)
			continue
		}
		if apiErr.Status == 401 && auth {
			if rerr := c.Refresh(ctx); rerr != nil {
				return fmt.Errorf("%w (token refresh failed: %v)", err, rerr)
			}
			continue
		}
		if apiErr.Status >= 500 {
			c.Logf("retry %d after http %d", attempt+1, apiErr.Status)
			continue
		}
		return err
	}
	// A transport failure (or a 5xx) on the primary host is retried once on
	// Proton's canonical host: some networks break one host while the other still
	// answers, and both hosts serve the same API (verified 2026-12-16).
	if err != nil {
		isTransport := true
		if apiErr, ok := err.(*APIError); ok {
			isTransport = apiErr.Status >= 500
		}
		if isTransport {
			altBase := c.AltBase
			if altBase == "" {
				altBase = AltVPNBase
			}
			base := c.VPNBase
			if base == "" || !strings.HasPrefix(url, base) {
				base = c.CoreBase
			}
			if base != "" && strings.HasPrefix(url, base) {
				alt := altBase + strings.TrimPrefix(url, base)
				if alt != url {
					c.Logf("retrying %s on the alternate host", alt)
					if aerr := c.doOnce(ctx, method, alt, body, out, auth); aerr == nil {
						return nil
					}
				}
			}
		}
	}
	return err
}

// SetHumanVerification installs the solved HV3 token and its type: Proton wants
// both x-pm-human-verification-token and x-pm-human-verification-token-type,
// and ignores a token sent without the type (it answers 9001 again).
func (c *Client) SetHumanVerification(token, tokenType string) {
	c.mu.Lock()
	c.hvToken = token
	c.hvType = tokenType
	c.mu.Unlock()
}

// SetAuthCookie installs (or clears) the WebView session cookie.
func (c *Client) SetAuthCookie(cookie string) {
	c.mu.Lock()
	c.authCookie = cookie
	c.mu.Unlock()
}

func (c *Client) doOnce(ctx context.Context, method, url string, body, out any, auth bool) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-pm-appversion", c.AppVersion)
	req.Header.Set("User-Agent", c.UserAgent)
	if c.authCookie != "" {
		req.Header.Set("Cookie", c.authCookie)
	}
	if c.hvToken != "" {
		req.Header.Set("x-pm-human-verification-token", c.hvToken)
		if c.hvType != "" {
			req.Header.Set("x-pm-human-verification-token-type", c.hvType)
		}
		if strings.Contains(url, "/auth") {
			c.Logf("auth: sending the human verification token")
		}
	}
	if auth {
		t := c.Tokens()
		if t.Access != "" {
			req.Header.Set("Authorization", "Bearer "+t.Access)
		}
		if t.UID != "" {
			req.Header.Set("x-pm-uid", t.UID)
		}
	}

	c.Logf("%s %s", method, url)
	resp, err := c.HTTP.Do(req)
	if err == nil {
		// Proton rotates the AUTH cookie on responses; keeping the stale one would
		// kill the session after a few calls, so fold the new value back in.
		for _, sc := range resp.Header.Values("Set-Cookie") {
			if strings.HasPrefix(sc, "AUTH-") {
				if name, value, ok := strings.Cut(strings.SplitN(sc, ";", 2)[0], "="); ok {
					c.SetAuthCookie(name + "=" + value)
					c.Logf("session: cookie rotated to %s", name)
				}
			}
		}
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var apiErr APIError
		_ = json.Unmarshal(payload, &apiErr)
		apiErr.Status = resp.StatusCode
		if apiErr.Message == "" {
			apiErr.Message = strings.TrimSpace(string(payload))
			if len(apiErr.Message) > 300 {
				apiErr.Message = apiErr.Message[:300]
			}
		}
		return &apiErr
	}
	if out != nil {
		if err := json.Unmarshal(payload, out); err != nil {
			return fmt.Errorf("decode %s: %w", url, err)
		}
	}
	return nil
}

// Refresh rotates the access token. Proton refresh tokens are single-use, so
// this is serialised and rate limited per client.
// IsRefreshTokenRejected reports whether Proton refused the refresh token
// itself (401, or 400/2001 on /auth/refresh). Such a session cannot recover on
// its own: the user has to sign in again, so retrying it forever is pointless.
func IsRefreshTokenRejected(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		// ProtonCore treats 400, 401 and 422 on a refresh as "force logout"
		// (SessionManagerImpl.FORCE_LOGOUT_HTTP_CODES): the stored refresh token
		// will never work again.
		return apiErr.Status == 400 || apiErr.Status == 401 || apiErr.Status == 422
	}
	return false
}

func (c *Client) Refresh(ctx context.Context) error {
	// Remember the pair this caller is about to rotate. If another caller
	// rotated it while we waited for the lock, the stored tokens are already
	// fresh: return success instead of tripping the cooldown (prompt §4:
	// coalesce concurrent refreshes).
	before := c.Tokens()
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if cur := c.Tokens(); cur.Access != before.Access || cur.Refresh != before.Refresh {
		return nil
	}

	if !c.lastRefresh.IsZero() && time.Since(c.lastRefresh) < 10*time.Second {
		return fmt.Errorf("refusing to refresh twice within 10s")
	}
	t := c.Tokens()
	if t.Refresh == "" {
		return fmt.Errorf("no refresh token available")
	}

	// A normal Proton session refreshes with UID + RefreshToken on /auth/refresh.
	// The OAuth-style body (GrantType/ResponseType) belongs to third-party apps and
	// is answered with 400/2001 "Invalid input" for a session token.
	reqBody := map[string]string{
		"UID":          t.UID,
		"RefreshToken": t.Refresh,
	}
	var out struct {
		Code         int    `json:"Code"`
		AccessToken  string `json:"AccessToken"`
		RefreshToken string `json:"RefreshToken"`
		UID          string `json:"UID"`
		Scope        string `json:"Scope"`
	}

	err := c.doOnce(ctx, http.MethodPost, c.CoreBase+"/auth/refresh", reqBody, &out, false)
	if err != nil {
		if apiErr, ok := err.(*APIError); ok && (apiErr.Status == 404 || apiErr.Code == 2001) {
			// Older deployments expose refresh on the VPN host instead.
			err = c.doOnce(ctx, http.MethodPost, c.VPNBase+"/auth/refresh", reqBody, &out, false)
		}
	}
	if err != nil {
		return err
	}
	if out.AccessToken == "" {
		return fmt.Errorf("refresh returned no access token")
	}
	c.lastRefresh = time.Now()
	nt := Tokens{UID: out.UID, Access: out.AccessToken, Refresh: out.RefreshToken}
	if nt.UID == "" {
		nt.UID = t.UID
	}
	if nt.Refresh == "" {
		nt.Refresh = t.Refresh
	}
	c.setTokens(nt)
	return nil
}

// apilastgroup keeps the key-exchange group of the most recent API connection so
// the engine can report it honestly (no silent downgrade claims).
var apilastgroup atomic.Value

// LastAPIGroup returns the negotiated group of the last API TLS handshake.
func LastAPIGroup() string {
	if v := apilastgroup.Load(); v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// GroupName maps a CurveID to a stable, human readable label.
func GroupName(id tls.CurveID) string {
	switch id {
	case tls.X25519MLKEM768:
		return "X25519MLKEM768 (PQ hybrid)"
	case tls.X25519:
		return "X25519 (classical)"
	case tls.CurveP256:
		return "P-256"
	case tls.CurveP384:
		return "P-384"
	case tls.CurveP521:
		return "P-521"
	default:
		return fmt.Sprintf("curve %d", uint16(id))
	}
}
