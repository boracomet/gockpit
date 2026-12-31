package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// E-mail

type MailDomain struct {
	ID     int64       `json:"id"`
	User   int64       `json:"user"`
	Owner  string      `json:"owner"`
	Server int64       `json:"server"`
	Name   string      `json:"name"`
	Boxes  []Mailbox   `json:"boxes"`
	Alias  []MailAlias `json:"aliases"`
}

type Mailbox struct {
	ID      int64  `json:"id"`
	Address string `json:"address"`
	Quota   int    `json:"quota"` // MB
	Used    int64  `json:"used"`  // bytes
	Off     bool   `json:"off"`
	Reply   string `json:"reply"`
	Subject string `json:"subject"`
	hash    string
	domain  int64
}

type MailAlias struct {
	ID     int64    `json:"id"`
	From   string   `json:"from"`
	To     []string `json:"to"`
	domain int64
}

func scanBox(scan func(...any) error) (b Mailbox, err error) {
	return b, scan(&b.ID, &b.domain, &b.Address, &b.hash, &b.Quota, &b.Off, &b.Reply, &b.Subject)
}

func scanAlias(scan func(...any) error) (a MailAlias, err error) {
	var to string
	err = scan(&a.ID, &a.domain, &a.From, &to)
	a.To = strings.Fields(to)
	return a, err
}

const (
	boxCols   = `SELECT id, domain, address, hash, quota, off, reply, subject FROM mailboxes WHERE `
	aliasCols = `SELECT id, domain, address, goes FROM mail_aliases WHERE `
)

func (p *Panel) MailDomains(ctx context.Context, u *User) ([]MailDomain, error) {
	where, args := p.below(u, "user")
	return p.mailDomains(ctx, where+u.onlyNames("name"), args...)
}

