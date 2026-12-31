package web_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// The page about addresses: own rules, ready ones, headers, times, and a file of another server that is looked at first
// and taken over then.
func TestRulesPage(t *testing.T) {
	defne := enter(t, "defne@kahve.example")
	var sites []struct {
		ID     int64
		Domain string
	}
	defne.json("GET", "/sites", "", &sites)
	at := ""
	for _, s := range sites {
		if s.Domain == "kahve.example" {
			at = "/sites/" + jsonID(s.ID)
		}
	}
	if at == "" {
		t.Fatal("no site")
	}
	base := at
	at += "/rules"
	rules := func() core.Rules {
		t.Helper()
		var v struct{ Site struct{ Rules core.Rules } }
		if code := defne.json("GET", at, "", &v); code != 200 {
			t.Fatal(code)
		}
		return v.Site.Rules
	}
	send := func(path string, v url.Values, want int) string {
		t.Helper()
		code, body := defne.post(at+path, v)
		if code != want {
			t.Fatalf("%s %v: %d, not %d", path, v, code, want)
		}
		return body
	}
	if r := rules(); !r.Empty() {
		t.Fatalf("a new site has rules: %+v", r)
	}
	send("/move", url.Values{"how": {"same"}, "path": {"eski.html"}, "code": {"301"}, "to": {"/yeni"}}, 200)
	send("/move", url.Values{"how": {"begins"}, "path": {"/a+b"}, "code": {"403"}, "to": {"/x"}, "fact": {"agent"}, "is": {"has"}, "text": {"Bot (x)"}, "fact2": {"address"}, "is2": {"not-same"}, "text2": {"203.0.113.7"}}, 200)
	r := rules()
	if len(r.Moves) != 2 || r.Moves[0].Match != `^/eski\.html$` || r.Moves[0].To != "/yeni" || r.Moves[1].Match != `^/a\+b` || r.Moves[1].To != "" || len(r.Moves[1].If) != 2 || r.Moves[1].If[0].Text != `Bot \(x\)` || !r.Moves[1].If[1].Not {
		t.Fatalf("kept %+v", r.Moves)
	}
	send("/move", url.Values{"how": {"same"}, "path": {"/x"}, "code": {"0"}, "to": {"https://example.org"}}, 422)
	send("/move", url.Values{"how": {"like"}, "path": {"^/(a+)+$"}, "code": {"403"}}, 422)
	send("/do/up", url.Values{"at": {"2"}}, 200)
	send("/do/off", url.Values{"at": {"2"}}, 200)
	if r = rules(); r.Moves[0].Code != 403 || !r.Moves[1].Off {
		t.Errorf("moved %+v", r.Moves)
	}
	send("/do/remove", url.Values{"at": {"3"}}, 404)
	send("/header", url.Values{"name": {"X-Frame-Options"}, "value": {""}, "files": {"all"}}, 200)
	send("/header", url.Values{"name": {"Access-Control-Allow-Origin"}, "value": {"*"}, "files": {"fonts"}}, 200)
	send("/header", url.Values{"name": {"Transfer-Encoding"}, "value": {"x"}}, 422)
	send("/header", url.Values{"name": {"X-A"}, "value": {"a\r\nSet-Cookie: b"}}, 422)
	send("/keep", url.Values{"files": {"pictures"}, "time": {"86400"}}, 200)
	send("/files", url.Values{"index": {"giris.php index.php"}, "charset": {"utf-8"}, "types": {"GLB=model/gltf-binary\n"}, "_list": {"1"}}, 200)
	send("/files", url.Values{"index": {"../x"}}, 422)
	for _, k := range core.RulesReady {
		send("/ready", url.Values{"name": {k.Name}, "address": {"203.0.113.7"}}, 200)
	}
	n := len(rules().Moves)
	// Without a word to compare with, a condition would fit every visitor.
	send("/move", url.Values{"how": {"same"}, "path": {"/k"}, "code": {"403"}, "fact": {"agent"}, "is": {"has"}, "text": {" "}}, 422)
	send("/move", url.Values{"how": {"same"}, "path": {"/k"}, "code": {"403"}, "fact": {"agent"}, "is": {"like"}, "text": {""}}, 422)
	send("/ready", url.Values{"name": {"wordpress"}}, 200)
	if r = rules(); len(r.Moves) != n || r.Types["glb"] == "" || len(r.Index) != 2 {
		t.Errorf("added twice or lost: %d, %d %+v", n, len(r.Moves), r)
	}
	// The page shows all of it, and the same for other servers.
	for as, want := range map[string]string{"htaccess": "RewriteRule", "nginx": "server {", "litespeed": "END_rules"} {
		if code, body := defne.get(at + "?as=" + as); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d", as, code)
		}
	}
	// Other settings leave the rules alone.
	if code, body := defne.post(base, url.Values{"_hotlink": {"1"}, "hotlink": {"on"}, "rules.charset": {"x y"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if len(rules().Moves) != n {
		t.Error("another form changed the rules")
	}
	// The .htaccess file of a new site counts without a word, until somebody says no.
	if !rules().Follow {
		t.Error("a new site does not follow its .htaccess file")
	}
	send("/do/unfollow", nil, 200)
	if _, body := defne.get(at); rules().Follow || !strings.Contains(body, "/do/follow") {
		t.Error("still followed")
	}
	send("/do/follow", nil, 200)
	send("/do/clear", nil, 200)
	file := "RewriteEngine On\nRewriteRule ^a/(.*)$ /b/$1 [R=301,L]\nRewriteMap x int:tolower\nErrorDocument 404 /yok.html\nphp_value memory_limit 300M\n"
	body := send("/read", url.Values{"text": {file}}, 200)
	if !strings.Contains(body, "RewriteMap") || !strings.Contains(body, "Aktarılamaz") || !strings.Contains(body, "/b/$1") {
		t.Errorf("read: %.600s", body)
	}
	if r = rules(); !r.Empty() {
		t.Error("looking at a file already changed the site")
	}
	send("/read", url.Values{"text": {"RewriteEngine On"}, "take": {"on"}}, 422)
	send("/read", url.Values{"text": {file}, "take": {"on"}}, 200)
	if r = rules(); len(r.Moves) != 1 || r.Moves[0].To != "/b/$1" {
		t.Errorf("taken %+v", r)
	}
	var v struct{ Site core.Site }
	defne.json("GET", at, "", &v)
	if v.Site.PHP.Memory != 300 || v.Site.Pages["404"] != "/yok.html" {
		t.Errorf("beside the rules: %+v %v", v.Site.PHP, v.Site.Pages)
	}
	send("/do/clear", nil, 200)
}
