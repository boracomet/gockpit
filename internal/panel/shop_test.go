package panel_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

var keeper sync.Once

// shop makes a site of its own with WordPress on it.
func shop(t *testing.T, domain string) (*panel.User, panel.Installed) {
	t.Helper()
	keeper.Do(func() {
		root, err := here.Panel.Root(t.Context())
		do(t, err)
		id, err := here.Panel.SavePlan(t.Context(), root, panel.Plan{Role: panel.Customer, Name: "Dükkân", Limits: core.Limits{Domains: 20, Disk: -1, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1, Traffic: -1, Databases: 20, Mailboxes: 1, FTP: 1, Cron: 20, Backups: 1}})
		do(t, err)
		_, err = here.Panel.AddPerson(t.Context(), root, panel.NewPerson{Role: panel.Customer, Email: "dukkan@az.example", Name: "Dükkân", Account: "dukkan", Password: "Sincap-Ucak-Bulut-26", Plan: id, Locale: "tr"})
		do(t, err)
	})
	me := person(t, "dukkan")
	m, err := here.Panel.AddApp(t.Context(), me, panel.NewApp{App: "wordpress", Domain: domain, Title: "Dükkân", Admin: "defne", Email: "defne@kahve.example"})
	do(t, err)
	if log, err := wait(t, me, m.Task); err != nil {
		t.Fatal(log, err)
	}
	if s, err := here.Panel.Site(t.Context(), me, m.Site); err != nil || s.Web != "nginx" {
		t.Fatalf("WordPress runs on %q: %v", s.Web, err)
	}
	return me, only(t, me, m.Site, "")
}

func only(t *testing.T, u *panel.User, site int64, path string) panel.Installed {
	t.Helper()
	all, err := here.Panel.Apps(t.Context(), u, site)
	do(t, err)
	for _, a := range all {
		if a.Path == path {
			return a
		}
	}
	t.Fatalf("no program at %d%s", site, path)
	return panel.Installed{}
}

// change writes other settings of a site down, past all checks.
func change(t *testing.T, site int64, f func(*core.Site)) {
	t.Helper()
	var raw string
	do(t, here.Panel.DB.QueryRowContext(t.Context(), `SELECT spec FROM sites WHERE id = ?`, site).Scan(&raw))
	var s core.Site
	do(t, json.Unmarshal([]byte(raw), &s))
	f(&s)
	b, err := json.Marshal(s)
	do(t, err)
	_, err = here.Panel.DB.ExecContext(t.Context(), `UPDATE sites SET spec = ? WHERE id = ?`, string(b), site)
	do(t, err)
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func calls(op, part string) (n int) {
	for _, c := range here.Engine.Calls(op) {
		if strings.Contains(string(c.In), part) {
			n++
		}
	}
	return n
}

// An update that makes the page go away brings the copy back, and the program is in order again.
func TestAppUpdateGoesBack(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "geri.example")
	old, looks, codes := here.Engine.Answer("site.look"), 0, []int{200, 404, 200}
	defer here.Engine.On("site.look", old)
	here.Engine.On("site.look", func(in json.RawMessage) (any, error) {
		var v []core.Look
		_ = json.Unmarshal(in, &v)
		if len(v) != 1 || v[0].ID != a.Site {
			return old(in)
		}
		looks++
		return []core.Seen{{ID: a.Site, Code: codes[min(looks, len(codes))-1]}}, nil
	})
	// Some say "not found" while they start.
	before := calls("app.back", `"app":`+id(a.ID)+`,`)
	slow, err := p.UpdateApp(ctx, me, a.ID, "")
	do(t, err)
	if log, err := wait(t, me, slow); err != nil || calls("app.back", `"app":`+id(a.ID)+`,`) != before {
		t.Fatalf("it came back for nothing: %v\n%s", err, log)
	}
	looks, codes = 0, []int{200, 404} // it was there before, so this is not fine
	task, err := p.UpdateApp(ctx, me, a.ID, "")
	do(t, err)
	if log, err := wait(t, me, task); err == nil || !strings.Contains(log, "▲") || calls("app.back", `"app":`+id(a.ID)+`,`) != before+1 {
		t.Fatalf("it did not come back: %v\n%s", err, log)
	}
	if a = only(t, me, a.Site, ""); a.State != "ready" {
		t.Fatalf("the state is %q", a.State)
	}
}

