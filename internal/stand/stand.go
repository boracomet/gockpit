// Package stand is a stand-in for the engine: it takes every call, remembers it and answers with samples. Tests use it,
// and so does cmd/preview, which shows the pages without a server.
package stand

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/pictures"
	"github.com/boracomet/gockpit/internal/wire"
)

//go:embed *.json
var samples embed.FS

type Call struct {
	Op string
	In json.RawMessage
}

type Engine struct {
	VPN     *VPN
	mu      sync.Mutex
	Answers map[string]func(in json.RawMessage) (any, error)
	calls   []Call
	homes   homes
	shells  int
}

// Start listens where the panel looks for its engine. dir is an empty folder.
func Start(dir string) (*Engine, func(), error) {
	e := &Engine{Answers: map[string]func(json.RawMessage) (any, error){}}
	for _, n := range []string{"software.list", "web.get", "sys.info", "sys.services", "firewall.get"} {
		raw, err := samples.ReadFile(n + ".json")
		if err != nil {
			return nil, nil, err
		}
		e.Say(n, json.RawMessage(raw))
	}
	e.samples()
	e.apps()
	e.vpn()
	e.Say("updates.list", engine.Updates{Looked: time.Now().Unix() - 3*3600, Self: engine.Self{Now: brand.Version, New: "0.2.0", Date: "2026-12-31", Safety: true, Notes: core.T("Traffic a month as a limit, and a repair tool.", "Aylık trafik sınırı ve onarma aracı.")}, List: []engine.Update{{Name: "nginx", From: "1.26.3-3", To: "1.26.3-3+deb13u2", Safety: true}, {Name: "openssl", From: "3.5.1-1", To: "3.5.4-1~deb13u1", Safety: true}, {Name: "curl", From: "8.14.1-2", To: "8.14.1-2+deb13u3"}}})
	e.homes.dir = filepath.Join(dir, "home")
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

// Answer is what an operation says now, so that a test can put it back.
func (e *Engine) Answer(op string) func(json.RawMessage) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Answers[op]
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
	if at, ok := strings.CutPrefix(op, "visit/"); ok {
		tool(w, r, at)
		return
	}
	if op == "term.open" {
		e.shell(w, r)
		return
	}
	var in json.RawMessage
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&in)
	} else {
		in, _ = json.Marshal(r.URL.Query())
	}
	e.mu.Lock()
	e.calls = append(e.calls, Call{op, in})
	f := e.Answers[op]
	e.mu.Unlock()
	if op == "site.apply" {
		e.homes.add(in)
	}
	if f == nil && strings.HasPrefix(op, "files.") {
		e.homes.serve(w, r, in)
		return
	}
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

