package web_test

import (
	"encoding/json"
	"html"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

type noticePage struct {
	Places []panel.Place `json:"places"`
	Topics []panel.Topic `json:"topics"`
}

// Places belong to one person. Not even the administrator sees or uses those of somebody else.
func TestForeignPlaces(t *testing.T) {
	defne := enter(t, "defne@kahve.example")
	var mine noticePage
	defne.json("GET", "/notices", "", &mine)
	if len(mine.Places) < 2 || mine.Places[0].Kind != "mail" {
		t.Fatalf("%+v", mine.Places)
	}
	at := "/notices/" + jsonID(mine.Places[1].ID)
	for _, who := range []string{"kaan@yazilim.example", "ege@ajans.example", "bora@panel.example"} {
		p := enter(t, who)
		if _, body := p.get("/notices"); strings.Contains(body, "action=\""+at+"\"") {
			t.Errorf("%s sees the place of Defne", who)
		}
		for path, in := range map[string]string{at: `{"wants":[]}`, at + "/remove": `{}`, at + "/try": `{}`, at + "/secret": `{}`, "/notices/x": `{"wants":["site"]}`, "/notices/-1": `{"wants":["site"]}`, "/notices/0/remove": `{}`} {
			if code := p.json("POST", path, in, nil); code < 400 {
				t.Errorf("%s changes %s: %d", who, path, code)
			}
		}
	}
	var after noticePage
	defne.json("GET", "/notices", "", &after)
	a, _ := json.Marshal(mine)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Errorf("the places changed: %s, before %s", b, a)
	}
	for _, x := range mine.Topics {
		if x.Name == "service" || x.Name == "disk" {
			t.Errorf("a customer can choose %s", x.Name)
		}
	}
	if _, body := defne.get("/notices"); strings.Contains(body, "/haber") || strings.Contains(body, `value="service"`) {
		t.Error("the page shows an address, or kinds that are not for customers")
	}
}

func TestNewPlace(t *testing.T) {
	p := enter(t, "kaan@yazilim.example")
	var done struct {
		Show []struct{ Name, Value string } `json:"show"`
		Data struct{ ID int64 }             `json:"data"`
	}
	if code := p.json("POST", "/notices", `{"kind":"address","url":"https://hook.example/geheim","wants":["site","service"],"others":true}`, &done); code != 200 || len(done.Show) != 1 || len(done.Show[0].Value) < 20 {
		t.Fatalf("%d %+v", code, done)
	}
	at := "/notices/" + jsonID(done.Data.ID)
	var v noticePage
	p.json("GET", "/notices", "", &v)
	l := v.Places[len(v.Places)-1]
	if l.ID != done.Data.ID || l.Has("service") || l.Others {
		t.Errorf("%+v", l)
	}
	if _, body := p.get("/notices"); strings.Contains(body, done.Show[0].Value) || strings.Contains(body, "geheim") {
		t.Error("the secret is shown again")
	}
	if code := p.json("POST", at, `{"name":"Ofis","wants":["backup"]}`, nil); code != 200 {
		t.Error(code)
	}
	p.json("GET", "/notices", "", &v)
	if l := v.Places[len(v.Places)-1]; l.Name != "Ofis" || !l.Has("backup") || l.Has("site") {
		t.Errorf("%+v", l)
	}
	if code := p.json("POST", at+"/remove", `{}`, nil); code != 200 {
		t.Error(code)
	}
	for _, in := range []string{`{"kind":"address","url":"https://127.0.0.1/x","wants":["site"]}`, `{"kind":"address","url":"http://hook.example/x","wants":["site"]}`, `{"kind":"address","url":"https://hook.example/x","wants":[]}`, `{"kind":"telegram","token":"x","chat":"1","wants":["site"]}`} {
		if code := p.json("POST", "/notices", in, nil); code != 422 {
			t.Errorf("%s: %d", in, code)
		}
	}
}

// A site goes down and comes back, as people see it.
func TestWatchedSite(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	var sites []panel.Site
	p.json("GET", "/sites", "", &sites)
	at := ""
	for _, s := range sites {
		if s.Domain == "api.kahve.example" {
			at = "/sites/" + jsonID(s.ID)
		}
	}
	old := here.Engine.Answers["site.look"]
	defer here.Engine.On("site.look", old)
	state := func() (v struct {
		Extra struct {
			Watch   panel.Watch
			History panel.History
		}
	}) {
		p.json("GET", at+"/watch", "", &v)
		return v
	}
	if code := p.json("POST", at+"/watch", `{"every":5,"path":"/saglik","word":"tamam"}`, nil); code != 200 {
		t.Fatal(code)
	}
	for _, in := range []string{`{"every":2}`, `{"path":"saglik"}`, `{"path":"/a b"}`, `{"slow":1}`} {
		if code := p.json("POST", at+"/watch", in, nil); code != 422 {
			t.Errorf("%s: %d", in, code)
		}
	}
	here.Engine.On("site.look", func(in json.RawMessage) (any, error) {
		var v []core.Look
		if json.Unmarshal(in, &v) != nil || len(v) != 1 || v[0].Path != "/saglik" || v[0].Word != "tamam" {
			t.Errorf("asked for %s", in)
		}
		return []core.Seen{{ID: v[0].ID, Code: 502, MS: 3}}, nil
	})
	p.json("POST", at+"/watch/now", "{}", nil)
	if s := state(); s.Extra.Watch.State != panel.Up || s.Extra.Watch.Misses != 1 {
		t.Errorf("after one bad look: %+v", s.Extra.Watch)
	}
	p.json("POST", at+"/watch/now", "{}", nil)
	s := state()
	if s.Extra.Watch.State != panel.Down || len(s.Extra.History.Outages) != 1 || s.Extra.History.Outages[0].Ended != 0 {
		t.Errorf("after two bad looks: %+v", s.Extra)
	}
	if _, body := p.get(at + "/watch"); !strings.Contains(html.UnescapeString(body), "502 hatası") {
		t.Error("the page does not say why")
	}
	if _, body := p.get("/sites"); !strings.Contains(body, "Kapalı") {
		_, row, _ := strings.Cut(body, "api.kahve.example")
		t.Errorf("the list does not say it: %.500s", row)
	}
	here.Engine.On("site.look", old)
	p.json("POST", at+"/watch/now", "{}", nil)
	p.json("POST", at+"/watch/now", "{}", nil)
	if s = state(); s.Extra.Watch.State != panel.Up || s.Extra.History.Outages[0].Ended == 0 {
		t.Errorf("after two good looks: %+v", s.Extra)
	}
}

