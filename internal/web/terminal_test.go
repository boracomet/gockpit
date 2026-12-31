package web_test

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// tty is a terminal as the browser has it.
type tty struct {
	*testing.T
	*websocket.Conn
	seen string
	end  string
	code string
}

// try opens a WebSocket and tells the status when it does not work. head changes the header a browser sends.
func (p person) try(path string, head func(http.Header)) (*websocket.Conn, int) {
	p.Helper()
	h := http.Header{"Origin": {site.URL}, "Sec-Fetch-Site": {"same-origin"}}
	if head != nil {
		head(h)
	}
	w, res, err := websocket.Dial(p.Context(), strings.Replace(site.URL, "http", "ws", 1)+path, &websocket.DialOptions{HTTPClient: p.Client, HTTPHeader: h})
	if err != nil {
		if res == nil {
			p.Fatal(err)
		}
		return nil, res.StatusCode
	}
	w.SetReadLimit(1 << 20)
	p.Cleanup(func() { _ = w.CloseNow() })
	return w, 101
}

func (p person) sit(path, word string) *tty {
	p.Helper()
	w, code := p.try(path, nil)
	if w == nil {
		p.Fatalf("%s: %d", path, code)
	}
	t := &tty{T: p.T, Conn: w}
	t.tell(map[string]any{"cols": 100, "rows": 30, "word": word})
	return t
}

