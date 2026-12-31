package panel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// The template for new zones

// TemplateWords are the words of a template and what stands in their place. A line with a word that has several values
// is written once for each of them, and not at all when there is none.
var TemplateWords = []struct {
	Word string    `json:"word"`
	Text core.Text `json:"text"`
}{
	{"{{ip}}", core.T("the IPv4 address of the server", "sunucunun IPv4 adresi")},
	{"{{ipv6}}", core.T("its IPv6 address; the line is left out when it has none", "IPv6 adresi; yoksa satır yazılmaz")},
	{"{{ns}}", core.T("your name servers, one line for each", "ad sunucularınız, her biri için bir satır")},
	{"{{domain}}", core.T("the new domain", "yeni alan adı")},
	{"{{hostname}}", core.T("the name of the server", "sunucunun adı")},
}

// usualTemplate is what every new domain gets when nobody changed anything.
var usualTemplate = []core.Record{
	{ID: 1, Name: "@", Type: "NS", Value: "{{ns}}"},
	{ID: 2, Name: "@", Type: "A", Value: "{{ip}}"},
	{ID: 3, Name: "@", Type: "AAAA", Value: "{{ipv6}}"},
	{ID: 4, Name: "www", Type: "A", Value: "{{ip}}"},
	{ID: 5, Name: "www", Type: "AAAA", Value: "{{ipv6}}"},
	{ID: 6, Name: "mail", Type: "A", Value: "{{ip}}"},
	{ID: 7, Name: "mail", Type: "AAAA", Value: "{{ipv6}}"},
}

// Template is the list of records new domains begin with.
type Template struct {
	Records []core.Record `json:"records"`
	Own     bool          `json:"own"` // false while it is the one from above
}

func templateKey(id int64) string { return "dns:template:" + itoa(id) }

