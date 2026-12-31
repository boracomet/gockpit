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

func start(t *testing.T) *two {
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

func (x *two) who(where string) panel.User {
	x.Helper()
	var id int64
	if err := x.Panel.DB.QueryRow(`SELECT id FROM users WHERE ` + where).Scan(&id); err != nil {
		x.Fatal(err)
	}
	u, err := x.Panel.Person(x.Context(), x.boss, id)
	if err != nil {
		x.Fatal(err)
	}
	return u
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

func TestMove(t *testing.T) {
	x := start(t)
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
	if c := x.other.Calls("mail.clear"); len(c) != 1 || !strings.Contains(string(c[0].In), "kahve.example") {
		t.Errorf("mail of an earlier owner on the new server: %v", c)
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
	// The customer may delete the old copy too, but nobody else, and learns nothing about the servers.
	defne, ege := x.who(`account = 'defne'`), x.who(`email = 'ege@ajans.example'`)
	if _, err := p.ClearMove(t.Context(), &ege, ege.ID, true); core.AsError(err).Code != "conflict" {
		t.Errorf("somebody who never moved: %v", err)
	}
	if _, err := p.ClearMove(t.Context(), &ege, x.defne, true); err == nil {
		t.Error("a reseller deleted the copy of somebody else")
	}
	if m, err := p.MoveOf(t.Context(), &defne, defne.ID); err != nil || m.State != "moved" || m.From+m.To != "" || m.Lead == nil || m.Lead.IPs[0] != "198.51.100.20" {
		t.Errorf("what the customer sees: %+v %v", m, err)
	}
	if task := x.end(p.ClearMove(t.Context(), &defne, defne.ID, true)); task.State != "done" {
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
	x := start(t)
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

// What somebody is uploading comes along: the last round waits for it. What starts later is refused instead of lost.
func TestMoveWaits(t *testing.T) {
	x := start(t)
	defne := x.who(`account = 'defne'`)
	r, w := io.Pipe()
	put := make(chan error)
	go func() { put <- x.Panel.FilePut(t.Context(), &defne, 0, "sites/film.mp4", r) }()
	if _, err := w.Write([]byte("a")); err != nil { // the upload runs
		t.Fatal(err)
	}
	rounds, late := 0, error(nil)
	x.Engine.On("vault.save", func(json.RawMessage) (any, error) {
		if rounds++; rounds == 2 {
			late = x.Panel.FilePut(t.Context(), &defne, 0, "sites/late.txt", strings.NewReader("b"))
		}
		return engine.Snap{ID: strings.Repeat("a", 64)}, nil
	})
	task, err := x.Panel.Move(t.Context(), x.boss, x.defne, x.id)
	if err != nil {
		t.Fatal(err)
	}
	for x.count(`SELECT count(*) FROM moves WHERE state = 'away'`) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if s := lastSites(x.Engine)["kahve.example"]; s.Suspended || rounds != 1 {
		t.Error("the sites were paused during an upload")
	}
	_ = w.Close()
	if err := <-put; err != nil {
		t.Error(err)
	}
	if end := x.end(task, nil); end.State != "done" || rounds < 2 {
		t.Fatalf("%d rounds: %s", rounds, end.Log)
	}
	if core.AsError(late).Code != "conflict" {
		t.Errorf("a file that would have been lost was taken: %v", late)
	}
}

// What happens to the account itself during the last round reaches the new server, and does not open the sites on the old one.
func TestMovePausedMeanwhile(t *testing.T) {
	x := start(t)
	rounds, task := 0, int64(0)
	x.Engine.On("vault.save", func(json.RawMessage) (any, error) {
		if rounds++; rounds == 2 {
			var err error
			if task, err = x.Panel.Suspend(t.Context(), x.boss, x.defne, true); err != nil {
				t.Error(err)
			}
			x.end(task, nil)
			if _, err := x.Panel.DB.Exec(`UPDATE users SET over = 1 WHERE id = ?`, x.defne); err != nil {
				t.Error(err)
			}
		}
		return engine.Snap{ID: strings.Repeat("a", 64)}, nil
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
	x := start(t)
	if _, err := x.Panel.DB.Exec(`INSERT INTO moves (user, source, target, at, state) VALUES (?, 1, ?, 0, 'away')`, x.defne, x.id); err != nil {
		t.Fatal(err)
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
	x := start(t)
	ege := x.who(`email = 'ege@ajans.example'`)
	if _, err := x.Panel.Move(t.Context(), &ege, x.defne, x.id); !errors.Is(err, core.ErrDenied) {
		t.Errorf("a reseller moved an account: %v", err)
	}
}