func (t *tty) tell(v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := t.Write(t.Context(), websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

func (t *tty) keys(s string) {
	t.Helper()
	if err := t.Write(t.Context(), websocket.MessageBinary, []byte(s)); err != nil {
		t.Fatal(err)
	}
}

// until reads until text is on the screen or the terminal is over.
func (t *tty) until(text string) bool {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	for !strings.Contains(t.seen, text) {
		kind, b, err := t.Read(ctx)
		if err != nil {
			return false
		}
		if kind == websocket.MessageBinary {
			t.seen += string(b)
			t.tell(map[string]int{"took": len(b)})
			continue
		}
		var m struct{ Open, End, Code string }
		_ = json.Unmarshal(b, &m)
		if m.End != "" {
			t.end, t.code = m.End, m.Code
		}
	}
	return true
}

// over waits until the panel ends the terminal.
func (t *tty) over(why string) {
	t.Helper()
	if t.until("\x00") || t.end == "" {
		t.Fatalf("the terminal is still open")
	}
	if !strings.Contains(t.end, why) {
		t.Fatalf("it ended with %q, want %q", t.end, why)
	}
}

func shells(t *testing.T, want int) {
	t.Helper()
	for range 100 {
		if here.Engine.Shells() == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%d terminals run, want %d", here.Engine.Shells(), want)
}

func shellWho(t *testing.T, email string) panel.User {
	t.Helper()
	for _, x := range must(here.Panel.People(t.Context(), must(here.Panel.Root(t.Context())), "")) {
		if x.Email == email {
			return x
		}
	}
	t.Fatal("nobody is called " + email)
	return panel.User{}
}

// mert is a customer of these tests alone: a terminal gives an account its home, and Kaan of the other tests has none.
func mert(t *testing.T) {
	t.Helper()
	root := must(here.Panel.Root(t.Context()))
	for _, x := range must(here.Panel.People(t.Context(), root, "")) {
		if x.Email == "mert@yazilim.example" {
			return
		}
	}
	l := core.Limits{Domains: 1, Disk: 100, RAM: 128, CPU: 10, Procs: 40, IOPS: 100, IO: 5, Traffic: 100, Databases: 1, Mailboxes: 1, FTP: 1, Cron: 1, Backups: 1}
	small := must(here.Panel.SavePlan(t.Context(), root, panel.Plan{Name: "Küçük", Role: panel.Customer, Limits: l}))
	must(here.Panel.AddPerson(t.Context(), root, panel.NewPerson{Role: panel.Customer, Email: "mert@yazilim.example", Name: "Mert Yazılım", Account: "mert", Password: stand.Password, Plan: small, Locale: "tr"}))
}

func allow(t *testing.T, email string, on bool) {
	t.Helper()
	if err := here.Panel.SetShell(t.Context(), must(here.Panel.Root(t.Context())), shellWho(t, email).ID, on); err != nil {
		t.Fatal(err)
	}
}

func TestTerminal(t *testing.T) {
	allow(t, "defne@kahve.example", true)
	defer allow(t, "defne@kahve.example", false)
	d := enter(t, "defne@kahve.example")
	s := d.sit("/sites/1/terminal/open", "")
	if !s.until("site-1@panel") {
		t.Fatalf("no prompt: %q %q", s.seen, s.end)
	}
	s.keys("size\r")
	if !s.until("30 100") {
		t.Errorf("the first size: %q", s.seen)
	}
	s.tell(map[string]int{"cols": 77, "rows": 22})
	s.keys("size\r")
	if !s.until("22 77") {
		t.Errorf("another size: %q", s.seen)
	}
	s.keys("flood 3000000\r")
	if !s.until("end of the flood") || strings.Count(s.seen, "x") != 3000000 {
		t.Errorf("%d of 3000000 letters came", strings.Count(s.seen, "x"))
	}
	s.keys("exit\r")
	s.over("kapandı")
	if s.code != "" {
		t.Errorf("a normal end has the code %s", s.code)
	}
	shells(t, 0)
	log := must(here.Panel.Activity(t.Context(), must(here.Panel.Root(t.Context())), 2))
	for range 50 { // the end is written a moment after it
		if log[0].Action == "terminal.close" {
			break
		}
		time.Sleep(20 * time.Millisecond)
		log = must(here.Panel.Activity(t.Context(), must(here.Panel.Root(t.Context())), 2))
	}
	if len(log) != 2 || log[1].Action != "terminal.open" || log[0].Action != "terminal.close" || log[1].Detail != "kahve.example" || !strings.HasPrefix(log[0].Detail, "kahve.example · 0:00:") || log[1].Email != "defne@kahve.example" || log[1].IP != "127.0.0.1" {
		t.Errorf("the activity list says %+v", log)
	}

	// The whole account, and the page closes without a word.
	s = d.sit("/terminal/open", "")
	if !s.until("defne@panel") {
		t.Fatalf("no prompt: %q %q", s.seen, s.end)
	}
	shells(t, 1)
	_ = s.CloseNow()
	shells(t, 0)

	// A browser that takes nothing more stops the program and does not fill the memory of the panel.
	s = d.sit("/terminal/open", "")
	s.until("defne@panel")
	s.keys("flood 50000000\r")
	n := 0
	for {
		ctx, stop := context.WithTimeout(t.Context(), 700*time.Millisecond)
		_, b, err := s.Read(ctx)
		stop()
		if n += len(b); err != nil {
			break
		}
	}
	if n < 100<<10 || n > 400<<10 {
		t.Errorf("%d bytes came although nobody took them", n)
	}
	_ = s.CloseNow()
	shells(t, 0)
}

// Nobody else gets in.
func TestTerminalBorders(t *testing.T) {
	mert(t)
	d, k, b, g := enter(t, "defne@kahve.example"), enter(t, "mert@yazilim.example"), enter(t, "bora@panel.example"), person{t, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	before := len(here.Engine.Calls("term.open"))
	refused := func(name string, p person, path string, want int, head func(http.Header)) {
		t.Helper()
		if _, code := p.try(path, head); code != want {
			t.Errorf("%s: %d, want %d", name, code, want)
		}
	}
	refused("without the right", d, "/sites/1/terminal/open", 403, nil)
	refused("without the right, own account", d, "/terminal/open", 403, nil)
	allow(t, "defne@kahve.example", true)
	allow(t, "mert@yazilim.example", true)
	defer allow(t, "defne@kahve.example", false)
	defer allow(t, "mert@yazilim.example", false)
	for name, h := range map[string]func(http.Header){
		"a foreign website":             func(h http.Header) { h.Set("Origin", "https://evil.example"); h.Del("Sec-Fetch-Site") },
		"a foreign website, new":        func(h http.Header) { h.Set("Origin", "https://evil.example"); h.Set("Sec-Fetch-Site", "cross-site") },
		"another name below the domain": func(h http.Header) { h.Set("Sec-Fetch-Site", "same-site") },
		"no origin":                     func(h http.Header) { h.Del("Origin") },
		"an empty origin":               func(h http.Header) { h.Set("Origin", "null"); h.Del("Sec-Fetch-Site") },
		"another port":                  func(h http.Header) { h.Set("Origin", "http://127.0.0.1:1"); h.Del("Sec-Fetch-Site") },
		"another scheme": func(h http.Header) {
			h.Set("Origin", strings.Replace(site.URL, "http", "https", 1))
			h.Del("Sec-Fetch-Site")
		},
	} {
		refused(name, d, "/sites/1/terminal/open", 403, h)
	}
	refused("nobody", g, "/sites/1/terminal/open", 401, nil)
	refused("a made up session", g, "/sites/1/terminal/open", 401, func(h http.Header) { h.Set("Cookie", "__Host-gockpit="+strings.Repeat("a", 43)) })
	refused("the site of somebody else", k, "/sites/1/terminal/open", 404, nil)
	refused("the account of somebody else", k, "/terminal/open?user="+itoa(shellWho(t, "defne@kahve.example").ID), 404, nil)
	refused("a customer at a server", d, "/servers/1/terminal/open", 403, nil)
	refused("a reseller at a server", enter(t, "ege@ajans.example"), "/servers/1/terminal/open", 403, nil)
	if code, _ := d.post("/servers/1/terminal", url.Values{"password": {stand.Password}}); code != 403 {
		t.Errorf("a customer gets a word for root: %d", code)
	}

	// Programs with an app password, for the person and for the administrator, also one that may change things.
	for _, email := range []string{"defne@kahve.example", "bora@panel.example"} {
		u := shellWho(t, email)
		for _, look := range []bool{true, false} {
			key := must(here.Panel.AddToken(t.Context(), &u, "robot", look))
			for _, at := range []string{"/sites/1/terminal/open", "/terminal/open", "/servers/1/terminal/open"} {
				refused("an app password of "+email+" at "+at, g, at, 403, func(h http.Header) { h.Set("Authorization", "Bearer "+key) })
			}
			req, _ := http.NewRequest("POST", site.URL+"/servers/1/terminal", strings.NewReader("password="+stand.Password))
			req.Header = http.Header{"Authorization": {"Bearer " + key}, "Content-Type": {"application/x-www-form-urlencoded"}}
			if code, _ := g.read(g.Do(req)); code != 403 {
				t.Errorf("an app password gets a word for root: %d", code)
			}
		}
	}
	if n := len(here.Engine.Calls("term.open")); n != before {
		t.Fatalf("%d terminals were opened", n-before)
	}

	// As root: only with the password, once, in the same session, for the same server.
	s := b.sit("/servers/1/terminal/open", "")
	s.over("parolanızı yeniden")
	if code, _ := b.post("/servers/1/terminal", url.Values{"password": {"falsch"}}); code != 422 {
		t.Errorf("a wrong password gives %d", code)
	}
	word := func(p person) string {
		var a struct{ Data struct{ Word string } }
		p.json("POST", "/servers/1/terminal", `{"password":"`+stand.Password+`"}`, &a)
		if len(a.Data.Word) < 20 {
			t.Fatal("no word for root")
		}
		return a.Data.Word
	}
	w := word(b)
	enter(t, "bora@panel.example").sit("/servers/1/terminal/open", w).over("parolanızı yeniden") // another session, and the word is gone
	b.sit("/servers/1/terminal/open", w).over("parolanızı yeniden")
	w = word(b)
	s = b.sit("/servers/1/terminal/open", w)
	if !s.until("root@panel") {
		t.Fatalf("no terminal as root: %q", s.end)
	}
	b.sit("/servers/1/terminal/open", w).over("parolanızı yeniden")
	s.keys("exit\r")
	s.over("")
	w = word(b)
	here.Later.Store(int64(2 * time.Minute))
	b.sit("/servers/1/terminal/open", w).over("parolanızı yeniden")
	here.Later.Store(0)

	// An administrator who looks at the panel as a customer gets what the customer has, and not the server.
	allow(t, "mert@yazilim.example", false)
	if code, _ := b.post("/customers/"+itoa(shellWho(t, "mert@yazilim.example").ID)+"/enter", nil); code != 200 {
		t.Fatalf("cannot enter: %d", code)
	}
	refused("as a customer without the right", b, "/terminal/open", 403, nil)
	refused("as a customer at a server", b, "/servers/1/terminal/open", 403, nil)
	shells(t, 0)
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// Terminals end when the right to have them ends.
func TestTerminalEnds(t *testing.T) {
	mert(t)
	const email = "mert@yazilim.example"
	defer allow(t, email, false)
	boss := enter(t, "bora@panel.example")
	id := itoa(shellWho(t, email).ID)
	for name, f := range map[string]func(p person){
		"signed out": func(p person) { p.post("/logout", nil) },
		"switched off for this person": func(p person) {
			if code, _ := boss.post("/customers/"+id+"/terminal", url.Values{"_on": {"1"}}); code != 200 {
				t.Errorf("cannot switch it off: %d", code)
			}
		},
		"paused": func(p person) {
			boss.post("/customers/"+id+"/pause", url.Values{"on": {"on"}})
			here.Panel.Wait(5 * time.Second)
		},
		"a second step is demanded": func(p person) {
			if err := here.Panel.SetDuty(t.Context(), must(here.Panel.Root(t.Context())), "all"); err != nil {
				t.Error(err)
			}
		},
		"another password": func(p person) {
			u := shellWho(t, email)
			if err := here.Panel.EditPerson(t.Context(), must(here.Panel.Root(t.Context())), u.ID, panel.ChangePerson{Email: email, Name: u.Name, Password: "yeni kiraz agaci 78"}); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			allow(t, email, true)
			p := enter(t, email)
			s := p.sit("/terminal/open", "")
			if !s.until("mert@panel") {
				t.Fatalf("no prompt: %q", s.end)
			}
			f(p)
			at := time.Now()
			s.over("")
			if s.code != "ended" || time.Since(at) > 2*time.Second {
				t.Errorf("it took %s, code %q", time.Since(at), s.code)
			}
			shells(t, 0)
			if err := here.Panel.SetDuty(t.Context(), must(here.Panel.Root(t.Context())), ""); err != nil {
				t.Error(err)
			}
			boss.post("/customers/"+id+"/pause", url.Values{"_on": {"1"}})
			here.Panel.Wait(5 * time.Second)
			u := shellWho(t, email)
			if err := here.Panel.ResetPassword(t.Context(), u.Email, stand.Password, false); err != nil {
				t.Fatal(err)
			}
		})
	}

	// Another device is signed out, and only its terminal ends.
	allow(t, email, true)
	one, two := enter(t, email), enter(t, email)
	a, b := one.sit("/terminal/open", ""), two.sit("/terminal/open", "")
	a.until("$ ")
	b.until("$ ")
	if code, _ := two.post("/account/sessions/end", nil); code != 200 {
		t.Fatalf("cannot end the other sessions: %d", code)
	}
	a.over("Oturumunuz")
	b.keys("size\r")
	if !b.until("30 100") {
		t.Errorf("the own terminal ended too: %q", b.end)
	}

	// At most four, and unused ones end.
	for range 3 {
		if x := two.sit("/terminal/open", ""); !x.until("$ ") {
			t.Fatalf("not opened: %q", x.end)
		}
	}
	two.sit("/terminal/open", "").over("Zaten 4")
	defer here.Later.Store(0)
	here.Later.Store(int64(31 * time.Minute))
	here.Panel.CheckTerms(t.Context())
	b.over("hiçbir şey olmadığı")
	shells(t, 0)
}

// When the panel moves behind a VPN, nobody stays in a terminal from outside.
func TestTerminalDoor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root on this computer always comes in")
	}
	mert(t)
	const email = "mert@yazilim.example"
	defer allow(t, email, false)
	allow(t, email, true)
	p, boss := enter(t, email), enter(t, "bora@panel.example")
	own, root := p.sit("/terminal/open", ""), boss.sit("/terminal/open", "")
	if !own.until("$ ") || !root.until("$ ") {
		t.Fatalf("no prompt: %q %q", own.end, root.end)
	}
	shut(t, core.DoorAdmins)
	root.over("VPN")
	own.keys("size\r")
	if !own.until("30 100") {
		t.Errorf("a customer is sent away too: %q", own.end)
	}
	shut(t, core.DoorAll)
	own.over("VPN")
	shells(t, 0)
}

// The switch for one person stands above the package, survives a change of the account, and a reseller can only give
// what the own package has.
func TestTerminalSwitch(t *testing.T) {
	mert(t)
	ctx := t.Context()
	p, root := here.Panel, must(here.Panel.Root(ctx))
	const email = "mert@yazilim.example"
	u := shellWho(t, email)
	if u.Limits.Shell {
		t.Fatal("the package has it already")
	}
	allow(t, email, true)
	if err := p.EditPerson(ctx, root, u.ID, panel.ChangePerson{Email: email, Name: "Mert Yazılım", Plan: u.Plan}); err != nil {
		t.Fatal(err)
	}
	if x := shellWho(t, email); !x.Limits.Shell || x.Shell != "on" {
		t.Errorf("the switch is gone after a change: %+v", x.Limits)
	}
	if err := p.EditPerson(ctx, root, u.ID, panel.ChangePerson{Email: email, Name: "Mert Yazılım"}); err != nil {
		t.Fatal(err)
	}
	allow(t, email, false)
	if x := shellWho(t, email); x.Limits.Shell || x.Shell != "" {
		t.Errorf("not as the package says: %q %v", x.Shell, x.Limits.Shell)
	}
	ege := shellWho(t, "ege@ajans.example")
	kid, err := p.AddPerson(ctx, &ege, panel.NewPerson{Email: "cocuk@ajans.example", Name: "Çocuk", Password: stand.Password, Plan: must(plan(ctx, p, &ege))})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetShell(ctx, &ege, kid.ID, true); err == nil {
		t.Error("a reseller gives what the own package does not have")
	}
	allow(t, "ege@ajans.example", true)
	defer allow(t, "ege@ajans.example", false)
	ege = shellWho(t, "ege@ajans.example")
	if err := p.SetShell(ctx, &ege, kid.ID, true); err != nil {
		t.Error(err)
	}
	if err := p.SetShell(ctx, &ege, u.ID, true); err == nil {
		t.Error("a reseller switches it on for somebody else's customer")
	}
	if err := p.SetShell(ctx, &ege, ege.ID, false); err == nil {
		t.Error("a reseller changes the own switch")
	}
	kid = shellWho(t, "cocuk@ajans.example")
	if err := p.SetShell(ctx, &kid, kid.ID, true); err == nil {
		t.Error("a customer changes the own switch")
	}
}

func plan(ctx context.Context, p *panel.Panel, u *panel.User) (int64, error) {
	return p.SavePlan(ctx, u, panel.Plan{Name: "Küçük", Role: panel.Customer, Limits: core.Limits{Domains: 1, Disk: 100, RAM: 128, CPU: 10, Procs: 40, IOPS: 100, IO: 5, Traffic: 100}})
}

// The menus only show the terminal to whoever has it, and the address itself says why there is none.
func TestTerminalPlaces(t *testing.T) {
	d := enter(t, "defne@kahve.example")
	defer d.post("/account/look", url.Values{"name": {"Defne Kahve"}, "locale": {"tr"}, "skin": {""}})
	for skin, words := range map[string]string{"": "Terminal", "cpanel": "Terminal", "plesk": "SSH Terminali"} {
		d.post("/account/look", url.Values{"name": {"Defne Kahve"}, "locale": {"tr"}, "skin": {skin}})
		for _, on := range []bool{false, true} {
			allow(t, "defne@kahve.example", on)
			_, body := d.get("/")
			if has := strings.Contains(body, `href="/terminal"`) && strings.Contains(body, words); has != on {
				t.Errorf("%q, switched on: %v, in the menu: %v", skin, on, has)
			}
			code, body := d.get("/terminal")
			if code != 200 || strings.Contains(body, "data-term=") != on || strings.Contains(body, "Hizmet sağlayıcınız açabilir") == on || strings.Contains(body, "/static/term.js") != on {
				t.Errorf("%q, switched on: %v, the page is not as it should be (%d)", skin, on, code)
			}
		}
	}
	allow(t, "defne@kahve.example", false)
}

// The files of xterm.js are the ones its makers published: npm gives a sha512 for the whole package, and these are the
// files out of it. scripts/xterm.sh fetches them again.
func TestXterm(t *testing.T) {
	for name, want := range map[string]string{
		"xterm.mjs":     "b336ec65a086c056d4804b3d4c2347da5663d3f23c3f25be866467bd8857ad59",
		"xterm.css":     "854a7c0fb70e8b1a083c16797ab827299fb18744f5ad34f227b48337e33293c6",
		"addon-fit.mjs": "2d87e1bddc73be9111de8beee5370c3bb7aac9c94e18e6f245f02ca741ef1769",
		"LICENSE":       "b569f629d00f2626a8100df2a1798210535621e42164dfd426a6fe5aac7b0ccd",
	} {
		raw, err := os.ReadFile("static/xterm-6.0.0/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != want {
			t.Errorf("%s is not the published file: %x", name, sum)
		}
	}
}

// lineAt opens a WebSocket at an address of the panel as a browser there does, over TLS and from ip. origin is what the
// browser says about the page.
func lineAt(t *testing.T, base, ip, origin, path string, c *http.Cookie) (*tty, int) {
	t.Helper()
	at(t, "main.example") // starts the listener
	dial := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, secure.Listener.Addr().String())
	}}
	t.Cleanup(dial.CloseIdleConnections)
	w, res, err := websocket.Dial(t.Context(), "wss://"+base+path, &websocket.DialOptions{HTTPClient: &http.Client{Transport: from{dial, ip}},
		HTTPHeader: http.Header{"Origin": {origin}, "Cookie": {c.Name + "=" + c.Value}}})
	if err != nil {
		if res == nil {
			t.Fatal(err)
		}
		return nil, res.StatusCode
	}
	w.SetReadLimit(1 << 20)
	t.Cleanup(func() { _ = w.CloseNow() })
	return &tty{T: t, Conn: w}, 101
}

