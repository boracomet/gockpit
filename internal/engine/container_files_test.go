package engine

import (
	"io/fs"
	"testing"

	"github.com/boracomet/gockpit/internal/crate"
)

func TestOwnersOfABackup(t *testing.T) {
	then := crateUsers{UID: 1000, From: firstRange}
	const from = "/home/sites/a.example"
	for _, c := range []struct {
		kind, at string
		uid, gid int
		mode     fs.FileMode
		to       string
		want     crate.Owner
		ok       bool
	}{
		{"file", from + "/data/x", firstRange + 998, firstRange + 998, 0o600, ".", crate.Owner{Path: "data/x", UID: 999, GID: 999, Mode: 0o600}, true},
		{"dir", from + "/data", 1000, firstRange, fs.ModeDir | fs.ModeSetgid | 0o770, ".", crate.Owner{Path: "data", UID: 0, GID: 1, Mode: fs.ModeSetgid | 0o770}, true},
		{"symlink", from + "/l", firstRange, firstRange, fs.ModeSymlink | 0o777, "data", crate.Owner{Path: "data/l", UID: 1, GID: 1}, true},
		{"file", from + "/index.html", 1000, 1000, 0o644, ".", crate.Owner{}, false},
		{"file", from + "/r", 0, 33, 0o644, ".", crate.Owner{}, false},
		{"file", from + "/n", firstRange + rangeSize, 1000, 0o644, ".", crate.Owner{}, false},
		{"file", from + "x/data", firstRange, firstRange, 0o644, ".", crate.Owner{}, false},
		{"dir", from, firstRange, firstRange, 0o755, ".", crate.Owner{}, false},
	} {
		got, ok := ownerOf(then, c.kind, c.at, c.uid, c.gid, c.mode, from, c.to)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%s: %+v %v, want %+v %v", c.at, got, ok, c.want, c.ok)
		}
	}
}
