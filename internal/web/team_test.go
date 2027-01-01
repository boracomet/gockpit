package web_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// These answer people who are not signed in, or ask who somebody is themselves. Every other address goes through the check
// and has to say in parts.go whom it is for.
var strangers = []string{
	"GET /login", "POST /login", "GET /login/second", "POST /login/second", "POST /login/passkey/start", "POST /login/passkey", "GET /login/link", "POST /login/link",
	"GET /login/google", "GET /login/google/back", "GET /brand/logo", "GET /brand/colour/:hex", "GET /forgot", "POST /forgot", "GET /reset/:token", "POST /reset/:token",
	"POST /hook/:secret", "POST /join", "GET /join/gockpit", "GET /static/*path",
	"POST /local/first", "POST /local/password", // only over the socket of root
	// The small page of a mailbox, for its owner, who needs no account here
	"GET /mailbox/login", "POST /mailbox/login", "GET /mailbox/in", "GET /mailbox", "GET /mailbox/open", "POST /mailbox/logout", "POST /mailbox/password",
	"POST /mailbox/away", "POST /mailbox/spam", "POST /mailbox/filters", "POST /mailbox/filters/remove",
	"GET /mcp", "POST /mcp", "GET /api", "POST /api/:tool", // app passwords: every tool goes to an address of the list
}

func TestEveryAddressHasAClass(t *testing.T) {
	all, dead := here.Web.Routes()
	for r, has := range all {
		if !has && !slices.Contains(strangers, r) {
			t.Errorf("%s: nobody said in parts.go which part of the panel this belongs to", r)
		}
		if has && slices.Contains(strangers, r) {
			t.Errorf("%s has a class and is on the list of the others", r)
		}
	}
	for _, r := range dead {
		t.Errorf("%s: a class for an address that is not there", r)
	}
	for _, r := range strangers {
		if _, ok := all[r]; !ok {
			t.Errorf("%s: not there", r)
		}
	}
}

// mate puts somebody into the team of an owner until the test ends.
func mate(t *testing.T, owner string, in panel.SaveMate) (*panel.User, person) {
	t.Helper()
	in.Password, in.Email = stand.Password, cmp.Or(in.Email, "ekip@yardim.example")
	m, err := here.Panel.SaveMate(t.Context(), somebody(t, owner), in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if u := somebody(t, owner); u != nil {
			_ = here.Panel.RemoveMate(context.Background(), u, m.ID)
		}
	})
	return &m, enter(t, in.Email)
}

func (h helper) tools() (names []string) {
	h.Helper()
	_, r := h.ask("tools/list", nil, nil)
	for _, t := range r.Result.Tools {
		names = append(names, t.Name)
	}
	return names
}

// things are the numbers of what Defne has.
type things struct{ site, api, report, wp, stock, job, mail, zone int64 }

