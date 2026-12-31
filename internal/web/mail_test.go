package web_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The letters of a mailbox and of a domain go with them, and a new owner of the name starts empty.
func TestMailGoesWithTheMailbox(t *testing.T) {
	p := enter(t, "bora@panel.example")
	cleared := func() string {
		out := ""
		for _, c := range here.Engine.Calls("mail.clear") {
			out += string(c.In) + "\n"
		}
		return out
	}
	if code, body := p.post("/mail", url.Values{"domain": {"mektup.example"}, "user": {"1"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	find := func() (d panel.MailDomain) {
		var v struct {
			Domains []panel.MailDomain `json:"domains"`
		}
		p.json("GET", "/mail", "", &v)
		for _, x := range v.Domains {
			if x.Name == "mektup.example" {
				d = x
			}
		}
		return d
	}
	at := "/mail/" + strconv.FormatInt(find().ID, 10)
	if code, body := p.post(at+"/boxes", url.Values{"name": {"nil"}, "password": {"Mektup-Kutusu-2026"}, "quota": {"100"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	boxes := find().Boxes
	if len(boxes) != 1 {
		t.Fatalf("mailbox not made: %+v", boxes)
	}
	before := strings.Count(cleared(), "nil@mektup.example")
	if code, body := p.post(at+"/boxes/"+strconv.FormatInt(boxes[0].ID, 10)+"/remove", nil); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if n := strings.Count(cleared(), "nil@mektup.example"); before != 1 || n != 2 {
		t.Errorf("cleared %d times before and %d times after: %s", before, n, cleared())
	}
	if code, body := p.post(at+"/remove", url.Values{"confirm": {"mektup.example"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if n := strings.Count(cleared(), `"domains":["mektup.example"]`); n != 2 {
		t.Errorf("the domain was cleared %d times: %s", n, cleared())
	}
}

// Mail or DNS of a domain that somebody else brings here later must not lock the sites below it.
func TestSiteBelowForeignDomain(t *testing.T) {
	defne, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	if code, body := defne.post("/sites", url.Values{"kind": {"static"}, "domain": {"dukkan.carsi.example"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var id int64
	for range 100 {
		var sites []struct {
			ID     int64  `json:"id"`
			Domain string `json:"domain"`
		}
		defne.json("GET", "/sites", "", &sites)
		for _, s := range sites {
			if s.Domain == "dukkan.carsi.example" {
				id = s.ID
			}
		}
		if id != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, body := boss.post("/mail", url.Values{"domain": {"carsi.example"}, "user": {"1"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	at := "/sites/" + strconv.FormatInt(id, 10)
	if code := defne.json("POST", at, `{"cache":true}`, nil); code != 200 {
		t.Errorf("own site cannot be changed: %d", code)
	}
	if code := defne.json("POST", at, `{"aliases":["yeni.carsi.example"]}`, nil); code < 400 {
		t.Error("took a new name below a domain of somebody else")
	}
}

// The pages for phone, computer and DNS, and what the button writes into the zone.
func TestMailNames(t *testing.T) {
	p := enter(t, "bora@panel.example")
	var v struct {
		Domains []panel.MailDomain `json:"domains"`
	}
	p.json("GET", "/mail", "", &v)
	at := ""
	for _, d := range v.Domains {
		if d.Name == "kahve.example" {
			at = "/mail/" + strconv.FormatInt(d.ID, 10)
		}
	}
	for path, want := range map[string]string{"/setup": "https://webmail.kahve.example/setup", "/dns": "autodiscover"} {
		if code, body := p.get(at + path); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d, %q is missing", path, code, want)
		}
	}
	zone := func() (records []core.Record) {
		var z struct {
			Zones []panel.Zone `json:"zones"`
		}
		p.json("GET", "/dns", "", &z)
		for _, x := range z.Zones {
			if x.Name == "kahve.example" {
				records = x.Records
			}
		}
		return records
	}
	count := func(name, kind string) (n int) {
		for _, r := range zone() {
			if r.Name == name && r.Type == kind {
				n++
			}
		}
		return n
	}
	mail := count("mail", "A")
	for range 2 { // pressing twice changes nothing
		if code, body := p.post(at+"/records", nil); code != 200 {
			t.Fatalf("%d %s", code, body)
		}
	}
	if mail == 0 || count("mail", "A") != mail {
		t.Errorf("the address of mail. was changed: %d, before %d", count("mail", "A"), mail)
	}
	for name, kind := range map[string]string{"webmail": "A", "autoconfig": "A", "_imaps._tcp": "SRV", "@": "MX", "_dmarc": "TXT"} {
		if n := count(name, kind); n != 1 {
			t.Errorf("%s %s is there %d times", name, kind, n)
		}
	}
	if code, _ := enter(t, "kaan@yazilim.example").get(at + "/dns"); code != 404 && code != 403 {
		t.Errorf("a stranger reads the mail page: %d", code)
	}
}
