package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

type zoneAnswer struct {
	Zone    panel.Zone     `json:"zone"`
	Types   []string       `json:"types"`
	Answers []panel.Answer `json:"answers"`
}

func zoneOf(t *testing.T, p person, name string) (path string, z panel.Zone) {
	t.Helper()
	var all struct {
		Zones []panel.Zone `json:"zones"`
	}
	p.ask("GET", "/dns", "", &all)
	for _, x := range all.Zones {
		if x.Name == name {
			return "/dns/" + itoa(x.ID), x
		}
	}
	t.Fatalf("no domain %s", name)
	return "", z
}

// ask is json with the answer as text.
func (p person) ask(method, path, in string, out any) (int, string) {
	p.Helper()
	req, _ := http.NewRequest(method, site.URL+path, strings.NewReader(in))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	code, body := p.read(p.Do(req))
	if out != nil && code == 200 {
		if err := json.Unmarshal([]byte(body), out); err != nil {
			p.Fatalf("%s: %v in %s", path, err, body)
		}
	}
	return code, body
}

// brief is what a page of an error says.
func brief(body string) string {
	if _, s, ok := strings.Cut(body, "<h2>"); ok && strings.HasPrefix(body, "<!") {
		body, _, _ = strings.Cut(s, "</h2>")
	}
	return body[:min(len(body), 600)]
}

func lines(z panel.Zone) (out []string) {
	for _, r := range z.Records {
		out = append(out, r.Name+" "+r.Type+" "+r.Value)
	}
	slices.Sort(out)
	return out
}

func newZone(t *testing.T, p person, name string) string {
	t.Helper()
	if code, body := p.post("/dns", url.Values{"domain": {name}}); code != 200 {
		t.Fatalf("%s: %d %s", name, code, brief(body))
	}
	at, _ := zoneOf(t, p, name)
	t.Cleanup(func() { p.post(at+"/remove", url.Values{"confirm": {name}}) })
	return at
}

func TestRecords(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	at := newZone(t, p, "kayitlar.example")
	for _, f := range []url.Values{
		{"type": {"SRV"}, "name": {"_sip._tcp"}, "target": {"sip"}, "port": {"5060"}, "weight": {"5"}, "prio": {"20"}},
		{"type": {"CAA"}, "name": {"@"}, "tag": {"issue"}, "authority": {"letsencrypt.org"}},
		{"type": {"TLSA"}, "name": {"_443._tcp"}, "usage": {"3"}, "selector": {"1"}, "matching": {"1"}, "data": {strings.Repeat("AB", 32)}},
		{"type": {"SSHFP"}, "name": {"@"}, "algorithm": {"4"}, "how": {"2"}, "data": {strings.Repeat("cd", 32)}},
		{"type": {"ALIAS"}, "name": {"shop"}, "value": {"magaza.example.net"}},
		{"type": {"TXT"}, "name": {"@"}, "value": {"v=spf1 mx ~all"}},
	} {
		if code, body := p.post(at+"/records", f); code != 200 {
			t.Errorf("%v: %d %s", f, code, brief(body))
		}
	}
	_, z := zoneOf(t, p, "kayitlar.example")
	got := lines(z)
	for _, want := range []string{"_sip._tcp SRV 5 5060 sip.kayitlar.example", `@ CAA 0 issue "letsencrypt.org"`, "_443._tcp TLSA 3 1 1 " + strings.Repeat("ab", 32), "@ SSHFP 4 2 " + strings.Repeat("cd", 32), "shop ALIAS magaza.example.net"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is missing in %q", want, got)
		}
	}
	for body, say := range map[string]string{
		`{"name":"@","type":"TXT","value":"v=spf1 -all"}`:                      "bir SPF",
		`{"name":"@","type":"TXT","value":"v=spf1 mx ~all"}`:                   "zaten var",
		`{"name":"shop","type":"A","value":"203.0.113.9"}`:                     "ALIAS var",
		`{"name":"www","type":"CNAME","value":"a.example.net"}`:                "yanında başka",
		`{"name":"@","type":"CNAME","value":"a.example.net"}`:                  "ALIAS seçin",
		`{"name":"x","type":"A","value":"203.0.113.9\n@ IN NS evil.example."}`: "IP adresi",
		`{"name":"x","type":"BOGUS","value":"1"}`:                              "desteklenmiyor",
		`{"id":999,"name":"x","type":"A","value":"203.0.113.9"}`:               "",
	} {
		if code, answer := p.ask("POST", at+"/records", body, nil); code < 400 || code > 499 || !strings.Contains(answer, say) {
			t.Errorf("%s: %d %s", body, code, brief(answer))
		}
	}
	var ns []int64
	for _, r := range z.Records {
		if r.Name == "@" && r.Type == "NS" {
			ns = append(ns, r.ID)
		}
	}
	for i, id := range ns {
		code, body := p.post(at+"/records/"+itoa(id)+"/remove", nil)
		if last := i == len(ns)-1; last != (code != 200) {
			t.Errorf("name server %d of %d: %d %s", i+1, len(ns), code, brief(body))
		}
	}
	if code, body := p.post(at+"/times", url.Values{"mail": {"dns@kayitlar.example"}, "refresh": {"600"}}); code != 200 {
		t.Errorf("%d %s", code, brief(body))
	}
	if code, _ := p.post(at+"/times", url.Values{"refresh": {"5"}}); code != 422 {
		t.Errorf("five seconds are taken: %d", code)
	}
	calls := here.Engine.Calls("dns.apply")
	if last := string(calls[len(calls)-1].In); !strings.Contains(last, `"mail":"dns@kayitlar.example","refresh":600`) {
		t.Errorf("the engine does not hear of the times: %s", last)
	}
	if code, body := p.get(at); code != 200 || !strings.Contains(body, "SHA-256") || !strings.Contains(body, `data-show="type=TLSA"`) {
		t.Errorf("%d: the form is not there", code)
	}
}

