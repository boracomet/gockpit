package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanReader(t *testing.T) {
	r := scanReader{home: "/home/ali/"}
	for _, l := range []string{
		"/home/ali/sites/a.example/public/x.php: Php.Webshell-1 FOUND",
		"/home/ali/sites/a.example/public/x.php: Php.Webshell-1 FOUND", // twice
		"/home/ali/with: a colon.php: Win.Test.EICAR_HDB-1 FOUND",
		"/home/ali/../veli/x.php: Fake FOUND",
		"/home/ali//x.php: Fake FOUND",
		"/home/veli/x.php: Fake FOUND",
		"/etc/passwd: Fake FOUND",
		"/home/ali/x.php: two words FOUND",
		"/home/ali/fine.php: OK",
		"Scanned files: 1204",
		"Infected files: 2",
	} {
		r.line(l)
	}
	if !r.whole || r.files != 1204 || len(r.found) != 2 || r.found[0] != (Finding{Path: "sites/a.example/public/x.php", Name: "Php.Webshell-1"}) || r.found[1].Path != "with: a colon.php" {
		t.Errorf("%+v", r)
	}
}

func TestLock(t *testing.T) {
	dir := t.TempDir()
	lockedBy = -1 // leaves the owner as it is
	defer func() { lockedBy = 0 }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b := &box{root, -1, -1}
	put := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("sites/a/x.php", "bad")
	if err := os.Chmod(filepath.Join(dir, "sites/a/x.php"), 0o604); err != nil {
		t.Fatal(err)
	}
	f := Finding{Path: "sites/a/x.php", Name: "V"}
	if gone, err := b.lock(&f); err != nil || gone || f.File == "" {
		t.Fatalf("%v %v %+v", gone, err, f)
	}
	if _, err := os.Stat(filepath.Join(dir, f.Path)); err == nil {
		t.Error("the file is still in its place")
	}
	if st, err := os.Stat(filepath.Join(dir, locked, f.File)); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the locked file: %v %v", st, err)
	}
	put("sites/a/x.php", "new")
	if err := b.unlock(f); err == nil {
		t.Error("it came back over a new file")
	}
	if err := os.RemoveAll(filepath.Join(dir, "sites")); err != nil {
		t.Fatal(err)
	}
	if err := b.unlock(f); err != nil {
		t.Errorf("it does not come back: %v", err)
	}
	if st, err := os.Stat(filepath.Join(dir, f.Path)); err != nil || st.Mode().Perm() != 0o604 {
		t.Errorf("it came back with other rights: %v %v", st, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, f.Path)); string(raw) != "bad" {
		t.Errorf("came back as %q", raw)
	}

	if gone, err := b.lock(&Finding{Path: "sites/nothing.php"}); err != nil || !gone {
		t.Errorf("a file that is gone: %v %v", gone, err)
	}
	// Links lead nowhere, neither at the file nor in place of the locked folder.
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.php")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.lock(&Finding{Path: "link.php"}); err == nil {
		t.Error("a link was locked up")
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "way")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.lock(&Finding{Path: "way/secret"}); err == nil {
		t.Error("a file outside was locked up")
	}
	if err := os.RemoveAll(filepath.Join(dir, locked)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, locked)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.lock(&Finding{Path: "sites/a/x.php"}); err == nil {
		t.Error("a link in place of the locked folder was followed")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("the file outside is gone")
	}
}
