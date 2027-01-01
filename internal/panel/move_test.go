package panel_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/stand/live"
	"github.com/boracomet/gockpit/internal/wire"
)

// two is a panel with the sample data and a second server.
type two struct {
	*testing.T
	*live.Live
	other *stand.Engine
	id    int64
	boss  *panel.User
	defne int64
}

func startTwo(t *testing.T) *two {
	t.Helper()
	l, err := live.Start(context.Background(), 8443)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Stop)
	dir, err := os.MkdirTemp("", "gp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	first := engine.Socket
	e, stop, err := stand.Start(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	x := &two{T: t, Live: l, other: e}
	if x.id, err = l.Panel.PutServer("iki", wire.Local(engine.Socket)); err != nil {
		t.Fatal(err)
	}
	engine.Socket = first
	e.Say("sys.info", engine.Info{Hostname: "iki.lab", IPs: []string{"198.51.100.20"}, Ready: true})
	files := []engine.VaultFile{{Name: "config", Size: 1, Sum: "a"}, {Name: "snapshots/" + strings.Repeat("a", 64), Size: 1}, {Name: "data/aa/" + strings.Repeat("a", 64), Size: 1}}
	l.Engine.Say("move.look", engine.MoveLook{Now: 100, Free: 1 << 40, Files: files})
	e.Say("move.look", engine.MoveLook{Now: 90, Free: 1 << 40})
	root, err := l.Panel.Root(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	x.boss = root
	if err := l.Panel.DB.QueryRow(`SELECT id FROM users WHERE account = 'defne'`).Scan(&x.defne); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *two) end(task int64, err error) panel.Task {
	x.Helper()
	if err != nil {
		x.Fatal(err)
	}
	for range 500 {
		t, err := x.Panel.Task(x.Context(), x.boss, task)
		if err != nil {
			x.Fatal(err)
		}
		if t.State != "running" {
			return t
		}
		time.Sleep(20 * time.Millisecond)
	}
	x.Fatal("the task does not end")
	return panel.Task{}
}

func (x *two) count(q string, args ...any) (n int) {
	x.Helper()
	if err := x.Panel.DB.QueryRow(q, args...).Scan(&n); err != nil {
		x.Fatal(err)
	}
	return n
}

// lastSites are the sites as a server knows them.
func lastSites(e *stand.Engine) map[string]core.Site {
	out := map[string]core.Site{}
	for _, c := range e.Calls("site.apply") {
		var s core.Site
		_ = json.Unmarshal(c.In, &s)
		out[s.Domain] = s
	}
	return out
}

func TestMoveAccount(t *testing.T) {
	x := startTwo(t)
	p := x.Panel
	if task := x.end(p.Move(t.Context(), x.boss, x.defne, x.id)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	for _, table := range []string{"sites", "databases", "mail_domains", "zones", "vaults"} {
		if n := x.count(`SELECT count(*) FROM `+table+` WHERE user = ? AND server <> ?`, x.defne, x.id); n > 0 {
			t.Errorf("%d rows of %s stayed on the old server", n, table)
		}
	}
	if n := x.count(`SELECT count(*) FROM users WHERE id = ? AND server = ?`, x.defne, x.id); n != 1 {
		t.Error("the account did not move")
	}
	here, there := lastSites(x.Engine)["kahve.example"], lastSites(x.other)["kahve.example"]
	if here.Kind != core.KindProxy || here.Proxy != "https://198.51.100.20" || here.Suspended {
		t.Errorf("the old server does not pass visitors on: %+v", here)
	}
	if there.Kind != core.KindPHP || there.Suspended || len(there.Behind) == 0 {
		t.Errorf("the site does not run on the new server: %+v", there)
	}
	// Both answer for DNS, with the new address.
	for _, e := range []*stand.Engine{x.Engine, x.other} {
		all := e.Calls("dns.apply")
		if len(all) == 0 || !strings.Contains(string(all[len(all)-1].In), "198.51.100.20") {
			t.Error("a server has old DNS records")
		}
		all = e.Calls("mail.apply")
		if len(all) == 0 || !strings.Contains(string(all[len(all)-1].In), "kahve.example") {
			t.Error("a server does not take mail")
		}
	}
	if all := x.other.Calls("mail.clear"); len(all) != 1 || !strings.Contains(string(all[0].In), "kahve.example") {
		t.Errorf("mail of an earlier owner stays on the new server, or new mail goes: %v", all)
	}
	all := x.Engine.Calls("cron.apply")
	if len(all) == 0 || !strings.Contains(string(all[len(all)-1].In), `"jobs":[]`) {
		t.Error("the old server still runs the scheduled jobs")
	}

	// It cannot move again while the old copy is there, and the server cannot leave.
	if _, err := p.Move(t.Context(), x.boss, x.defne, 1); err == nil {
		t.Error("it moved twice")
	}
	if _, err := p.ClearMove(t.Context(), x.boss, 1, true); err == nil {
		t.Error("the copy of an account that never moved was deleted")
	}
	before := len(x.other.Calls("account.remove"))
	if task := x.end(p.ClearMove(t.Context(), x.boss, x.defne, true)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if n := x.Engine.Calls("account.remove"); len(n) != 1 || !strings.Contains(string(n[0].In), "defne") {
		t.Errorf("the old copy is still there: %v", n)
	}
	if len(x.other.Calls("account.remove")) != before || x.count(`SELECT count(*) FROM moves`) != 0 {
		t.Error("the wrong copy went, or the move is not forgotten")
	}
	if s := lastSites(x.other)["kahve.example"]; len(s.Behind) > 0 {
		t.Error("the new server still believes the old one")
	}
}

// When the new server fails, everything goes on where it was, and nothing stays on the new one.
func TestMoveFails(t *testing.T) {
	x := startTwo(t)
	tries := 0
	x.other.On("vault.database", func(json.RawMessage) (any, error) {
		if tries++; tries > 2 { // the first round works, the last one does not
			return nil, errors.New("no")
		}
		return nil, nil
	})
	if task := x.end(x.Panel.Move(t.Context(), x.boss, x.defne, x.id)); task.State != "failed" {
		t.Fatal(task.Log)
	}
	if tries < 3 {
		t.Fatalf("it failed too early: %d", tries)
	}
	if n := x.count(`SELECT count(*) FROM users WHERE id = ? AND server = 1`, x.defne); n != 1 || x.count(`SELECT count(*) FROM moves`) != 0 {
		t.Error("the account is not where it was")
	}
	if s := lastSites(x.Engine)["kahve.example"]; s.Suspended || s.Kind != core.KindPHP {
		t.Errorf("the site did not come back: %+v", s)
	}
	if len(x.other.Calls("account.remove")) != 1 || len(x.Engine.Calls("account.remove")) != 0 {
		t.Error("the unfinished copy is still there")
	}
}

// A move waits for an upload that runs, ends open terminals, and lets nobody write while the last round runs.
func TestMoveWaits(t *testing.T) {
	x := startTwo(t)
	ctx, p := t.Context(), x.Panel
	defne, err := p.Person(ctx, x.boss, x.defne)
	if err != nil {
		t.Fatal(err)
	}
	var site, db int64
	var hook string
	if err := p.DB.QueryRow(`SELECT id, hook FROM sites WHERE domain = 'kahve.example'`).Scan(&site, &hook); err != nil {
		t.Fatal(err)
	}
	if err := p.DB.QueryRow(`SELECT id FROM databases WHERE user = ? LIMIT 1`, x.defne).Scan(&db); err != nil {
		t.Fatal(err)
	}
	put := func(name string, r io.Reader) error {
		return p.FilePut(ctx, &defne, 0, files.In{Path: "sites/kahve.example/public/" + name}, false, r, nil)
	}
	at, sits := panel.ShellPlace{Site: site}, *x.boss
	sits.IP = "terminal" // at the command line of the server
	term, err := p.OpenTerm(ctx, &sits, at, "", engine.Window{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- put("film.mp4", r) }()
	if _, err := w.Write([]byte("a")); err != nil { // the upload runs
		t.Fatal(err)
	}

	late := map[string]func() error{
		"upload": func() error { return put("late.txt", strings.NewReader("b")) },
		"folder": func() error {
			return p.FileCall(ctx, &defne, 0, "files.folder", files.In{Path: "sites/kahve.example/public/late"}, nil)
		},
		"import":   func() error { return p.ImportDatabase(ctx, &defne, db, strings.NewReader("select 1;")) },
		"query":    func() error { _, err := p.Query(ctx, &defne, db, "select 1"); return err },
		"database": func() error { _, err := p.AddDatabase(ctx, &defne, panel.NewDatabase{Name: "late"}); return err },
		"password": func() error { _, err := p.DatabasePassword(ctx, &defne, db, "", ""); return err },
		"visit":    func() error { _, err := p.OpenVisit(ctx, &defne, db); return err },
		"site": func() error {
			_, err := p.AddSite(ctx, x.boss, panel.NewSite{Domain: "late.example", Kind: core.KindStatic, User: x.defne})
			return err
		},
		"setting": func() error {
			_, err := p.EditSite(ctx, &defne, site, func(s *panel.Site) error { s.PHP.Memory = 300; return nil })
			return err
		},
		"command":  func() error { _, err := p.RunCommand(ctx, &defne, site, "ls"); return err },
		"deploy":   func() error { _, err := p.Deploy(ctx, &defne, site); return err },
		"terminal": func() error { _, err := p.OpenTerm(ctx, &sits, at, "", engine.Window{Cols: 80, Rows: 24}); return err },
		"scan":     func() error { _, err := p.RunScan(ctx, &defne, 0); return err },
		"removal":  func() error { return p.RemoveSite(ctx, &defne, site, "kahve.example", true, true) },
	}
	rounds, push := 0, int64(0)
	answers, bad := map[string]error{}, error(nil)
	x.Engine.On("vault.save", func(json.RawMessage) (any, error) {
		if rounds++; rounds == 2 {
			for name, f := range late {
				answers[name] = f()
			}
			push, bad = p.Hooked(ctx, hook, "192.0.2.9")
		}
		return engine.Snap{ID: strings.Repeat("a", 64)}, nil
	})
	task, err := p.Move(ctx, x.boss, x.defne, x.id)
	if err != nil {
		t.Fatal(err)
	}
	for x.count(`SELECT count(*) FROM moves WHERE state = 'away'`) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-term.Over():
		if why := term.Why().EN; !strings.Contains(why, "moving") {
			t.Errorf("the terminal says %q", why)
		}
	case <-time.After(5 * time.Second):
		t.Error("a terminal stays open while the account moves")
	}
	time.Sleep(500 * time.Millisecond)
	if s := lastSites(x.Engine)["kahve.example"]; s.Suspended || rounds != 1 {
		t.Error("the sites were paused during an upload")
	}
	_ = w.Close()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if end := x.end(task, nil); end.State != "done" || rounds != 2 {
		t.Fatalf("%d rounds: %s", rounds, end.Log)
	}
	for name, err := range answers {
		if err == nil || !strings.Contains(core.AsError(err).Msg.EN, "moving to another server") {
			t.Errorf("%s: what would have been lost was taken: %v", name, err)
		}
	}
	// A push from git comes once. It is done as soon as the account is there.
	if end := x.end(push, bad); end.State != "done" || len(x.Engine.Calls("site.deploy")) != 0 || len(x.other.Calls("site.deploy")) != 1 {
		t.Errorf("the push was lost: %s", end.Log)
	}
	if err := late["query"](); err != nil {
		t.Errorf("the account cannot be used after the move: %v", err)
	}
	if err := late["setting"](); err != nil {
		t.Errorf("a site cannot be changed after the move: %v", err)
	}
}

// What happens to the account itself during the last round reaches the new server, and does not open the sites on the old one.
func TestMovePausedMeanwhile(t *testing.T) {
	x := startTwo(t)
	rounds := 0
	x.Engine.On("vault.save", func(json.RawMessage) (any, error) {
		if rounds++; rounds == 2 {
			x.end(x.Panel.Suspend(t.Context(), x.boss, x.defne, true))
		}
		return engine.Snap{ID: strings.Repeat("a", 64)}, nil
	})
	x.other.On("site.apply", func(in json.RawMessage) (any, error) { // the very last moment
		if rounds == 2 {
			if _, err := x.Panel.DB.Exec(`UPDATE users SET over = 1 WHERE id = ?`, x.defne); err != nil {
				t.Error(err)
			}
		}
		return nil, nil
	})
	if end := x.end(x.Panel.Move(t.Context(), x.boss, x.defne, x.id)); end.State != "done" || rounds != 2 {
		t.Fatalf("%d rounds: %s", rounds, end.Log)
	}
	if s := lastSites(x.other)["kahve.example"]; !s.Suspended || s.Over {
		t.Errorf("open on the new server: %+v", s)
	}
	if s := lastSites(x.Engine)["kahve.example"]; !s.Sign {
		t.Errorf("no sign on the old server: %+v", s)
	}
	// Later only the traffic is left: the sites wait for the next month.
	x.end(x.Panel.Suspend(t.Context(), x.boss, x.defne, false))
	if s := lastSites(x.other)["kahve.example"]; !s.Suspended || !s.Over || len(s.Behind) == 0 {
		t.Errorf("after the pause: %+v", s)
	}
}

// A panel that stopped in the middle of a move puts things right when it runs again.
func TestMoveBreaksOff(t *testing.T) {
	x := startTwo(t)
	if _, err := x.Panel.DB.Exec(`INSERT INTO watches (site, every) SELECT id, 5 FROM sites WHERE user = ?1 ON CONFLICT (site) DO UPDATE SET every = 5, due = 0`, x.defne); err != nil {
		t.Fatal(err)
	}
	due := x.Panel.Due(t.Context())
	if _, err := x.Panel.DB.Exec(`INSERT INTO moves (user, source, target, at, state) VALUES (?, 1, ?, 0, 'away')`, x.defne, x.id); err != nil {
		t.Fatal(err)
	}
	if now := x.Panel.Due(t.Context()); due == 0 || now >= due {
		t.Errorf("%d sites are watched, %d while the account moves: somebody would hear that they are down", due, now)
	}
	if err := x.Panel.Away(t.Context(), x.defne); err == nil {
		t.Error("changes are allowed while the account is away")
	}
	x.Panel.FollowMoves()
	if s := lastSites(x.Engine)["kahve.example"]; s.Suspended || s.Domain == "" {
		t.Errorf("the site did not come back: %+v", s)
	}
	if x.count(`SELECT count(*) FROM moves`) != 0 || len(x.other.Calls("account.remove")) != 1 {
		t.Error("the unfinished copy is still there")
	}
}

func TestMoveIsForAdministrators(t *testing.T) {
	x := startTwo(t)
	var id int64
	if err := x.Panel.DB.QueryRow(`SELECT id FROM users WHERE email = 'ege@ajans.example'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	ege, err := x.Panel.Person(t.Context(), x.boss, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.Panel.Move(t.Context(), &ege, x.defne, x.id); !errors.Is(err, core.ErrDenied) {
		t.Errorf("a reseller moved an account: %v", err)
	}
}

// Names and the tunnel at Cloudflare go along, and only visitors who come through it are let in on both servers.
func TestMoveTakesCloudflare(t *testing.T) {
	x := startTwo(t)
	p := x.Panel
	add := func(domain string, only, tunnel bool) {
		t.Helper()
		m, err := p.AddSite(t.Context(), x.boss, panel.NewSite{Domain: domain, Kind: core.KindStatic, User: x.defne})
		if task := x.end(m.Task, err); task.State != "done" {
			t.Fatal(task.Log)
		}
		task, err := p.SetSiteCloud(t.Context(), x.boss, m.ID, func(c *panel.CloudSwitches) error { c.Only, c.Tunnel = only, tunnel; return nil })
		if err != nil {
			t.Fatal(err)
		}
		if task != 0 {
			if done := x.end(task, nil); done.State != "done" {
				t.Fatal(done.Log)
			}
		}
	}
	if err := stand.Limit(t.Context(), p.DB, x.defne, "domains", 20); err != nil {
		t.Fatal(err)
	}
	add("acik.kahve.example", true, false)
	add("tunel.kahve.example", false, true)
	x.Cloud.Record("kahve.example", "A", "elle.kahve.example", "192.0.2.77", false)
	add("elle.kahve.example", false, false)
	was := x.Cloud.Find("tunel.kahve.example")
	if len(was) != 1 || !strings.HasPrefix(was[0], "CNAME ") {
		t.Fatalf("there is no tunnel: %q", was)
	}

	task := x.end(p.Move(t.Context(), x.boss, x.defne, x.id))
	if task.State != "done" || strings.Contains(task.Log, "! Cloudflare") {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if got := x.Cloud.Find("acik.kahve.example"); len(got) != 1 || got[0] != "A 198.51.100.20 orange" {
		t.Errorf("the name leads to %q", got)
	}
	if got := x.Cloud.Find("elle.kahve.example"); len(got) != 1 || got[0] != "A 192.0.2.77 grey" {
		t.Errorf("a record somebody made by hand was changed: %q", got)
	}
	now := x.Cloud.Find("tunel.kahve.example")
	if len(now) != 1 || now[0] == was[0] || !strings.HasPrefix(now[0], "CNAME ") {
		t.Errorf("the tunnel led to %q and leads to %q", was, now)
	}
	x.Cloud.Look(func() {
		if len(x.Cloud.Tunnels) != 1 {
			t.Errorf("%d tunnels are left", len(x.Cloud.Tunnels))
		}
	})
	if n := x.count(`SELECT count(*) FROM tunnels WHERE user = ? AND server = ?`, x.defne, x.id); n != 1 {
		t.Error("the panel does not know the new tunnel")
	}
	if puts := x.Engine.Calls("tunnel.put"); len(puts) == 0 || !strings.Contains(string(puts[len(puts)-1].In), `"token":""`) {
		t.Error("the tunnel of the old server still runs")
	}
	for name, e := range map[string]*stand.Engine{"old": x.Engine, "new": x.other} {
		if s := lastSites(e)["acik.kahve.example"]; !s.OnlyCloud {
			t.Errorf("the %s server lets everybody in", name)
		}
	}

	// A name behind Cloudflare that leads to the old server is seen there, not from outside.
	x.Engine.Say("sys.info", engine.Info{Hostname: "panel.lab", IPs: []string{"192.0.2.77"}, Ready: true})
	if _, err := p.ClearMove(t.Context(), x.boss, x.defne, false); err == nil || !strings.Contains(core.AsError(err).Msg.EN, "elle.kahve.example") || strings.Contains(core.AsError(err).Msg.EN, "acik") {
		t.Errorf("the old copy could go: %v", err)
	}
}
