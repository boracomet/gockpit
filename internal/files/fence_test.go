package files

import (
	"archive/zip"
	"bytes"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

// Somebody who looks after single websites works in their folders. Neither a name nor a link, neither the bin nor an
// archive leads to the others.
func TestFence(t *testing.T) {
	x := newHouse(t)
	x.put("sites/mine/a.txt", "mine")
	x.put("sites/mine/sub/b.txt", "deep")
	x.put("sites/second/c.txt", "second")
	x.put("sites/other/secret.txt", "secret")
	for name, to := range map[string]string{"sites/mine/out": "../other", "sites/mine/file": "../other/secret.txt", "sites/turned": "other"} {
		if err := os.Symlink(to, x.dir+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	x.ok("remove", In{Paths: []string{"sites/other/secret.txt"}})
	x.put("sites/other/secret.txt", "secret")
	bin, err := os.ReadDir(x.dir + "/" + Bin)
	if err != nil {
		t.Fatal(err)
	}
	theirs := ""
	for _, b := range bin {
		if !strings.HasPrefix(b.Name(), ".") && !strings.HasSuffix(b.Name(), ".from") {
			theirs = b.Name()
		}
	}

	own := []string{"sites/mine", "sites/second"}
	in := func(in In) In { in.Within = own; return in }
	for _, c := range []struct {
		op string
		in In
	}{
		{"list", In{}},
		{"list", In{Path: "sites"}},
		{"list", In{Path: "sites/other"}},
		{"list", In{Path: "sites/mine/out"}},
		{"list", In{Path: "sites/turned"}},
		{"list", In{Path: Bin}},
		{"tree", In{Path: "sites/other"}},
		{"info", In{Path: "sites/other/secret.txt"}},
		{"size", In{Paths: []string{"sites/other"}}},
		{"find", In{Name: "secret"}},
		{"find", In{Path: "sites", Name: "secret"}},
		{"read", In{Path: "sites/other/secret.txt"}},
		{"read", In{Path: "sites/mine/file"}},
		{"read", In{Path: "sites/mine/out/secret.txt"}},
		{"read", In{Path: Bin + "/" + theirs}},
		{"write", In{Path: "sites/other/new.txt", Text: "x"}},
		{"write", In{Path: "sites/mine/file", Text: "x"}},
		{"write", In{Path: "sites/mine/out/new.txt", Text: "x"}},
		{"mkdir", In{Path: "sites/new"}},
		{"mkdir", In{Path: "new"}},
		{"copy", In{Path: "sites/other/secret.txt", To: "sites/mine/s.txt"}},
		{"copy", In{Path: "sites/mine/a.txt", To: "sites/other/a.txt"}},
		{"copy", In{Paths: []string{Bin + "/" + theirs}, To: "sites/mine"}},
		{"copy", In{Paths: []string{"sites/mine/a.txt"}, To: "sites/mine/out"}},
		{"move", In{Path: "sites/mine/a.txt", To: "sites/other/a.txt"}},
		{"move", In{Path: "sites/other/secret.txt", To: "sites/mine/s.txt"}},
		{"move", In{Path: "sites/mine", To: "sites/second/mine"}},
		{"chmod", In{Paths: []string{"sites/other/secret.txt"}, Mode: "777"}},
		{"remove", In{Paths: []string{"sites/other/secret.txt"}}},
		{"remove", In{Paths: []string{"sites/mine/a.txt", "sites/other/secret.txt"}}},
		{"remove", In{Paths: []string{"sites/mine"}}},
		{"remove", In{Paths: []string{"sites/mine"}, Forever: true}},
		{"remove", In{Paths: []string{Bin + "/" + theirs}}},
		{"restore", In{Paths: []string{theirs}}},
		{"empty", In{Paths: []string{theirs}}},
		{"pack", In{Paths: []string{"sites/other"}, To: "sites/mine/o.zip"}},
		{"pack", In{Paths: []string{"sites/mine/a.txt"}, To: "sites/other/o.zip"}},
		{"unpack", In{Path: "sites/other/o.zip", To: "sites/mine"}},
		{"fetch", In{URL: "https://example.com/a", To: "sites/other"}},
		{"fetch", In{URL: "https://example.com/a", To: "sites/mine", Name: "../other/a"}},
	} {
		x.no("", c.op, in(c.in))
	}
	get := func(op string, q url.Values) error {
		q["within"] = own
		body, _, err := x.c.Get(t.Context(), "files."+op, q)
		if err == nil {
			_ = body.Close()
		}
		return err
	}
	for _, p := range []string{"sites/other/secret.txt", "sites/mine/file", "sites/mine/out/secret.txt", Bin + "/" + theirs, "."} {
		if get("get", url.Values{"path": {p}}) == nil {
			t.Errorf("%s can be loaded", p)
		}
		if p != "sites/mine/file" && get("all", url.Values{"path": {p}, "kind": {"tar"}}) == nil { // a link travels as a link
			t.Errorf("%s can be loaded in an archive", p)
		}
	}
	for _, p := range []string{"sites/other/up.txt", "sites/mine/out/up.txt", "up.txt"} {
		if err := x.c.Send(t.Context(), "files.put", url.Values{"within": own, "path": {p}}, strings.NewReader("up"), nil); err == nil {
			t.Errorf("%s can be sent", p)
		}
	}
	if x.text("sites/other/secret.txt") != "secret" || x.has("sites/other/new.txt") || x.has("sites/other/a.txt") || x.has("sites/new") || !x.has("sites/mine/a.txt") {
		t.Fatal("something changed outside")
	}

	// What they may do works as for everybody, from one of their sites to the other as well.
	if got := x.listed(own, "sites/mine"); !slices.Equal(got, []string{"out", "sub", "a.txt", "file"}) && !slices.Equal(got, []string{"sub", "a.txt", "file", "out"}) {
		t.Errorf("the folder has %v", got)
	}
	x.ok("write", in(In{Path: "sites/mine/new.txt", Text: "new"}))
	x.ok("copy", in(In{Paths: []string{"sites/mine/sub"}, To: "sites/second"}))
	x.ok("move", in(In{Path: "sites/mine/new.txt", To: "sites/second/moved.txt"}))
	if x.text("sites/second/sub/b.txt") != "deep" || x.text("sites/second/moved.txt") != "new" || x.has("sites/mine/new.txt") {
		t.Error("from one site to the other")
	}
	x.ok("pack", in(In{Paths: []string{"sites/second/sub"}, To: "sites/mine/s.zip"}))
	x.ok("unpack", in(In{Path: "sites/mine/s.zip", To: "sites/mine/opened"}))
	if x.text("sites/mine/opened/sub/b.txt") != "deep" {
		t.Error("an archive does not open")
	}
	if err := x.c.Send(t.Context(), "files.put", url.Values{"within": own, "path": {"sites/mine/deeper/up.txt"}}, bytes.NewReader([]byte("up")), nil); err != nil || x.text("sites/mine/deeper/up.txt") != "up" {
		t.Errorf("a file does not arrive: %v", err)
	}
	if err := x.c.Send(t.Context(), "files.part", url.Values{"within": own, "id": {"abcdefgh"}, "at": {"0"}, "size": {"4"}}, strings.NewReader("part"), nil); err != nil {
		t.Fatal(err)
	}
	x.no("", "finish", in(In{Name: "abcdefgh", Size: 4, Path: "sites/other/part.txt"}))
	x.ok("finish", in(In{Name: "abcdefgh", Size: 4, Path: "sites/mine/part.txt"}))
	if x.text("sites/mine/part.txt") != "part" {
		t.Error("an upload in parts does not arrive")
	}

	// The bin is one for the whole account. They see and empty what came from their sites.
	id := x.ok("remove", in(In{Paths: []string{"sites/mine/a.txt"}})).Names
	var gone []Gone
	if err := x.do("bin", in(In{}), &gone); err != nil || len(gone) != 1 || gone[0].ID != id[0] || gone[0].From != "sites/mine" {
		t.Errorf("the bin shows %+v %v", gone, err)
	}
	x.ok("restore", in(In{Paths: id}))
	if x.text("sites/mine/a.txt") != "mine" {
		t.Error("it does not come back")
	}
	x.ok("remove", in(In{Paths: []string{"sites/mine/a.txt"}}))
	x.ok("empty", in(In{}))
	if err := x.do("bin", In{}, &gone); err != nil || len(gone) != 1 || gone[0].ID != theirs {
		t.Errorf("after emptying it the bin has %+v %v", gone, err)
	}

	// A site whose folder is gone, or became a link, opens nothing at all.
	x.no("", "list", In{Path: "sites/turned", Within: []string{"sites/turned"}})
	x.no("", "list", In{Path: ".", Within: []string{}})
	x.no("", "list", In{Path: "sites", Within: []string{"sites"}})
	x.no("", "list", In{Path: "sites/mine", Within: []string{"."}})
	x.alone()
}

func (x *house) listed(within []string, dir string) (out []string) {
	x.Helper()
	var f Folder
	if err := x.do("list", In{Path: dir, Within: within}, &f); err != nil {
		x.Fatal(err)
	}
	for _, e := range f.Files {
		out = append(out, e.Name)
	}
	return out
}

// The smaller copies of pictures can be made again at any time, so they have no place in what somebody packs.
func TestPackedWithoutCopies(t *testing.T) {
	x := newHouse(t)
	for _, f := range []string{"public/a.jpg", "public/.pictures/own.jpg", ".pictures/avif/a.jpg", ".pictures/index.json"} {
		x.put("sites/a.example/"+f, "x")
	}
	names := func(what string) (out []string) {
		t.Helper()
		x.ok("pack", In{Paths: []string{what}, To: "all.zip"})
		z, err := zip.OpenReader(x.dir + "/all.zip")
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		x.ok("remove", In{Paths: []string{"all.zip"}, Forever: true})
		for _, f := range z.File {
			if !strings.HasSuffix(f.Name, "/") {
				out = append(out, f.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	if got := names("sites/a.example"); !slices.Equal(got, []string{"a.example/public/.pictures/own.jpg", "a.example/public/a.jpg"}) {
		t.Errorf("a whole site: %s", got)
	}
	if got := names("sites/a.example/.pictures"); !slices.Contains(got, ".pictures/avif/a.jpg") {
		t.Errorf("who asks for the copies gets them: %s", got)
	}
}
