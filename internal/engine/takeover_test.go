package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/imap"
)

// post is a small IMAP server in memory.
type post struct {
	sync.Mutex
	names   []string // in the order of LIST, with the flags behind a space
	delim   string
	letters map[string][]note
	breaks  int // hangs up after so many letters
	room    int // refuses letters once so many are there
}

type note struct{ id, flags, text string }

func (p *post) dial(context.Context) (*imap.Client, error) {
	a, b := net.Pipe()
	go p.serve(b)
	return imap.New(context.Background(), a, nil, false)
}

func (p *post) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(f string, a ...any) { fmt.Fprintf(c, f+"\r\n", a...) }
	say("* OK")
	at := ""
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return
		}
		l = strings.TrimRight(l, "\r\n")
		tag, l, _ := strings.Cut(l, " ")
		verb, rest, _ := strings.Cut(l, " ")
		name := strings.Trim(rest, `"`)
		p.Lock()
		switch verb {
		case "LIST":
			for _, n := range p.names {
				n, flags, _ := strings.Cut(n, " ")
				say(`* LIST (%s) "%s" "%s"`, flags, p.delim, n)
			}
			say(tag + " OK")
		case "EXAMINE", "SELECT":
			at = name
			say("* %d EXISTS", len(p.letters[at]))
			say(tag + " OK")
		case "CREATE", "SUBSCRIBE":
			if _, ok := p.letters[name]; !ok {
				p.letters[name] = nil
			}
			say(tag + " OK")
		case "FETCH":
			var from, to int
			_, _ = fmt.Sscanf(rest, "%d:%d", &from, &to)
			for i := from; i <= to; i++ {
				n := p.letters[at][i-1]
				say("* %d FETCH (UID %d FLAGS (%s) INTERNALDATE \"11-Feb-2024 10:00:00 +0300\" RFC822.SIZE %d BODY[HEADER.FIELDS (MESSAGE-ID)] {%d}\r\nMessage-ID: %s\r\n\r\n)", i, i*10, n.flags, len(n.text), len(n.id)+16, n.id)
			}
			say(tag + " OK")
		case "UID":
			if p.breaks > 0 {
				if p.breaks--; p.breaks == 0 {
					p.Unlock()
					return
				}
			}
			n, _ := strconv.Atoi(strings.Fields(rest)[1])
			x := p.letters[at][n/10-1]
			say("* 1 FETCH (UID %d BODY[] {%d}\r\n%s)", n, len(x.text), x.text)
			say(tag + " OK")
		case "APPEND":
			name = strings.Split(rest, `"`)[1]
			_, flags, _ := strings.Cut(rest, "(")
			flags, _, _ = strings.Cut(flags, ")")
			size, _ := strconv.Atoi(rest[strings.LastIndex(rest, "{")+1 : len(rest)-1])
			if p.room > 0 && len(p.letters[name]) >= p.room {
				say(tag + " NO [OVERQUOTA] full")
				break
			}
			say("+ go")
			b := make([]byte, size+2)
			if _, err := io.ReadFull(r, b); err != nil {
				p.Unlock()
				return
			}
			text := string(b[:size])
			p.letters[name] = append(p.letters[name], note{id: strings.TrimSpace(strings.TrimPrefix(text, "id ")), flags: flags, text: text})
			say(tag + " OK")
		}
		p.Unlock()
	}
}

func some(ids ...string) (out []note) {
	for _, x := range ids {
		out = append(out, note{id: "<" + x + "@x>", flags: `\Seen \Recent weird`, text: "id <" + x + "@x>"})
	}
	return out
}