func (p *Panel) mailDomains(ctx context.Context, where string, args ...any) ([]MailDomain, error) {
	all, err := store.Query(ctx, p.DB, func(scan func(...any) error) (d MailDomain, err error) {
		return d, scan(&d.ID, &d.User, &d.Owner, &d.Server, &d.Name)
	}, `SELECT id, user, (SELECT email FROM users WHERE id = mail_domains.user), server, name FROM mail_domains WHERE `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	used := map[int64]map[string]int64{}
	for i, d := range all {
		if used[d.Server] == nil {
			m := map[string]int64{}
			if c, err := p.Engine(ctx, d.Server); err == nil {
				_ = c.Call(ctx, "mail.usage", struct{}{}, &m, nil)
			}
			used[d.Server] = m
		}
		if all[i].Boxes, err = store.Query(ctx, p.DB, scanBox, boxCols+`domain = ? ORDER BY address`, d.ID); err != nil {
			return nil, err
		}
		for k, b := range all[i].Boxes {
			all[i].Boxes[k].Used = used[d.Server][b.Address]
		}
		if all[i].Alias, err = store.Query(ctx, p.DB, scanAlias, aliasCols+`domain = ? ORDER BY address`, d.ID); err != nil {
			return nil, err
		}
	}
	return all, nil
}

func (p *Panel) MailDomain(ctx context.Context, u *User, id int64) (MailDomain, error) {
	all, err := p.mailDomains(ctx, "id = ?"+u.onlyNames("name"), id)
	if err != nil {
		return MailDomain{}, err
	}
	if len(all) == 0 {
		return MailDomain{}, core.ErrNotFound
	}
	if _, err = p.Person(ctx, u, all[0].User); err != nil {
		return MailDomain{}, err
	}
	return all[0], nil
}

func (p *Panel) AddMailDomain(ctx context.Context, u *User, user int64, name string) (int64, error) {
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
	if err := p.opens(ctx, u, "@"+name); err != nil {
		return 0, err
	}
	if err := p.room(ctx, &t, "mailboxes"); err != nil {
		return 0, err
	}
	if err := p.claim(ctx, p.DB, &t, -1, []string{"mail-check." + name}); err != nil {
		return 0, err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO mail_domains (user, server, name) VALUES (?,?,?)`, t.ID, t.Server, name)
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
	// Nothing of an earlier owner may be left, even when the server was away at that time.
	err = p.clearMail(ctx, t.Server, nil, []string{name})
	if err == nil {
		err = p.pushMail(ctx, t.Server)
	}
	if err != nil {
		_, _ = p.DB.ExecContext(ctx, `DELETE FROM mail_domains WHERE id = ?`, id)
		return 0, err
	}
	p.Audit(ctx, u, "mail.domain_add", name)
	if _, err := p.zoneByName(ctx, name); err == nil {
		return id, p.MailToZone(ctx, u, id)
	}
	return id, nil
}

// changeMail does something with a domain and tells the server. What the server refuses is taken back.
func (p *Panel) changeMail(ctx context.Context, u *User, domain int64, action, detail string, f func(tx *sql.Tx, d MailDomain) error) error {
	d, err := p.MailDomain(ctx, u, domain)
	if err != nil {
		return err
	}
	defer p.lock(-d.Server)()
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if err := f(tx, d); err != nil {
			return err
		}
		return p.sendMail(ctx, tx, d.Server)
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return core.Bad("name", core.T("This address is already there.", "Bu adres zaten var."))
		}
		return err
	}
	p.Audit(ctx, u, action, detail)
	return nil
}

func (p *Panel) RemoveMailDomain(ctx context.Context, u *User, id int64, confirm string) error {
	var gone MailDomain
	err := p.changeMail(ctx, u, id, "mail.domain_remove", confirm, func(tx *sql.Tx, d MailDomain) error {
		if confirm != d.Name {
			return core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", d.Name))
		}
		if err := p.opens(ctx, u, "@"+d.Name); err != nil {
			return err
		}
		gone = d
		_, err := tx.ExecContext(ctx, `DELETE FROM mail_domains WHERE id = ?`, id)
		return err
	})
	if err != nil {
		return err
	}
	return p.clearMail(ctx, gone.Server, nil, []string{gone.Name})
}

// clearMail deletes the letters of addresses and domains that are gone.
func (p *Panel) clearMail(ctx context.Context, server int64, boxes, domains []string) error {
	if len(boxes)+len(domains) == 0 {
		return nil
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	return c.Call(ctx, "mail.clear", map[string][]string{"boxes": boxes, "domains": domains}, nil, nil)
}

type SaveBox struct {
	ID       int64  `json:"id" form:"id"`
	Name     string `json:"name" form:"name"`
	Password string `json:"password" form:"password"`
	Quota    int    `json:"quota" form:"quota"`
	Off      bool   `json:"off" form:"off"`
	Subject  string `json:"subject" form:"subject"`
	Reply    string `json:"reply" form:"reply"`
}

func (p *Panel) SaveMailbox(ctx context.Context, u *User, domain int64, in SaveBox) error {
	d, err := p.MailDomain(ctx, u, domain)
	if err != nil {
		return err
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	address := in.Name + "@" + d.Name
	hash := ""
	for _, b := range d.Boxes {
		if b.ID == in.ID && in.ID != 0 {
			address, hash = b.Address, b.hash
		}
	}
	if in.ID != 0 && hash == "" {
		return core.ErrNotFound
	}
	if err := p.opens(ctx, u, address); err != nil {
		return err
	}
	if in.ID == 0 {
		if err := core.MailLocal(in.Name); err != nil {
			return err
		}
		t, err := p.Person(ctx, u, d.User)
		if err != nil {
			return err
		}
		if err := p.room(ctx, &t, "mailboxes"); err != nil {
			return err
		}
		if !slices.ContainsFunc(d.Boxes, func(b Mailbox) bool { return b.Address == address }) {
			if err := p.clearMail(ctx, d.Server, []string{address}, nil); err != nil {
				return err
			}
		}
	}
	if in.Password != "" || in.ID == 0 {
		if err := p.checkPassword(in.Password, address, ""); err != nil {
			return err
		}
		c, err := p.Engine(ctx, d.Server)
		if err != nil {
			return err
		}
		if err := c.Call(ctx, "sys.hash", map[string]string{"password": in.Password}, &hash, nil); err != nil {
			return err
		}
	}
	if in.Subject, err = core.Line("subject", in.Subject, 200); err != nil {
		return err
	}
	if len(in.Reply) > 5000 {
		return core.Bad("reply", core.T("This text is too long.", "Bu metin çok uzun."))
	}
	if in.Quota <= 0 {
		in.Quota = 1024
	}
	return p.changeMail(ctx, u, domain, "mail.box", address, func(tx *sql.Tx, d MailDomain) error {
		if in.ID == 0 {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM mail_aliases WHERE address = ?`, address).Scan(&n); err != nil || n > 0 {
				return errors.Join(err, core.Bad("name", core.T("This address is already there.", "Bu adres zaten var.")))
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO mailboxes (user, domain, address, hash, quota, off, reply, subject) VALUES (?,?,?,?,?,?,?,?)`, d.User, domain, address, hash, in.Quota, in.Off, in.Reply, in.Subject)
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE mailboxes SET hash = ?, quota = ?, off = ?, reply = ?, subject = ? WHERE id = ? AND domain = ?`, hash, in.Quota, in.Off, in.Reply, in.Subject, in.ID, domain)
		return err
	})
}