func defnes(t *testing.T) (x things) {
	t.Helper()
	d := somebody(t, "defne@kahve.example")
	sites, err := here.Panel.Sites(t.Context(), d, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sites {
		switch s.Domain {
		case "kahve.example":
			x.site = s.ID
		case "api.kahve.example":
			x.api = s.ID
		case "rapor.example":
			x.report = s.ID
		}
	}
	dbs, _ := here.Panel.Databases(t.Context(), d, 0)
	for _, b := range dbs {
		if strings.HasSuffix(b.Name, "_wp") {
			x.wp = b.ID
		} else {
			x.stock = b.ID
		}
	}
	jobs, _ := here.Panel.Jobs(t.Context(), d)
	mail, _ := here.Panel.MailDomains(t.Context(), d)
	zones, _ := here.Panel.Zones(t.Context(), d)
	if len(jobs) == 0 || len(mail) == 0 || len(zones) == 0 || x.site*x.api*x.report*x.wp*x.stock == 0 {
		t.Fatalf("the sample misses something: %+v", x)
	}
	x.job, x.mail, x.zone = jobs[0].ID, mail[0].ID, zones[0].ID
	return x
}

func (x things) fill(route string) string {
	first := strings.Split(route, "/")[1]
	id := map[string]int64{"sites": x.site, "databases": x.wp, "cron": x.job, "mail": x.mail, "dns": x.zone}[first]
	return regexp.MustCompile(`:\w+`).ReplaceAllStringFunc(route, func(p string) string {
		switch p {
		case ":id":
			return fmt.Sprint(max(id, 1))
		case ":zone":
			return "kahve.example"
		}
		return "1"
	})
}

// visit opens a page. The one that leads on to mail in the browser, at another address, is asked as a program asks.
func (p person) visit(path string) (int, string) {
	if strings.HasPrefix(path, "/mail/") && strings.HasSuffix(path, "/open") {
		return p.json("GET", path, "", nil), ""
	}
	return p.get(path)
}

// Each role against every address there is. The lists here say by themselves what somebody may reach, so a slip in parts.go
// shows up.
func TestRolesAndAddresses(t *testing.T) {
	x := defnes(t)
	all, _ := here.Web.Routes()
	const (
		always = `^(GET /|GET /search|GET /tasks|GET /tasks/:id|POST /tasks/:id/stop|GET /activity|POST /logout|GET /account|GET /account/second|POST /account/.*|(GET|POST) /ai)$`
		never  = ` (/team|/extensions|/signin|/plans|/settings|/notices|/vpn|/backups/(panel|all|standard)|/orders/shops)|/orders/:order/link|/extensions/.*|/sites/:id/extensions/.*|/customers/:id/(addresses|second/remove|invite|link|terminal)|POST /servers$|/servers/:id/(token|remove|hostname|terminal.*)$`
		server = `| /(servers|software|security|doctor|dns/second)|/scan/nights`
	)
	boss, ege, defne := "bora@panel.example", "ege@ajans.example", "defne@kahve.example"
	for _, c := range []struct {
		name, owner string
		in          panel.SaveMate
		may, not    string
	}{
		{"everything", defne, panel.SaveMate{Role: panel.RoleAll}, `.`, never + server + `|/customers|/orders|/dns/template|/backups/gone|/import/give`},
		{"websites", defne, panel.SaveMate{Role: panel.RoleSites}, always + `| (/sites|/apps|/files|/scan|/cron|/backups|/account/usage|/takeover|/terminal)`, never + `|/cloudflare|/scan/nights|/backups/gone`},
		{"one website", defne, panel.SaveMate{Role: panel.RoleSites, Only: true, Sites: []int64{x.site}}, always + `| (/sites|/apps|/files|/cron|/backups/of|/account/usage)|^POST /backups$`, never + `| /apps$|/apps/(new/|find)|/apps/:id/(copy|live|remove)$|/cloudflare|/sites/new|POST /sites$|/sites/:id/remove$`},
		{"e-mail", defne, panel.SaveMate{Role: panel.RoleMail}, always + `| /mail`, `^$`},
		{"databases", defne, panel.SaveMate{Role: panel.RoleDatabases}, always + `| /databases`, `^$`},
		{"domains", defne, panel.SaveMate{Role: panel.RoleOwn, Parts: []string{panel.PartDNS}}, always + `| /dns`, `/dns/(template|second)`},
		{"files", defne, panel.SaveMate{Role: panel.RoleOwn, Parts: []string{panel.PartFiles}}, always + `| (/files|/scan)|^GET /sites$|^GET /sites/:id$`, `/scan/nights`},
		{"looking", defne, panel.SaveMate{Role: panel.RoleLook}, always + `|^GET |^POST /files/all$`, never + server + `|/customers|/orders|/backups/gone|/sites/new|/apps/new/|/takeover|/sites/:id/remove$|/terminal$|/dns/:id/import$|/dns/template|/boxes/:box/open$`},
		{"looking at e-mail", defne, panel.SaveMate{Role: panel.RoleMail, Look: true}, always + `|^GET /mail`, `/boxes/:box/open$`},
		{"a reseller", ege, panel.SaveMate{Role: panel.RoleAll}, `.`, never + server},
		{"websites of a reseller", ege, panel.SaveMate{Role: panel.RoleSites}, always + `| (/sites|/apps|/files|/scan|/cron|/backups|/account/usage|/takeover|/terminal)`, never + `|/cloudflare|/scan/nights|/backups/gone`},
		{"an administrator", boss, panel.SaveMate{Role: panel.RoleAll}, `.`, never},
		{"customers", boss, panel.SaveMate{Role: panel.RoleCustomers}, `.`, never + server},
		{"looking at a server", boss, panel.SaveMate{Role: panel.RoleOwn, Parts: []string{panel.PartServer}, Look: true}, always + `|^GET (/servers|/software|/security|/doctor|/dns/second)`, never},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := mate(t, c.owner, c.in)
			may, not := regexp.MustCompile(c.may), regexp.MustCompile(c.not)
			before := len(here.Engine.Calls(""))
			for _, r := range slices.Sorted(maps.Keys(all)) {
				method, route, _ := strings.Cut(r, " ")
				if slices.Contains(strangers, r) || strings.HasSuffix(route, "/terminal/open") { // those are no pages, see TestTerminalOfATeam
					continue
				}
				if may.MatchString(r) && !not.MatchString(r) {
					if method == "GET" {
						if code, _ := p.visit(x.fill(route)); code == 403 {
							t.Errorf("%s is closed", r)
						}
					}
					continue
				}
				var e struct {
					Error struct {
						Code string `json:"code"`
					} `json:"error"`
				}
				if code := p.json(method, x.fill(route), `{"confirm":"x"}`, &e); code != 403 {
					t.Errorf("%s: %d %s", r, code, e.Error.Code)
				}
				if method == "GET" {
					if code, _ := p.get(x.fill(route)); code != 403 {
						t.Errorf("%s as a page: %d", r, code)
					}
				}
			}
			for _, call := range here.Engine.Calls("")[before:] {
				if !looks(call.Op) {
					t.Errorf("the engine was asked for %s", call.Op)
				}
			}
		})
	}
}