// The panel ended in the middle of an update: the next one brings the copy back.
func TestAppMend(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "yarim.example")
	_, err := p.DB.ExecContext(ctx, `UPDATE apps SET state = 'back:20261231-140000' WHERE id = ?`, a.ID)
	do(t, err)
	p.Mend(ctx)
	p.Wait(5e9)
	if n := calls("app.back", `"app":`+id(a.ID)+`,`); n != 1 {
		t.Fatalf("%d copies came back", n)
	}
	if a = only(t, me, a.Site, ""); a.State != "ready" {
		t.Fatalf("the state is %q", a.State)
	}
	// One that was only half installed goes away.
	_, err = p.DB.ExecContext(ctx, `UPDATE apps SET state = 'new' WHERE id = ?`, a.ID)
	do(t, err)
	p.Mend(ctx)
	p.Wait(5e9)
	all, err := p.Apps(ctx, me, a.Site)
	do(t, err)
	if len(all) != 0 {
		t.Fatalf("still there: %v", all[0].State)
	}
}

// Nothing begins on a program while its account takes its last step to another server; what was cut through waits for that too.
func TestAppMoveBusy(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "yolda.example")
	_, err := p.DB.ExecContext(ctx, `INSERT INTO moves (user, source, target, at, state) VALUES (?, 1, 1, 0, 'away')`, me.ID)
	do(t, err)
	end := func() {
		_, err := p.DB.ExecContext(context.WithoutCancel(ctx), `DELETE FROM moves WHERE user = ?`, me.ID)
		do(t, err)
	}
	defer end()
	if _, err := p.UpdateApp(ctx, me, a.ID, ""); err == nil || core.AsError(err).Status != 409 {
		t.Fatalf("an update began: %v", err)
	}
	if err := p.ForgetCopy(ctx, me, a.ID, "20261230-041200"); err == nil || core.AsError(err).Status != 409 {
		t.Fatalf("a copy was thrown away: %v", err)
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE apps SET state = 'back:20261231-140000' WHERE id = ?`, a.ID)
	do(t, err)
	p.Mend(ctx)
	p.Wait(5e9)
	if n := calls("app.back", `"app":`+id(a.ID)+`,`); n != 0 {
		t.Fatal("a copy came back in the middle of the move")
	}
	end()
	p.Mend(ctx)
	p.Wait(5e9)
	if n := calls("app.back", `"app":`+id(a.ID)+`,`); n != 1 {
		t.Fatalf("%d copies came back after the move", n)
	}
}

// Work on a program takes minutes. A site that was paused meanwhile stays paused, and what its owner changed stays too.
func TestAppKeepsSite(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "ayar.example")
	ask := here.Engine.Answer("app.ask")
	defer here.Engine.On("app.ask", ask)
	here.Engine.On("app.ask", func(in json.RawMessage) (any, error) {
		if strings.Contains(string(in), `"id":`+id(a.Site)+`,`) {
			s, err := p.Site(ctx, me, a.Site)
			if err == nil && len(s.Rules.Moves) == 0 {
				s.Rules.Moves = []core.Move{{Match: "^/eski$", To: "/yeni", Code: 301, Note: "mine"}}
				raw, _ := json.Marshal(s.Site)
				_, err = p.DB.ExecContext(ctx, `UPDATE sites SET spec = ? WHERE id = ?`, string(raw), a.Site)
			}
			if err != nil {
				return nil, err
			}
		}
		return ask(in)
	})
	task, err := p.UpdateApp(ctx, me, a.ID, "")
	do(t, err)
	if log, err := wait(t, me, task); err != nil {
		t.Fatal(log, err)
	}
	s, err := p.Site(ctx, me, a.Site)
	do(t, err)
	for _, m := range s.Rules.Moves {
		if m.Note == "mine" {
			return
		}
	}
	t.Fatalf("the rule of the owner is gone: %+v", s.Rules.Moves)
}

// Two WordPress in one database: only one of them may be in the list, and it is the one everybody sees.
func TestAppFindShared(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "ortak.example")
	var db string
	do(t, p.DB.QueryRowContext(ctx, `SELECT d.name FROM databases d JOIN apps a ON a.db = d.id WHERE a.id = ?`, a.ID).Scan(&db))
	_, err := p.DB.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, a.ID)
	do(t, err)
	ask := here.Engine.Answer("app.ask")
	defer here.Engine.On("app.ask", ask)
	here.Engine.On("app.ask", func(in json.RawMessage) (any, error) {
		if strings.Contains(string(in), "wp-includes/version.php") && strings.Contains(string(in), `"id":`+id(a.Site)+`,`) {
			return "./eski\t6.9\t" + db + "\tdefne\n.\t7.1.4\t" + db + "\tdefne\n", nil
		}
		return ask(in)
	})
	found, err := p.FindApps(ctx, me, a.Site)
	do(t, err)
	if len(found) != 2 || found[0].App == 0 || found[0].Address != "ortak.example" || found[1].App != 0 || !strings.Contains(found[1].Why.EN, db) {
		t.Fatalf("%+v", found)
	}
}

// What moves the folder everybody sees must not be done to a site with other programs in it.
func TestAppNeighbours(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "komsu.example")
	m, err := p.AddApp(ctx, me, panel.NewApp{App: "phpbb", Site: a.Site, Path: "/forum", Title: "Forum", Admin: "defne", Email: "defne@kahve.example"})
	do(t, err)
	if log, err := wait(t, me, m.Task); err != nil {
		t.Fatal(log, err)
	}
	task, err := p.RemoveApp(ctx, me, a.ID, "komsu.example")
	do(t, err)
	if log, err := wait(t, me, task); err != nil {
		t.Fatal(log, err)
	}
	m, err = p.AddApp(ctx, me, panel.NewApp{App: "glpi", Site: a.Site, Title: "Dergi", Admin: "defne", Email: "defne@kahve.example"})
	if err == nil {
		_, err = wait(t, me, m.Task)
	}
	if err == nil || !strings.Contains(err.Error(), "/forum") {
		t.Fatalf("it went on: %v", err)
	}
}

// While somebody works on a program, a copy of it is refused before a site is made for it.
func TestAppCopyBusy(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "mesgul.example")
	free, err := p.Hold(a.Site)
	do(t, err)
	defer free()
	if _, _, err := p.CopyApp(ctx, me, a.ID, panel.CopyTo{Domain: "hayalet.example"}); err == nil {
		t.Fatal("it was not refused")
	}
	all, err := p.Sites(ctx, me, 0)
	do(t, err)
	for _, s := range all {
		if s.Domain == "hayalet.example" {
			t.Fatal("an empty site stayed behind")
		}
	}
	if err := p.ForgetCopy(ctx, me, a.ID, "20261230-041200"); err == nil {
		t.Fatal("a copy was thrown away in the middle of the work")
	}
	root, err := p.Root(ctx)
	do(t, err)
	if err := p.UpdateSelf(ctx, root, 1); err == nil || core.AsError(err).Status != 409 {
		t.Fatalf("the panel would have updated itself: %v", err)
	}
	if err := p.RemoveSite(ctx, me, a.Site, "mesgul.example", true, false); err == nil || core.AsError(err).Status != 409 {
		t.Fatalf("the site went away: %v", err)
	}
}

// A new version may need a newer PHP than the site has: that is what the customer reads then.
func TestAppUpdateSaysWhy(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "neden.example")
	change(t, a.Site, func(s *core.Site) { s.PHP.Version = "7.3" })
	_, err := p.DB.ExecContext(ctx, `INSERT INTO releases (app, data, at) SELECT 'wordpress/7.3', data, at FROM releases WHERE app = 'wordpress/8.3' ON CONFLICT (app) DO UPDATE SET data = excluded.data, at = excluded.at`)
	do(t, err)
	old := here.Engine.Answer("app.ask")
	defer here.Engine.On("app.ask", old)
	here.Engine.On("app.ask", func(in json.RawMessage) (any, error) {
		var v struct{ Script string }
		if _ = json.Unmarshal(in, &v); strings.HasSuffix(strings.TrimSpace(v.Script), "\nupdate") {
			return nil, errors.New("composer")
		}
		return old(in)
	})
	task, err := p.UpdateApp(ctx, me, a.ID, "")
	do(t, err)
	if log, err := wait(t, me, task); err == nil || !strings.Contains(err.Error()+log, "7.4+") {
		t.Fatalf("it does not say why: %v\n%s", err, log)
	}
}

// nginx does not know addresses like /ajax.php/config, so some programs bring Apache along. What keeps a site fast stays.
func TestAppApache(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	me, a := shop(t, "destek.example")
	add := func() error {
		m, err := p.AddApp(ctx, me, panel.NewApp{App: "osticket", Site: a.Site, Path: "/destek", Title: "Destek", Admin: "defne", Email: "defne@kahve.example"})
		if err == nil {
			_, err = wait(t, me, m.Task)
		}
		return err
	}
	set := func(cache bool) { change(t, a.Site, func(s *core.Site) { s.PHP.Version, s.Cache = "8.4", cache }) }
	web := func() string {
		s, err := p.Site(ctx, me, a.Site)
		do(t, err)
		return s.Web
	}
	set(true)
	if err := add(); err == nil || !strings.Contains(err.Error(), "Apache") || web() != "nginx" {
		t.Fatalf("it went on: %v, %s", err, web())
	}
	set(false)
	if err := add(); err != nil || web() != "apache" {
		t.Fatalf("%v, it runs on %s", err, web())
	}
}
