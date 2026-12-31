package web_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/stand"
)

const (
	device  = "10.71.12.2:50100" // one of the sample
	outside = "203.0.113.7:50100"
)

// caller asks the panel from an address of its choice.
type caller struct {
	*testing.T
	from   string
	cookie *http.Cookie
	head   map[string]string
}

func (c caller) ask(method, path, body string) (int, string) {
	c.Helper()
	r := httptest.NewRequest(method, "https://panel.example"+path, strings.NewReader(body))
	r.RemoteAddr = c.from
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.head {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	here.Web.Handler().ServeHTTP(w, r)
	raw, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(raw)
}

func (c caller) at(from string) caller { c.from = from; return c }

// session signs somebody in while the door is open.
func session(t *testing.T, email string) caller {
	t.Helper()
	r := httptest.NewRequest("POST", "https://panel.example/login", strings.NewReader(url.Values{"email": {email}, "password": {stand.Password}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = device
	w := httptest.NewRecorder()
	here.Web.Handler().ServeHTTP(w, r)
	all := w.Result().Cookies()
	if len(all) == 0 {
		t.Fatalf("%s got no session: %d", email, w.Code)
	}
	return caller{T: t, from: outside, cookie: all[0], head: map[string]string{"Accept": "application/json"}}
}

// shut closes the panel for a test, as if somebody had confirmed it.
func shut(t *testing.T, door string) {
	t.Helper()
	look := func() {
		if _, err := here.Panel.LookVPN(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	here.Engine.VPN.Set(func(s *engine.VPNState) { s.Door, s.Trial, s.Until = door, "", 0 })
	look()
	t.Cleanup(func() {
		here.Engine.VPN.Set(func(s *engine.VPNState) { s.Door, s.Trial, s.Until, s.Slit = "", "", 0, false })
		if _, err := here.Panel.LookVPN(context.WithoutCancel(t.Context())); err != nil { // the context of a test ends before this
			t.Error(err)
		}
	})
}

func (c caller) want(code int, method, path, body string) string {
	c.Helper()
	got, text := c.ask(method, path, body)
	if got != code {
		c.Errorf("%s %s from %s: %d instead of %d: %.200s", method, path, c.from, got, code, text)
	}
	return text
}

func appPassword(c caller) string {
	c.Helper()
	var d struct {
		Show []struct{ Value string }
	}
	if err := json.Unmarshal([]byte(c.want(200, "POST", "/account/tokens", `{"name":"program"}`)), &d); err != nil || len(d.Show) == 0 {
		c.Fatal("no app password")
	}
	return d.Show[0].Value
}

func TestDoorForAdministrators(t *testing.T) {
	boss, ege, defne := session(t, "bora@panel.example"), session(t, "ege@ajans.example"), session(t, "defne@kahve.example")
	token := caller{T: t, from: outside, head: map[string]string{"Authorization": "Bearer " + appPassword(boss)}}
	theirs := caller{T: t, from: outside, head: map[string]string{"Authorization": "Bearer " + appPassword(defne)}}
	// The administrator looks at the panel as Defne.
	r := httptest.NewRequest("POST", "https://panel.example/customers/"+idOf(t, boss, "defne@kahve.example")+"/enter", nil)
	r.RemoteAddr = device
	r.AddCookie(boss.cookie)
	w := httptest.NewRecorder()
	here.Web.Handler().ServeHTTP(w, r)
	as := caller{T: t, from: outside, head: boss.head}
	for _, k := range w.Result().Cookies() {
		if k.Name == boss.cookie.Name {
			as.cookie = k
		}
	}
	const tools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	as.want(200, "GET", "/sites", "")
	token.want(200, "POST", "/mcp", tools)

	shut(t, core.DoorAdmins)
	for _, path := range []string{"/", "/sites", "/servers", "/servers/1", "/settings", "/security", "/software", "/vpn", "/scan", "/account", "/search", "/files", "/no-such-page"} {
		for name, c := range map[string]caller{"session": boss, "app password": token} {
			if path == "/no-such-page" {
				continue
			}
			if text := c.want(403, "GET", path, ""); !strings.Contains(text, `"vpn"`) {
				t.Errorf("%s of the administrator at %s: not told why: %.200s", name, path, text)
			}
			c.at(device).want(200, "GET", path, "")
		}
	}
	as.want(403, "GET", "/sites", "")
	as.at(device).want(200, "GET", "/sites", "")
	token.want(403, "POST", "/mcp", tools)
	token.want(403, "POST", "/api/list_servers", "{}")
	token.want(403, "GET", "/api", "")
	token.at(device).want(200, "POST", "/api/list_servers", "{}")
	theirs.want(200, "POST", "/api/list_sites", "{}")
	token.at(device).want(200, "POST", "/mcp", tools)
	before := len(here.Engine.Calls("sys.reboot"))
	boss.want(403, "POST", "/servers/1/reboot", "{}")
	boss.want(403, "POST", "/vpn/open", "{}")
	if len(here.Engine.Calls("sys.reboot")) != before {
		t.Error("an order from outside reached the engine")
	}
	// Everybody else goes on as before, and learns from the pages of administrators only that they are closed.
	for _, c := range []caller{ege, defne, theirs} {
		c.want(200, "GET", "/sites", "")
		c.want(403, "GET", "/servers", "")
	}
	ege.want(200, "GET", "/customers", "")
	caller{T: t, from: outside}.want(403, "GET", "/settings", "")
	caller{T: t, from: outside}.want(200, "GET", "/login", "")
	// A browser gets a page that says why.
	page := boss
	page.head = map[string]string{"Accept": "text/html", "Accept-Language": "tr"}
	if text := page.want(403, "GET", "/", ""); !strings.Contains(text, "Burası yalnızca VPN ile açılır") || !strings.Contains(text, "/login") {
		t.Errorf("the page does not say why: %.300s", text)
	}
	// Nothing a request says about itself counts, and neither do the server's own addresses.
	for _, h := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "X-Client-IP", "CF-Connecting-IP", "True-Client-IP"} {
		c := boss
		c.head = map[string]string{"Accept": "application/json", h: "10.71.12.2"}
		if h == "Forwarded" {
			c.head[h] = "for=10.71.12.2"
		}
		c.want(403, "GET", "/servers", "")
	}
	for _, from := range []string{"10.71.12.1:4000", "127.0.0.1:4000", "[::1]:4000", "10.71.13.2:4000", "[::ffff:203.0.113.7]:4000", "[fe80::1%eth0]:4000", "", "10.71.12.2"} {
		boss.at(from).want(403, "GET", "/servers", "")
	}
	boss.at("[::ffff:10.71.12.2]:4000").want(200, "GET", "/servers", "")
}

func idOf(t *testing.T, boss caller, email string) string {
	t.Helper()
	var d struct {
		People []struct {
			ID    int64
			Email string
		}
	}
	if err := json.Unmarshal([]byte(boss.want(200, "GET", "/customers", "")), &d); err != nil {
		t.Fatal(err)
	}
	for _, p := range d.People {
		if p.Email == email {
			return jsonID(p.ID)
		}
	}
	t.Fatal("no such person")
	return ""
}

// An administrator from outside gets the same answer for the right password as for a wrong one.
func TestDoorSignIn(t *testing.T) {
	try := func(from, email, password string) (int, string) {
		return caller{T: t, from: from, head: map[string]string{"Accept": "application/json"}}.ask("POST", "/login", `{"email":"`+email+`","password":"`+password+`"}`)
	}
	shut(t, core.DoorAdmins)
	right, a := try("198.51.100.1:1", "bora@panel.example", stand.Password)
	wrong, b := try("198.51.100.2:1", "bora@panel.example", "Falsche-Parola-1")
	nobody, c := try("198.51.100.3:1", "nobody@panel.example", "Falsche-Parola-1")
	if right != 401 || wrong != 401 || nobody != 401 || a != b || b != c || !strings.Contains(a, "VPN") {
		t.Errorf("the answers differ:\n%d %s\n%d %s\n%d %s", right, a, wrong, b, nobody, c)
	}
	if code, text := try("198.51.100.4:1", "defne@kahve.example", stand.Password); code >= 400 {
		t.Errorf("a customer cannot sign in from outside: %d %s", code, text)
	}
	if code, text := try("10.71.12.3:1", "bora@panel.example", stand.Password); code >= 400 {
		t.Errorf("the administrator cannot sign in over the VPN: %d %s", code, text)
	}
}

func TestDoorForEverybody(t *testing.T) {
	boss, defne := session(t, "bora@panel.example"), session(t, "defne@kahve.example")
	shut(t, core.DoorAll)
	for _, c := range []caller{boss, defne, {T: t, from: outside}} {
		for _, path := range []string{"/", "/login", "/forgot", "/sites", "/reset/abc"} {
			c.want(403, "GET", path, "")
		}
		c.want(403, "POST", "/login", `{"email":"defne@kahve.example","password":"`+stand.Password+`"}`)
		c.want(403, "POST", "/mcp", `{}`)
		c.want(403, "POST", "/api/list_sites", `{}`)
	}
	boss.at(device).want(200, "GET", "/", "")
	defne.at(device).want(200, "GET", "/", "")
	// Programs of others still reach what was made for them. Each of these asks for its own secret.
	stranger := caller{T: t, from: outside}
	stranger.want(200, "GET", "/static/app.css", "")
	for path, body := range map[string]string{"/hook/not-the-secret": "{}", "/join": `{"token":"wrong"}`} {
		if _, text := stranger.ask("POST", path, body); strings.Contains(text, `"vpn"`) || strings.Contains(text, "VPN") {
			t.Errorf("%s does not answer programs from outside: %.200s", path, text)
		}
	}
	stranger.want(200, "GET", "/join/gockpit", "")
}

// The outside closes only for somebody who came through, and opens again by itself.
func TestDoorTrial(t *testing.T) {
	boss := session(t, "bora@panel.example")
	shut(t, core.DoorOpen)
	calls := func(op string) int { return len(here.Engine.Calls(op)) }
	n := calls("vpn.close")
	if text := boss.want(409, "POST", "/vpn/close", `{"door":"admins"}`); !strings.Contains(text, "203.0.113.7") {
		t.Errorf("not told where the request came from: %s", text)
	}
	forged := boss
	forged.head = map[string]string{"Accept": "application/json", "X-Forwarded-For": "10.71.12.2", "X-Real-IP": "10.71.12.2"}
	forged.want(409, "POST", "/vpn/close", `{"door":"admins"}`)
	if calls("vpn.close") != n {
		t.Fatal("the door was closed for somebody outside")
	}
	boss.at(device).want(422, "POST", "/vpn/close", `{"door":"nobody"}`)
	boss.at(device).want(200, "POST", "/vpn/close", `{"door":"admins"}`)
	boss.want(403, "GET", "/servers", "")
	boss.want(403, "POST", "/vpn/keep", "{}")
	// The minute passes.
	here.Engine.VPN.Set(func(s *engine.VPNState) { s.Until = time.Now().Unix() - 1 })
	if _, err := here.Panel.LookVPN(t.Context()); err != nil {
		t.Fatal(err)
	}
	boss.want(200, "GET", "/servers", "")
	boss.at(device).want(409, "POST", "/vpn/keep", "{}")
	// And this time somebody says yes.
	boss.at(device).want(200, "POST", "/vpn/close", `{"door":"admins"}`)
	boss.at(device).want(200, "POST", "/vpn/keep", "{}")
	boss.want(403, "GET", "/servers", "")
	// Nobody saws off the branch they sit on.
	boss.at(device).want(409, "POST", "/vpn/devices/remove", `{"name":"Bora iPhone"}`)
	boss.at(device).want(409, "POST", "/vpn/drop", "{}")
	boss.at(device).want(200, "POST", "/vpn/open", "{}")
	boss.want(200, "GET", "/servers", "")
}

func TestVPNBorders(t *testing.T) {
	boss, ege, defne := session(t, "bora@panel.example"), session(t, "ege@ajans.example"), session(t, "defne@kahve.example")
	token := caller{T: t, from: device, head: map[string]string{"Authorization": "Bearer " + appPassword(boss)}}
	orders := map[string]string{"/vpn/make": "{}", "/vpn/drop": "{}", "/vpn/devices": `{"name":"x","kind":"mac"}`, "/vpn/devices/remove": `{"name":"MacBook"}`, "/vpn/own": `{"nets":["203.0.113.7"]}`, "/vpn/at": `{"at":"203.0.113.9"}`, "/vpn/close": `{"door":"all"}`, "/vpn/keep": "{}", "/vpn/open": "{}"}
	count := func() (n int) {
		for _, c := range here.Engine.Calls("") {
			if strings.HasPrefix(c.Op, "vpn.") && c.Op != "vpn.get" {
				n++
			}
		}
		return n
	}
	n := count()
	for path, body := range orders {
		for _, c := range []caller{ege.at(device), defne.at(device), token} {
			c.want(403, "POST", path, body)
		}
		if code, _ := (caller{T: t, from: device, head: map[string]string{"Accept": "application/json"}}).ask("POST", path, body); code != 401 {
			t.Errorf("%s answers a stranger with %d", path, code)
		}
	}
	defne.want(403, "GET", "/vpn", "")
	ege.want(403, "GET", "/vpn", "")
	if count() != n {
		t.Error("somebody who may not reached the engine")
	}
	// Ranges in which strangers live.
	for _, bad := range []string{"0.0.0.0/0", "::/0", "0.0.0.0/1", "8.0.0.0/8", "203.0.113.0/16", "2000::/3", "127.0.0.1", "::1", "169.254.0.0/16", "224.0.0.1", "10.0.0.0/7", "::ffff:0.0.0.0/96", "words"} {
		if text := boss.want(422, "POST", "/vpn/own", `{"nets":["`+bad+`"]}`); !strings.Contains(text, `"nets"`) {
			t.Errorf("%s: %s", bad, text)
		}
	}
}

// The key of a device is shown once and stands nowhere afterwards.
func TestVPNDevice(t *testing.T) {
	boss := session(t, "bora@panel.example")
	var d struct {
		Data struct{ Name, Kind, File, QR string }
		Show []struct{ Name, Value, Image, File, Link string }
	}
	if err := json.Unmarshal([]byte(boss.want(200, "POST", "/vpn/devices", `{"name":" Yeni telefon ","kind":"android"}`)), &d); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { boss.want(200, "POST", "/vpn/devices/remove", `{"name":"Yeni telefon"}`) })
	private := ""
	for l := range strings.Lines(d.Data.File) {
		if k, v, _ := strings.Cut(strings.TrimSpace(l), " = "); k == "PrivateKey" {
			private = v
		}
	}
	if !core.VPNKey(private) || !strings.Contains(d.Data.File, "AllowedIPs = 10.71.12.1/32\n") || strings.Contains(d.Data.File, "0.0.0.0") || strings.Contains(d.Data.File, "DNS") {
		t.Errorf("the file is wrong: %s", strings.ReplaceAll(d.Data.File, private, "…"))
	}
	if !strings.HasPrefix(d.Data.QR, "data:image/png;base64,") || len(d.Show) != 4 || d.Show[1].Image != d.Data.QR || d.Show[2].Value != d.Data.File {
		t.Error("the picture or the file is missing")
	}
	calls := here.Engine.Calls("vpn.add")
	if sent := string(calls[len(calls)-1].In); strings.Contains(sent, private) {
		t.Error("the private key went to the engine")
	}
	if strings.Contains(boss.want(200, "GET", "/vpn", ""), private) || strings.Contains(here.Panel.Setting(t.Context(), "vpn"), private) {
		t.Error("the private key was kept")
	}
	boss.want(422, "POST", "/vpn/devices", `{"name":"Yeni telefon","kind":"android"}`)
	boss.want(422, "POST", "/vpn/devices", `{"name":"","kind":"android"}`)
	boss.want(422, "POST", "/vpn/devices", `{"name":"a\nb","kind":"android"}`)
	boss.want(422, "POST", "/vpn/devices", `{"name":"x","kind":"toaster"}`)
	// Without scripts there is a page for it.
	page := boss
	page.head = map[string]string{"Accept": "text/html"}
	text := page.want(200, "POST", "/vpn/devices", `{"name":"Eski tarayici","kind":"mac"}`)
	boss.want(200, "POST", "/vpn/devices/remove", `{"name":"Eski tarayici"}`)
	if !strings.Contains(text, "data:application/octet-stream;base64,") || strings.Contains(text, "ZgotmplZ") {
		t.Error("the page without scripts lacks the file")
	}
}

// Git services and new servers get the address outside, also when the page is read over the VPN.
func TestOutsideAddress(t *testing.T) {
	boss := session(t, "bora@panel.example")
	r := httptest.NewRequest("GET", "https://10.71.12.1:8443/ai", nil)
	r.RemoteAddr = device
	r.AddCookie(boss.cookie)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	here.Web.Handler().ServeHTTP(w, r)
	var d struct{ Address, SSH string }
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Address != "https://10.71.12.1:8443/mcp" || strings.Contains(d.SSH, "10.71.12.1") {
		t.Errorf("%+v", d)
	}
}

// tool asks at the port where phpMyAdmin and Adminer answer.
func (c caller) tool(path string, cookies ...*http.Cookie) (*http.Response, string) {
	c.Helper()
	r := httptest.NewRequest("GET", "https://panel.example:8445"+path, nil)
	r.RemoteAddr = c.from
	for _, k := range append(cookies, c.cookie) {
		if k != nil {
			r.AddCookie(k)
		}
	}
	w := recorder{httptest.NewRecorder()}
	here.Tools.ServeHTTP(w, r)
	raw, _ := io.ReadAll(w.Result().Body)
	return w.Result(), string(raw)
}

// recorder is what the relay to the engine needs in addition.
type recorder struct{ *httptest.ResponseRecorder }

func (recorder) CloseNotify() <-chan bool { return nil }

// The second port has the same door as the first one.
func TestDoorOfTheTools(t *testing.T) {
	boss, defne := session(t, "bora@panel.example"), session(t, "defne@kahve.example")
	var mine struct{ Databases []struct{ ID int64 } }
	if err := json.Unmarshal([]byte(defne.want(200, "GET", "/databases", "")), &mine); err != nil || len(mine.Databases) == 0 {
		t.Fatal("no database in the sample")
	}
	open := "/databases/" + strconv.FormatInt(mine.Databases[0].ID, 10) + "/open"
	ticket := func(c caller) string {
		t.Helper()
		var d struct{ Data struct{ URL string } }
		if err := json.Unmarshal([]byte(c.want(200, "POST", open, "{}")), &d); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(d.Data.URL)
		if err != nil || !strings.HasPrefix(u.Path, "/enter/") {
			t.Fatalf("not a ticket: %q", d.Data.URL)
		}
		return u.Path
	}
	// visit opens a tool from inside and returns where it is, with its cookie.
	visit := func(c caller) (string, *http.Cookie) {
		t.Helper()
		res, _ := c.at(device).tool(ticket(c.at(device)))
		if res.StatusCode != http.StatusSeeOther || len(res.Cookies()) != 1 {
			t.Fatalf("a visit from inside gave %d", res.StatusCode)
		}
		return res.Header.Get("Location"), res.Cookies()[0]
	}
	want := func(name string, code int, c caller, path string, cookies ...*http.Cookie) {
		t.Helper()
		if res, body := c.tool(path, cookies...); res.StatusCode != code {
			t.Errorf("%s: %d instead of %d: %.200s", name, res.StatusCode, code, body)
		}
	}

	t.Run("administrators", func(t *testing.T) {
		before, key := visit(boss)
		want("while the door is open", 200, boss, before, key)
		shut(t, core.DoorAdmins)
		want("an administrator outside with a ticket", http.StatusGone, boss, ticket(boss.at(device)))
		home, k := visit(boss)
		want("an administrator inside", 200, boss.at(device), home, k)
		want("the visit from before, from outside", http.StatusGone, boss, before, key)
		want("a new one taken outside", http.StatusGone, boss, home, k)
		home, k = visit(defne)
		want("a customer outside", 200, defne, home, k)
	})
	t.Run("everybody", func(t *testing.T) {
		home, k := visit(defne)
		shut(t, core.DoorAll)
		for name, path := range map[string]string{"a ticket": ticket(defne.at(device)), "a visit": home, "a file": "/static/app.css", "nothing": "/", "a hook": "/hook/x"} {
			want(name+" from outside", http.StatusForbidden, defne, path, k)
		}
		want("the visit goes on inside", 200, defne.at(device), home, k)
		want("a file inside", 200, defne.at(device), "/static/app.css")
	})
}

// The address of a visit is the one the person sees the panel at, also when that is an address in the VPN.
func TestVisitOverTheVPN(t *testing.T) {
	defne := session(t, "defne@kahve.example")
	var mine struct{ Databases []struct{ ID int64 } }
	if err := json.Unmarshal([]byte(defne.want(200, "GET", "/databases", "")), &mine); err != nil || len(mine.Databases) == 0 {
		t.Fatal("no database in the sample")
	}
	for host, want := range map[string]string{"10.71.12.1:8443": "https://10.71.12.1:8445/enter/", "[fd7a:115c:a1e0::1]:8443": "https://[fd7a:115c:a1e0::1]:8445/enter/", "panel.example": "https://panel.example:8445/enter/"} {
		r := httptest.NewRequest("POST", "https://"+host+"/databases/"+strconv.FormatInt(mine.Databases[0].ID, 10)+"/open", nil)
		r.RemoteAddr = device
		r.Header.Set("Accept", "application/json")
		r.AddCookie(defne.cookie)
		w := httptest.NewRecorder()
		here.Web.Handler().ServeHTTP(w, r)
		var d struct{ Data struct{ URL string } }
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || !strings.HasPrefix(d.Data.URL, want) {
			t.Errorf("seen at %s, sent to %q", host, d.Data.URL)
		}
	}
}
