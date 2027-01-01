package engine

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"

	"golang.org/x/net/dns/dnsmessage"
)

// Without second servers the configuration stays as it always was.
func TestZoneConfig(t *testing.T) {
	in := Zones{Zones: []core.Zone{{Name: "a.example"}, {Name: "b.example", DNSSEC: true}}}
	names := []string{"a.example", "b.example"}
	const plain = "// Written by the panel. Changes in this file are lost.\n" +
		"zone \"a.example\" { type primary; file \"/var/lib/bind/panel/a.example.db\"; allow-transfer { none; }; };\n" +
		"zone \"b.example\" { type primary; file \"/var/lib/bind/panel/b.example.db\"; allow-transfer { none; }; dnssec-policy default; inline-signing yes; };\n"
	if got := zoneConfig(in, names); got != plain {
		t.Errorf("got\n%s", got)
	}
	if !signed(plain, "b.example") || signed(plain, "a.example") || signed(plain, "example") {
		t.Error("signed zones are not told apart")
	}
	in.Seconds = []Peer{{Name: "gockpit-second-1", Secret: strings.Repeat("A", 43) + "=", Addrs: []string{"192.0.2.1", "2001:db8::1"}}, {Addrs: []string{"192.0.2.9"}}}
	got := zoneConfig(in, names)
	for _, want := range []string{`include "/etc/bind/panel.keys";`, `allow-transfer { key "gockpit-second-1"; 192.0.2.9; };`, `notify explicit; also-notify { 192.0.2.1 key "gockpit-second-1"; 2001:db8::1 key "gockpit-second-1"; 192.0.2.9; };`, `b.example.db"; allow-transfer { key "gockpit-second-1"; 192.0.2.9; }; notify explicit;`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing in\n%s", want, got)
		}
	}
	if strings.Contains(got, "192.0.2.1;") || !signed(got, "b.example") {
		t.Errorf("an address is enough where there is a key:\n%s", got)
	}
}

func TestPeerKeys(t *testing.T) {
	good := Peer{Name: "k-1", Secret: strings.Repeat("A", 43) + "=", Addrs: []string{"192.0.2.1"}}
	if s, err := peerKeys([]Peer{good, {Addrs: []string{"192.0.2.2"}}}); err != nil || s != "key \"k-1\" { algorithm hmac-sha256; secret \""+good.Secret+"\"; };\n" {
		t.Errorf("%q %v", s, err)
	}
	for name, f := range map[string]func(p *Peer){
		"no address":     func(p *Peer) { p.Addrs = nil },
		"a name":         func(p *Peer) { p.Addrs = []string{"ns2.example"} },
		"configuration":  func(p *Peer) { p.Addrs = []string{"192.0.2.1; }; zone x"} },
		"a zone":         func(p *Peer) { p.Addrs = []string{"fe80::1%eth0"} },
		"other spelling": func(p *Peer) { p.Addrs = []string{"2001:DB8::1"} },
		"a bad key name": func(p *Peer) { p.Name = `x"; };` },
		"a short key":    func(p *Peer) { p.Secret = "abc" },
		"a bad key":      func(p *Peer) { p.Secret = strings.Repeat(`"`, 43) + "=" },
	} {
		p := good
		f(&p)
		if _, err := peerKeys([]Peer{p}); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
}

func TestNextSerial(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for old, want := range map[string]int64{"": 1_800_000_000, "\t1700000000 ; serial": 1_800_000_000, "\t1800000000 ; serial": 1_800_000_001, "\t1900000000 ; serial": 1_900_000_001} {
		if n := nextSerial(old, now); n != want {
			t.Errorf("after %q comes %d", old, n)
		}
	}
}

func TestServedSerial(t *testing.T) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil {
				continue
			}
			m.Response = true
			if q := m.Questions[0]; q.Name.String() == "signed.test." {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class}, Body: &dnsmessage.SOAResource{NS: q.Name, MBox: q.Name, Serial: 1_800_000_007}}}
			}
			raw, _ := m.Pack()
			c.WriteTo(raw, from)
		}
	}()
	for name, want := range map[string]int64{"signed.test": 1_800_000_007, "other.test": 0} {
		if n := servedSerial(t.Context(), c.LocalAddr().String(), name); n != want {
			t.Errorf("%s: %d", name, n)
		}
	}
}

func TestBehind(t *testing.T) {
	var mu sync.Mutex // several names are asked at a time
	asked := map[string]int{}
	fail := false
	f := &finder{ask: func(_ context.Context, _, host string) ([]netip.Addr, error) {
		mu.Lock()
		asked[host]++
		mu.Unlock()
		switch {
		case fail:
			return nil, &net.DNSError{IsTemporary: true}
		case host == "gone.example.":
			return nil, &net.DNSError{IsNotFound: true}
		}
		return []netip.Addr{netip.MustParseAddr("2001:4860::8"), netip.MustParseAddr("::ffff:8.8.8.9"), netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("127.0.0.1")}, nil
	}}
	zones := []core.Zone{{Name: "a.example", Records: []core.Record{
		{Name: "@", Type: "ALIAS", Value: "shop.other.example"}, {Name: "x", Type: "ALIAS", Value: "gone.example."}, {Name: "y", Type: "ALIAS", Value: "www.b.example"}, {Name: "z", Type: "ALIAS", Value: "round.b.example"}}},
		{Name: "b.example", Records: []core.Record{{Name: "@", Type: "A", Value: "10.1.1.1"}, {Name: "www", Type: "CNAME", Value: "@"}, {Name: "round", Type: "CNAME", Value: "trip.b.example"}, {Name: "trip", Type: "CNAME", Value: "round.b.example"}}}}
	look := f.look(t.Context(), zones)
	for name, want := range map[string]string{"shop.other.example": "[8.8.8.8 8.8.8.9 2001:4860::8]", "gone.example": "[]", "www.b.example": "[10.1.1.1]", "round.b.example": "[]"} {
		a, ok := look(name)
		if s := strings.ReplaceAll(strings.Join(strings.Fields(sprint(a)), " "), "nil", ""); !ok || s != want {
			t.Errorf("%s: %s %v, want %s", name, s, ok, want)
		}
	}
	f.look(t.Context(), zones)
	if asked["shop.other.example."] != 1 || len(asked) != 2 {
		t.Errorf("asked %v", asked)
	}

	// Nobody answers: the old addresses stay.
	fail, f.last = true, nil
	if _, ok := f.look(t.Context(), zones)("shop.other.example"); ok {
		t.Error("no answer looks like one")
	}
	text, err := dns.File(zones[0], func(string) []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("2001:4860::8")}
	})
	if err != nil {
		t.Fatal(err)
	}
	if last := lastBehind(text); len(last) != 4 || !slices.Equal(last["shop.other.example"], []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("2001:4860::8")}) {
		t.Errorf("%v", last)
	}
}

func sprint(all []netip.Addr) string {
	out := []string{}
	for _, a := range all {
		out = append(out, a.String())
	}
	return "[" + strings.Join(out, " ") + "]"
}
