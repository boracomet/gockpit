package pictures

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func photo(w, h int) image.Image {
	r := rand.New(rand.NewPCG(1, 2))
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = byte(r.IntN(256))
	}
	return m
}

func asJPEG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func asPNG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// after puts something behind the first n bytes.
func after(b []byte, n int, x []byte) []byte {
	return append(append(append([]byte{}, b[:n]...), x...), b[n:]...)
}

func chunk(kind string, d []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(d)))
	b = append(append(b, kind...), d...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func notes(turn uint16, o binary.AppendByteOrder, name string) []byte {
	d := append([]byte("Exif\x00\x00"), name...)
	d = o.AppendUint16(d, 42)
	d = o.AppendUint32(d, 8)
	d = o.AppendUint16(d, 1)
	d = o.AppendUint16(o.AppendUint16(d, 0x0112), 3)
	d = o.AppendUint32(d, 1)
	d = o.AppendUint16(o.AppendUint16(d, turn), 0)
	return append(binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(d)+2)), d...)
}

func TestHead(t *testing.T) {
	jpg, pic := asJPEG(t, photo(60, 40)), asPNG(t, photo(60, 40))
	list := image.NewPaletted(image.Rect(0, 0, 9, 7), color.Palette{color.Black, color.White})
	huge := append([]byte(nil), pic...)
	copy(huge[16:], []byte{0x7f, 0xff, 0xff, 0xff, 0x7f, 0xff, 0xff, 0xff})
	cmyk := append([]byte{0xff, 0xd8, 0xff, 0xc0, 0, 20, 8, 0, 40, 0, 60, 4}, make([]byte, 12)...)
	for _, x := range []struct {
		name string
		b    []byte
		want head
	}{
		{"JPEG", jpg, head{wide: 60, high: 40}},
		{"PNG", pic, head{png: true, wide: 60, high: 40}},
		{"PNG with few colours", asPNG(t, list), head{png: true, wide: 9, high: 7, colours: true}},
		{"moving PNG", after(pic, 33, chunk("acTL", make([]byte, 8))), head{png: true, wide: 60, high: 40, odd: true}},
		{"turned", after(jpg, 2, notes(6, binary.LittleEndian, "II")), head{wide: 60, high: 40, odd: true}},
		{"turned, the other way to write it", after(jpg, 2, notes(8, binary.BigEndian, "MM")), head{wide: 60, high: 40, odd: true}},
		{"upright", after(jpg, 2, notes(1, binary.BigEndian, "MM")), head{wide: 60, high: 40}},
		{"four colours", cmyk, head{wide: 60, high: 40, odd: true}},
		{"a size nobody can hold", huge, head{png: true, wide: 1<<31 - 1, high: 1<<31 - 1}},
	} {
		h, err := readHead(bytes.NewReader(x.b))
		if err != nil || h != x.want {
			t.Errorf("%s: %+v %v", x.name, h, err)
		}
	}
	h, _ := readHead(bytes.NewReader(huge))
	if encode("webp", h) != nil || encode("avif", h) != nil {
		t.Error("a bomb goes to the programs")
	}
	if encode("avif", head{wide: 4000, high: 3000}) != nil || encode("webp", head{wide: 4000, high: 3000}) == nil || encode("webp", head{wide: 17000, high: 10}) != nil {
		t.Error("limits of size")
	}
	// Cut off or damaged files give an error or a size, never more.
	r := rand.New(rand.NewPCG(3, 4))
	for _, b := range [][]byte{jpg, pic, after(jpg, 2, notes(6, binary.LittleEndian, "II")), cmyk} {
		for i := range min(len(b), 700) {
			_, _ = readHead(bytes.NewReader(b[:i]))
		}
		for range 3000 {
			c := append([]byte(nil), b[:min(len(b), 700)]...)
			for range 1 + r.IntN(6) {
				c[r.IntN(min(len(c), 80))] = byte(r.IntN(256))
			}
			_, _ = readHead(bytes.NewReader(c))
		}
	}
}

