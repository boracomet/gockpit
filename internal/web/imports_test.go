package web_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
)

type importPage struct{ Import *panel.Import }

func (p person) imported(user int64) *panel.Import {
	p.Helper()
	var v importPage
	if code := p.json("GET", "/import?user="+jsonID(user), "", &v); code != 200 {
		p.Fatalf("the page of the import: %d", code)
	}
	return v.Import
}

// upload sends an archive and waits until it was read.
func (p person) upload(query string) {
	p.Helper()
	var d struct{ Task int64 }
	if code := p.json("PUT", "/import/file?name=cpmove-eski.tar.gz"+query, "archive", &d); code != 200 || d.Task == 0 || p.wait(d.Task).State != "done" {
		p.Fatalf("the archive was not taken: %d", code)
	}
}

// An archive of another panel is looked into first and changes nothing. Then a new customer gets everything in it.
func TestImportForNewCustomer(t *testing.T) {
	boss, reseller, customer := enter(t, "bora@panel.example"), enter(t, "ege@ajans.example"), enter(t, "defne@kahve.example")
	boss.upload("")
	i := boss.imported(0)
	if i == nil || i.State != "found" || i.Found.Kind != "cpanel" || i.Suggest != "eski" {
		t.Fatalf("%+v", i)
	}
	own := i.User
	if code, body := boss.get("/import"); code != 200 || !strings.Contains(body, "satis@eski.example") || !strings.Contains(body, `action="/import/give"`) || strings.Contains(body, "$6$") {
		t.Errorf("the page does not show what is in it, or who gets it: %d", code)
	}
	for who, x := range map[string]person{"reseller": reseller, "customer": customer} {
		if code, _ := x.get("/import?user=" + jsonID(own)); code == 200 {
			t.Errorf("the %s sees it", who)
		}
		for _, do := range []string{"give", "start", "drop", "again", "fetch"} {
			if code := x.json("POST", "/import/"+do, `{"user":`+jsonID(own)+`,"all":true,"kind":"sftp","domain":"a.example","email":"a@b.example"}`, nil); code < 400 {
				t.Errorf("the %s may %s", who, do)
			}
		}
		if code := x.json("PUT", "/import/dump?user="+jsonID(own), "x", nil); code < 400 {
			t.Errorf("the %s may send a dump", who)
		}
	}
	if code := customer.json("POST", "/import/give", `{"email":"a@b.example"}`, nil); code != http.StatusForbidden {
		t.Errorf("a customer makes customers: %d", code)
	}

	var d struct {
		Go   string
		Data struct{ ID int64 }
		Show []struct{ Name, Value string }
	}
	if code := boss.json("POST", "/import/give", `{"email":"gonca@gezi.example","name":"Gonca","account":"eski","plan":`+jsonID(customerPlan(t))+`}`, &d); code != 200 || d.Data.ID == 0 || len(d.Show) != 3 || d.Go != "/import?user="+jsonID(d.Data.ID) {
		t.Fatalf("%d %+v", code, d)
	}
	id := d.Data.ID
	if boss.imported(0) != nil {
		t.Error("it is still with the administrator")
	}
	if code, body := boss.get(d.Go); code != 200 || strings.Contains(body, `action="/import/give"`) || !strings.Contains(body, `action="/import/start"`) {
		t.Errorf("the next page is wrong: %d", code)
	}
	boss.send("/import/start", `{"user":`+jsonID(id)+`,"all":true}`)
	if i = boss.imported(id); i.State != "done" || i.Error != nil {
		t.Fatalf("%+v", i)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM sites WHERE user = ? AND domain = 'eski.example'`:                    1,
		`SELECT count(*) FROM databases WHERE user = ? AND name = 'eski_wp'`:                       1,
		`SELECT count(*) FROM mailboxes m JOIN mail_domains d ON d.id = m.domain WHERE d.user = ?`: 2,
	} {
		var n int
		if err := here.Panel.DB.QueryRow(q, id).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, not %d (%v)", q, n, want, err)
		}
	}
	var raw string
	if err := here.Panel.DB.QueryRow(`SELECT records FROM zones WHERE user = ?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var records []struct{ Name, Value, Type string }
	if err := json.Unmarshal([]byte(raw), &records); err != nil {
		t.Fatal(err)
	}
	far, old, servers := 0, 0, 0
	for _, r := range records {
		if r.Name == "uzak" {
			far++
		}
		if r.Value == "192.0.2.77" {
			old++
		}
		if r.Type == "NS" {
			servers++
		}
	}
	if far != 1 || old != 0 || servers < 2 {
		t.Errorf("the domain settings: %s", raw)
	}
	if len(here.Engine.Calls("import.drop")) == 0 {
		t.Error("what was unpacked lies there still")
	}
	boss.send("/import/drop", `{"user":`+jsonID(id)+`}`)
	if boss.imported(id) != nil {
		t.Error("it is still there")
	}
}

func TestImportFiles(t *testing.T) {
	p := enter(t, "ege@ajans.example")
	if code := p.json("POST", "/import/fetch", `{"kind":"sftp","host":"203.0.113.5","login":"a","password":"b"}`, nil); code < 400 {
		t.Errorf("without a domain: %d", code)
	}
	p.send("/import/fetch", `{"kind":"sftp","host":"203.0.113.5","login":"a","password":"gizli-parola","path":"htdocs","domain":"butik.example","server":7}`)
	c := here.Engine.Calls("import.open")
	if s := string(c[len(c)-1].In); !strings.Contains(s, `"guard":true`) {
		t.Error("a reseller reaches into the network of the server")
	}
	if i := p.imported(0); i == nil || i.State != "found" {
		t.Fatalf("%+v", i)
	}
	if code, body := p.get("/import"); code != 200 || !strings.Contains(body, "/import/dump") || strings.Contains(body, "gizli-parola") {
		t.Errorf("the page is wrong: %d", code)
	}
	p.send("/import/drop", `{}`)
}
