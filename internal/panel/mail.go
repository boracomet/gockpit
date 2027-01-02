package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

type MailDomain struct {
	ID     int64           `json:"id"`
	User   int64           `json:"user"`
	Owner  string          `json:"owner"`
	Server int64           `json:"server"`
	Name   string          `json:"name"`
	Spam   core.SpamRules  `json:"spam"` // for mailboxes that say nothing themselves
	Ways   core.MailWays   `json:"ways"` // without the password
	Lists  []core.MailList `json:"lists"`
	Boxes  []Mailbox       `json:"boxes"`
	Alias  []MailAlias     `json:"aliases"`
	// The certificate for mail.example.com and the other names of its mail
	CertUntil int64      `json:"cert_until,omitempty"`
	CertError *core.Text `json:"cert_error,omitempty"`
	certNames []string
}

type Mailbox struct {
	ID      int64  `json:"id"`
	Address string `json:"address"`
	Quota   int    `json:"quota"` // MB
	Used    int64  `json:"used"`  // bytes
	Off     bool   `json:"off"`
	Reply   string `json:"reply"`
	Subject string `json:"subject"`
	BoxRules
	hash   string
	domain int64
}

// BoxRules are the settings of a mailbox that the database keeps as one text.
type BoxRules struct {
	core.MailRules
	Kept string `json:"kept,omitempty"` // the automatic answer while it is off
}

type MailAlias struct {
	ID     int64    `json:"id"`
	From   string   `json:"from"`
	To     []string `json:"to"`
	domain int64
}

// domainSettings are what the database keeps about a domain as one text.
type domainSettings struct {
	Spam  core.SpamRules  `json:"spam,omitzero"`
	Ways  core.MailWays   `json:"ways,omitzero"` // the password is sealed
	Lists []core.MailList `json:"lists,omitempty"`
}

func scanBox(scan func(...any) error) (b Mailbox, err error) {
	var rules string
	if err = scan(&b.ID, &b.domain, &b.Address, &b.hash, &b.Quota, &b.Off, &b.Reply, &b.Subject, &rules); err == nil {
		err = json.Unmarshal([]byte(rules), &b.BoxRules)
	}
	return b, err
}

func scanAlias(scan func(...any) error) (a MailAlias, err error) {
	var to string
	err = scan(&a.ID, &a.domain, &a.From, &to)
	a.To = strings.Fields(to)
	return a, err
}

const (
	boxCols   = `SELECT id, domain, address, hash, quota, off, reply, subject, settings FROM mailboxes WHERE `
	aliasCols = `SELECT id, domain, address, goes FROM mail_aliases WHERE `
)

func (p *Panel) MailDomains(ctx context.Context, u *User) ([]MailDomain, error) {
	where, args := p.below(u, "user")
	return p.mailDomains(ctx, where+u.onlyNames("name"), args...)
}