// tool stands in for phpMyAdmin and Adminer, for one that means harm: it tries to reach over to the panel.
func tool(w http.ResponseWriter, r *http.Request, at string) {
	if strings.HasSuffix(at, "/gone") {
		w.Header().Set(wire.Refused, "1")
		w.WriteHeader(http.StatusGone)
		_ = json.NewEncoder(w).Encode(wire.Line{Done: true, Err: &core.Error{Status: http.StatusGone, Code: "over"}})
		return
	}
	h := w.Header()
	h.Add("Set-Cookie", "tool_sid=1; Path=/; Domain=panel.example")
	h.Add("Set-Cookie", "__Host-gockpit=stolen; Path=/; Secure")
	h.Set("Strict-Transport-Security", "max-age=1")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, "tool at=%s base=%s cookie=[%s] auth=[%s] query=%s", at, r.Header.Get("X-Base"), r.Header.Get("Cookie"), r.Header.Get("Authorization"), r.URL.RawQuery)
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
	e.On("sys.history", func(in json.RawMessage) (any, error) {
		var v struct{ Days int }
		_ = json.Unmarshal(in, &v)
		list := wave(360, int64(v.Days)*240)
		h := engine.History{Most: list[0], Tight: list[0]}
		for i := range list {
			x := &list[i]
			x.Peak, x.Disk = x.CPU+6, 61<<30+int64(i)*int64(v.Days)<<21
			if x.Peak > h.Most.Peak {
				h.Most = *x
			}
			if x.Memory > h.Tight.Memory {
				h.Tight = *x
			}
		}
		h = engine.History{List: list, CPU: 18, Memory: 3 << 30, Most: h.Most, Tight: h.Tight, In: int64(v.Days) * 7e9, Out: int64(v.Days) * 60e9}
		if v.Days >= 7 {
			h.Full = 140
		}
		return h, nil
	})
	e.Say("sys.metrics", map[string]any{"hour": wave(180, 20), "day": wave(144, 600)})
	e.Say("sys.hash", "$6$sample$sample")
	e.Say("scan.get", engine.Scan{At: now - 5*3600, Files: 18342, Seconds: 214, Ready: true, Nights: true,
		Found:  []engine.Finding{{Path: "sites/kahve.example/public/wp-content/uploads/2026/12/x.php", Name: "Php.Webshell.Generic-9"}},
		Locked: []engine.Finding{{Path: "sites/kahve.example/public/wp-content/plugins/slider/cache.php", Name: "Php.Trojan.Agent-37", File: "SAMPLE", At: now - 9*86400}}})
	e.Say("scan.news", []engine.Scan{})
	e.containers(panel.State{State: "active", Memory: 48 << 20, Cert: &core.CertInfo{Issuer: "Let's Encrypt", Until: time.Now().AddDate(0, 0, 71), Names: []string{"kahve.example", "www.kahve.example"}},
		Small: &engine.Pictures{Result: pictures.Result{Count: 412, Copies: 388, Before: 96 << 20, After: 14 << 20, Used: 37 << 20, Left: 18}, At: now - 40, Busy: true}})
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
	e.vaults()
	e.imports()
	e.Say("visit.open", map[string]string{"id": "sampleVisitSampleVisit00"})
	e.Say("cache.get", []core.Cache{{Name: "redis", Installed: true, Memory: 64, Most: 512, Used: 9 << 20, Running: true, Socket: "/run/gockpit-redis/defne/redis.sock", URL: "unix:///run/gockpit-redis/defne/redis.sock"}, {Name: "memcached", Installed: true, Most: 512}})
	e.Say("db.sizes", map[string]int64{"mariadb/defne_wp": 38 << 20, "postgresql/defne_stok": 4 << 20, "mongodb/defne_sepet": 9 << 20})
	e.Say("db.query", []engine.Result{{Columns: []string{"ID", "post_title", "post_status"}, Rows: [][]*string{{ptr("1"), ptr("Merhaba dünya"), ptr("publish")}, {ptr("2"), ptr("Menü"), ptr("publish")}, {ptr("3"), ptr("Taslak"), nil}}, Affected: 3}})
	var traffic []engine.Traffic
	for i, d := range days {
		traffic = append(traffic, engine.Traffic{Site: 1, Day: d.Date, Hits: int64(d.Hits), Bytes: d.Bytes}, engine.Traffic{Site: 2, Day: d.Date, Hits: int64(200 + i*7), Bytes: int64(9+i%5) << 20})
	}
	e.Say("site.traffic", traffic)
	e.On("old.look", func(json.RawMessage) (any, error) { return before(), nil })
	e.Say("old.copy", engine.Copied{Files: 1840, Bytes: 96 << 20, Links: 1})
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
	e.On("site.look", func(in json.RawMessage) (any, error) { // every site answers
		var v []core.Look
		_ = json.Unmarshal(in, &v)
		out := []core.Seen{}
		for _, l := range v {
			out = append(out, core.Seen{ID: l.ID, Code: 200, MS: int(180 + l.ID%7*40), Word: true, Until: now + 71*86400, Trusted: true})
		}
		return out, nil
	})
	e.Say("sys.rescues", []engine.Rescue{{N: 1, At: now - 26*3600, Name: "mariadb", Title: "MariaDB", What: "ended"}, {N: 2, At: now - 5*3600, Name: "redis-server", Title: "Redis", What: "hung"}})
	e.ailments()
	e.On("land.of", func(in json.RawMessage) (any, error) {
		var v struct{ Address string }
		_ = json.Unmarshal(in, &v)
		return map[string]string{"land": map[string]string{"78.160.0.1": "TR", "1.0.1.1": "CN", "8.8.8.8": "US", "127.0.0.1": core.AtHome, "::1": core.AtHome}[v.Address]}, nil
	})
	e.Say("cron.last", []engine.JobRun{{ID: 1, At: now - 240, OK: true}})
	e.Say("site.run", map[string]any{"code": 0})
}

// Password is the one of everybody in the sample.
const Password = "Ornek-Parola-2026"

