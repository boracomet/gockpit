package panel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// Post is the mail server the panel itself sends with. Without a host it is the one on this server.
type Post struct {
	Host     string `json:"host" form:"host"`
	Port     int    `json:"port" form:"port"`
	User     string `json:"user" form:"user"`
	Password string `json:"password,omitempty" form:"password"`
	From     string `json:"from" form:"from"`
}

// Post tells how the panel sends mail. The password stays inside.
func (p *Panel) Post(ctx context.Context) (o Post) {
	if raw := p.Setting(ctx, "post"); raw != "" {
		if plain, err := p.Box.Open("settings:post", raw); err == nil {
			_ = json.Unmarshal([]byte(plain), &o)
		}
	}
	return o
}

func (p *Panel) SetPost(ctx context.Context, u *User, o Post) (err error) {
	if err := byHand(u); err != nil {
		return err
	}
	if o.Host = strings.TrimSpace(o.Host); o.Host != "" {
		if net.ParseIP(o.Host) == nil {
			if o.Host, err = core.Domain("host", o.Host); err != nil {
				return err
			}
		}
		if o.Port == 0 {
			o.Port = 587
		}
		if o.Port < 1 || o.Port > 65535 {
			return core.Bad("port", core.T("A port is a number from 1 to 65535.", "Port, 1 ile 65535 arasında bir sayıdır."))
		}
		if old := p.Post(ctx); o.Password == "" && old.Host == o.Host && old.User == o.User {
			o.Password = old.Password
		}
		if o.From == "" && strings.Contains(o.User, "@") {
			o.From = o.User
		}
	} else {
		o.Port, o.User, o.Password = 0, "", ""
	}
	if o.From != "" {
		if o.From, err = core.Email("from", o.From); err != nil {
			return err
		}
	} else if o.Host != "" {
		return core.Bad("from", core.T("Which address should the messages come from?", "İletiler hangi adresten gelsin?"))
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return p.SetSetting(ctx, "post", p.Box.Seal("settings:post", string(raw)))
}

// CanPost tells whether there is a mail server to hand letters to.
func (p *Panel) CanPost(ctx context.Context) bool {
	if p.Post(ctx).Host != "" {
		return true
	}
	c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", "127.0.0.1:25")
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// Home is the address of this panel. It never comes from a request: a link in a letter must not lead where a stranger wants.
func (p *Panel) Home(ctx context.Context) string {
	host := p.Setting(ctx, "hostname:1")
	if host == "" {
		var i engine.Info
		if e, err := p.Engine(ctx, 1); err == nil {
			_ = e.Call(ctx, "sys.info", struct{}{}, &i, nil)
		}
		host = i.Hostname
		for _, a := range i.IPs {
			if ip := net.ParseIP(a); ip != nil && ip.To4() != nil {
				host = a
				break
			}
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(p.Port))
}

// Letter is a message to a person.
type Letter struct {
	Mark    string // the same mark is written to a person only once
	Must    bool   // also goes to people who want no news
	Subject core.Text
	Lines   []core.Text
	Button  core.Text
	Path    string // where the button leads, on this panel
}

type letterBody struct {
	Lines  []string `json:"lines"`
	Button string   `json:"button,omitempty"`
	Path   string   `json:"path,omitempty"`
	Boss   bool     `json:"boss,omitempty"` // for an administrator, who may need the VPN
}

// Tell writes to somebody. It only fails when the database does: sending happens later and is tried again.
func (p *Panel) Tell(ctx context.Context, u *User, l Letter) error {
	b := letterBody{Path: l.Path, Boss: u.OfAdmin()}
	for _, t := range l.Lines {
		b.Lines = append(b.Lines, t.In(u.Locale))
	}
	if l.Path != "" {
		b.Button = l.Button.In(u.Locale)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	res, err := p.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO letters (user, mark, subject, body, due, created) SELECT id, ?1, ?2, ?3, ?4, ?4 FROM users WHERE id = ?5 AND (quiet = 0 OR ?6 = 1) ON CONFLICT DO NOTHING`,
		l.Mark, l.Subject.In(u.Locale), p.Box.Seal("letter", string(raw)), p.now(), u.ID, l.Must)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		select {
		case p.post <- struct{}{}:
		default:
		}
	}
	return nil
}

// tell is Tell for work in the background, where nobody waits for an error.
func (p *Panel) tell(ctx context.Context, u *User, l Letter) {
	if err := p.Tell(ctx, u, l); err != nil {
		slog.Error("letter not written", "to", u.ID, "err", err)
	}
}

// tellAdmins writes to everybody who looks after the servers.
func (p *Panel) tellAdmins(ctx context.Context, l Letter) {
	for _, u := range must(store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE role = 'admin' AND suspended = 0`)) {
		p.tell(ctx, &u, l)
	}
}

// day and week make marks that let a letter through again later.
func (p *Panel) day() string  { return p.Now().UTC().Format("2006-01-02") }
func (p *Panel) week() string { y, w := p.Now().UTC().ISOWeek(); return fmt.Sprintf("%d-w%02d", y, w) }

// waits say how long to wait after each failed try.
var waits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 8 * time.Hour, 24 * time.Hour}

// Deliver sends letters and messages until ctx ends.
func (p *Panel) Deliver(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		go p.passOn(ctx) // a slow mail server does not hold up the other messages
		p.deliver(ctx)
		select {
		case <-ctx.Done():
			return
		case <-p.post:
		case <-t.C:
		}
	}
}