func (p *Panel) readTemplate(ctx context.Context, id int64) []core.Record {
	var out []core.Record
	if raw := p.Setting(ctx, templateKey(id)); raw == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// templateOwner says whose template somebody changes: the one of the whole panel, or that of a reseller for their customers.
func templateOwner(u *User) (int64, error) {
	switch u.Role {
	case Admin:
		return 0, nil
	case Reseller:
		return u.ID, nil
	}
	return 0, core.ErrDenied
}

func (p *Panel) Template(ctx context.Context, u *User) (Template, error) {
	id, err := templateOwner(u)
	if err != nil {
		return Template{}, err
	}
	if t := p.readTemplate(ctx, id); t != nil {
		return Template{t, true}, nil
	}
	if t := p.readTemplate(ctx, 0); id != 0 && t != nil {
		return Template{t, false}, nil
	}
	return Template{slices.Clone(usualTemplate), false}, nil
}

// templateFor is the template that counts for the domains of somebody.
func (p *Panel) templateFor(ctx context.Context, t *User) []core.Record {
	ids := []int64{t.Parent, 0} // without a parent it is the same one twice
	if t.Role == Reseller {
		ids[0] = t.ID
	}
	for _, id := range ids {
		if x := p.readTemplate(ctx, id); x != nil {
			return x
		}
	}
	return usualTemplate
}

// what fills the words of a template.
type words struct {
	ip4, ip6, ns     []string
	domain, hostname string
}

// expand writes a template out for a domain.
func expand(t []core.Record, w words) ([]core.Record, error) {
	out := []core.Record{}
	for _, r := range t {
		all := []core.Record{{Name: r.Name, Type: r.Type, Value: r.Value, Prio: r.Prio, TTL: r.TTL}}
		for _, x := range []struct {
			word string
			with []string
		}{{"{{ip}}", w.ip4}, {"{{ipv6}}", w.ip6}, {"{{ns}}", w.ns}, {"{{domain}}", []string{w.domain}}, {"{{hostname}}", []string{w.hostname}}} {
			var next []core.Record
			for _, r := range all {
				if !strings.Contains(r.Name+" "+r.Value, x.word) {
					next = append(next, r)
					continue
				}
				for _, v := range x.with {
					n := r
					n.Name, n.Value = strings.ReplaceAll(r.Name, x.word, v), strings.ReplaceAll(r.Value, x.word, v)
					next = append(next, n)
				}
			}
			if all = next; len(all) > 100 {
				return nil, core.Bad("value", core.T("This line would make far too many records.", "Bu satır çok fazla kayıt oluşturur."))
			}
		}
		for _, r := range all {
			if strings.Contains(r.Name+r.Value, "{{") || strings.Contains(r.Name+r.Value, "}}") {
				return nil, core.Bad("value", core.Tf("There is an unknown word in %s.", "%s içinde bilinmeyen bir sözcük var.", r.Name+" "+r.Value))
			}
			r, err := dns.Clean(w.domain, r)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(out, func(o core.Record) bool { return dns.Same(o, r) }) {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

var sampleWords = words{ip4: []string{"203.0.113.7"}, ip6: []string{"2001:db8::7"}, ns: []string{"ns1.example.com", "ns2.example.com"}, domain: "domain.example", hostname: "server.example.com"}

// changeTemplate checks a changed template with example values before it is kept.
func (p *Panel) changeTemplate(ctx context.Context, u *User, f func([]core.Record) ([]core.Record, error)) error {
	id, err := templateOwner(u)
	if err != nil {
		return err
	}
	defer p.lock(-2000)()
	t, err := p.Template(ctx, u)
	if err != nil {
		return err
	}
	next, err := f(t.Records)
	if err != nil {
		return err
	}
	if len(next) > 100 {
		return core.Conflict(core.T("A template can have at most 100 lines.", "Bir şablonda en fazla 100 satır olabilir."))
	}
	recs, err := expand(next, sampleWords)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(recs, apexNS) {
		recs = append(recs, core.Record{Name: "@", Type: "NS", Value: "ns1.example.com"})
	}
	if err := dns.Fits(sampleWords.domain, recs); err != nil {
		return err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "dns.template", "")
	return p.SetSetting(ctx, templateKey(id), string(raw))
}

func apexNS(r core.Record) bool { return r.Name == "@" && r.Type == "NS" }

func (p *Panel) SaveTemplate(ctx context.Context, u *User, r core.Record) error {
	return p.changeTemplate(ctx, u, func(all []core.Record) ([]core.Record, error) {
		r.Type, r.Name, r.Value = strings.ToUpper(strings.TrimSpace(r.Type)), strings.TrimSpace(r.Name), strings.TrimSpace(r.Value)
		if r.Name == "" {
			r.Name = "@"
		}
		// The line itself has to be right, whatever the others are.
		if _, err := expand([]core.Record{r}, sampleWords); err != nil {
			return nil, err
		}
		if r.ID != 0 {
			i := slices.IndexFunc(all, func(o core.Record) bool { return o.ID == r.ID })
			if i < 0 {
				return nil, core.ErrNotFound
			}
			all[i] = r
			return all, nil
		}
		for _, o := range all {
			r.ID = max(r.ID, o.ID)
		}
		r.ID++
		return append(all, r), nil
	})
}

func (p *Panel) RemoveTemplate(ctx context.Context, u *User, id int64) error {
	return p.changeTemplate(ctx, u, func(all []core.Record) ([]core.Record, error) {
		n := len(all)
		if all = slices.DeleteFunc(all, func(o core.Record) bool { return o.ID == id }); len(all) == n {
			return nil, core.ErrNotFound
		}
		return all, nil
	})
}

// ResetTemplate goes back to the one from above.
func (p *Panel) ResetTemplate(ctx context.Context, u *User) error {
	id, err := templateOwner(u)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "dns.template", "")
	return p.SetSetting(ctx, templateKey(id), "")
}

// fresh are the records a new domain of somebody begins with.
func (p *Panel) fresh(ctx context.Context, t *User, name string) ([]core.Record, error) {
	addrs, err := p.reachable(ctx, t.Server)
	if err != nil {
		return nil, err
	}
	w := words{domain: name, ns: p.NameServers(ctx), hostname: p.Hostname(ctx, t.Server)}
	if len(w.ns) == 0 {
		w.ns = []string{"ns1." + name, "ns2." + name}
	}
	if !strings.Contains(w.hostname, ".") {
		w.hostname = "mail." + name
	}
	for _, a := range addrs {
		if strings.Contains(a, ":") {
			w.ip6 = append(w.ip6, a)
		} else {
			w.ip4 = append(w.ip4, a)
		}
	}
	lines := p.templateFor(ctx, t)
	if strings.HasSuffix(name, ".arpa") { // a zone of addresses has no website
		lines = slices.DeleteFunc(slices.Clone(lines), func(r core.Record) bool { return r.Type != "NS" && r.Type != "PTR" })
	}
	out, err := expand(lines, w)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(out, apexNS) {
		ns, err := expand(usualTemplate[:1], w)
		if err != nil {
			return nil, err
		}
		out = append(ns, out...)
	}
	// Name servers whose names lie in the domain itself need their address here. The second one leads to the second
	// server when there is one.
	where := [][]string{addrs}
	for _, s := range p.seconds(ctx) {
		if s.Server != t.Server {
			where = append(where, s.Addrs)
		}
	}
	i := 0
	for _, r := range slices.Clone(out) {
		if !apexNS(r) {
			continue
		}
		at := where[min(i, len(where)-1)]
		i++
		short, in := strings.CutSuffix(r.Value, "."+name)
		if !in || slices.ContainsFunc(out, func(o core.Record) bool {
			return o.Name == short && slices.Contains([]string{"A", "AAAA", "CNAME", "ALIAS"}, o.Type)
		}) {
			continue
		}
		for _, a := range at {
			kind := "A"
			if strings.Contains(a, ":") {
				kind = "AAAA"
			}
			out = append(out, core.Record{Name: short, Type: kind, Value: a})
		}
	}
	return out, dns.Fits(name, out)
}

// ownServers are the records that lead to the name servers of this panel, for a domain that brings its other records along.
func (p *Panel) ownServers(ctx context.Context, t *User, name string) ([]core.Record, error) {
	all, err := p.fresh(ctx, t, name)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, r := range all {
		if apexNS(r) {
			names[r.Value] = true
		}
	}
	return slices.DeleteFunc(all, func(r core.Record) bool {
		return !apexNS(r) && (r.Type != "A" && r.Type != "AAAA" || !names[r.Name+"."+name])
	}), nil
}

// TemplateText is the template written out for a domain that is here already, for the import.
func (p *Panel) TemplateText(ctx context.Context, u *User, id int64) (string, error) {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return "", err
	}
	t, err := p.Person(ctx, u, z.User)
	if err != nil {
		return "", err
	}
	all, err := p.fresh(ctx, &t, z.Name)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, r := range all {
		if apexNS(r) {
			continue
		}
		line, err := dns.Line(r)
		if err != nil {
			return "", err
		}
		b.WriteString(line + "\n")
	}
	return b.String(), nil
}

// Second name servers

// A Second answers for the same domains, so that they go on working when one server is away.
type Second struct {
	ID     int64    `json:"id"`
	Server int64    `json:"server,omitempty"` // one of this panel, or 0 for one that belongs to somebody else
	Name   string   `json:"name"`
	Addrs  []string `json:"addrs"`
	Key    string   `json:"key,omitempty"` // the name of the key both know; empty when the address has to do
	secret string
}

func (s *Second) peer() engine.Peer {
	return engine.Peer{Name: s.Key, Secret: s.secret, Addrs: s.Addrs}
}

type keptSecond struct {
	Second
	Secret string `json:"secret"`
}

const secondsKey = "dns:seconds"

func (p *Panel) seconds(ctx context.Context) []Second {
	raw := p.Setting(ctx, secondsKey)
	if raw == "" {
		return nil
	}
	plain, err := p.Box.Open(secondsKey, raw)
	var all []keptSecond
	if err != nil || json.Unmarshal([]byte(plain), &all) != nil {
		slog.Error("the list of second name servers cannot be read", "err", err)
		return nil
	}
	out := make([]Second, len(all))
	for i, x := range all {
		out[i] = x.Second
		out[i].secret = x.Secret
	}
	return out
}

func (p *Panel) keepSeconds(ctx context.Context, all []Second) error {
	kept := make([]keptSecond, len(all))
	for i, x := range all {
		kept[i] = keptSecond{x, x.secret}
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	return p.SetSetting(ctx, secondsKey, p.Box.Seal(secondsKey, string(raw)))
}

func (p *Panel) Seconds(ctx context.Context, u *User) ([]Second, error) {
	if u.Role != Admin {
		return nil, core.ErrDenied
	}
	return append([]Second{}, p.seconds(ctx)...), nil
}

func newKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// KeyText is the key the way BIND wants it. It is shown once.
func (s *Second) KeyText() string {
	if s.Key == "" {
		return ""
	}
	return fmt.Sprintf("key %q {\n\talgorithm hmac-sha256;\n\tsecret %q;\n};\n", s.Key, s.secret)
}

// NewSecond is what somebody fills in for a second name server.
type NewSecond struct {
	Server  int64  `json:"server"`  // one of this panel
	Address string `json:"address"` // or the address of another one
	Name    string `json:"name"`
	NoKey   bool   `json:"no_key"`
}

// AddSecond lets another server answer for all domains too.
func (p *Panel) AddSecond(ctx context.Context, u *User, in NewSecond) (*Second, error) {
	if u.Role != Admin {
		return nil, core.ErrDenied
	}
	defer p.lock(-2001)()
	all := p.seconds(ctx)
	s := Second{Server: in.Server, secret: newKey()}
	for _, o := range all {
		s.ID = max(s.ID, o.ID)
	}
	s.ID++
	s.Key = fmt.Sprintf("%s-second-%d", brand.Bin, s.ID)
	if in.Server != 0 {
		x, err := p.Server(ctx, in.Server)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(all, func(o Second) bool { return o.Server == in.Server }) {
			return nil, core.Bad("server", core.T("This server is a second name server already.", "Bu sunucu zaten ikinci ad sunucusu."))
		}
		if s.Name, s.Addrs = x.Name, nil; s.Name == "" {
			s.Name = "Server " + itoa(x.ID)
		}
		if s.Addrs, err = p.reachable(ctx, x.ID); err != nil {
			return nil, err
		}
		c, err := p.Engine(ctx, x.ID)
		if err != nil {
			return nil, err
		}
		if err := c.Call(ctx, "dns.second", engine.Copies{}, nil, nil); err != nil { // says so when it has no DNS
			return nil, err
		}
	} else {
		for _, a := range strings.FieldsFunc(in.Address, func(c rune) bool { return c == ' ' || c == ',' || c == '\n' || c == '\r' || c == '\t' }) {
			x, err := netip.ParseAddr(a)
			if err != nil || x.Zone() != "" || x.IsLoopback() || x.IsUnspecified() || x.IsMulticast() {
				return nil, core.Bad("address", core.T("Write the IP address of the other name server, such as 203.0.113.9.", "Diğer ad sunucusunun IP adresini yazın, 203.0.113.9 gibi."))
			}
			if a = x.Unmap().String(); !slices.Contains(s.Addrs, a) {
				s.Addrs = append(s.Addrs, a)
			}
		}
		if len(s.Addrs) == 0 || len(s.Addrs) > 4 {
			return nil, core.Bad("address", core.T("Write one to four IP addresses.", "Bir ile dört arasında IP adresi yazın."))
		}
		for _, o := range all {
			if slices.ContainsFunc(o.Addrs, func(a string) bool { return slices.Contains(s.Addrs, a) }) {
				return nil, core.Bad("address", core.T("A second name server with this address is here already.", "Bu adresle bir ikinci ad sunucusu zaten var."))
			}
		}
		var err error
		if s.Name, err = core.Line("name", in.Name, 60); err != nil {
			return nil, err
		}
		if s.Name == "" {
			s.Name = s.Addrs[0]
		}
		if in.NoKey {
			s.Key, s.secret = "", ""
		}
	}
	if len(all) >= 8 {
		return nil, core.Conflict(core.T("Eight second name servers are enough.", "Sekiz ikinci ad sunucusu yeterli."))
	}
	if err := p.keepSeconds(ctx, append(slices.Clone(all), s)); err != nil {
		return nil, err
	}
	// First the servers learn who may have copies, then the new one asks for them.
	if err := p.pushAll(ctx); err != nil {
		ctx := context.WithoutCancel(ctx)
		return nil, errors.Join(err, p.keepSeconds(ctx, all), p.pushAll(ctx))
	}
	p.Audit(ctx, u, "dns.second_add", s.Name)
	return &s, p.pushSecond(ctx, s)
}

// NewSecondKey makes a new key. The old one is worth nothing from then on.
func (p *Panel) NewSecondKey(ctx context.Context, u *User, id int64) (*Second, error) {
	if u.Role != Admin {
		return nil, core.ErrDenied
	}
	defer p.lock(-2001)()
	all := p.seconds(ctx)
	i := slices.IndexFunc(all, func(s Second) bool { return s.ID == id })
	if i < 0 {
		return nil, core.ErrNotFound
	}
	all[i].Key, all[i].secret = fmt.Sprintf("%s-second-%d", brand.Bin, id), newKey()
	if err := p.keepSeconds(ctx, all); err != nil {
		return nil, err
	}
	p.Audit(ctx, u, "dns.second_key", all[i].Name)
	return &all[i], errors.Join(p.pushAll(ctx), p.pushSecond(ctx, all[i]))
}

func (p *Panel) RemoveSecond(ctx context.Context, u *User, id int64) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	defer p.lock(-2001)()
	all := p.seconds(ctx)
	i := slices.IndexFunc(all, func(s Second) bool { return s.ID == id })
	if i < 0 {
		return core.ErrNotFound
	}
	gone := all[i]
	if err := p.keepSeconds(ctx, slices.Delete(slices.Clone(all), i, i+1)); err != nil {
		return err
	}
	p.Audit(ctx, u, "dns.second_remove", gone.Name)
	if gone.Server != 0 {
		p.later(func(ctx context.Context) { p.pushSeconds(ctx) }) // it stops answering as soon as it can be reached
	}
	return p.pushAll(ctx)
}

// pushAll tells every server with domains about its zones.
func (p *Panel) pushAll(ctx context.Context) error {
	ids, err := store.Query(ctx, p.DB, func(scan func(...any) error) (n int64, err error) { return n, scan(&n) }, `SELECT DISTINCT server FROM zones`)
	for _, id := range ids {
		err = errors.Join(err, p.pushDNS(ctx, id))
	}
	return err
}

func copiesKey(server int64) string { return "dns:copies:" + itoa(server) }

// pushSecond tells a second server of this panel which zones it gets from where.
func (p *Panel) pushSecond(ctx context.Context, s Second) error {
	if s.Server == 0 {
		return nil
	}
	defer p.lock(-3000 - s.Server)()
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	in := engine.Copies{Key: engine.Peer{Name: s.Key, Secret: s.secret}}
	all, err := store.Query(ctx, p.DB, scanZone, zoneCols+`server <> ? ORDER BY server, name`, s.Server)
	if err != nil {
		return err
	}
	for i, z := range all {
		if i == 0 || all[i-1].Server != z.Server {
			at, err := p.reachable(ctx, z.Server)
			if err != nil {
				return err
			}
			in.From = append(in.From, engine.Origin{Addrs: at})
		}
		o := &in.From[len(in.From)-1]
		o.Zones = append(o.Zones, z.Name)
	}
	if err := p.SetSetting(ctx, copiesKey(s.Server), "1"); err != nil {
		return err
	}
	return c.Call(ctx, "dns.second", in, nil, nil)
}

// pushSeconds does so for all of them, and takes the copies from servers that are none any more.
func (p *Panel) pushSeconds(ctx context.Context) {
	all := p.seconds(ctx)
	for _, s := range all {
		if err := p.pushSecond(ctx, s); err != nil {
			slog.Warn("a second name server did not take its zones", "server", s.Name, "err", err)
		}
	}
	for _, s := range must(p.Servers(ctx)) {
		if p.Setting(ctx, copiesKey(s.ID)) == "" || slices.ContainsFunc(all, func(x Second) bool { return x.Server == s.ID }) {
			continue
		}
		c, err := p.Engine(ctx, s.ID)
		if err == nil {
			err = c.Call(ctx, "dns.second", engine.Copies{}, nil, nil)
		}
		if err == nil {
			err = p.SetSetting(ctx, copiesKey(s.ID), "")
		}
		if err != nil {
			slog.Warn("a former second name server keeps its zones", "server", s.Name, "err", err)
		}
	}
}

// later does something nobody has to wait for.
func (p *Panel) later(f func(context.Context)) {
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		ctx, cancel := context.WithTimeout(p.life, 2*time.Minute)
		defer cancel()
		f(ctx)
	}()
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

// tendDNS writes the addresses behind ALIAS records anew, keeps second servers up to date and says when one is silent.
func (p *Panel) tendDNS(ctx context.Context) {
	for _, id := range must(store.Query(ctx, p.DB, func(scan func(...any) error) (n int64, err error) { return n, scan(&n) }, `SELECT DISTINCT server FROM zones WHERE records LIKE '%"type":"ALIAS"%'`)) {
		if err := p.pushDNS(ctx, id); err != nil {
			slog.Warn("the ALIAS records were not renewed", "server", id, "err", err)
		}
	}
	p.pushSeconds(ctx)
	root, err := p.Root(ctx)
	if err != nil || len(p.seconds(ctx)) == 0 {
		return
	}
	all := must(p.CheckSeconds(ctx, root))
	p.remind(ctx, all)
	for _, s := range all {
		if s.Good || s.Zones == 0 {
			p.missed(-s.ID, 0)
			continue
		}
		if p.missed(-s.ID, 1) == 3 {
			p.tellAdmins(ctx, Letter{Must: true, Mark: "second:" + itoa(s.ID) + ":" + p.day(), Subject: core.Tf("The second name server %s is not up to date", "İkinci ad sunucusu %s güncel değil", s.Name), Path: "/dns/second", Button: core.T("See what is wrong", "Sorunu gör"), Lines: []core.Text{
				core.T("The panel asked it three times in fifteen minutes. Your domains go on working, but nobody steps in when the first server is away.", "Panel on beş dakika içinde üç kez sordu. Alan adlarınız çalışmaya devam ediyor, ama ilk sunucu kapanırsa yerine geçen olmaz."),
			}})
		}
	}
}

// remind tells second servers again about domains that changed while they were away.
func (p *Panel) remind(ctx context.Context, all []SecondState) {
	old := map[int64][]string{}
	for _, s := range all {
		for _, a := range s.Behind {
			var on int64
			if a.Why == whyOld && p.DB.QueryRowContext(ctx, `SELECT server FROM zones WHERE name = ?`, a.Name).Scan(&on) == nil && !slices.Contains(old[on], a.Name) {
				old[on] = append(old[on], a.Name)
			}
		}
	}
	for on, names := range old {
		c, err := p.Engine(ctx, on)
		if err == nil {
			err = c.Call(ctx, "dns.notify", engine.Names{Names: names}, nil, nil)
		}
		if err != nil {
			slog.Warn("a second name server was not told again", "server", on, "err", err)
		}
	}
}

// Does everybody say the same?

// An Answer is what one name server says about one domain.
type Answer struct {
	Name   string    `json:"name"`
	Addr   string    `json:"addr"`
	Second int64     `json:"second,omitempty"` // 0 is the first server
	Serial uint32    `json:"serial,omitempty"`
	Same   bool      `json:"same"`
	Why    core.Text `json:"why"`
}

var (
	whySilent = core.T("Does not answer", "Yanıt vermiyor")
	whyNone   = core.T("Does not have this domain", "Bu alan adı onda yok")
	whyOld    = core.T("Has an older version", "Eski sürüm var")
	whySame   = core.T("Up to date", "Güncel")
)

func (p *Panel) firstAddr(ctx context.Context, server int64) string {
	if server == 1 && p.Names == nil {
		return "127.0.0.1" // the panel lives there
	}
	all, _ := p.reachable(ctx, server)
	if len(all) == 0 {
		return ""
	}
	return all[0]
}

func (p *Panel) serial(ctx context.Context, a *dns.Asker, addr, zone string) (uint32, core.Text) {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return 0, whySilent
	}
	n, err := a.Serial(ctx, ip, zone)
	var ne interface{ Timeout() bool }
	switch {
	case err == nil:
		return n, whySame
	case errors.As(err, &ne) || ctx.Err() != nil: // of the network
		return 0, whySilent
	}
	return 0, whyNone
}

// Answers asks every name server of the panel for its version of a domain.
func (p *Panel) Answers(ctx context.Context, z Zone) []Answer {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	out := []Answer{{Name: p.serverName(ctx, z.Server), Addr: p.firstAddr(ctx, z.Server)}}
	for _, s := range p.seconds(ctx) {
		if s.Server != z.Server {
			out = append(out, Answer{Name: s.Name, Addr: s.Addrs[0], Second: s.ID})
		}
	}
	a := p.asker(&User{Role: Admin})
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].Serial, out[i].Why = p.serial(ctx, a, out[i].Addr, z.Name)
		}()
	}
	wg.Wait()
	for i := range out {
		out[i].judge(out[0].Serial)
	}
	return out
}

