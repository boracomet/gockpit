package web_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/web"
)

// Every part a package can leave out, one after the other: the addresses refuse it, no page leads there any more, and the
// tools for AI programs do not know it.
func TestPackagesWithoutAPart(t *testing.T) {
	x, boss, ctx := defnes(t), somebody(t, "bora@panel.example"), context.Background()
	plan, err := here.Panel.Plan(ctx, boss, somebody(t, "defne@kahve.example").Plan)
	if err != nil {
		t.Fatal(err)
	}
	h := hire(t, "defne@kahve.example", "change")
	all := h.tools()
	off := func(keys ...string) {
		t.Helper()
		p := plan
		p.Limits.Off = keys
		if _, err := here.Panel.SavePlan(ctx, boss, p); err != nil {
			t.Fatal(err)
		}
		here.Panel.Wait(10 * time.Second)
	}
	t.Cleanup(func() { off() })
	// Written down here once more, so a slip in the list of the panel shows up.
	gone := map[string]string{
		panel.PartFiles: ` /(files|scan)`, panel.PartTerminal: `( /sites/:id/(run|terminal)| /terminal)$`, panel.PartGit: ` /sites/:id/deploy$`, panel.PartBackups: ` (/sites/:id/backups|/backups)`,
		panel.PartCron: ` /cron`, panel.PartStats: ` /sites/:id/(logs|stats)$`, panel.PartDatabases: ` /databases`, panel.PartMail: ` /mail`, panel.PartDNS: ` /dns`,
		panel.PartCloud: `/cloudflare`, panel.PartFTP: ` /access/ftp`, panel.PartSSH: ` /access/(password|keys)`, panel.PartAI: ` /ai$`,
	}
	tool := map[string]string{panel.PartDatabases: "list_databases", panel.PartMail: "list_mail", panel.PartDNS: "list_domains", panel.PartCron: "list_jobs", panel.PartBackups: "list_backups", panel.PartFiles: "list_files", panel.PartTerminal: "run_command", panel.PartStats: "site_logs", panel.PartGit: "deploy_site", panel.PartCloud: "show_cloudflare"}
	routes, _ := here.Web.Routes()
	for _, f := range panel.Features {
		t.Run(f.Key, func(t *testing.T) {
			off(f.Key)
			p, want := enter(t, "defne@kahve.example"), regexp.MustCompile(gone[f.Key])
			for _, r := range slices.Sorted(maps.Keys(routes)) {
				method, route, _ := strings.Cut(r, " ")
				if slices.Contains(strangers, r) || strings.HasPrefix(route, "/customers") || strings.HasPrefix(route, "/plans") || strings.HasPrefix(route, "/orders") ||
					regexp.MustCompile(`^/(dns/(template|second)|backups/(gone|panel|all|standard)|import/give)`).MatchString(route) { // nothing for customers
					continue
				}
				if strings.HasSuffix(route, "/terminal/open") { // no page, only a browser with a page of the panel opens it
					if w, code := p.try(x.fill(route), nil); f.Key == panel.PartTerminal && (w != nil || code != 403) {
						t.Errorf("%s: %d", r, code)
					}
					continue
				}
				if !want.MatchString(r) || r == "POST /scan/nights" {
					if method == "GET" && !regexp.MustCompile(`^/(servers|vpn|software|security|settings|doctor|team/|signin)`).MatchString(route) {
						if code, body := p.visit(x.fill(route)); code == 403 {
							t.Errorf("%s is closed: %.300s", r, body)
						}
					}
					continue
				}
				var e struct {
					Error struct{ Code string }
				}
				if code := p.json(method, x.fill(route), `{"confirm":"x"}`, &e); code != 403 || e.Error.Code != "not_in_package" {
					t.Errorf("%s: %d %s", r, code, e.Error.Code)
				}
				if method == "GET" {
					if code, _ := p.get(x.fill(route)); code != 403 {
						t.Errorf("%s as a page: %d", r, code)
					}
				}
			}
			for _, skin := range []string{"", "cpanel", "plesk"} {
				p.post("/account/look", url.Values{"skin": {skin}, "locale": {"en"}})
				p.walk(func(at, body string) { // a link that leads to a closed page is an error there
					if at == "/" && skin == "cpanel" && (strings.Contains(body, "FTP Accounts") == (f.Key == panel.PartFTP) || strings.Contains(body, "SSH Access") == (f.Key == panel.PartSSH)) {
						t.Error("the menu is wrong about FTP or SSH")
					}
					if at == "/access" && (strings.Contains(body, `id="by-ftp"`) == (f.Key == panel.PartFTP) || strings.Contains(body, `id="by-ssh"`) == (f.Key == panel.PartSSH)) {
						t.Error("the page for programs is wrong about FTP or SSH")
					}
					if at == "/access" { // the command line and the terminal view go by this
						var v struct {
							Open struct{ SSH, FTP bool } `json:"open"`
						}
						if p.json("GET", at, "", &v); v.Open.SSH == (f.Key == panel.PartSSH) || v.Open.FTP == (f.Key == panel.PartFTP) {
							t.Errorf("without %s: %+v", f.Key, v.Open)
						}
					}
					for _, m := range regexp.MustCompile(`<form method="post" action="([^"?]*)`).FindAllStringSubmatch(body, -1) {
						if to := "POST " + regexp.MustCompile(`/\d+`).ReplaceAllString(m[1], "/:id"); want.MatchString(to) {
							t.Errorf("%s offers %s", at, to)
						}
					}
				})
			}
			if f.Key == panel.PartAI {
				for _, at := range []string{"POST /mcp", "POST /api/list_sites", "GET /api"} {
					method, path, _ := strings.Cut(at, " ")
					req, _ := http.NewRequest(method, site.URL+path, strings.NewReader("{}"))
					req.Header.Set("Authorization", "Bearer "+h.password)
					req.Header.Set("Content-Type", "application/json")
					res, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					res.Body.Close()
					if res.StatusCode != http.StatusForbidden {
						t.Errorf("an AI program still comes in at %s: %d", at, res.StatusCode)
					}
				}
				return
			}
			now := h.tools()
			if name := tool[f.Key]; name != "" && (slices.Contains(now, name) || !slices.Contains(all, name)) {
				t.Errorf("the tool %s: before %v, now %v", name, slices.Contains(all, name), slices.Contains(now, name))
			}
			if !slices.Contains(now, "list_sites") {
				t.Error("no tool for websites any more")
			}
		})
	}
	off()
	if now := h.tools(); len(now) != len(all) {
		t.Errorf("%d tools before, %d after", len(all), len(now))
	}
}