// Small is little enough for a reseller to give it to several customers.
var Small = core.Limits{Domains: 3, Disk: 2048, RAM: 512, CPU: 50, Procs: 40, IOPS: 300, IO: 5, Databases: 2, Mailboxes: 5, FTP: 2, Cron: 2, Backups: 3, Apps: true}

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
	ege, err := add(panel.Reseller, "Ege Ajans", "ege@ajans.example", "egeajans")
	if err != nil {
		return err
	}
	shop := panel.Plan{Name: "Dükkân", Role: panel.Customer, Limits: Small}
	if shop.ID, err = p.SavePlan(ctx, ege, shop); err != nil {
		return err
	}
	if _, err := p.AddPerson(ctx, ege, panel.NewPerson{Role: panel.Customer, Email: "selin@butik.example", Name: "Selin Butik", Account: "selin", Password: Password, Plan: shop.ID, Locale: "tr"}); err != nil {
		return err
	}
	for _, n := range []string{"panel.ajans.example", "giris.ajans.example"} {
		if _, _, err := p.AddAddress(ctx, u, ege.ID, n); err != nil {
			return err
		}
	}
	d, err := add(panel.Customer, "Defne Kahve", "defne@kahve.example", "defne")
	if err != nil {
		return err
	}
	kaan, err := add(panel.Customer, "Kaan Yazılım", "kaan@yazilim.example", "kaan")
	if err != nil {
		return err
	}
	if err := p.AdoptOrder(ctx, u, "whmcs-1042", kaan.ID); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE orders SET shop = 'WHMCS'`); err != nil {
		return err
	}
	var first int64
	for i, s := range []panel.NewSite{{User: d.ID, Domain: "kahve.example", WWW: true, Kind: core.KindPHP, Version: "8.3"}, {User: d.ID, Domain: "api.kahve.example", Kind: core.KindNode, Version: "24", Start: "node server.js"}, {Domain: "panel-blog.example", WWW: true, Kind: core.KindStatic}, {User: d.ID, Domain: "rapor.example", Kind: core.KindPython, Version: "3.13", Start: "gunicorn app:app"}, {Domain: "nabiz.example", Kind: core.KindContainer, Image: "louislam/uptime-kuma:2"}} {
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
	if _, err := p.EditSite(ctx, u, first, func(x *panel.Site) error { x.Pictures = true; return nil }); err != nil {
		return err
	}
	p.Wait(10 * time.Second)
	// The names of the sample do not exist, so no certificate can be fetched. All but one look as if it had worked.
	if _, err := p.DB.ExecContext(ctx, `UPDATE sites SET cert_until = ?, cert_error = '' WHERE domain <> 'rapor.example'`, time.Now().AddDate(0, 0, 71).Unix()); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE addresses SET cert_until = ?, cert_error = '' WHERE name = 'panel.ajans.example'`, time.Now().AddDate(0, 0, 71).Unix()); err != nil {
		return err
	}
	if _, err := p.AddDatabase(ctx, d, panel.NewDatabase{Name: "wp", Engine: "mariadb", Site: first}); err != nil {
		return err
	}
	for _, x := range [][2]string{{"stok", "postgresql"}, {"sepet", "mongodb"}} {
		if _, err := p.AddDatabase(ctx, d, panel.NewDatabase{Name: x[0], Engine: x[1]}); err != nil {
			return err
		}
	}
	if err := programs(ctx, p, d, first); err != nil {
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
	for _, m := range []panel.SaveMate{{Email: "elif@tasarim.example", Name: "Elif Tasarım", Role: panel.RoleSites, Only: true, Sites: []int64{first}}, {Email: "can@muhasebe.example", Name: "Can Muhasebe", Role: panel.RoleMail, Look: true}} {
		m.Password, m.Locale = Password, "tr"
		if _, err := p.SaveMate(ctx, d, m); err != nil {
			return err
		}
	}
	if _, err = p.MakeBackup(ctx, u, d.ID, 0); err != nil {
		return err
	}
	p.Wait(10 * time.Second)
	// Nothing ever arrives there: these names do not exist. That is why no chat is among them.
	if _, _, err := p.AddPlace(ctx, u, panel.NewPlace{Kind: "address", Name: "Nöbetçi", URL: "https://nobet.example/panel", Wants: []string{"site", "disk", "service"}, Others: true}); err != nil {
		return err
	}
	if _, _, err := p.AddPlace(ctx, d, panel.NewPlace{Kind: "address", Name: "Kahve", URL: "https://kahve.example/haber", Wants: []string{"site", "certificate"}}); err != nil {
		return err
	}
	p.Measure(ctx)
	return history(ctx, p, first)
}

