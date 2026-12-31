package files

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// house is a home folder with a neighbour whose files nobody may reach.
type house struct {
	*testing.T
	*Home
	dir, other string
	c          *wire.Client
}

func newHouse(t *testing.T) *house {
	t.Helper()
	top, err := os.MkdirTemp("", "gk") // a socket wants a short path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(top) })
	x := &house{T: t, dir: top + "/ali", other: top + "/veli"}
	for _, d := range []string{x.dir + "/sites/shop.com/public", x.other + "/sites"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	x.put(x.other+"/secret", "the neighbour")
	if x.Home, err = Open(x.dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.Close() })
	s := httptest.NewUnstartedServer(x.Handler())
	_ = s.Listener.Close()
	if s.Listener, err = netListen(top + "/s"); err != nil {
		t.Fatal(err)
	}
	s.Start()
	t.Cleanup(s.Close)
	x.c = wire.Bound(top+"/s", 30*time.Second, 64<<20)
	return x
}

func (x *house) put(name, text string) {
	x.Helper()
	if !strings.HasPrefix(name, "/") {
		name = x.dir + "/" + name
	}
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o755), os.WriteFile(name, []byte(text), 0o644)); err != nil {
		x.Fatal(err)
	}
}

func (x *house) text(name string) string {
	x.Helper()
	b, err := os.ReadFile(x.dir + "/" + name)
	if err != nil {
		x.Fatal(err)
	}
	return string(b)
}

func (x *house) has(name string) bool {
	_, err := os.Lstat(x.dir + "/" + name)
	return err == nil
}

func (x *house) do(op string, in In, out any) error {
	x.Helper()
	return x.c.Call(x.Context(), "files."+op, in, out, nil)
}

func (x *house) ok(op string, in In) Done {
	x.Helper()
	var d Done
	if err := x.do(op, in, &d); err != nil {
		x.Fatalf("%s %+v: %v", op, in, err)
	}
	return d
}

func (x *house) no(code, op string, in In) {
	x.Helper()
	err := x.do(op, in, nil)
	var e *core.Error
	if !errors.As(err, &e) || e.Code != code && code != "" || e.Status == 500 {
		x.Fatalf("%s %+v: got %v, want %q", op, in, err, code)
	}
}

func (x *house) list(dir string) (out []string) {
	x.Helper()
	var f Folder
	if err := x.do("list", In{Path: dir}, &f); err != nil {
		x.Fatal(err)
	}
	for _, e := range f.Files {
		out = append(out, e.Name)
	}
	return out
}

// alone checks that nothing of the neighbour was touched.
func (x *house) alone() {
	x.Helper()
	b, err := os.ReadFile(x.other + "/secret")
	all, _ := os.ReadDir(x.other)
	if err != nil || string(b) != "the neighbour" || len(all) != 2 {
		x.Fatalf("the neighbour lost something: %q %v %v", b, err, all)
	}
}

const pub = "sites/shop.com/public"

func TestNames(t *testing.T) {
	for _, name := range []string{"plain.txt", "Türkçe adı.txt", "a\nb", "\xff\xfe", "a\\b", "tab\t", string(rune(veil + 65)), "emoji 🐿.png", "\x7f", " around ", "\u00a0x", "  "} {
		s := Show(name)
		if !utf8.ValidString(s) || strings.ContainsAny(s, "\n\t\\") || strings.TrimSpace(s) != s {
			t.Errorf("%q travels as %q", name, s)
		}
		if back, err := Real("path", "x/"+s); err != nil || back != "x/"+name {
			t.Errorf("%q came back as %q %v", name, back, err)
		}
	}
	for _, bad := range []string{Show("a\nb")[:1] + string(rune(veil+'/')) + "x", string(rune(veil+'.')) + string(rune(veil+'.')) + "/x", "x/" + string(rune(veil+'.')) + ".", string(rune(veil)), "a\nb", "a\x00"} {
		if p, err := Real("path", bad); err == nil {
			t.Errorf("%q was taken as %q", bad, p)
		}
	}
	for in, want := range map[string]string{"../../etc/passwd": "etc/passwd", "/a//b/./c/": "a/b/c", "": ".", "..": ".", `a\b`: "a/b"} {
		if p, err := Real("path", in); err != nil || p != want {
			t.Errorf("%q: %q %v", in, p, err)
		}
	}
	if s := Look("ann\u202Egpj.exe"); strings.ContainsRune(s, '\u202E') {
		t.Errorf("a name can still turn around: %q", s)
	}
	names := []string{"b10", "b9", "İzmir", "a", "istanbul"}
	slices.SortFunc(names, func(a, b string) int { return before(File{Name: a}, File{Name: b}) })
	if !slices.Equal(names, []string{"a", "b9", "b10", "istanbul", "İzmir"}) {
		t.Errorf("order: %q", names)
	}
	busy := map[string]bool{"a.tar.gz": true, "a (2).tar.gz": true, ".env": true}
	if a, b := free("a.tar.gz", func(s string) bool { return busy[s] }), free(".env", func(s string) bool { return busy[s] }); a != "a (3).tar.gz" || b != ".env (2)" {
		t.Errorf("%q %q", a, b)
	}
}