// The terminal works at the own address of a reseller and at the address inside the VPN, and there too only for pages of
// exactly that address with its port.
func TestTerminalAddresses(t *testing.T) {
	const email = "selin@butik.example"
	allow(t, "ege@ajans.example", true)
	allow(t, email, true)
	defer allow(t, "ege@ajans.example", false)
	defer allow(t, email, false)
	addressOf(t, "panel.ajans.example")
	try := func(name, base, ip, origin, path string, c *http.Cookie, want int) {
		t.Helper()
		s, code := lineAt(t, base, ip, origin, path, c)
		if code != want {
			t.Errorf("%s: %d, want %d", name, code, want)
		}
		if s == nil {
			return
		}
		s.tell(map[string]any{"cols": 100, "rows": 30})
		if !s.until("$ ") {
			t.Errorf("%s: no prompt: %q", name, s.end)
		}
		_ = s.CloseNow()
	}
	selin, boss := session(t, email).cookie, session(t, "bora@panel.example").cookie
	const own, inside = "panel.ajans.example:8443", "10.71.12.1:8443"
	for name, x := range map[string]struct {
		base, origin string
		want         int
	}{
		"the address of the reseller":    {own, "https://" + own, 101},
		"without the port":               {own, "https://panel.ajans.example", 403},
		"a website at the ordinary port": {own, "https://panel.ajans.example:443", 403},
		"the other name of the panel":    {own, "https://main.example:8443", 403},
		"not encrypted":                  {own, "http://" + own, 403},
		"the name below it":              {own, "https://evil.panel.ajans.example:8443", 403},
	} {
		try(name, x.base, "198.51.100.7", x.origin, "/terminal/open", selin, x.want)
	}
	for _, door := range []string{core.DoorAdmins, core.DoorAll} {
		shut(t, door)
		try(door+": inside", inside, "10.71.12.2", "https://"+inside, "/terminal/open", boss, 101)
		try(door+": inside, from a page at another port", inside, "10.71.12.2", "https://10.71.12.1", "/terminal/open", boss, 403)
		try(door+": inside, from a page at the name", inside, "10.71.12.2", "https://main.example:8443", "/terminal/open", boss, 403)
		try(door+": the administrator from outside", own, "198.51.100.7", "https://"+own, "/terminal/open", boss, 403)
		want := 101
		if door == core.DoorAll {
			want = 403
		}
		try(door+": a customer from outside", own, "198.51.100.7", "https://"+own, "/terminal/open", selin, want)
	}
	shells(t, 0)
}

