package panel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/stand/pgtest"
)

func start(t *testing.T, dir string) *Panel {
	t.Helper()
	p, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMove(t *testing.T) {
	at, drop, err := pgtest.New()
	if err != nil {
		t.Fatal(err)
	}
	if at == "" {
		t.Skip("GOCKPIT_TEST_DATABASE names no PostgreSQL server")
	}
	defer drop()
	ctx, dir := t.Context(), t.TempDir()
	clock := time.Now() // stands still: several moves may come within a second
	move := func(to string, replace bool) (string, error) {
		return Move(context.WithoutCancel(ctx), dir, to, replace, clock)
	}
	is := func(want string, words string) {
		t.Helper()
		p := start(t, dir)
		defer p.DB.Close()
		if !strings.HasPrefix(p.Kept(), want) || strings.Contains(p.Kept(), "postgres:postgres") {
			t.Errorf("the panel keeps its data in %s, want %s", p.Kept(), want)
		}
		if u, err := p.Root(ctx); err != nil || u.Email != "a@example.com" {
			t.Errorf("the administrator is gone: %v %v", u, err)
		}
		if got := p.Setting(ctx, "words"); got != words {
			t.Errorf("a setting says %q, want %q", got, words)
		}
	}
	say := func(words string) {
		t.Helper()
		p := start(t, dir)
		defer p.DB.Close()
		if err := p.SetSetting(ctx, "words", words); err != nil {
			t.Fatal(err)
		}
	}
	p := start(t, dir)
	if _, err := p.AddPerson(ctx, nil, NewPerson{Email: "a@example.com", Role: Admin, Name: "A", Account: "aaa", Password: "a long password 1"}); err != nil {
		t.Fatal(err)
	}
	_ = p.DB.Close()
	say("one")

	if _, err := move("", false); err == nil {
		t.Error("moved to where it was")
	}
	copied, err := move(at, false)
	if err != nil {
		t.Fatal(err)
	}
	is("PostgreSQL", "one")
	if err := UndoMove(dir); err != nil {
		t.Fatal(err)
	}
	is("SQLite", "one")
	say("two")
	if _, err := move(at, false); err == nil {
		t.Error("a panel was written over")
	}
	is("SQLite", "two")
	if _, err = move(at, true); err != nil {
		t.Fatal(err)
	}
	if err := FinishMove(dir); err != nil {
		t.Fatal(err)
	}
	is("PostgreSQL", "two")
	if old, _ := filepath.Glob(filepath.Join(dir, "replaced-*.db")); len(old) != 1 {
		t.Errorf("what was replaced has no copy: %v", old)
	}
	for _, f := range []string{fileDB, fileUndo} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s is still there", f)
		}
	}
	for _, f := range []string{copied, filepath.Join(dir, filePlace)} {
		if i, err := os.Stat(f); err != nil || i.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, i, err)
		}
	}
	say("three")

	// A new version that does not start changes nothing.
	if err := KeepAside(ctx, dir); err != nil {
		t.Fatal(err)
	}
	say("changed by the new version")
	if err := BringBack(ctx, dir); err != nil {
		t.Fatal(err)
	}
	is("PostgreSQL", "three")

	// Back again, first with a change of mind.
	if _, err := move("", false); err != nil {
		t.Fatal(err)
	}
	is("SQLite", "three")
	if err := UndoMove(dir); err != nil {
		t.Fatal(err)
	}
	is("PostgreSQL", "three")
	if _, err := move("", false); err != nil {
		t.Fatal(err)
	}
	if err := FinishMove(dir); err != nil {
		t.Fatal(err)
	}
	is("SQLite", "three")

	// Another key opens nothing of it.
	other := t.TempDir()
	if err := setPlace(other, filePlace, at); err != nil {
		t.Fatal(err)
	}
	if p, err := Open(ctx, other); err == nil {
		_ = p.DB.Close()
		t.Error("a panel with another key took the database")
	}
	if err := ChoosePlace(ctx, t.TempDir(), at); err == nil {
		t.Error("a new panel took the database of another one")
	}
	if err := ChoosePlace(ctx, dir, at); err == nil {
		t.Error("a panel lost its data to an empty database")
	}
}

func TestLives(t *testing.T) {
	for _, x := range []struct {
		name            string
		there, postgres bool
	}{{"", false, false}, {fileDB, true, false}, {filePlace, true, true}} {
		dir := t.TempDir()
		if x.name != "" {
			if err := os.WriteFile(filepath.Join(dir, x.name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if there, postgres := Lives(dir); there != x.there || postgres != x.postgres {
			t.Errorf("with %q: %v %v", x.name, there, postgres)
		}
	}
	if there, _ := Lives(filepath.Join(t.TempDir(), "no such folder")); there {
		t.Error("a panel without a folder")
	}
}
