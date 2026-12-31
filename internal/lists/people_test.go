package lists

import (
	"os"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// The people of a list come out of a backup, before or after the list itself.
func TestPutPeople(t *testing.T) {
	home := t.TempDir()
	put := func(address string, all ...core.ListMember) error {
		return PutPeople(home, address, all, os.Getuid(), os.Getgid())
	}
	ada := core.ListMember{Address: "ada@x.example", Since: 5, Bad: 3, LastBad: 9, Paused: true}
	if err := put("news@a.example", ada); err != nil {
		t.Fatal(err)
	}
	s := Settings{MailList: core.MailList{Name: "news", Title: "News", Owners: []string{"o@x.example"}}, Domain: "a.example"}
	if err := Write(home, s, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	l, err := Open(home, "news@a.example")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := l.People(core.ListChange{Address: "news@a.example"}); err != nil || len(p.Members) != 1 || p.Members[0] != ada || p.Changed == 0 {
		t.Fatal(p, err)
	}
	for _, bad := range [][]core.ListMember{{{Address: "news-join@a.example"}}, {ada, ada}, {{Address: "x"}}, {{Address: "a@x.example\nb"}}, make([]core.ListMember, core.MostMembers+1)} {
		if put("news@a.example", bad...) == nil {
			t.Errorf("taken: %d people", len(bad))
		}
	}
	for _, a := range []string{"../x@a.example", "news", "News@a.example"} {
		if put(a) == nil {
			t.Error("taken:", a)
		}
	}
	// The folder of a list belongs to somebody else than root. A link in it leads nowhere.
	other := t.TempDir() + "/x"
	if err := os.WriteFile(other, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(home + "/a.example/news/lock")
	if err := os.Symlink(other, home+"/a.example/news/lock"); err != nil {
		t.Fatal(err)
	}
	if put("news@a.example", ada) == nil {
		t.Error("it followed a link out of the folder")
	}
}