func (p *Panel) mailDomains(ctx context.Context, where string, args ...any) ([]MailDomain, error) {
	all, err := store.Query(ctx, p.DB, func(scan func(...any) error) (d MailDomain, err error) {
		var bad, names, settings string
		if err = scan(&d.ID, &d.User, &d.Owner, &d.Server, &d.Name, &d.CertUntil, &bad, &names, &settings); err == nil {
			var s domainSettings
			err = json.Unmarshal([]byte(settings), &s)
			d.Spam, d.Ways, d.Lists = s.Spam, s.Ways, s.Lists
			d.Ways.Out.Password = ""
		}
		d.CertError, d.certNames = decodeText(bad), strings.Fields(names)
		return d, err
	}, `SELECT id, user, (SELECT email FROM users WHERE id = mail_domains.user), server, name, cert_until, cert_error, cert_names, settings FROM mail_domains WHERE `+where+` ORDER BY name`, args...)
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
	if err := p.opens(ctx, u, t.ID, "@"+name); err != nil {
		return 0, err
	}
	if err := p.room(ctx, &t, "mailboxes"); err != nil {
		return 0, err
	}
	if err := p.claim(ctx, p.DB, &t, -1, []string{"mail-check." + name}); err != nil {
		return 0, err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO mail_domains (user, server, name, created) VALUES (?,?,?,?)`, t.ID, t.Server, name, p.now())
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
	if err := p.mailTx(ctx, d.Server, func(tx *sql.Tx) error { return f(tx, d) }); err != nil {
		return err
	}
	p.Audit(ctx, u, action, detail)
	return nil
}

func (p *Panel) mailTx(ctx context.Context, server int64, f func(tx *sql.Tx) error) error {
	defer p.lock(-server)()
	err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if err := f(tx); err != nil {
			return err
		}
		return p.sendMail(ctx, tx, server)
	})
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return core.Bad("name", core.T("This address is already there.", "Bu adres zaten var."))
	}
	return err
}

func (p *Panel) RemoveMailDomain(ctx context.Context, u *User, id int64, confirm string) error {
	var gone MailDomain
	err := p.changeMail(ctx, u, id, "mail.domain_remove", confirm, func(tx *sql.Tx, d MailDomain) error {
		if confirm != d.Name {
			return core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", d.Name))
		}
		if err := p.opens(ctx, u, d.User, "@"+d.Name); err != nil {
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
	defer p.lock(-server)()
	return p.wipeMail(ctx, server, boxes, domains)
}

// wipeMail is clearMail for somebody who holds the lock of the mail of a server already.
func (p *Panel) wipeMail(ctx context.Context, server int64, boxes, domains []string) error {
	if err := p.forgetSenders(ctx, server, boxes, domains); err != nil {
		return err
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
	if err := p.opens(ctx, u, d.User, address); err != nil {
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
				if err := p.opens(ctx, u, d.User, b.Address); err != nil {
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
		if err := p.opens(ctx, u, d.User, name+"@"+d.Name); err != nil {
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
				if err := p.opens(ctx, u, d.User, a.From); err != nil {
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

// movedFrom finds what belongs to accounts that left server ?1 and have a copy there. Names lead to it for a while.
const movedFrom = `user IN (SELECT user FROM moves WHERE source = ?1 AND state = 'moved')`

func (p *Panel) pushMail(ctx context.Context, server int64) error {
	key, n := "mail:"+strconv.FormatInt(server, 10), 0
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM mail_domains WHERE server = ?1 OR `+movedFrom, server).Scan(&n); err != nil {
		return err
	}
	if n == 0 && p.Setting(ctx, key) == "" {
		return nil // nobody ever used mail here
	}
	if err := p.sendMail(ctx, p.DB, server); err != nil {
		return err
	}
	for _, old := range p.oldServers(ctx, server) { // mail still arrives there
		if err := p.sendMail(ctx, p.DB, old); err != nil {
			slog.Warn("the old server of a moved account was not told", "server", old, "err", err)
		}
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
	st := core.MailState{Hostname: p.Hostname(ctx, server), Server: server, Panel: "https://" + p.Home(ctx), Domains: []core.MailDomain{}, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}}
	set := p.mailServer(ctx, server)
	st.Filter, st.Limits = set.MailSwitches, set.Limits
	if st.Out, err = p.openOut(outScope(server, 0), set.Out); err != nil {
		return err
	}
	type line struct {
		id     int64
		name   string
		user   string
		paused bool
		lang   string
		set    domainSettings
		door   string
		behind []string
	}
	all, err := store.Query(ctx, db, func(scan func(...any) error) (l line, err error) {
		var set, state, rest string
		var source, target int64
		if err = scan(&l.id, &l.name, &l.user, &l.paused, &l.lang, &set, &state, &source, &target, &rest); err == nil {
			err = json.Unmarshal([]byte(set), &l.set)
		}
		if err == nil {
			l.door, l.behind, err = doorIn(server, state, source, target, rest)
		}
		return l, err
	}, `SELECT d.id, d.name, u.account, u.suspended, u.locale, d.settings, coalesce(v.state, ''), coalesce(v.source, 0), coalesce(v.target, 0), coalesce(v.rest, '') FROM mail_domains d JOIN users u ON u.id = d.user LEFT JOIN moves v ON v.user = u.id WHERE d.server = ?1 OR d.`+movedFrom+` ORDER BY d.name`, server)
	if err != nil {
		return err
	}
	for _, d := range all {
		if d.set.Ways.Out, err = p.openOut(outScope(server, d.id), d.set.Ways.Out); err != nil {
			return err
		}
		st.Domains = append(st.Domains, core.MailDomain{ID: d.id, Name: d.name, Account: d.user, Spam: d.set.Spam, Ways: d.set.Ways, Lists: d.set.Lists, Lang: d.lang, Door: d.door, Behind: d.behind})
		boxes, err := store.Query(ctx, db, scanBox, boxCols+`domain = ?`, d.id)
		if err != nil {
			return err
		}
		for _, b := range boxes {
			st.Boxes = append(st.Boxes, core.Mailbox{Address: b.Address, Hash: b.hash, Quota: b.Quota, Off: b.Off || d.paused, Reply: b.Reply, Subject: b.Subject, Rules: b.MailRules})
		}
		aliases, err := store.Query(ctx, db, scanAlias, aliasCols+`domain = ?`, d.id)
		if err != nil {
			return err
		}
		for _, a := range aliases {
			st.Aliases = append(st.Aliases, core.MailAlias{From: a.From, To: a.To})
		}
	}
	if err := listClash(st); err != nil {
		return err
	}
	return c.Call(ctx, "mail.apply", st, nil, nil)
}
