// SPDX-License-Identifier: GPL-3.0-or-later
package tunnel

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	// dnsQueryTimeout bounds one DNS exchange through the tunnel.
	dnsQueryTimeout = 2500 * time.Millisecond
	// dnsQueryAttempts is how often a single A/AAAA query is sent before giving up.
	dnsQueryAttempts = 2
)

// queryDNS sends one A or AAAA query to the tunnel's IPv4 DNS server
// (10.2.0.1 by default) and parses the reply.
//
// Why not netstack's LookupContextHost: that resolver (a) always waits for both
// the A and the AAAA lane, even when the A answer is already there, and (b)
// tries every configured DNS server including the IPv6 one, which is not
// reachable on servers that advertise IPv6 only partially. On the test device
// that turned a 0.5 s lookup into 5-10 s and made SOCKS CONNECTs fail with
// "dns". Sending the query ourselves over the IPv4 DNS server removes both
// dependencies while still going through the tunnel (no DNS leak).
func (t *Tunnel) queryDNS(ctx context.Context, host string, qtype dnsmessage.Type) ([]netip.Addr, error) {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil, fmt.Errorf("invalid name: %w", err)
	}
	var idb [2]byte
	if _, err := rand.Read(idb[:]); err != nil {
		idb[0], idb[1] = byte(time.Now().UnixNano()>>8), byte(time.Now().UnixNano())
	}
	id := binary.BigEndian.Uint16(idb[:])
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: qtype, Class: dnsmessage.ClassINET}},
	}
	packed, err := msg.Pack()
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < dnsQueryAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		reply, xerr := t.dnsExchange(ctx, packed)
		if xerr != nil {
			lastErr = xerr
			continue
		}
		addrs, perr := parseDNSAnswer(reply, id, qtype)
		if perr != nil {
			lastErr = perr
			continue
		}
		return addrs, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no reply")
	}
	// UDP answers are sometimes lost (the first query after a fresh handshake
	// in particular). The tunnel DNS server also speaks DNS over TCP, exactly
	// like the netstack resolver's own fallback (RFC 1035 4.2.2).
	if ctx.Err() == nil {
		if reply, terr := t.dnsExchangeTCP(ctx, packed); terr == nil {
			addrs, perr := parseDNSAnswer(reply, id, qtype)
			if perr == nil {
				return addrs, nil
			}
			lastErr = perr
		} else {
			lastErr = terr
		}
	}
	return nil, lastErr
}

// dnsExchangeTCP sends the same query over a TCP connection to the tunnel DNS
// server: 2-byte length prefix, then the DNS message.
func (t *Tunnel) dnsExchangeTCP(ctx context.Context, msg []byte) ([]byte, error) {
	if !t.dnsServer.IsValid() {
		return nil, errors.New("no tunnel DNS server configured")
	}
	dctx, cancel := context.WithTimeout(ctx, dnsQueryTimeout)
	defer cancel()
	c, err := t.net.DialContextTCPAddrPort(dctx, netip.AddrPortFrom(t.dnsServer, 53))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if d, ok := dctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	buf := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(buf[:2], uint16(len(msg)))
	copy(buf[2:], msg)
	if _, err := c.Write(buf); err != nil {
		return nil, err
	}
	var l [2]byte
	if _, err := io.ReadFull(c, l[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(l[:]))
	if n <= 0 {
		return nil, errors.New("empty dns tcp reply")
	}
	resp := make([]byte, n)
	if _, err := io.ReadFull(c, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// dnsExchange sends a packed DNS message over a UDP socket through the tunnel.
func (t *Tunnel) dnsExchange(ctx context.Context, msg []byte) ([]byte, error) {
	if !t.dnsServer.IsValid() {
		return nil, errors.New("no tunnel DNS server configured")
	}
	c, err := t.net.DialUDPAddrPort(netip.AddrPort{}, netip.AddrPortFrom(t.dnsServer, 53))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	deadline := time.Now().Add(dnsQueryTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.SetDeadline(deadline)
	if _, err := c.Write(msg); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// parseDNSAnswer extracts the A or AAAA records for qtype from a reply. A
// NXDOMAIN becomes an error; a NODATA answer (success with no record of the
// requested type) returns no addresses and no error.
func parseDNSAnswer(reply []byte, id uint16, qtype dnsmessage.Type) ([]netip.Addr, error) {
	var p dnsmessage.Parser
	h, err := p.Start(reply)
	if err != nil {
		return nil, fmt.Errorf("malformed dns reply: %w", err)
	}
	if h.ID != id {
		return nil, errors.New("dns transaction id mismatch")
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, fmt.Errorf("malformed dns question: %w", err)
	}
	if h.RCode == dnsmessage.RCodeNameError {
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	if h.RCode != dnsmessage.RCodeSuccess {
		return nil, fmt.Errorf("dns rcode %d", h.RCode)
	}
	var out []netip.Addr
	for {
		ah, err := p.AnswerHeader()
		if err == dnsmessage.ErrSectionDone {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("malformed dns answer: %w", err)
		}
		switch ah.Type {
		case dnsmessage.TypeA:
			a, aerr := p.AResource()
			if aerr != nil {
				return nil, fmt.Errorf("malformed A record: %w", aerr)
			}
			if qtype == dnsmessage.TypeA {
				out = append(out, netip.AddrFrom4(a.A))
			}
		case dnsmessage.TypeAAAA:
			aaaa, aerr := p.AAAAResource()
			if aerr != nil {
				return nil, fmt.Errorf("malformed AAAA record: %w", aerr)
			}
			if qtype == dnsmessage.TypeAAAA {
				out = append(out, netip.AddrFrom16(aaaa.AAAA))
			}
		default:
			if aerr := p.SkipAnswer(); aerr != nil {
				return nil, fmt.Errorf("malformed dns answer: %w", aerr)
			}
		}
	}
	return out, nil
}
