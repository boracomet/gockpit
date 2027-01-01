package web_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/stand/live"
)

var (
	here *live.Live
	site *httptest.Server
)

func TestMain(m *testing.M) {
	var err error
	if here, err = live.Start(context.Background(), 8443); err != nil {
		panic(err)
	}
	site = httptest.NewServer(here.Web.Handler())
	side = httptest.NewServer(here.Tools)
	code := m.Run()
	site.Close()
	side.Close()
	here.Stop()
	os.Exit(code)
}

type person struct {
	*testing.T
	*http.Client
}

func enter(t *testing.T, email string) person {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	p := person{t, &http.Client{Jar: jar}}
	code, body := p.post("/login", url.Values{"email": {email}, "password": {stand.Password}})
	if code != 200 || strings.Contains(body, `type="password"`) {
		t.Fatalf("%s cannot sign in: %d", email, code)
	}
	return p
}

var types string // the Content-Type of the last answer

func (p person) read(res *http.Response, err error) (int, string) {
	p.Helper()
	if err != nil {
		p.Fatal(err)
	}
	defer res.Body.Close()
	types = res.Header.Get("Content-Type")
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func (p person) get(path string) (int, string) { p.Helper(); return p.read(p.Get(site.URL + path)) }

func (p person) post(path string, v url.Values) (int, string) {
	p.Helper()
	return p.read(p.PostForm(site.URL+path, v))
}

func (p person) json(method, path, in string, out any) int {
	p.Helper()
	req, _ := http.NewRequest(method, site.URL+path, strings.NewReader(in))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	code, body := p.read(p.Do(req))
	if out != nil {
		if err := json.Unmarshal([]byte(body), out); err != nil {
			p.Fatalf("%s: %v in %s", path, err, body)
		}
	}
	return code
}

var link = regexp.MustCompile(`(?:href|src)="(/[^"#]*)"`)

// walk opens every page that can be reached by links.
func (p person) walk(f func(path, body string)) int {
	seen, todo := map[string]bool{}, []string{"/"}
	for len(todo) > 0 {
		at := todo[0]
		todo = todo[1:]
		kind := regexp.MustCompile(`\d+`).ReplaceAllString(strings.Split(at, "&")[0], "N")
		if seen[kind] {
			continue
		}
		seen[kind] = true
		code, body := p.get(at)
		if code != 200 {
			p.Errorf("%s: %d", at, code)
			continue
		}
		if !strings.HasPrefix(types, "text/html") {
			continue
		}
		f(at, body)
		for _, m := range link.FindAllStringSubmatch(body, -1) {
			if !strings.HasSuffix(m[1], "/open") { // leads out, to mail in the browser
				todo = append(todo, strings.ReplaceAll(m[1], "&amp;", "&"))
			}
		}
	}
	return len(seen)
}

func TestEveryPage(t *testing.T) {
	for _, who := range []string{"bora@panel.example", "ege@ajans.example", "defne@kahve.example"} {
		t.Run(who, func(t *testing.T) {
			for _, skin := range []string{"", "cpanel", "plesk"} {
				langs := []string{"tr", "en"}
				if skin == "" {
					langs = append(langs, "de", "es") // these lie in files
				}
				for _, lang := range langs {
					p := enter(t, who)
					if code, _ := p.post("/account/look", url.Values{"name": {"Deneme"}, "locale": {lang}, "skin": {skin}}); code != 200 {
						t.Fatalf("the look was not saved: %d", code)
					}
					n := p.walk(func(path, body string) {
						for _, bad := range []string{"<no value>", "ZgotmplZ", "%!", "map[", "&lt;nil&gt;", "0x14"} {
							if strings.Contains(body, bad) {
								t.Errorf("%s %s %s shows %q", skin, lang, path, bad)
							}
						}
						if !strings.Contains(body, `<html lang="`+lang) {
							t.Errorf("%s is not in %s", path, lang)
						}
						if !strings.Contains(body, "</html>") {
							t.Errorf("%s ends early", path)
						}
						if strings.Contains(body, " style=") || strings.Contains(body, "<script>") || strings.Contains(body, " onclick=") {
							t.Errorf("%s has something the browser will not run", path)
						}
					})
					if n < 18 {
						t.Errorf("%s %s: only %d pages were reached", skin, lang, n)
					}
				}
			}
		})
	}
}

// Nobody reaches what belongs to somebody else, neither to look nor to change.
func TestBorders(t *testing.T) {
	boss := enter(t, "bora@panel.example")
	var sites []struct {
		ID    int64  `json:"id"`
		Owner string `json:"owner"`
		Name  string `json:"domain"`
	}
	boss.json("GET", "/sites", "", &sites)
	var foreign string
	for _, s := range sites {
		if s.Owner == "defne@kahve.example" {
			foreign = "/sites/" + jsonID(s.ID)
		}
	}
	if foreign == "" {
		t.Fatal("the sample has no site of Defne")
	}
	var saved struct {
		Vault   struct{ ID int64 }
		Backups []struct {
			ID    string
			Place int64
			Site  int64
		}
		Person struct{ ID int64 }
	}
	her := jsonID(somebody(t, "defne@kahve.example").ID)
	boss.json("GET", "/backups?user="+her, "", &saved)
	if len(saved.Backups) == 0 || jsonID(saved.Person.ID) != her {
		t.Fatalf("the sample has no backup of Defne: %+v", saved)
	}
	whole := saved.Backups[0]
	for _, b := range saved.Backups { // other tests back up a single site
		if whole.Site != 0 {
			whole = b
		}
	}
	backup := "/backups/of/" + jsonID(saved.Vault.ID) + "/" + jsonID(whole.Place) + "/" + whole.ID
	if code, body := boss.get(backup); code != 200 || !strings.Contains(body, "info@kahve.example") {
		t.Fatalf("the backup does not open: %d", code)
	}
	// Defne has a storage of her own, with a backup in it.
	defne := enter(t, "defne@kahve.example")
	defne.send("/backups/places", `{"kind":"s3","name":"Defne S3","endpoint":"https://depo.kahve.example","bucket":"defne-kova","user":"DEFNE-ANAHTAR","password":"defne-gizli-anahtar"}`)
	place := defne.place("Defne S3")
	defne.send("/backups", `{}`)
	lies := defne.at(place.ID)
	if code, _ := defne.get(lies); code != 200 {
		t.Fatalf("the own backup does not open: %d", code)
	}
	own := "/backups/places/" + jsonID(place.ID)

	kaan := enter(t, "kaan@yazilim.example")
	if _, body := kaan.get("/backups/places"); strings.Contains(body, "efne") {
		t.Error("Kaan sees the storage of Defne")
	}
	for _, path := range []string{lies, lies + "/get", foreign, foreign + "/settings", foreign + "/speed", foreign + "/logs", foreign + "/backups", foreign + "/gate", foreign + "/rules", foreign + "/build", foreign + "/messages", foreign + "/cloudflare", foreign + "/watch", foreign + "/doctor", "/doctor", "/cloudflare/kahve.example", "/backups?user=" + her, "/import?user=" + her, backup, backup + "?path=sites", backup + "/get", "/backups/gone/1", "/backups/panel/file", "/databases/1", "/databases?user=1", "/mail/1", "/dns/1", "/customers", "/customers/1", "/plans", "/servers", "/servers/1", "/software", "/security", "/settings", "/files?site=" + strings.TrimPrefix(foreign, "/sites/")} {
		if code, body := kaan.get(path); code == 200 && !strings.HasPrefix(path, "/files") || strings.Contains(body, "wp-config") {
			t.Errorf("Kaan sees %s: %d", path, code)
		}
	}
	before := len(here.Engine.Calls(""))
	for path, in := range map[string]string{
		"/customers/" + her + "/move": `{"server":2}`, "/customers/" + her + "/move/clear": `{"anyway":true}`, own: `{"endpoint":"https://evil.example","password":"x"}`, own + "/test": `{}`, own + "/remove": `{}`, lies + "/restore": `{"all":true}`, lies + "/remove": `{}`, "/backups/places": `{"id":` + jsonID(place.ID) + `,"kind":"s3","name":"x","endpoint":"https://evil.example","bucket":"kova"}`,
		"/backups": `{"user":` + her + `}`, "/backups/plan": `{"user":` + her + `,"when":"0 1 * * *","keep":1}`, "/backups/look": `{"vault":1}`, backup + "/restore": `{"all":true}`, backup + "/remove": `{}`, "/backups/gone/1/erase": `{"confirm":"defne"}`, "/backups/places/1/test": `{}`, "/backups/places/1/remove": `{}`, "/backups/standard": `{"when":"","keep":1}`, "/backups/panel/password": `{}`, "/backups/panel": `{}`, "/backups/all": `{}`,
		foreign: `{"php":{"version":"8.2"}}`, foreign + "/remove": `{"confirm":"kahve.example"}`, foreign + "/run": `{"command":"id"}`, foreign + "/do/restart": `{}`, foreign + "/image": `{}`, foreign + "/build": `{"site":{"name":"x"}}`, foreign + "/build/start": `{"start":"soon"}`, foreign + "/build/publish": `{}`, foreign + "/build/do/php": `{}`, foreign + "/messages/1798770000-0123456789abcdef/remove": `{}`, foreign + "/compose": `{"compose":"services: {a: {image: x}}"}`, foreign + "/certificate": `{}`, foreign + "/gate": `{"mode":""}`, foreign + "/gate/rules": `{"do":"allow"}`, foreign + "/gate/ready": `{"name":"ai"}`, foreign + "/gate/do/remove": `{"at":1}`, foreign + "/rules/move": `{"path":"/x","code":403}`, foreign + "/rules/header": `{"name":"X-A","value":"b"}`, foreign + "/rules/keep": `{"files":"all"}`, foreign + "/rules/files": `{}`, foreign + "/rules/ready": `{"name":"shield"}`, foreign + "/rules/do/clear": `{}`, foreign + "/rules/read": `{"text":"RewriteEngine On"}`,
		foreign + "/cloudflare": `{"only":true}`, foreign + "/cloudflare/point": `{}`, foreign + "/test": `{"minutes":60}`, foreign + "/test/end": `{}`,
		"/cloudflare/kahve.example/purge": `{}`, "/cloudflare/kahve.example/records": `{"name":"@","type":"A","value":"192.0.2.1"}`, "/cloudflare/kahve.example/set/ssl": `{"value":"off"}`,
		"/import/fetch": `{"kind":"file","path":"/etc/shadow"}`, "/import/start": `{"user":` + her + `,"all":true}`, "/import/drop": `{"user":` + her + `}`, "/import/again": `{"user":` + her + `,"domain":"a.example"}`, "/import/give": `{"user":` + her + `,"to":2}`,
		foreign + "/watch": `{"every":0}`, foreign + "/watch/now": `{}`, foreign + "/doctor": `{"ids":[]}`, "/doctor": `{"ids":[]}`,
		"/databases/1/query": `{"sql":"select 1"}`, "/databases/1/open": `{}`, "/tools": `{"mysql":"adminer"}`, "/databases/cache": `{"name":"redis","memory":64,"user":1}`, "/databases/1/password": `{}`, "/databases/1/users": `{"name":"x","access":"all"}`, "/databases/1/users/access": `{"name":"x","access":"all"}`, "/databases/1/users/remove": `{"name":"x"}`, "/databases/1/remove": `{"confirm":"defne_wp"}`, "/mail/1/boxes": `{"name":"x","password":"Abcdefg-123456"}`, "/dns/1/records": `{"name":"@","type":"A","value":"192.0.2.1"}`,
		"/cron": `{"site":1,"when":"* * * * *","command":"id"}`, "/customers": `{"role":"admin","email":"x@y.example","name":"x"}`, "/customers/1/enter": `{}`, "/plans": `{"name":"x"}`,
		"/servers": `{"name":"x"}`, "/servers/1/reboot": `{}`, "/servers/1/http3": `{"on":false}`, "/servers/1/services/nginx/stop": `{}`, "/software/php-5.6": `{}`, "/security": `{"on":false}`, "/settings": `{}`, "/local/password": `{"email":"bora@panel.example","password":"Abcdefg-123456"}`, "/local/first": `{"email":"x@y.example","password":"Abcdefg-123456"}`,
	} {
		if code := kaan.json("POST", path, in, nil); code < 400 {
			t.Errorf("Kaan changes %s: %d", path, code)
		}
	}
	for _, c := range here.Engine.Calls("")[before:] {
		if c.Op != "sys.info" && c.Op != "software.list" && c.Op != "web.get" && c.Op != "mail.usage" && c.Op != "account.usage" && c.Op != "db.sizes" && c.Op != "cache.get" { // only looking
			t.Errorf("the engine was asked for %s", c.Op)
		}
	}
	if code := kaan.json("POST", "/backups/places", `{"id":1,"kind":"local","off":true}`, nil); code < 400 {
		t.Error("Kaan turns the backups on the server off")
	}
	// A reseller sees only the own customers.
	ege := enter(t, "ege@ajans.example")
	for _, path := range []string{lies, lies + "/get", backup, "/backups?user=" + her, "/import?user=" + her} {
		if code, _ := ege.get(path); code == 200 {
			t.Errorf("a reseller sees %s", path)
		}
	}
	for _, path := range []string{own, own + "/test", own + "/remove", lies + "/remove", lies + "/restore", "/customers/" + her + "/move", "/customers/" + her + "/move/clear", "/import/give"} {
		if code := ege.json("POST", path, `{"all":true,"user":`+her+`,"email":"yeni@ajans.example"}`, nil); code < 400 {
			t.Errorf("a reseller changes %s", path)
		}
	}
	if code, _ := ege.get("/servers"); code == 200 {
		t.Error("a reseller sees the servers")
	}
	for _, path := range []string{"/doctor", foreign + "/watch", foreign + "/doctor"} { // Defne is not a customer of Ege
		if code, _ := ege.get(path); code == 200 {
			t.Errorf("a reseller sees %s", path)
		}
		if code := ege.json("POST", path, `{"ids":[],"every":0}`, nil); code < 400 {
			t.Errorf("a reseller changes %s", path)
		}
	}
	if code := ege.json("POST", "/customers", `{"role":"admin","email":"boss@ajans.example","name":"x"}`, nil); code < 400 {
		t.Error("a reseller makes an administrator")
	}
	if code := ege.json("POST", "/customers/1/enter", `{}`, nil); code < 400 {
		t.Error("a reseller becomes the administrator")
	}

	// Addresses, names, logos and Google belong to one reseller. Customers have nothing to do with them.
	var signin struct {
		Addresses []struct {
			ID   int64  `json:"id"`
			User int64  `json:"user"`
			Name string `json:"name"`
		} `json:"addresses"`
		Reseller panel.ResellerSet `json:"reseller"`
	}
	ege.json("GET", "/signin", "", &signin)
	if len(signin.Addresses) == 0 {
		t.Fatal("the sample has no address of Ege")
	}
	theirs, owner := "/signin/"+jsonID(signin.Addresses[0].ID), jsonID(signin.Addresses[0].User)
	seller := enter(t, made(t, somebody(t, "bora@panel.example"), panel.Reseller, "arda@host.example").Email)
	defer func() {
		if u := somebody(t, "arda@host.example"); u != nil {
			_, _ = here.Panel.RemovePerson(context.Background(), somebody(t, "bora@panel.example"), u.ID, u.Account, false)
		}
	}()
	change := map[string]string{
		theirs + "/check": `{}`, theirs + "/remove": `{}`, theirs + "/google": `{"client":"1-x.apps.googleusercontent.com","secret":"sample-secret"}`, theirs + "/google/off": `{}`,
		"/signin/0/google": `{"client":"1-x.apps.googleusercontent.com","secret":"sample-secret"}`, "/signin/0/google/off": `{}`, "/signin/duty": `{"who":""}`,
		"/signin/addresses": `{"user":` + owner + `,"name":"panel.other.example"}`, "/customers/" + owner + "/addresses": `{"on":true}`, "/customers/" + owner + "/second/remove": `{}`,
	}
	mine := map[string]string{ // these always mean whoever asks
		"/signin/brand": `{"user":` + owner + `,"name":"Taken over"}`, "/signin/customers": `{"user":` + owner + `,"on":true}`, "/signin/logo/remove": `{"user":` + owner + `}`,
	}
	for name, p := range map[string]person{"a customer": kaan, "another reseller": seller} {
		for _, path := range []string{theirs, "/signin/0", "/signin/logo?user=" + owner} {
			if code, _ := p.get(path); code == 200 {
				t.Errorf("%s sees %s", name, path)
			}
		}
		for path, in := range change {
			if code := p.json("POST", path, in, nil); code < 400 {
				t.Errorf("%s changes %s: %d", name, path, code)
			}
		}
		for path, in := range mine {
			if code := p.json("POST", path, in, nil); code < 400 && name == "a customer" {
				t.Errorf("%s changes %s: %d", name, path, code)
			}
		}
	}
	if code, _ := kaan.get("/signin"); code == 200 {
		t.Error("a customer sees the addresses")
	}
	if _, body := seller.get("/signin"); strings.Contains(body, "ajans") {
		t.Error("another reseller sees the addresses of Ege")
	}
	var after = signin
	ege.json("GET", "/signin", "", &after)
	if after.Reseller != signin.Reseller || len(after.Addresses) != len(signin.Addresses) {
		t.Errorf("somebody changed what belongs to Ege: %+v", after)
	}
	if code := ege.json("POST", "/signin/0/google", `{"client":"1-x.apps.googleusercontent.com","secret":"sample-secret"}`, nil); code < 400 {
		t.Error("a reseller sets up Google for the whole panel")
	}
	// Passkeys of others
	lady := somebody(t, "defne@kahve.example")
	withKey(t, lady, visit("main.example"), &stand.Device{})
	defer func() {
		_ = here.Panel.DropSecond(context.Background(), somebody(t, "bora@panel.example"), lady.ID)
	}()
	keys, err := here.Panel.Passkeys(context.Background(), lady)
	if err != nil || len(keys) == 0 {
		t.Fatal(err)
	}
	for path, in := range map[string]string{"": `{"name":"x"}`, "/remove": `{"password":"` + stand.Password + `"}`} {
		if code := kaan.json("POST", "/account/passkeys/"+jsonID(keys[0].ID)+path, in, nil); code != 404 {
			t.Errorf("Kaan changes a passkey of Defne: %d", code)
		}
	}
	if code := ege.json("POST", "/customers/"+jsonID(lady.ID)+"/second/remove", `{}`, nil); code < 400 {
		t.Error("a reseller takes away the second step of somebody else's customer")
	}
}

func jsonID(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestStrangers(t *testing.T) {
	p := person{t, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, path := range []string{"/", "/sites", "/account", "/files", "/tasks/1", "/customers"} {
		if code, _ := p.get(path); code != 303 && code != 302 {
			t.Errorf("%s: %d", path, code)
		}
		if code := p.json("GET", path, "", nil); code != 401 {
			t.Errorf("%s as JSON: %d", path, code)
		}
	}
	if code := p.json("POST", "/local/password", `{"email":"bora@panel.example","password":"Abcdefg-123456"}`, nil); code < 400 {
		t.Errorf("a stranger changes the password: %d", code)
	}
}

func TestOtherSites(t *testing.T) {
	p := enter(t, "bora@panel.example")
	req, _ := http.NewRequest("POST", site.URL+"/account/look", strings.NewReader("name=Kotu&locale=tr"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if code, _ := p.read(p.Do(req)); code != 403 {
		t.Errorf("a form of another site gets %d", code)
	}
}

func TestWrongPasswords(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	p := person{t, &http.Client{Jar: jar}}
	last := 0
	for range 30 {
		last, _ = p.post("/login", url.Values{"email": {"kaan@yazilim.example"}, "password": {"yanlis-parola"}})
		if last == 429 {
			break
		}
		if last < 400 {
			t.Fatalf("a wrong password gets %d", last)
		}
	}
	if last != 429 {
		t.Errorf("nobody stops the guessing: %d", last)
	}
}