func TestLookingAround(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/index.php", "<?php echo 1;")
	x.put(pub+"/img/a.png", "png")
	if err := errors.Join(
		os.Symlink(x.other, x.dir+"/"+pub+"/out"),
		os.Symlink("../../../../veli/secret", x.dir+"/"+pub+"/up"),
		os.Symlink("img", x.dir+"/"+pub+"/pictures"),
		os.Symlink("loop", x.dir+"/"+pub+"/loop"),
		syscall.Mkfifo(x.dir+"/"+pub+"/pipe", 0o644),
		os.WriteFile(x.dir+"/"+pub+"/line\nbreak", nil, 0o600),
	); err != nil {
		t.Fatal(err)
	}
	var f Folder
	if err := x.do("list", In{Path: pub}, &f); err != nil {
		t.Fatal(err)
	}
	by := map[string]File{}
	for _, e := range f.Files {
		by[e.Name] = e
	}
	if !f.Can || !by["out"].Lost || !by["up"].Lost || !by["loop"].Lost || by["out"].To != x.other || !by["pictures"].Dir || by["pictures"].To != "img" || !by["pipe"].Odd || by[Show("line\nbreak")].Mode != "600" {
		t.Fatalf("%+v", by)
	}
	if by["up"].Size != 0 {
		t.Error("the size of a file outside is told")
	}
	// Nothing may be read through a link that leads out, and a pipe must not let anybody wait.
	for _, p := range []string{"out/secret", "up", "loop", "pipe"} {
		x.no("", "read", In{Path: pub + "/" + p})
		x.no("", "write", In{Path: pub + "/" + p, Text: "x"})
		if _, _, err := x.c.Get(t.Context(), "files.get", url.Values{"path": {pub + "/" + p}}); err == nil {
			t.Errorf("%s was sent", p)
		}
	}
	x.no("", "list", In{Path: pub + "/out"})
	x.no("", "tree", In{Path: pub + "/out"})
	var tree []Branch
	if err := x.do("tree", In{To: pub + "/img"}, &tree); err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || tree[0].Name != "sites" || !tree[0].Open || !tree[0].Under[0].Under[0].Under[0].Here || len(tree[0].Under[0].Under[0].Under) != 1 {
		t.Errorf("%+v", tree)
	}
	var i Info
	if err := x.do("info", In{Path: "sites/shop.com"}, &i); err != nil || i.Can || i.Folder != "sites" || !i.Dir {
		t.Errorf("%+v %v", i, err)
	}
	var s Size
	if err := x.do("size", In{Path: "sites"}, &s); err != nil || s.Files != 8 || s.Folders != 4 {
		t.Errorf("%+v %v", s, err)
	}
	x.alone()
}

func TestFind(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/wp-config.php", "<?php\n// nothing\ndefine('DB_NAME', 'dükkan');\n")
	x.put(pub+"/İletişim.html", "<p>Merhaba</p>")
	x.put(pub+"/big.bin", "\x00DB_NAME")
	if err := os.Symlink(x.other, x.dir+"/"+pub+"/out"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, text, want string
		line             int
	}{{"config", "", pub + "/wp-config.php", 0}, {"*.PHP", "", pub + "/wp-config.php", 0}, {"iletisim", "", "", 0}, {"iletişim", "", pub + "/İletişim.html", 0}, {"", "db_name", pub + "/wp-config.php", 3}, {"", "neighbour", "", 0}, {"secret", "", "", 0}, {"*.html", "merhaba", pub + "/İletişim.html", 1}} {
		var h Hits
		if err := x.do("find", In{Path: "sites", Name: c.name, Text: c.text}, &h); err != nil {
			t.Fatal(err)
		}
		if c.want == "" && len(h.Hits) != 0 || c.want != "" && (len(h.Hits) != 1 || h.Hits[0].Path != c.want || h.Hits[0].Line != c.line) {
			t.Errorf("%+v: %+v", c, h.Hits)
		}
	}
	x.no("invalid", "find", In{Path: "sites"})
	x.no("invalid", "find", In{Path: "sites", Name: "[a*"})
}

func TestText(t *testing.T) {
	x := newHouse(t)
	latin := "ba\xfel\xfdk\r\nsat\xfdr\r\n" // Turkish as Windows wrote it
	x.put(pub+"/old.txt", latin)
	if err := os.Chmod(x.dir+"/"+pub+"/old.txt", 0o640); err != nil {
		t.Fatal(err)
	}
	var f Text
	if err := x.do("read", In{Path: pub + "/old.txt"}, &f); err != nil {
		t.Fatal(err)
	}
	if f.Text != "başlık\nsatır\n" || f.Charset != "windows-1254" || f.Lines != "crlf" {
		t.Fatalf("%+v", f)
	}
	w := In{Path: pub + "/old.txt", Text: f.Text, Charset: f.Charset, Lines: f.Lines, Mark: f.Mark}
	x.ok("write", w)
	if st, err := os.Stat(x.dir + "/" + pub + "/old.txt"); err != nil || x.text(pub+"/old.txt") != latin || st.Mode().Perm() != 0o640 {
		t.Errorf("%q %v", x.text(pub+"/old.txt"), st.Mode())
	}
	w.Text += "日本"
	x.no("invalid", "write", w)
	w.Text = f.Text
	x.put(pub+"/old.txt", "somebody else")
	x.no("changed", "write", w)
	_ = os.Remove(x.dir + "/" + pub + "/old.txt")
	x.no("changed", "write", w)
	x.ok("write", In{Path: pub + "/new.txt", Mark: "new"})
	x.no("exists", "write", In{Path: pub + "/new.txt", Mark: "new"})
	for _, raw := range []string{"\xef\xbb\xbfbom", "\xff\xfeh\x00i\x00", "\xfe\xff\x00h\x00i"} {
		x.put(pub+"/new.txt", raw)
		if err := x.do("read", In{Path: pub + "/new.txt"}, &f); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		x.ok("write", In{Path: pub + "/new.txt", Text: f.Text, Charset: f.Charset, Mark: f.Mark})
		if got := x.text(pub + "/new.txt"); got != raw {
			t.Errorf("%q became %q", raw, got)
		}
	}
	x.put(pub+"/bin", "a\x00b")
	x.no("conflict", "read", In{Path: pub + "/bin"})
	x.put(pub+"/huge", strings.Repeat("x", MaxEdit+1))
	x.no("conflict", "read", In{Path: pub + "/huge"})
	x.no("grammar", "write", In{Path: pub + "/a.json", Text: "{\n\"a\": 1,\n}", Check: true})
	x.ok("write", In{Path: pub + "/a.json", Text: "{}", Check: true})
	x.no("conflict", "write", In{Path: pub + "/big", Text: strings.Repeat("x", 2000), Most: 100})

	// A link stays a link, and what it leads to changes.
	if err := os.Symlink("a.json", x.dir+"/"+pub+"/link.json"); err != nil {
		t.Fatal(err)
	}
	x.ok("write", In{Path: pub + "/link.json", Text: "[]"})
	if to, err := os.Readlink(x.dir + "/" + pub + "/link.json"); to != "a.json" || err != nil || x.text(pub+"/a.json") != "[]" {
		t.Errorf("%q %v", to, err)
	}
}

