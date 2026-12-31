package crate

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Everything in the folder of a site is made by the customer, also what a container is to be shown.
func TestTakeStaysInTheSite(t *testing.T) {
	home := t.TempDir()
	site := filepath.Join(home, "site")
	for _, d := range []string{site + "/data", site + "/deep/down", home + "/other"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, text := range map[string]string{home + "/secret": "no", home + "/other/x": "no", site + "/site.conf": "yes"} {
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"up": "..", "far": "../other", "abs": "/etc", "file": "../secret", "conf": "site.conf", "near": "deep/down", "loop": "loop", "gone": "../new"} {
		if err := os.Symlink(to, filepath.Join(site, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(site+"/pipe", 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(site)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"up", "far", "far/x", "abs", "abs/hosts", "file", "loop", "gone", "gone/more", "pipe", "..", "../other", "data/../../other", "/etc", "site.conf/x"} {
		if f, _, err := take(root, name); err == nil {
			t.Errorf("%s: %s was opened", name, f.Name())
			f.Close()
		}
	}
	for name, dir := range map[string]bool{"data": true, "near": true, "conf": false, "site.conf": false, "new/folder": true} {
		f, isDir, err := take(root, name)
		if err != nil || isDir != dir {
			t.Errorf("%s: %v %v", name, isDir, err)
			continue
		}
		f.Close()
	}
	if st, err := os.Stat(site + "/new/folder"); err != nil || st.Mode().Perm() != 0o777 {
		t.Error("a new folder must be open for programs that are not root:", st, err)
	}
	if st, _ := os.Stat(site + "/data"); st.Mode().Perm() != 0o755 {
		t.Error("the rights of a folder that was there have changed")
	}
	if _, err := os.Stat(home + "/new"); err == nil {
		t.Error("something was made outside of the site")
	}
	// What was opened stays what is lent, also when something else takes its name.
	f, _, err := take(root, "site.conf")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(home+"/secret", site+"/site.conf"); err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(f); string(b) != "yes" {
		t.Errorf("%q was lent", b)
	}
}

func TestCheck(t *testing.T) {
	good := Crate{UID: 1001, GID: 1001, From: 1879048192, Size: 65536, Folder: "/home/a/sites/b", Args: []string{"true"}}
	for name, change := range map[string]func(*Crate){
		"root": func(c *Crate) { c.UID = 0 }, "group": func(c *Crate) { c.GID = 27 }, "customers": func(c *Crate) { c.From = 1000 }, "others": func(c *Crate) { c.Size = 1 << 20 },
		"nothing": func(c *Crate) { c.Args = nil }, "nowhere": func(c *Crate) { c.Folder = "" }, "fine": func(*Crate) {},
	} {
		c := good
		change(&c)
		b, _ := json.Marshal(c)
		if _, err := read(strings.NewReader(string(b))); (err == nil) != (name == "fine") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