func (p *Panel) RemoveMailbox(ctx context.Context, u *User, domain, id int64) error {
	var gone []string
	server := int64(0)
	err := p.changeMail(ctx, u, domain, "mail.box_remove", strconv.FormatInt(id, 10), func(tx *sql.Tx, d MailDomain) error {
		for _, b := range d.Boxes {
			if b.ID == id {
				if err := p.opens(ctx, u, b.Address); err != nil {
					return err
				}
				gone, server = append(gone, b.Address), d.Server
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM mailboxes WHERE id = ? AND domain = ?`, id, domain)
		return err
	})
	if err != nil {
		return err
	}
	return p.clearMail(ctx, server, gone, nil)
}

// AddAlias passes mail on. name "" or "*" catches everything nobody else gets.
func (p *Panel) AddAlias(ctx context.Context, u *User, domain int64, name, to string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "*" {
		name = ""
	}
	if name != "" {
		if err := core.MailLocal(name); err != nil {
			return err
		}
	}
	var goes []string
	for _, a := range strings.FieldsFunc(to, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == ';' }) {
		a, err := core.Email("to", a)
		if err != nil {
			return err
		}
		goes = append(goes, a)
	}
	if len(goes) == 0 || len(goes) > 50 {
		return core.Bad("to", core.T("Write 1 to 50 addresses the mail goes to.", "Postanın gideceği 1-50 adres yazın."))
	}
	return p.changeMail(ctx, u, domain, "mail.alias", name, func(tx *sql.Tx, d MailDomain) error {
		if err := p.opens(ctx, u, name+"@"+d.Name); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO mail_aliases (user, domain, address, goes) VALUES (?,?,?,?)`, d.User, domain, name+"@"+d.Name, strings.Join(goes, " "))
		return err
	})
}

func (p *Panel) RemoveAlias(ctx context.Context, u *User, domain, id int64) error {
	return p.changeMail(ctx, u, domain, "mail.alias_remove", strconv.FormatInt(id, 10), func(tx *sql.Tx, d MailDomain) error {
		for _, a := range d.Alias {
			if a.ID == id {
				if err := p.opens(ctx, u, a.From); err != nil {
					return err
				}
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM mail_aliases WHERE id = ? AND domain = ?`, id, domain)
		return err
	})
}

// MailQueue lists the letters a server could not deliver yet.
func (p *Panel) MailQueue(ctx context.Context, server int64) (q struct {
	List []engine.Waiting `json:"list"`
	All  int              `json:"all"`
}, err error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return q, err
	}
	return q, c.Call(ctx, "mail.queue", struct{}{}, &q, nil)
}

// MailQueueDo sends or removes one waiting letter, or with id "" all of them.
func (p *Panel) MailQueueDo(ctx context.Context, u *User, server int64, what, id string) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "mail.queue_do", map[string]string{"what": what, "id": id}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "mail.queue_"+what, id)
	return nil
}

// Hostname is the name of a server that mail programs see and that certificates carry.
func (p *Panel) Hostname(ctx context.Context, server int64) string {
	if h := p.Setting(ctx, "hostname:"+strconv.FormatInt(server, 10)); h != "" {
		return h
	}
	var i engine.Info
	if c, err := p.Engine(ctx, server); err == nil {
		_ = c.Call(ctx, "sys.info", struct{}{}, &i, nil)
	}
	return i.Hostname
}

func (p *Panel) pushMail(ctx context.Context, server int64) error {
	key, n := "mail:"+strconv.FormatInt(server, 10), 0
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM mail_domains WHERE server = ?`, server).Scan(&n); err != nil {
		return err
	}
	if n == 0 && p.Setting(ctx, key) == "" {
		return nil // nobody ever used mail here
	}
	if err := p.sendMail(ctx, p.DB, server); err != nil {
		return err
	}
	return p.SetSetting(ctx, key, "1")
}

// sendMail tells a server which domains, mailboxes and forwards it has, as db sees them.
func (p *Panel) sendMail(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	st := core.MailState{Hostname: p.Hostname(ctx, server), Domains: []core.MailDomain{}, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}}
	type line struct {
		id     int64
		name   string
		paused bool
	}
	all, err := store.Query(ctx, db, func(scan func(...any) error) (l line, err error) { return l, scan(&l.id, &l.name, &l.paused) },
		`SELECT d.id, d.name, u.suspended FROM mail_domains d JOIN users u ON u.id = d.user WHERE d.server = ? ORDER BY d.name`, server)
	if err != nil {
		return err
	}
	for _, d := range all {
		st.Domains = append(st.Domains, core.MailDomain{Name: d.name})
		boxes, err := store.Query(ctx, db, scanBox, boxCols+`domain = ?`, d.id)
		if err != nil {
			return err
		}
		for _, b := range boxes {
			st.Boxes = append(st.Boxes, core.Mailbox{Address: b.Address, Hash: b.hash, Quota: b.Quota, Off: b.Off || d.paused, Reply: b.Reply, Subject: b.Subject})
		}
		aliases, err := store.Query(ctx, db, scanAlias, aliasCols+`domain = ?`, d.id)
		if err != nil {
			return err
		}
		for _, a := range aliases {
			st.Aliases = append(st.Aliases, core.MailAlias{From: a.From, To: a.To})
		}
	}
	return c.Call(ctx, "mail.apply", st, nil, nil)
}

// MailRecords are the DNS records a domain needs so that its mail arrives and is trusted.
func (p *Panel) MailRecords(ctx context.Context, d MailDomain) ([]core.Record, error) {
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return nil, err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return nil, err
	}
	keys := map[string]string{}
	if err := c.Call(ctx, "mail.dkim", struct{}{}, &keys, nil); err != nil {
		return nil, err
	}
	host := p.Hostname(ctx, d.Server)
	spf := "v=spf1 mx"
	for _, ip := range i.IPs {
		if strings.Contains(ip, ":") {
			spf += " ip6:" + ip
		} else {
			spf += " ip4:" + ip
		}
	}
	out := []core.Record{{Name: "@", Type: "MX", Value: host, Prio: 10}, {Name: "@", Type: "TXT", Value: spf + " ~all"}, {Name: "_dmarc", Type: "TXT", Value: "v=DMARC1; p=quarantine"}}
	if k := keys[d.Name]; k != "" {
		out = append(out, core.Record{Name: "panel._domainkey", Type: "TXT", Value: k})
	}
	return out, nil
}

// MailToZone writes these records into the zone of the domain when this panel looks after its DNS.
func (p *Panel) MailToZone(ctx context.Context, u *User, id int64) error {
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return err
	}
	z, err := p.zoneByName(ctx, d.Name)
	if err != nil {
		return core.Conflict(core.T("The DNS of this domain is not on this panel. Copy the records to the place where it is.", "Bu alan adının DNS'i bu panelde değil. Kayıtları DNS'in olduğu yere kopyalayın."))
	}
	recs, err := p.MailRecords(ctx, d)
	if err != nil {
		return err
	}
	return p.changeZone(ctx, u, z.ID, "dns.mail", func(z *Zone) error {
		for _, r := range recs {
			z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool {
				return o.Name == r.Name && o.Type == r.Type && (r.Type != "TXT" || strings.HasPrefix(o.Value, r.Value[:6]))
			})
			z.add(r)
		}
		return nil
	})
}