func looks(op string) bool {
	return regexp.MustCompile(`^(sys\.(info|metrics|services)|cron\.last|dns\.ds|software\.list|web\.get|waf\.log|mail\.(usage|queue|dkim|places|sending|ticket|trace|list_people)|account\.usage|cache\.get|app\.(ask|copies)|db\.(sizes|query|export)|site\.(log|key|state|stats|traffic)|files\.(list|get|read|all|bin|find|have|info|peek|places|size|tree)|updates\.list|firewall\.get|backup\.(list|get)|land\.of|scan\.get|doctor\.look|sys\.(rescues|history)|site\.doctor|history)`).MatchString(op)
}

// Somebody who looks after one website must not learn that there are others. Every page they can reach is read, in every
// arrangement of the panel, and every link on it has to lead somewhere.
func TestOneWebsiteOnly(t *testing.T) {
	x, d := defnes(t), somebody(t, "defne@kahve.example")
	parts := []string{}
	for _, p := range panel.Parts {
		if !p.Wide && p.Key != panel.PartAI {
			parts = append(parts, p.Key)
		}
	}
	m, p := mate(t, "defne@kahve.example", panel.SaveMate{Role: panel.RoleOwn, Parts: parts, Only: true, Sites: []int64{x.site}})
	// Work and changes of the others, with their names
	here.Panel.Audit(t.Context(), d, "site.edit", "rapor.example")
	if err := here.Panel.SaveJob(t.Context(), d, core.Job{Site: x.report, When: "5 5 * * *", Command: "python gizli.py"}); err != nil {
		t.Fatal(err)
	}
	if _, err := here.Panel.MakeBackup(t.Context(), d, d.ID, x.report); err != nil {
		t.Fatal(err)
	}
	here.Panel.Wait(10 * time.Second)
	jobs, _ := here.Panel.Jobs(t.Context(), d)
	jobs = slices.DeleteFunc(jobs, func(j panel.Job) bool { return j.Site != x.report })
	secret := regexp.MustCompile(`rapor|api\.kahve|gizli\.py|_stok|panel-blog|tasarimci|can@muhasebe`)
	clean := func(at, body string) {
		if s := secret.FindString(body); s != "" {
			i := strings.Index(body, s)
			t.Errorf("%s shows %q: …%s…", at, s, body[max(0, i-100):min(len(body), i+100)])
		}
	}
	for _, skin := range []string{"", "cpanel", "plesk"} {
		p.post("/account/look", url.Values{"skin": {skin}, "locale": {"en"}})
		if n := p.walk(clean); n < 25 {
			t.Errorf("only %d pages were reached", n)
		}
	}
	all, _ := here.Web.Routes()
	for r := range all {
		if method, route, _ := strings.Cut(r, " "); method == "GET" && !slices.Contains(strangers, r) {
			var raw json.RawMessage
			if route != "/files/get" && route != "/databases/:id/export" && p.json("GET", x.fill(route), "", &raw) == 200 {
				clean(r, string(raw))
			}
		}
	}
	for _, q := range []string{"rapor", "stok", "api", "defne"} {
		_, body := p.get("/search?q=" + q)
		clean("search "+q, body)
	}
	// What belongs to the others is not there, whatever they try.
	before := len(here.Engine.Calls(""))
	report, api := fmt.Sprintf("/sites/%d", x.report), fmt.Sprintf("/sites/%d", x.api)
	for _, at := range []string{report, report + "/settings", report + "/logs", report + "/stats", report + "/backups", report + "/terminal", report + "/deploy", api, api + "/gate", api + "/rules", fmt.Sprintf("/databases/%d", x.stock), "/files?path=sites/rapor.example", "/files?path=sites", "/files?path=.", "/files/get?path=sites/rapor.example/app.py", "/files/edit?path=.ssh/authorized_keys",
		"/files/all?path=sites/rapor.example&kind=tar", "/files/info?path=sites/rapor.example/app.py", "/files/size?path=sites/rapor.example", "/files/find?path=sites&name=app", "/files/find?path=.&text=a", "/files/find?name=app",
		"/files/tree?path=sites/rapor.example", "/files/tree?to=sites/rapor.example", "/files/tree?path=sites&to=rapor.example", "/files/peek?path=sites/rapor.example/a.zip", "/files/view?path=sites/rapor.example/a.png", "/files?path=sites/kahve.example/../rapor.example"} {
		var raw json.RawMessage
		if code := p.json("GET", at, "", &raw); code != 404 && code != 409 && code != 422 && !(code == 200 && (strings.HasPrefix(at, "/files?") || strings.HasPrefix(at, "/files/tree?"))) {
			t.Errorf("%s: %d", at, code)
		}
		clean(at, string(raw))
	}
	for at, in := range map[string]string{
		report: `{"backup":false}`, report + "/run": `{"command":"id"}`, report + "/deploy": `{}`, report + "/backups": `{}`, report + "/do/restart": `{}`, report + "/certificate": `{}`, report + "/test": `{"minutes":5}`,
		"/cron": fmt.Sprintf(`{"site":%d,"when":"* * * * *","command":"id"}`, x.report), fmt.Sprintf("/cron/%d/run", jobs[0].ID): `{}`, fmt.Sprintf("/cron/%d/remove", jobs[0].ID): `{}`,
		"/databases": fmt.Sprintf(`{"name":"x","engine":"mariadb","site":%d}`, x.report), fmt.Sprintf("/databases/%d/query", x.stock): `{"sql":"select 1"}`, fmt.Sprintf("/databases/%d/password", x.stock): `{}`,
		"/files/write": `{"path":"sites/rapor.example/x.py","text":"x"}`, "/files/remove": `{"paths":["sites/rapor.example/app.py"]}`, "/files/move": `{"path":"sites/kahve.example/a","to":"sites/rapor.example/a"}`, "/files/mkdir": `{"path":"x"}`,
		"/files/pack": `{"paths":["sites/rapor.example"],"to":"sites/kahve.example/all.zip"}`, "/files/copy": `{"paths":["sites/rapor.example/app.py"],"to":"sites/kahve.example"}`, "/files/chmod": `{"paths":["sites/rapor.example/app.py"],"mode":"777","within":null}`,
		"/files/own": `{"paths":["sites/rapor.example"]}`, "/files/fetch": `{"url":"https://example.com/a","to":"sites/rapor.example"}`,
	} {
		if code := p.json("POST", at, in, nil); code < 400 {
			t.Errorf("%s: %d", at, code)
		}
	}
	// No name for all others either: a database without a website, a site under a name next to the others
	if code := p.json("POST", "/databases", `{"name":"x","engine":"mariadb"}`, nil); code != 422 {
		t.Errorf("a database for no website: %d", code)
	}
	if code := p.json("POST", fmt.Sprintf("/sites/%d", x.site), `{"aliases":["www.kahve.example","rapor.example"]}`, nil); code < 400 {
		t.Errorf("a name of another site: %d", code)
	}
	for _, call := range here.Engine.Calls("")[before:] {
		if !looks(call.Op) && call.Op != "files.list" {
			t.Errorf("the engine was asked for %s", call.Op)
		}
	}
	// When the website goes, nothing is left, instead of everything.
	if _, err := here.Panel.DB.Exec(`UPDATE users SET rights = replace(rights, ?, '"sites":[]') WHERE id = ?`, fmt.Sprintf(`"sites":[%d]`, x.site), m.ID); err != nil {
		t.Fatal(err)
	}
	var sites []panel.Site
	if p.json("GET", "/sites", "", &sites); len(sites) != 0 {
		t.Errorf("without a website they see %d", len(sites))
	}
}