func TestTemplate(t *testing.T) {
	boss, ege, defne := enter(t, "bora@panel.example"), enter(t, "ege@ajans.example"), enter(t, "defne@kahve.example")
	if code, _ := defne.get("/dns/template"); code != 403 {
		t.Errorf("a customer sees the template: %d", code)
	}
	if code, _ := defne.post("/dns/template", url.Values{"type": {"A"}, "name": {"x"}, "value": {"{{ip}}"}}); code != 403 {
		t.Errorf("a customer changes the template: %d", code)
	}
	add := func(p person, name, kind, value string) {
		t.Helper()
		if code, body := p.post("/dns/template", url.Values{"type": {kind}, "name": {name}, "value": {value}, "prio": {"10"}}); code != 200 {
			t.Errorf("%s %s %s: %d %s", name, kind, value, code, brief(body))
		}
	}
	add(boss, "ftp", "CNAME", "{{domain}}")
	add(boss, "@", "TXT", "v=spf1 a ip4:{{ip}} ~all")
	add(boss, "six", "AAAA", "{{ipv6}}")
	for _, bad := range []url.Values{
		{"type": {"A"}, "name": {"x"}, "value": {"{{nothing}}"}}, {"type": {"A"}, "name": {"x"}, "value": {"{{hostname}}"}}, {"type": {"CNAME"}, "name": {"www"}, "value": {"{{domain}}"}}, {"type": {"A"}, "name": {"{{ip"}, "value": {"1.2.3.4"}},
	} {
		if code, body := boss.post("/dns/template", bad); code < 400 || code > 499 {
			t.Errorf("%v is taken: %d %s", bad, code, brief(body))
		}
	}
	newZone(t, defne, "sablon.example")
	_, z := zoneOf(t, defne, "sablon.example")
	want := []string{"@ A 203.0.113.80", "@ NS ns1.sablon.example", "@ NS ns2.sablon.example", "@ TXT v=spf1 a ip4:203.0.113.80 ~all", "ftp CNAME sablon.example", "mail A 203.0.113.80", "ns1 A 203.0.113.80", "ns2 A 203.0.113.80", "www A 203.0.113.80"}
	if got := lines(z); !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	for who, name := range map[string]string{"bora@panel.example": "yonetim.example", "kaan@yazilim.example": "musteri.example"} { // without a reseller, too
		x := enter(t, who)
		newZone(t, x, name)
		if _, z := zoneOf(t, x, name); !slices.ContainsFunc(z.Records, func(r core.Record) bool { return r.Name == "ftp" }) {
			t.Errorf("%s does not begin with the template: %q", who, lines(z))
		}
	}

	// The reseller begins with the one of the administrator, and then has one of their own.
	var tpl panel.Template
	ege.ask("GET", "/dns/template", "", &tpl)
	if tpl.Own || len(tpl.Records) != 10 {
		t.Errorf("%+v", tpl)
	}
	for _, r := range tpl.Records {
		if r.Name != "@" || r.Type != "A" {
			if code, body := ege.post("/dns/template/lines/"+itoa(r.ID)+"/remove", nil); code != 200 {
				t.Errorf("%d %s", code, brief(body))
			}
		}
	}
	at := newZone(t, ege, "bayi.example")
	if _, z = zoneOf(t, ege, "bayi.example"); len(z.Records) != 5 { // the name servers and their addresses come by themselves
		t.Errorf("%q", lines(z))
	}
	_ = at
	newZone(t, defne, "yine.example")
	if _, z = zoneOf(t, defne, "yine.example"); len(z.Records) != 9 {
		t.Errorf("the template of a reseller counts for others: %q", lines(z))
	}
	boss.post("/dns/template/reset", nil)
	ege.post("/dns/template/reset", nil)
	boss.ask("GET", "/dns/template", "", &tpl)
	if tpl.Own || len(tpl.Records) != 7 {
		t.Errorf("not back: %+v", tpl)
	}
	newZone(t, defne, "113.0.203.in-addr.arpa")
	if _, z = zoneOf(t, defne, "113.0.203.in-addr.arpa"); slices.ContainsFunc(z.Records, func(r core.Record) bool { return r.Name == "www" || r.Name == "mail" }) {
		t.Errorf("a zone of addresses has a website: %q", lines(z))
	}
}