// encoders puts programs in place that keep the first bytes of a file: a fifth for WebP, a tenth for AVIF.
func encoders(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	old := Encoders
	Encoders = map[string]string{}
	t.Cleanup(func() { Encoders = old })
	for kind, part := range map[string]string{"webp": "5", "avif": "10"} {
		s := `#!/bin/sh
for a; do case $a in /*) if [ -z "$in" ]; then in=$a; else out=$a; fi;; esac; done
grep -q KAPUTT "$in" && exit 1
grep -q RIESIG "$in" && { cat "$in" "$in" > "$out"; exit; }
head -c $(($(wc -c < "$in") / ` + part + `)) "$in" > "$out"
`
		Encoders[kind] = filepath.Join(dir, kind)
		if err := os.WriteFile(Encoders[kind], []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

type place struct {
	*testing.T
	dir string
}

func (p place) put(name string, b []byte) {
	p.Helper()
	f := filepath.Join(p.dir, "public", name)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		p.Fatal(err)
	}
	if err := os.WriteFile(f, b, 0o644); err != nil {
		p.Fatal(err)
	}
}

func (p place) run(long time.Duration, ruled bool) Result {
	p.Helper()
	r, err := Run(context.Background(), p.dir, "public", long, ruled)
	if err != nil {
		p.Fatal(err)
	}
	if r.Full {
		p.Skip("this disk is full")
	}
	return r
}

func (p place) copies() string {
	var out []string
	_ = filepath.WalkDir(filepath.Join(p.dir, Folder), func(f string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(f) != index {
			n, _ := filepath.Rel(filepath.Join(p.dir, Folder), f)
			out = append(out, n)
		}
		return nil
	})
	return strings.Join(out, " ")
}

func (p place) want(name, want string) {
	p.Helper()
	if got := p.copies(); got != want {
		p.Errorf("%s: %q, want %q", name, got, want)
	}
}

func TestRun(t *testing.T) {
	encoders(t)
	p := place{t, t.TempDir()}
	pic := asJPEG(t, photo(200, 200))
	p.put("a.jpg", pic)
	p.put("alt/ü b.PNG", asPNG(t, photo(60, 60)))
	p.put("alt/klein.jpg", asJPEG(t, photo(8, 8)))
	p.put("alt/text.txt", pic)
	p.put(".gizli/a.jpg", pic)
	p.put("yalan.jpg", bytes.Repeat([]byte("<?php "), 2000))
	p.put("riesig.jpg", append(append([]byte(nil), pic...), "RIESIG"...))
	for _, n := range []string{"soru?.jpg", "satir\n.jpg", "yüzde%41.jpg", `ters\.jpg`, "$1.jpg"} {
		p.put(n, pic)
	}
	r := p.run(0, false)
	if p.want("nothing yet", ""); r.Count != 10 || r.Left != 4 || r.Copies != 0 {
		t.Errorf("%+v", r)
	}
	r = p.run(time.Minute, false)
	p.want("copies", "avif/a.jpg avif/alt/ü b.PNG webp/a.jpg webp/alt/ü b.PNG")
	if r.Copies != 2 || r.Left != 0 || r.Made != 4 || r.After*9 > r.Before || r.Used <= r.After {
		t.Errorf("%+v", r)
	}
	if r = p.run(time.Minute, false); r.Made != 0 || r.Copies != 2 {
		t.Errorf("made again: %+v", r)
	}
	// A copy carries the time of its original.
	a, _ := os.Stat(filepath.Join(p.dir, "public/a.jpg"))
	if c, err := os.Stat(filepath.Join(p.dir, Folder, "webp/a.jpg")); err != nil || !c.ModTime().Equal(a.ModTime()) || c.Mode().Perm() != 0o644 {
		t.Errorf("%v %v", c, err)
	}
	// The original changes, goes, or becomes a link: its copies go at once, before any new one is made.
	p.put("a.jpg", append(pic, 1))
	p.run(0, false)
	p.want("changed", "avif/alt/ü b.PNG webp/alt/ü b.PNG")
	p.run(time.Minute, false)
	p.want("renewed", "avif/a.jpg avif/alt/ü b.PNG webp/a.jpg webp/alt/ü b.PNG")
	if err := os.RemoveAll(filepath.Join(p.dir, "public/alt")); err != nil {
		t.Fatal(err)
	}
	p.run(0, false)
	p.want("gone", "avif/a.jpg webp/a.jpg")
	if _, err := os.Stat(filepath.Join(p.dir, Folder, "avif/alt")); err == nil {
		t.Error("an empty folder stays")
	}
	secret := filepath.Join(t.TempDir(), "secret.jpg")
	if err := os.WriteFile(secret, pic, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"public/a.jpg", Folder + "/webp/fremd.jpg", Folder + "/avif/a.jpg"} {
		_ = os.Remove(filepath.Join(p.dir, n))
		if err := os.Symlink(secret, filepath.Join(p.dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	p.run(time.Minute, false)
	if p.want("links", ""); func() bool { _, err := os.Stat(secret); return err != nil }() {
		t.Error("the file behind a link is gone")
	}
}

func TestRunBroken(t *testing.T) {
	encoders(t)
	p := place{t, t.TempDir()}
	pic := asJPEG(t, photo(100, 100))
	p.put("a.jpg", append(append([]byte(nil), pic...), "KAPUTT"...))
	for i := range tries {
		if r := p.run(time.Minute, false); (r.Left == 0) != (i == tries-1) && r.Left == 0 {
			t.Errorf("run %d: %+v", i, r)
		}
	}
	for range 2 * tries {
		p.run(time.Minute, false)
	}
	if r := p.run(time.Minute, false); r.Left != 0 || r.Copies != 0 {
		t.Errorf("a picture that breaks the program is tried for ever: %+v", r)
	}
	// A list somebody wrote themselves, a folder in the place of a file and the other way round.
	p.put("b.jpg", pic)
	for _, text := range []string{"", "{", `{"version":1,"list":null}`, `{"version":1,"list":{"../../x.jpg":{"s":1,"w":5},"b.jpg":null,"c.jpg":{"s":-5,"w":-9,"a":99}}}`, strings.Repeat("[", 100000)} {
		if err := os.WriteFile(filepath.Join(p.dir, Folder, index), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(p.dir, Folder, "webp/b.jpg/x"), 0o755); err != nil && !strings.Contains(err.Error(), "not a directory") {
			t.Fatal(err)
		}
		_ = os.RemoveAll(filepath.Join(p.dir, Folder, "avif"))
		_ = os.WriteFile(filepath.Join(p.dir, Folder, "avif"), nil, 0o644)
		p.run(time.Minute, false)
		p.want("list "+text[:min(len(text), 20)], "avif/b.jpg webp/b.jpg")
	}
	// The folder of the copies leads out of the site.
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "x.jpg"), pic, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(p.dir, Folder)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(p.dir, Folder)); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), p.dir, "public", time.Minute, false); err == nil {
		t.Error("copies are written through a link")
	}
	if l, _ := os.ReadDir(out); len(l) != 1 {
		t.Errorf("%v", l)
	}
}

func TestRuled(t *testing.T) {
	encoders(t)
	p := place{t, t.TempDir()}
	pic := asJPEG(t, photo(100, 100))
	for _, n := range []string{"a.jpg", "zu/a.jpg", "zu/tief/a.jpg", "auf/a.jpg", "kaputt/a.jpg"} {
		p.put(n, pic)
	}
	p.put(".htaccess", []byte("RewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteRule . /index.php [L]\n"))
	p.put("zu/.htaccess", []byte("Require all denied\n"))
	p.put("kaputt/.htaccess", bytes.Repeat([]byte("# x\n"), maxAccess))
	if r := p.run(time.Minute, false); r.Ruled != 0 || r.Copies != 5 {
		t.Errorf("%+v", r)
	}
	if strings.Contains(p.copies(), Ruled) {
		t.Error("LiteSpeed may use copies nobody held against the rules")
	}
	if r := p.run(0, true); r.Ruled != 3 || r.Copies != 2 {
		t.Errorf("%+v", r)
	}
	p.want("ruled", "avif/a.jpg avif/auf/a.jpg ruled webp/a.jpg webp/auf/a.jpg")
	p.run(0, false)
	p.want("free again", "avif/a.jpg avif/auf/a.jpg webp/a.jpg webp/auf/a.jpg")
}

func TestLook(t *testing.T) {
	p := place{t, t.TempDir()}
	pic := asJPEG(t, photo(20, 20))
	p.put("a.jpg", pic)
	p.put("b/c.png", pic)
	look := func(ruled bool) uint64 {
		n, err := Look(context.Background(), p.dir, "public", ruled)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	first := look(false)
	p.put("b/text.txt", pic)
	p.put(".htaccess", nil)
	if look(false) != first || look(true) == first {
		t.Error("what does not count changes the number, or the rules do not")
	}
	p.put("b/c.png", append(pic, 1))
	if look(false) == first {
		t.Error("a change is not seen")
	}
	if _, err := Look(context.Background(), p.dir, "gibtsnicht", false); err != nil {
		t.Error(err)
	}
	if err := os.Symlink("/", filepath.Join(p.dir, "aus")); err != nil {
		t.Fatal(err)
	}
	if _, err := Look(context.Background(), p.dir, "aus", false); err == nil {
		t.Error("a link leads the engine out of the site")
	}
	// A folder that holds itself has no end, but links are not followed.
	if err := os.Symlink("..", filepath.Join(p.dir, "public/kreis")); err != nil {
		t.Fatal(err)
	}
	look(false)
}

func TestCommand(t *testing.T) {
	if Main(context.Background(), []string{"a", "b"}) == nil || Main(context.Background(), []string{t.TempDir(), "public", "x"}) == nil {
		t.Error("wrong words are taken")
	}
}