func TestDoctorPage(t *testing.T) {
	p := enter(t, "bora@panel.example")
	var v struct {
		Findings []core.Finding
		Wrong    int
		Together int
	}
	p.json("GET", "/doctor", "", &v)
	if v.Wrong == 0 || v.Findings[0].State != core.Sick || v.Findings[len(v.Findings)-1].State != core.Fine {
		t.Errorf("the worst is not on top: %+v", v)
	}
	var done struct{ Task int64 }
	if code := p.json("POST", "/doctor", `{"ids":["disk:/"]}`, &done); code != 200 || done.Task == 0 {
		t.Fatal(code)
	}
	here.Panel.Wait(60e9)
	calls := here.Engine.Calls("doctor.fix")
	var in struct {
		IDs   []string
		Sites []int64
	}
	if err := json.Unmarshal(calls[len(calls)-1].In, &in); err != nil || len(in.IDs) != 1 || in.IDs[0] != "disk:/" || len(in.Sites) == 0 {
		t.Errorf("%s", calls[len(calls)-1].In)
	}
	// All at once leaves out what somebody has to choose.
	p.json("POST", "/doctor", `{}`, &done)
	here.Panel.Wait(60e9)
	calls = here.Engine.Calls("doctor.fix")
	if s := string(calls[len(calls)-1].In); strings.Contains(s, "updates") || !strings.Contains(s, "service:redis-server") {
		t.Errorf("%s", s)
	}
	// What a customer may ask for concerns the one site only.
	defne := enter(t, "defne@kahve.example")
	defne.json("POST", "/sites/1/doctor", `{"ids":["site:2:owner","updates","site:1:owner","web"]}`, nil)
	here.Panel.Wait(60e9)
	calls = here.Engine.Calls("site.heal")
	if s := string(calls[len(calls)-1].In); strings.Contains(s, "updates") || strings.Contains(s, "site:2") || strings.Contains(s, "web") || !strings.Contains(s, "site:1:owner") {
		t.Errorf("%s", s)
	}
}

// A site the server forgot is set up again from what the panel knows.
func TestLostSite(t *testing.T) {
	ctx := t.Context()
	oldServer, oldSite := here.Engine.Answers["doctor.look"], here.Engine.Answers["site.doctor"]
	defer func() { here.Engine.On("doctor.look", oldServer); here.Engine.On("site.doctor", oldSite) }()
	here.Engine.Say("doctor.look", []core.Finding{{ID: "lost:1", Site: 1, State: core.Sick}})
	here.Engine.On("site.doctor", func(json.RawMessage) (any, error) { return nil, core.ErrNotFound })
	p, defne := enter(t, "bora@panel.example"), enter(t, "defne@kahve.example")
	var v struct{ Findings []core.Finding }
	var created int64
	if err := here.Panel.DB.QueryRowContext(ctx, `SELECT created FROM sites WHERE id = 1`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	age := func(at int64) {
		if _, err := here.Panel.DB.ExecContext(ctx, `UPDATE sites SET created = ? WHERE id = 1`, at); err != nil {
			t.Fatal(err)
		}
	}
	defer age(created)
	age(time.Now().Unix()) // the tests before this one may have taken long
	p.json("GET", "/doctor", "", &v)
	if slices.ContainsFunc(v.Findings, func(f core.Finding) bool { return f.ID == "lost:1" }) {
		t.Error("a site that is only just being made is called lost")
	}
	age(created - 86400)
	p.json("GET", "/doctor", "", &v)
	if len(v.Findings) == 0 || v.Findings[0].ID != "lost:1" || !strings.Contains(v.Findings[0].Title.EN, "kahve.example") || v.Findings[0].Fix == nil {
		t.Fatalf("%+v", v.Findings)
	}
	var s struct{ Extra []core.Finding }
	defne.json("GET", "/sites/1/doctor", "", &s)
	if len(s.Extra) != 1 || s.Extra[0].ID != "lost:1" {
		t.Errorf("for the customer: %+v", s.Extra)
	}
	for name, ask := range map[string]func() int{
		"administrator": func() int { return p.json("POST", "/doctor", `{}`, nil) },
		"customer":      func() int { return defne.json("POST", "/sites/1/doctor", `{"ids":["lost:1","lost:2"]}`, nil) },
	} {
		before := len(here.Engine.Calls("site.apply"))
		if code := ask(); code != 200 {
			t.Errorf("%s: %d", name, code)
		}
		here.Panel.Wait(60e9)
		if all := here.Engine.Calls("site.apply"); len(all) != before+1 || !strings.Contains(string(all[before].In), `"domain":"kahve.example"`) {
			t.Errorf("%s: %d sites were set up", name, len(all)-before)
		}
	}
}