// Who signs in with a passkey opens a terminal as root with a fresh answer of it. Such an answer is good for one session,
// one address and nothing else.
func TestTerminalPasskey(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss := somebody(t, "bora@panel.example")
	defer func() { // the other tests know an administrator with a password only
		for _, q := range []string{`DELETE FROM passkeys WHERE user = ?`, `DELETE FROM recovery WHERE user = ?`} {
			if _, err := p.DB.ExecContext(ctx, q, boss.ID); err != nil {
				t.Error(err)
			}
		}
	}()
	v := visit("main.example")
	page := func(name, code string) string {
		g := at(t, name)
		if code, body := g.call("POST", "/login", js(map[string]string{"email": boss.Email, "password": stand.Password, "code": code}), nil); code != 200 {
			t.Fatalf("cannot sign in at %s: %d %s", name, code, body)
		}
		_, _, body := g.page("/servers/1/terminal")
		return body
	}
	if _, err := p.AskRoot(ctx, boss, v, 1); err == nil {
		t.Error("asks for a passkey that does not exist")
	}
	if body := page("main.example", ""); strings.Contains(body, "data-rootkey") || strings.Contains(body, `href="/forgot"`) {
		t.Error("the page speaks of passkeys to somebody who has none")
	}
	d, other := &stand.Device{}, &stand.Device{}
	codes := withKey(t, boss, v, d)
	defne := somebody(t, "defne@kahve.example")
	withKey(t, defne, v, other)
	defer func() { _ = p.DropSecond(ctx, boss, defne.ID) }()

	g := at(t, "main.example")
	var q struct{ Data panel.PasskeyQuestion }
	g.call("POST", "/login/passkey/start", `{}`, &q)
	if code, body := g.call("POST", "/login/passkey", js(d.Use(q.Data)), nil); code != 200 {
		t.Fatalf("no sign-in: %d %s", code, body)
	}
	if _, _, body := g.page("/servers/1/terminal"); !strings.Contains(body, "data-rootkey") || strings.Contains(body, `href="/forgot"`) {
		t.Error("the page does not offer the passkey")
	}
	if body := page("panel.ajans.example", codes[0]); strings.Contains(body, "data-rootkey") || !strings.Contains(body, `href="/forgot"`) {
		t.Error("the page at another address does not say what to do")
	}
	ask := func() panel.PasskeyQuestion {
		t.Helper()
		var q struct{ Data panel.PasskeyQuestion }
		if code, body := g.call("POST", "/servers/1/terminal/passkey", `{}`, &q); code != 200 || len(q.Data.Have) != 1 {
			t.Fatalf("no question: %d %s", code, body)
		}
		return q.Data
	}
	give := func(g guest, key any) (int, string) {
		t.Helper()
		var a struct{ Data struct{ Word string } }
		code, _ := g.call("POST", "/servers/1/terminal", js(map[string]any{"key": key}), &a)
		return code, a.Data.Word
	}
	shown := d.Use(ask())
	code, word := give(g, shown)
	if code != 200 || len(word) < 20 {
		t.Fatalf("the passkey opens nothing: %d", code)
	}
	if code, _ := give(g, shown); code != 422 {
		t.Errorf("the same answer twice: %d", code)
	}
	u, _ := url.Parse(g.base)
	var c *http.Cookie
	for _, x := range g.Jar.Cookies(u) {
		if x.Name == "__Host-gockpit" {
			c = x
		}
	}
	s, _ := lineAt(t, "main.example:8443", "198.51.100.8", "https://main.example:8443", "/servers/1/terminal/open", c)
	s.tell(map[string]any{"cols": 100, "rows": 30, "word": word})
	if !s.until("root@panel") {
		t.Fatalf("no terminal as root: %q", s.end)
	}
	_ = s.CloseNow()

	if code, _ := give(g, other.Use(ask())); code != 422 {
		t.Errorf("the passkey of somebody else: %d", code)
	}
	weak := *d
	weak.Flags = 1 // somebody was there, but the device did not check who
	if code, _ := give(g, weak.Use(ask())); code != 422 {
		t.Errorf("without finger or PIN: %d", code)
	}
	d.Count = weak.Count
	g.call("POST", "/login/passkey/start", `{}`, &q)
	if code, _ := give(g, d.Use(q.Data)); code != 422 {
		t.Errorf("the answer to a question of the sign-in: %d", code)
	}
	if code, _ := at(t, "main.example").call("POST", "/login/passkey", js(d.Use(ask())), nil); code != 401 {
		t.Errorf("the answer for a terminal signs somebody in: %d", code)
	}
	two := at(t, "main.example")
	if code, body := two.call("POST", "/login", js(map[string]string{"email": boss.Email, "password": stand.Password, "code": codes[1]}), nil); code != 200 {
		t.Fatalf("no second session: %d %s", code, body)
	}
	if code, _ := give(two, d.Use(ask())); code != 422 {
		t.Errorf("the answer in another session: %d", code)
	}
	// Nobody makes a new passkey with such a question: that needs the password.
	fresh := ask()
	fresh.User = &panel.PasskeyOwner{ID: "x"}
	extra := &stand.Device{Origin: v.Entrance.Origin}
	if code, _ := g.call("POST", "/account/passkeys", js(extra.Make(fresh)), nil); code != 422 {
		t.Errorf("a passkey without the password: %d", code)
	}
	// Nor does a program ask, or answer.
	token := must(p.AddToken(ctx, boss, "robot", false))
	robot := at(t, "main.example")
	robot.token = token
	if code, _ := robot.call("POST", "/servers/1/terminal/passkey", `{}`, nil); code != 403 {
		t.Errorf("a program asks for a passkey: %d", code)
	}
	if code, _ := robot.call("POST", "/servers/1/terminal", js(map[string]any{"key": d.Use(ask())}), nil); code != 403 {
		t.Errorf("a program uses a passkey: %d", code)
	}
	shells(t, 0)
}

