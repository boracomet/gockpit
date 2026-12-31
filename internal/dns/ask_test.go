package dns

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// server plays a name server.
type server struct {
	give  bool // hands out everything
	wild  bool
	short bool // says over UDP only that the answer is too long
	all   []dnsmessage.Resource
}

func rr(name string, body dnsmessage.ResourceBody, kind dnsmessage.Type) dnsmessage.Resource {
	return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET, TTL: 600}, Body: body}
}

func (s *server) answer(raw []byte, udp bool) []byte {
	var q dnsmessage.Message
	if q.Unpack(raw) != nil || len(q.Questions) != 1 {
		return nil
	}
	x := q.Questions[0]
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: q.ID, Response: true, Authoritative: true}, Questions: q.Questions}
	switch {
	case x.Type == dnsmessage.TypeAXFR && !s.give:
		m.RCode = dnsmessage.RCodeRefused
	case x.Type == dnsmessage.TypeAXFR:
		m.Answers = append(slices.Clone(s.all), s.all[0])
	case udp && s.short:
		m.Truncated = true
	default:
		for _, r := range s.all {
			if r.Header.Name == x.Name && (r.Header.Type == x.Type || r.Header.Type == dnsmessage.TypeCNAME) {
				m.Answers = append(m.Answers, r)
			}
		}
		if len(m.Answers) == 0 && s.wild && x.Type == dnsmessage.TypeA {
			m.Answers = append(m.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: x.Name, Type: x.Type, Class: x.Class, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 99}}})
		}
	}
	out, err := m.Pack()
	if err != nil {
		return nil
	}
	return out
}

func (s *server) start(t *testing.T) *Asker {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u, err := net.ListenPacket("udp", l.Addr().String())
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = l.Close(); _ = u.Close() })
	go func() {
		b := make([]byte, 2000)
		for {
			n, from, err := u.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = u.WriteTo([]byte("nonsense from somebody else"), from)
			_, _ = u.WriteTo(s.answer(b[:n], true), from)
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if b, err := message(c); err == nil {
					a := s.answer(b, false)
					_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
				}
			}()
		}
	}()
	return &Asker{Port: netip.MustParseAddrPort(l.Addr().String()).Port(), NS: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }}
}

func TestAsk(t *testing.T) {
	name := dnsmessage.MustNewName
	all := []dnsmessage.Resource{
		rr("kahve.example.", &dnsmessage.SOAResource{NS: name("ns.old.example."), MBox: name("a.old.example."), Serial: 77}, dnsmessage.TypeSOA),
		rr("kahve.example.", &dnsmessage.NSResource{NS: name("ns.old.example.")}, dnsmessage.TypeNS),
		rr("kahve.example.", &dnsmessage.AResource{A: [4]byte{198, 51, 100, 7}}, dnsmessage.TypeA),
		rr("kahve.example.", &dnsmessage.TXTResource{TXT: []string{"v=spf1 \"x\"", "\xc3\xa7;"}}, dnsmessage.TypeTXT),
		rr("kahve.example.", &dnsmessage.UnknownResource{Type: typeCAA, Data: []byte("\x00\x05issueletsencrypt.org")}, typeCAA),
		rr("www.kahve.example.", &dnsmessage.CNAMEResource{CNAME: name("kahve.example.")}, dnsmessage.TypeCNAME),
		rr("secret.kahve.example.", &dnsmessage.AResource{A: [4]byte{198, 51, 100, 8}}, dnsmessage.TypeA),
		rr("a b.kahve.example.", &dnsmessage.AResource{A: [4]byte{198, 51, 100, 8}}, dnsmessage.TypeA),
		rr("kahve.example.", &dnsmessage.UnknownResource{Type: 46, Data: []byte("signature")}, 46),
	}
	known := []string{"@ 600 IN A 198.51.100.7", `@ 600 IN CAA 0 issue "letsencrypt.org"`, `@ 600 IN TXT "v=spf1 \"x\"\195\167;"`, "secret 600 IN A 198.51.100.8", "www 600 IN CNAME kahve.example."}
	usually := slices.Delete(slices.Clone(known), 3, 4)
	for what, x := range map[string]struct {
		s    server
		more []string
		want []string
	}{
		"everything at once":     {server{give: true}, nil, known},
		"only the usual names":   {server{}, nil, usually},
		"over TCP, a known name": {server{short: true}, []string{"secret"}, known},
		"with *":                 {server{wild: true}, nil, append([]string{"* 60 IN A 192.0.2.99"}, usually...)},
	} {
		x.s.all = all
		text, whole, err := x.s.start(t).Ask(t.Context(), zone, "", x.more)
		if err != nil || whole != x.s.give {
			t.Errorf("%s: %v, whole: %v", what, err, whole)
			continue
		}
		f, err := Read(text, zone)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range f.Records {
			l, _ := Line(r)
			got = append(got, l)
		}
		slices.Sort(got)
		if !slices.Equal(got, x.want) {
			t.Errorf("%s: %q, want %q", what, got, x.want)
		}
	}

	a := (&server{all: all}).start(t)
	if n, err := a.Serial(t.Context(), netip.MustParseAddr("127.0.0.1"), zone); n != 77 || err != nil {
		t.Errorf("serial %d %v", n, err)
	}
	if _, err := a.Serial(t.Context(), netip.MustParseAddr("127.0.0.1"), "other.example"); err == nil {
		t.Error("a domain that is not there has a version")
	}
	a.May = func(netip.Addr) bool { return false }
	if _, _, err := a.Ask(t.Context(), zone, "", nil); err == nil || !strings.Contains(err.Error(), "cannot be asked") {
		t.Errorf("a closed address is asked: %v", err)
	}
	a.May = nil
	a.NS = func(context.Context, string) ([]string, error) { return nil, io.EOF }
	if _, _, err := a.Ask(t.Context(), zone, "", nil); err == nil {
		t.Error("a domain nobody has is asked for")
	}
}
