package panel

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// MailServer are the settings of the mail of a whole server, kept as one text.
type MailServer struct {
	core.MailSwitches
	Limits core.MailLimits `json:"limits"`
	Out    core.MailOut    `json:"out,omitzero"`
}

func mailServerKey(server int64) string { return "mail.server:" + strconv.FormatInt(server, 10) }

// MailServer returns them for people: without the password for the other server.
func (p *Panel) MailServer(ctx context.Context, server int64) MailServer {
	s := p.mailServer(ctx, server)
	s.Out.Password = ""
	return s
}

func (p *Panel) mailServer(ctx context.Context, server int64) (s MailServer) {
	_ = json.Unmarshal([]byte(p.Setting(ctx, mailServerKey(server))), &s)
	return s
}

// ChangeMailServer changes them and tells the server. What it refuses is taken back.
func (p *Panel) ChangeMailServer(ctx context.Context, u *User, server int64, action, detail string, f func(s *MailServer) error) error {
	defer p.lock(-server)()
	was, s := p.Setting(ctx, mailServerKey(server)), p.mailServer(ctx, server)
	if err := f(&s); err != nil {
		return err
	}
	if err := s.Limits.Check(); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := p.SetSetting(ctx, mailServerKey(server), string(raw)); err != nil {
		return err
	}
	if err := p.sendMail(ctx, p.DB, server); err != nil {
		_ = p.SetSetting(ctx, mailServerKey(server), was)
		return err
	}
	p.Audit(ctx, u, action, detail)
	return nil
}

// SenderLimit gives one sender a limit of its own. 0 takes it away again, -1 is no limit.
func (p *Panel) SenderLimit(ctx context.Context, u *User, server int64, key string, n int) error {
	return p.ChangeMailServer(ctx, u, server, "mail.limit", key, func(s *MailServer) error {
		if n == 0 {
			delete(s.Limits.Own, key)
			return nil
		}
		if s.Limits.Own == nil {
			s.Limits.Own = map[string]int{}
		}
		s.Limits.Own[key] = n
		return nil
	})
}

// forgetSenders takes the limits of addresses and domains away that are gone, so that the next owner does not get them.
func (p *Panel) forgetSenders(ctx context.Context, server int64, boxes, domains []string) error {
	defer p.lock(-server)()
	s := p.mailServer(ctx, server)
	n := len(s.Limits.Own)
	for k := range s.Limits.Own {
		kind, name, _ := strings.Cut(k, ":")
		_, at, _ := strings.Cut(name, "@")
		if kind == "box" && (slices.Contains(boxes, name) || slices.Contains(domains, at)) || (kind == "domain" || kind == "list") && slices.Contains(domains, name) {
			delete(s.Limits.Own, k)
		}
	}
	if len(s.Limits.Own) == n {
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return p.SetSetting(ctx, mailServerKey(server), string(raw))
}

// MailSending lists who sent how much from a server, the ones that are held first.
func (p *Panel) MailSending(ctx context.Context, server int64) (all []engine.Sending, err error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return nil, err
	}
	return all, c.Call(ctx, "mail.sending", struct{}{}, &all, nil)
}

func (p *Panel) MailRelease(ctx context.Context, u *User, server int64, key string) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "mail.release", map[string]string{"key": key}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "mail.release", key)
	return nil
}

// HeldBoxes are the mailboxes of a domain that may not send at the moment.
func (p *Panel) HeldBoxes(ctx context.Context, d *MailDomain) (out []string) {
	all, _ := p.MailSending(ctx, d.Server)
	for _, s := range all {
		if s.Held != 0 && s.Kind == "box" && strings.HasSuffix(s.Name, "@"+d.Name) {
			out = append(out, s.Name)
		}
	}
	return out
}

// Trace asks what happened to letters. Day is the day to look at, without it the last three days are searched.
type Trace struct {
	Who string `json:"who" form:"who"`
	Day string `json:"day" form:"day"`
}

func (p *Panel) MailTrace(ctx context.Context, server int64, t Trace, only []string) (all []engine.Trail, err error) {
	q := engine.TraceQuery{Who: t.Who, Only: only, From: p.Now().Add(-72 * time.Hour).Unix()}
	if t.Day != "" {
		d, err := time.ParseInLocation("2006-01-02", t.Day, time.Local)
		if err != nil {
			return nil, core.Bad("day", core.T("Write the day like 2026-12-31.", "Günü 2026-12-31 gibi yazın."))
		}
		q.From, q.Until = d.Unix(), d.AddDate(0, 0, 1).Unix()
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return nil, err
	}
	return all, c.Call(ctx, "mail.trace", q, &all, nil)
}

// watchMail tells about senders that were stopped.
func (p *Panel) watchMail(ctx context.Context, s Server) {
	all, err := p.MailSending(ctx, s.ID)
	if err != nil {
		return
	}
	for _, x := range all {
		if x.Held == 0 {
			continue
		}
		owner := int64(0)
		switch _, name, _ := strings.Cut(x.Key, ":"); x.Kind {
		case "box":
			_ = p.DB.QueryRowContext(ctx, `SELECT user FROM mailboxes WHERE address = ?`, name).Scan(&owner)
		case "site":
			_ = p.DB.QueryRowContext(ctx, `SELECT user FROM sites WHERE id = ?`, name).Scan(&owner)
		case "account":
			_ = p.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE account = ?`, name).Scan(&owner)
		}
		what := core.T("Its program may have been broken into, or a form on it is used by strangers. Look at it before the administrator lets it send again.", "Programına sızılmış ya da üzerindeki bir form yabancılarca kullanılıyor olabilir. Yönetici yeniden açmadan önce bir bakın.")
		path := ""
		if x.Kind == "box" {
			what = core.T("Somebody may know its password. Give it a new one, then it can send again.", "Parolasını bilen biri olabilir. Yeni bir parola verin, sonra yeniden gönderebilir.")
			path = "/mail"
		}
		l := Letter{Must: true, Mark: "held:" + itoa(s.ID) + ":" + x.Key + ":" + strconv.FormatInt(x.Held, 10), Subject: core.Tf("%s may not send mail at the moment", "%s şu anda posta gönderemiyor", x.Name), Lines: []core.Text{
			core.T("Very many letters went out from there at once, so the server stopped it.", "Oradan bir anda çok fazla posta çıktı, sunucu da durdurdu."), what,
		}}
		admins := l
		admins.Path, admins.Button = "/servers/"+itoa(s.ID)+"/sending", core.T("See who sends how much", "Kim ne kadar gönderiyor, bak")
		p.tellAdmins(ctx, admins)
		if u, err := p.user(ctx, p.DB, owner); err == nil && u.Role != Admin {
			if path != "" {
				l.Path, l.Button = path, core.T("Open the mailboxes", "Posta kutularını aç")
			}
			p.tell(ctx, &u, l)
		}
	}
}
