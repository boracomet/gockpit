package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// box finds info@kahve.example and the address of its page.
func box(p person) (b panel.Mailbox, at string) {
	var v struct {
		Domains []panel.MailDomain `json:"domains"`
	}
	p.json("GET", "/mail", "", &v)
	for _, d := range v.Domains {
		for _, b := range d.Boxes {
			if b.Address == "info@kahve.example" {
				return b, "/mail/" + strconv.FormatInt(d.ID, 10) + "/boxes/" + strconv.FormatInt(b.ID, 10)
			}
		}
	}
	p.Fatal("info@kahve.example is not there")
	return b, ""
}

// lastMail is what the server was told last about info@kahve.example.
func lastMail(t *testing.T) (b core.Mailbox) {
	t.Helper()
	calls := here.Engine.Calls("mail.apply")
	var m core.MailState
	if err := json.Unmarshal(calls[len(calls)-1].In, &m); err != nil {
		t.Fatal(err)
	}
	for _, x := range m.Boxes {
		if x.Address == "info@kahve.example" {
			return x
		}
	}
	t.Fatal("the server was not told about info@kahve.example")
	return b
}

// The owner of a mailbox gets in with its password and reaches this mailbox, nothing else.
func TestOwnerOfAMailbox(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	p := person{t, &http.Client{Jar: jar}}
	if _, body := p.get("/mailbox"); !strings.Contains(body, `action="/mailbox/login"`) {
		t.Fatal("no page to sign in")
	}
	if code, body := p.post("/mailbox/login", url.Values{"address": {"info@kahve.example"}, "password": {"Yanlis-Parola-1"}}); code != 401 || strings.Contains(body, "/mailbox/away") {
		t.Fatalf("a wrong password: %d", code)
	}
	if code, body := p.post("/mailbox/login", url.Values{"address": {"info@kahve.example"}, "password": {stand.Password}}); code != 200 || !strings.Contains(body, `action="/mailbox/away"`) {
		t.Fatalf("the owner does not get in: %d %s", code, body)
	}
	for _, path := range []string{"/", "/mail", "/account"} {
		if _, body := p.get(path); !strings.Contains(body, `action="/login"`) {
			t.Errorf("%s opens for the owner of a mailbox", path)
		}
	}
	if code := p.json("POST", "/mailbox/away", `{"on":true,"text":"Tatildeyim","subject":"Yokum","from":"2026-12-31","until":"2027-01-05"}`, nil); code != 200 {
		t.Fatalf("away: %d", code)
	}
	if b := lastMail(t); b.Reply != "Tatildeyim" || b.Subject != "Yokum" || b.Rules.Until != "2027-01-05" {
		t.Errorf("the server heard %+v", b)
	}
	if code := p.json("POST", "/mailbox/away", `{"on":true,"text":"x","from":"2027-02-01","until":"2027-01-05"}`, nil); code != 400 && code != 422 {
		t.Errorf("an end before the start: %d", code)
	}
	if code := p.json("POST", "/mailbox/away", `{"on":false,"text":"Tatildeyim"}`, nil); code != 200 || lastMail(t).Reply != "" {
		t.Errorf("the answer does not end: %d", code)
	}
	if _, body := p.get("/mailbox"); !strings.Contains(body, "Tatildeyim") {
		t.Error("the text is lost when the answer is off")
	}
	if code := p.json("POST", "/mailbox/password", `{"old":"Yanlis-Parola-1","password":"Baska-Parola-2026"}`, nil); code < 400 {
		t.Errorf("a new password without the old one: %d", code)
	}
	if code := p.json("POST", "/mailbox/size", `{"quota":99999}`, nil); code != 404 && code != 405 {
		t.Errorf("the owner changes the size: %d", code)
	}
	if code := p.json("POST", "/mailbox/password", `{"old":"`+stand.Password+`","password":"Baska-Parola-2026"}`, nil); code != 200 {
		t.Errorf("the owner cannot change the password: %d", code)
	}
	if _, body := p.post("/mailbox/logout", nil); !strings.Contains(body, `action="/mailbox/login"`) {
		t.Error("signing out does not end it")
	}
	if code := p.json("GET", "/mailbox", "", nil); code != 401 {
		t.Errorf("still signed in: %d", code)
	}
	// Whoever comes from mail in the browser gets in with a note that the server knows.
	if _, body := p.get("/mailbox/in?server=1&code=x"); !strings.Contains(body, "info@kahve.example") {
		t.Error("the way from mail in the browser does not work")
	}
}

// A mailbox opens without its password for whoever looks after it, and for nobody else.
func TestOpenMail(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	_, at := box(p)
	var v struct {
		URL string `json:"url"`
	}
	if code := p.json("GET", at+"/open", "", &v); code != 200 || !strings.HasPrefix(v.URL, "https://webmail.kahve.example/?_task=login&_ticket=") {
		t.Errorf("%d %q", code, v.URL)
	}
	k := enter(t, "kaan@yazilim.example")
	before := len(here.Engine.Calls("mail.ticket"))
	for _, path := range []string{"", "/open"} {
		if code := k.json("GET", at+path, "", nil); code != 403 && code != 404 {
			t.Errorf("a stranger opens %s: %d", path, code)
		}
	}
	for path, in := range map[string]string{"/password": `{"password":"Baska-Parola-2026"}`, "/away": `{"on":true,"text":"x"}`, "/size": `{"quota":1}`} {
		if code := k.json("POST", at+path, in, nil); code != 403 && code != 404 {
			t.Errorf("a stranger changes %s: %d", path, code)
		}
	}
	if len(here.Engine.Calls("mail.ticket")) != before {
		t.Error("a stranger got a ticket")
	}
}
