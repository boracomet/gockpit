package panel

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

func TestWatchLoad(t *testing.T) {
	p, boss, _, c, _ := open(t)
	ctx := t.Context()
	said := func() string { // the marks of the letters since the last time
		all, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT mark FROM letters ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.DB.ExecContext(ctx, `DELETE FROM letters`); err != nil {
			t.Fatal(err)
		}
		for i := range all {
			all[i], _, _ = strings.Cut(all[i], ":")
		}
		return strings.Join(all, " ")
	}
	s, err := p.Server(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	line := func(n int, cpu float64, memory, disk int64) (out []engine.Sample) {
		for i := range n {
			out = append(out, engine.Sample{At: p.now() + int64(i)*10, CPU: cpu, Memory: memory, MemTotal: 100, Disk: disk, DiskAll: 100})
		}
		return out
	}
	for _, x := range []struct {
		name string
		l    Levels
		list []engine.Sample
		want string
	}{
		{"all is well", usualLevels, line(360, 20, 50, 50), ""},
		{"a full disk", usualLevels, line(360, 20, 50, 90), "full"},
		{"a nearly full disk with a level of one's own", Levels{Disk: 70}, line(360, 20, 50, 71), "full"},
		{"the last word", usualLevels, line(360, 20, 50, 98), "full97"},
		{"nobody wants to know about the disk", Levels{}, line(360, 100, 100, 99), ""},
		{"no memory left", usualLevels, line(360, 20, 96, 50), "memory"},
		{"only for five minutes", usualLevels, append(line(360, 20, 50, 50), line(30, 100, 99, 50)...), ""},
		{"it only runs for five minutes", usualLevels, line(30, 100, 99, 50), ""},
		{"much to do, but nobody asked", usualLevels, line(360, 100, 50, 50), ""},
		{"much to do", Levels{CPU: 80}, line(360, 81, 50, 50), "cpu"},
	} {
		if err := p.SetLevels(ctx, boss, 1, x.l); err != nil {
			t.Fatal(err)
		}
		for i := range x.list { // one after the other, whatever they were put together from
			x.list[i].At = p.now() + int64(i)*10
		}
		p.watchLoad(ctx, &s, x.list)
		if got := said(); got != x.want {
			t.Errorf("%s: %q, want %q", x.name, got, x.want)
		}
	}
	if err := p.SetLevels(ctx, c, 1, usualLevels); err == nil {
		t.Error("a customer changes when the server warns")
	}
	for _, l := range []Levels{{Disk: 100}, {Memory: 5}, {CPU: -1}} {
		if err := p.SetLevels(ctx, boss, 1, l); err == nil {
			t.Errorf("%+v is taken", l)
		}
	}
	if err := p.SetLevels(ctx, boss, 99, usualLevels); err == nil {
		t.Error("levels for a server that is not there")
	}
}

func TestAside(t *testing.T) {
	p, boss, _, c, _ := open(t)
	ctx := t.Context()
	if err := p.SetAside(ctx, boss, 1, "service:nginx", true); err == nil {
		t.Error("something broken is put aside")
	}
	if err := p.SetAside(ctx, c, 1, core.Advice+"root", true); err == nil {
		t.Error("a customer puts advice aside")
	}
	for range 2 {
		if err := p.SetAside(ctx, boss, 1, core.Advice+"root", true); err != nil {
			t.Fatal(err)
		}
	}
	if ids := p.aside(ctx, 1); len(ids) != 1 {
		t.Errorf("%v", ids)
	}
	if err := p.SetAside(ctx, boss, 1, core.Advice+"root", false); err != nil || len(p.aside(ctx, 1)) != 0 {
		t.Errorf("%v %v", err, p.aside(ctx, 1))
	}
	all := []core.Finding{{ID: "a", State: core.Fine}, {ID: core.Advice + "x", State: core.Warn}, {ID: "b", State: core.Warn}, {ID: core.Advice + "y", State: core.Warn, Aside: true}, {ID: "c", State: core.Sick}}
	got := ""
	for _, f := range worstFirst(all) {
		got += strings.TrimPrefix(f.ID, core.Advice)
	}
	if got != "cbxay" {
		t.Errorf("order: %s", got)
	}
}

// What only the panel knows: old versions of PHP, administrators without a second step, no name, no copy elsewhere.
func TestAdvice(t *testing.T) {
	p, boss, _, _, _ := open(t)
	ctx := t.Context()
	site := func(kind core.Kind, v string) Site {
		s := Site{}
		s.Kind, s.Domain, s.PHP.Version = kind, v+".example", v
		return s
	}
	ids := func(server int64) string {
		out := []string{}
		for _, r := range p.advice(ctx, server, []Site{site(core.KindPHP, "7.4"), site(core.KindPHP, "7.4"), site(core.KindPHP, "8.5"), site(core.KindStatic, "")}) {
			if !r.Alone || r.fix != nil || r.State != core.Warn || r.Link == "" {
				t.Errorf("%+v", r.Finding)
			}
			out = append(out, strings.TrimPrefix(r.ID, core.Advice))
		}
		return strings.Join(out, " ")
	}
	if got := ids(1); got != "php:7.4 second name far" {
		t.Errorf("%s", got)
	}
	if got := ids(2); got != "php:7.4" {
		t.Errorf("on another server: %s", got)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO passkeys (user, host, credential, key, handle, count, name, created) VALUES (?, 'panel.example.com', 'c', 'k', 'h', 0, 'Phone', 1)`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if got := ids(1); got != "php:7.4 name far" {
		t.Errorf("with a passkey: %s", got)
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM passkeys`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE users SET totp_on = 1 WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.SetSetting(ctx, "hostname:1", "panel.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := ids(1); got != "php:7.4 far" {
		t.Errorf("after both: %s", got)
	}
	// Somebody of the team of an administrator counts when they can change the servers or the customers.
	for _, c := range []struct {
		in     SaveMate
		counts bool
	}{{SaveMate{Role: RoleAll}, true}, {SaveMate{Role: RoleCustomers}, true}, {SaveMate{Role: RoleOwn, Parts: []string{PartServer}}, true},
		{SaveMate{Role: RoleOwn, Parts: []string{PartServer}, Look: true}, false}, {SaveMate{Role: RoleLook}, false}, {SaveMate{Role: RoleSites}, false}} {
		c.in.Email, c.in.Password = "ekip@panel.example", "Uzun-Bir-Parola-80"
		m, err := p.SaveMate(ctx, boss, c.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(1); strings.Contains(got, "second") != c.counts {
			t.Errorf("%+v: %s", c.in, got)
		}
		if c.counts {
			for _, x := range []string{`UPDATE users SET suspended = 1 WHERE id = ?`, `UPDATE users SET suspended = 0, totp_on = 1 WHERE id = ?`} {
				if _, err := p.DB.ExecContext(ctx, x, m.ID); err != nil {
					t.Fatal(err)
				}
				if got := ids(1); strings.Contains(got, "second") {
					t.Errorf("%+v after %s: %s", c.in, x, got)
				}
			}
		}
		if err := p.RemoveMate(ctx, boss, m.ID); err != nil {
			t.Fatal(err)
		}
	}
}