// ailments lets the doctor find a few things. What was repaired is gone the next time.
func (e *Engine) ailments() {
	fix := func(en, tr string) *core.Text { t := core.T(en, tr); return &t }
	server := []core.Finding{
		{ID: "service:nginx", State: core.Fine, Title: core.Tf("%s runs", "%s çalışıyor", "Nginx")},
		{ID: "service:redis-server", State: core.Sick, Title: core.Tf("%s does not run", "%s çalışmıyor", "Redis"), Why: core.T("Sites that use it become slow or show errors.", "Onu kullanan siteler yavaşlar ya da hata verir."), Detail: "Bad file format reading the append only file: make a backup of your AOF file, then use ./redis-check-aof --fix", Fix: fix("Starts Redis.", "Redis servisini başlatır.")},
		{ID: "web", State: core.Fine, Title: core.T("The settings of the web server are in order", "Web sunucusunun ayarları düzgün")},
		{ID: "disk:/", State: core.Warn, Title: core.Tf("The disk is %d %% full: %s", "Disk %%%d dolu: %s", 92, "/"), Why: core.T("A full disk stops databases, mail and backups.", "Dolu disk veritabanlarını, e-postayı ve yedekleri durdurur."), Fix: fix("Deletes downloaded packages and old logs of the system, about 812 MB. Files, mail and backups of customers stay.", "İndirilmiş paketleri ve sistemin eski günlüklerini siler, yaklaşık 812 MB. Müşterilerin dosyaları, e-postaları ve yedekleri kalır.")},
		{ID: "updates", State: core.Warn, Alone: true, Title: core.Tf("%d security updates are waiting", "%d güvenlik güncellemesi bekliyor", 2), Why: core.T("They close holes that others know already.", "Başkalarının zaten bildiği açıkları kapatırlar."), Fix: fix("Installs only the security updates. Services restart for a moment.", "Yalnızca güvenlik güncellemelerini kurar. Servisler kısa süre yeniden başlar.")},
		{ID: core.Advice + "root", State: core.Warn, Alone: true, Title: core.T("root can sign in over SSH with a password", "root, SSH'ye parolayla girebiliyor"), Why: core.T("Programs all over the world try passwords for root all day. A key cannot be guessed.", "Dünyanın her yerindeki programlar gün boyu root için parola dener. Anahtar tahmin edilemez."), Fix: fix("Lets root in with a key only. root has one already; make sure that you hold it. Signed-in people stay.", "root yalnızca anahtarla girebilir. root'un anahtarı var; sizde olduğundan emin olun. Açık oturumlar sürer.")},
		{ID: core.Advice + "restart", State: core.Warn, Alone: true, Link: "/servers", Title: core.T("The server waits for a restart", "Sunucu yeniden başlatılmayı bekliyor"), Why: core.T("An update is installed, but the old version still runs until then. It takes a minute or two.", "Bir güncelleme kuruldu ama o zamana kadar eski sürüm çalışıyor. Bir iki dakika sürer."), Detail: "linux-image-arm64"},
		{ID: "firewall", State: core.Fine, Title: core.T("The firewall is loaded", "Güvenlik duvarı yüklü")},
	}
	var mu sync.Mutex
	cured := map[string]bool{}
	left := func(all []core.Finding, fine core.Finding) []core.Finding {
		mu.Lock()
		defer mu.Unlock()
		out := []core.Finding{}
		for _, f := range all {
			if !cured[f.ID] {
				out = append(out, f)
			}
		}
		if len(out) == 0 {
			out = append(out, fine)
		}
		return out
	}
	heal := func(all []core.Finding, ids []string) {
		mu.Lock()
		defer mu.Unlock()
		for _, f := range all {
			if f.Fix != nil && (len(ids) == 0 && !f.Alone || slices.Contains(ids, f.ID)) {
				cured[f.ID] = true
			}
		}
	}
	of := func(in json.RawMessage) (id int64, ids []string, all []core.Finding, fine core.Finding) {
		var v struct {
			ID  int64
			IDs []string
		}
		_ = json.Unmarshal(in, &v)
		n := "site:" + strconv.FormatInt(v.ID, 10)
		return v.ID, v.IDs, []core.Finding{{ID: n + ":owner", State: core.Sick, Site: v.ID, Title: core.T("Files belong to somebody else", "Dosyalar başkasına ait"), Why: core.T("The site cannot read or change them. This happens when somebody copies files as root.", "Site bunları okuyamaz ya da değiştiremez. Dosyalar root olarak kopyalanınca olur."), Detail: `14 · "wp-content/uploads/2026"`, Fix: fix("Gives these files back to the customer of the site and lets the site read them. The content stays the same.", "Bu dosyaları sitenin müşterisine geri verir ve sitenin onları okumasını sağlar. İçerikleri değişmez.")}},
			core.Finding{ID: n + ":page", State: core.Fine, Site: v.ID, Title: core.T("The site answers, and its files and rights are in order", "Site yanıt veriyor; dosyaları ve izinleri düzgün")}
	}
	none := core.Finding{ID: "ok", State: core.Fine, Title: core.T("Everything is in order.", "Her şey yolunda.")}
	e.On("doctor.look", func(json.RawMessage) (any, error) { return left(server, none), nil })
	e.On("doctor.fix", func(in json.RawMessage) (any, error) {
		_, ids, _, _ := of(in)
		heal(server, ids)
		return left(server, none), nil
	})
	e.On("site.doctor", func(in json.RawMessage) (any, error) {
		_, _, all, fine := of(in)
		return left(all, fine), nil
	})
	e.On("site.heal", func(in json.RawMessage) (any, error) {
		_, ids, all, fine := of(in)
		heal(all, ids)
		return left(all, fine), nil
	})
}