func (p *Panel) deliver(ctx context.Context) {
	type letter struct {
		id, user                  int64
		tries                     int
		subject, body, to, locale string
	}
	list, err := store.Query(ctx, p.DB, func(scan func(...any) error) (l letter, err error) {
		return l, scan(&l.id, &l.user, &l.tries, &l.subject, &l.body, &l.to, &l.locale)
	}, `SELECT l.id, l.user, l.tries, l.subject, l.body, u.email, u.locale FROM letters l JOIN users u ON u.id = l.user WHERE l.sent = 0 AND l.due > 0 AND l.due <= ? ORDER BY l.id LIMIT 50`, p.now())
	if err != nil || len(list) == 0 {
		return
	}
	for _, l := range list {
		err := p.send(ctx, l.user, l.to, l.locale, l.subject, l.body)
		if err == nil {
			// The body may hold a link that signs somebody in: it goes as soon as it is not needed any more.
			_, err = p.DB.ExecContext(ctx, `UPDATE letters SET sent = ?, body = '', error = '' WHERE id = ?`, p.now(), l.id)
			if err != nil {
				slog.Error("letter not marked as sent", "err", err)
			}
			continue
		}
		due := int64(0) // given up
		if l.tries < len(waits) {
			due = p.now() + int64(waits[l.tries].Seconds())
		}
		slog.Warn("letter not sent", "letter", l.id, "try", l.tries+1, "err", err)
		_, _ = p.DB.ExecContext(ctx, `UPDATE letters SET tries = tries + 1, due = ?, error = ? WHERE id = ?`, due, core.AsError(err).Msg.EN+" "+err.Error(), l.id)
	}
}

func (p *Panel) send(ctx context.Context, user int64, to, locale, subject, sealed string) error {
	raw, err := p.Box.Open("letter", sealed)
	if err != nil {
		return err
	}
	var b letterBody
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return err
	}
	o := p.Post(ctx)
	host, _, _ := net.SplitHostPort(p.Home(ctx)) // the mail server knows this name, whatever the reader sees
	if o.From == "" {
		o.From = "panel@" + mailHost(host)
	}
	home, look := p.leadTo(ctx, user)
	if b.Path != "" {
		b.Path = p.Scheme + "://" + home + b.Path
	}
	logo, err := p.Logo(ctx, look.Logo)
	if err != nil && look.Logo != "" {
		return err
	}
	msg, err := compose(look, logo, o.From, to, locale, subject, b, p.Scheme+"://"+home, p.Now())
	if err != nil {
		return err
	}
	return hand(ctx, o, host, to, msg)
}

