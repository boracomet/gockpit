package web_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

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
