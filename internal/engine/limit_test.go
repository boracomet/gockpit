package engine

import (
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

func TestJudge(t *testing.T) {
	c := newCounting()
	at := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return at }
	c.limits = core.MailLimits{Box: 50, Domain: 80, Own: map[string]int{"box:list@a.example": -1, "domain:big.example": 100000}}
	send := func(n int, keys ...string) bool { why, _ := c.judge(n, keys...); return why == "" }
	// Slowly: the limit counts, nobody is held.
	for i := range 5 {
		if !send(10, "box:x@a.example", "domain:a.example") {
			t.Fatalf("letter %d was refused", i)
		}
		at = at.Add(11 * time.Minute)
	}
	if send(1, "box:x@a.example", "domain:a.example") {
		t.Error("more than 50 went through within an hour")
	}
	if len(c.held) != 0 {
		t.Errorf("held: %v", c.held)
	}
	at = at.Add(6 * time.Minute) // the first ten are an hour old
	if !send(10, "box:x@a.example", "domain:a.example") {
		t.Error("the hour does not move on")
	}
	// The domain counts all its mailboxes, and is never held itself.
	if !send(30, "box:y@a.example", "domain:a.example") || send(5, "box:z@a.example", "domain:a.example") {
		t.Error("the limit of the domain is wrong")
	}
	if len(c.held) != 0 {
		t.Errorf("held: %v", c.held)
	}
	// All at once: held, and still held an hour later.
	for range 50 {
		send(1, "box:bad@b.example", "domain:b.example")
	}
	if _, hold := c.judge(1, "box:bad@b.example", "domain:b.example"); hold != "box:bad@b.example" {
		t.Errorf("nobody is held: %q", hold)
	}
	at = at.Add(3 * time.Hour)
	if send(1, "box:bad@b.example", "domain:b.example") || !send(1, "box:good@b.example", "domain:b.example") {
		t.Error("held is not held, or others are held with it")
	}
	for range 500 {
		if !send(100, "box:list@a.example", "domain:big.example") && c.of("domain:big.example").last(60) < 99000 {
			t.Fatal("no limit is a limit")
		}
	}
	list := c.list()
	if list[0].Key != "box:bad@b.example" || list[0].Held == 0 || list[0].Refused != 1 {
		t.Errorf("list begins with %+v", list[0])
	}
	// One letter to very many is refused, but the first one alone is no reason to hold anybody.
	if why, hold := c.judge(51, "box:new@a.example"); why == "" || hold != "" {
		t.Errorf("51 receivers: %q, %q", why, hold)
	}
	at = at.Add(48 * time.Hour)
	if n := len(c.list()); n != 3 { // held, and the two with a limit of their own
		t.Errorf("%d senders are remembered for ever", n)
	}
}

func TestForeign(t *testing.T) {
	c := newCounting()
	c.learn(core.MailState{Domains: []core.MailDomain{{Name: "mine.example", Account: "ada"}, {Name: "other.example", Account: "can"}}})
	for a, want := range map[string]bool{"x@mine.example": false, "x@other.example": true, "X@Other.Example": true, "x@a.b.other.example": true, "x@else.example": false, "x": false} {
		if c.foreign(a, "ada") != want {
			t.Errorf("%s: %v", a, !want)
		}
	}
}

func TestHolder(t *testing.T) {
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:A1B2 0100007F:0019 01 00000000:00000000 00:00000000 00000000  1001        0 22061321 1 ffff 100 0 0 10 0
   1: 0500007F:A1B2 0100007F:0019 01 00000000:00000000 00:00000000 00000000  1002        0 22061322 1 ffff 100 0 0 10 0
   2: 0100007F:A1B3 0100007F:0019 04 00000000:00000000 00:00000000 00000000     0        0 0 1 ffff 100 0 0 10 0
   3: 0000000000000000FFFF00000100007F:A1B4 0000000000000000FFFF00000100007F:0019 01 0:0 00:0 0  1003        0 5 1 ffff 100 0 0 10 0
   4: 00000000000000000000000001000000:A1B5 00000000000000000000000001000000:0019 01 0:0 00:0 0  1004        0 6 1 ffff 100 0 0 10 0
`
	for _, x := range []struct {
		a    string
		port uint16
		uid  int
		ok   bool
	}{{"127.0.0.1", 0xA1B2, 1001, true}, {"127.0.0.5", 0xA1B2, 1002, true}, {"127.0.0.1", 0xA1B3, 0, false}, {"127.0.0.1", 0xA1B4, 1003, true}, {"::1", 0xA1B5, 1004, true}, {"127.0.0.1", 7, 0, false}} {
		if uid, ok := heldBy(table, netip.MustParseAddr(x.a), x.port, 25); uid != x.uid || ok != x.ok {
			t.Errorf("%s port %x: %d, %v", x.a, x.port, uid, ok)
		}
	}
}

type pipe struct {
	io.Reader
	strings.Builder
}

func (p *pipe) Read(b []byte) (int, error) { return p.Reader.Read(b) }

func TestAnswerPolicy(t *testing.T) {
	p := &pipe{Reader: strings.NewReader("request=smtpd_access_policy\nsasl_username=a=b\n\nrequest=x\n\n")}
	var got []string
	err := answerPolicy(p, func() error { return nil }, func(m map[string]string) string { got = append(got, m["request"]+m["sasl_username"]); return "DUNNO" })
	if err != nil || p.String() != "action=DUNNO\n\naction=DUNNO\n\n" || strings.Join(got, "|") != "smtpd_access_policya=b|x" {
		t.Errorf("%v %q %q", err, p.String(), got)
	}
	if err := answerPolicy(&pipe{Reader: strings.NewReader(strings.Repeat("x", 100<<10))}, func() error { return nil }, nil); err == nil {
		t.Error("an endless line is read")
	}
}
