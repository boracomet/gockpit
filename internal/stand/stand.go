// Package stand is a stand-in for the engine: it takes every call, remembers it and answers with samples. Tests use it,
// and so does cmd/preview, which shows the pages without a server.
package stand

import (
	"context"
	"embed"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

//go:embed *.json
var files embed.FS

type Call struct {
	Op string
	In json.RawMessage
}

type Engine struct {
	mu      sync.Mutex
	Answers map[string]func(in json.RawMessage) (any, error)
	calls   []Call
}

// Start listens where the panel looks for its engine. dir is an empty folder.
func Start(dir string) (*Engine, func(), error) {
	e := &Engine{Answers: map[string]func(json.RawMessage) (any, error){}}
	for _, n := range []string{"software.list", "web.get", "sys.info", "sys.services", "firewall.get"} {
		raw, err := files.ReadFile(n + ".json")
		if err != nil {
			return nil, nil, err
		}
		e.Say(n, json.RawMessage(raw))
	}
	e.samples()
	e.Say("updates.list", engine.Updates{Looked: time.Now().Unix() - 3*3600, Self: engine.Self{Now: brand.Version, New: "0.2.0", Date: "2026-12-31", Safety: true, Notes: core.T("Traffic a month as a limit, and a repair tool.", "Aylık trafik sınırı ve onarma aracı.")}, List: []engine.Update{{Name: "nginx", From: "1.26.3-3", To: "1.26.3-3+deb13u2", Safety: true}, {Name: "openssl", From: "3.5.1-1", To: "3.5.4-1~deb13u1", Safety: true}, {Name: "curl", From: "8.14.1-2", To: "8.14.1-2+deb13u3"}}})
	engine.Socket = filepath.Join(dir, "e.sock")
	l, err := net.Listen("unix", engine.Socket)
	if err != nil {
		return nil, nil, err
	}
	s := &http.Server{Handler: e}
	go func() { _ = s.Serve(l) }()
	return e, func() { _ = s.Close(); _ = os.Remove(engine.Socket) }, nil
}

// Say makes an operation answer with v from now on.
func (e *Engine) Say(op string, v any) {
	e.On(op, func(json.RawMessage) (any, error) { return v, nil })
}

func (e *Engine) On(op string, f func(in json.RawMessage) (any, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Answers[op] = f
}

// Calls returns what was asked for so far, only op when it is not "".
func (e *Engine) Calls(op string) (out []Call) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.calls {
		if op == "" || c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	op := strings.TrimPrefix(r.URL.Path, "/v1/")
	var in json.RawMessage
	_ = json.NewDecoder(r.Body).Decode(&in)
	e.mu.Lock()
	e.calls = append(e.calls, Call{op, in})
	f := e.Answers[op]
	e.mu.Unlock()
	var out any
	var err error
	if f != nil {
		out, err = f(in)
	}
	end := map[string]any{"done": true}
	if err != nil {
		end["err"] = core.AsError(err)
	} else {
		end["out"] = out
	}
	_ = json.NewEncoder(w).Encode(end)
}

func ptr(s string) *string { return &s }

func (e *Engine) samples() {
	now := time.Now().Unix()
	wave := func(n int, step int64) (out []engine.Sample) {
		for i := range n {
			x := float64(i)
			out = append(out, engine.Sample{At: now - int64(n-i)*step, CPU: 18 + 9*math.Sin(x/9) + 5*math.Sin(x/2.3), Memory: int64((3.1 + .25*math.Sin(x/20)) * (1 << 30)), MemTotal: 8 << 30,
				Disk: 61<<30 + int64(i)<<21, DiskAll: 160 << 30, In: int64(90e3 + 60e3*math.Sin(x/6)), Out: int64(700e3 + 450e3*math.Sin(x/7) + 160e3*math.Sin(x/1.7)), Load: 0.42})
		}
		return out
	}
	e.Say("sys.metrics", map[string]any{"hour": wave(180, 20), "day": wave(144, 600)})
	e.Say("sys.hash", "$6$sample$sample")
	e.Say("site.state", panel.State{State: "active", Memory: 48 << 20, Cert: &core.CertInfo{Issuer: "Let's Encrypt", Until: time.Now().AddDate(0, 0, 71), Names: []string{"kahve.example", "www.kahve.example"}}})
	e.Say("tunnel.test", engine.Test{Address: "https://sample-words-stand-here.trycloudflare.com", Until: now + 3600})
	e.Say("tunnel.state", engine.Tunnel{There: true, Up: true})
	e.Say("site.key", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEsampleSampleSampleSampleSampleSampleSample kahve")
	e.Say("site.logs", []string{`203.0.113.7 - - [31/Dec/2026:14:02:11 +0300] "GET / HTTP/2.0" 200 18342 "-" "Mozilla/5.0"`, `203.0.113.7 - - [31/Dec/2026:14:02:11 +0300] "GET /wp-content/themes/kahve/style.css HTTP/2.0" 200 6120 "https://kahve.example/" "Mozilla/5.0"`, `198.51.100.23 - - [31/Dec/2026:14:02:40 +0300] "GET /menu HTTP/2.0" 200 9120 "-" "Mozilla/5.0"`})
	days := []engine.Day{}
	for i := range 30 {
		h := 900 + int(500*math.Sin(float64(i)/3)) + i*22
		days = append(days, engine.Day{Date: time.Now().AddDate(0, 0, i-29).Format("2006-01-02"), Hits: h, Visitors: h / 6, Bytes: int64(h) * 42_000})
	}
	e.Say("site.stats", engine.Stats{Days: days, Pages: []engine.Count{{Name: "/", N: 9120}, {Name: "/menu", N: 4210}, {Name: "/iletisim", N: 1100}}, From: []engine.Count{{Name: "google.com", N: 3100}, {Name: "instagram.com", N: 940}}, Codes: []engine.Count{{Name: "200", N: 28100}, {Name: "404", N: 312}}})
	e.Say("backup.list", []engine.Backup{{Name: "20261231-030000", At: now - 11*3600, Size: 184 << 20, Databases: []engine.Database{{Name: "defne_wp"}}}, {Name: "20261230-030000", At: now - 35*3600, Size: 183 << 20, Databases: []engine.Database{{Name: "defne_wp"}}}})
	e.Say("db.sizes", map[string]int64{"defne_wp": 38 << 20, "defne_stok": 4 << 20})
	e.Say("db.query", []engine.Result{{Columns: []string{"ID", "post_title", "post_status"}, Rows: [][]*string{{ptr("1"), ptr("Merhaba dünya"), ptr("publish")}, {ptr("2"), ptr("Menü"), ptr("publish")}, {ptr("3"), ptr("Taslak"), nil}}, Affected: 3}})
	var traffic []engine.Traffic
	for i, d := range days {
		traffic = append(traffic, engine.Traffic{Site: 1, Day: d.Date, Hits: int64(d.Hits), Bytes: d.Bytes}, engine.Traffic{Site: 2, Day: d.Date, Hits: int64(200 + i*7), Bytes: int64(9+i%5) << 20})
	}
	e.Say("site.traffic", traffic)
	e.Say("account.usage", []engine.Usage{{Name: "yonetici", Disk: 5 << 30, Memory: 310 << 20, CPU: 4, Procs: 14, IOPS: 60, IO: 3e6}, {Name: "defne", Disk: 2400 << 20, Memory: 420 << 20, CPU: 11, Procs: 21, IOPS: 240, IO: 9e6}})
	e.Say("mail.queue", json.RawMessage(`{"all":2,"list":[{"id":"4cXyZ12abcz1Fq","queue":"deferred","at":`+strconv.FormatInt(time.Now().Unix()-5400, 10)+`,"size":41200,"from":"info@kahve.example","to":[{"address":"satis@tedarik.example","why":"connect to tedarik.example[192.0.2.14]:25: Connection timed out"}]},{"id":"4cXyZ22abcz1Fr","queue":"active","at":`+strconv.FormatInt(time.Now().Unix()-20, 10)+`,"size":2100,"from":"info@kahve.example","to":[{"address":"ayse@posta.example","why":""}]}]}`))
	e.Say("mail.usage", map[string]int64{"info@kahve.example": 212 << 20})
	e.Say("mail.places", map[string]core.MailPlace{"kahve.example": {Host: "mail.kahve.example", Web: "https://webmail.kahve.example", Dav: "https://webmail.kahve.example/dav/", Open: core.MailNames("kahve.example"), Names: core.MailNames("kahve.example"), Until: time.Now().Unix() + 71*86400}})
	e.On("mail.list_people", func(raw json.RawMessage) (any, error) {
		var in core.ListChange
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		out := core.ListPeople{Members: []core.ListMember{{Address: "ayse@posta.example", Since: now - 40*86400}, {Address: "mehmet@isyeri.example", Since: now - 12*86400, Bad: 3, LastBad: now - 86400, Paused: true}}, Waiting: 1, Added: len(in.Add), Removed: len(in.Remove)}
		for _, a := range in.Add {
			out.Members = append(out.Members, core.ListMember{Address: a, Since: now})
		}
		return out, nil
	})
	e.Say("mail.fetch", engine.Fetched{Folders: 6, Letters: 1240, Known: 12, Bytes: 310 << 20})
	e.Say("mail.sending", []engine.Sending{{Key: "box:info@kahve.example", Kind: "box", Name: "info@kahve.example", Hour: 214, Day: 240, Limit: 200, Refused: 38, Held: now - 900}, {Key: "site:1", Kind: "site", Name: "kahve.example", Hour: 12, Day: 130, Limit: 500, Own: true}, {Key: "domain:kahve.example", Kind: "domain", Name: "kahve.example", Hour: 214, Day: 260, Limit: 400}})
	e.Say("mail.trace", []engine.Trail{
		{ID: "4cXyZ12abcz1Fq", At: now - 600, From: "info@kahve.example", Via: "info@kahve.example", Size: 41200, To: []engine.Fate{{Address: "satis@tedarik.example", State: "waiting", Why: "connect to tedarik.example[192.0.2.14]:25: Connection timed out", At: now - 60}, {Address: "ayse@posta.example", State: "sent", At: now - 599}}},
		{ID: "4cXyZ22abcz1Fr", At: now - 5400, From: "kampanya@reklam.example", Via: "out.reklam.example[192.0.2.44]", Size: 9000, To: []engine.Fate{{Address: "info@kahve.example", State: "folder", Folder: "Junk", At: now - 5400}}},
		{At: now - 9000, From: "x@bad.example", To: []engine.Fate{{Address: "info@kahve.example", State: "refused", Why: "5.7.1 Spam message rejected", At: now - 9000}}}})
	e.Say("mail.ticket", core.MailTicket{Code: "ornekOrnekOrnekOrnekOrnekOrnekOrnekOrnek", Hosts: []string{"panel.lab", "172.17.0.2"}})
	e.Say("mail.back", "info@kahve.example")
	e.On("mail.check", func(in json.RawMessage) (any, error) {
		var v struct{ Password string }
		err := json.Unmarshal(in, &v)
		return v.Password == Password, err
	})
	e.Say("mail.dkim", map[string]string{"kahve.example": "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAsamplesamplesample"})
	e.Say("dns.ds", []string{"kahve.example. 3600 IN DS 31337 13 2 A1B2C3D4E5F60718293A4B5C6D7E8F90A1B2C3D4E5F60718293A4B5C6D7E8F90"})
	e.On("land.of", func(in json.RawMessage) (any, error) {
		var v struct{ Address string }
		_ = json.Unmarshal(in, &v)
		return map[string]string{"land": map[string]string{"78.160.0.1": "TR", "1.0.1.1": "CN", "8.8.8.8": "US", "127.0.0.1": core.AtHome, "::1": core.AtHome}[v.Address]}, nil
	})
	e.Say("cron.last", []engine.JobRun{{ID: 1, At: now - 240, OK: true}})
	e.Say("site.run", map[string]any{"code": 0})
	e.Say("files.list", []engine.File{{Name: "wp-admin", Dir: true, Mode: "755", At: now - 9e5}, {Name: "wp-content", Dir: true, Mode: "755", At: now - 9e4}, {Name: ".htaccess", Size: 520, Mode: "644", At: now - 7e5}, {Name: "index.php", Size: 405, Mode: "644", At: now - 9e5}, {Name: "logo.png", Size: 48213, Mode: "644", At: now - 3e4}, {Name: "yedek.zip", Size: 12 << 20, Mode: "644", At: now - 3600}, {Name: "wp-config.php", Size: 3120, Mode: "600", At: now - 9e5}})
	e.On("files.read", func(in json.RawMessage) (any, error) {
		if strings.Contains(string(in), "/.htaccess") {
			return map[string]any{"text": "RewriteEngine On\nRewriteRule ^menu/(.*)$ /urunler/$1 [R=301,L]\nRewriteCond %{HTTP_USER_AGENT} semrush [NC]\nRewriteRule .* - [F]\nphp_value memory_limit 256M\nRewriteMap kucuk int:tolower\nRewriteRule ^index\\.php$ - [L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n"}, nil
		}
		return map[string]any{"text": "<?php\ndefine('WP_USE_THEMES', true);\nrequire __DIR__ . '/wp-blog-header.php';\n"}, nil
	})
}

// Password is the one of everybody in the sample.
const Password = "Ornek-Parola-2026"

// Fill makes a small company: an administrator, a reseller, customers, sites and all that belongs to them.
func Fill(ctx context.Context, p *panel.Panel) error {
	boss, err := p.AddPerson(ctx, nil, panel.NewPerson{Role: panel.Admin, Email: "bora@panel.example", Name: "Bora", Account: "yonetici", Password: Password, Locale: "tr"})
	if err != nil {
		return err
	}
	u := &boss
	if _, err := p.DB.ExecContext(ctx, `UPDATE servers SET name = 'panel.lab' WHERE id = 1`); err != nil {
		return err
	}
	if err := p.FirstPlans(ctx, u); err != nil {
		return err
	}
	plans, err := p.Plans(ctx, u)
	if err != nil {
		return err
	}
	of := func(role string) int64 {
		for _, pl := range plans {
			if pl.Role == role {
				return pl.ID
			}
		}
		return 0
	}
	add := func(role, name, email, account string) (*panel.User, error) {
		x, err := p.AddPerson(ctx, u, panel.NewPerson{Role: role, Email: email, Name: name, Account: account, Password: Password, Plan: of(role), Locale: "tr"})
		return &x, err
	}
	if _, err := add(panel.Reseller, "Ege Ajans", "ege@ajans.example", "egeajans"); err != nil {
		return err
	}
	d, err := add(panel.Customer, "Defne Kahve", "defne@kahve.example", "defne")
	if err != nil {
		return err
	}
	if _, err := add(panel.Customer, "Kaan Yazılım", "kaan@yazilim.example", "kaan"); err != nil {
		return err
	}
	var first int64
	for i, s := range []panel.NewSite{{User: d.ID, Domain: "kahve.example", WWW: true, Kind: core.KindPHP, Version: "8.3"}, {User: d.ID, Domain: "api.kahve.example", Kind: core.KindNode, Version: "24", Start: "node server.js"}, {Domain: "panel-blog.example", WWW: true, Kind: core.KindStatic}, {User: d.ID, Domain: "rapor.example", Kind: core.KindPython, Version: "3.13", Start: "gunicorn app:app"}} {
		m, err := p.AddSite(ctx, u, s)
		if err != nil {
			return err
		}
		if i == 0 {
			first = m.ID
		}
	}
	if err := p.SetGate(ctx, u, first, func(g *core.Gate) error {
		*g = core.Gate{Mode: core.GateNot, Lands: []string{"CN", "KP"}, Rules: []core.GateRule{
			{Do: "allow", From: []string{"203.0.113.7"}, Path: "/wp-login.php", Note: "Ofis"}, {Do: "block", Path: "/wp-login.php"}, {Do: "block", Agents: []string{"GPTBot", "CCBot"}, Off: true}}}
		return nil
	}); err != nil {
		return err
	}
	p.Wait(10 * time.Second)
	// The names of the sample do not exist, so no certificate can be fetched. All but one look as if it had worked.
	if _, err := p.DB.ExecContext(ctx, `UPDATE sites SET cert_until = ?, cert_error = '' WHERE domain <> 'rapor.example'`, time.Now().AddDate(0, 0, 71).Unix()); err != nil {
		return err
	}
	if _, err := p.AddDatabase(ctx, d, panel.NewDatabase{Name: "wp", Engine: "mariadb", Site: first}); err != nil {
		return err
	}
	if _, err := p.AddDatabase(ctx, d, panel.NewDatabase{Name: "stok", Engine: "postgresql"}); err != nil {
		return err
	}
	if err := p.SaveJob(ctx, d, core.Job{Site: first, When: "*/5 * * * *", Command: "php wp-cron.php"}); err != nil {
		return err
	}
	m, err := p.AddMailDomain(ctx, d, 0, "kahve.example")
	if err != nil {
		return err
	}
	if err := p.SaveMailbox(ctx, d, m, panel.SaveBox{Name: "info", Password: Password, Quota: 2048}); err != nil {
		return err
	}
	if err := p.AddAlias(ctx, d, m, "siparis", "info@kahve.example"); err != nil {
		return err
	}
	z, err := p.AddZone(ctx, d, 0, "kahve.example")
	if err != nil {
		return err
	}
	if err := p.SetDNSSEC(ctx, d, z, true); err != nil {
		return err
	}
	if _, err = p.AddFTP(ctx, d, 0, "tasarimci", Password, "sites"); err != nil {
		return err
	}
	p.Measure(ctx)
	return nil
}

// Link gives the customer of the sample an account at the stand-in for Cloudflare.
func Link(ctx context.Context, p *panel.Panel, a *cftest.API) error {
	a.Record("kahve.example", "A", "kahve.example", "203.0.113.80", true)
	a.Record("kahve.example", "CNAME", "www.kahve.example", "kahve.example", true)
	a.Record("kahve.example", "A", "api.kahve.example", "203.0.113.80", false)
	a.Record("kahve.example", "TXT", "kahve.example", `"v=spf1 mx ~all"`, false)
	a.Look(func() {
		a.Zones[0].Settings["ssl"] = "flexible"
		a.Zones[1].Status = "pending"
		a.Pools = []map[string]any{{"id": "pool1", "name": "istanbul", "enabled": true, "healthy": true, "origins": []any{map[string]any{"name": "web-1", "address": "192.0.2.10", "enabled": true, "weight": 1.0}, map[string]any{"name": "web-2", "address": "192.0.2.11", "enabled": false, "weight": 0.5}}}}
		a.Zones[0].Balancers = []map[string]any{{"id": "bal1", "name": "shop.kahve.example", "enabled": true, "proxied": true, "default_pools": []any{"pool1"}, "fallback_pool": "pool1"}}
	})
	root, err := p.Root(ctx)
	if err != nil {
		return err
	}
	people, err := p.People(ctx, root, panel.Customer)
	if err != nil {
		return err
	}
	for _, u := range people {
		if u.Account == "defne" {
			return p.LinkCloud(ctx, &u, cftest.Token)
		}
	}
	return core.ErrNotFound
}
