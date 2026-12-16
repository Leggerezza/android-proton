# Post-quantum status

Everything below is measured, not assumed. Reproduce with `core/cmd/pqprobe`:

```bash
cd core
go run ./cmd/pqprobe -entries 156.146.54.81:443 -snis www.microsoft.com
go run ./cmd/pqprobe -entries api.protonmail.ch:443 -snis api.protonmail.ch
```

## Measurements (2026-12)

| Surface | Negotiated group | Controlled by |
|---|---|---|
| Proton API (`api.protonmail.ch`) | **X25519MLKEM768 (PQ hybrid)** | client offers it, Proton accepts |
| Stealth entry (TLS 1.3 to the VPN server) | **X25519MLKEM768 (PQ hybrid)** — re-measured 2026-12-16; was classical X25519 on 2026-12-09 | Proton upgraded the terminators |
| WireGuard (UDP and the Stealth payload) | X25519 (Noise IK) | **server** — no PQ WireGuard exists |

On-device evidence (Settings → About → Re-measure):

```
API: X25519MLKEM768 (PQ hybrid)
入口: X25519 (classical)
WireGuard: X25519 (Noise IK, server-side)
```

and in an exported log:

```
# security.api: X25519MLKEM768 (PQ hybrid)
# security.entry: X25519 (classical)
# security.wireguard: X25519 (Noise IK, server-side)
```

## What the client does

- `core/proton/client.go` pins `CurvePreferences{X25519MLKEM768, X25519, P256}` for the API
  transport and records the negotiated group in `VerifyConnection`.
- The Stealth handshake keeps the uTLS Chrome fingerprint. That fingerprint already advertises
  `X25519MLKEM768` (`TestChromeHelloOffersPQ` asserts group 4588 is in `supported_groups`), and
  uTLS v1.8.2 implements the hybrid.
- `protonnode.SecurityState()` exposes the measured values; `MeasureNow()` performs a
  certificate-validating TLS probe so the value exists before anyone signs in.
- The measured state is persisted in `files/core/security.json` and copied into every exported
  diagnostic log.

## Update, 2026-12-16

Proton's Stealth terminators now negotiate the hybrid group themselves. Measured
from this workspace with the same probe:

```
156.146.54.81:443  → X25519MLKEM768 (PQ hybrid)
212.102.44.166:443 → X25519MLKEM768 (PQ hybrid)
89.187.178.173:443 → X25519MLKEM768 (PQ hybrid)
```

and on the device (Settings → About → Re-measure log):

```
pq: entry 89.187.178.173 negotiates X25519MLKEM768 (PQ hybrid)
```

So the outer TLS of Stealth now uses the post-quantum hybrid. The inner
WireGuard handshake is still X25519 (Noise IK) — that part remains a Proton
server-side decision. The client needed no change for the new group: the Chrome
hello already offered it.

## Readiness proof

```
TestChromeHelloOffersPQ                  → supported_groups includes 4588
TestChromeHelloNegotiatesPQWhenServerSupportsIt
    → uTLS Chrome hello negotiated X25519MLKEM768 with a PQ-capable server
```

The second test runs a local TLS 1.3 server that only offers X25519MLKEM768 and shows the
Chrome-fingerprinted client negotiating the hybrid group. The Stealth entry is classical purely
because Proton's terminator does not offer the group — not because the client cannot use it.

## What is not claimed

- The tunnel is **not** post-quantum: Proton's Stealth terminator chooses classical X25519, and
  WireGuard's Noise IK has no PQ variant. Any claim of a PQ tunnel would be false.
- The client does **not** invent cryptography: ML-KEM comes from Go's TLS 1.3 implementation and
  uTLS's hybrid group support.
- No PSK handling is changed; the WireGuard preshared key is Proton's server configuration.

## Downgrade behaviour

The client prefers the hybrid group but accepts classical X25519 so it keeps working on servers
that have not enabled ML-KEM. This is not silent: the negotiated group is logged and shown in the
UI on every new measurement.