type planned struct {
	Data panel.ZonePlan `json:"data"`
}

func TestImport(t *testing.T) {
	p, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	at := newZone(t, p, "tasinma.example")
	const file = "$ORIGIN tasinma.example.\n$TTL 600\n@ IN SOA a. b. 1 2 3 4 5\n@ NS ns.old.example.\n@ A 198.51.100.1\nwww CNAME @\nblog A 198.51.100.2\n$INCLUDE /etc/passwd\nevil.example. A 1.2.3.4\n"
	plan := func(p person, at, body string) (x planned) {
		t.Helper()
		if code, answer := p.ask("POST", at+"/import", body, &x); code != 200 {
			t.Errorf("%s: %d %s", body, code, brief(answer))
		}
		return x
	}
	raw, _ := json.Marshal(file)
	x := plan(p, at, `{"text":`+string(raw)+`}`).Data
	if len(x.New) != 3 || len(x.Gone) != 2 || len(x.Left) != 4 {
		t.Errorf("%+v", x)
	}
	_, z := zoneOf(t, p, "tasinma.example")
	before := lines(z)
	if slices.Contains(before, "blog A 198.51.100.2") {
		t.Error("looking changed something")
	}
	if code, body := p.post(at+"/import", url.Values{"text": {file}}); code != 200 || !strings.Contains(body, "Bunlar silinir") || !strings.Contains(body, "$INCLUDE /etc/passwd") {
		t.Errorf("the page does not show the plan: %d", code)
	}
	if x = plan(p, at, `{"keep":true,"text":`+string(raw)+`}`).Data; len(x.New) != 1 || len(x.Gone) != 0 {
		t.Errorf("keep: %+v", x)
	}
	if code, body := p.ask("POST", at+"/import", `{"take":true,"text":`+string(raw)+`}`, nil); code != 200 {
		t.Fatalf("%d %s", code, brief(body))
	}
	_, z = zoneOf(t, p, "tasinma.example")
	want := []string{"@ A 198.51.100.1", "@ NS ns1.tasinma.example", "@ NS ns2.tasinma.example", "blog A 198.51.100.2", "mail A 203.0.113.80", "ns1 A 203.0.113.80", "ns2 A 203.0.113.80", "www CNAME tasinma.example"}
	if got := lines(z); !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}

	// What goes out comes in again as it was.
	var out struct{ Name, Text string }
	p.ask("GET", at+"/file", "", &out)
	if out.Name != "tasinma.example.zone" || !strings.Contains(out.Text, "blog 600 IN A 198.51.100.2") {
		t.Errorf("%+v", out)
	}
	raw, _ = json.Marshal(out.Text)
	if x = plan(p, at, `{"clear":true,"text":`+string(raw)+`}`).Data; len(x.New)+len(x.Gone) != 0 {
		t.Errorf("a copy changes something: %+v", x)
	}
	if code, _ := p.ask("POST", at+"/import", `{"take":true,"text":`+string(raw)+`}`, nil); code != 409 {
		t.Errorf("nothing is taken over: %d", code)
	}
	if x = plan(p, at, `{"usual":true,"clear":true}`).Data; len(x.New) != 2 || len(x.Gone) != 3 {
		t.Errorf("the template: %+v", x)
	}

	// From other name servers
	if code, body := p.ask("POST", at+"/import", `{"ask":true}`, nil); code != 409 {
		t.Errorf("a domain nobody has: %d %s", code, brief(body))
	}
	here.Names.Give("198.51.100.77", "tasinma.example", core.Record{Name: "ask", Type: "A", Value: "198.51.100.3"}, core.Record{Name: "@", Type: "TXT", Value: "found"})
	if x = plan(p, at, `{"ask":true}`).Data; len(x.New) != 2 || !x.Whole {
		t.Errorf("%+v", x)
	}
	here.Names.Give("203.0.113.80", "tasinma.example", core.Record{Name: "ask", Type: "A", Value: "198.51.100.3"})
	if code, body := p.ask("POST", at+"/import", `{"ask":true}`, nil); code != 409 || !strings.Contains(body, "zaten bu sunucu") {
		t.Errorf("this server is asked for its own records: %d %s", code, brief(body))
	}
	here.Names.Give("10.0.0.5", "tasinma.example", core.Record{Name: "ask", Type: "A", Value: "198.51.100.3"})
	for _, server := range []string{"10.0.0.5", "127.0.0.1", "169.254.169.254", "::1"} {
		if code, body := p.ask("POST", at+"/import", `{"ask":true,"server":"`+server+`"}`, nil); code != 422 {
			t.Errorf("a customer asks %s: %d %s", server, code, brief(body))
		}
	}
	if x = plan(boss, at, `{"ask":true,"server":"10.0.0.5"}`).Data; len(x.New) != 1 {
		t.Errorf("%+v", x)
	}

	// Somebody else
	kaan := enter(t, "kaan@yazilim.example")
	for _, path := range []string{"/file", "/import"} {
		if code, _ := kaan.get(at + path); code != 404 {
			t.Errorf("%s of somebody else: %d", path, code)
		}
	}
	for path, body := range map[string]string{"/import": `{"text":"x A 1.2.3.4","take":true}`, "/times": `{"refresh":600}`} {
		if code, _ := kaan.ask("POST", at+path, body, nil); code != 404 {
			t.Errorf("%s of somebody else: %d", path, code)
		}
	}
	if code, _ := kaan.ask("POST", at+"/import", `{"ask":true}`, nil); code != 404 {
		t.Errorf("asking for the domain of somebody else: %d", code)
	}
}

