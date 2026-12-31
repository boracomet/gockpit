package panel_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// The signposts of addresses stand on the first server in the account of the first administrator, but they are no sites of
// theirs: when that account moves, they stay and go on working.
func TestSignpostsStay(t *testing.T) {
	x := startTwo(t)
	p, ctx := x.Panel, t.Context()
	p.Pretend(t, func(string) bool { return true }, func(names []string) (string, string, error) {
		c, k := pair(t, names)
		return c, k, nil
	})
	var ege int64
	if err := p.DB.QueryRow(`SELECT id FROM users WHERE account = 'egeajans'`).Scan(&ege); err != nil {
		t.Fatal(err)
	}
	posts := func(e *stand.Engine) (n int) {
		for _, s := range lastSites(e) {
			if s.ID >= core.Signposts {
				n++
			}
		}
		return n
	}
	add := func(name string) panel.Address {
		t.Helper()
		a, _, err := p.AddAddress(ctx, x.boss, ege, name)
		if err != nil {
			t.Fatal(err)
		}
		p.Wait(10 * time.Second)
		return a
	}
	one := add("bir.ege.com.tr")
	if posts(x.Engine) != 1 {
		t.Fatal("there is no signpost")
	}
	if _, err := p.AddSite(ctx, x.boss, panel.NewSite{Domain: "bora.example", Kind: core.KindStatic}); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)

	if task := x.end(p.Move(ctx, x.boss, x.boss.ID, x.id)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if posts(x.other) != 0 {
		t.Error("the signpost was set up on the new server")
	}
	if _, there := lastSites(x.other)["bora.example"]; !there {
		t.Error("the site did not move")
	}
	for _, c := range append(x.Engine.Calls("vault.save"), x.other.Calls("vault.meta")...) {
		if strings.Contains(string(c.In), one.Name) || strings.Contains(string(c.In), jsonOf(core.Signposts+one.ID)) {
			t.Errorf("%s carries the signpost", c.Op)
		}
	}
	if s := lastSites(x.Engine)[one.Name]; s.Suspended || s.Kind != core.KindStatic {
		t.Errorf("the signpost changed with the move: %+v", s)
	}

	// The old copy goes, the signposts do not, and a new one still stands on the first server.
	if task := x.end(p.ClearMove(ctx, x.boss, x.boss.ID, true)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if all := x.Engine.Calls("account.remove"); len(all) != 1 || !strings.Contains(string(all[0].In), `"post":true`) {
		t.Errorf("the signposts went with the old copy: %v", all)
	}
	add("iki.ege.com.tr")
	if posts(x.Engine) != 2 || posts(x.other) != 0 {
		t.Errorf("%d signposts on the first server and %d on the other one", posts(x.Engine), posts(x.other))
	}
	all := x.Engine.Calls("account.apply")
	var a core.Account
	if err := json.Unmarshal(all[len(all)-1].In, &a); err != nil || a.Name != x.boss.Account || !a.Suspended || len(a.Keys) > 0 || a.Password != "" {
		t.Errorf("somebody can sign in to what is left of the account: %+v %v", a, err)
	}

	// When the administrator goes, so does the rest of the account on the first server.
	other, err := p.AddPerson(ctx, x.boss, panel.NewPerson{Role: panel.Admin, Email: "ikinci@panel.example", Name: "Ikinci", Password: "Uzun-Bir-Parola-77"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.Exec(`UPDATE users SET parent = ? WHERE parent = ?`, other.ID, x.boss.ID); err != nil {
		t.Fatal(err)
	}
	if task := x.end(p.RemovePerson(ctx, &other, x.boss.ID, x.boss.Account, false)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if n := x.Engine.Calls("account.remove"); len(n) != 2 || strings.Contains(string(n[1].In), "post") {
		t.Errorf("something of the account stays on the first server: %v", n)
	}
}

func jsonOf(n int64) string { b, _ := json.Marshal(n); return string(b) }
