package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// The files of an old site are copied, and nothing that only looks as if it belonged to them.
func TestCopyFolder(t *testing.T) {
	home, old, secret := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "secret")
	old, err := filepath.EvalSymlinks(old)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := func(n string) string { return filepath.Join(old, n) }
	must(os.WriteFile(secret, []byte("root:x"), 0o600))
	must(os.MkdirAll(at("a/b"), 0o750))
	must(os.WriteFile(at("index.php"), []byte("<?php"), 0o640))
	must(os.WriteFile(at("a/b/run.sh"), []byte("#!"), 0o750))
	must(os.Symlink("../index.php", at("a/near")))
	must(os.Symlink(at("index.php"), at("whole")))
	must(os.Symlink("../../"+filepath.Base(old)+"/index.php", at("a/round"))) // out and in again by the old name
	must(os.Symlink(secret, at("far")))
	must(os.Symlink("../../../../../../etc/passwd", at("a/up")))
	must(os.Symlink("/etc", at("etc")))
	must(os.Link(secret, at("twin")))
	must(syscall.Mkfifo(at("pipe"), 0o666))
	r, err := os.OpenRoot(home)
	must(err)
	defer r.Close()
	b := &box{r, os.Getuid(), os.Getgid()}
	var c Copied
	left := int64(1000)
	must(copyFolder(t.Context(), b, old, "sites/x/public", &left, true, &c, func(string) {}))
	if c != (Copied{Files: 2, Bytes: 7, Links: 3, Closed: 1}) || left != 993 {
		t.Errorf("%+v, %d left", c, left)
	}
	in := filepath.Join(home, "sites/x/public")
	for _, n := range []string{"far", "a/up", "etc", "twin", "pipe"} {
		if _, err := os.Lstat(filepath.Join(in, n)); err == nil {
			t.Errorf("%s was copied", n)
		}
	}
	for n, to := range map[string]string{"a/near": "../index.php", "whole": "index.php", "a/round": "../index.php"} {
		if got, err := os.Readlink(filepath.Join(in, n)); got != to {
			t.Errorf("%s leads to %q: %v", n, got, err)
		}
	}
	// The web server used to be in the group of the files. Here it is somebody else.
	for n, mode := range map[string]os.FileMode{"index.php": 0o644, "a/b/run.sh": 0o755, "a/b": 0o755} {
		if st, err := os.Stat(filepath.Join(in, n)); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", n, st.Mode(), err)
		}
	}
	// A second time it writes over what is there, and never through a link somebody put in its place.
	must(os.Remove(filepath.Join(in, "index.php")))
	must(os.Symlink(secret, filepath.Join(in, "index.php")))
	left = 1000
	must(copyFolder(t.Context(), b, old, "sites/x/public", &left, true, &c, func(string) {}))
	if raw, _ := os.ReadFile(secret); string(raw) != "root:x" {
		t.Error("a file outside was overwritten")
	}
	left = 3
	if err := copyFolder(t.Context(), b, old, "sites/y", &left, true, &c, func(string) {}); !errors.Is(err, errFull) {
		t.Errorf("more than there is room for: %v", err)
	}
	for _, no := range []string{"/", "/etc", "/etc/nginx", "/root", "/home", "/var", "/var/log/nginx", "/var/lib/mysql", ownData("mysql"), ownData("mongodb"), brand.Lib, brand.Lib + "/addresses", "/proc/self", home + "/sites", home} {
		if err := copyFolder(t.Context(), b, no, "sites/z", &left, false, &c, func(string) {}); err == nil {
			t.Errorf("%s was copied", no)
		}
	}
	must(os.Symlink("/etc", filepath.Join(old, "..", "door")))
	defer os.Remove(filepath.Join(old, "..", "door"))
	if err := copyFolder(t.Context(), b, filepath.Join(old, "..", "door"), "sites/z", &left, false, &c, func(string) {}); err == nil {
		t.Error("a link to a folder of the server was followed")
	}
}

func TestOldDisk(t *testing.T) {
	for in, want := range map[string]string{"/mnt/old/etc/nginx": "/mnt/old", "/etc/apache2/": "", "/mnt/old/etc": "/mnt/old", "/root/nginx": "-", "/mnt/etcetera": "-"} {
		root, ok := oldDisk(in)
		if !ok {
			root = "-"
		}
		if root != want {
			t.Errorf("%s: %q", in, root)
		}
	}
	if _, err := oldBundle("etc/nginx"); err == nil {
		t.Error("half a path is read")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte("http { include /etc/passwd; include up; server { listen 80; server_name a.example; root /var/www/a; } }"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "up")); err != nil {
		t.Fatal(err)
	}
	b, err := oldBundle(dir)
	if err != nil {
		t.Fatal(err)
	}
	o := b.ReadOld()
	if len(o.Sites) != 1 || len(o.Files) != 1 || strings.Contains(strings.Join(o.Files, ""), "passwd") || o.Sites[0].Why != (core.Text{}) {
		t.Errorf("%+v", o)
	}
}

// What is no file goes to index.php: nginx does it by itself, the others are told.
func TestFrontRule(t *testing.T) {
	last := core.Move{Match: "^/", To: "/index.php", If: []core.Cond{{What: "path", Is: "file", Not: true}, {What: "path", Is: "folder", Not: true}}}
	s := &core.Site{ID: 7, Kind: core.KindPHP, Web: "nginx", Rules: core.Rules{Moves: []core.Move{{Match: "^/a$", To: "/b", Code: 301}, last}}}
	w := rulesOf(s)
	if strings.Contains(w.N.Inside, "/index.php") || !strings.Contains(w.N.Inside, "/b") {
		t.Errorf("nginx: %s", w.N.Inside)
	}
	if !strings.Contains(w.Apache, "/index.php") {
		t.Errorf("Apache: %s", w.Apache)
	}
	if len(s.Rules.Moves) != 2 {
		t.Error("the site itself has changed")
	}
}
