package engine

import (
	"archive/zip"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
)

func TestPortOfHTTP3(t *testing.T) {
	const table = `   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops
  100: 00000000:01BB 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 1 2 0000000000000000 0
  101: 0100007F:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 1 2 0000000000000000 0
`
	if !udpUsed(table, 443) || !udpUsed(table, 53) || udpUsed(table, 80) || udpUsed("", 443) {
		t.Error("ports in use are read wrong")
	}
	if udpUsed("  1: 0100007F:01BB 0200007F:1234 01 0", 443) {
		t.Error("a talk of somebody with a far port 443 counts as a listener")
	}
	for ss, want := range map[string]string{
		"": "",
		`UNCONN 0 0 0.0.0.0:443 0.0.0.0:* users:(("nginx",pid=1,fd=5),("nginx",pid=2,fd=5))` + "\n":                        "",
		`UNCONN 0 0 *:443 *:* users:(("openlitespeed",pid=1,fd=5))`:                                                        "",
		`UNCONN 0 0 *:443 *:* users:(("nginx",pid=1,fd=5))` + "\n" + `UNCONN 0 0 *:443 *:* users:(("wg-obfs",pid=9,fd=5))`: "wg-obfs",
		"UNCONN 0 0 0.0.0.0:443 0.0.0.0:*": "?", // the kernel itself, such as WireGuard
	} {
		if got := stranger(ss); got != want {
			t.Errorf("%q: %q, want %q", ss, got, want)
		}
	}
	for _, x := range []struct {
		p    core.Port
		want bool
	}{{core.Port{Number: 443, Proto: "udp"}, true}, {core.Port{Number: 443, Proto: "tcp"}, false}, {core.Port{Number: 400, To: 500, Proto: "udp"}, true}, {core.Port{Number: 444, To: 500, Proto: "udp"}, false}, {core.Port{Number: 80, Proto: "udp"}, false}} {
		if quicOpen([]core.Port{x.p}) != x.want {
			t.Errorf("%+v: want %v", x.p, x.want)
		}
	}
}

// with3 pretends that the nginx of this computer knows HTTP/3 and that nobody else has its port.
func with3(t *testing.T, can bool) {
	t.Helper()
	old := quicNginx
	quicNginx = func() bool { return can }
	quicPort.mu.Lock()
	quicPort.at, quicPort.name = time.Now().Add(time.Hour), ""
	quicPort.mu.Unlock()
	t.Cleanup(func() {
		quicNginx = old
		quicPort.mu.Lock()
		quicPort.at = time.Time{}
		quicPort.mu.Unlock()
	})
}

func TestHTTP3InNginx(t *testing.T) {
	with3(t, true)
	base, err := render(nginxBase, map[string]any{"V6": true, "Quic": true, "Certs": "/c", "Etc": "/e", "Acme": "/a"})
	if err != nil {
		t.Fatal(err)
	}
	site := core.Site{ID: 7, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: core.KindPHP, Web: "nginx", Public: "public", PHP: core.PHP{Version: "8.4"}}
	if err := site.Clean(); err != nil {
		t.Fatal(err)
	}
	text, err := nginxText(&site)
	if err != nil {
		t.Fatal(err)
	}
	// Nginx refuses two listeners with reuseport for the same address.
	if n := strings.Count(base, "quic reuseport"); n != 2 || strings.Contains(text, "reuseport") {
		t.Errorf("%d listeners with reuseport, and the site: %v", n, strings.Contains(text, "reuseport"))
	}
	for _, want := range []string{"listen 443 quic;", "ssl_early_data off;", "ssl_session_tickets off;", `add_header Alt-Svc "h3=`, "fastcgi_param HTTP_HOST $host;"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in\n%s", want, text)
		}
	}
	quic := func(s core.Site, name string) {
		if text, err := nginxText(&s); err != nil || strings.Contains(text, "quic") || strings.Contains(text, "h3=") {
			t.Errorf("%s still offers HTTP/3: %v", name, err)
		}
	}
	off, cloud := site, site
	off.NoHTTP3, cloud.OnlyCloud = true, true
	quic(off, "a site without it")
	if text, _ := nginxText(&off); !strings.Contains(text, `add_header Alt-Svc "clear"`) && !strings.Contains(text, "add_header Alt-Svc clear") {
		t.Error("browsers that know the site by HTTP/3 are not told to forget it")
	}
	quic(cloud, "a site for Cloudflare only")
	with3(t, false)
	quic(site, "a server without the module")
	if http3Can("apache").EN == "" || http3Can("nginx").EN == "" || http3Can("openlitespeed").EN != "" {
		t.Error("the wrong web servers can do it")
	}
}