// DNS

type Zone struct {
	ID      int64         `json:"id"`
	User    int64         `json:"user"`
	Owner   string        `json:"owner"`
	Server  int64         `json:"server"`
	Name    string        `json:"name"`
	DNSSEC  bool          `json:"dnssec"`
	Records []core.Record `json:"records"`
	next    int64
}

func (z *Zone) add(r core.Record) {
	r.ID = z.next
	z.next++
	z.Records = append(z.Records, r)
}

func scanZone(scan func(...any) error) (z Zone, err error) {
	var recs string
	if err = scan(&z.ID, &z.User, &z.Owner, &z.Server, &z.Name, &z.DNSSEC, &z.next, &recs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return z, err
	}
	return z, json.Unmarshal([]byte(recs), &z.Records)
}

const zoneCols = `SELECT id, user, (SELECT email FROM users WHERE id = zones.user), server, name, dnssec, next, records FROM zones WHERE `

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
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return 0, err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return 0, err
	}
	z := Zone{Name: name, next: 1, Records: []core.Record{}}
	ns := p.NameServers(ctx)
	if len(ns) == 0 {
		ns = []string{"ns1." + name, "ns2." + name}
	}
	for _, n := range ns {
		z.add(core.Record{Name: "@", Type: "NS", Value: n})
	}
	for _, ip := range i.IPs {
		kind := "A"
		if strings.Contains(ip, ":") {
			kind = "AAAA"
		}
		for _, n := range append([]string{"@", "www", "mail"}, glue(ns, name)...) {
			z.add(core.Record{Name: n, Type: kind, Value: ip})
		}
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

// glue are the names of name servers that lie in the zone itself and so need an address there.
func glue(ns []string, zone string) (out []string) {
	for _, n := range ns {
		if short, ok := strings.CutSuffix(n, "."+zone); ok {
			out = append(out, short)
		}
	}
	return out
}

func (p *Panel) changeZone(ctx context.Context, u *User, id int64, action string, f func(z *Zone) error) error {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return err
	}
	defer p.lock(-1000 - z.Server)()
	old, err := json.Marshal(z.Records)
	if err != nil {
		return err
	}
	was, wasNext, before := z.DNSSEC, z.next, slices.Clone(z.Records)
	if err := f(&z); err != nil {
		return err
	}
	if in, err := p.signedIn(ctx, u, z.Name); err != nil || len(in) > 0 && (z.DNSSEC != was || mailMoves(z.Name, in, before, z.Records)) {
		return errors.Join(err, errMailKey)
	}
	if len(z.Records) > 2000 {
		return core.Conflict(core.T("A domain can have at most 2000 records.", "Bir alan adının en fazla 2000 kaydı olabilir."))
	}
	if _, err := engine.ZoneFile(core.Zone{Name: z.Name, Records: z.Records}); err != nil {
		return err
	}
	raw, err := json.Marshal(z.Records)
	if err != nil {
		return err
	}
	keep := func(records string, dnssec bool, next int64) error {
		_, err := p.DB.ExecContext(ctx, `UPDATE zones SET records = ?, dnssec = ?, next = ? WHERE id = ?`, records, dnssec, next, id)
		return err
	}
	if err := keep(string(raw), z.DNSSEC, z.next); err != nil {
		return err
	}
	if err := p.pushDNS(ctx, z.Server); err != nil {
		return errors.Join(err, keep(string(old), was, wasNext))
	}
	p.Audit(ctx, u, action, z.Name)
	return nil
}

