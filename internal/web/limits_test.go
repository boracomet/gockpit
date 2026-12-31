package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
)

// Disk operations and disk speed: they are kept, too little is refused, a reseller cannot give more than there is, and
// packages from before these limits existed stay open.
func TestDiskLimits(t *testing.T) {
	boss := enter(t, "bora@panel.example")
	find := func(p person, name string) panel.Plan {
		t.Helper()
		var v struct{ Plans []panel.Plan }
		p.json("GET", "/plans", "", &v)
		for _, x := range v.Plans {
			if x.Name == name {
				return x
			}
		}
		t.Fatalf("no package %s", name)
		return panel.Plan{}
	}
	form := url.Values{"name": {"Yavas"}, "role": {"customer"}, "iops": {"500"}, "io": {"20"}, "ram": {"1"}}
	if code, body := boss.post("/plans", form); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if l := find(boss, "Yavas").Limits; l.IOPS != 500 || l.IO != 20 || l.CPU != -1 {
		t.Errorf("kept %+v", l)
	}
	for k, v := range map[string]string{"iops": "10", "io": "0"} {
		form := url.Values{"name": {"Hic"}, "role": {"customer"}, k: {v}}
		if code, _ := boss.post("/plans", form); code != 422 && code != 400 {
			t.Errorf("%s = %s went through: %d", k, v, code)
		}
	}
	if _, err := here.Panel.DB.ExecContext(context.Background(), `INSERT INTO plans (owner, role, name, limits) SELECT id, 'customer', 'Eski', '{"domains":3,"ram":512}' FROM users WHERE role = 'admin' LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	if l := find(boss, "Eski").Limits; l.IOPS != -1 || l.IO != -1 || l.Traffic != -1 || l.Targets != -1 || l.RAM != 512 {
		t.Errorf("an old package reads as %+v", l)
	}
	if _, body := boss.get("/plans"); !strings.Contains(body, "500 IOPS") || !strings.Contains(body, "20 MB/s") {
		t.Error("the page does not show the limits")
	}

	// A reseller with 500 may give 500 to each customer, but not more and not everything.
	ctx, db := context.Background(), here.Panel.DB
	var ege int64
	var before string
	if err := db.QueryRowContext(ctx, `SELECT id, limits FROM users WHERE email = 'ege@ajans.example'`).Scan(&ege, &before); err != nil {
		t.Fatal(err)
	}
	var limits map[string]any // by hand, because SQLite and PostgreSQL have different words for it
	if err := json.Unmarshal([]byte(before), &limits); err != nil {
		t.Fatal(err)
	}
	limits["iops"] = 500
	after, _ := json.Marshal(limits)
	if _, err := db.ExecContext(ctx, `UPDATE users SET limits = ? WHERE id = ?`, string(after), ege); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(ctx, `UPDATE users SET limits = ? WHERE id = ?`, before, ege) //nolint:errcheck
	seller := enter(t, "ege@ajans.example")
	for i, x := range []struct {
		iops string
		ok   bool
	}{{"500", true}, {"500", true}, {"600", false}, {"", false}} {
		name := "Paket" + string(rune('a'+i))
		if code, body := seller.post("/plans", url.Values{"name": {name}, "role": {"customer"}, "iops": {x.iops}, "io": {"50"}, "traffic": {"1"}, "domains": {"0"}, "disk": {"0"}, "ram": {"0.1"}, "databases": {"0"}, "mailboxes": {"0"}, "ftp": {"0"}, "targets": {"0"}}); code != 200 {
			t.Fatalf("%d %s", code, body)
		}
		in := `{"role":"customer","email":"` + strings.ToLower(name) + `@ajans.example","name":"` + name + `","account":"` + strings.ToLower(name) + `","password":"Sincap-Ucak-Bulut-26","plan":` + jsonID(find(seller, name).ID) + `}`
		var out map[string]any
		if code := seller.json("POST", "/customers", in, &out); (code < 400) != x.ok {
			t.Errorf("iops %q: %d %v", x.iops, code, out)
		}
	}
}

func TestReadLimit(t *testing.T) {
	at := func(key string) panel.Field {
		for _, f := range panel.Fields {
			if f.Key == key {
				return f
			}
		}
		t.Fatal(key)
		return panel.Field{}
	}
	for _, x := range []struct {
		key, in string
		want    int
		bad     bool
	}{{"disk", "10G", 10240, false}, {"disk", "1.5gb", 1536, false}, {"ram", "512M", 512, false}, {"ram", "512", 512, false}, {"iops", "500", 500, false}, {"iops", "off", -1, false}, {"iops", "", -1, false}, {"iops", "5G", 0, true}, {"io", "fast", 0, true}, {"cpu", "-5", 0, true}} {
		got, err := at(x.key).Read(x.in)
		if (err != nil) != x.bad || err == nil && got != x.want {
			t.Errorf("%s %q: %d %v", x.key, x.in, got, err)
		}
	}
}
