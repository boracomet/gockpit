package web_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func stateOf(t *testing.T) (m core.MailState) {
	t.Helper()
	calls := here.Engine.Calls("mail.apply")
	if err := json.Unmarshal(calls[len(calls)-1].In, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The password for another server reaches the mail server and nothing else, and only goes to the place it was typed for.
func TestSendThroughAnother(t *testing.T) {
	defne, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	_, at := box(defne)
	domain := at[:strings.Index(at, "/boxes/")]
	ways := func() core.MailOut {
		for _, d := range stateOf(t).Domains {
			if d.Name == "kahve.example" {
				return d.Ways.Out
			}
		}
		return core.MailOut{}
	}
	if code := defne.json("POST", domain+"/out", `{"host":"smtp.example.com","port":587,"user":"kahve","password":"Gizli-Anahtar-7"}`, nil); code != 200 {
		t.Fatalf("saving: %d", code)
	}
	if o := ways(); o.Password != "Gizli-Anahtar-7" || o.Host != "smtp.example.com" {
		t.Errorf("the server got %+v", o)
	}
	for _, p := range []string{domain + "/ways", "/mail"} {
		if _, body := defne.get(p); strings.Contains(body, "Gizli-Anahtar") {
			t.Errorf("%s shows the password", p)
		}
		var raw json.RawMessage
		if defne.json("GET", p, "", &raw); strings.Contains(string(raw), "Gizli-Anahtar") || strings.Contains(string(raw), "v1.") {
			t.Errorf("%s shows the password", p)
		}
	}
	var kept string
	if err := here.Panel.DB.QueryRow(`SELECT settings FROM mail_domains WHERE name = 'kahve.example'`).Scan(&kept); err != nil || strings.Contains(kept, "Gizli-Anahtar") {
		t.Errorf("the database holds it open: %s, %v", kept, err)
	}
	// Without a new password the old one stays, but it does not go to another server.
	if code := defne.json("POST", domain+"/out", `{"host":"smtp.example.com","port":465,"user":"kahve","password":""}`, nil); code != 200 || ways().Password != "Gizli-Anahtar-7" || ways().Port != 465 {
		t.Errorf("another port: %d, %+v", code, ways())
	}
	if code := defne.json("POST", domain+"/out", `{"host":"smtp.evil.example","port":465,"user":"kahve","password":""}`, nil); code < 400 {
		t.Error("the password went to another server")
	}
	if code := defne.json("POST", domain+"/out", `{"host":""}`, nil); code != 200 || ways().Set() {
		t.Errorf("turning it off: %d, %+v", code, ways())
	}
	if code := defne.json("POST", "/servers/1/out", `{"host":"smtp.example.com","user":"a","password":"b"}`, nil); code < 400 {
		t.Error("a customer changes the way of the whole server")
	}
	if code := boss.json("POST", "/servers/1/out", `{"host":"smtp.example.com","port":587,"user":"a","password":"Gizli-Anahtar-8"}`, nil); code != 200 || stateOf(t).Out.Password != "Gizli-Anahtar-8" {
		t.Errorf("the whole server: %d, %+v", code, stateOf(t).Out)
	}
	if _, body := boss.get("/servers/1/mail"); strings.Contains(body, "Gizli-Anahtar") || !strings.Contains(body, "smtp.example.com") {
		t.Error("the page of the server is wrong")
	}
	if _, body := defne.get(domain + "/ways"); !strings.Contains(body, "smtp.example.com") {
		t.Error("the way of the server is not on the page of the domain")
	}
	if code := boss.json("POST", "/servers/1/out", `{"host":""}`, nil); code != 200 || stateOf(t).Out.Set() {
		t.Errorf("turning it off: %d", code)
	}
}

func TestWhereAndCopy(t *testing.T) {
	defne, kaan := enter(t, "defne@kahve.example"), enter(t, "kaan@yazilim.example")
	_, at := box(defne)
	domain := at[:strings.Index(at, "/boxes/")]
	for in, want := range map[string]int{`{"where":"moon"}`: 422, `{"where":"spare","main":"a b"}`: 422, `{"where":"spare","main":"mx.example.com"}`: 422, `{"where":"elsewhere"}`: 200} {
		if code := defne.json("POST", domain+"/ways", in, nil); code != want {
			t.Errorf("%s: %d", in, code)
		}
	}
	if code := defne.json("POST", domain+"/ways", `{"where":"spare"}`, nil); code != 200 {
		t.Error(code)
	}
	if boss := enter(t, "bora@panel.example"); boss.json("POST", domain+"/ways", `{"where":"spare","main":"mx.example.com"}`, nil) != 200 {
		t.Error("an administrator may name the main server")
	}
	if code := defne.json("POST", domain+"/ways", `{"where":"spare"}`, nil); code != 200 {
		t.Error(code)
	}
	var v struct {
		Records []core.Record `json:"records"`
	}
	defne.json("GET", domain+"/dns", "", &v)
	for _, r := range v.Records {
		if r.Type == "MX" && r.Prio != 20 || r.Type == "TXT" && strings.HasPrefix(r.Value, "v=spf1") {
			t.Errorf("a spare server wants %+v", r)
		}
	}
	if defne.json("POST", domain+"/ways", `{"where":"elsewhere"}`, nil); true {
		v.Records = nil
		defne.json("GET", domain+"/dns", "", &v)
		for _, r := range v.Records {
			if r.Type == "MX" {
				t.Errorf("mail elsewhere wants %+v", r)
			}
		}
	}
	if code := defne.json("POST", domain+"/copy", `{"copy":"arsiv@kahve.example"}`, nil); code != 200 {
		t.Error(code)
	}
	if w := stateOf(t).Domains; w[0].Ways.Copy != "arsiv@kahve.example" && w[len(w)-1].Ways.Copy != "arsiv@kahve.example" {
		t.Errorf("%+v", w)
	}
	for _, p := range []string{"/ways", "/copy", "/out", "/import", "/boxes/1/fetch", "/boxes/1/empty"} {
		if code := kaan.json("POST", domain+p, `{}`, nil); code != 403 && code != 404 {
			t.Errorf("somebody else uses %s: %d", p, code)
		}
	}
	defne.json("POST", domain+"/ways", `{"where":""}`, nil)
	defne.json("POST", domain+"/copy", `{"copy":""}`, nil)
}

func TestImportMailboxes(t *testing.T) {
	defne := enter(t, "defne@kahve.example")
	_, at := box(defne)
	domain := at[:strings.Index(at, "/boxes/")]
	send := func(list string) (int, []panel.NewMailbox) {
		in, _ := json.Marshal(map[string]string{"list": list})
		var d struct {
			Data []panel.NewMailbox `json:"data"`
		}
		return defne.json("POST", domain+"/import", string(in), &d), d.Data
	}
	n := len(stateOf(t).Boxes)
	if code, _ := send("yeni1;Uzun-Parola-2026;2048\ninfo;Uzun-Parola-2026"); code != 422 || len(stateOf(t).Boxes) != n {
		t.Errorf("a list with an address that is there: %d", code)
	}
	if code, _ := send("yeni1;123"); code != 422 {
		t.Errorf("a weak password: %d", code)
	}
	code, made := send("adres;kota\nyeni1;2048\nyeni2@kahve.example;")
	if code != 200 || len(made) != 2 || len(made[0].Password) < 12 || made[1].Address != "yeni2@kahve.example" {
		t.Fatalf("%d, %+v", code, made)
	}
	for _, b := range stateOf(t).Boxes {
		if b.Address == "yeni1@kahve.example" && b.Quota != 2048 {
			t.Errorf("%+v", b)
		}
	}
	if len(stateOf(t).Boxes) != n+2 {
		t.Error("the server did not get them")
	}
}

func TestFetchAndEmpty(t *testing.T) {
	defne, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	b, at := box(defne)
	if code := defne.json("POST", at+"/fetch", `{"host":"imap.old.example"}`, nil); code != 422 {
		t.Errorf("without a password: %d", code)
	}
	ask := func(p person) (f core.MailFetch) {
		var d struct {
			Task int64 `json:"task"`
		}
		if code := p.json("POST", at+"/fetch", `{"host":"imap.old.example","password":"Eski-Parola","address":"else@kahve.example","inside":true}`, &d); code != 200 || d.Task == 0 {
			t.Fatalf("%d, task %d", code, d.Task)
		}
		here.Panel.Wait(10 * time.Second)
		calls := here.Engine.Calls("mail.fetch")
		if err := json.Unmarshal(calls[len(calls)-1].In, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	if f := ask(defne); f.Address != b.Address || f.Inside || f.User != b.Address || f.Port != 993 {
		t.Errorf("a customer: %+v", f)
	}
	if f := ask(boss); !f.Inside {
		t.Error("an administrator may use a server in the own network")
	}
	var log string
	if err := here.Panel.DB.QueryRow(`SELECT string_agg(title || log || link, ' ') FROM tasks`).Scan(&log); err != nil || strings.Contains(log, "Eski-Parola") || !strings.Contains(log, "1240") {
		t.Errorf("the task: %.300s, %v", log, err)
	}
	if code := defne.json("POST", at+"/empty", `{"what":"old","days":30}`, nil); code != 200 {
		t.Error(code)
	}
}