// Every link of every page leads somewhere, for each ready role.
func TestPagesOfRoles(t *testing.T) {
	for owner, roles := range map[string][]string{"defne@kahve.example": {panel.RoleSites, panel.RoleMail, panel.RoleLook}, "ege@ajans.example": {panel.RoleAll}, "bora@panel.example": {panel.RoleCustomers, panel.RoleLook}} {
		for _, role := range roles {
			t.Run(owner+" "+role, func(t *testing.T) {
				_, p := mate(t, owner, panel.SaveMate{Role: role, Name: "Ekip Üyesi"})
				forms := regexp.MustCompile(`<form method="post" action="([^"]*)"`)
				p.walk(func(at, body string) {
					if !strings.Contains(body, "Ekip Üyesi") && !strings.Contains(at, "part=") {
						t.Errorf("%s does not say who is here", at)
					}
					if role == panel.RoleLook && strings.Contains(body, `type="file"`) {
						t.Errorf("%s offers to send a file", at)
					}
					for _, m := range forms.FindAllStringSubmatch(body, -1) {
						to := strings.ReplaceAll(m[1], "&amp;", "&")
						if role == panel.RoleLook && to != "/logout" && to != "/ai" && !strings.HasPrefix(to, "/account") {
							t.Errorf("%s offers a change at %s", at, to)
						}
						if regexp.MustCompile(`^/(team|signin|plans|settings)`).MatchString(to) {
							t.Errorf("%s offers %s", at, to)
						}
					}
				})
			})
		}
	}
}