func TestPicturesInWebServers(t *testing.T) {
	site := core.Site{ID: 7, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: core.KindPHP, Web: "nginx", Public: "public", PHP: core.PHP{Version: "8.4"}, Pictures: true, Rules: core.Rules{Keep: []core.Keep{{Type: "image/jpeg", Time: 3600}}}}
	if err := site.Clean(); err != nil {
		t.Fatal(err)
	}
	must := func(name, text string, err error, words ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(name, err)
		}
		for _, w := range words {
			no := strings.HasPrefix(w, "NO ")
			if strings.Contains(text, strings.TrimPrefix(w, "NO ")) == no {
				t.Errorf("%s: %q in\n%s", name, w, text)
			}
		}
	}
	text, err := nginxText(&site)
	must("nginx", text, err, "location @panel_avif", "root "+siteDir(&site)+"/.pictures/webp;", "disable_symlinks if_not_owner from="+siteDir(&site)+";", "rewrite ^ /index.php last;", "expires $panel_keep7;", "add_header Vary Accept always;")
	if strings.Index(text, "location ~* \\.(?:jpe?g|png)$") > strings.Index(text, "location ~* \\.(css|js") {
		t.Error("nginx takes the first location that fits, and it is not the one for the copies")
	}
	files := site
	files.Kind, files.PHP, files.Web = core.KindStatic, core.PHP{}, ""
	text, err = nginxText(&files)
	must("files", text, err, "location @panel_avif", "return 404;", "NO rewrite ^ /index.php")
	for name, change := range map[string]func(*core.Site){"off": func(s *core.Site) { s.Pictures = false }, "paused": func(s *core.Site) { s.Suspended = true }} {
		s := site
		change(&s)
		text, err = nginxText(&s)
		must(name, text, err, "NO @panel_")
	}
	app := site
	app.Kind = core.KindNode
	if err := app.Clean(); err == nil && (app.Pictures || copiesOf(&app) != nil) {
		t.Error("a program that hands out its files itself cannot have copies")
	}
	a := copiesOf(&site)
	must("apache", a.Apache(), nil, `RewriteCond %{HTTP:CF-Ray} ^$`, `RewriteCond %{REQUEST_URI} -U`, "[T=image/avif,NS,END]", "AllowOverride None", `ExpiresByType image/webp "access plus 3600 seconds"`, "Header merge Vary Accept")
	ls := site
	ls.Web = "openlitespeed"
	old := lsKey
	lsKey = func() (string, error) { return "secret", nil }
	t.Cleanup(func() { lsKey = old })
	c := copiesOf(&ls)
	if other, _ := lsAddress(ls.ID + 1); len(c.At) != len(lsPictures)+33 || c.At == other {
		t.Errorf("the address of the copies can be guessed: %q, %q", c.At, other)
	}
	c.Skip, c.Realm = []string{"/intern(?:/|$)"}, "door"
	must("litespeed", c.LsRules(), nil, "/"+pictures.Folder+"/ruled -f", "!^/intern(?:/|$)", c.At+"plain%{REQUEST_URI}")
	files.Web = "openlitespeed"
	must("litespeed, only files", copiesOf(&files).LsRules(), nil, "NO /ruled")
	d := lsData{S: &ls, Alone: true, X: extrasOf(&ls), W: rulesOf(&ls), Small: c}
	text, err = render(lsSite, d)
	must("open", text, err, "context "+c.At+"avif/", "realm door", "addMIMEType image/webp jpg", "enable 0", "RewriteCond %{REQUEST_URI} /\\.panel/(.*/)?pictures [NC]", lsDots)
	if strings.Index(text, "?pictures [NC]\nRewriteRule .* - [F,L]") > strings.Index(text, c.At+"avif%{REQUEST_URI} [L]") || strings.Index(text, lsDots) > strings.Index(text, "?pictures [NC]") {
		t.Error("the way in from outside is closed too late")
	}
	must("paid", lsXMLSite(d), nil, "<uri>"+c.At+"avif/</uri>", "<realm>door</realm>", c.At+"webp%{REQUEST_URI}")
	d.Small = nil
	text, err = render(lsSite, d)
	must("without", text, err, "NO pictures")
	must("paid, without", lsXMLSite(d), nil, "NO pictures")
}