// TryPost sends a letter at once and tells what the mail server said.
func (p *Panel) TryPost(ctx context.Context, u *User) error {
	raw, _ := json.Marshal(letterBody{Lines: []string{core.T("If you can read this, the panel can write to you.", "Bunu okuyabiliyorsanız panel size e-posta gönderebiliyor.").In(u.Locale)}})
	err := p.send(ctx, u.ID, u.Email, u.Locale, core.T("It works", "Çalışıyor").In(u.Locale), p.Box.Seal("letter", string(raw)))
	if err == nil {
		return nil
	}
	return (&core.Error{Status: 502, Code: "mail", Field: "host", Msg: core.Tf("The mail server did not take it: %s", "E-posta sunucusu iletiyi almadı: %s", err.Error())}).With(err)
}

// The colours are the ones of the panel. Mail programs understand tables and little else.
var paper = template.Must(template.New("").Parse(`<!doctype html><html lang="{{.Locale}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light"><title>{{.Subject}}</title></head>
<body style="margin:0;background:#f4f6f8"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f4f6f8"><tr><td align="center" style="padding:32px 16px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border-radius:12px;font:16px/1.55 -apple-system,'Segoe UI',Roboto,Arial,sans-serif;color:#272b31"><tr><td style="padding:28px 32px">
{{if .Logo}}<p style="margin:0 0 10px"><img src="cid:logo" alt="" style="display:block;max-width:220px;max-height:48px"></p>{{end}}<p style="margin:0 0 18px;font-weight:700;color:{{.Colour}}">{{.Brand}}</p><h1 style="margin:0 0 14px;font-size:21px;line-height:1.3">{{.Subject}}</h1>
{{range .Lines}}<p style="margin:0 0 14px">{{.}}</p>{{end}}{{if .Path}}<p style="margin:22px 0 8px"><a href="{{.Path}}" style="display:inline-block;padding:11px 20px;border-radius:8px;background:{{.Colour}};color:#ffffff;text-decoration:none;font-weight:600">{{.Button}}</a></p><p style="margin:14px 0 0;font-size:13px;color:#59626d;word-break:break-all">{{.Path}}</p>{{end}}
</td></tr></table><p style="margin:16px 0 0;font:13px/1.5 -apple-system,'Segoe UI',Roboto,Arial,sans-serif;color:#59626d">{{.Foot}}</p></td></tr></table></body></html>`))

// mailHost writes a host the way it stands behind the @ of an address. A server without a name has only its number, and mail
// servers take that in brackets and refuse it without.
func mailHost(host string) string {
	switch ip := net.ParseIP(host); {
	case ip == nil:
		return host
	case ip.To4() != nil:
		return "[" + host + "]"
	default:
		return "[IPv6:" + host + "]"
	}
}

