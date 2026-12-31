package engine

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Somebody who may see one website works in its folder. Neither a name nor a link leads out of it.
func TestWithin(t *testing.T) {
	home := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, name string) {
		t.Helper()
		if err := os.Symlink(to, filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}
	put("sites/mine/a.txt", "mine")
	put("sites/other/b.txt", "secret")
	link("../other", "sites/mine/out")
	link("../other/b.txt", "sites/mine/b.txt")
	link("other", "sites/turned")
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	all := &box{root, os.Getuid(), os.Getgid()}
	defer all.Close()

	for name, want := range map[string]string{"sites/mine": ".", "sites/mine/a.txt": "a.txt", "sites/mine/x/y": "x/y", "sites/other/b.txt": "", "sites/mine2/a": "", "sites": "", ".": ""} {
		got, err := cut("sites/mine", name)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s is %q there: %v", name, got, err)
		}
	}
	if _, err := all.inside("sites/turned"); err == nil {
		t.Error("a folder that became a link is opened")
	}
	if _, err := all.inside("sites/mine/a.txt"); err == nil {
		t.Error("a file is opened as a folder")
	}
	mine, err := all.inside("sites/mine")
	if err != nil {
		t.Fatal(err)
	}
	defer mine.Close()
	for _, name := range []string{"out/b.txt", "b.txt", "../other/b.txt"} {
		if f, err := mine.Open(name); err == nil {
			raw, _ := io.ReadAll(f)
			f.Close()
			t.Errorf("%s leads out: %s", name, raw)
		}
	}
	for _, c := range []struct {
		op string
		in fileArgs
		ok bool
	}{
		{"files.list", fileArgs{Path: "sites/mine"}, true},
		{"files.list", fileArgs{Path: "sites"}, false},
		{"files.list", fileArgs{Path: "sites/other"}, false},
		{"files.write", fileArgs{Path: "sites/mine/new.txt"}, true},
		{"files.write", fileArgs{Path: "sites/other/new.txt"}, false},
		{"files.write", fileArgs{Path: "sites/mine"}, false},
		{"files.move", fileArgs{Path: "sites/mine/a.txt", To: "sites/mine/c.txt"}, true},
		{"files.move", fileArgs{Path: "sites/mine/a.txt", To: "sites/other/c.txt"}, false},
		{"files.move", fileArgs{Path: "sites/other/b.txt", To: "sites/mine/c.txt"}, false},
		{"files.remove", fileArgs{Paths: []string{"sites/mine/a.txt"}}, true},
		{"files.remove", fileArgs{Paths: []string{"sites/mine/a.txt", "sites/other/b.txt"}}, false},
		{"files.remove", fileArgs{Paths: []string{"sites/mine"}}, false},
		{"files.zip", fileArgs{Paths: []string{"sites/mine/a.txt"}, To: "sites/other/a.zip"}, false},
		{"files.unzip", fileArgs{Path: "sites/other/a.zip", To: "sites/mine/x"}, false},
	} {
		c.in.Within = "sites/mine"
		b, err := c.in.narrow(all, c.op)
		if (err == nil) != c.ok {
			t.Errorf("%s %+v: %v", c.op, c.in, err)
		}
		if b != nil {
			b.Close()
		}
	}

	// What is thrown away goes to the bin of the home, although the folder is all that is open.
	if err := os.Mkdir(filepath.Join(home, ".trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := carry(mine, "a.txt", all, ".trash/a.txt"); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(home, ".trash/a.txt")); err != nil || string(raw) != "mine" {
		t.Errorf("in the bin: %q %v", raw, err)
	}
	if err := carry(mine, "out/b.txt", all, ".trash/b.txt"); err == nil {
		t.Error("a link brings something of another website into the bin")
	}
	if _, err := os.Stat(filepath.Join(home, "sites/mine/a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
}