func (a *Answer) judge(first uint32) {
	if a.Serial == 0 {
		return
	}
	if a.Same = a.Serial == first; !a.Same && first != 0 {
		a.Why = whyOld
	}
}

func (p *Panel) serverName(ctx context.Context, id int64) string {
	s, err := p.Server(ctx, id)
	if err != nil || s.Name == "" {
		return itoa(id)
	}
	return s.Name
}

// SecondState tells how a second name server keeps up.
type SecondState struct {
	Second
	Zones  int      `json:"zones"` // how many it should have
	Fine   int      `json:"fine"`  // how many are up to date
	Good   bool     `json:"good"`
	Behind []Answer `json:"behind"` // the others, Name is the domain
	Conf   string   `json:"conf,omitempty"`
}

// CheckSeconds asks all second name servers about all domains, many at a time.
func (p *Panel) CheckSeconds(ctx context.Context, u *User) ([]SecondState, error) {
	all, err := p.Seconds(ctx, u)
	if err != nil {
		return nil, err
	}
	out := []SecondState{}
	if len(all) == 0 {
		return out, nil
	}
	zones, err := store.Query(ctx, p.DB, scanZone, zoneCols+`1 = 1 ORDER BY name`)
	if err != nil {
		return nil, err
	}
	first, from := map[int64]string{}, map[int64][]string{}
	for _, z := range zones {
		if _, ok := first[z.Server]; !ok {
			first[z.Server] = p.firstAddr(ctx, z.Server)
			from[z.Server], _ = p.reachable(ctx, z.Server)
		}
	}
	short, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	a := p.asker(u)
	want := make([]uint32, len(zones))
	many := func(n int, f func(i int)) {
		var wg sync.WaitGroup
		room := make(chan struct{}, 32)
		for i := range n {
			wg.Add(1)
			room <- struct{}{}
			go func() { defer func() { <-room; wg.Done() }(); f(i) }()
		}
		wg.Wait()
	}
	many(len(zones), func(i int) { want[i], _ = p.serial(short, a, first[zones[i].Server], zones[i].Name) })
	for _, s := range all {
		st := SecondState{Second: s, Behind: []Answer{}}
		got := make([]Answer, len(zones))
		// A server that is away would cost two seconds for every domain.
		silent := false
		if i := slices.IndexFunc(zones, func(z Zone) bool { return z.Server != s.Server }); i >= 0 {
			_, why := p.serial(short, a, s.Addrs[0], zones[i].Name)
			silent = why == whySilent
		}
		many(len(zones), func(i int) {
			if zones[i].Server == s.Server {
				return
			}
			got[i] = Answer{Name: zones[i].Name, Addr: s.Addrs[0], Second: s.ID, Why: whySilent}
			if !silent {
				got[i].Serial, got[i].Why = p.serial(short, a, s.Addrs[0], zones[i].Name)
			}
			got[i].judge(want[i])
		})
		for _, x := range got {
			if x.Name == "" {
				continue
			}
			st.Zones++
			if x.Same {
				st.Fine++
			} else if len(st.Behind) < 50 {
				st.Behind = append(st.Behind, x)
			}
		}
		st.Good = st.Fine == st.Zones
		if s.Server == 0 {
			st.Conf = secondConf(&s, zones, from)
		}
		out = append(out, st)
	}
	return out, nil
}