func (p *Panel) SaveRecord(ctx context.Context, u *User, zone int64, r core.Record) error {
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	r.Value = strings.TrimSpace(r.Value)
	return p.changeZone(ctx, u, zone, "dns.record", func(z *Zone) error {
		r.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Name), "."))
		if r.Name == z.Name || r.Name == "" {
			r.Name = "@"
		}
		r.Name = strings.TrimSuffix(r.Name, "."+z.Name)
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
		z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool { return o.ID == id })
		return nil
	})
}

func (p *Panel) SetDNSSEC(ctx context.Context, u *User, zone int64, on bool) error {
	return p.changeZone(ctx, u, zone, "dns.dnssec", func(z *Zone) error { z.DNSSEC = on; return nil })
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

func (p *Panel) pushDNS(ctx context.Context, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	all, err := store.Query(ctx, p.DB, scanZone, zoneCols+`server = ? ORDER BY name`, server)
	if err != nil {
		return err
	}
	key := "dns:" + strconv.FormatInt(server, 10)
	if len(all) == 0 && p.Setting(ctx, key) == "" {
		return nil
	}
	zones := []core.Zone{}
	for _, z := range all {
		zones = append(zones, core.Zone{Name: z.Name, DNSSEC: z.DNSSEC, Records: z.Records})
	}
	if err := c.Call(ctx, "dns.apply", map[string]any{"zones": zones}, nil, nil); err != nil {
		return err
	}
	return p.SetSetting(ctx, key, "1")
}

// FTP

type FTP struct {
	ID    int64  `json:"id"`
	User  int64  `json:"user"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Owner string `json:"owner"`
}

func (p *Panel) FTPs(ctx context.Context, u *User) ([]FTP, error) {
	where, args := p.below(u, "f.user")
	return store.Query(ctx, p.DB, func(scan func(...any) error) (f FTP, err error) {
		return f, scan(&f.ID, &f.User, &f.Name, &f.Path, &f.Owner)
	}, `SELECT f.id, f.user, f.name, f.path, u.email FROM ftp f JOIN users u ON u.id = f.user WHERE `+where+` ORDER BY f.name`, args...)
}

func (p *Panel) AddFTP(ctx context.Context, u *User, user int64, name, password, path string) (string, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return "", err
	}
	if !t.ready {
		return "", core.Conflict(core.T("Add a site first.", "Önce bir site ekleyin."))
	}
	if err := p.room(ctx, &t, "ftp"); err != nil {
		return "", err
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if err := core.MailLocal(name); err != nil {
		return "", err
	}
	name = t.Account + "-" + strings.TrimPrefix(name, t.Account+"-")
	if path, err = core.PlainPath("path", path); err != nil {
		return "", err
	}
	if path == "." {
		path = "sites"
	}
	if err := p.checkPassword(password, t.Email, name); err != nil {
		return "", err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return "", err
	}
	hash := ""
	if err := c.Call(ctx, "sys.hash", map[string]string{"password": password}, &hash, nil); err != nil {
		return "", err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO ftp (user, name, hash, path) VALUES (?,?,?,?)`, t.ID, name, hash, path)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return "", core.Bad("name", core.T("This name is already taken.", "Bu ad zaten kullanılıyor."))
		}
		return "", err
	}
	if err := p.pushFTP(ctx, t.Server); err != nil {
		id, _ := res.LastInsertId()
		_, _ = p.DB.ExecContext(ctx, `DELETE FROM ftp WHERE id = ?`, id)
		return "", err
	}
	p.Audit(ctx, u, "ftp.add", name)
	return name, nil
}

