package web_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

type placesPage struct{ Places, Others []panel.Depot }

func (p person) place(name string) panel.Depot {
	p.Helper()
	var all placesPage
	p.json("GET", "/backups/places", "", &all)
	for _, x := range append(all.Places, all.Others...) {
		if x.Name == name {
			return x
		}
	}
	p.Fatalf("there is no place %q: %+v", name, all)
	return panel.Depot{}
}

// at is the address of the newest own backup at a place.
func (p person) at(place int64) string {
	p.Helper()
	var s saved
	p.json("GET", "/backups", "", &s)
	for _, x := range s.Backups {
		if x.Place == place {
			return "/backups/of/" + jsonID(s.Vault.ID) + "/" + jsonID(place) + "/" + x.ID
		}
	}
	p.Fatalf("there is no backup at place %d", place)
	return ""
}

// Everybody has own places, uses those from above, and learns nothing about them but their names.
func TestOwnPlaces(t *testing.T) {
	boss := enter(t, "bora@panel.example")
	var plan int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'reseller' ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	sahil := boss.send("/customers", `{"role":"reseller","email":"sahil@bayi.example","name":"Sahil","account":"sahil","password":"`+stand.Password+`","plan":`+jsonID(plan)+`}`).Data.ID
	seller := enter(t, "sahil@bayi.example")
	if code, body := seller.post("/plans", url.Values{"name": {"Kum"}, "domains": {"2"}, "disk": {"1"}, "ram": {"0.1"}, "cpu": {"50"}, "iops": {"100"}, "io": {"10"}, "traffic": {"1"}, "databases": {"1"}, "mailboxes": {"1"}, "ftp": {"1"}, "cron": {"1"}, "backups": {"2"}, "targets": {"1"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var plans struct{ Plans []panel.Plan }
	seller.json("GET", "/plans", "", &plans)
	ids := map[string]int64{}
	for _, name := range []string{"deniz", "kumsal"} {
		ids[name] = seller.send("/customers", `{"role":"customer","email":"`+name+`@bayi.example","name":"`+name+`","account":"`+name+`","password":"`+stand.Password+`","plan":`+jsonID(plans.Plans[0].ID)+`}`).Data.ID
	}
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'customer' AND owner = 1 ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	ids["uzak"] = boss.send("/customers", `{"role":"customer","email":"uzak@bayi.example","name":"uzak","account":"uzak","password":"`+stand.Password+`","plan":`+jsonID(plan)+`}`).Data.ID
	s3 := func(name, endpoint, more string) string {
		return `{"kind":"s3","name":"` + name + `","endpoint":"` + endpoint + `","bucket":"gizli-kova","user":"GIZLI-ANAHTAR","password":"cok-gizli-parola","path":"gizli-klasor"` + more + `}`
	}

	// Places of the administrator: one without a name for everybody, one for this reseller, one for nobody else.
	boss.send("/backups/places", s3("", "https://herkes.gizli.example", ""))
	boss.send("/backups/places", s3("Bayi deposu", "http://10.9.8.7:9000", `,"shared":"some","with":[`+jsonID(sahil)+`]`))
	boss.send("/backups/places", s3("Yalnız biz", "https://yalniz.gizli.example", `,"shared":"none"`))
	defer func() { // the other tests know only the server itself
		var all placesPage
		boss.json("GET", "/backups/places", "", &all)
		for _, x := range all.Places {
			if x.ID != 1 {
				boss.send("/backups/places/"+jsonID(x.ID)+"/remove", `{}`)
			}
		}
	}()
	seller.send("/backups/places", s3("Sahil S3", "https://sahil.gizli.example", `,"shared":"some","with":[`+jsonID(ids["deniz"])+`]`))

	deniz, kumsal := enter(t, "deniz@bayi.example"), enter(t, "kumsal@bayi.example")
	for name, x := range map[string]struct {
		p    person
		want string
	}{"deniz": {deniz, "Bayi deposu,Bu sunucu,Sahil S3,Storage"}, "kumsal": {kumsal, "Bayi deposu,Bu sunucu,Storage"}, "uzak": {enter(t, "uzak@bayi.example"), "Bu sunucu,Storage"}} {
		var raw json.RawMessage
		var all placesPage
		x.p.json("GET", "/backups/places", "", &raw)
		_ = json.Unmarshal(raw, &all)
		for _, w := range strings.Split(x.want, ",") {
			found := false
			for _, pl := range all.Others {
				found = found || pl.Name == w || w == "Bu sunucu" && pl.ID == 1 || w == "Storage" && (strings.HasPrefix(pl.Name, "Storage") || strings.HasPrefix(pl.Name, "Barındırma"))
			}
			if !found {
				t.Errorf("%s does not see %s", name, w)
			}
		}
		if len(all.Others) != len(strings.Split(x.want, ",")) || len(all.Places) != 0 {
			t.Errorf("%s sees %+v", name, all)
		}
		x.p.send("/backups", `{}`)
		for _, path := range []string{"/backups/places", "/backups"} {
			var j json.RawMessage
			x.p.json("GET", path, "", &j)
			_, page := x.p.get(path)
			for _, w := range []string{"gizli.example", "gizli-k", "GIZLI", "cok-gizli", "10.9.8.7"} {
				if strings.Contains(string(j), w) || strings.Contains(page, w) {
					t.Errorf("%s reads %q at %s", name, w, path)
				}
			}
		}
	}
	// What the owner sees holds the address, but no key.
	for _, p := range []person{boss, seller} {
		var j json.RawMessage
		p.json("GET", "/backups/places", "", &j)
		_, page := p.get("/backups/places")
		if s := string(j) + page; !strings.Contains(s, "gizli-kova") || strings.Contains(s, "cok-gizli-parola") {
			t.Error("the owner reads a key or not the address")
		}
	}

	// Own places: not inside, not on the server, only over HTTPS, and as many as the package gives.
	for _, bad := range []string{s3("x", "https://127.0.0.1:8444", ""), s3("x", "https://169.254.169.254", ""), s3("x", "https://10.0.0.5", ""), s3("x", "https://[::1]:9000", ""), s3("x", "https://[::ffff:10.0.0.1]", ""), s3("x", "https://localhost:9000", ""), s3("x", "http://depo.example", ""),
		`{"kind":"local","path":"/mnt/disk"}`, `{"kind":"sftp","host":"192.168.1.1","user":"a","password":"b"}`, `{"kind":"webdav","endpoint":"https://172.17.0.1/","user":"a","password":"b"}`, s3("x", "https://depo.example", `,"shared":"all"`), s3("x", "https://depo.example", `,"shared":"some","with":[1]`)} {
		if code := deniz.json("POST", "/backups/places", bad, nil); code < 400 {
			t.Errorf("a customer adds %s", bad)
		}
	}
	if code := seller.json("POST", "/backups/places", s3("x", "https://depo.example", `,"shared":"some","with":[3]`), nil); code < 400 {
		t.Error("a reseller shares with a customer of somebody else")
	}
	deniz.send("/backups/places", s3("Benim", "https://deniz.gizli.example", `,"guard":false,"quiet":false,"owner":1,"when":"0 4 * * 1","keep":30`))
	if code := deniz.json("POST", "/backups/places", s3("Bir tane daha", "https://deniz2.gizli.example", ""), nil); code < 400 {
		t.Error("a customer has more places than the package allows")
	}
	mine := deniz.place("Benim")
	if !mine.Mine || mine.Keep != 30 || mine.When != "0 4 * * 1" || mine.Password != "" || mine.Owner != ids["deniz"] {
		t.Errorf("the own place is %+v", mine)
	}
	deniz.send("/backups", `{}`)
	guarded := 0
	for _, c := range here.Engine.Calls("") {
		var in struct {
			Name  string
			Place engine.Place
		}
		if json.Unmarshal(c.In, &in) != nil || !strings.HasPrefix(c.Op, "vault.") {
			continue
		}
		who := map[string]bool{"https://deniz.gizli.example": true, "https://sahil.gizli.example": true, "https://depo.kahve.example": true}[in.Place.Endpoint]
		if in.Place.Guard != who {
			t.Errorf("%s to %s runs with guard %v", c.Op, in.Place.Endpoint, in.Place.Guard)
		}
		if in.Place.Endpoint == "https://deniz.gizli.example" && c.Op == "vault.save" {
			if guarded++; in.Name != "deniz" {
				t.Errorf("the folder is %q", in.Name)
			}
		}
	}
	if guarded == 0 {
		t.Error("nothing went to the own place")
	}

	// Another address without the key would carry the key there.
	if code := deniz.json("POST", "/backups/places", `{"id":`+jsonID(mine.ID)+`,"kind":"s3","name":"Benim","endpoint":"https://evil.example","bucket":"gizli-kova","user":"GIZLI-ANAHTAR"}`, nil); code != 422 {
		t.Errorf("the key follows to another address: %d", code)
	}

	// The people above see the backups and the name of the customer's place, never where it is.
	at, shared := deniz.at(mine.ID), deniz.at(deniz.place("Sahil S3").ID)
	for _, p := range []person{boss, seller} {
		if code, _ := p.get(at); code != 200 {
			t.Errorf("who looks after the customer cannot open the backup: %d", code)
		}
		var j json.RawMessage
		p.json("GET", "/backups?user="+jsonID(ids["deniz"]), "", &j)
		if !strings.Contains(string(j), "Benim") || strings.Contains(string(j), "deniz.gizli") {
			t.Error("the page of the customer says too much or too little")
		}
		if code := p.json("POST", "/backups/places/"+jsonID(mine.ID)+"/remove", `{}`, nil); code < 400 {
			t.Error("somebody else takes the place out")
		}
	}
	for _, path := range []string{at, shared} {
		if code, _ := kumsal.get(path); code == 200 {
			t.Errorf("a neighbour opens %s", path)
		}
		if code := kumsal.json("POST", path+"/restore", `{"all":true}`, nil); code < 400 {
			t.Errorf("a neighbour restores %s", path)
		}
	}
	// The same backup under the number of another place is not there.
	if code, _ := kumsal.get(strings.Replace(kumsal.at(1), "/1/", "/"+jsonID(mine.ID)+"/", 1)); code == 200 {
		t.Error("a neighbour uses the place of somebody else")
	}

	// When the reseller stops sharing, the customer loses the way to it, and the reseller keeps it.
	theirs := seller.place("Sahil S3")
	seller.send("/backups/places", `{"id":`+jsonID(theirs.ID)+`,"kind":"s3","name":"Sahil S3","endpoint":"https://sahil.gizli.example","bucket":"gizli-kova","user":"GIZLI-ANAHTAR","shared":"none"}`)
	if code, _ := deniz.get(shared); code == 200 {
		t.Error("the customer still uses a place that is not shared any more")
	}
	if code, _ := seller.get(shared); code != 200 {
		t.Error("the owner of the place cannot open the backup of an own customer")
	}

	// A smaller package: what is too much gets nothing new, but stays readable.
	if _, err := here.Panel.DB.Exec(`UPDATE users SET limits = json_set(limits, '$.targets', 0) WHERE id = ?`, ids["deniz"]); err != nil {
		t.Fatal(err)
	}
	before := len(here.Engine.Calls("vault.save"))
	deniz.send("/backups", `{}`)
	for _, c := range here.Engine.Calls("vault.save")[before:] {
		if strings.Contains(string(c.In), "deniz.gizli.example") {
			t.Error("a backup went to a place the package does not give")
		}
	}
	if code, _ := deniz.get(at); code != 200 {
		t.Error("the old backup is out of reach")
	}
	deniz.send("/backups/places/"+jsonID(mine.ID)+"/remove", `{}`)

	// With the account its place is forgotten.
	seller.send("/backups/places/"+jsonID(theirs.ID)+"/remove", `{}`)
	for name, id := range ids {
		boss.send("/customers/"+jsonID(id)+"/remove", `{"confirm":"`+name+`","backups":true}`)
	}
	boss.send("/customers/"+jsonID(sahil)+"/remove", `{"confirm":"sahil","backups":true}`)
}
