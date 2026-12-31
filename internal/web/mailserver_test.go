package web_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// Whoever has a mail domain finds its letters, and nobody else's.
func TestTraceOfADomain(t *testing.T) {
	defne, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	_, at := box(defne)
	domain := at[:strings.Index(at, "/boxes/")]
	asked := func() (q engine.TraceQuery) {
		calls := here.Engine.Calls("mail.trace")
		if err := json.Unmarshal(calls[len(calls)-1].In, &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	if code, body := defne.get(domain + "/trace?who=info&day="); code != 200 || !strings.Contains(body, "satis@tedarik.example") {
		t.Errorf("her letters: %d", code)
	}
	if q := asked(); !slices.Equal(q.Only, []string{"kahve.example"}) || q.Who != "info" || q.From == 0 {
		t.Errorf("the server was asked %+v", q)
	}
	if code, body := defne.get(domain + "/trace?who=info&day=gestern"); code != 200 || strings.Contains(body, "satis@tedarik.example") || !strings.Contains(body, "2026-12-31") {
		t.Errorf("a wrong day: %d", code)
	}
	for _, p := range []string{"/servers/1/trace?who=a", "/servers/1/sending", "/servers/1/mail"} {
		if code, _ := defne.get(p); code != 403 && code != 404 {
			t.Errorf("a customer opens %s: %d", p, code)
		}
	}
	if code := defne.json("POST", "/servers/1/sending/release", `{"key":"box:info@kahve.example"}`, nil); code < 400 {
		t.Error("a customer lets a stopped mailbox send again")
	}
	if boss.get("/servers/1/trace?who=kahve"); len(asked().Only) != 0 {
		t.Error("the administrator does not see everything")
	}
	kaan := enter(t, "kaan@yazilim.example")
	if code, _ := kaan.get(domain + "/trace?who=info"); code != 403 && code != 404 {
		t.Errorf("somebody else sees the letters of kahve.example: %d", code)
	}
}

// A limit belongs to an address, and goes with it.
func TestLimitGoesWithTheMailbox(t *testing.T) {
	defne, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	_, at := box(defne)
	domain := at[:strings.Index(at, "/boxes/")]
	last := func() (m core.MailState) {
		calls := here.Engine.Calls("mail.apply")
		if err := json.Unmarshal(calls[len(calls)-1].In, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if code := defne.json("POST", domain+"/boxes", `{"name":"gecici","password":"Gecici-Parola-2026"}`, nil); code != 200 {
		t.Fatalf("new mailbox: %d", code)
	}
	if code := boss.json("POST", "/servers/1/sending/limit", `{"key":"box:gecici@kahve.example","limit":5000}`, nil); code != 200 {
		t.Fatalf("limit: %d", code)
	}
	if m := last(); m.Limits.Of("box:gecici@kahve.example") != 5000 || m.Limits.Of("box:info@kahve.example") != core.BoxLimit {
		t.Errorf("limits: %+v", m.Limits)
	}
	if i := slices.IndexFunc(last().Domains, func(d core.MailDomain) bool { return d.Name == "kahve.example" }); i < 0 || last().Domains[i].Account == "" {
		t.Error("the server does not know whose domain it is")
	}
	for _, bad := range []string{`{"key":"box:x\ny","limit":5}`, `{"key":"planet:x","limit":5}`, `{"key":"box:a@b.example","limit":-7}`} {
		if code := boss.json("POST", "/servers/1/sending/limit", bad, nil); code < 400 {
			t.Errorf("%s was taken", bad)
		}
	}
	var v struct {
		Domain struct {
			Boxes []struct {
				ID      json.Number `json:"id"`
				Address string      `json:"address"`
			} `json:"boxes"`
		} `json:"domain"`
	}
	defne.json("GET", domain, "", &v)
	for _, b := range v.Domain.Boxes {
		if b.Address == "gecici@kahve.example" {
			defne.json("POST", domain+"/boxes/"+b.ID.String()+"/remove", `{}`, nil)
		}
	}
	if code := defne.json("POST", domain+"/boxes", `{"name":"gecici","password":"Gecici-Parola-2026"}`, nil); code != 200 {
		t.Fatalf("mailbox again: %d", code)
	}
	if n := last().Limits.Of("box:gecici@kahve.example"); n != core.BoxLimit {
		t.Errorf("a new mailbox starts with the limit of the old one: %d", n)
	}
}

// A stopped sender is told about once: to the administrators and to its owner.
func TestStoppedSenderIsTold(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	count := func() (n int) {
		if err := here.Panel.DB.QueryRow(`SELECT count(*) FROM letters WHERE mark LIKE 'held:%info@kahve.example%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	asked := func() int { return len(here.Engine.Calls("mail.sending")) }
	for range 2 { // the second round finds the same and says nothing
		round, stop := context.WithCancel(ctx)
		done, before := make(chan struct{}), asked()
		go func() { here.Panel.Tend(round); close(done) }()
		for (asked() == before || count() < 2) && ctx.Err() == nil {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond) // time to write one letter too many
		stop()
		<-done
	}
	if n := count(); n != 2 {
		t.Errorf("%d letters, not one for the administrator and one for the owner", n)
	}
}