func compose(look Brand, logo []byte, from, to, locale, subject string, b letterBody, home string, now time.Time) ([]byte, error) {
	colour := "#3a6ea5"
	if look.Colour != "" {
		colour = core.ShadesOf(look.Colour).Fill[0]
	}
	foot := core.Tf("Sent by the panel at %s", "%s adresindeki panel gönderdi", home).In(locale)
	var page bytes.Buffer
	if err := paper.Execute(&page, map[string]any{"Locale": locale, "Subject": subject, "Brand": look.Name, "Logo": len(logo) > 0, "Colour": colour, "Lines": b.Lines, "Path": b.Path, "Button": b.Button, "Foot": foot}); err != nil {
		return nil, err
	}
	plain := strings.Join(b.Lines, "\n\n")
	if b.Path != "" {
		plain += "\n\n" + b.Button + ":\n" + b.Path
	}
	plain += "\n\n-- \n" + foot + "\n"
	cut := "=_" + core.Secret(12)
	_, domain, _ := strings.Cut(from, "@")
	var out bytes.Buffer
	for _, h := range [][2]string{
		{"From", (&mail.Address{Name: look.Name, Address: from}).String()}, {"To", (&mail.Address{Address: to}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", strings.Join(strings.Fields(subject), " "))}, {"Date", now.Format(time.RFC1123Z)}, {"Message-ID", "<" + core.Secret(12) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"}, {"MIME-Version", "1.0"}, {"Content-Type", `multipart/alternative; boundary="` + cut + `"`},
	} {
		out.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	inner := ""
	for _, part := range [][2]string{{"text/plain", plain}, {"text/html", page.String()}} {
		out.WriteString("\r\n--" + cut + "\r\n")
		if part[0] == "text/html" && len(logo) > 0 { // the picture travels with the page that shows it
			inner = "=_" + core.Secret(12)
			out.WriteString(`Content-Type: multipart/related; type="text/html"; boundary="` + inner + "\"\r\n\r\n--" + inner + "\r\n")
		}
		out.WriteString("Content-Type: " + part[0] + "; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
		w := quotedprintable.NewWriter(&out)
		if _, err := w.Write([]byte(strings.ReplaceAll(part[1], "\n", "\r\n"))); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
	}
	if inner != "" {
		out.WriteString("\r\n--" + inner + "\r\nContent-Type: image/png\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <logo>\r\nContent-Disposition: inline; filename=\"logo.png\"\r\n\r\n")
		for text := base64.StdEncoding.EncodeToString(logo); text != ""; {
			n := min(76, len(text))
			out.WriteString(text[:n] + "\r\n")
			text = text[n:]
		}
		out.WriteString("--" + inner + "--\r\n")
	}
	out.WriteString("\r\n--" + cut + "--\r\n")
	return out.Bytes(), nil
}

// hand gives one message to a mail server. A password only travels encrypted.
func hand(ctx context.Context, o Post, hello, to string, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	local := o.Host == ""
	if local {
		o.Host, o.Port = "127.0.0.1", 25
	}
	at := net.JoinHostPort(o.Host, strconv.Itoa(o.Port))
	c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", at)
	if err != nil {
		return err
	}
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	safe := &tls.Config{ServerName: o.Host, MinVersion: tls.VersionTLS12}
	if o.Port == 465 {
		c = tls.Client(c, safe)
	}
	s, err := smtp.NewClient(c, o.Host)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Hello(hello); err != nil {
		return err
	}
	if !local && o.Port != 465 {
		if ok, _ := s.Extension("STARTTLS"); ok {
			if err := s.StartTLS(safe); err != nil {
				return err
			}
		} else if o.User != "" {
			return errors.New("the server offers no encryption, so the password was not sent")
		}
	}
	if o.User != "" {
		if err := s.Auth(login(s, o)); err != nil {
			return err
		}
	}
	if err := s.Mail(o.From); err != nil {
		return err
	}
	if err := s.Rcpt(to); err != nil {
		return err
	}
	w, err := s.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return s.Quit()
}

// login chooses PLAIN, or LOGIN for servers of Microsoft that know nothing else.
func login(s *smtp.Client, o Post) smtp.Auth {
	if _, ways := s.Extension("AUTH"); strings.Contains(ways, "PLAIN") || !strings.Contains(ways, "LOGIN") {
		return smtp.PlainAuth("", o.User, o.Password, o.Host)
	}
	return &loginAuth{o.User, o.Password}
}

type loginAuth struct{ user, password string }

func (a *loginAuth) Start(i *smtp.ServerInfo) (string, []byte, error) {
	if !i.TLS {
		return "", nil, errors.New("no encryption")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(textproto.TrimString(string(from))) {
	case "username:":
		return []byte(a.user), nil
	case "password:":
		return []byte(a.password), nil
	}
	return nil, errors.New("the server asked something unknown")
}

// Written is a letter as the administrator sees it.
type Written struct {
	ID      int64  `json:"id"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Created int64  `json:"created"`
	Sent    int64  `json:"sent"`
	Due     int64  `json:"due"` // 0: given up
	Error   string `json:"error,omitempty"`
}

func (p *Panel) Letters(ctx context.Context, n int) ([]Written, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (w Written, err error) {
		return w, scan(&w.ID, &w.To, &w.Subject, &w.Created, &w.Sent, &w.Due, &w.Error)
	}, `SELECT l.id, u.email, l.subject, l.created, l.sent, l.due, l.error FROM letters l JOIN users u ON u.id = l.user ORDER BY l.id DESC LIMIT ?`, n)
}