func (p *post) show() string {
	var out []string
	for n, all := range p.letters {
		s := n + ":"
		for _, x := range all {
			s += " " + strings.TrimSuffix(strings.TrimPrefix(x.id, "<"), "@x>")
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

func TestCarrier(t *testing.T) {
	old := &post{delim: ".", names: []string{"INBOX.Sent \\Sent", "INBOX", "INBOX.Deleted Items", "INBOX.Projeler", "INBOX.Projeler.a/b", "[Gmail].All \\All", "x \\Noselect"}, breaks: 4, letters: map[string][]note{
		"INBOX": some("a", "b", "c"), "INBOX.Sent": some("s1", "s2"), "INBOX.Deleted Items": some("d"), "INBOX.Projeler": some("p"), "INBOX.Projeler.a/b": some("q"), "[Gmail].All": some("a", "s1", "only"),
	}}
	old.letters["INBOX"] = append(old.letters["INBOX"], note{id: "<gone@x>", flags: `\Deleted`, text: "id <gone@x>"})
	here := &post{delim: "/", letters: map[string][]note{"INBOX": some("b"), "Sent": nil}}
	run := func() (*carrier, error) {
		c := &carrier{there: old.dial, here: here.dial, log: func(string) {}}
		return c, c.run(context.Background())
	}
	c, err := run()
	if err != nil {
		t.Fatal(err)
	}
	want := "Archive: only\nINBOX: b a c\nProjeler/a_b: q\nProjeler: p\nSent: s1 s2"
	if got := here.show(); got != want {
		t.Errorf("here is now:\n%s", got)
	}
	if c.got.Letters != 7 || c.got.Failed != 0 {
		t.Errorf("%+v", c.got)
	}
	if f := here.letters["Sent"][0].flags; f != `\Seen` {
		t.Errorf("flags %q", f)
	}
	// Once more brings nothing twice.
	if c, err := run(); err != nil || c.got.Letters != 0 || here.show() != want {
		t.Errorf("a second time: %v, %+v\n%s", err, c.got, here.show())
	}
	here.room = 3
	old.letters["INBOX"] = append(old.letters["INBOX"], some("late")...)
	if _, err := run(); !errors.Is(err, errBoxFull) {
		t.Errorf("a full mailbox: %v", err)
	}
	// One that never comes back ends.
	dead := &carrier{here: here.dial, log: func(string) {}, there: func(context.Context) (*imap.Client, error) { return nil, io.EOF }}
	if err := dead.run(context.Background()); !errors.Is(err, io.EOF) {
		t.Errorf("a dead server: %v", err)
	}
}

func TestWays(t *testing.T) {
	m := core.MailState{Out: core.MailOut{Host: "relay.example", User: "u", Password: "p:1 x"}, Domains: []core.MailDomain{
		{Name: "a.example"}, {Name: "b.example", Ways: core.MailWays{Out: core.MailOut{Host: "smtp.b.example", Port: 465, User: "b", Password: "geheim"}, Copy: "arsiv@b.example"}},
		{Name: "c.example", Ways: core.MailWays{Where: core.MailSpare, Main: "mx.c.example", Out: core.MailOut{Straight: true}}}, {Name: "d.example", Ways: core.MailWays{Where: core.MailElse, Copy: "x@d.example"}},
	}}
	f, standard, err := ways(m)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"out": "@b.example " + outsService + ":[smtp.b.example]:465\n@c.example smtp:\n", "out_keys": "[relay.example]:587 u:p:1 x\n@b.example b:geheim\n", "copies": "@b.example arsiv@b.example\n",
		"spare": "c.example ok\n", "spare_to": "c.example relay:[mx.c.example]\n", "spare_ask": "c.example reject_unverified_recipient\n",
	} {
		if f[name] != want {
			t.Errorf("%s:\n%s", name, f[name])
		}
	}
	if standard != outService+":[relay.example]:587" {
		t.Error(standard)
	}
	for _, o := range []core.MailOut{{Host: "a.example", Port: 25}, {Host: "a.example", User: "x", Password: "y\n@b.example z:1"}} {
		if err := tryOut(context.Background(), o, false); err == nil {
			t.Errorf("%+v was taken", o)
		}
	}
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "169.254.169.254", "100.64.0.1", "::1", "fd00::1", "0.0.0.0", "::ffff:10.0.0.1"} {
		if _, err := reach(context.Background(), "host", a, 993, false); err == nil || !strings.Contains(err.Error(), "not on the internet") {
			t.Errorf("%s: %v", a, err)
		}
	}
	if _, err := reach(context.Background(), "host", "169.254.169.254", 143, true); err == nil || !strings.Contains(err.Error(), "not on the internet") {
		t.Errorf("an administrator reaches it: %v", err)
	}
}

// Only what somebody of this server sends is copied by its sender.
func TestCopies(t *testing.T) {
	e := &Engine{count: newCounting()}
	e.count.learn(core.MailState{Domains: []core.MailDomain{{Name: "a.example", Account: "ada", Ways: core.MailWays{Copy: "arsiv@a.example"}}, {Name: "b.example", Account: "bora"}}})
	ask := func(kv ...string) string {
		q := map[string]string{"request": "smtpd_access_policy", "protocol_state": "END-OF-MESSAGE", "policy_context": copyContext, "client_address": "192.0.2.7", "client_port": "4000", "server_port": "25"}
		for i := 0; i < len(kv); i += 2 {
			q[kv[i]] = kv[i+1]
		}
		return e.policy(q)
	}
	if s := ask("sender", "x@a.example", "sasl_username", "x@a.example"); s != "BCC arsiv@a.example" {
		t.Error(s)
	}
	for _, q := range [][]string{{"sender", "x@a.example"}, {"sender", "x@b.example", "sasl_username", "x@b.example"}, {"sender", ""}, {"sender", "x@a.example", "client_address", "127.0.0.1", "client_port", "1"}} {
		if s := ask(q...); s != "DUNNO" {
			t.Errorf("%v: %s", q, s)
		}
	}
	if len(e.count.by) != 0 {
		t.Error("a letter is counted twice")
	}
}