func TestTurnsOfPictures(t *testing.T) {
	a := albums{wake: make(chan struct{}, 1)}
	now := time.Now()
	if a.wait(now) >= 0 {
		t.Error("without a site the engine still wakes up")
	}
	for id := range int64(3) {
		a.watch(&core.Site{ID: id + 1, Pictures: true})
	}
	a.watch(&core.Site{ID: 4})
	a.watch(&core.Site{ID: 5, Pictures: true, Suspended: true})
	if len(a.list) != 3 || a.wait(now) > time.Second {
		t.Errorf("%d sites, wait %s", len(a.list), a.wait(now))
	}
	seen := map[int64]bool{}
	for range 3 {
		id, long := a.next(now)
		if long != 0 || seen[id] {
			t.Errorf("site %d for %s", id, long)
		}
		seen[id] = true
		a.list[id].last, a.list[id].left, a.list[id].due = now.Add(time.Duration(id)*time.Second), true, now.Add(time.Minute)
	}
	// The one that waited longest works first, a change goes before all work, and after trouble there is a rest.
	if id, long := a.next(now); id != 1 || long != pictureTurn {
		t.Errorf("site %d for %s", id, long)
	}
	a.list[3].todo = true
	if id, long := a.next(now); id != 3 || long != 0 {
		t.Errorf("site %d for %s", id, long)
	}
	for _, x := range a.list {
		x.rest = now.Add(time.Hour)
	}
	if id, _ := a.next(now); id != 0 {
		t.Errorf("site %d does not rest", id)
	}
	if w := a.wait(now); w != time.Minute {
		t.Errorf("wait %s", w)
	}
	a.again()
	if w := a.wait(now); w != time.Second {
		t.Errorf("wait %s", w)
	}
	f := few{left: 5}
	for range 3 {
		if n, err := f.Write([]byte("abc")); n != 3 || err != nil {
			t.Fatal(n, err)
		}
	}
	if f.String() != "abcab" {
		t.Error(f.String())
	}
	r := pictures.Result{Count: 5, Copies: 9, Before: 10, After: 90, Used: -4, Left: 1 << 62}
	if r.Sane(); r.Copies != 5 || r.After != 10 || r.Used != 0 || r.Left != 5 {
		t.Errorf("%+v", r)
	}
	if p := (Pictures{Result: pictures.Result{Before: 200, After: 50}}); p.Percent() != 75 || (Pictures{}).Percent() != 0 {
		t.Error("percent")
	}
}

// The copies can be made again at any time, so they have no place in what somebody packs.
func TestPackedWithoutCopies(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, f := range []string{"sites/a.example/public/a.jpg", "sites/a.example/public/.pictures/own.jpg", "sites/a.example/.pictures/avif/a.jpg", "sites/a.example/.pictures/index.json"} {
		if err := errors.Join(root.MkdirAll(path.Dir(f), 0o755), root.WriteFile(f, []byte("x"), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	b := &box{Root: root, uid: os.Getuid(), gid: os.Getgid()}
	names := func(what string) string {
		t.Helper()
		if err := b.zip([]string{what}, "all.zip", 0); err != nil {
			t.Fatal(err)
		}
		z, err := zip.OpenReader(filepath.Join(root.Name(), "all.zip"))
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		defer root.Remove("all.zip")
		var all []string
		for _, f := range z.File {
			if !strings.HasSuffix(f.Name, "/") {
				all = append(all, f.Name)
			}
		}
		return strings.Join(all, " ")
	}
	if got := names("sites/a.example"); got != "a.example/public/.pictures/own.jpg a.example/public/a.jpg" {
		t.Errorf("a whole site: %s", got)
	}
	if got := names("sites/a.example/.pictures"); !strings.Contains(got, ".pictures/avif/a.jpg") {
		t.Errorf("who asks for the copies gets them: %s", got)
	}
}

// Without these two lines the OWASP rules answer every visit over HTTP/3 with 403.
func TestFilterKnowsHTTP3(t *testing.T) {
	version, host, rules := strings.Index(wafRules, "HTTP/3.0'"), strings.Index(wafRules, "ruleRemoveById=920280"), strings.Index(wafRules, "modsecurity-crs/rules/")
	if setup := strings.Index(wafRules, "crs-setup.conf"); version < setup || host < setup || version > rules || host > rules {
		t.Errorf("the lines for HTTP/3 are missing or stand in the wrong place: %d, %d between %d and %d", version, host, setup, rules)
	}
}
