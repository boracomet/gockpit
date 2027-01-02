package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
)

const boxLife = 12 * time.Hour // without a visit

// Box is one mailbox in the hands of somebody who may change it: whoever looks after the domain, or its owner, who needs
// no account of the panel.
type Box struct {
	Mailbox
	Domain  MailDomain `json:"-"`
	By      *User      `json:"-"` // nil for the owner
	session string
	ip      string
}

// who is the name for the list of activities. What the owner of a mailbox does stands in the list of the customer.
func (b *Box) who() *User {
	if b.By != nil {
		return b.By
	}
	return &User{ID: b.Domain.User, Email: b.Address, IP: b.ip}
}

func (p *Panel) MailBox(ctx context.Context, u *User, domain, id int64) (*Box, error) {
	d, err := p.MailDomain(ctx, u, domain)
	if err != nil {
		return nil, err
	}
	for _, b := range d.Boxes {
		if b.ID == id {
			return &Box{Mailbox: b, Domain: d, By: u}, nil
		}
	}
	return nil, core.ErrNotFound
}

// ownBox finds a mailbox for its owner. One that is off is not there for them, nor one of a paused customer.
func (p *Panel) ownBox(ctx context.Context, where string, arg any) (*Box, error) {
	var id, domain int64
	err := p.DB.QueryRowContext(ctx, `SELECT m.id, m.domain FROM mailboxes m JOIN mail_domains d ON d.id = m.domain JOIN users u ON u.id = d.user WHERE m.off = 0 AND u.suspended = 0 AND `+where, arg).Scan(&id, &domain)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, core.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	all, err := p.mailDomains(ctx, "id = ?", domain)
	if err != nil {
		return nil, err
	}
	for _, d := range all {
		for _, b := range d.Boxes {
			if b.ID == id {
				return &Box{Mailbox: b, Domain: d}, nil
			}
		}
	}
	return nil, core.ErrNotFound
}

// BoxSignIn lets the owner of a mailbox in, with the password the mailbox has.
func (p *Panel) BoxSignIn(ctx context.Context, address, password, ip string) (string, error) {
	address = strings.ToLower(strings.TrimSpace(address))
	if err := p.boxLimit(address, ip); err != nil {
		return "", err
	}
	b, err := p.ownBox(ctx, "m.address = ?", address)
	if errors.Is(err, core.ErrNotFound) {
		if err := p.hasher.Waste(ctx, password); err != nil {
			return "", err
		}
		p.wrong(ctx, ip)
		return "", errWrong
	}
	if err != nil {
		return "", err
	}
	ok, err := p.boxOpens(ctx, b, password)
	if err != nil {
		return "", err
	}
	if !ok {
		p.wrong(ctx, ip)
		return "", errWrong
	}
	p.limit.Reset(rulePerson, "mailbox "+address)
	p.limit.Reset(ruleNet, auth.Network(ip))
	return p.boxSession(ctx, b, ip)
}

func (p *Panel) boxLimit(address, ip string) error {
	if wait := p.limit.Take(ruleNet, auth.Network(ip)); wait > 0 {
		return tooMany(wait)
	}
	if wait := p.limit.Take(rulePerson, "mailbox "+address); wait > 0 {
		return tooMany(wait)
	}
	return nil
}

func (p *Panel) boxOpens(ctx context.Context, b *Box, password string) (ok bool, err error) {
	c, err := p.Engine(ctx, b.Domain.Server)
	if err != nil {
		return false, err
	}
	return ok, c.Call(ctx, "mail.check", map[string]string{"address": b.Address, "password": password}, &ok, nil)
}

