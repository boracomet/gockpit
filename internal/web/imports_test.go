package web_test

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
)

type importPage struct{ Import panel.Import }

// An archive of another panel is looked into first and changes nothing. Then a new customer gets everything in it, with
// the name servers of this panel.
func TestImport(t *testing.T) {
	p, reseller, customer := enter(t, "bora@panel.example"), enter(t, "ege@ajans.example"), enter(t, "defne@kahve.example")
	at := "/imports/" + jsonID(p.send("/imports", `{}`).Data.ID)
	var d struct{ Task int64 }
	if code := p.json("PUT", at+"/archive", "archive", &d); code != 200 || d.Task == 0 || p.wait(d.Task).State != "done" {
		t.Fatalf("the archive was not taken: %d", code)
	}
	if code := p.json("PUT", at+"/archive", "archive", nil); code != 409 {
		t.Errorf("a second archive: %d", code)
	}
	var v importPage
	p.json("GET", at, "", &v)
	if v.Import.State != "ready" || v.Import.Found.Kind != "cpanel" || v.Import.User != 0 {
		t.Fatalf("%+v", v.Import)
	}
	if code, body := p.get(at); code != 200 || !strings.Contains(body, "bilgi@gezi.example") || !strings.Contains(body, "haber@gezi.example") {
		t.Errorf("the page does not show what is in it: %d", code)
	}
	for who, x := range map[string]person{"reseller": reseller, "customer": customer} {
		if code, _ := x.get(at); code == 200 {
			t.Errorf("the %s sees it", who)
		}
		for _, do := range []string{"take", "remove", "look", "fetch"} {
			if code := x.json("POST", at+"/"+do, `{"user":1,"domain":"a.example"}`, nil); code == 200 {
				t.Errorf("the %s may %s", who, do)
			}
		}
		if code := x.json("PUT", at+"/dump", "x", nil); code == 200 {
			t.Errorf("the %s may send a dump", who)
		}
	}
	if code := customer.json("POST", "/imports", `{}`, nil); code == 200 {
		t.Error("a customer may import")
	}
	var plan int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'customer' ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	p.send(at+"/take", `{"email":"gonca@gezi.example","name":"Gonca","plan":`+jsonID(plan)+`}`)
	p.json("GET", at, "", &v)
	if v.Import.State != "done" || v.Import.User == 0 || v.Import.Error != nil {
		t.Fatalf("%+v", v.Import)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM sites WHERE user = ? AND domain = 'gezi.example'`:                                              1,
		`SELECT count(*) FROM databases WHERE user = ? AND name LIKE '%\_wp' ESCAPE '\'`:                                     1,
		`SELECT count(*) FROM mailboxes m JOIN mail_domains d ON d.id = m.domain WHERE d.user = ?`:                           1,
		`SELECT count(*) FROM zones z, json_each(z.records) r WHERE z.user = ? AND r.value ->> 'value' = 'ns1.eski.example'`: 0,
		`SELECT count(*) FROM zones z, json_each(z.records) r WHERE z.user = ? AND r.value ->> 'name' = 'blog'`:              1,
		`SELECT count(*) FROM zones z, json_each(z.records) r WHERE z.user = ? AND r.value ->> 'value' = '192.0.2.44'`:       0,
		`SELECT count(*) > 1 FROM zones z, json_each(z.records) r WHERE z.user = ? AND r.value ->> 'type' = 'NS'`:            1,
		`SELECT count(*) FROM zones z, json_each(z.records) r WHERE z.user = ? AND r.value ->> 'name' = '_dmarc'`:            1,
	} {
		var n int
		if err := here.Panel.DB.QueryRow(q, v.Import.User).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, not %d (%v)", q, n, want, err)
		}
	}
	if len(here.Engine.Calls("import.drop")) == 0 {
		t.Error("what was unpacked lies there still")
	}
	p.send(at+"/remove", `{}`)
	if code, _ := p.get(at); code != 404 {
		t.Errorf("it is still there: %d", code)
	}
}

func TestImportFiles(t *testing.T) {
	p := enter(t, "ege@ajans.example")
	at := "/imports/" + jsonID(p.send("/imports", `{}`).Data.ID)
	if code := p.json("POST", at+"/fetch", `{"kind":"sftp","host":"203.0.113.5","user":"a","password":"b"}`, nil); code != 400 && code != 422 {
		t.Errorf("without a domain: %d", code)
	}
	p.send(at+"/fetch", `{"kind":"sftp","host":"203.0.113.5","user":"a","password":"gizli-parola","domain":"butik.example","private":true}`)
	c := here.Engine.Calls("import.fetch")
	if s := string(c[len(c)-1].In); strings.Contains(s, `"private":true`) {
		t.Error("a reseller reaches into the network of the server")
	}
	var v importPage
	p.json("GET", at, "", &v)
	if v.Import.State != "ready" || v.Import.Title() != "butik.example" {
		t.Fatalf("%+v", v.Import)
	}
	if code, body := p.get(at); code != 200 || !strings.Contains(body, at+"/dump") || strings.Contains(body, "gizli-parola") {
		t.Errorf("the page is wrong: %d", code)
	}
	p.send(at+"/remove", `{}`)
}
