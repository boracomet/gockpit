package web_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

type got struct{ from, to, subject, plain, html, logo string }

// postbox is a mail server that takes everything.
func postbox(t *testing.T) (port int, in chan got) {
	t.Helper()
	// Letters of other tests that found no post office would come here when their next try is due.
	if _, err := here.Panel.DB.ExecContext(context.Background(), `DELETE FROM letters`); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	in = make(chan got, 20)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				fmt.Fprint(c, "220 test\r\n")
				var g got
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					switch cmd := strings.ToUpper(line); {
					case strings.HasPrefix(cmd, "EHLO"):
						fmt.Fprint(c, "250 test\r\n")
					case strings.HasPrefix(cmd, "RCPT"):
						g.to = strings.Trim(strings.TrimSpace(line[8:]), "<>")
						fmt.Fprint(c, "250 ok\r\n")
					case strings.HasPrefix(cmd, "DATA"):
						fmt.Fprint(c, "354 go\r\n")
						var b strings.Builder
						for {
							l, err := r.ReadString('\n')
							if err != nil {
								return
							}
							if l == ".\r\n" {
								break
							}
							b.WriteString(strings.TrimPrefix(l, "."))
						}
						g.read(t, b.String())
						fmt.Fprint(c, "250 taken\r\n")
						in <- g
					case strings.HasPrefix(cmd, "QUIT"):
						fmt.Fprint(c, "221 bye\r\n")
						return
					default:
						fmt.Fprint(c, "250 ok\r\n")
					}
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, in
}

func (g *got) read(t *testing.T, raw string) {
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Errorf("not a message: %v", err)
		return
	}
	g.subject, _ = (&mime.WordDecoder{}).DecodeHeader(m.Header.Get("Subject"))
	if a, err := mail.ParseAddress(m.Header.Get("From")); err == nil {
		g.from = a.Name
	}
	g.parts(t, m.Body, m.Header.Get("Content-Type"))
}

func (g *got) parts(t *testing.T, body io.Reader, kind string) {
	_, p, _ := mime.ParseMediaType(kind)
	for r := multipart.NewReader(body, p["boundary"]); ; {
		part, err := r.NextRawPart()
		if err != nil {
			return
		}
		switch kind := part.Header.Get("Content-Type"); {
		case strings.HasPrefix(kind, "multipart/related"):
			g.parts(t, part, kind)
			continue
		case kind == "image/png" && part.Header.Get("Content-ID") == "<logo>":
			b, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
			if err != nil {
				t.Errorf("the logo cannot be read: %v", err)
			}
			g.logo = string(b)
			continue
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(part))
		if strings.HasPrefix(part.Header.Get("Content-Type"), "text/html") {
			g.html = string(b)
		} else {
			g.plain = string(b)
		}
	}
}

func wait(t *testing.T, in chan got, subject string) got {
	t.Helper()
	for {
		select {
		case g := <-in:
			if strings.Contains(g.subject, subject) {
				return g
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no letter %q came", subject)
		}
	}
}

func quiet(t *testing.T, in chan got, why string) {
	t.Helper()
	select {
	case g := <-in:
		t.Errorf("%s, but %s got %q", why, g.to, g.subject)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestLetters(t *testing.T) {
	ctx := context.Background()
	p := here.Panel
	port, in := postbox(t)
	boss := enter(t, "bora@panel.example")
	if code, body := boss.post("/settings/post", url.Values{"host": {"127.0.0.1"}, "port": {fmt.Sprint(port)}, "from": {"panel@example.com"}}); code != 200 {
		t.Fatalf("mail server not saved: %d %s", code, body)
	}
	wait(t, in, "Çalışıyor")

	// A new customer chooses the first password with the link of a letter.
	plans, _ := p.Plans(ctx, must(p.Root(ctx)))
	plan := ""
	for _, x := range plans {
		if x.Role == panel.Customer {
			plan = fmt.Sprint(x.ID)
		}
	}
	if code, body := boss.post("/customers", url.Values{"role": {"customer"}, "name": {"Nil"}, "email": {"nil@example.com"}, "plan": {plan}, "locale": {"tr"}, "invite": {"on"}}); code != 200 {
		t.Fatalf("no new account: %d %s", code, body)
	}
	g := wait(t, in, "Hosting hesabınız hazır")
	find := regexp.MustCompile(`https://[^/\s]+(/reset/\S+)`)
	path := find.FindStringSubmatch(g.plain)
	if g.to != "nil@example.com" || path == nil || !strings.Contains(g.html, path[0]) {
		t.Fatalf("the letter lacks its link: %+v", g)
	}
	guest := person{t, boss.Client}
	guest.Client = &(*site.Client())
	const next = "yeni kiraz agaci 77"
	if code, _ := guest.get(path[1]); code != 200 {
		t.Errorf("the page of the link answers %d", code)
	}
	if code, _ := guest.post(path[1], url.Values{"password": {"kisa"}}); code != 422 && code != 400 {
		t.Errorf("a weak password gives %d", code)
	}
	if code, _ := guest.post(path[1], url.Values{"password": {next}}); code != 200 {
		t.Errorf("the new password gives %d", code)
	}
	wait(t, in, "Parolanız değiştirildi")
	if code, _ := guest.post(path[1], url.Values{"password": {next + "x"}}); code != 410 {
		t.Errorf("a link that was used gives %d", code)
	}
	if _, err := p.SignIn(ctx, panel.Visit{IP: "192.0.2.1", Agent: "test"}, panel.Login{Email: "nil@example.com", Password: next}); err != nil {
		t.Errorf("the new password does not open the panel: %v", err)
	}
	quiet(t, in, "the first sign-in is no news")
	if _, err := p.SignIn(ctx, panel.Visit{IP: "198.51.100.1", Agent: "test"}, panel.Login{Email: "nil@example.com", Password: next}); err != nil {
		t.Error(err)
	}
	wait(t, in, "Yeni bir yerden")

	// Whoever asks learns nothing about who has an account.
	_, known := guest.post("/forgot", url.Values{"email": {"nil@example.com"}})
	wait(t, in, "Yeni parola")
	_, unknown := guest.post("/forgot", url.Values{"email": {"nobody@example.com"}})
	if known != unknown {
		t.Error("the answer tells whether somebody has an account")
	}
	quiet(t, in, "nobody has this address")

	// The same news comes once, and not at all to people who do not want it.
	var u panel.User
	for _, x := range must(p.People(ctx, must(p.Root(ctx)), "")) {
		if x.Email == "nil@example.com" {
			u = x
		}
	}
	news := panel.Letter{Mark: "once", Subject: core.T("News", "Haber"), Lines: []core.Text{core.T("a", "b")}}
	for range 2 {
		if err := p.Tell(ctx, &u, news); err != nil {
			t.Fatal(err)
		}
	}
	wait(t, in, "Haber")
	quiet(t, in, "it was said already")
	if err := p.SetLook(ctx, &u, panel.Look{Name: "Nil", Locale: "tr"}); err != nil {
		t.Fatal(err)
	}
	news.Mark = "other"
	if err := p.Tell(ctx, &u, news); err != nil {
		t.Fatal(err)
	}
	quiet(t, in, "she wants no news")
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
