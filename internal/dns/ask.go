package dns

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/boracomet/gockpit/internal/core"
)

// An Asker asks the name servers of other people. What they answer is as little trusted as a file somebody uploads: it
// becomes the text of a zone file and goes through Read.
type Asker struct {
	May  func(netip.Addr) bool // which addresses may be asked
	Port uint16                // 53 when 0
	Find func(ctx context.Context, name string) ([]netip.Addr, error)
	NS   func(ctx context.Context, zone string) ([]string, error)
	Dial func(ctx context.Context, network string, ip netip.Addr) (net.Conn, error)
}

const (
	askWait      = 2 * time.Second
	transferWait = 20 * time.Second
)

// Other kinds of records, which the library does not name.
const (
	typeDS    dnsmessage.Type = 43
	typeSSHFP dnsmessage.Type = 44
	typeTLSA  dnsmessage.Type = 52
	typeCAA   dnsmessage.Type = 257
)

func (a *Asker) at(ip netip.Addr) string {
	port := a.Port
	if port == 0 {
		port = 53
	}
	return netip.AddrPortFrom(ip, port).String()
}

func (a *Asker) find(ctx context.Context, name string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(name); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	if a.Find != nil {
		return a.Find(ctx, name)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
}

// Servers finds the addresses that answer for a domain now, or those of the name server somebody typed.
func (a *Asker) Servers(ctx context.Context, zone, server string) (out []netip.Addr, err error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	names := []string{server}
	if server == "" {
		look := a.NS
		if look == nil {
			look = func(ctx context.Context, zone string) (out []string, err error) {
				all, err := net.DefaultResolver.LookupNS(ctx, dot(zone))
				for _, n := range all {
					out = append(out, strings.TrimSuffix(n.Host, "."))
				}
				return out, err
			}
		}
		if names, err = look(ctx, zone); err != nil || len(names) == 0 {
			return nil, core.Conflict(core.Tf("Nobody answers for %s on the internet yet, so there is nothing to take over.", "%s için internette henüz kimse yanıt vermiyor, yani alınacak bir şey yok.", core.ShowDomain(zone))).With(err)
		}
	}
	kept := false
	for _, n := range names[:min(len(names), 8)] {
		ips, err := a.find(ctx, n)
		if err != nil {
			continue
		}
		for _, ip := range ips {
			if ip = ip.Unmap(); a.May != nil && !a.May(ip) {
				kept = true
			} else if !slices.Contains(out, ip) && len(out) < 12 {
				out = append(out, ip)
			}
		}
	}
	if len(out) == 0 {
		if kept {
			return nil, core.Bad("server", core.T("This name server has an address that cannot be asked from here.", "Bu ad sunucusunun adresine buradan sorulamaz."))
		}
		return nil, core.Bad("server", core.T("The name server cannot be found.", "Ad sunucusu bulunamadı."))
	}
	slices.SortStableFunc(out, func(x, y netip.Addr) int { return x.BitLen() - y.BitLen() }) // IPv4 first, it works everywhere
	return out, nil
}

// Ask gets the records of a domain as the text of a zone file. whole tells whether the name server handed out all of
// them; most do not, and then only the usual names can be asked for.
func (a *Asker) Ask(ctx context.Context, zone, server string, more []string) (text string, whole bool, err error) {
	all, err := a.Servers(ctx, zone, server)
	if err != nil {
		return "", false, err
	}
	for _, ip := range all[:min(len(all), 6)] {
		if t, err := a.transfer(ctx, ip, zone); err == nil {
			return t, true, nil
		} else if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
	}
	for _, ip := range all {
		if _, err := a.Serial(ctx, ip, zone); err != nil {
			continue
		}
		return a.guess(ctx, ip, zone, more), false, nil
	}
	return "", false, core.Conflict(core.Tf("The name servers of %s do not answer.", "%s alan adının ad sunucuları yanıt vermiyor.", core.ShowDomain(zone)))
}

func question(id uint16, name string, kind dnsmessage.Type) ([]byte, error) {
	n, err := dnsmessage.NewName(dot(name))
	if err != nil {
		return nil, err
	}
	b := dnsmessage.NewBuilder(make([]byte, 2, 600), dnsmessage.Header{ID: id})
	b.EnableCompression()
	if err := b.StartQuestions(); err != nil {
		return nil, err
	}
	if err := b.Question(dnsmessage.Question{Name: n, Type: kind, Class: dnsmessage.ClassINET}); err != nil {
		return nil, err
	}
	if kind != dnsmessage.TypeAXFR {
		if err := b.StartAdditionals(); err != nil {
			return nil, err
		}
		var h dnsmessage.ResourceHeader
		if err := h.SetEDNS0(1232, dnsmessage.RCodeSuccess, false); err != nil {
			return nil, err
		}
		if err := b.OPTResource(h, dnsmessage.OPTResource{}); err != nil {
			return nil, err
		}
	}
	msg, err := b.Finish()
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(msg, uint16(len(msg)-2)) // for TCP; UDP goes without it
	return msg, nil
}

func number16() uint16 {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint16(b[:])
}

// answers reads the records of one message. It has to be the answer to our question and nobody else's.
func answers(msg []byte, id uint16, name string, kind dnsmessage.Type) (h dnsmessage.Header, out []dnsmessage.Resource, err error) {
	var p dnsmessage.Parser
	if h, err = p.Start(msg); err != nil {
		return h, nil, err
	}
	if !h.Response || h.ID != id {
		return h, nil, errors.New("not our answer")
	}
	qs, err := p.AllQuestions()
	if err != nil {
		return h, nil, err
	}
	for _, q := range qs {
		if q.Type != kind || !strings.EqualFold(q.Name.String(), dot(name)) {
			return h, nil, errors.New("not our question")
		}
	}
	for {
		r, err := p.Answer()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return h, out, nil
		}
		if err != nil {
			return h, out, err
		}
		out = append(out, r)
	}
}