// secondConf is what a BIND of somebody else needs to become a second name server.
func secondConf(s *Second, zones []Zone, from map[int64][]string) string {
	var b strings.Builder
	with := ""
	if s.Key != "" {
		with = fmt.Sprintf(" key %q", s.Key)
	}
	for _, z := range zones {
		fmt.Fprintf(&b, "zone %q { type secondary; primaries { ", z.Name)
		for _, a := range from[z.Server] {
			b.WriteString(a + with + "; ")
		}
		fmt.Fprintf(&b, "}; file \"%s.db\"; };\n", z.Name)
	}
	return b.String()
}

// UseSecond lets the second name of every domain lead to a second name server. Until then nobody ever asks it.
func (p *Panel) UseSecond(ctx context.Context, u *User, id int64) (n int, err error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	all := p.seconds(ctx)
	i := slices.IndexFunc(all, func(s Second) bool { return s.ID == id })
	if i < 0 {
		return 0, core.ErrNotFound
	}
	zones, err := p.Zones(ctx, u)
	if err != nil {
		return 0, err
	}
	// Where the name server number i+2 of each domain lies, in whichever zone that is.
	names := map[string]bool{}
	for _, z := range zones {
		var ns []string
		for _, r := range z.Records {
			if apexNS(r) {
				ns = append(ns, strings.TrimSuffix(r.Value, "."))
			}
		}
		if z.Server != all[i].Server && len(ns) > i+1 {
			names[ns[i+1]] = true
		}
	}
	for _, z := range zones {
		var at []string
		for name := range names {
			if short, in := strings.CutSuffix(name, "."+z.Name); in && !slices.ContainsFunc(zones, func(o Zone) bool {
				return len(o.Name) > len(z.Name) && strings.HasSuffix("."+name, "."+o.Name)
			}) {
				at = append(at, short)
			}
		}
		slices.Sort(at)
		if len(at) == 0 {
			continue
		}
		var want []core.Record
		for _, short := range at {
			for _, a := range all[i].Addrs {
				kind := "A"
				if strings.Contains(a, ":") {
					kind = "AAAA"
				}
				want = append(want, core.Record{Name: short, Type: kind, Value: a})
			}
		}
		here := func(r core.Record) bool { return slices.Contains(at, r.Name) && (r.Type == "A" || r.Type == "AAAA") }
		have := slices.DeleteFunc(slices.Clone(z.Records), func(r core.Record) bool { return !here(r) })
		if len(have) == len(want) && !slices.ContainsFunc(want, func(w core.Record) bool {
			return !slices.ContainsFunc(have, func(h core.Record) bool { return dns.Same(h, w) })
		}) {
			continue
		}
		if err := p.changeZone(ctx, u, z.ID, "dns.second_use", func(z *Zone) error {
			z.Records = slices.DeleteFunc(z.Records, here)
			for _, r := range want {
				z.add(r)
			}
			return nil
		}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