// A program with an app password never switches the terminal on for an administrator, nor for the person it belongs to.
func TestTerminalPrograms(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	bora, ege := somebody(t, "bora@panel.example"), somebody(t, "ege@ajans.example")
	second := must(p.AddPerson(ctx, bora, panel.NewPerson{Role: panel.Admin, Email: "ucuncu@panel.example", Name: "Üçüncü", Password: "Uzun-Bir-Parola-77"}))
	defer func() { _, _ = p.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, second.ID) }()
	all := []int64{bora.ID, second.ID, ege.ID}
	state := func() (out string) {
		for _, id := range all {
			x := must(p.Person(ctx, bora, id))
			out += js([]any{x.Shell, x.Limits})
		}
		return out
	}
	before := state()
	for _, u := range []*panel.User{bora, ege} {
		g := at(t, "main.example")
		g.token = must(p.AddToken(ctx, u, "robot", false))
		for _, id := range []int64{bora.ID, second.ID, u.ID} {
			if code, body := g.call("POST", "/customers/"+itoa(id)+"/terminal", `{"on":true}`, nil); code != 403 && code != 404 {
				t.Errorf("a program of %s switches it on for %d: %d %s", u.Email, id, code, body)
			}
		}
	}
	if state() != before {
		t.Error("it was refused and happened all the same")
	}
}