// How a package gets its list: from the form, from a program that says only what changes, and from an AI program.
func TestPartsOfAPackage(t *testing.T) {
	boss := enter(t, "bora@panel.example")
	list := func(p person, name string) (found panel.Plan) {
		t.Helper()
		var v struct{ Plans []panel.Plan }
		p.json("GET", "/plans", "", &v)
		for _, x := range v.Plans {
			if x.Name == name {
				return x
			}
		}
		t.Fatalf("no package %s", name)
		return
	}
	parts := []string{}
	for _, f := range panel.Features {
		if f.Key != panel.PartMail && f.Key != panel.PartDNS {
			parts = append(parts, f.Key)
		}
	}
	form := url.Values{"name": {"Kisa"}, "role": {"customer"}, "disk": {"5"}, "shell": {"on"}, "_parts": {"1"}, "parts": parts}
	if code, body := boss.post("/plans", form); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	pl := list(boss, "Kisa")
	if !slices.Equal(pl.Limits.Off, []string{"dns", "mail"}) || pl.Limits.Disk != 5120 {
		t.Errorf("%+v", pl.Limits)
	}
	if _, body := boss.get("/plans"); !strings.Contains(body, "E-posta, Alan adları") {
		t.Error("the page does not say what is missing")
	}
	at := fmt.Sprintf("/plans/%d", pl.ID)
	if code := boss.json("POST", at, `{"limits":{"disk":1024}}`, nil); code != 200 {
		t.Error(code)
	}
	if pl = list(boss, "Kisa"); pl.Limits.Disk != 1024 || !pl.Limits.Shell || len(pl.Limits.Off) != 2 || pl.Limits.Domains != -1 {
		t.Errorf("%+v", pl.Limits)
	}
	if code := boss.json("POST", at, `{"limits":{"off":["mail","server"]}}`, nil); code != 422 {
		t.Errorf("the server can be left out: %d", code)
	}
	h := hire(t, "bora@panel.example", "change")
	h.must("change_package", map[string]any{"package": "Kisa", "off": []string{"ftp"}, "domains": 4})
	if pl = list(boss, "Kisa"); !slices.Equal(pl.Limits.Off, []string{"ftp"}) || pl.Limits.Domains != 4 || pl.Limits.Disk != 1024 {
		t.Errorf("%+v", pl.Limits)
	}
	h.must("add_package", map[string]any{"name": "Arac", "role": "customer", "disk": 2048, "off": []string{"cron"}})
	if pl = list(boss, "Arac"); pl.Limits.Disk != 2048 || pl.Limits.Domains != -1 || !slices.Equal(pl.Limits.Off, []string{"cron"}) {
		t.Errorf("%+v", pl.Limits)
	}
	for _, n := range []string{"Kisa", "Arac"} {
		var d web.Done
		if code := boss.json("POST", fmt.Sprintf("/plans/%d/remove", list(boss, n).ID), `{}`, &d); code != 200 {
			t.Errorf("%s stays: %d", n, code)
		}
	}
}