func (p *Panel) RemoveFTP(ctx context.Context, u *User, id int64) error {
	var user int64
	if err := p.DB.QueryRowContext(ctx, `SELECT user FROM ftp WHERE id = ?`, id).Scan(&user); err != nil {
		return core.ErrNotFound
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM ftp WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "ftp.remove", "")
	return p.pushFTP(ctx, t.Server)
}

func (p *Panel) pushFTP(ctx context.Context, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	shut := []string{} // those whose package has no FTP
	owners, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE server = ? AND id IN (SELECT user FROM ftp)`, server)
	if err != nil {
		return err
	}
	for _, u := range owners {
		if slices.Contains(u.Off, PartFTP) {
			shut = append(shut, u.Account)
		}
	}
	users, err := store.Query(ctx, p.DB, func(scan func(...any) error) (f core.FTPUser, err error) {
		return f, scan(&f.Name, &f.Hash, &f.Account, &f.Path)
	}, `SELECT f.name, f.hash, u.account, f.path FROM ftp f JOIN users u ON u.id = f.user WHERE u.server = ? AND u.suspended = 0`, server)
	if err != nil {
		return err
	}
	users = slices.DeleteFunc(users, func(f core.FTPUser) bool { return slices.Contains(shut, f.Account) })
	key := "ftp:" + strconv.FormatInt(server, 10)
	if len(users) == 0 && p.Setting(ctx, key) == "" {
		return nil
	}
	if err := c.Call(ctx, "ftp.apply", map[string]any{"users": users}, nil, nil); err != nil {
		return err
	}
	return p.SetSetting(ctx, key, "1")
}
