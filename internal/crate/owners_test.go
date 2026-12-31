package crate

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGiveBack(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for _, f := range []string{dir + "/a", out + "/secret"} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(out, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	line := func(p string, mode fs.FileMode) string {
		return fmt.Sprintf(`{"p":%q,"u":%d,"g":%d,"m":%d}`+"\n", p, os.Getuid(), os.Getgid(), mode)
	}
	if err := giveBack(dir, strings.NewReader(line("gone", 0o644)+line("a", 0o640))); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(dir + "/a"); st.Mode().Perm() != 0o640 {
		t.Error("the rights are", st.Mode())
	}
	for _, p := range []string{"link/secret", "../x", out + "/secret"} {
		if err := giveBack(dir, strings.NewReader(line(p, 0o777))); err == nil && p != "../x" {
			t.Error("left the folder by", p)
		}
	}
	if st, _ := os.Stat(out + "/secret"); st.Mode().Perm() != 0o600 {
		t.Error("a file outside was changed")
	}
}