func TestCopyAndMove(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/a/one.txt", "1")
	x.put(pub+"/a/deep/two.sh", "2")
	x.put(pub+"/b/one.txt", "other")
	if err := errors.Join(os.Chmod(x.dir+"/"+pub+"/a/deep/two.sh", 0o755), os.Symlink(x.other+"/secret", x.dir+"/"+pub+"/a/link"), syscall.Mkfifo(x.dir+"/"+pub+"/a/pipe", 0o644)); err != nil {
		t.Fatal(err)
	}
	// A copy keeps links as links and leaves the pipe out.
	d := x.ok("copy", In{Paths: []string{pub + "/a"}, To: pub + "/b"})
	st, err := os.Lstat(x.dir + "/" + pub + "/b/a/link")
	if d.Out != 1 || err != nil || st.Mode().Type() != fs.ModeSymlink || x.text(pub+"/b/a/deep/two.sh") != "2" || x.has(pub+"/b/a/pipe") {
		t.Fatalf("%+v %v", d, err)
	}
	if st, _ := os.Stat(x.dir + "/" + pub + "/b/a/deep/two.sh"); st.Mode().Perm() != 0o755 {
		t.Error("the rights are lost")
	}
	x.no("exists", "copy", In{Paths: []string{pub + "/a"}, To: pub + "/b"})
	x.no("conflict", "copy", In{Paths: []string{pub}, To: pub + "/b"})
	x.no("conflict", "copy", In{Path: pub + "/a", To: pub + "/a/deep/x"})
	if d := x.ok("copy", In{Paths: []string{pub + "/a/one.txt"}, To: pub + "/a", Exists: "both"}); d.Names[0] != pub+"/a/one (2).txt" {
		t.Errorf("%+v", d)
	}
	// Two folders of the same name become one: replace or skip decides about the files.
	x.put(pub+"/c/b/one.txt", "third")
	x.put(pub+"/c/b/more", "more")
	x.ok("copy", In{Paths: []string{pub + "/c/b"}, To: pub, Exists: "skip"})
	if x.text(pub+"/b/one.txt") != "other" || x.text(pub+"/b/more") != "more" {
		t.Error("skip")
	}
	x.ok("move", In{Paths: []string{pub + "/c/b"}, To: pub, Exists: "replace"})
	if x.text(pub+"/b/one.txt") != "third" || x.has(pub+"/c/b") {
		t.Error("replace")
	}
	// The frame of the account stays.
	for _, p := range []string{"sites", ".", "sites/shop.com", ".trash"} {
		x.no("conflict", "move", In{Path: p, To: "sites/x"})
		x.no("conflict", "remove", In{Paths: []string{p}})
	}
	x.put("sites/loose/f", "")
	x.no("conflict", "move", In{Path: "sites/loose", To: "sites/y"})
	x.ok("move", In{Path: "sites/loose", To: "sites/y", Keep: []string{"shop.com"}})
	x.no("conflict", "move", In{Path: pub + "/a", To: pub + "/a/deep/x"})
	x.no("exists", "move", In{Path: pub + "/a", To: pub + "/b"})
	// Through a link that leads out nothing goes in or comes out.
	if err := os.Symlink(x.other, x.dir+"/"+pub+"/out"); err != nil {
		t.Fatal(err)
	}
	x.no("", "copy", In{Paths: []string{pub + "/a"}, To: pub + "/out"})
	x.no("", "move", In{Paths: []string{pub + "/a"}, To: pub + "/out"})
	x.no("", "copy", In{Paths: []string{pub + "/out/secret"}, To: pub})
	x.no("", "move", In{Paths: []string{pub + "/out/secret"}, To: pub})
	x.no("", "mkdir", In{Path: pub + "/out/new"})
	x.no("", "remove", In{Paths: []string{pub + "/out/secret"}, Forever: true})
	// A folder that would be copied into itself by way of a link ends.
	if err := os.Symlink("../b", x.dir+"/"+pub+"/c/self"); err != nil {
		t.Fatal(err)
	}
	x.ok("copy", In{Path: pub + "/b", To: pub + "/c/self/again"})
	if x.text(pub+"/b/again/one.txt") != "third" || x.has(pub+"/b/again/again") {
		t.Error("a folder went into itself")
	}
	x.alone()
}