func TestSecondNameServer(t *testing.T) {
	boss := enter(t, "bora@panel.example")
	for _, email := range []string{"defne@kahve.example", "ege@ajans.example"} {
		p := enter(t, email)
		if code, _ := p.get("/dns/second"); code != 403 {
			t.Errorf("%s: %d", email, code)
		}
		if code, _ := p.ask("POST", "/dns/second", `{"address":"198.51.100.9"}`, nil); code != 403 {
			t.Errorf("%s: %d", email, code)
		}
	}
	for _, a := range []string{"", "ns2.example.net", "127.0.0.1", "0.0.0.0", "198.51.100.9; }; evil", "fe80::1%eth0"} {
		if code, body := boss.post("/dns/second", url.Values{"server": {"0"}, "address": {a}}); code != 422 {
			t.Errorf("%q: %d %s", a, code, brief(body))
		}
	}
	var made struct {
		Show []struct{ Value string } `json:"show"`
	}
	if code, body := boss.ask("POST", "/dns/second", `{"address":"198.51.100.9","name":"ns2 elsewhere"}`, &made); code != 200 || len(made.Show) != 1 || !strings.Contains(made.Show[0].Value, "hmac-sha256") {
		t.Fatalf("%d %s", code, brief(body))
	}
	secret := strings.Split(made.Show[0].Value, `"`)[3]
	last := func() string {
		c := here.Engine.Calls("dns.apply")
		return string(c[len(c)-1].In)
	}
	if !strings.Contains(last(), secret) || !strings.Contains(last(), `"addrs":["198.51.100.9"]`) {
		t.Errorf("the engine does not hear of it: %s", last())
	}
	if raw := here.Panel.Setting(t.Context(), "dns:seconds"); raw == "" || strings.Contains(raw, secret) || strings.Contains(raw, "198.51") {
		t.Error("the key lies open in the database")
	}
	type state struct {
		Seconds []panel.SecondState `json:"seconds"`
	}
	look := func() panel.SecondState {
		t.Helper()
		var s state
		if _, body := boss.ask("GET", "/dns/second", "", &s); len(s.Seconds) != 1 || strings.Contains(body, secret) {
			t.Fatalf("%s", body)
		}
		return s.Seconds[0]
	}
	s := look()
	if !s.Good || s.Zones == 0 || !strings.Contains(s.Conf, `zone "kahve.example" { type secondary; primaries { 203.0.113.80 key "`+s.Key+`"; }; file "kahve.example.db"; };`) {
		t.Errorf("%+v", s)
	}
	at := "/dns/second/" + itoa(s.ID)
	here.Names.Say("198.51.100.9", "kahve.example", 7)
	if s = look(); s.Good || len(s.Behind) != 1 || s.Behind[0].Why.EN != "Has an older version" {
		t.Errorf("%+v", s)
	}
	var z zoneAnswer
	defne := enter(t, "defne@kahve.example")
	zone, _ := zoneOf(t, defne, "kahve.example")
	defne.ask("GET", zone, "", &z)
	if len(z.Answers) != 2 || !z.Answers[0].Same || z.Answers[1].Same {
		t.Errorf("%+v", z.Answers)
	}
	here.Names.Say("198.51.100.9", "kahve.example", 0)
	if s = look(); s.Good || s.Behind[0].Why.EN != "Does not have this domain" {
		t.Errorf("%+v", s)
	}
	here.Names.Away("198.51.100.9", true)
	if s = look(); s.Fine != 0 || s.Behind[0].Why.EN != "Does not answer" {
		t.Errorf("%+v", s)
	}
	here.Names.Away("198.51.100.9", false)
	here.Names.Say("198.51.100.9", "kahve.example", 1)
	if code, _ := boss.get("/dns/second"); code != 200 {
		t.Errorf("the page: %d", code)
	}

	// ns2 leads there, in the old domains after a click and in new ones at once.
	if code, body := boss.post(at+"/use", nil); code != 200 {
		t.Errorf("%d %s", code, brief(body))
	}
	_, k := zoneOf(t, defne, "kahve.example")
	if got := lines(k); !slices.Contains(got, "ns2 A 198.51.100.9") || slices.Contains(got, "ns2 A 203.0.113.80") || !slices.Contains(got, "ns1 A 203.0.113.80") {
		t.Errorf("%q", got)
	}
	newZone(t, defne, "iki.example")
	if _, k = zoneOf(t, defne, "iki.example"); !slices.Contains(lines(k), "ns2 A 198.51.100.9") {
		t.Errorf("%q", lines(k))
	}

	if code, body := boss.ask("POST", at+"/key", `{}`, &made); code != 200 || strings.Contains(made.Show[0].Value, secret) || strings.Contains(last(), secret) {
		t.Errorf("the old key still counts: %d %s", code, brief(body))
	}
	if code, body := boss.ask("POST", "/dns/second", `{"address":"198.51.100.9"}`, nil); code != 422 {
		t.Errorf("twice the same: %d %s", code, brief(body))
	}
	if code, body := boss.post(at+"/remove", nil); code != 200 || !strings.Contains(last(), `"seconds":null`) {
		t.Errorf("%d %s %s", code, body, last())
	}
	if code, _ := boss.post(at+"/remove", nil); code != 404 {
		t.Errorf("gone twice: %d", code)
	}
}
