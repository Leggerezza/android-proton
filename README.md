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

## Third-party notices

The HV3 (human verification) flow follows Proton's open-source clients and is
adapted from `ProtonMail/protoncore_android` and `ProtonVPN/android-app`
(both GPL-3.0). Details, file paths and attribution are in [NOTICE](NOTICE).

## License

GPL-3.0-or-later. See [LICENSE](LICENSE).
