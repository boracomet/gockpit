package panel_test

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func TestDataUsers(t *testing.T) {
	x := startTwo(t)
	ctx, p := t.Context(), x.Panel
	d, err := p.Person(ctx, x.boss, x.defne)
	if err != nil {
		t.Fatal(err)
	}
	all, err := p.Databases(ctx, &d, 0)
	if err != nil || len(all) < 2 {
		t.Fatal(all, err)
	}
	i := 0
	for all[i].Engine != "mariadb" {
		i++
	}
	db := all[i]
	a, err := p.AddDataUser(ctx, &d, db.ID, panel.NewDataUser{Name: "okur", Access: panel.AccessRead})
	if err != nil || a.Login != "defne_okur" || a.Name != db.Name || len(a.Password) < 12 || !strings.Contains(a.URL, "defne_okur:") {
		t.Fatalf("%+v %v", a, err)
	}
	calls := x.Engine.Calls("db.extra")
	if len(calls) != 1 || !strings.Contains(string(calls[0].In), `"Read":true`) || !strings.Contains(string(calls[0].In), `"user":"defne_okur"`) {
		t.Fatalf("the server heard %v", calls)
	}

	// A name leads to one user only, whichever way it is asked for.
	for _, in := range []panel.NewDataUser{{Name: "okur", Access: "all"}, {Name: "DEFNE_OKUR", Access: "all"}, {Name: strings.TrimPrefix(db.Login, "defne_"), Access: "all"}, {Name: "", Access: "all"}, {Name: "a'b", Access: "all"}, {Name: "x", Access: "root"}, {Name: "x", Access: "all", Password: "kurz"}} {
		if _, err := p.AddDataUser(ctx, &d, db.ID, in); core.AsError(err).Status != 422 {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := p.AddDatabase(ctx, &d, panel.NewDatabase{Name: "okur", Engine: "mariadb"}); core.AsError(err).Status != 422 {
		t.Errorf("a database took the name of a user: %v", err)
	}

	if err := p.SetDataUser(ctx, &d, db.ID, "okur", panel.AccessAll); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DatabasePassword(ctx, &d, db.ID, "okur", ""); err != nil {
		t.Fatal(err)
	}
	if c := x.Engine.Calls("db.password"); !strings.Contains(string(c[len(c)-1].In), `"user":"defne_okur"`) {
		t.Errorf("the password of another user changed: %s", c[len(c)-1].In)
	}
	if _, err := p.DatabasePassword(ctx, &d, db.ID, "niemand", ""); core.AsError(err).Status != 404 {
		t.Errorf("a password for nobody: %v", err)
	}

	// They travel with a backup, without their passwords in what the panel writes.
	v, s := x.backup()
	saved := x.Engine.Calls("vault.save")
	if raw := string(saved[len(saved)-1].In); !strings.Contains(raw, `"users":[{"name":"defne_okur","read":false}]`) || strings.Contains(raw, a.Password) {
		t.Errorf("the backup: %s", raw)
	}
	if err := p.RemoveDataUser(ctx, &d, db.ID, "okur"); err != nil {
		t.Fatal(err)
	}
	if now, _, _ := p.Database(ctx, &d, db.ID); len(now.Users) != 0 {
		t.Errorf("still there: %+v", now.Users)
	}
	if task := x.restore(x.boss, v, s, panel.Pick{Databases: []string{db.Name}}); task.State != "done" {
		t.Fatal(task.Log)
	}
	if now, _, _ := p.Database(ctx, &d, db.ID); len(now.Users) != 1 || now.Users[0].Name != "defne_okur" {
		t.Errorf("not back: %+v", now.Users)
	}
	// Somebody else has the name by now.
	if err := p.RemoveDataUser(ctx, &d, db.ID, "okur"); err != nil {
		t.Fatal(err)
	}
	other, err := p.AddDatabase(ctx, &d, panel.NewDatabase{Name: "okur", Engine: "mariadb"})
	if err != nil {
		t.Fatal(err)
	}
	if task := x.restore(x.boss, v, s, panel.Pick{Databases: []string{db.Name}}); task.State != "failed" || !strings.Contains(task.Log, "defne_okur") {
		t.Errorf("nobody hears about the user that stays away: %s", task.Log)
	}
	if now, _, _ := p.Database(ctx, &d, db.ID); len(now.Users) != 0 {
		t.Errorf("two with one name: %+v", now.Users)
	}
	// They go with their database.
	if _, err := p.AddDataUser(ctx, &d, other.ID, panel.NewDataUser{Name: "gast", Access: panel.AccessRead}); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveDatabase(ctx, &d, other.ID, other.Name); err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := p.DB.QueryRow(`SELECT count(*) FROM database_users`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d users are left: %v", n, err)
	}
}
