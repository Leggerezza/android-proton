# Security notes — official Proton practice vs. this client

Date: 2026-12-16. Sources: local checkouts of `ProtonVPN/android-app`,
`ProtonMail/protoncore_android` (both cloned earlier) and `ProtonVPN/go-vpn-lib`,
`ProtonVPN/protun` (cloned 2026-12-16 through the proxy), plus live probes from
this workspace.

## 1. API TLS: SPKI pinning with rotation (adopted)

ProtonCore publishes pins in
`network/data/src/main/kotlin/me/proton/core/network/data/di/Constants.kt`:

```kotlin
val DEFAULT_SPKI_PINS = arrayOf(
    "drtmcR2kFkM8qJClsuWgUzxgBkePfRCkRpqUesyDmeE=", // api.* current
    "YRGlaY0jyJ4Jw2/4M8FIftwbDIQfh8Sdro96CeEel54=", // hot backup
    "AfMENBVvOS8MnISprtvyPsjKlPooqh8nMB/pvCrpJpw=", // cold backup
    "CT56BhOTmj5ZIPgb/xD5mH8rY3BLo/MlhP7oPyJUEDo=", // proton.me current
    "35Dx28/uzN3LeltkCBQ8RHK0tlNSa2kCpCRGNp34Gxc=", // hot backup
    "qYIukVc63DEITct8sFT7ebIq5qsWmuscaIKeJx+5J5A=", // cold backup
)
```

`Pinning.kt` / `ApiManagerFactory.kt` apply this on top of normal TLS validation
(OkHttp `CertificatePinner` by default; leaf-SPKI mode for the alternative
route). The three pins per service are their rotation mechanism.

We mirrored it in `core/proton/pinning.go`; `Transport`'s `VerifyConnection`
still runs chain validation and then requires the leaf SPKI to match one of
the pins. Measured live (2026-12-16):

| Host | Leaf SPKI pin | Pin group |
|---|---|---|
| `api.protonmail.ch`, `api.protonvpn.ch` | `drtmcR2kFkM8qJClsuWgUzxgBkePfRCkRpqUesyDmeE=` | api.* (current pin) |
| `vpn-api.proton.me`, `account.proton.me`, `verify.proton.me` | `CT56BhOTmj5ZIPgb/xD5mH8rY3BLo/MlhP7oPyJUEDo=` | proton.me (current pin) |

`core/cmd/pincheck` runs the app's API handshake end to end:

```
ok: api.protonmail.ch negotiated X25519MLKEM768 (PQ hybrid) (chain validated + SPKI pin matched)
```

Rotation: if Proton rotates beyond the three pins, the handshake fails with
`proton: SPKI pin mismatch for <host> (got sha256/...); if Proton rotated its
certificate, update the app` instead of silently trusting a new key.

## 2. Session refresh (adopted)

ProtonCore `account-manager/.../SessionManagerImpl.kt` is the reference:

- one mutex per session (`sessionMutex(sessionId).withLock`);
- a 1-minute debounce (`refreshDebounceMs`) returns success without a request;
- if the stored session changed while waiting, skip the refresh;
- HTTP 400, 401 and 422 from /auth/refresh are "force logout" codes.

We implemented the same shape in `core/proton/client.go` and
`core/protonnode/sessionkeeper.go`:

- snapshot the token pair before taking `refreshMu`; if it changed while waiting,
  return success (coalescing — `TestRefreshCoalescesConcurrentCallers`);
- `IsRefreshTokenRejected` for 400/401/422;
- the keeper stops on such an error, marks the session expired and logs
  "sign-in required" once, instead of retrying every 10 minutes forever;
- transient failures back off 1m → 2m → 4m → 8m → 10m
  (`TestRefreshRetryDelay`), and the keeper reuses the last known API IP when
  the system resolver fails.

The remaining difference is the debounce: Proton uses 60 s, we kept 10 s.

## 3. VPN entry TLS: what actually authenticates the tunnel

Proton's public repositories do not contain the Stealth transport: `protun`
depends on the private crate `pvpnclient` (registry `proton`), and the Android
app only exposes `VpnProtocol.Stealth`. What is public is the trust pattern:

- `go-vpn-lib/localAgent/socket.go` builds its TLS config with
  `RootCAs: serverCAs` and `ServerName: certServerName` plus a client
  certificate — the trust material comes from the API (which is itself
  protected by the pinned TLS above), not from the TLS handshake of the tunnel.
- The Stealth data plane wraps **WireGuard**. A WireGuard peer is authenticated
  by its static X25519 public key (Noise IK handshake); that key for the entry
  comes from the API. An attacker without Proton's private key cannot finish the
  WireGuard handshake even if it terminates the outer TLS. The outer TLS is the
  obfuscation layer (and Proton rotates its certificate), so CA validation of it
  is impossible in practice.
- Our model: strict chain validation + SPKI pins for the API; WireGuard static
  key for the tunnel; **plus** TOFU certificate pinning per entry IP (checked
  right after the TLS handshake, before any WireGuard data is written). That is
  the best available client-side authentication of the entry.

Comparable designs: WireGuard itself authenticates by static public key; XTLS
REALITY replaces CA validation with its own HMAC-based server authentication
because the certificate cannot be validated. Proton's public code follows the
same "inner protocol authenticates, TLS obfuscates" pattern.

## 4. Key and certificate storage

Proton's Android app (`CertificateStorage.kt`) stores the WireGuard certificate
encrypted through the Keystore, with an explicit opt-in insecure fallback for
broken Keystores. Our `SessionStore` uses Android Keystore AES-256-GCM with
**no** plaintext fallback; the Go core itself never writes session material
(`store.Store` is only used for server lists, scan cache, pins and measured
state). Neither app stores the account password.

## 5. Issues found in our own code during this review (fixed)

- `Hv3WebViewActivity` was `android:exported="true"` with a base URL taken from
  the intent: any installed app could open arbitrary content in a WebView with
  a JS bridge. Fixed: `exported="false"`, base restricted to https Proton
  verification hosts, HV token no longer written to logcat, query strings
  redacted from navigation logs.
- The log screen now sets `FLAG_SECURE` while visible (its lines can contain a
  token mid-write).
- The stale scan message "certificate verification is skipped" is still in the
  source (open item, tracked in AUDIT-2026-12.md).

## 6. What we could not audit

- The private `pvpnclient` crate: its TLS versions, cipher suites and how it
  validates entries on Proton's side. Only the observable handshake is testable,
  and `cmd/pqprobe` / `cmd/pincheck` do that.
- Proton's release cadence for the pin list; our mirror needs an app update
  when they rotate to a key outside the three published pins.
