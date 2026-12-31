package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Two sites of one customer run as the same user, so what keeps them apart is what each of them can see.
func TestSitesAreApart(t *testing.T) {
	a, b := core.Site{ID: 1, Account: "ali", Dir: "a.example"}, core.Site{ID: 2, Account: "ali", Dir: "b.example"}
	box := sandbox(&a)
	for _, own := range []string{siteDir(&a), siteRun(1), siteLog(1) + "/app.log", siteEtc(1)} {
		if !slices.ContainsFunc(box, func(l string) bool { return strings.HasPrefix(l, "Bind") && strings.Contains(l, own) }) {
			t.Errorf("a site does not see %s", own)
		}
	}
	hidden := ""
	for _, l := range box {
		if strings.HasPrefix(l, "TemporaryFileSystem=") {
			hidden += l + " "
		}
		for _, other := range []string{siteDir(&b), siteRun(2), siteLog(2), siteEtc(2)} {
			if strings.Contains(l, other) {
				t.Errorf("%s: a site sees another one", l)
			}
		}
	}
	for _, d := range []string{brand.Etc, brand.Log, brand.Run} {
		if !strings.Contains(hidden, d+":ro") {
			t.Errorf("%s is open to a site", d)
		}
	}
}

func TestShut(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"access.log": 0o644, "app.log": 0o640, "traffic.json": 0o600} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(dir, "link.log")); err != nil {
		t.Fatal(err)
	}
	if err := shut(dir + "/*"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"access.log": 0o640, "app.log": 0o640, "traffic.json": 0o600} {
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", name, st.Mode(), err)
		}
	}
}