// Every way to a new password ends the terminals, at once.
func TestTerminalNewPassword(t *testing.T) {
	mert(t)
	const email = "mert@yazilim.example"
	defer allow(t, email, false)
	allow(t, email, true)
	for name, f := range map[string]func() error{
		"on the server": func() error { return here.Panel.ResetPassword(t.Context(), email, stand.Password, false) },
		"with a letter": func() error {
			u, secret := shellWho(t, email), core.Secret(32)
			if _, err := here.Panel.DB.ExecContext(t.Context(), `INSERT INTO resets (hash, user, until) VALUES (?, ?, ?)`, auth.HashToken(secret), u.ID, time.Now().Add(time.Hour).Unix()); err != nil {
				return err
			}
			_, err := here.Panel.Reset(t.Context(), secret, stand.Password, address())
			return err
		},
	} {
		s := enter(t, email).sit("/terminal/open", "")
		if !s.until("mert@panel") {
			t.Fatalf("no prompt: %q", s.end)
		}
		if err := f(); err != nil {
			t.Fatal(name, err)
		}
		at := time.Now()
		s.over("")
		if s.code != "ended" || time.Since(at) > 2*time.Second {
			t.Errorf("%s: it took %s, code %q", name, time.Since(at), s.code)
		}
	}
	shells(t, 0)
}