func (a *Asker) query(ctx context.Context, ip netip.Addr, name string, kind dnsmessage.Type) (h dnsmessage.Header, out []dnsmessage.Resource, err error) {
	id := number16()
	msg, err := question(id, name, kind)
	if err != nil {
		return h, nil, err
	}
	for range 2 {
		if h, out, err = a.udp(ctx, ip, msg[2:], id, name, kind); err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil || !h.Truncated {
		return h, out, err
	}
	c, err := a.dial(ctx, "tcp", ip, askWait*2)
	if err != nil {
		return h, nil, err
	}
	defer c.Close()
	if _, err := c.Write(msg); err != nil {
		return h, nil, err
	}
	b, err := message(c)
	if err != nil {
		return h, nil, err
	}
	return answers(b, id, name, kind)
}

func (a *Asker) dial(ctx context.Context, network string, ip netip.Addr, long time.Duration) (net.Conn, error) {
	open := a.Dial
	if open == nil {
		open = func(ctx context.Context, network string, ip netip.Addr) (net.Conn, error) {
			d := net.Dialer{Timeout: min(long, 4*time.Second)}
			return d.DialContext(ctx, network, a.at(ip))
		}
	}
	c, err := open(ctx, network, ip)
	if err != nil {
		return nil, err
	}
	end := time.Now().Add(long)
	if t, ok := ctx.Deadline(); ok && t.Before(end) {
		end = t
	}
	return c, c.SetDeadline(end)
}

func (a *Asker) udp(ctx context.Context, ip netip.Addr, msg []byte, id uint16, name string, kind dnsmessage.Type) (h dnsmessage.Header, out []dnsmessage.Resource, err error) {
	c, err := a.dial(ctx, "udp", ip, askWait)
	if err != nil {
		return h, nil, err
	}
	defer c.Close()
	if _, err := c.Write(msg); err != nil {
		return h, nil, err
	}
	b := make([]byte, 4096)
	for { // a wrong answer may be somebody guessing; the right one can still come
		n, err := c.Read(b)
		if err != nil {
			return h, nil, err
		}
		if h, out, err = answers(b[:n], id, name, kind); err == nil || h.ID == id && h.Response && h.Truncated {
			return h, out, nil
		}
	}
}

func message(r io.Reader) ([]byte, error) {
	var n [2]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(n[:]))
	_, err := io.ReadFull(r, b)
	return b, err
}

// Serial asks a name server for the version of a domain it has. It is an error when it does not have the domain.
func (a *Asker) Serial(ctx context.Context, ip netip.Addr, zone string) (uint32, error) {
	h, all, err := a.query(ctx, ip, zone, dnsmessage.TypeSOA)
	if err != nil {
		return 0, err
	}
	for _, r := range all {
		if s, ok := r.Body.(*dnsmessage.SOAResource); ok && h.Authoritative && strings.EqualFold(r.Header.Name.String(), dot(zone)) {
			return s.Serial, nil
		}
	}
	return 0, fmt.Errorf("%s has no version of %s: %s", ip, zone, h.RCode)
}

