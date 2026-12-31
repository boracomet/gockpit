package stand

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
)

// Names plays all name servers of the world. Every address answers for every domain with version 1 until something else
// is said.
type Names struct {
	mu   sync.Mutex
	at   map[string]uint32        // "address domain" and the version it has; 0 is a domain it does not have
	away map[string]bool          // addresses that do not answer
	recs map[string][]core.Record // what "address domain" hands out
	NS   map[string][]string      // the addresses that answer for a domain
}

func NewNames() *Names {
	return &Names{at: map[string]uint32{}, away: map[string]bool{}, recs: map[string][]core.Record{}, NS: map[string][]string{}}
}

func (n *Names) Say(addr, zone string, serial uint32) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.at[addr+" "+zone] = serial
}

func (n *Names) Away(addr string, away bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.away[addr] = away
}

// Give lets an address hand out a whole domain.
func (n *Names) Give(addr, zone string, all ...core.Record) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.recs[addr+" "+zone] = all
	n.NS[zone] = []string{addr}
}

// Asker asks these name servers.
func (n *Names) Asker() *dns.Asker {
	return &dns.Asker{Dial: n.dial, NS: func(_ context.Context, zone string) ([]string, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.NS[zone] == nil {
			return nil, errors.New("no such domain")
		}
		return n.NS[zone], nil
	}}
}

func (n *Names) dial(_ context.Context, network string, ip netip.Addr) (net.Conn, error) {
	n.mu.Lock()
	away := n.away[ip.String()]
	n.mu.Unlock()
	if away {
		return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("nobody there")}
	}
	here, there := net.Pipe()
	go func() {
		defer there.Close()
		b := make([]byte, 2048)
		if network == "tcp" {
			if _, err := io.ReadFull(there, b[:2]); err != nil {
				return
			}
			k := min(int(binary.BigEndian.Uint16(b)), len(b))
			if _, err := io.ReadFull(there, b[:k]); err != nil {
				return
			}
			a := n.answer(ip.String(), b[:k])
			_, _ = there.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
			return
		}
		k, err := there.Read(b)
		if err == nil {
			_, _ = there.Write(n.answer(ip.String(), b[:k]))
		}
	}()
	return here, nil
}

func (n *Names) answer(addr string, raw []byte) []byte {
	var q dnsmessage.Message
	if q.Unpack(raw) != nil || len(q.Questions) != 1 {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	x := q.Questions[0]
	name := strings.TrimSuffix(strings.ToLower(x.Name.String()), ".")
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: q.ID, Response: true, Authoritative: true}, Questions: q.Questions}
	serial, known := n.at[addr+" "+name]
	if !known {
		serial = 1
	}
	soa := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: x.Name, Type: dnsmessage.TypeSOA, Class: x.Class, TTL: 60}, Body: &dnsmessage.SOAResource{NS: x.Name, MBox: x.Name, Serial: serial}}
	switch {
	case x.Type == dnsmessage.TypeSOA && serial != 0:
		m.Answers = append(m.Answers, soa)
	case x.Type == dnsmessage.TypeAXFR && n.recs[addr+" "+name] != nil:
		m.Answers = append(m.Answers, soa)
		for _, r := range n.recs[addr+" "+name] {
			if v := resource(name, r); v != nil {
				m.Answers = append(m.Answers, *v)
			}
		}
		m.Answers = append(m.Answers, soa)
	case x.Type != dnsmessage.TypeSOA:
		m.RCode = dnsmessage.RCodeRefused
	default:
		m.RCode, m.Authoritative = dnsmessage.RCodeRefused, false
	}
	b, _ := m.Pack()
	return b
}

func resource(zone string, r core.Record) *dnsmessage.Resource {
	name := func(s string) dnsmessage.Name { return dnsmessage.MustNewName(strings.TrimSuffix(s, ".") + ".") }
	h := dnsmessage.ResourceHeader{Name: name(strings.TrimPrefix(r.Name+"."+zone, "@.")), Class: dnsmessage.ClassINET, TTL: 3600}
	var b dnsmessage.ResourceBody
	switch r.Type {
	case "A":
		h.Type, b = dnsmessage.TypeA, &dnsmessage.AResource{A: netip.MustParseAddr(r.Value).As4()}
	case "CNAME":
		h.Type, b = dnsmessage.TypeCNAME, &dnsmessage.CNAMEResource{CNAME: name(r.Value)}
	case "NS":
		h.Type, b = dnsmessage.TypeNS, &dnsmessage.NSResource{NS: name(r.Value)}
	case "MX":
		h.Type, b = dnsmessage.TypeMX, &dnsmessage.MXResource{Pref: uint16(r.Prio), MX: name(r.Value)}
	case "TXT":
		h.Type, b = dnsmessage.TypeTXT, &dnsmessage.TXTResource{TXT: []string{r.Value}}
	default:
		return nil
	}
	return &dnsmessage.Resource{Header: h, Body: b}
}