func TestLimits(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/a/big", strings.Repeat("x", 300_000))
	x.no("conflict", "copy", In{Path: pub + "/a", To: pub + "/b", Most: 100_000})
	if x.has(pub + "/b") {
		t.Error("half a copy stayed")
	}
	x.ok("copy", In{Path: pub + "/a", To: pub + "/b", Most: 1_000_000})
	// A file that is mostly a hole says 1 TB and takes nothing. The copy is the same.
	f, err := os.Create(x.dir + "/" + pub + "/hole")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(f.Truncate(1<<40), f.Close()); err != nil {
		t.Skip("no files with holes here")
	}
	if st, _ := os.Stat(x.dir + "/" + pub + "/hole"); taken(st) > 1<<20 {
		t.Skip("holes take space here")
	}
	if holes {
		x.ok("copy", In{Path: pub + "/hole", To: pub + "/hole2", Most: 1_000_000})
		if st, _ := os.Stat(x.dir + "/" + pub + "/hole2"); st.Size() != 1<<40 || taken(st) > 1<<20 {
			t.Errorf("%d %d", st.Size(), taken(st))
		}
	}
	// Work on it can be stopped.
	ctx, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	began := time.Now()
	if err := x.c.Call(ctx, "files.pack", In{Paths: []string{pub + "/hole"}, To: pub + "/hole.zip"}, nil, nil); err == nil || time.Since(began) > 10*time.Second {
		t.Errorf("%v after %s", err, time.Since(began))
	}
	for range 100 {
		if len(leftovers(x.dir)) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("left behind: %q", leftovers(x.dir))
}

func leftovers(dir string) (out []string) {
	_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error {
		if strings.HasPrefix(path.Base(p), ".new-") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestBin(t *testing.T) {
	x := newHouse(t)
	odd := "a\nb"
	x.put(pub+"/"+odd, "odd")
	x.put(pub+"/dir/f", "f")
	ids := x.ok("remove", In{Paths: []string{pub + "/" + Show(odd), pub + "/dir"}}).Names
	if x.has(pub+"/"+odd) || x.has(pub+"/dir") {
		t.Fatal("still there")
	}
	if len(ids) != 2 || !x.has(Bin+"/"+ids[1]+"/f") {
		t.Fatalf("the names in the bin: %q", ids)
	}
	var all []Gone
	if err := x.do("bin", In{}, &all); err != nil || len(all) != 2 {
		t.Fatalf("%+v %v", all, err)
	}
	for _, g := range all {
		if g.From != pub || time.Since(time.Unix(g.At, 0)) > time.Minute {
			t.Errorf("%+v", g)
		}
		x.ok("restore", In{Paths: []string{g.ID}})
	}
	if x.text(pub+"/"+odd) != "odd" || x.text(pub+"/dir/f") != "f" {
		t.Error("not as before")
	}
	// A name that is taken again asks.
	x.ok("remove", In{Paths: []string{pub + "/dir/f"}})
	x.put(pub+"/dir/f", "new")
	_ = x.do("bin", In{}, &all)
	x.no("exists", "restore", In{Paths: []string{all[0].ID}})
	if d := x.ok("restore", In{Paths: []string{all[0].ID}, Exists: "both"}); d.Names[0] != pub+"/dir/f (2)" {
		t.Errorf("%+v", d)
	}
	// The place something came from may have been changed to one outside.
	x.ok("remove", In{Paths: []string{pub + "/dir"}})
	_ = x.do("bin", In{}, &all)
	mark := x.dir + "/.trash/" + all[0].ID + ".from"
	if err := errors.Join(os.Remove(mark), os.Symlink("../../veli/dir", mark)); err != nil {
		t.Fatal(err)
	}
	x.ok("restore", In{Paths: []string{all[0].ID}})
	x.alone()
	x.ok("empty", In{Paths: []string{"../sites", "x/../../sites"}}) // means things in the bin, and there are none
	if !x.has(pub) {
		t.Fatal("the websites are gone")
	}
	for _, id := range []string{"..", ".parts", ".", "sites/shop.com", "a.from"} {
		x.no("", "restore", In{Paths: []string{id}})
		x.no("", "empty", In{Paths: []string{id}})
	}
	// Old things leave by themselves, others stay.
	x.put(".trash/20200101-000000-aaaa", "old")
	x.put(".trash/.parts/aaaaaaaaaa", "half")
	old := time.Now().AddDate(0, 0, -5)
	_ = os.Chtimes(x.dir+"/.trash/.parts/aaaaaaaaaa", old, old)
	x.put(pub+"/young", "")
	x.ok("remove", In{Paths: []string{pub + "/young"}})
	x.ok("sweep", In{Days: 30})
	if x.has(".trash/20200101-000000-aaaa") || x.has(".trash/.parts/aaaaaaaaaa") {
		t.Error("old things stayed")
	}
	if _ = x.do("bin", In{}, &all); len(all) != 1 {
		t.Errorf("%+v", all)
	}
	x.ok("empty", In{})
	if _ = x.do("bin", In{}, &all); len(all) != 0 {
		t.Errorf("%+v", all)
	}
	if slices.Contains(x.list("."), ".trash") {
		t.Error("the bin is shown as a folder")
	}
}

func TestDeletingForGood(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/x/f", "")
	at := x.dir + "/" + pub + "/x"
	if err := errors.Join(os.Symlink(x.other, at+"/out"), os.Mkdir(at+"/shut", 0o700), os.WriteFile(at+"/shut/f", nil, 0o600), os.Chmod(at+"/shut", 0)); err != nil {
		t.Fatal(err)
	}
	// Deeper than anybody nests by hand.
	r, err := os.OpenRoot(at)
	if err != nil {
		t.Fatal(err)
	}
	for range maxDepth + 50 {
		if err := r.Mkdir("d", 0o755); err != nil {
			t.Fatal(err)
		}
		next, err := r.OpenRoot("d")
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		r = next
	}
	_ = r.Close()
	x.no("conflict", "copy", In{Path: pub + "/x", To: pub + "/y"})
	if x.has(pub + "/y") {
		t.Error("half a copy stayed")
	}
	x.ok("remove", In{Paths: []string{pub + "/x"}, Forever: true})
	if x.has(pub + "/x") {
		t.Error("still there")
	}
	x.alone()
}

func TestRights(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/a/f", "")
	at := x.dir + "/" + pub
	if err := errors.Join(os.Chmod(at+"/a/f", 0o777), os.Symlink(x.other+"/secret", at+"/a/out"), os.Chmod(x.other+"/secret", 0o600)); err != nil {
		t.Fatal(err)
	}
	x.ok("chmod", In{Paths: []string{pub + "/a"}, Mode: "644", Deep: true})
	a, _ := os.Stat(at + "/a")
	f, _ := os.Stat(at + "/a/f")
	o, _ := os.Stat(x.other + "/secret")
	if a.Mode().Perm() != 0o755 || f.Mode().Perm() != 0o644 || o.Mode().Perm() != 0o600 {
		t.Errorf("%v %v %v", a.Mode(), f.Mode(), o.Mode())
	}
	x.ok("chmod", In{Path: pub + "/a/f", Mode: "600"})
	for _, m := range []string{"4755", "888", "", "7", "-1", "rwx"} {
		x.no("invalid", "chmod", In{Path: pub + "/a/f", Mode: m})
	}
	x.no("", "chmod", In{Path: pub + "/a/out", Mode: "666"})
	x.no("conflict", "chmod", In{Path: "sites", Mode: "777", Deep: true})

	// 755 for a folder opens the folders in it. A picture does not become a program, but one stays one.
	x.put(pub+"/a/b/bild.png", "")
	x.put(pub+"/a/b/run.sh", "")
	if err := os.Chmod(at+"/a/b/run.sh", 0o700); err != nil {
		t.Fatal(err)
	}
	rights := func(want string) {
		t.Helper()
		got := ""
		for _, n := range []string{"a", "a/b", "a/b/bild.png", "a/b/run.sh"} {
			st, err := os.Stat(at + "/" + n)
			if err != nil {
				t.Fatal(err)
			}
			got += octal(st.Mode()) + " "
		}
		if got != want {
			t.Errorf("the rights are %s, not %s", got, want)
		}
	}
	x.ok("chmod", In{Path: pub + "/a", Mode: "755", Deep: true})
	rights("755 755 644 755 ")
	x.ok("chmod", In{Path: pub + "/a", Mode: "700", Deep: true})
	rights("700 700 600 700 ")
	x.ok("chmod", In{Path: pub + "/a", Mode: "755", Deep: true, Kind: "files"}) // who asks for it gets it
	rights("700 700 755 755 ")
}

// An archive that somebody added to holds a name twice. The later one counts, and what lay there before is asked about.
func TestNameTwice(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/a.tar.gz", tarOf(item{name: "x/f", text: "old"}, item{name: "/x/f", text: "new"}, item{name: "end", text: "end"}))
	x.ok("unpack", In{Path: pub + "/a.tar.gz", To: pub + "/to"})
	if got := x.text(pub+"/to/x/f") + x.text(pub+"/to/end"); got != "newend" {
		t.Errorf("unpacked: %q", got)
	}
	x.no("exists", "unpack", In{Path: pub + "/a.tar.gz", To: pub + "/to"})
	x.ok("unpack", In{Path: pub + "/a.tar.gz", To: pub + "/to2", Exists: "skip"})
	if got := x.text(pub + "/to2/x/f"); got != "old" {
		t.Errorf("with skip the first one counts, not %q", got)
	}
}

func TestPacking(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/a/ü.txt", "merhaba")
	x.put(pub+"/a/run.sh", "#!/bin/sh")
	x.put(pub+"/a/odd\nname", "odd")
	at := x.dir + "/" + pub + "/a"
	if err := errors.Join(os.Chmod(at+"/run.sh", 0o755), os.Symlink("ü.txt", at+"/link"), os.Symlink(x.other+"/secret", at+"/out"), syscall.Mkfifo(at+"/pipe", 0o600), os.Mkdir(at+"/empty", 0o755)); err != nil {
		t.Fatal(err)
	}
	for _, kind := range packs() {
		t.Run(kind, func(t *testing.T) {
			d := x.ok("pack", In{Paths: []string{pub + "/a"}, To: pub + "/" + strings.ReplaceAll(kind, ".", "-"), Kind: kind})
			if d.Out != 1 || !strings.HasSuffix(d.Names[0], "."+kind) {
				t.Fatalf("%+v", d)
			}
			var p Peek
			if err := x.do("peek", In{Path: d.Names[0]}, &p); err != nil || p.Count != 5 || p.Folders != 2 || p.More {
				t.Fatalf("%+v %v", p, err)
			}
			to := pub + "/un-" + strings.ReplaceAll(kind, ".", "-")
			got := x.ok("unpack", In{Path: d.Names[0], To: to})
			if got.Out != 1 || x.text(to+"/a/ü.txt") != "merhaba" || x.text(to+"/a/odd\nname") != "odd" || x.text(to+"/a/link") != "merhaba" || x.has(to+"/a/out") || !x.has(to+"/a/empty") {
				t.Errorf("%+v %q", got, x.list(to+"/a"))
			}
			if st, _ := os.Stat(x.dir + "/" + to + "/a/run.sh"); st.Mode().Perm() != 0o755 {
				t.Errorf("%v", st.Mode())
			}
			x.no("exists", "unpack", In{Path: d.Names[0], To: to})
			x.put(to+"/a/ü.txt", "mine")
			x.ok("unpack", In{Path: d.Names[0], To: to, Exists: "skip"})
			if x.text(to+"/a/ü.txt") != "mine" {
				t.Error("skip")
			}
			x.ok("unpack", In{Path: d.Names[0], To: to, Exists: "both", Paths: []string{"a/ü.txt"}})
			if x.text(to+"/a/ü (2).txt") != "merhaba" || x.has(to+"/a/run (2).sh") {
				t.Error("both")
			}
			x.ok("unpack", In{Path: d.Names[0], To: to, Exists: "replace"})
			if x.text(to+"/a/ü.txt") != "merhaba" {
				t.Error("replace")
			}
			x.no("conflict", "unpack", In{Path: d.Names[0], To: to + "2", Most: 5000})
		})
	}
	x.alone()
}

type item struct {
	name, text, link string
	kind             byte
	mode             int64
}

func tarOf(items ...item) string {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, i := range items {
		h := &tar.Header{Name: i.name, Typeflag: i.kind, Linkname: i.link, Mode: i.mode, Size: int64(len(i.text))}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if err := w.WriteHeader(h); err != nil {
			panic(err)
		}
		_, _ = io.WriteString(w, i.text)
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		panic(err)
	}
	return b.String()
}

func TestHostileArchives(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/keep", "mine")
	x.put(pub+"/evil.tar.gz", tarOf(
		item{name: "../../../../veli/secret", text: "up"},
		item{name: "/etc/passwd", text: "absolute"},
		item{name: "a", kind: tar.TypeSymlink, link: "../../../../../veli"},
		item{name: "a/in", text: "through"},
		item{name: "abs", kind: tar.TypeSymlink, link: "/etc"},
		item{name: "keep", kind: tar.TypeSymlink, link: "../keep"},
		item{name: "hard", kind: tar.TypeLink, link: "../keep"},
		item{name: "null", kind: tar.TypeChar},
		item{name: "fifo", kind: tar.TypeFifo},
		item{name: "root", text: "x", mode: 0o6777},
		item{name: "x/y/good", kind: tar.TypeSymlink, link: "../../root"},
		item{name: "x/y/around", kind: tar.TypeSymlink, link: "z/../../.."},
		item{name: "x/y/z", kind: tar.TypeSymlink, link: "../../x"},
		item{name: "x/y/z/w", kind: tar.TypeSymlink, link: "../../../root"},
		item{name: "line\nbreak", text: "l"},
	))
	d := x.ok("unpack", In{Path: pub + "/evil.tar.gz", To: pub + "/to"})
	x.alone()
	to := pub + "/to"
	if x.text(to+"/veli/secret") != "up" || x.text(to+"/etc/passwd") != "absolute" || x.text(to+"/a/in") != "through" || x.text(pub+"/keep") != "mine" {
		t.Error("something went elsewhere")
	}
	for _, n := range []string{"abs", "keep", "hard", "null", "fifo", "x/y/around"} {
		if x.has(to + "/" + n) {
			t.Errorf("%s is there", n)
		}
	}
	if st, _ := os.Stat(x.dir + "/" + to + "/root"); st.Mode() != 0o755 {
		t.Errorf("%v", st.Mode())
	}
	if st, err := os.Stat(x.dir + "/" + to + "/x/y/good"); err != nil || st.Size() != 1 {
		t.Error("a good link is missing")
	}
	if d.Out < 7 {
		t.Errorf("%+v", d)
	}
	_ = filepath.WalkDir(x.dir+"/"+to, func(p string, e fs.DirEntry, _ error) error {
		if e.Type() == fs.ModeSymlink {
			if real, err := filepath.EvalSymlinks(p); err == nil {
				top, _ := filepath.EvalSymlinks(x.dir + "/" + to)
				if !strings.HasPrefix(real+"/", top+"/") {
					t.Errorf("%s leads to %s", p, real)
				}
			}
		}
		return nil
	})

	// The folder to unpack in may be a link out.
	if err := os.Symlink(x.other, x.dir+"/"+pub+"/out"); err != nil {
		t.Fatal(err)
	}
	x.no("", "unpack", In{Path: pub + "/evil.tar.gz", To: pub + "/out"})
	x.no("", "pack", In{Paths: []string{pub + "/keep"}, To: pub + "/out/x.zip"})
	x.alone()

	// A bomb: some kilobytes that become a quarter of a gigabyte.
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("zeros")
	_, _ = io.CopyN(w, nothing{}, 1<<28)
	_ = z.Close()
	x.put(pub+"/bomb.zip", b.String())
	x.no("conflict", "unpack", In{Path: pub + "/bomb.zip", To: pub + "/boom", Most: 10 << 20})
	if x.has(pub + "/boom/zeros") {
		t.Error("the bomb went off")
	}
	// One that lies about its size is stopped while it is written.
	raw := b.Bytes()
	for i := range len(raw) - 4 {
		if raw[i] == 0 && raw[i+1] == 0 && raw[i+2] == 0 && raw[i+3] == 0x10 {
			raw[i+3], raw[i] = 0, 9
		}
	}
	x.put(pub+"/liar.zip", string(raw))
	x.no("", "unpack", In{Path: pub + "/liar.zip", To: pub + "/boom2", Most: 10 << 20})
	if got := leftovers(x.dir); len(got) != 0 {
		t.Errorf("%q", got)
	}
	for name, raw := range map[string]string{"a.zip": "PK\x03\x04nothing", "a.tar.gz": "\x1f\x8bnothing", "a.tar": strings.Repeat("x", 2000), "a.tar.bz2": "BZh9nothing"} {
		x.put(pub+"/"+name, raw)
		x.no("conflict", "peek", In{Path: pub + "/" + name})
		x.no("conflict", "unpack", In{Path: pub + "/" + name, To: pub + "/broken"})
	}
	x.no("conflict", "unpack", In{Path: pub + "/keep", To: pub + "/broken"})
}

func TestTransfers(t *testing.T) {
	x := newHouse(t)
	send := func(op string, q url.Values, body string) (Done, error) {
		var d Done
		return d, x.c.Send(t.Context(), op, q, strings.NewReader(body), &d)
	}
	if _, err := send("files.put", url.Values{"path": {pub + "/new/dir/f.txt"}}, "hello"); err != nil || x.text(pub+"/new/dir/f.txt") != "hello" {
		t.Fatal(err)
	}
	if _, err := send("files.put", url.Values{"path": {pub + "/new/dir/f.txt"}}, "again"); core.AsError(err).Code != "exists" {
		t.Error(err)
	}
	if err := os.Chmod(x.dir+"/"+pub+"/new/dir/f.txt", 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := send("files.put", url.Values{"path": {pub + "/new/dir/f.txt"}, "exists": {"replace"}}, "again"); err != nil || x.text(pub+"/new/dir/f.txt") != "again" {
		t.Error(err)
	}
	if st, _ := os.Stat(x.dir + "/" + pub + "/new/dir/f.txt"); st.Mode().Perm() != 0o600 {
		t.Error("the new version has other rights")
	}
	if _, err := send("files.put", url.Values{"path": {pub + "/x"}, "most": {"10"}}, strings.Repeat("x", 100)); core.AsError(err).Status != 409 || x.has(pub+"/x") {
		t.Error(err)
	}
	if err := os.Symlink(x.other, x.dir+"/"+pub+"/out"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{pub + "/out/f", pub + "/out/new/f", "../veli/f"} {
		_, _ = send("files.put", url.Values{"path": {p}}, "x")
	}
	x.alone()

	// In parts, with a break in between.
	id := url.Values{"id": {"abcdef0123456789"}, "size": {"10"}}
	part := func(at, body string) (Have, error) {
		var h Have
		q := url.Values{"at": {at}}
		for k, v := range id {
			q[k] = v
		}
		return h, x.c.Send(t.Context(), "files.part", q, strings.NewReader(body), &h)
	}
	if _, err := part("0", "0123"); err != nil {
		t.Fatal(err)
	}
	if _, err := part("7", "789"); core.AsError(err).Code != "offset" {
		t.Error(err)
	}
	x.no("offset", "finish", In{Name: "abcdef0123456789", Size: 10, Path: pub + "/whole"})
	var h Have
	if err := x.do("have", In{Name: "abcdef0123456789"}, &h); err != nil || h.Have != 4 {
		t.Fatalf("%+v %v", h, err)
	}
	if _, err := part("4", "456789"); err != nil {
		t.Fatal(err)
	}
	if d := x.ok("finish", In{Name: "abcdef0123456789", Size: 10, Path: pub + "/up/whole"}); d.Names[0] != pub+"/up/whole" || x.text(pub+"/up/whole") != "0123456789" {
		t.Errorf("%+v", d)
	}
	for _, bad := range []string{"../../sites", "", "a/b/c/d/e/f", ".parts"} {
		x.no("not_found", "have", In{Name: bad})
		x.no("not_found", "drop", In{Name: bad})
	}

	// A piece of a file.
	body, head, err := x.c.Get(t.Context(), "files.get", url.Values{"path": {pub + "/up/whole"}, "at": {"3"}, "n": {"4"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(body)
	_ = body.Close()
	if string(b) != "3456" || head.Get("X-Size") != "10" {
		t.Errorf("%q %v", b, head)
	}

	// From one home into another, as an archive that is never stored.
	y := newHouse(t)
	x.put(pub+"/new/deep/g", "g")
	for _, exists := range []string{"replace", "both"} {
		body, _, err = x.c.Get(t.Context(), "files.all", url.Values{"path": {pub + "/new", pub + "/up/whole"}, "kind": {"tar"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := y.c.Send(t.Context(), "files.take", url.Values{"to": {pub}, "exists": {exists}}, body, nil); err != nil {
			t.Fatal(err)
		}
		_ = body.Close()
	}
	if y.text(pub+"/new/deep/g") != "g" || y.text(pub+"/new (2)/deep/g") != "g" || y.text(pub+"/whole (2)") != "0123456789" {
		t.Errorf("%q", y.list(pub))
	}
	if err := y.c.Send(t.Context(), "files.take", url.Values{"to": {pub}}, strings.NewReader("this is no archive, whatever it says about itself"+strings.Repeat("x", 600)), nil); core.AsError(err).Status != 409 {
		t.Error(err)
	}
}

func TestFetch(t *testing.T) {
	x := newHouse(t)
	mux := http.NewServeMux()
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	mux.HandleFunc("/file.zip", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "zip") })
	mux.HandleFunc("/named", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="../../../.htaccess"`)
		_, _ = io.WriteString(w, "x")
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/", http.StatusFound)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.CopyN(w, nothing{}, 5<<20)
	})
	mux.HandleFunc("/gone", http.NotFound)
	// This machine itself is never a place to load from, by number or by name.
	for _, u := range []string{s.URL + "/file.zip", strings.Replace(s.URL, "127.0.0.1", "localhost", 1) + "/file.zip", "https://[::1]/", "https://169.254.169.254/latest", "https://10.0.0.1/", "https://[::ffff:127.0.0.1]/", "https://0.0.0.0/", "http://example.com/", "file:///etc/passwd", "https://user:pw@example.com/", ""} {
		x.no("invalid", "fetch", In{URL: u, To: pub})
	}
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	x.reach, x.trust = func(netip.Addr) bool { return true }, &tls.Config{RootCAs: pool}
	if d := x.ok("fetch", In{URL: s.URL + "/file.zip", To: pub}); d.Names[0] != pub+"/file.zip" || x.text(pub+"/file.zip") != "zip" {
		t.Errorf("%+v", d)
	}
	x.no("exists", "fetch", In{URL: s.URL + "/file.zip", To: pub})
	if d := x.ok("fetch", In{URL: s.URL + "/named", To: pub}); d.Names[0] != pub+"/htaccess" {
		t.Errorf("%+v", d)
	}
	x.no("invalid", "fetch", In{URL: s.URL + "/away", To: pub})
	x.no("invalid", "fetch", In{URL: s.URL + "/gone", To: pub})
	x.no("conflict", "fetch", In{URL: s.URL + "/big", To: pub, Most: 1 << 20})
	if x.has(pub+"/big") || len(leftovers(x.dir)) != 0 {
		t.Error("something stayed")
	}
}

// TestRace changes a folder into a link and back while files go in and out through it.
func TestRace(t *testing.T) {
	x := newHouse(t)
	at := x.dir + "/" + pub
	x.put(pub+"/real/f", "mine")
	x.put(pub+"/src/f2", "mine")
	if err := os.Symlink(x.other, at+"/trap"); err != nil {
		t.Fatal(err)
	}
	end := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-end:
				return
			default:
				_ = os.Rename(at+"/real", at+"/d")
				_ = os.Rename(at+"/d", at+"/real")
				_ = os.Rename(at+"/trap", at+"/d")
				_ = os.Rename(at+"/d", at+"/trap")
			}
		}
	}()
	until := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(until) {
		_ = x.do("write", In{Path: pub + "/d/secret", Text: "pwned"}, nil)
		_ = x.do("copy", In{Path: pub + "/src", To: pub + "/d/src", Exists: "replace"}, nil)
		_ = x.do("chmod", In{Path: pub + "/d", Mode: "777", Deep: true}, nil)
		_ = x.do("remove", In{Paths: []string{pub + "/d/secret"}, Forever: true}, nil)
		var f Text
		if x.do("read", In{Path: pub + "/d/secret"}, &f) == nil && f.Text == "the neighbour" {
			t.Fatal("read through the trap")
		}
	}
	close(end)
	<-done
	x.alone()
}

// What the virus scan locked up belongs to root and has its own page. Here it is not there.
func TestLocked(t *testing.T) {
	x := newHouse(t)
	x.put(locked+"/bad.php", "<?php evil")
	if all := x.list("."); !slices.Equal(all, []string{"sites"}) {
		t.Errorf("shown: %q", all)
	}
	var b []Branch
	if err := x.do("tree", In{Path: "."}, &b); err != nil || len(b) != 1 {
		t.Errorf("%+v %v", b, err)
	}
	var hits Hits
	if err := x.do("find", In{Path: ".", Name: "bad"}, &hits); err != nil || len(hits.Hits) > 0 {
		t.Errorf("%+v %v", hits, err)
	}
	x.no("conflict", "remove", In{Paths: []string{locked + "/bad.php"}})
	x.no("conflict", "move", In{Path: locked + "/bad.php", To: pub + "/bad.php"})
	for _, p := range []string{Bin, locked, locked + "/x"} {
		for op, in := range map[string]In{"copy": {Paths: []string{p}, To: pub}, "move": {Paths: []string{p}, To: pub}, "pack": {Paths: []string{p}, To: pub + "/x.zip"}} {
			x.no("conflict", op, in)
		}
		x.no("conflict", "copy", In{Path: p, To: pub + "/y"})
	}
}

// Before an upload the names that are taken can be asked for, those of a whole folder too.
func TestClash(t *testing.T) {
	x := newHouse(t)
	x.put(pub+"/a.txt", "")
	x.put(pub+"/css/b.css", "")
	var out []string
	in := In{Paths: []string{"a.txt", "css/b.css", "css/c.css", "b.css"}, To: pub}
	if err := x.do("clash", in, &out); err != nil || !slices.Equal(out, []string{"a.txt"}) {
		t.Errorf("%q %v", out, err)
	}
	in.Deep = true
	if err := x.do("clash", in, &out); err != nil || !slices.Equal(out, []string{"a.txt", "css/b.css"}) {
		t.Errorf("%q %v", out, err)
	}
	in.Paths = []string{"../../../../veli/secret"}
	if err := x.do("clash", in, &out); err != nil || len(out) > 0 {
		t.Errorf("the neighbour: %q %v", out, err)
	}
}