var errNoTransfer = errors.New("the name server does not hand out the whole domain")

// transfer asks for the whole domain at once (AXFR). It is over when the first record comes a second time.
func (a *Asker) transfer(ctx context.Context, ip netip.Addr, zone string) (string, error) {
	c, err := a.dial(ctx, "tcp", ip, transferWait)
	if err != nil {
		return "", err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	id := number16()
	msg, err := question(id, zone, dnsmessage.TypeAXFR)
	if err != nil {
		return "", err
	}
	if _, err := c.Write(msg); err != nil {
		return "", err
	}
	var b strings.Builder
	begun := false
	for {
		m, err := message(c)
		if err != nil {
			return "", err
		}
		h, all, err := answers(m, id, zone, dnsmessage.TypeAXFR)
		if err != nil || h.RCode != dnsmessage.RCodeSuccess || len(all) == 0 {
			return "", errNoTransfer
		}
		for _, r := range all {
			if r.Header.Type == dnsmessage.TypeSOA {
				if begun {
					return b.String(), nil
				}
				begun = true
				continue
			}
			if !begun {
				return "", errNoTransfer
			}
			b.WriteString(show(r))
			if b.Len() > MostFile {
				return "", errNoTransfer
			}
		}
	}
}

// show writes a record of an answer as a line of a zone file. Kinds without a form of their own keep their number, so
// that Read can say what it leaves out.
func show(r dnsmessage.Resource) string {
	if slices.Contains([]dnsmessage.Type{46, 47, 48, 50, 51, 59, 60, 65534}, r.Header.Type) {
		return "" // signatures and keys of the old place
	}
	v, kind := "", strings.TrimPrefix(r.Header.Type.String(), "Type")
	name := func(n dnsmessage.Name) string { return plain(n.String()) }
	switch b := r.Body.(type) {
	case *dnsmessage.AResource:
		v = netip.AddrFrom4(b.A).String()
	case *dnsmessage.AAAAResource:
		if a := netip.AddrFrom16(b.AAAA); !a.Is4In6() {
			v = a.String()
		}
	case *dnsmessage.CNAMEResource:
		v = name(b.CNAME)
	case *dnsmessage.NSResource:
		v = name(b.NS)
	case *dnsmessage.PTRResource:
		v = name(b.PTR)
	case *dnsmessage.MXResource:
		v = fmt.Sprint(b.Pref, " ", name(b.MX))
	case *dnsmessage.SRVResource:
		v = fmt.Sprint(b.Priority, " ", b.Weight, " ", b.Port, " ", name(b.Target))
	case *dnsmessage.TXTResource:
		for _, t := range b.TXT {
			v += ` "` + escaped(t) + `"`
		}
	case *dnsmessage.UnknownResource:
		d := b.Data
		kind = fmt.Sprintf("TYPE%d", r.Header.Type)
		switch {
		case r.Header.Type == typeCAA && len(d) > 2 && len(d) >= 2+int(d[1]):
			kind, v = "CAA", fmt.Sprintf(`%d %s "%s"`, d[0], plain(string(d[2:2+int(d[1])])), escaped(string(d[2+int(d[1]):])))
		case r.Header.Type == typeTLSA && len(d) > 3:
			kind, v = "TLSA", fmt.Sprintf("%d %d %d %s", d[0], d[1], d[2], hex.EncodeToString(d[3:]))
		case r.Header.Type == typeSSHFP && len(d) > 2:
			kind, v = "SSHFP", fmt.Sprintf("%d %d %s", d[0], d[1], hex.EncodeToString(d[2:]))
		case r.Header.Type == typeDS && len(d) > 4:
			kind, v = "DS", fmt.Sprintf("%d %d %d %s", binary.BigEndian.Uint16(d), d[2], d[3], hex.EncodeToString(d[4:]))
		}
	}
	if v == "" {
		v = "?"
	}
	return fmt.Sprintf("%s %d IN %s %s\n", name(r.Header.Name), r.Header.TTL, kind, strings.TrimSpace(v))
}

// plain keeps a name in one word. Letters no name of ours has become a ?, and Read refuses that.
func plain(s string) string {
	return strings.Map(func(c rune) rune {
		if c > 126 || c <= 32 || strings.ContainsRune(`;()"$@\`, c) {
			return '?'
		}
		return c
	}, s)
}

func escaped(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c < 32 || c > 126 || c == '"' || c == '\\' {
			fmt.Fprintf(&b, `\%03d`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// usual are the names most domains have some of. A name server that does not hand out the whole domain only answers
// for names one knows.
var usual = map[string][]dnsmessage.Type{
	"": {dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeMX, dnsmessage.TypeTXT, typeCAA, typeSSHFP},
}

func init() {
	for _, n := range strings.Fields("* www mail webmail smtp imap pop pop3 mx mx1 mx2 ftp sftp cpanel whm plesk panel autodiscover autoconfig mta-sts blog shop store m mobile app api dev test staging beta demo cdn static img images assets media files status help support docs portal login admin secure vpn remote git ns1 ns2 ns3 lyncdiscover sip enterpriseregistration enterpriseenrollment msoid calendar drive docs sites groups tr en") {
		usual[n] = []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeMX, dnsmessage.TypeTXT}
	}
	for _, n := range strings.Fields("_dmarc _mta-sts _smtp._tls _domainkey _acme-challenge _amazonses _github-challenge _spf default._bimi") {
		usual[n] = []dnsmessage.Type{dnsmessage.TypeTXT}
	}
	for _, n := range strings.Fields("default google selector1 selector2 s1 s2 k1 k2 k3 mail dkim panel x email zoho zmail mandrill mailjet mxvault pm key1 key2 sig1 fm1 fm2 fm3 protonmail protonmail2 protonmail3 brevo1 brevo2 resend cm smtp") {
		usual[n+"._domainkey"] = []dnsmessage.Type{dnsmessage.TypeTXT}
	}
	for _, n := range strings.Fields("_autodiscover._tcp _sip._tcp _sip._udp _sip._tls _sips._tcp _sipfederationtls._tcp _xmpp-client._tcp _xmpp-server._tcp _imap._tcp _imaps._tcp _pop3._tcp _pop3s._tcp _submission._tcp _submissions._tcp _caldav._tcp _caldavs._tcp _carddav._tcp _carddavs._tcp _minecraft._tcp _matrix._tcp _matrix-fed._tcp _ts3._udp") {
		usual[n] = []dnsmessage.Type{dnsmessage.TypeSRV}
	}
	for _, n := range strings.Fields("_25._tcp _25._tcp.mail _443._tcp _443._tcp.www") {
		usual[n] = []dnsmessage.Type{typeTLSA}
	}
}

// guess asks for the usual names and the ones the panel knows, some at a time.
func (a *Asker) guess(ctx context.Context, ip netip.Addr, zone string, more []string) string {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	type ask struct {
		name string
		kind dnsmessage.Type
	}
	var todo []ask
	for n, kinds := range usual {
		for _, k := range kinds {
			todo = append(todo, ask{n, k})
		}
	}
	for _, n := range more[:min(len(more), 100)] {
		if usual[n] == nil {
			todo = append(todo, ask{n, dnsmessage.TypeA}, ask{n, dnsmessage.TypeAAAA})
		}
	}
	// When * answers for every name, the same answer for a usual name says nothing about it.
	star := map[string]bool{}
	made := "x" + hex.EncodeToString([]byte{byte(number16()), byte(number16()), byte(number16())}) + "." + zone
	for _, k := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeMX, dnsmessage.TypeTXT, dnsmessage.TypeSRV} {
		_, all, _ := a.query(ctx, ip, made, k)
		for _, r := range all {
			_, says, _ := strings.Cut(show(r), " ")
			star[says] = true
		}
	}
	lines := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	room := make(chan struct{}, 16)
	for _, x := range todo {
		wg.Add(1)
		room <- struct{}{}
		go func() {
			defer func() { <-room; wg.Done() }()
			name := strings.TrimPrefix(x.name+"."+zone, ".")
			_, all, err := a.query(ctx, ip, name, x.kind)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, r := range all {
				// Behind a CNAME comes what the other name says, and that belongs to somebody else.
				if !strings.EqualFold(r.Header.Name.String(), dot(name)) {
					continue
				}
				line := show(r)
				if _, says, _ := strings.Cut(line, " "); !strings.HasPrefix(x.name, "*") && star[says] {
					continue
				}
				lines[line] = true
			}
		}()
	}
	wg.Wait()
	out := make([]string, 0, len(lines))
	for l := range lines {
		out = append(out, l)
	}
	slices.Sort(out)
	return strings.Join(out, "")
}
