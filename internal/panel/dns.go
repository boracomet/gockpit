package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

type Zone struct {
	ID      int64         `json:"id"`
	User    int64         `json:"user"`
	Owner   string        `json:"owner"`
	Server  int64         `json:"server"`
	Name    string        `json:"name"`
	DNSSEC  bool          `json:"dnssec"`
	SOA     *core.SOA     `json:"soa,omitempty"`
	Records []core.Record `json:"records"`
	next    int64
}

func (z *Zone) add(r core.Record) {
	r.ID = z.next
	z.next++
	z.Records = append(z.Records, r)
}

func (z *Zone) wire() core.Zone {
	return core.Zone{Name: z.Name, DNSSEC: z.DNSSEC, SOA: z.SOA, Records: z.Records}
}

func scanZone(scan func(...any) error) (z Zone, err error) {
	var recs, soa string
	if err = scan(&z.ID, &z.User, &z.Owner, &z.Server, &z.Name, &z.DNSSEC, &z.next, &recs, &soa); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return z, err
	}
	if soa != "" {
		if err := json.Unmarshal([]byte(soa), &z.SOA); err != nil {
			return z, err
		}
	}
	return z, json.Unmarshal([]byte(recs), &z.Records)
}

const zoneCols = `SELECT id, user, (SELECT email FROM users WHERE id = zones.user), server, name, dnssec, next, records, soa FROM zones WHERE `

func (p *Panel) Zones(ctx context.Context, u *User) ([]Zone, error) {
	where, args := p.below(u, "user")
	return store.Query(ctx, p.DB, scanZone, zoneCols+where+u.onlyZones()+` ORDER BY name`, args...)
}

func (p *Panel) Zone(ctx context.Context, u *User, id int64) (Zone, error) {
	z, err := scanZone(p.DB.QueryRowContext(ctx, zoneCols+`id = ?`+u.onlyZones(), id).Scan)
	if err == nil {
		_, err = p.Person(ctx, u, z.User)
	}
	if err != nil {
		return Zone{}, err
	}
	return z, nil
}

func (p *Panel) zoneByName(ctx context.Context, name string) (Zone, error) {
	return scanZone(p.DB.QueryRowContext(ctx, zoneCols+`name = ?`, name).Scan)
}

// NameServers are what customers enter where they bought their domain.
func (p *Panel) NameServers(ctx context.Context) []string {
	if s := strings.Fields(p.Setting(ctx, "nameservers")); len(s) > 0 {
		return s
	}
	return nil
}

// reachable says where a server answers the internet. A server in a network of its own only knows addresses
// from there; then its name may know better.
func (p *Panel) reachable(ctx context.Context, server int64) ([]string, error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return nil, err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return nil, err
	}
	var open, all []string
	for _, s := range i.IPs {
		a, err := netip.ParseAddr(s)
		if err != nil || a.IsLoopback() {
			continue
		}
		all = append(all, a.String())
		if core.Public(a) {
			open = append(open, a.String())
		}
	}
	if len(open) == 0 {
		if h := p.Setting(ctx, "hostname:"+itoa(server)); h != "" {
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			found, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
			for _, a := range found {
				if a = a.Unmap(); core.Public(a) {
					open = append(open, a.String())
				}
			}
		}
	}
	if len(open) > 0 {
		return open, nil
	}
	return all, nil
}

