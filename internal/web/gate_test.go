package web_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The page about who gets into a site: countries, rules, their order, and what would happen to a visitor.
func TestGatePage(t *testing.T) {
	defne := enter(t, "defne@kahve.example")
	type view struct {
		Site  struct{ Gate core.Gate }
		Extra struct {
			You, Land string
			Try       *panel.Verdict
		}
	}
	var sites []struct {
		ID     int64
		Domain string
	}
	defne.json("GET", "/sites", "", &sites)
	at := ""
	for _, s := range sites {
		if s.Domain == "api.kahve.example" {
			at = "/sites/" + jsonID(s.ID)
		}
	}
	if at == "" {
		t.Fatal("no site")
	}
	at += "/gate"
	gate := func() core.Gate {
		t.Helper()
		var v view
		if code := defne.json("GET", at, "", &v); code != 200 {
			t.Fatal(code)
		}
		return v.Site.Gate
	}
	try := func(q string) panel.Verdict {
		t.Helper()
		var v view
		if code := defne.json("GET", at+"?"+q, "", &v); code != 200 || v.Extra.Try == nil {
			t.Fatalf("%s: %d %+v", q, code, v)
		}
		return *v.Extra.Try
	}
	if g := gate(); g.On() {
		t.Fatalf("a new site keeps people out: %+v", g)
	}
	if code, body := defne.post(at, url.Values{"mode": {"only"}, "lands": {"TR", "DE"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if g := gate(); g.Mode != core.GateOnly || len(g.Lands) != 2 {
		t.Errorf("kept %+v", g)
	}
	for q, want := range map[string]bool{"address=78.160.0.1": true, "address=1.0.1.1": false, "address=203.0.113.9": false, "address=127.0.0.1": true} {
		if v := try(q); v.In != want {
			t.Errorf("%s: %+v", q, v)
		}
	}
	// A rule comes before the countries, and the order decides.
	for _, in := range []url.Values{
		{"do": {"block"}, "path": {"/admin"}}, {"do": {"allow"}, "from": {"1.0.1.1, CN"}, "path": {"/admin"}, "note": {"Büro"}},
	} {
		if code, body := defne.post(at+"/rules", in); code != 200 {
			t.Fatalf("%d %s", code, body)
		}
	}
	if v := try("address=1.0.1.1&path=/admin/x"); v.In || v.By != 1 {
		t.Errorf("the first rule decides: %+v", v)
	}
	if code := defne.json("POST", at+"/do/up", `{"at":2}`, nil); code != 200 {
		t.Error(code)
	}
	if v := try("address=1.0.1.1&path=/admin/x"); !v.In || v.By != 1 {
		t.Errorf("now the other one is first: %+v", v)
	}
	if v := try("address=1.0.1.1&path=/administration"); v.In {
		t.Errorf("a path is no beginning of a word: %+v", v)
	}
	if code := defne.json("POST", at+"/do/off", `{"at":1}`, nil); code != 200 {
		t.Error(code)
	}
	if v := try("address=1.0.1.1&path=/admin/x"); v.In {
		t.Errorf("a rule that is off counts: %+v", v)
	}
	// Refused, and nothing changes.
	before := gate()
	for path, in := range map[string]string{at: `{"mode":"only","lands":[]}`, at + "/rules": `{"do":"block","path":"/a\"; return 200; #"}`, at + "/ready": `{"name":"nope"}`, at + "/do/remove": `{"at":9}`} {
		if code := defne.json("POST", path, in, nil); code < 400 {
			t.Errorf("%s %s went through: %d", path, in, code)
		}
	}
	for _, in := range []string{`{"mode":"only","lands":["QQ"]}`, `{"mode":"sometimes","lands":["TR"]}`} {
		if code := defne.json("POST", at, in, nil); code < 400 {
			t.Errorf("%s went through: %d", in, code)
		}
	}
	for _, in := range []string{`{"do":"block","from":["1.2.3.999"]}`, `{"do":"maybe"}`, `{"do":"block","method":"GET\nX"}`, `{"do":"block","agents":["a\"b\n"]}`} {
		if code := defne.json("POST", at+"/rules", in, nil); code < 400 {
			t.Errorf("%s went through: %d", in, code)
		}
	}
	if after := gate(); len(after.Rules) != len(before.Rules) || after.Mode != before.Mode {
		t.Errorf("%+v became %+v", before, after)
	}
	// Saving the settings of the site does not open it.
	if code := defne.json("POST", strings.TrimSuffix(at, "/gate"), `{"gate":{},"compress":true}`, nil); code >= 400 {
		t.Error(code)
	}
	if after := gate(); !after.On() {
		t.Error("the settings page opened the site")
	}
	if _, body := defne.get(at); !strings.Contains(body, "Büro") || !strings.Contains(body, "/admin") {
		t.Error("the page does not show the rules")
	}
}

func TestCountriesInOrder(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	for lang, want := range map[string][]string{"de": {"Afghanistan", "Ägypten", "Albanien", "Vietnam"}, "es": {"Afganistán", "Albania", "Alemania", "Vietnam"}, "tr": {"Çad", "Çekya", "Danimarka"}} {
		if code, _ := p.post("/account/look", url.Values{"name": {"Defne"}, "locale": {lang}}); code != 200 {
			t.Fatal(code)
		}
		_, body := p.get("/sites/1/gate")
		at := 0
		for _, w := range want {
			i := strings.Index(body[at:], "<span>"+w+"</span>")
			if i < 0 {
				t.Fatalf("%s: %s is not in its place", lang, w)
			}
			at += i
		}
	}
}