// history makes up what watching the sites for a month would have found.
func history(ctx context.Context, p *panel.Panel, first int64) error {
	now := time.Now().Unix()
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO watches (site) SELECT id FROM sites WHERE id NOT IN (SELECT site FROM watches)`); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE watches SET state = 'up', code = 200, ms = 240, outside = 'up', until = ?, trusted = 1, since = ?, seen = ?, due = ?`, now+71*86400, now-9*86400, now-140, now+760); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE watches SET state = 'down', why = 'code', code = 502, outside = 'down', misses = 3, since = ? WHERE site IN (SELECT id FROM sites WHERE domain = 'rapor.example')`, now-2400); err != nil {
		return err
	}
	for i := range int64(24 * 30) {
		good, ms := int64(3600), int64(210+90*math.Sin(float64(i)/3)+40*math.Sin(float64(i)*1.7))
		if i == 7 || i == 200 {
			good, ms = 1900, 2100
		}
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO looks (site, hour, secs, good, ms, n) VALUES (?, ?, 3600, ?, ?, 4)`, first, now/3600-i, good, ms*4); err != nil {
			return err
		}
	}
	for _, o := range [][2]int64{{now - 7*3600, 1700}, {now - 200*3600, 1700}} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO outages (site, began, ended, state, why, code) VALUES (?, ?, ?, 'down', 'code', 502)`, first, o[0], o[0]+o[1]); err != nil {
			return err
		}
	}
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

// before is an nginx that ran on the server before the panel came.
func before() *core.Old {
	texts := map[string]string{"/etc/nginx/nginx.conf": "http { include /etc/nginx/sites-enabled/*; }", "/etc/nginx/sites-enabled/cicek.conf": `server {
	listen 80;
	server_name cicek.example www.cicek.example;
	return 301 https://cicek.example$request_uri;
}
server {
	listen 443 ssl http2;
	server_name cicek.example www.cicek.example;
	root /var/www/cicek;
	index index.php index.html;
	ssl_certificate /etc/letsencrypt/live/cicek.example/fullchain.pem;
	ssl_certificate_key /etc/letsencrypt/live/cicek.example/privkey.pem;
	client_max_body_size 64m;
	add_header X-Frame-Options SAMEORIGIN;
	rewrite ^/urun/([0-9]+)$ /urun.php?id=$1 last;
	location = /eski-sayfa { return 301 /yeni-sayfa; }
	location / { try_files $uri $uri/ /index.php?$args; }
	location ~ \.php$ { include snippets/fastcgi-php.conf; fastcgi_pass unix:/run/php/php8.2-fpm.sock; }
	location ^~ /yonetim { allow 203.0.113.7; deny all; }
	sub_filter Çiçekci Çiçek;
}`, "/etc/nginx/sites-enabled/api.conf": `upstream api { server 127.0.0.1:3000 weight=3; server 10.0.0.4:3000; }
server {
	listen 80;
	server_name api.cicek.example;
	location / { proxy_pass http://api; proxy_set_header Host $host; }
}`}
	src := &core.Source{Read: func(n string) (string, bool) { t, ok := texts[n]; return t, ok }, List: func(n string) []string {
		if !strings.HasPrefix(n, "/etc/nginx/sites-enabled/") {
			return nil
		}
		return []string{"/etc/nginx/sites-enabled/api.conf", "/etc/nginx/sites-enabled/cicek.conf"}
	}, Has: func(n string) bool { return n == "/var/www/cicek" }, Port: func(int) string { return "node" }}
	return src.ReadOld("/etc/nginx/nginx.conf", "", "")
}