// BoxBack lets somebody in who comes from mail in the browser. The server knows whom the code belongs to.
func (p *Panel) BoxBack(ctx context.Context, server int64, code, ip string) (string, error) {
	if wait := p.limit.Take(ruleNet, auth.Network(ip)); wait > 0 {
		return "", tooMany(wait)
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return "", core.ErrLogin.With(err)
	}
	address := ""
	if err := c.Call(ctx, "mail.back", map[string]string{"code": code}, &address, nil); err != nil {
		return "", err
	}
	b, err := p.ownBox(ctx, "m.address = ?", address)
	if err != nil {
		return "", err
	}
	if b.Domain.Server != server { // a server speaks for its own mailboxes only
		return "", core.ErrLogin
	}
	p.limit.Reset(ruleNet, auth.Network(ip))
	return p.boxSession(ctx, b, ip)
}

func (p *Panel) boxSession(ctx context.Context, b *Box, ip string) (string, error) {
	token := core.Secret(32)
	_, err := p.DB.ExecContext(ctx, `INSERT INTO mail_sessions (hash, box, created, seen, ip) VALUES (?,?,?,?,?)`, auth.HashToken(token), b.ID, p.now(), p.now(), ip)
	return token, err
}

func (p *Panel) BoxBySession(ctx context.Context, token, ip string) (*Box, error) {
	if len(token) < 20 {
		return nil, core.ErrLogin
	}
	hash := auth.HashToken(token)
	var id, seen int64
	err := p.DB.QueryRowContext(ctx, `SELECT box, seen FROM mail_sessions WHERE hash = ?`, hash).Scan(&id, &seen)
	if errors.Is(err, sql.ErrNoRows) || err == nil && p.now()-seen > int64(boxLife.Seconds()) {
		return nil, core.ErrLogin
	}
	if err != nil {
		return nil, err
	}
	b, err := p.ownBox(ctx, "m.id = ?", id)
	if errors.Is(err, core.ErrNotFound) {
		return nil, core.ErrLogin
	}
	if err != nil {
		return nil, err
	}
	b.session, b.ip = hash, ip
	if p.now()-seen > 60 {
		_, _ = p.DB.ExecContext(ctx, `UPDATE mail_sessions SET seen = ?, ip = ? WHERE hash = ?`, p.now(), ip, hash)
	}
	return b, nil
}

func (p *Panel) BoxSignOut(ctx context.Context, b *Box) error {
	_, err := p.DB.ExecContext(ctx, `DELETE FROM mail_sessions WHERE hash = ?`, b.session)
	return err
}

// changeBox changes a mailbox and tells the server. What the server refuses is taken back.
func (p *Panel) changeBox(ctx context.Context, b *Box, action string, f func(tx *sql.Tx) error) error {
	if b.By != nil {
		if err := p.opens(ctx, b.By, b.Domain.User, b.Address); err != nil {
			return err
		}
	}
	if err := p.mailTx(ctx, b.Domain.Server, f); err != nil {
		return err
	}
	p.Audit(ctx, b.who(), action, b.Address)
	return nil
}

// BoxPassword sets a new password. The owner has to know the old one, so an open window is not enough.
func (p *Panel) BoxPassword(ctx context.Context, b *Box, old, next string) error {
	if b.By == nil {
		if err := p.boxLimit(b.Address, b.ip); err != nil {
			return err
		}
		ok, err := p.boxOpens(ctx, b, old)
		if err != nil {
			return err
		}
		if !ok {
			return core.Bad("old", core.T("Your password is not right.", "Parolanız yanlış."))
		}
		p.limit.Reset(rulePerson, "mailbox "+b.Address)
		p.limit.Reset(ruleNet, auth.Network(b.ip))
	}
	if err := p.checkPassword(next, b.Address, ""); err != nil {
		return err
	}
	c, err := p.Engine(ctx, b.Domain.Server)
	if err != nil {
		return err
	}
	hash := ""
	if err := c.Call(ctx, "sys.hash", map[string]string{"password": next}, &hash, nil); err != nil {
		return err
	}
	return p.changeBox(ctx, b, "mail.box_password", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mail_sessions WHERE box = ? AND hash <> ?`, b.ID, b.session); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE mailboxes SET hash = ? WHERE id = ?`, hash, b.ID)
		return err
	})
}