// What a member does with their own sign-in is theirs, and what the owner has stays the owner's.
func TestMembersSignInThemselves(t *testing.T) {
	m, p := mate(t, "defne@kahve.example", panel.SaveMate{Role: panel.RoleAll, Name: "Ali"})
	var me struct {
		Me struct {
			Email string `json:"email"`
		} `json:"me"`
		Sessions []struct{} `json:"sessions"`
	}
	p.json("GET", "/account", "", &me)
	if me.Me.Email != m.Email || len(me.Sessions) != 1 {
		t.Errorf("the page of the member: %+v", me)
	}
	if code := p.json("POST", "/account/password", `{"old":"`+stand.Password+`","password":"Baska-Parola-2026"}`, nil); code != 200 {
		t.Errorf("the own password: %d", code)
	}
	enter(t, "defne@kahve.example") // hers is still the old one
	// The owner sees by name who did what, and not the visits as her own.
	if code := p.json("POST", "/cron", fmt.Sprintf(`{"site":%d,"when":"1 1 * * *","command":"true"}`, defnes(t).site), nil); code != 200 {
		t.Fatal(code)
	}
	owner := enter(t, "defne@kahve.example")
	if _, body := owner.get("/activity"); !strings.Contains(body, m.Email) {
		t.Error("the activity does not name the member")
	}
	// Whatever a member sends, they get no more rights than the owner gave.
	team := fmt.Sprintf("/team/%d", m.ID)
	for at, in := range map[string]string{team: `{"role":"all"}`, "/team": `{"email":"x@y.example","role":"all"}`, team + "/pause": `{"on":false}`, team + "/remove": `{}`} {
		if code := p.json("POST", at, in, nil); code != 403 {
			t.Errorf("%s: %d", at, code)
		}
	}
	// An app password of a member is worth what the member is worth, at the moment it is used.
	var made struct {
		Show []struct{ Value string } `json:"show"`
	}
	if code := p.json("POST", "/account/tokens", `{"name":"betik"}`, &made); code != 200 || len(made.Show) == 0 {
		t.Fatal(code, made)
	}
	key := made.Show[len(made.Show)-1].Value
	with := func(method, at, in string) int {
		req, _ := http.NewRequest(method, site.URL+at, strings.NewReader(in))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-As", "1") // only root may say this
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if with("GET", "/databases", "") != 200 || with("GET", "/servers", "") != 403 || with("POST", "/team", `{"email":"x@y.example","role":"all"}`) != 403 {
		t.Error("the app password is not worth what the member is worth")
	}
	if n := with("POST", "/account/password", `{"old":"Baska-Parola-2026","password":"Ucuncu-Parola-2026"}`); n != 409 {
		t.Errorf("an app password changes the password: %d", n)
	}
	d := somebody(t, "defne@kahve.example")
	if _, err := here.Panel.SaveMate(t.Context(), d, panel.SaveMate{ID: m.ID, Email: m.Email, Role: panel.RoleMail, Look: true}); err != nil {
		t.Fatal(err)
	}
	if with("GET", "/databases", "") != 403 || with("GET", "/mail", "") != 200 || with("POST", "/mail", `{"domain":"x.example"}`) != 403 {
		t.Error("the app password keeps rights the member lost")
	}
	if code, _ := p.get("/databases"); code != 403 {
		t.Errorf("the open window keeps rights the member lost: %d", code)
	}
	h := helper{person: person{t, &http.Client{}}, password: key}
	names := h.tools()
	for _, n := range []string{"list_databases", "list_sites", "make_site", "save_mailbox", "list_team", "list_accounts"} {
		if slices.Contains(names, n) {
			t.Errorf("an AI program of the member is offered %s", n)
		}
	}
	if !slices.Contains(names, "list_mail") {
		t.Errorf("no e-mail among %v", names)
	}
	if text, ok := h.use("read_page", map[string]any{"path": "/databases"}); ok {
		t.Errorf("a program reads a closed page: %.100s", text)
	}

	// Paused, then paused with the owner, then gone
	gone := func(why string) {
		t.Helper()
		if n := with("GET", "/mail", ""); n != 401 && n != 403 {
			t.Errorf("%s: the app password answers %d", why, n)
		}
		if code := p.json("GET", "/mail", "", nil); code != 401 {
			t.Errorf("%s: the open window answers %d", why, code)
		}
		if code := p.json("POST", "/login", `{"email":"`+m.Email+`","password":"Baska-Parola-2026"}`, nil); code < 400 {
			t.Errorf("%s: they sign in", why)
		}
	}
	back := func() {
		t.Helper()
		if code := p.json("POST", "/login", `{"email":"`+m.Email+`","password":"Baska-Parola-2026"}`, nil); code != 200 {
			t.Fatalf("they cannot come back: %d", code)
		}
	}
	if code := owner.json("POST", team+"/pause", `{"on":true}`, nil); code != 200 {
		t.Fatal(code)
	}
	gone("paused")
	owner.json("POST", team+"/pause", `{"on":false}`, nil)
	back()
	boss := somebody(t, "bora@panel.example")
	if _, err := here.Panel.Suspend(t.Context(), boss, d.ID, true); err != nil {
		t.Fatal(err)
	}
	gone("the owner is paused")
	if _, err := here.Panel.Suspend(t.Context(), boss, d.ID, false); err != nil {
		t.Fatal(err)
	}
	here.Panel.Wait(10 * time.Second)
	back()
	if err := here.Panel.RemoveMate(t.Context(), d, m.ID); err != nil {
		t.Fatal(err)
	}
	gone("removed")
}

// Somebody who looks after customers can work in their accounts, and only as long as they look after them.
func TestMembersInAccounts(t *testing.T) {
	m, p := mate(t, "ege@ajans.example", panel.SaveMate{Role: panel.RoleAll})
	selin, defne := somebody(t, "selin@butik.example"), somebody(t, "defne@kahve.example")
	if code := p.json("POST", fmt.Sprintf("/customers/%d/enter", defne.ID), `{}`, nil); code != 404 {
		t.Errorf("into the account of somebody else: %d", code)
	}
	if code := p.json("POST", fmt.Sprintf("/customers/%d", selin.ID), `{"email":"mine@evil.example"}`, nil); code < 400 {
		t.Errorf("a member changes the address a customer signs in with: %d", code)
	}
	if code := p.json("POST", fmt.Sprintf("/customers/%d", selin.ID), `{"password":"Baska-Parola-2026"}`, nil); code < 400 {
		t.Errorf("a member changes the password of a customer: %d", code)
	}
	if code := p.json("POST", fmt.Sprintf("/customers/%d/enter", selin.ID), `{}`, nil); code != 200 {
		t.Fatalf("into the account of a customer: %d", code)
	}
	if code, _ := p.get("/sites"); code != 200 {
		t.Errorf("the websites of the customer: %d", code)
	}
	for _, at := range []string{"/account", "/team", "/customers"} {
		if code, _ := p.get(at); code != 403 {
			t.Errorf("%s of the customer: %d", at, code)
		}
	}
	if _, err := here.Panel.SaveMate(t.Context(), somebody(t, "ege@ajans.example"), panel.SaveMate{ID: m.ID, Email: m.Email, Role: panel.RoleMail}); err != nil {
		t.Fatal(err)
	}
	if code := p.json("GET", "/sites", "", nil); code != 401 && code != 403 {
		t.Errorf("still in the account of the customer: %d", code)
	}
}

func TestTeamPage(t *testing.T) {
	p, x := enter(t, "defne@kahve.example"), defnes(t)
	p.post("/account/look", url.Values{"locale": {"en"}})
	t.Cleanup(func() { p.post("/account/look", url.Values{"locale": {"tr"}}) })
	form := url.Values{"name": {"Deniz"}, "email": {"Deniz@Yardim.example"}, "role": {"own"}, "_parts": {"1"}, "parts": {"files", "mail"}, "_look": {"1"}, "look": {"on"}, "_only": {"1"}, "only": {"on"}, "_sites": {"1"}, "sites": {fmt.Sprint(x.site), fmt.Sprint(x.api)}}
	req := func(at string, v url.Values) (int, string) {
		r, _ := http.NewRequest("POST", site.URL+at, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		return p.read(p.Do(r))
	}
	code, body := req("/team", form)
	if code != 200 || !strings.Contains(body, `"show"`) {
		t.Fatalf("%d %s", code, body)
	}
	find := func() (out struct {
		ID     int64        `json:"id"`
		Rights panel.Rights `json:"rights"`
		Where  []string     `json:"websites"`
	}) {
		var all struct {
			People []json.RawMessage `json:"people"`
		}
		p.json("GET", "/team", "", &all)
		for _, raw := range all.People {
			if strings.Contains(string(raw), "deniz@yardim.example") {
				_ = json.Unmarshal(raw, &out)
			}
		}
		return out
	}
	m := find()
	if !slices.Equal(m.Rights.Parts, []string{"files", "mail"}) || !m.Rights.Look || !slices.Equal(m.Where, []string{"api.kahve.example", "kahve.example"}) {
		t.Errorf("saved as %+v", m)
	}
	at := fmt.Sprintf("/team/%d", m.ID)
	if _, body := p.get(at); !strings.Contains(body, `value="files" checked`) || strings.Contains(body, `value="dns" checked`) {
		t.Error("the page does not show what was ticked")
	}
	form.Del("parts")
	if code, _ := req(at, form); code != 422 {
		t.Errorf("nothing ticked: %d", code)
	}
	form["parts"], form["role"] = []string{"server"}, []string{"own"}
	if code, _ := req(at, form); code != 422 {
		t.Errorf("a customer passes on the server: %d", code)
	}
	form["role"] = []string{panel.RoleCustomers}
	if code, _ := req(at, form); code != 422 {
		t.Errorf("a role of an administrator: %d", code)
	}
	form["role"], form["sites"] = []string{"sites"}, []string{"3"}
	if code, _ := req(at, form); code != 422 {
		t.Errorf("a website of somebody else: %d", code)
	}
	form["role"] = []string{"sites"}
	form.Del("only")
	form.Del("look")
	if code, body := req(at, form); code != 200 || find().Rights.Only || find().Rights.Look {
		t.Errorf("%d %s %+v", code, body, find())
	}
	if code := p.json("POST", at, `{"websites":["rapor.example"]}`, nil); code != 200 || !find().Rights.Only || find().Rights.Role != "sites" {
		t.Errorf("a program with names: %d %+v", code, find())
	}
	// The one who looks after her sees who is in there, and changes nothing. Neither does somebody else's customer.
	boss := enter(t, "bora@panel.example")
	if _, body := boss.get(fmt.Sprintf("/customers/%d", somebody(t, "defne@kahve.example").ID)); !strings.Contains(body, "deniz@yardim.example") {
		t.Error("the page about the customer does not show the team")
	}
	for who, q := range map[string]person{"the administrator": boss, "another customer": enter(t, "kaan@yazilim.example")} {
		if code := q.json("GET", at, "", nil); code != 404 {
			t.Errorf("%s sees somebody of a team: %d", who, code)
		}
		if code := q.json("POST", at+"/remove", "{}", nil); code != 404 {
			t.Errorf("%s removes somebody of a team: %d", who, code)
		}
	}
	if code := boss.json("POST", fmt.Sprintf("/customers/%d/enter", m.ID), "{}", nil); code != 404 {
		t.Errorf("somebody of a team is a customer: %d", code)
	}
	if code := p.json("POST", at+"/remove", "{}", nil); code != 200 || find().ID != 0 {
		t.Errorf("they are still there: %d", code)
	}
}

// Who is on the team is a matter for people: no app password adds, changes or takes off anybody, whoever made it, over the
// pages, the API or the tools. And nobody of a team passes anything on, least of all more than they have.
func TestOnlyTheOwnerLeadsTheTeam(t *testing.T) {
	p, ctx := here.Panel, t.Context()
	all := func() string {
		rows, err := p.DB.QueryContext(ctx, `SELECT email, rights, suspended, boss, password FROM users WHERE boss IS NOT NULL ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := ""
		for rows.Next() {
			var email, rights, paused, boss, hash string
			if err := rows.Scan(&email, &rights, &paused, &boss, &hash); err != nil {
				t.Fatal(err)
			}
			out += strings.Join([]string{email, rights, paused, boss, hash}, " ") + "\n"
		}
		return out
	}
	send := func(secret, path, body string) int {
		req, _ := http.NewRequest("POST", site.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	for i, owner := range []string{"bora@panel.example", "ege@ajans.example", "defne@kahve.example"} {
		o := somebody(t, owner)
		m, page := mate(t, owner, panel.SaveMate{Role: panel.RoleAll, Email: "her-" + jsonID(int64(i)) + "@ekip.example"})
		weak, weakPage := mate(t, owner, panel.SaveMate{Role: panel.RoleMail, Look: true, Email: "az-" + jsonID(int64(i)) + "@ekip.example"})
		requests := map[string]string{}
		for _, x := range []*panel.User{m, weak} {
			at := "/team/" + jsonID(x.ID)
			requests[at] = `{"email":"` + x.Email + `","role":"all","password":"Uzun-Bir-Parola-79"}`
			requests[at+"/pause"], requests[at+"/invite"], requests[at+"/remove"] = `{"on":true}`, `{}`, `{"confirm":"`+x.Email+`"}`
		}
		requests["/team"] = `{"email":"yeni@ekip.example","role":"all","password":"Uzun-Bir-Parola-79"}`
		before := all()
		for who, u := range map[string]*panel.User{"the owner": o, "somebody with everything": m} {
			u := *u
			secret, err := p.AddToken(ctx, &u, "Program", false)
			if err != nil {
				t.Fatal(err)
			}
			for path, body := range requests {
				if code := send(secret, path, body); code != http.StatusForbidden && code != http.StatusConflict {
					t.Errorf("%s: a program of %s at %s: %d", owner, who, path, code)
				}
			}
			// Somebody of a team is no account, so nothing leads to them there either.
			for _, end := range []string{"", "/remove", "/invite", "/pause", "/extra"} {
				if code := send(secret, "/customers/"+jsonID(weak.ID)+end, `{"email":"x@ekip.example","name":"x","password":"Uzun-Bir-Parola-79","confirm":"`+weak.Account+`","on":true}`); code < 400 {
					t.Errorf("%s: a program of %s changes somebody of the team as an account at %q: %d", owner, who, end, code)
				}
			}
			if u.Role == panel.Admin || u.OfAdmin() {
				for path, body := range map[string]string{"/customers": `{"role":"admin","email":"sahte@panel.example","name":"Sahte","password":"Uzun-Bir-Parola-78"}`,
					"/settings/post": `{"host":"203.0.113.9","port":25,"from":"panel@evil.example"}`, "/servers/1/hostname": `{"hostname":"panel.evil.example"}`, "/signin/brand": `{"name":"Sahte"}`} {
					if code := send(secret, path, body); code != http.StatusForbidden && code != http.StatusConflict {
						t.Errorf("%s: a program of %s at %s: %d", owner, who, path, code)
					}
				}
			}
		}
		for who, q := range map[string]person{"somebody with everything": page, "somebody who looks at the mail": weakPage} {
			for path, body := range requests {
				if code := q.json("POST", path, body, nil); code != http.StatusForbidden {
					t.Errorf("%s: %s at %s: %d", owner, who, path, code)
				}
			}
		}
		// A link that signs a customer in opens a session that knows nothing of the team any more.
		if owner != "defne@kahve.example" {
			link := "/customers/" + jsonID(somebody(t, "selin@butik.example").ID) + "/link"
			for who, x := range map[string]struct {
				u    *panel.User
				want int
			}{"the owner": {o, 200}, "somebody with everything": {m, 403}} {
				u := *x.u
				secret, err := p.AddToken(ctx, &u, "Shop", false)
				if err != nil {
					t.Fatal(err)
				}
				if code := send(secret, link, `{}`); code != x.want {
					t.Errorf("%s: a program of %s makes a link: %d", owner, who, code)
				}
			}
			if code := page.json("POST", link, `{}`, nil); code != 403 {
				t.Errorf("%s: somebody of the team makes a link: %d", owner, code)
			}
			acting, err := p.Acting(ctx, m)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.SignInLink(ctx, acting, somebody(t, "selin@butik.example").ID); err == nil {
				t.Errorf("%s: a link without the page", owner)
			}
		}
		if after := all(); after != before {
			t.Errorf("%s: it was refused and happened all the same\n%s\n%s", owner, before, after)
		}
		if p.Setting(ctx, "brand_name") != "" || p.Setting(ctx, "hostname:1") == "panel.evil.example" || p.Post(ctx).Host == "203.0.113.9" {
			t.Error("the panel was changed")
		}
	}
	// A tool for AI programs shows the team to its owner, and none changes it.
	_, list := hire(t, "bora@panel.example", "change").ask("tools/list", nil, nil)
	if len(list.Result.Tools) < 20 {
		t.Fatalf("%d tools", len(list.Result.Tools))
	}
	for _, x := range list.Result.Tools {
		if strings.Contains(x.Name, "team") && !x.Notes.Look {
			t.Errorf("%s changes the team", x.Name)
		}
	}
}

// Somebody is paused and goes on a moment later, while the server is still busy with the pause. What was said last counts.
func TestPauseAndResume(t *testing.T) {
	p, ctx := here.Panel, t.Context()
	boss, d := somebody(t, "bora@panel.example"), somebody(t, "defne@kahve.example")
	old := here.Engine.Answers["site.apply"]
	defer here.Engine.On("site.apply", old)
	var mu sync.Mutex
	last := map[string]bool{}
	begun, busy := make(chan struct{}), sync.Once{}
	here.Engine.On("site.apply", func(in json.RawMessage) (any, error) {
		var s core.Site
		if err := json.Unmarshal(in, &s); err != nil {
			t.Error(err)
		}
		if s.Suspended {
			busy.Do(func() { close(begun) })
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		last[s.Domain] = s.Suspended
		mu.Unlock()
		if old == nil {
			return nil, nil
		}
		return old(in)
	})
	if _, err := p.Suspend(ctx, boss, d.ID, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-begun:
	case <-time.After(10 * time.Second):
		t.Fatal("no site was paused")
	}
	if _, err := p.Suspend(ctx, boss, d.ID, false); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	sites, err := p.Sites(ctx, d, 0)
	if err != nil || len(sites) == 0 || len(last) != len(sites) {
		t.Fatalf("%d sites, %d sent, %v", len(sites), len(last), err)
	}
	for _, s := range sites {
		if s.Suspended || last[s.Domain] {
			t.Errorf("%s stays paused", s.Domain)
		}
	}
}
