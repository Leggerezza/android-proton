# Proton Node

English | [简体中文](README.zh-CN.md)

An unofficial Android client for **Proton VPN's Stealth transport** that exposes the tunnel as a
local **SOCKS5** node (`127.0.0.1:1080`) for [mihomo / FlClash](https://github.com/chen08209/FlClash).
It runs no VpnService and no TUN device of its own: routing is the proxy client's job.

> Not affiliated with, endorsed by, or supported by Proton AG. You need your own Proton account,
> and the servers belong to Proton.

## Why it exists: rules, not package names

The official Android client can only split-tunnel by **package name**. If you want
"this app goes through JP, that domain goes direct, streaming goes through a US exit, work
subnets are pinned" you end up maintaining two rule engines and one of them cannot express what
you need.

Proton Node hands the tunnel to Clash instead, so every rule Clash can express applies to a real
Proton exit:

- domain / domain-suffix / geo-site / geo-IP / IP-CIDR / process-name / rule-set matching;
- per-rule proxies, proxy groups, `fallback`, `url-test`, `load-balance`, latency-based selection;
- script and provider rules, custom DNS per policy, TUN or no TUN as you prefer;
- the same rule set works on desktop, router and phone because it is one Clash config.

In other words: **the official app gives you a VPN; this gives you a Proton exit inside the
routing engine you already trust.**

### What it adds over the official client

| Capability | Official Android client | Proton Node |
|---|---|---|
| Outbound shape | VpnService + TUN only; competes with other VPN/proxy apps | Local SOCKS5, coexists with Clash's TUN and rules |
| Stealth | Closed source, on/off switch | Open implementation: WireGuard over TLS 1.3, uTLS Chrome fingerprint, rotating SNI |
| Transport | Automatic, opaque | Explicit **Stealth (TCP)** / **WireGuard (UDP)**, with an automatic UDP → Stealth fallback |
| Server choice | "Smart connect", opaque | Visible **L1 TCP → L2 TLS → L3 handshake** ladder; only a completed WireGuard handshake counts, with RTT and result age |
| Diagnostics | Limited log | Full diagnostic report: API errors (e.g. `409/2500` key conflict), SNI, l2/l3 counts, fast-start decisions, entry cooldowns; export as a real `.log` |
| Configuration | Account-synced | Local export/import JSON with a SHA-256 checksum, no token inside |
| Footprint | Large, Play services, telemetry | One APK + Go core, no push, no ads, no analytics |
| Distribution | Google Play | F-Droid oriented, GPL-3.0, reproducible from source |

### What it costs

1. **No TLS certificate verification** for the Stealth entry (Proton rotates the entry
   certificate, so the client uses `InsecureSkipVerify`). The official client has a full trust
   chain; this one trusts the network path to the entry. It is the biggest trade-off here.
2. **No kill switch, no leak protection, no per-app VPN.** Traffic that does not go through
   SOCKS5 simply leaves directly. Great with a careful Clash config, dangerous for a casual user.
3. **No NetShield, no port forwarding, no automatic Secure Core, no Tor auto-routing.** Those
   exist only as server badges/filters.
4. **One maintainer.** Proton can change the API (the `2500` key-fingerprint conflict already
   broke it once) and there is no staged rollout, no crash reporting, no support SLA.
5. **Larger binary.** The gomobile core adds roughly 10 MB to the APK.
6. **You configure the client yourself.** There is no one-tap "protect me" flow; the SOCKS port
   has to be wired into Clash (the FlClash page in Settings generates a profile to paste).
7. **No account features.** No sign-up, no plan upgrade, no device management.

### What is not implemented

Quick Connect wizard, server map, NetShield, Kill Switch, Split Tunneling, Always-on VPN, Quick
Settings tile, home-screen widget, Android TV / Wear OS, per-app language beyond English and
Simplified Chinese, in-app updates, and push notifications. IPv6 is supported on servers that
advertise it, but there is no NAT64/DNS64 fallback.

## Architecture

| Path | What |
|---|---|
| `core/proton` | Proton API, SRP login, certificate issuance, server model |
| `core/stealth` | TunSafe-style frames over TLS, uTLS client hello, SNI rotation |
| `core/tunnel` | wireguard-go + gVisor netstack, Stealth or plain WireGuard over UDP |
| `core/socks5` | SOCKS5 CONNECT server with failure aggregation |
| `core/protonnode` | engine: selection (L1/L2/L3), reconnect ladder, health check, scan, gomobile contract |
| `app` | Compose UI: Home, Servers, Scan, Settings (sub-pages), Logs |
| `docs/` | architecture, protocol notes, phase evidence |

Flow: `app → gomobile engine → Stealth/UDP tunnel → SOCKS5 (127.0.0.1:1080) → Clash`.

## Build

Prerequisites: JDK 21+, Android SDK 36, Go 1.24+ (verified 1.27.4), NDK r28+.

```bash
cd core && go test ./... -count=1
gomobile bind -target=android/arm64 -androidapi 26 -o ../app/libs/core.aar ./protonnode
./gradlew :app:assembleDebug
```

For an emulator: `gomobile bind -target=android/amd64 ... -o app/libs/core-x86_64.aar` and
`./gradlew :app:assembleDebug -PemulatorAbi=x86_64`. Never ship the emulator AAR.

## The "To fight spam and abuse, please verify you are human" wall

Proton's anti-abuse layer is the single most annoying part of working with the API, and this
client documents it rather than hiding it.

What a third-party client actually sees:

1. `POST /auth/info` and `POST /auth/v4` come back `422 / code 9001` with
   `Details.HumanVerificationToken` and `HumanVerificationMethods: ["captcha"]`.
2. The client has to open `https://verify.proton.me` in a WebView, which greets you with:

   > **To fight spam and abuse, please verify you are human.**
   > We're performing final checks on your session. Click Continue to complete one more step.

3. On success the page hands back a token through the `AndroidInterface` bridge; Proton then
   wants **two** headers on the retry, not one:

   ```
   x-pm-human-verification-token: <token>
   x-pm-human-verification-token-type: captcha
   ```

   Sending only the token (what this client did until 0.3.1) is silently rejected with the same
   9001, which is how "the captcha succeeded but the login still fails" happens.

The unpleasant details, collected from real use:

- **The same account in a normal browser logs in without any of this.** The challenge is aimed at
  clients, not at the user, and it is triggered by request fingerprint and IP reputation.
- **Each failed attempt starts a cooldown**: `Sign in failed … Try again in 27s/56s`. Retrying
  during the cooldown only extends it.
- **The challenge needs hCaptcha's asset CDN.** On networks that block
  `newassets.hcaptcha.com` the page renders the heading and then spins forever, which is exactly
  the "white page" people blame the client for.
- **The page redirects to `ch.protonvpn.android.reproducible` when it finishes**, i.e. to
  Proton's own app scheme. A third-party client that does not intercept that redirect receives
  nothing at all and looks broken.

Practical workarounds, in order of success rate:

1. Switch to a phone hotspot (or any network where `newassets.hcaptcha.com` resolves) and solve
   the challenge once; the resulting session lasts for days.
2. Wait out the cooldown, then try once — repeated attempts dig the hole deeper.
3. Log in once with the official app on the same account, then retry here.

This is documented because it is a real limitation of an unofficial client: Proton designs the
login path for its own apps, and a third-party one is treated as suspicious by default.

## Post-quantum status (measured, not assumed)

See [docs/POST-QUANTUM.md](docs/POST-QUANTUM.md) for reproduction steps and [docs/SECURITY-NOTES.md](docs/SECURITY-NOTES.md) for how Proton's own clients handle API pinning, refresh and the entry trust model.

Everything here is tied to a measurement; the probe is `core/cmd/pqprobe`.
```
core/cmd/pqprobe -entries 156.146.54.81:443 -snis www.microsoft.com
   156.146.54.81:443 ... group=X25519 (classical)
core/cmd/pqprobe -entries api.protonmail.ch:443 -snis api.protonmail.ch
   api.protonmail.ch:443 ... group=X25519MLKEM768 (PQ hybrid)
```

| Surface | Group actually negotiated | Who decides |
|---|---|---|
| **Proton API** (`api.protonmail.ch`) | **X25519MLKEM768** (PQ hybrid) | client offers it first; Proton accepts; certificate chain + SPKI pin enforced |
| **Stealth entry** (TLS 1.3 to the VPN server) | **X25519MLKEM768** (re-measured 2026-12-16; was classical until Dec 2026) | Proton upgraded its terminators |
| **WireGuard** (UDP and the Stealth payload) | X25519 (Noise IK) | **server**: no PQ WireGuard exists; PSK is Proton's choice, not ours |

What the client does about it:

- The API transport pins `CurvePreferences{X25519MLKEM768, X25519, P256}`, so the control plane
  is post-quantum today and falls back cleanly where the hybrid is unavailable.
- The Stealth TLS handshake uses uTLS's Chrome fingerprint, which already offers
  `X25519MLKEM768` in `supported_groups` and sends a hybrid key share; the server picks classical.
- **No silent downgrade**: every number above is logged.
  ```
  pq: api negotiated X25519MLKEM768 (PQ hybrid)
  pq: entry 84.17.63.17 negotiates X25519 (classical) (server offers no hybrid group; client still offers X25519MLKEM768)
  ```
  The entry line comes from a side probe, because uTLS does not expose the negotiated curve;
  the real connection keeps the Chrome handshake.

What is **not** done, and why:

- **PQ for the tunnel itself** cannot be delivered without Proton changing its servers
  (WireGuard's Noise IK is X25519 by definition; Stealth's TLS terminator chooses classical).
- **No PSK changes**: the WireGuard preshared key belongs to Proton's configuration.
- **No custom cryptography**: ML-KEM comes from Go's `crypto/mlkem` (TLS 1.3 hybrid), not from
  this project.

## Third-party notices

The HV3 (human verification) flow follows Proton's open-source clients and is
adapted from `ProtonMail/protoncore_android` and `ProtonVPN/android-app`
(both GPL-3.0). Details, file paths and attribution are in [NOTICE](NOTICE).

## License

GPL-3.0-or-later. See [LICENSE](LICENSE).