func (p *Panel) AddZone(ctx context.Context, u *User, user int64, name string) (int64, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return 0, err
	}
	if name, err = core.Domain("domain", name); err != nil {
		return 0, err
	}
	if u.only("") != "" {
		return 0, ErrPart
	}
	if err := p.claim(ctx, p.DB, &t, -1, []string{"dns-check." + name}); err != nil {
		return 0, err
	}
	if in, err := p.signedIn(ctx, u, name); err != nil || len(in) > 0 {
		return 0, errors.Join(err, errMailKey)
	}
	recs, err := p.fresh(ctx, &t, name)
	if err != nil {
		return 0, err
	}
	z := Zone{Name: name, next: 1, Records: []core.Record{}}
	for _, r := range recs {
		z.add(r)
	}
	raw, err := json.Marshal(z.Records)
	if err != nil {
		return 0, err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO zones (user, server, name, next, records) VALUES (?,?,?,?,?)`, t.ID, t.Server, name, z.next, string(raw))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, core.Bad("domain", core.T("This domain is already here.", "Bu alan adı zaten burada."))
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := p.pushDNS(ctx, t.Server); err != nil {
		_, _ = p.DB.ExecContext(ctx, `DELETE FROM zones WHERE id = ?`, id)
		return 0, err
	}
	p.Audit(ctx, u, "dns.add", name)
	var mail int64
	if p.DB.QueryRowContext(ctx, `SELECT id FROM mail_domains WHERE name = ?`, name).Scan(&mail) == nil {
		return id, p.MailToZone(ctx, u, mail)
	}
	return id, nil
}

func (p *Panel) changeZone(ctx context.Context, u *User, id int64, action string, f func(z *Zone) error) error {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return err
	}
	defer p.lock(-1000 - z.Server)()
	if z, err = p.Zone(ctx, u, id); err != nil { // somebody else may have changed it while we waited
		return err
	}
	old := z
	old.Records = slices.Clone(z.Records)
	if err := f(&z); err != nil {
		return err
	}
	if in, err := p.signedIn(ctx, u, z.Name); err != nil || len(in) > 0 && (z.DNSSEC != old.DNSSEC || mailMoves(z.Name, in, old.Records, z.Records)) {
		return errors.Join(err, errMailKey)
	}
	if len(z.Records) > dns.MostRecords {
		return core.Conflict(core.T("A domain can have at most 2000 records.", "Bir alan adının en fazla 2000 kaydı olabilir."))
	}
	if _, err := dns.File(z.wire(), nil); err != nil {
		return err
	}
	// A domain from before these rules may break one of them. It has to stay possible to change something else in it.
	if err := dns.Fits(z.Name, z.Records); err != nil && dns.Fits(z.Name, old.Records) == nil {
		return err
	}
	keep := func(ctx context.Context, z *Zone) error {
		raw, err := json.Marshal(z.Records)
		if err != nil {
			return err
		}
		soa := []byte{}
		if z.SOA != nil && *z.SOA != (core.SOA{}) {
			if soa, err = json.Marshal(z.SOA); err != nil {
				return err
			}
		}
		_, err = p.DB.ExecContext(ctx, `UPDATE zones SET records = ?, dnssec = ?, next = ?, soa = ? WHERE id = ?`, string(raw), z.DNSSEC, z.next, string(soa), id)
		return err
	}
	if err := keep(ctx, &z); err != nil {
		return err
	}
	if err := p.pushDNS(ctx, z.Server); err != nil {
		return errors.Join(err, keep(context.WithoutCancel(ctx), &old))
	}
	p.Audit(ctx, u, action, z.Name)
	return nil
}

func isSPF(r core.Record) bool {
	return r.Type == "TXT" && strings.HasPrefix(strings.ToLower(r.Value), "v=spf1")
}

func (p *Panel) SaveRecord(ctx context.Context, u *User, zone int64, r core.Record) error {
	return p.changeZone(ctx, u, zone, "dns.record", func(z *Zone) (err error) {
		if r, err = dns.Clean(z.Name, r); err != nil {
			return err
		}
		for _, o := range z.Records {
			if o.ID == r.ID {
				continue
			}
			if dns.Same(o, r) {
				return core.Bad("value", core.T("This record is there already.", "Bu kayıt zaten var."))
			}
			if o.Name == r.Name && isSPF(o) && isSPF(r) {
				return core.Bad("value", core.T("A name can have only one SPF record, or mail is refused. Change the one that is there.", "Bir adın yalnızca bir SPF kaydı olabilir, yoksa postalar reddedilir. Var olanı değiştirin."))
			}
		}
		if r.ID == 0 {
			z.add(r)
			return nil
		}
		i := slices.IndexFunc(z.Records, func(o core.Record) bool { return o.ID == r.ID })
		if i < 0 {
			return core.ErrNotFound
		}
		z.Records[i] = r
		return nil
	})
}

func (p *Panel) RemoveRecord(ctx context.Context, u *User, zone, id int64) error {
	return p.changeZone(ctx, u, zone, "dns.record_remove", func(z *Zone) error {
		n := len(z.Records)
		if z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool { return o.ID == id }); len(z.Records) == n {
			return core.ErrNotFound
		}
		return nil
	})
}

func (p *Panel) SetDNSSEC(ctx context.Context, u *User, zone int64, on bool) error {
	return p.changeZone(ctx, u, zone, "dns.dnssec", func(z *Zone) error { z.DNSSEC = on; return nil })
}

// SetSOA changes the numbers at the head of a zone.
func (p *Panel) SetSOA(ctx context.Context, u *User, zone int64, soa core.SOA) error {
	soa.Mail = strings.ToLower(strings.TrimSpace(soa.Mail))
	return p.changeZone(ctx, u, zone, "dns.soa", func(z *Zone) error { z.SOA = &soa; return nil })
}

// DS is what the seller of the domain needs once DNSSEC is on.
func (p *Panel) DS(ctx context.Context, z Zone) (out []string, err error) {
	if !z.DNSSEC {
		return nil, nil
	}
	c, err := p.Engine(ctx, z.Server)
	if err != nil {
		return nil, err
	}
	return out, c.Call(ctx, "dns.ds", engine.Named{Name: z.Name}, &out, nil)
}

func (p *Panel) RemoveZone(ctx context.Context, u *User, id int64, confirm string) error {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return err
	}
	if confirm != z.Name {
		return core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", z.Name))
	}
	if in, err := p.signedIn(ctx, u, z.Name); err != nil || len(in) > 0 || u.only("") != "" {
		return errors.Join(err, errMailKey)
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM zones WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "dns.remove", z.Name)
	return p.pushDNS(ctx, z.Server)
}

// pushDNS tells a server all its zones. The second name servers hear of new and deleted ones a moment later; when one of
// them is away, that is no reason to refuse the change.
func (p *Panel) pushDNS(ctx context.Context, server int64) error {
	if err := p.sendDNS(ctx, server); err != nil {
		return err
	}
	for _, old := range p.oldServers(ctx, server) { // the domain may still be looked after from there
		if err := p.sendDNS(ctx, old); err != nil {
			slog.Warn("the old server of a moved account was not told", "server", old, "err", err)
		}
	}
	return nil
}

func (p *Panel) sendDNS(ctx context.Context, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	defer p.lock(-3000 - server)() // an older list may not come after a newer one
	all, err := store.Query(ctx, p.DB, scanZone, zoneCols+`server = ?1 OR `+movedFrom+` ORDER BY name`, server)
	if err != nil {
		return err
	}
	key := "dns:" + strconv.FormatInt(server, 10)
	was := p.Setting(ctx, key)
	if len(all) == 0 && was == "" {
		return nil
	}
	in := engine.Zones{Zones: []core.Zone{}}
	names := ""
	for _, z := range all {
		in.Zones = append(in.Zones, z.wire())
		names += z.Name + " "
	}
	for _, s := range p.seconds(ctx) {
		if s.Server != server {
			in.Seconds = append(in.Seconds, s.peer())
		}
	}
	if err := c.Call(ctx, "dns.apply", in, nil, nil); err != nil {
		return err
	}
	now := hash(names)
	if was != now {
		p.later(func(ctx context.Context) { p.pushSeconds(ctx) })
	}
	return p.SetSetting(ctx, key, now)
}

// Import

// ZonePlan is what would happen with the records of a file, before it happens.
type ZonePlan struct {
	Text  string        `json:"text"` // the records to take, for the second step
	New   []core.Record `json:"new"`
	Gone  []core.Record `json:"gone"` // of the same name and kind, or in the way
	Same  int           `json:"same"` // here already
	Left  []dns.Left    `json:"left"` // what is not taken, and why
	More  int           `json:"more,omitempty"`
	Whole bool          `json:"whole"` // false when only the usual names could be asked for
	From  string        `json:"from,omitempty"`
}

// ZoneOptions are the choices somebody has.
type ZoneOptions struct {
	Keep  bool `json:"keep"`  // the domain itself and www go on leading where they lead now
	Clear bool `json:"clear"` // everything the file does not have goes away
}

// PlanImport reads a zone file and compares it with what is there. Nothing changes.
func (p *Panel) PlanImport(ctx context.Context, u *User, id int64, text string, o ZoneOptions) (*ZonePlan, error) {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return nil, err
	}
	return planImport(&z, text, o)
}

func planImport(z *Zone, text string, o ZoneOptions) (*ZonePlan, error) {
	if strings.TrimSpace(text) == "" {
		return nil, core.Bad("text", core.T("Paste the file first.", "Önce dosyayı yapıştırın."))
	}
	f, err := dns.Read(text, z.Name)
	if err != nil {
		return nil, err
	}
	out := &ZonePlan{New: []core.Record{}, Gone: []core.Record{}, Left: f.Left, More: f.More, Whole: true}
	var b strings.Builder
	name := func(r core.Record) string { return r.Name + " " + r.Type }
	sets, names, alone := map[string]bool{}, map[string]bool{}, map[string]bool{}
	address := func(r core.Record) bool { return slices.Contains([]string{"A", "AAAA", "CNAME", "ALIAS"}, r.Type) }
	stays := func(r core.Record) bool { return o.Keep && (r.Name == "@" || r.Name == "www") && address(r) }
	var take []core.Record
	for _, r := range f.Records {
		if stays(r) && slices.ContainsFunc(z.Records, stays) {
			out.Left = append(out.Left, dns.Left{Text: strings.TrimSpace(r.Name + " " + r.Type + " " + r.Value), Why: core.T("You chose to keep the address that is here.", "Buradaki adresi korumayı seçtiniz.")})
			continue
		}
		take = append(take, r)
		sets[name(r)], names[r.Name] = true, true
		if r.Type == "CNAME" {
			alone[r.Name] = true
		}
		line, err := dns.Line(r)
		if err != nil {
			return nil, err
		}
		b.WriteString(line + "\n")
	}
	out.Text = b.String()
	for _, r := range z.Records {
		switch {
		case slices.ContainsFunc(take, func(n core.Record) bool { return dns.Same(n, r) && (n.TTL == r.TTL || n.TTL == 3600 && r.TTL == 0) }):
			out.Same++
		case r.Name == "@" && r.Type == "NS": // who answers for the domain is not up to a file from somewhere else
		case stays(r):
		case sets[name(r)], alone[r.Name], names[r.Name] && r.Type == "CNAME", o.Clear,
			r.Type == "ALIAS" && (sets[r.Name+" A"] || sets[r.Name+" AAAA"]), (r.Type == "A" || r.Type == "AAAA") && sets[r.Name+" ALIAS"]:
			out.Gone = append(out.Gone, r)
		}
	}
	for _, n := range take {
		if !slices.ContainsFunc(z.Records, func(r core.Record) bool {
			return dns.Same(n, r) && (n.TTL == r.TTL || n.TTL == 3600 && r.TTL == 0)
		}) {
			out.New = append(out.New, n)
		}
	}
	return out, nil
}

// TakeImport does what PlanImport showed. It looks again, because something may have changed in between.
func (p *Panel) TakeImport(ctx context.Context, u *User, id int64, text string, o ZoneOptions) (done *ZonePlan, err error) {
	return done, p.changeZone(ctx, u, id, "dns.import", func(z *Zone) error {
		if done, err = planImport(z, text, o); err != nil {
			return err
		}
		if len(done.New)+len(done.Gone) == 0 {
			return core.Conflict(core.T("There is nothing to take: these records are here already.", "Alınacak bir şey yok: bu kayıtlar zaten burada."))
		}
		z.Records = slices.DeleteFunc(z.Records, func(r core.Record) bool {
			return slices.ContainsFunc(done.Gone, func(g core.Record) bool { return g.ID == r.ID })
		})
		for _, r := range done.New {
			z.add(r)
		}
		return nil
	})
}

var ruleNames = auth.Rule{Name: "dns-ask", Free: 10, First: 5 * time.Second, Max: 5 * time.Minute, Forget: 10 * time.Minute}

// asker asks other name servers. Only an administrator may ask one in the network of the server.
func (p *Panel) asker(u *User) *dns.Asker {
	a := dns.Asker{}
	if p.Names != nil {
		a = *p.Names
	}
	if u.Role != Admin {
		a.May = core.Public
	}
	return &a
}

// AskOthers gets the records from where the domain is now, or from a name server somebody names.
func (p *Panel) AskOthers(ctx context.Context, u *User, id int64, server string) (text string, whole bool, err error) {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return "", false, err
	}
	if server = strings.TrimSpace(server); server != "" {
		if a, err := netip.ParseAddr(server); err == nil && a.Zone() == "" {
			server = a.String()
		} else if server, err = core.Domain("server", server); err != nil {
			return "", false, err
		}
	}
	if wait := p.limit.Take(ruleNames, itoa(u.ID)); wait > 0 {
		return "", false, tooMany(wait)
	}
	a := p.asker(u)
	where, err := a.Servers(ctx, z.Name, server)
	if err != nil {
		return "", false, err
	}
	if server == "" { // our own answer would only be what is here
		if own, _ := p.reachable(ctx, z.Server); len(where) > 0 && !slices.ContainsFunc(where, func(x netip.Addr) bool { return !slices.Contains(own, x.String()) }) {
			return "", false, core.Conflict(core.T("This server answers for the domain already, so there is nothing to take over. To ask another one, enter its address.", "Bu alan adı için zaten bu sunucu yanıt veriyor, yani alınacak bir şey yok. Başkasına sormak için adresini yazın."))
		}
	}
	var more []string
	for _, r := range z.Records {
		if r.Name != "@" && !slices.Contains(more, r.Name) {
			more = append(more, r.Name)
		}
	}
	names, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT name FROM names WHERE name LIKE '%.' || ?`, z.Name)
	if err != nil {
		return "", false, err
	}
	for _, n := range names {
		more = append(more, strings.TrimSuffix(n, "."+z.Name))
	}
	return a.Ask(ctx, z.Name, server, more)
}

// Export writes the zone as a file that other name servers and panels read.
func (p *Panel) Export(ctx context.Context, u *User, id int64) (name, text string, err error) {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return "", "", err
	}
	text, err = dns.File(z.wire(), nil)
	return z.Name + ".zone", strings.Replace(text, dns.Serial, strconv.FormatInt(p.now(), 10)+" ; serial", 1), err
}