// BoxSize says how much a mailbox holds and whether anybody can use it. That is not for the owner to decide.
func (p *Panel) BoxSize(ctx context.Context, b *Box, quota int, off bool) error {
	if b.By == nil {
		return core.ErrDenied
	}
	if quota <= 0 {
		quota = 1024
	}
	return p.changeBox(ctx, b, "mail.box", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE mailboxes SET quota = ?, off = ? WHERE id = ?`, quota, off, b.ID)
		return err
	})
}

// Away is the automatic answer of a mailbox.
type Away struct {
	On      bool   `json:"on"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
	From    string `json:"from"`
	Until   string `json:"until"`
}

func (p *Panel) BoxAway(ctx context.Context, b *Box, in Away) error {
	subject, err := core.Line("subject", in.Subject, 200)
	if err != nil {
		return err
	}
	in.Text = strings.TrimSpace(in.Text)
	if len(in.Text) > 5000 {
		return core.Bad("text", core.T("This text is too long.", "Bu metin çok uzun."))
	}
	if in.On && in.Text == "" {
		return core.Bad("text", core.T("Write what the answer says.", "Yanıtta ne yazacağını yazın."))
	}
	r := b.BoxRules
	r.From, r.Until, r.Kept = in.From, in.Until, ""
	if !in.On {
		r.Kept, in.Text = in.Text, ""
	}
	return p.changeRules(ctx, b, "mail.away", r, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE mailboxes SET reply = ?, subject = ? WHERE id = ?`, in.Text, subject, b.ID)
		return err
	})
}

func (p *Panel) changeRules(ctx context.Context, b *Box, action string, r BoxRules, f func(tx *sql.Tx) error) error {
	if err := r.Check(); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return p.changeBox(ctx, b, action, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE mailboxes SET settings = ? WHERE id = ?`, string(raw), b.ID); err != nil || f == nil {
			return err
		}
		return f(tx)
	})
}

// OpenBox makes an address that opens the mailbox in the browser, once and only for a minute. host is where the panel
// was reached: mail in the browser answers there as well while the domain itself does not lead here yet.
func (p *Panel) OpenBox(ctx context.Context, b *Box, host string) (string, error) {
	if b.By != nil {
		if err := p.opens(ctx, b.By, b.Domain.User, b.Address); err != nil {
			return "", err
		}
	}
	c, err := p.Engine(ctx, b.Domain.Server)
	if err != nil {
		return "", err
	}
	var t core.MailTicket
	if err := c.Call(ctx, "mail.ticket", map[string]string{"address": b.Address}, &t, nil); err != nil {
		return "", err
	}
	at, err := p.MailPlace(ctx, b.Domain)
	if err != nil {
		return "", err
	}
	web := at.Web
	if web == "" {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !slices.Contains(t.Hosts, host) {
			host = reachable(t.Hosts)
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		web = "https://" + host
	}
	if b.By != nil {
		p.Audit(ctx, b.By, "mail.open", b.Address)
	}
	return web + "/?" + url.Values{"_task": {"login"}, "_ticket": {t.Code}}.Encode(), nil
}

// reachable chooses the name or address of a server that somebody outside has the best chance with.
func reachable(hosts []string) string {
	best, rank := "", 0
	for _, h := range hosts {
		n := 2 // a name
		if a, err := netip.ParseAddr(h); err == nil {
			if n = 3; a.IsPrivate() {
				n = 1
			}
		}
		if n > rank {
			best, rank = h, n
		}
	}
	return best
}

// HasWebmail tells whether a server has mail in the browser.
func (p *Panel) HasWebmail(ctx context.Context, server int64) bool {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return false
	}
	at := map[string]core.MailPlace{}
	return c.Call(ctx, "mail.places", struct{}{}, &at, nil) == nil && slices.ContainsFunc(slices.Collect(maps.Values(at)), func(m core.MailPlace) bool { return len(m.Open) > 0 })
}