// Somebody of a team has the terminals of what they look after, and only as long as the owner lets them.
func TestTerminalOfATeam(t *testing.T) {
	x := defnes(t)
	boss := must(here.Panel.Root(t.Context()))
	d := shellWho(t, "defne@kahve.example")
	if err := here.Panel.SetShell(t.Context(), boss, d.ID, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = here.Panel.SetShell(context.Background(), boss, d.ID, false) })
	own, other := fmt.Sprintf("/sites/%d/terminal/open", x.site), fmt.Sprintf("/sites/%d/terminal/open", x.report)
	closed := func(p person, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if w, code := p.try(path, nil); w != nil || code != 403 && code != 404 {
				t.Errorf("%s: %d", path, code)
			}
		}
	}
	for _, in := range []panel.SaveMate{{Role: panel.RoleMail}, {Role: panel.RoleLook}, {Role: panel.RoleSites, Look: true}} {
		in.Email = "kapali@yardim.example"
		m, p := mate(t, d.Email, in)
		closed(p, own, other, "/terminal/open", "/servers/1/terminal/open")
		if err := here.Panel.RemoveMate(t.Context(), somebody(t, d.Email), m.ID); err != nil {
			t.Fatal(err)
		}
	}

	in := panel.SaveMate{Role: panel.RoleSites, Only: true, Sites: []int64{x.site}, Email: "tek@yardim.example"}
	m, p := mate(t, d.Email, in)
	closed(p, other, "/terminal/open", "/servers/1/terminal/open")
	s := p.sit(own, "")
	if !s.until("$ ") {
		t.Fatalf("no terminal: %q", s.end)
	}
	if code := p.json("POST", fmt.Sprintf("/customers/%d/terminal", d.ID), `{"on":true}`, nil); code != 403 {
		t.Errorf("the switch: %d", code)
	}
	in.ID, in.Role = m.ID, panel.RoleMail // now they only look after mail
	if _, err := here.Panel.SaveMate(t.Context(), somebody(t, d.Email), in); err != nil {
		t.Fatal(err)
	}
	s.over("terminal izniniz kalmadığı")

	// Root is for the administrators themselves: it could give itself every right.
	_, admin := mate(t, "bora@panel.example", panel.SaveMate{Role: panel.RoleAll, Email: "hepsi@yardim.example"})
	closed(admin, "/servers/1/terminal/open")
	if code := admin.json("POST", "/servers/1/terminal", `{"password":"x"}`, nil); code != 403 {
		t.Errorf("the word for root: %d", code)
	}
	if s := admin.sit(own, ""); !s.until("$ ") {
		t.Errorf("no terminal for the team of the administrator: %q", s.end)
	}
}
