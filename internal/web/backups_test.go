package web_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// send makes a request that has to work, and waits for the task it starts.
func (p person) send(path, in string) (d struct {
	Task int64
	Data struct{ ID int64 }
}) {
	p.Helper()
	var raw json.RawMessage
	if code := p.json("POST", path, in, &raw); code != 200 {
		p.Fatalf("%s: %d %s", path, code, raw)
	}
	_ = json.Unmarshal(raw, &d)
	if d.Task != 0 {
		if t := p.wait(d.Task); t.State != "done" {
			p.Fatalf("%s: %s", path, t.Log)
		}
	}
	return d
}

func (p person) wait(id int64) (t panel.Task) {
	p.Helper()
	for range 500 {
		p.json("GET", "/tasks/"+jsonID(id), "", &t)
		if t.State != "running" {
			return t
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.Fatalf("task %d does not end: %s", id, t.Log)
	return t
}

type saved struct {
	Vault   panel.Vault
	Backups []panel.Snap
}

func (p person) backups(user int64) (s saved) {
	p.Helper()
	p.json("GET", "/backups?user="+jsonID(user), "", &s)
	if len(s.Backups) == 0 {
		p.Fatal("there is no backup")
	}
	return s
}

func (s saved) newest() string {
	return fmt.Sprintf("/backups/of/%d/%d/%s", s.Vault.ID, s.Backups[0].Place, s.Backups[0].ID)
}

// A deleted account comes back with everything the panel knows about it, even if the domain above its site belongs to
// somebody else by now.
func TestAccountComesBack(t *testing.T) {
	p := enter(t, "bora@panel.example")
	var plan int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'customer' ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	id := p.send("/customers", `{"role":"customer","email":"ada@liman.example","name":"Ada","account":"ada","password":"`+stand.Password+`","plan":`+jsonID(plan)+`}`).Data.ID
	who := jsonID(id)
	p.send("/sites", `{"user":`+who+`,"domain":"dukkan.liman.example","kind":"static"}`)
	var site int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM sites WHERE user = ?`, id).Scan(&site); err != nil {
		t.Fatal(err)
	}
	p.send("/sites/"+jsonID(site)+"/watch", `{"every":5,"path":"/kahve"}`)
	p.send("/dns", `{"user":`+who+`,"domain":"ada.example"}`)
	p.send("/mail", `{"user":`+who+`,"domain":"ada.example"}`)
	p.send("/backups", `{"user":`+who+`}`)
	s := p.backups(id)
	p.send("/customers/"+who+"/remove", `{"confirm":"ada"}`)
	if code, _ := p.get("/customers/" + who); code == 200 {
		t.Fatal("the account is still there")
	}
	p.send("/dns", `{"user":1,"domain":"liman.example"}`)

	ege := enter(t, "ege@ajans.example")
	if code := ege.json("POST", s.newest()+"/restore", `{"all":true}`, nil); code == 200 {
		t.Fatal("a reseller brought back an account of somebody else")
	}
	cleared := func() (n int) {
		for _, c := range here.Engine.Calls("mail.clear") {
			if strings.Contains(string(c.In), "ada.example") {
				n++
			}
		}
		return n
	}
	n := cleared()
	p.send(s.newest()+"/restore", `{"all":true}`)
	if cleared() != n+1 {
		t.Error("the mail of an earlier owner would lie in the new mailboxes")
	}
	var there struct{ People []panel.User }
	p.json("GET", "/customers", "", &there)
	id = 0
	for _, x := range there.People {
		if x.Email == "ada@liman.example" {
			id = x.ID
		}
	}
	if id == 0 {
		t.Fatal("the person is not back")
	}
	count := func(q string) (n int) {
		if err := here.Panel.DB.QueryRow(q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for what, q := range map[string]string{"site": `SELECT count(*) FROM sites WHERE user = ? AND domain = 'dukkan.liman.example'`, "zone": `SELECT count(*) FROM zones WHERE user = ? AND name = 'ada.example'`,
		"mail": `SELECT count(*) FROM mail_domains WHERE user = ? AND name = 'ada.example'`, "vault": `SELECT count(*) FROM vaults WHERE user = ? AND gone = 0`,
		"watch": `SELECT count(*) FROM watches w JOIN sites s ON s.id = w.site WHERE s.user = ? AND w.every = 5 AND w.path = '/kahve'`} {
		if n := count(q); n != 1 {
			t.Errorf("%s: %d", what, n)
		}
	}
	if code, _ := enter(t, "ada@liman.example").get("/"); code != 200 {
		t.Errorf("the old password does not work: %d", code)
	}

	// The customer may not take a name below a domain that is not theirs, not even out of an own backup.
	p.send("/backups", `{"user":`+jsonID(id)+`}`)
	s = p.backups(id)
	var sites []panel.Site
	p.json("GET", "/sites", "", &sites)
	for _, x := range sites {
		if x.Domain == "dukkan.liman.example" {
			p.send("/sites/"+jsonID(x.ID)+"/remove", `{"confirm":"dukkan.liman.example"}`)
		}
	}
	ada := enter(t, "ada@liman.example")
	var d struct{ Task int64 }
	ada.json("POST", s.newest()+"/restore", `{"all":true}`, &d)
	if x := ada.wait(d.Task); x.State != "failed" || !strings.Contains(x.Log, "liman.example") {
		t.Errorf("a customer took a name back that belongs to somebody else: %s %s", x.State, x.Log)
	}
}
