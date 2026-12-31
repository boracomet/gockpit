package lists

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

type went struct {
	from string
	to   []string
	verp bool
	raw  string
}

type desk struct {
	t       *testing.T
	home    string
	out     []went
	fail    int // the letter with this number does not get through, counted from 1
	refused []string
}

func (d *desk) post(from string, to []string, verp bool, raw []byte) ([]string, error) {
	if d.fail > 0 {
		if d.fail--; d.fail == 0 {
			return nil, errors.New("450 later")
		}
	}
	d.out = append(d.out, went{from, slices.Clone(to), verp, string(raw)})
	var no []string
	for _, t := range to {
		if slices.Contains(d.refused, t) {
			no = append(no, t)
		}
	}
	return no, nil
}

const host = "mail.kahve.example"

func desktop(t *testing.T, lists ...core.MailList) *desk {
	d := &desk{t: t, home: t.TempDir()}
	for _, l := range lists {
		if err := l.Check("kahve.example"); err != nil {
			t.Fatal(err)
		}
		if err := Write(d.home, Settings{MailList: l, Domain: "kahve.example", Host: host}, os.Getuid(), os.Getgid()); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// sure is what the mail server notes about a letter that is really from there.
func sure(from string) string {
	_, d, _ := strings.Cut(from, "@")
	return "Authentication-Results: " + host + ";\r\n\tdkim=pass header.d=" + d + " header.s=x;\r\n\tdmarc=pass (policy=none) header.from=" + d + "\r\n"
}

func mailOf(from, subject, more string) string {
	return "Received: from there\r\n" + more + "From: Ada <" + from + ">\r\nTo: x@y.example\r\nSubject: " + subject + "\r\nMessage-ID: <1@x>\r\nDate: Thu, 31 Dec 2026 10:00:00 +0300\r\n\r\nSelam\r\n"
}

func (d *desk) bring(sender, to, raw string) string {
	d.t.Helper()
	d.out = nil
	said, err := Deliver(d.home, sender, to, strings.NewReader(raw), d.post)
	if err != nil {
		return "error: " + err.Error()
	}
	return said
}

func (d *desk) want(said, want string, letters int) {
	d.t.Helper()
	if !strings.Contains(said, want) || len(d.out) != letters {
		d.t.Errorf("said %q with %d letters, want %q with %d: %+v", said, len(d.out), want, letters, d.out)
	}
}

func (d *desk) people(c core.ListChange) core.ListPeople {
	d.t.Helper()
	l, err := Open(d.home, c.Address)
	if err != nil {
		d.t.Fatal(err)
	}
	p, err := l.People(c)
	if err != nil {
		d.t.Fatal(err)
	}
	return p
}

var question = regexp.MustCompile(`[0-9a-f]{32}`)

func TestJoinWriteLeave(t *testing.T) {
	d := desktop(t, core.MailList{Name: "sohbet", Title: "Kahve severler", Talk: true, Tag: true, Owners: []string{"bora@kahve.example"}})
	const list = "sohbet@kahve.example"
	ada := "ada@ev.example"
	d.want(d.bring(ada, "sohbet-join@kahve.example", mailOf(ada, "x", "")), "to confirm", 1)
	first := d.out[0]
	if first.to[0] != ada || first.verp || first.from != "sohbet-bounce@kahve.example" || !strings.Contains(first.raw, "sohbet-confirm@kahve.example") || !strings.Contains(first.raw, "Auto-Submitted: auto-replied") {
		t.Errorf("%+v", first)
	}
	if n := len(d.people(core.ListChange{Address: list}).Members); n != 0 {
		t.Fatalf("%d are on it without saying yes", n)
	}
	d.want(d.bring(ada, "sohbet-join@kahve.example", mailOf(ada, "x", "")), "a short while ago", 0)
	token := question.FindString(first.raw)
	d.want(d.bring(ada, "sohbet-confirm@kahve.example", mailOf(ada, "Automatic reply: ["+token+"]", "Auto-Submitted: auto-replied\r\n")), "program", 0)
	d.want(d.bring(ada, "sohbet-confirm@kahve.example", mailOf(ada, "Re: ["+strings.Repeat("0", 32)+"]", "")), "closed", 0)
	d.want(d.bring(ada, "sohbet-confirm@kahve.example", mailOf(ada, "Re: Kahve ["+token+"]", "")), "joined", 1)
	d.want(d.bring(ada, "sohbet-confirm@kahve.example", mailOf(ada, "Re: Kahve ["+token+"]", "")), "closed", 0)
	d.people(core.ListChange{Address: list, Add: []string{"can@is.example", " ADA@ev.example "}})

	// Whoever is not on it stays out and hears of it only when it is really them.
	d.want(d.bring("eve@kotu.example", list, mailOf("eve@kotu.example", "x", "")), "refused: not on", 0)
	d.want(d.bring("eve@kotu.example", list, mailOf("eve@kotu.example", "x", sure("eve@kotu.example"))), "refused: not on", 1)
	// A name that cannot be trusted has to confirm.
	d.want(d.bring("eve@kotu.example", list, mailOf(ada, "sahte", sure("eve@kotu.example"))), "to confirm", 1)
	if d.out[0].to[0] != ada {
		t.Errorf("asked %v", d.out[0].to)
	}
	waiting := question.FindString(d.out[0].raw)
	d.want(d.bring(ada, "sohbet-confirm@kahve.example", mailOf(ada, "Re: ["+waiting+"]", "")), "sent to 2", 1)

	letter := mailOf(ada, "Merhaba", sure(ada)+"DKIM-Signature: v=1; d=ev.example;\r\n b=abc\r\nX-Spam-Level: *\r\nReply-To: baska@ev.example\r\nDisposition-Notification-To: x@ev.example\r\n")
	d.want(d.bring(ada, list, letter), "sent to 2", 1)
	o := d.out[0]
	if !o.verp || !regexp.MustCompile(`^sohbet-bounce\+[0-9a-f]{12}@kahve\.example$`).MatchString(o.from) || !slices.Equal(o.to, []string{ada, "can@is.example"}) {
		t.Errorf("%+v", o)
	}
	for _, w := range []string{`From: "Ada (Kahve severler)" <sohbet@kahve.example>`, "Reply-To: <sohbet@kahve.example>", "Subject: [Kahve severler] Merhaba", "List-Id: Kahve severler <sohbet.kahve.example>", "List-Unsubscribe: <mailto:sohbet-leave@kahve.example?subject=leave>", "Message-ID: <1@x>", "\r\n\r\nSelam\r\n"} {
		if !strings.Contains(o.raw, w) {
			t.Errorf("no %q in\n%s", w, o.raw)
		}
	}
	for _, w := range []string{"DKIM-Signature", "Received", "Authentication-Results", "X-Spam", "baska@", "Disposition", "ada@ev.example"} {
		if strings.Contains(o.raw, w) {
			t.Errorf("still %q in\n%s", w, o.raw)
		}
	}
	d.want(d.bring(ada, list, o.raw), "from the list itself", 0)
	d.want(d.bring(ada, list, letter), "sent to 2", 0) // brought a second time

	d.want(d.bring("eve@kotu.example", "sohbet-leave@kahve.example", mailOf(ada, "x", "")), "to confirm", 1)
	d.want(d.bring(ada, "sohbet-leave@kahve.example", mailOf(ada, "x", sure(ada))), "left", 1)
	if p := d.people(core.ListChange{Address: list}); len(p.Members) != 1 || p.Members[0].Address != "can@is.example" {
		t.Errorf("%+v", p)
	}
	if got := d.bring(ada, "yok@kahve.example", mailOf(ada, "x", "")); got != "error: "+core.ErrNotFound.Error() {
		t.Error(got)
	}
}

func TestAnnounce(t *testing.T) {
	d := desktop(t, core.MailList{Name: "haber", Title: `Haber "<x>"`, Closed: true, Owners: []string{"bora@kahve.example"}, Writers: []string{"ege@kahve.example"}})
	const list = "haber@kahve.example"
	var many []string
	for i := range 250 {
		many = append(many, fmt.Sprintf("u%03d@ev.example", i))
	}
	if p := d.people(core.ListChange{Address: list, Add: many}); p.Added != 250 || len(p.Members) != 250 {
		t.Fatalf("%d", p.Added)
	}
	d.want(d.bring("u001@ev.example", list, mailOf("u001@ev.example", "x", sure("u001@ev.example"))), "may not write", 1)
	d.want(d.bring("yeni@ev.example", "haber-join@kahve.example", mailOf("yeni@ev.example", "x", sure("yeni@ev.example"))), "closed", 1)
	ege := "ege@kahve.example"
	signedIn := "Authentication-Results: " + host + ";\r\n\tauth=pass smtp.auth=" + ege + " smtp.mailfrom=" + ege + "\r\n"
	letter := mailOf(ege, "Yeni kahve", signedIn)
	d.fail = 2
	if got := d.bring(ege, list, letter); got != "error: 450 later" || len(d.out) != 1 {
		t.Fatalf("%s %d", got, len(d.out))
	}
	seen := slices.Clone(d.out[0].to)
	d.refused = []string{"u200@ev.example"}
	d.want(d.bring(ege, list, letter), "sent to 250", 2)
	for _, o := range d.out {
		seen = append(seen, o.to...)
	}
	if !slices.Equal(seen, many) {
		t.Errorf("%d got it, some twice or never", len(seen))
	}
	if !strings.Contains(d.out[0].raw, "Reply-To: <haber-owner@kahve.example>") || !strings.Contains(d.out[0].raw, "List-Post: NO") || strings.Contains(d.out[0].raw, "List-Subscribe") {
		t.Error(d.out[0].raw)
	}
	bad := func(id, who, action string) string {
		return d.bring("", "haber-bounce+"+id+"+"+who+"@kahve.example", "From: MAILER-DAEMON@x\r\nContent-Type: multipart/report; report-type=delivery-status; boundary=\"b\"\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nno\r\n--b\r\nContent-Type: message/delivery-status\r\n\r\nReporting-MTA: dns; x\r\n\r\nFinal-Recipient: rfc822; y\r\nAction: "+action+"\r\nStatus: 5.1.1\r\n\r\n--b--\r\n")
	}
	id := regexp.MustCompile(`\+([0-9a-f]{12})@`).FindStringSubmatch(d.out[0].from)[1]
	d.want(bad("000000000000", "u001=ev.example", "failed"), "no letter of this list", 0)
	d.want(bad(id, "u001=ev.example", "delayed"), "not final", 0)
	d.want(bad(id, "u001=ev.example", "failed"), "noted for u001@ev.example", 0)
	d.want(bad(id, "u001=ev.example", "failed"), "noted", 0)
	l, _ := Open(d.home, list)
	for i := 1; i < badDays; i++ {
		l.now = func() time.Time { return time.Now().Add(time.Duration(i) * 24 * time.Hour) }
		if paused, err := l.bounced("u001@ev.example"); err != nil || paused != (i == badDays-1) {
			t.Errorf("day %d: %v %v", i, paused, err)
		}
	}
	d.refused = nil
	d.want(d.bring(ege, list, mailOf(ege, "Bir daha", signedIn)), "sent to 249", 3)
	if p := d.people(core.ListChange{Address: list, Add: []string{"u001@ev.example"}}); p.Added != 0 || p.Members[1].Paused {
		t.Errorf("%+v", p.Members[1])
	}
}

func TestProven(t *testing.T) {
	const ada = "ada@ev.example"
	head := func(s string) string { return "Authentication-Results: " + host + ";\r\n\t" + s + "\r\n" }
	for name, c := range map[string]struct {
		sender, head string
		want         bool
	}{
		"dmarc":             {"x@posta.example", head("dmarc=pass (policy=none) header.from=ev.example"), true},
		"dkim":              {"x@posta.example", head("dkim=pass header.d=ev.example header.s=a"), true},
		"spf":               {ada, head("spf=pass (h: domain of ada@ev.example designates 1.2.3.4) smtp.mailfrom=ada@ev.example"), true},
		"signed in":         {ada, head("auth=pass smtp.auth=ada@ev.example smtp.mailfrom=ada@ev.example"), true},
		"nothing":           {ada, "", false},
		"other dkim":        {ada, head("dkim=pass header.d=kotu.example"), false},
		"other dmarc":       {ada, head("dmarc=pass header.from=kotu.example"), false},
		"failed":            {ada, head("dmarc=fail header.from=ev.example; dkim=fail header.d=ev.example"), false},
		"spf of another":    {"eve@kotu.example", head("spf=pass smtp.mailfrom=eve@kotu.example"), false},
		"auth of another":   {"eve@kahve.example", head("auth=pass smtp.auth=eve@kahve.example"), false},
		"another server":    {ada, "Authentication-Results: mx.kotu.example; dmarc=pass header.from=ev.example\r\n", false},
		"second note":       {ada, head("dmarc=fail header.from=ev.example") + head("dmarc=pass header.from=ev.example"), false},
		"space in the name": {ada, "Authentication-Results : " + host + "; dmarc=pass header.from=ev.example\r\n", false},
		"comment before":    {ada, "Authentication-Results: (x) " + host + "; dmarc=pass header.from=ev.example\r\n", false},
		"longer name":       {ada, "Authentication-Results: " + host + ".kotu.example; dmarc=pass header.from=ev.example\r\n", false},
		"inside a comment":  {ada, head("spf=fail (; dmarc=pass header.from=ev.example)"), false},
		"quotes":            {ada, head(`spf=pass smtp.mailfrom="x; dmarc=pass header.from=ev.example"@kotu.example`), false},
		"signature with /":  {ada, head(`dkim=pass header.d=ev.example header.s=a header.b="ARRZ/DGY"`), true},
		"dmarc after it":    {ada, head(`dkim=none ("invalid DKIM record") header.d=x.example header.b="a+b/c="; dmarc=pass (policy=none) header.from=ev.example`), true},
		"word in quotes":    {ada, head(`dkim=pass header.s="a header.d=ev.example" header.d=kotu.example`), false},
		"open quote":        {ada, head(`dkim=pass header.d=ev.example header.b="abc`), false},
		"quote in a quote":  {ada, head(`dkim=fail header.s="a\\"; dmarc=pass header.from=ev.example; x="b"`), false},
		"bracket in quotes": {ada, head(`spf=fail ("a) ; dmarc=pass header.from=ev.example (") smtp.mailfrom=x@kotu.example`), false},
		"twice in one":      {ada, head("dkim=pass header.i=@x header.d=kotu.example header.d=ev.example"), false},
		"strange sender":    {`"a b"@kotu.example`, head("dmarc=pass header.from=ev.example"), false},
		"end of the domain": {ada, head("dkim=pass header.d=example"), false},
	} {
		m, err := read([]byte(mailOf(ada, "x", c.head)))
		if err != nil {
			t.Fatal(err)
		}
		if _, from := m.from(); m.proven(host, c.sender, from) != c.want {
			t.Errorf("%s: want %v", name, c.want)
		}
	}
}

func TestStrangeLetters(t *testing.T) {
	d := desktop(t, core.MailList{Name: "a", Talk: true, Owners: []string{"bora@kahve.example"}})
	for name, c := range map[string][3]string{
		"empty":     {"x@y.example", "", "no sender"},
		"two":       {"x@y.example", "From: a@b.example\r\nFrom: c@d.example\r\n\r\nx", "no sender"},
		"nobody":    {"", mailOf("a@b.example", "x", ""), "no sender"},
		"MAILER":    {"MAILER-DAEMON", mailOf("a@b.example", "x", ""), "no sender"},
		"broken":    {"x@y.example", "From: a@b.example\r\nblah\r\n\r\nx", "not a letter"},
		"spam":      {"x@y.example", mailOf("a@b.example", "x", "X-Spam: Yes\r\n"), "spam"},
		"other one": {"x@y.example", mailOf("a@b.example", "x", "List-Id: <b.example>\r\n"), "another list"},
	} {
		d.want(d.bring(c[0], "a@kahve.example", c[1]), c[2], 0)
		_ = name
	}
	m, _ := read([]byte("From: =?iso-8859-9?Q?I=FE=FDk?= <Isik@Ev.example>\r\nSubject: =?utf-8?B?w4dhecSx?=\r\n =?utf-8?B?IMOnYXk=?=\r\n\r\n"))
	if n, a := m.from(); n != "Işık" || a != "isik@ev.example" || m.subject() != "Çayı çay" {
		t.Errorf("%q %q %q", n, a, m.subject())
	}
}

// The mail server at the other end speaks as Postfix does.
func TestLocal(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	was := mailServer
	mailServer = l.Addr().String()
	defer func() { mailServer = was }()
	said := make(chan []string, 1)
	serve := func(end string) {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var all []string
		data := false
		fmt.Fprint(c, "220 x\r\n")
		for in := bufio.NewScanner(c); in.Scan(); {
			s := in.Text()
			all = append(all, s)
			switch {
			case data && s == ".":
				data = false
				fmt.Fprint(c, end+"\r\n")
			case data:
			case strings.HasPrefix(s, "EHLO"):
				fmt.Fprint(c, "250-x\r\n250-8BITMIME\r\n250 XVERP\r\n")
			case strings.HasPrefix(s, "RCPT TO:<no@"):
				fmt.Fprint(c, "550 5.1.1 nobody\r\n")
			case s == "DATA":
				data = true
				fmt.Fprint(c, "354 go\r\n")
			case s == "QUIT":
				fmt.Fprint(c, "221 bye\r\n")
				said <- all
				return
			default:
				fmt.Fprint(c, "250 ok\r\n")
			}
		}
		said <- all
	}
	go serve("250 taken")
	refused, err := Local("h.example")("a-bounce+1@b.example", []string{"x@y.example", "no@y.example"}, true, []byte("Subject: x\r\n\r\n.punkt\r\n"))
	if err != nil || !slices.Equal(refused, []string{"no@y.example"}) {
		t.Fatal(refused, err)
	}
	if all := <-said; all[1] != "MAIL FROM:<a-bounce+1@b.example> BODY=8BITMIME XVERP=+=" || !slices.Contains(all, "..punkt") {
		t.Errorf("%q", all)
	}
	for end, final := range map[string]bool{"450 4.7.1 later": false, "554 5.7.1 never": true} {
		go serve(end)
		_, err := Local("h.example")("a@b.example", []string{"x@y.example"}, false, []byte("\r\n"))
		var never *Never
		if err == nil || errors.As(err, &never) != final {
			t.Errorf("%s: %v", end, err)
		}
		<-said
	}
}
