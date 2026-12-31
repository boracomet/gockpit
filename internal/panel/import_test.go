package panel_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

func (x *two) defneSelf() *panel.User {
	x.Helper()
	d, err := x.Panel.Person(x.Context(), x.boss, x.defne)
	if err != nil {
		x.Fatal(err)
	}
	return &d
}

func TestImport(t *testing.T) {
	x := startTwo(t)
	defne := x.defneSelf()
	ctx := t.Context()
	if task := x.end(x.Panel.ImportUpload(ctx, defne, 0, 0, "/tmp/../cpmove-eski.tar.gz", "", strings.NewReader("archive"))); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	i, err := x.Panel.ImportOf(ctx, defne, 0)
	if err != nil || i.State != "found" || i.Name != "cpmove-eski.tar.gz" || len(i.Found.Parcel.Sites) != 1 {
		t.Fatalf("%+v %v", i, err)
	}
	if b, _ := json.Marshal(i); strings.Contains(string(b), "$6$") {
		t.Error("a scrambled password came into the page")
	}
	if n := x.count(`SELECT count(*) FROM imports WHERE found LIKE '%$6$%'`); n != 0 {
		t.Error("a scrambled password lies in the database of the panel")
	}
	if err := x.Panel.ImportDump(ctx, defne, 0, strings.NewReader("CREATE TABLE a (b int);")); err != nil {
		t.Fatal(err)
	}
	if task := x.end(x.Panel.ImportStart(ctx, defne, 0, panel.Pick{All: true})); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if n := x.count(`SELECT count(*) FROM sites WHERE domain = 'eski.example' AND user = ?`, x.defne); n != 1 {
		t.Error("no website")
	}
	if n := x.count(`SELECT count(*) FROM databases WHERE name IN ('defne_wp', 'defne_db') AND user = ?`, x.defne); n != 2 {
		t.Errorf("%d databases", n)
	}
	// The one mailbox keeps its password, the other gets one nobody knows.
	if n := x.count(`SELECT count(*) FROM mailboxes WHERE address LIKE '%@eski.example' AND hash LIKE '$6$%'`); n != 2 {
		t.Errorf("%d mailboxes", n)
	}
	if n := x.count(`SELECT count(*) FROM jobs j JOIN sites s ON s.id = j.site WHERE s.domain = 'eski.example'`); n != 1 {
		t.Error("no job")
	}
	var raw string
	if err := x.Panel.DB.QueryRow(`SELECT records FROM zones WHERE name = 'eski.example'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var recs []core.Record
	if err := json.Unmarshal([]byte(raw), &recs); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	seen := map[int64]bool{}
	for _, r := range recs {
		got[r.Name+" "+r.Type] = r.Value
		if seen[r.ID] {
			t.Errorf("two records have the number %d", r.ID)
		}
		seen[r.ID] = true
	}
	if got["@ A"] == "192.0.2.77" || got["@ A"] == "" || got["uzak A"] != "198.51.100.9" || got["@ NS"] == "" || got["@ MX"] == "eski.example" || got["@ MX"] == "" {
		t.Errorf("the zone does not lead here: %+v", got)
	}
	if i, err = x.Panel.ImportOf(ctx, defne, 0); err != nil || i.State != "done" || i.Lead == nil {
		t.Errorf("%+v %v", i, err)
	}
	if len(x.Engine.Calls("import.drop")) == 0 {
		t.Error("what was unpacked stays on the server")
	}
	// The password for SFTP stays the one Defne has.
	for _, c := range x.Engine.Calls("vault.meta") {
		if strings.Contains(string(c.In), `"shadow":true`) {
			t.Error("the archive changes the password of the account")
		}
	}
}

// What a package has no room for is refused before anything is changed.
func TestImportNeedsRoom(t *testing.T) {
	x := startTwo(t)
	defne := x.defneSelf()
	if err := stand.Limit(t.Context(), x.Panel.DB, x.defne, "mailboxes", 1); err != nil {
		t.Fatal(err)
	}
	x.end(x.Panel.ImportUpload(t.Context(), defne, 0, 0, "a.tar.gz", "", strings.NewReader("x")))
	i, err := x.Panel.ImportOf(t.Context(), defne, 0)
	if err != nil || len(i.Short) == 0 {
		t.Fatalf("nothing is short: %+v %v", i, err)
	}
	if _, err := x.Panel.ImportStart(t.Context(), x.boss, x.defne, panel.Pick{All: true}); err == nil {
		t.Error("more mailboxes than the package has")
	}
	if n := x.count(`SELECT count(*) FROM sites WHERE domain = 'eski.example'`); n != 0 {
		t.Error("something was changed")
	}
	if task := x.end(x.Panel.ImportStart(t.Context(), x.boss, x.defne, panel.Pick{Sites: []int64{1}})); task.State != "done" {
		t.Errorf("the website alone has room: %s", task.Log)
	}
}

func TestImportAsksForTheDomain(t *testing.T) {
	x := startTwo(t)
	defne := x.defneSelf()
	x.Engine.On("import.open", func(raw json.RawMessage) (any, error) {
		if !strings.Contains(string(raw), `"domain":"yeni-ev.example"`) {
			return nil, core.Bad("domain", core.T("Which one?", "Hangisi?"))
		}
		return core.Found{Kind: "files", Parcel: core.Parcel{Sites: []core.ParcelSite{}}}, nil
	})
	if task := x.end(x.Panel.ImportUpload(t.Context(), defne, 0, 0, "a.zip", "", strings.NewReader("x"))); task.State != "failed" {
		t.Fatal(task.State)
	}
	if i, _ := x.Panel.ImportOf(t.Context(), defne, 0); i.State != "new" || i.Error == nil {
		t.Fatalf("%+v", i)
	}
	if len(x.Engine.Calls("import.drop")) != 0 {
		t.Error("the archive was thrown away")
	}
	if task := x.end(x.Panel.ImportAgain(t.Context(), defne, 0, "yeni-ev.example")); task.State != "done" {
		t.Errorf("%+v", task.Error)
	}
}

// Whose import it is, and what only administrators may do.
func TestImportBorders(t *testing.T) {
	x := startTwo(t)
	ctx := t.Context()
	defne := x.defneSelf()
	x.end(x.Panel.ImportUpload(ctx, defne, 0, 0, "a.tar.gz", "", strings.NewReader("x")))
	for _, email := range []string{"kaan@yazilim.example", "ege@ajans.example"} {
		var id int64
		if err := x.Panel.DB.QueryRow(`SELECT id FROM users WHERE email = ?`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		other, err := x.Panel.Person(ctx, x.boss, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.Panel.ImportOf(ctx, &other, x.defne); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s sees it: %v", email, err)
		}
		if _, err := x.Panel.ImportStart(ctx, &other, x.defne, panel.Pick{All: true}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s starts it: %v", email, err)
		}
		if err := x.Panel.DropImport(ctx, &other, x.defne); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s throws it away: %v", email, err)
		}
		if err := x.Panel.ImportDump(ctx, &other, x.defne, strings.NewReader("")); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s adds to it: %v", email, err)
		}
		if _, err := x.Panel.ImportUpload(ctx, &other, x.defne, 0, "b", "", strings.NewReader("")); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s uploads: %v", email, err)
		}
		if _, err := x.Panel.ImportFetch(ctx, &other, 0, panel.ImportFrom{Kind: "file", Path: "/etc/shadow"}); !errors.Is(err, core.ErrDenied) {
			t.Errorf("%s reads files of the server: %v", email, err)
		}
		if all, err := x.Panel.Imports(ctx, &other); err != nil || len(all) != 0 {
			t.Errorf("%s: %+v %v", email, all, err)
		}
	}
	// Servers a customer names are always outside.
	before := len(x.Engine.Calls("import.open"))
	x.end(x.Panel.ImportFetch(ctx, defne, 0, panel.ImportFrom{Kind: "sftp", Host: "10.0.0.1", Login: "a", Password: "gizli-parola", Path: "x", Domain: "a.example"}))
	if c := x.Engine.Calls("import.open"); len(c) != before+1 || !strings.Contains(string(c[before].In), `"guard":true`) {
		t.Error("the engine is not told to stay outside")
	}
	if n := x.count(`SELECT (SELECT count(*) FROM imports WHERE name LIKE '%gizli%' OR error LIKE '%gizli%') + (SELECT count(*) FROM tasks WHERE log LIKE '%gizli%' OR title LIKE '%gizli%') + (SELECT count(*) FROM audit WHERE detail LIKE '%gizli%')`); n != 0 {
		t.Error("the password of the other server is kept")
	}
	x.end(x.Panel.ImportFetch(ctx, x.boss, x.defne, panel.ImportFrom{Kind: "file", Path: "/root/a.tar.gz"}))
}

// Who reads a backup for somebody new makes the customer from it.
func TestImportGive(t *testing.T) {
	x := startTwo(t)
	ctx := t.Context()
	defne := x.defneSelf()
	var plan int64
	if err := x.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'customer' ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	fresh := panel.NewPerson{Plan: plan, Email: "eski@musteri.example", Password: "Uzun-Bir-Parola-93"}
	if _, err := x.Panel.GiveImport(ctx, x.boss, 0, 0, fresh); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("gives nothing: %v", err)
	}
	read := func() {
		x.end(x.Panel.ImportUpload(ctx, x.boss, 0, 0, "cpmove-eski.tar.gz", "", strings.NewReader("x")))
	}
	read()
	if _, err := x.Panel.GiveImport(ctx, defne, 0, x.defne, fresh); !errors.Is(err, core.ErrDenied) {
		t.Errorf("a customer makes customers: %v", err)
	}
	i, err := x.Panel.ImportOf(ctx, x.boss, 0)
	if err != nil || i.Suggest != "eski" {
		t.Fatalf("%+v %v", i, err)
	}
	n, err := x.Panel.GiveImport(ctx, x.boss, 0, 0, fresh)
	if err != nil || n.Account != "eski" || n.Email != "eski@musteri.example" || n.Name != "eski" || n.Role != panel.Customer {
		t.Fatalf("%+v %v", n, err)
	}
	if i, err := x.Panel.ImportOf(ctx, x.boss, 0); err != nil || i != nil {
		t.Errorf("it stays with the administrator: %+v %v", i, err)
	}
	if n := len(x.Engine.Calls("import.drop")); n != 0 {
		t.Errorf("%d times thrown away", n)
	}
	if task := x.end(x.Panel.ImportStart(ctx, x.boss, n.ID, panel.Pick{All: true})); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if n := x.count(`SELECT count(*) FROM sites WHERE domain = 'eski.example' AND user = ?`, n.ID); n != 1 {
		t.Error("no website")
	}

	// Its short name is taken now. A customer who is there already gets it too, and what waited for them goes.
	read()
	if i, err := x.Panel.ImportOf(ctx, x.boss, 0); err != nil || i.Suggest != "" {
		t.Errorf("%+v %v", i, err)
	}
	x.end(x.Panel.ImportUpload(ctx, defne, 0, 0, "alt.tar.gz", "", strings.NewReader("x")))
	if n, err := x.Panel.GiveImport(ctx, x.boss, 0, x.defne, panel.NewPerson{}); err != nil || n.ID != x.defne {
		t.Fatalf("%+v %v", n, err)
	}
	if i, err := x.Panel.ImportOf(ctx, defne, 0); err != nil || i.Name != "cpmove-eski.tar.gz" {
		t.Errorf("%+v %v", i, err)
	}
	if n := len(x.Engine.Calls("import.drop")); n != 2 { // after the first was taken over, and what waited
		t.Errorf("%d times thrown away", n)
	}

	// What lies on the other server is for customers there.
	calls := len(x.Engine.Calls("import.open"))
	x.end(x.Panel.ImportUpload(ctx, x.boss, 0, 2, "b.tar.gz", "", strings.NewReader("x")))
	if len(x.Engine.Calls("import.open")) != calls {
		t.Error("the wrong server reads it")
	}
	if _, err := x.Panel.GiveImport(ctx, x.boss, 0, x.defne, panel.NewPerson{}); core.AsError(err).Code != "conflict" {
		t.Errorf("a customer of another server gets it: %v", err)
	}
	if _, err := x.Panel.ImportStart(ctx, x.boss, 0, panel.Pick{All: true}); core.AsError(err).Code != "conflict" {
		t.Errorf("it comes into an account of another server: %v", err)
	}
	fresh.Email, fresh.Account = "oteki@musteri.example", "oteki"
	if n, err := x.Panel.GiveImport(ctx, x.boss, 0, 0, fresh); err != nil || n.Server != 2 {
		t.Errorf("%+v %v", n, err)
	}
	// Only administrators choose the server.
	x.end(x.Panel.ImportUpload(ctx, defne, 0, 2, "c.tar.gz", "", strings.NewReader("x")))
	if n := x.count(`SELECT server FROM imports WHERE user = ?`, x.defne); n != 1 {
		t.Errorf("server %d", n)
	}
}

// A reseller gives only to the own customers.
func TestImportGiveBorders(t *testing.T) {
	x := startTwo(t)
	ctx := t.Context()
	var id int64
	if err := x.Panel.DB.QueryRow(`SELECT id FROM users WHERE email = 'ege@ajans.example'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	ege, err := x.Panel.Person(ctx, x.boss, id)
	if err != nil {
		t.Fatal(err)
	}
	x.end(x.Panel.ImportUpload(ctx, &ege, 0, 0, "a.tar.gz", "", strings.NewReader("x")))
	for _, c := range []struct{ from, to int64 }{{0, x.defne}, {x.defne, 0}, {x.boss.ID, 0}} {
		if _, err := x.Panel.GiveImport(ctx, &ege, c.from, c.to, panel.NewPerson{Email: "a@b.example"}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if n := x.count(`SELECT count(*) FROM imports WHERE user = ?`, id); n != 1 {
		t.Error("the import is gone")
	}
}
