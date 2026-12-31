// Package pictures makes smaller copies of the pictures of a site for browsers that know WebP and AVIF. The engine starts
// it for a minute at a time as the customer, locked into the site and with little memory. Nothing here runs as root: what
// lies in the folder of a customer may have been made to break the program that opens it.
//
// A copy has the name of its original in a folder of its own beside the public one: .pictures/avif/a/b.jpg.
package pictures

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/boracomet/gockpit/internal/core"
)

const (
	// Command is the word of the program that starts Main.
	Command = "pictures"
	// Folder lies in the folder of a site.
	Folder = ".pictures"
	// Ruled is a file in it: every copy was held against the .htaccess files. LiteSpeed gives copies out before it reads them.
	Ruled = "ruled"

	index   = "index.json"
	version = 1 // of the ways below. Another number makes all copies anew.

	most      = 300_000 // things in the public folder
	mostPics  = 50_000
	small     = 4 << 10 // bytes; a copy takes that much room on the disk however small it is
	large     = 64 << 20
	maxWebp   = 40_000_000 // points of a picture
	maxAvif   = 4_200_000  // it needs about 85 bytes of memory for each
	maxSide   = 16_383     // WebP
	tries     = 3
	spare     = 512 << 20 // bytes that stay free on the disk
	maxAccess = 256 << 10
	enough    = time.Minute // for one picture
)

// Encoders are the programs that make the copies.
var Encoders = map[string]string{"webp": "/usr/bin/cwebp", "avif": "/usr/bin/avifenc"}

// Result is what a run leaves behind. It comes from the customer's side, so whoever reads it believes only numbers.
type Result struct {
	Count  int64 `json:"count"`  // pictures in the public folder
	Copies int64 `json:"copies"` // of them with a smaller copy
	Before int64 `json:"before"` // bytes of the originals that have one
	After  int64 `json:"after"`  // bytes of the smallest copy of each
	Used   int64 `json:"used"`   // bytes of all copies together
	Left   int64 `json:"left"`   // pictures that wait for one
	Ruled  int64 `json:"ruled"`  // pictures without one because of the .htaccess files
	Made   int64 `json:"made"`   // copies made just now
	Full   bool  `json:"full"`   // there was no room for more
	Many   bool  `json:"many"`   // more pictures than this looks after
}

// Sane drops what cannot be true.
func (r *Result) Sane() {
	for _, n := range []*int64{&r.Count, &r.Copies, &r.Before, &r.After, &r.Used, &r.Left, &r.Ruled, &r.Made} {
		*n = min(max(*n, 0), 1<<50)
	}
	r.Copies, r.Left, r.Ruled, r.After = min(r.Copies, r.Count), min(r.Left, r.Count), min(r.Ruled, r.Count), min(r.After, r.Before)
}

// Main is the command the engine runs: FOLDER OF THE SITE, PUBLIC FOLDER, SECONDS, and "ruled" to obey .htaccess files.
func Main(ctx context.Context, args []string) error {
	if len(args) < 3 || os.Geteuid() == 0 {
		return errors.New("pictures FOLDER PUBLIC SECONDS [ruled], never as root")
	}
	n, err := strconv.Atoi(args[2])
	if err != nil {
		return err
	}
	r, err := Run(ctx, args[0], args[1], time.Duration(n)*time.Second, len(args) > 3 && args[3] == Ruled)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}

// Is tells whether a file looks like a picture that can have a copy.
func Is(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png":
		return true
	}
	return false
}

// plain tells whether every web server finds a copy under this name. Few pictures are called anything else.
func plain(name string) bool {
	return utf8.ValidString(name) && len(name) < 1000 && !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f || strings.ContainsRune(`?%"\$#`, r) })
}

// Walk goes through the pictures and .htaccess files of a folder. It follows no link and opens no file, and it ends however
// much there is; full says that it did not see everything.
func Walk(ctx context.Context, base *os.Root, f func(name string, st fs.FileInfo)) (full bool) {
	left := most
	var folder func(name string, deep int) bool
	folder = func(name string, deep int) bool {
		d, err := base.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return true // gone since, or closed to us
		}
		defer d.Close()
		for {
			list, err := d.ReadDir(256)
			for _, x := range list {
				if left--; left < 0 || ctx.Err() != nil {
					return false
				}
				n := x.Name()
				if n[0] == '.' && n != ".htaccess" { // no web server gives these out
					continue
				}
				switch p := path.Join(name, n); {
				case x.IsDir():
					if deep < 40 && !folder(p, deep+1) {
						return false
					}
				case x.Type().IsRegular() && (n == ".htaccess" || Is(n)):
					if st, err := base.Lstat(p); err == nil && st.Mode().IsRegular() {
						f(p, st)
					}
				}
			}
			if err != nil {
				return true
			}
		}
	}
	return !folder(".", 0)
}

// done is what was made of a picture.
type done struct {
	Size  int64 `json:"s"`
	Time  int64 `json:"t"`           // when the original was changed, in nanoseconds
	Webp  int64 `json:"w,omitempty"` // bytes of the copy, 0: not made yet, no: not worth it
	Avif  int64 `json:"a,omitempty"`
	Fails int   `json:"f,omitempty"`

	seen bool
}

const no = -1

func (d *done) of(kind string) *int64 {
	if kind == "avif" {
		return &d.Avif
	}
	return &d.Webp
}

type album struct {
	dir   string
	from  string   // the public folder, for the programs that read it
	site  *os.Root // the folder of the site
	pics  *os.Root // the public folder
	out   *os.Root // the folder with the copies
	list  map[string]*done
	r     Result
	until time.Time
}

type saved struct {
	Version int              `json:"version"`
	List    map[string]*done `json:"list"`
}

// Run brings the copies of a site up to date. Whatever may not be shown any more goes first; then it makes new ones until
// the time is over.
func Run(ctx context.Context, dir, public string, long time.Duration, ruled bool) (Result, error) {
	a := &album{dir: dir, from: path.Join(dir, public), until: time.Now().Add(long), list: map[string]*done{}}
	var err error
	if a.site, err = os.OpenRoot(dir); err != nil {
		return a.r, err
	}
	defer a.site.Close()
	if a.pics, err = a.site.OpenRoot(cmp.Or(public, ".")); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return a.r, err
		}
		return a.r, a.site.RemoveAll(Folder)
	}
	defer a.pics.Close()
	if err := a.site.Mkdir(Folder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return a.r, a.full(err)
	}
	if a.out, err = a.site.OpenRoot(Folder); err != nil {
		return a.r, err
	}
	defer a.out.Close()
	a.read()
	a.tidy(ctx, ruled)
	if err := a.mark(ruled); err != nil {
		return a.r, err
	}
	err = a.save()
	if err == nil && long > 0 {
		a.make(ctx)
		err = a.save()
	}
	a.count()
	return a.r, a.full(err)
}

// full turns the error of a full disk into a part of the result.
func (a *album) full(err error) error {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		a.r.Full = true
		return nil
	}
	return err
}

func (a *album) read() {
	f, err := a.out.OpenFile(index, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer f.Close()
	var s saved
	if json.NewDecoder(io.LimitReader(f, 32<<20)).Decode(&s) != nil || s.Version != version {
		return
	}
	for name, d := range s.List {
		if d != nil && fs.ValidPath(name) && len(a.list) < mostPics {
			a.list[name] = d
		}
	}
}

func (a *album) save() error {
	b, err := json.Marshal(saved{version, a.list})
	if err != nil {
		return err
	}
	if err := a.out.WriteFile(index+".new", b, 0o600); err != nil {
		_ = a.out.Remove(index + ".new")
		return err
	}
	return a.out.Rename(index+".new", index)
}

func (a *album) mark(ruled bool) error {
	if !ruled {
		_ = a.out.Remove(Ruled)
		return nil
	}
	return a.full(a.out.WriteFile(Ruled, nil, 0o644))
}

// tidy compares the list with the pictures that are there now and takes away every copy that does not belong to one.
func (a *album) tidy(ctx context.Context, ruled bool) {
	access := map[string]func(string) bool{}
	type found struct {
		name string
		st   fs.FileInfo
	}
	var all []found
	a.r.Many = Walk(ctx, a.pics, func(name string, st fs.FileInfo) {
		switch {
		case path.Base(name) == ".htaccess":
			if ruled {
				access[path.Dir(name)] = a.rules(name, st)
			}
		case len(all) < mostPics:
			all = append(all, found{name, st})
		default:
			a.r.Many = true
		}
	}) || a.r.Many
	for _, f := range all {
		a.r.Count++
		if !plain(f.name) || f.st.Size() < small || f.st.Size() > large {
			continue
		}
		if touched(access, f.name) {
			a.r.Ruled++
			continue
		}
		d := a.list[f.name]
		if d == nil || d.Size != f.st.Size() || d.Time != f.st.ModTime().UnixNano() {
			d = &done{Size: f.st.Size(), Time: f.st.ModTime().UnixNano()}
			a.list[f.name] = d
		}
		d.seen = true
	}
	for name, d := range a.list {
		if !d.seen {
			delete(a.list, name)
			continue
		}
		for _, kind := range []string{"webp", "avif"} {
			// The time of a copy is that of its original.
			n := d.of(kind)
			if st, err := a.out.Lstat(kind + "/" + name); *n > 0 && (err != nil || !st.Mode().IsRegular() || st.Size() != *n || st.ModTime().UnixNano() != d.Time) {
				*n = 0
			}
		}
	}
	for _, kind := range []string{"webp", "avif"} {
		a.sweep(kind, 0)
	}
}

// sweep takes away what is not on the list, and folders that are empty then.
func (a *album) sweep(name string, deep int) (empty bool) {
	kind, _, _ := strings.Cut(name, "/")
	if st, err := a.out.Lstat(name); err != nil || !st.IsDir() || deep > 41 {
		return a.out.RemoveAll(name) == nil
	}
	f, err := a.out.Open(name)
	if err != nil {
		return false
	}
	list, _ := f.ReadDir(-1)
	_ = f.Close()
	empty = true
	for _, x := range list {
		p := name + "/" + x.Name()
		if x.IsDir() {
			empty = a.sweep(p, deep+1) && empty
			continue
		}
		if d := a.list[strings.TrimPrefix(p, kind+"/")]; d != nil && *d.of(kind) > 0 {
			empty = false
			continue
		}
		empty = a.out.Remove(p) == nil && empty
	}
	return empty && a.out.Remove(name) == nil
}

// rules tells for a .htaccess file whether it could decide about a picture. One that cannot be read decides about all.
func (a *album) rules(name string, st fs.FileInfo) (touches func(string) bool) {
	touches = func(string) bool { return true }
	f, err := a.pics.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil || st.Size() > maxAccess {
		return touches
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxAccess+1))
	if err != nil || len(b) > maxAccess {
		return touches
	}
	defer func() { _ = recover() }() // whatever is in the file, the others go on
	folder := "/" + path.Dir(name)
	if folder == "/." {
		folder = ""
	}
	return core.ReadHtaccess(string(b), folder).Touches()
}

func touched(access map[string]func(string) bool, name string) bool {
	if len(access) == 0 {
		return false
	}
	for d := path.Dir(name); ; d = path.Dir(d) {
		if f := access[d]; f != nil && f("/"+name) {
			return true
		}
		if d == "." || d == "/" {
			return false
		}
	}
}

// make goes through the pictures without a copy: WebP for all of them first, because it takes a tenth of the time, then
// AVIF. The newest picture comes first.
func (a *album) make(ctx context.Context) {
	names := make([]string, 0, len(a.list))
	for n := range a.list {
		names = append(names, n)
	}
	slices.SortFunc(names, func(x, y string) int {
		return cmp.Or(cmp.Compare(a.list[y].Time, a.list[x].Time), strings.Compare(x, y))
	})
	for _, kind := range []string{"webp", "avif"} {
		if _, err := os.Stat(Encoders[kind]); err != nil {
			continue
		}
		for _, n := range names {
			d := a.list[n]
			if *d.of(kind) != 0 {
				continue
			}
			if time.Now().After(a.until) || ctx.Err() != nil {
				return
			}
			if !a.room() {
				a.r.Full = true
				return
			}
			switch err := a.copy(ctx, kind, n, d); {
			case ctx.Err() != nil:
				return
			case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
				a.r.Full = true
				return
			case err != nil:
				if d.Fails++; d.Fails >= tries {
					*d.of(kind), d.Fails = no, 0
				}
			}
		}
	}
}

func (a *album) room() bool {
	var st syscall.Statfs_t
	return syscall.Statfs(a.dir, &st) != nil || int64(st.Bavail)*int64(st.Bsize) > spare
}

var errMoved = errors.New("changed meanwhile")

func (a *album) copy(ctx context.Context, kind, name string, d *done) error {
	f, err := a.pics.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return errors.Join(errMoved, f.Close())
	}
	h, err := readHead(f)
	_ = f.Close()
	args := encode(kind, h)
	if err != nil || args == nil {
		*d.of(kind) = no
		if err != nil {
			d.Webp, d.Avif = no, no
		}
		return nil
	}
	tmp := "new." + kind
	defer func() { _ = a.out.Remove(tmp) }()
	_ = a.out.Remove(tmp)
	in, out := path.Join(a.from, name), path.Join(a.dir, Folder, tmp)
	for i, s := range args {
		args[i] = strings.NewReplacer("IN", in, "OUT", out).Replace(s)
	}
	one, stop := context.WithTimeout(ctx, enough)
	defer stop()
	x := exec.CommandContext(one, Encoders[kind], args...)
	x.Env, x.Dir, x.WaitDelay = []string{"LC_ALL=C.UTF-8"}, a.dir, 5*time.Second
	if err := x.Run(); err != nil {
		// A full disk looks like any other trouble from here.
		if werr := a.out.WriteFile(tmp, make([]byte, 256<<10), 0o600); werr != nil {
			return errors.Join(err, werr)
		}
		return err
	}
	made, err := a.out.Lstat(tmp)
	if err != nil || !made.Mode().IsRegular() || made.Size() == 0 {
		return errors.Join(errMoved, err)
	}
	if now, err := a.pics.Lstat(name); err != nil || now.Size() != d.Size || now.ModTime().UnixNano() != d.Time {
		return errMoved
	}
	limit := d.Size - d.Size/20
	if kind == "avif" && d.Webp > 0 {
		limit = min(limit, d.Webp)
	}
	if made.Size() >= limit {
		*d.of(kind) = no
		return nil
	}
	to := kind + "/" + name
	if err := a.out.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	at := time.Unix(0, d.Time)
	if err := errors.Join(a.out.Chmod(tmp, 0o644), a.out.Chtimes(tmp, at, at)); err != nil {
		return err
	}
	if err := a.out.Rename(tmp, to); err != nil {
		return err
	}
	*d.of(kind) = made.Size()
	a.r.Made++
	return nil
}

// encode says how a picture is made smaller, nothing when it should stay as it is. IN and OUT are the files. The numbers
// were chosen by looking at photos and screenshots: nobody should see the difference.
func encode(kind string, h head) []string {
	points := h.wide * h.high
	switch {
	case h.odd || h.wide > 1<<20 || h.high > 1<<20:
		return nil
	case kind == "webp":
		if h.wide > maxSide || h.high > maxSide || points > maxWebp {
			return nil
		}
		switch {
		case h.colours:
			return []string{"-quiet", "-lossless", "-metadata", "icc", "IN", "-o", "OUT"}
		case h.png:
			return []string{"-quiet", "-q", "90", "-sharp_yuv", "-metadata", "icc", "IN", "-o", "OUT"}
		}
		return []string{"-quiet", "-q", "80", "-metadata", "icc", "IN", "-o", "OUT"}
	case points > maxAvif || h.colours:
		return nil
	}
	// The same words for every version: 0.9 of Ubuntu 22.04 has no -q yet.
	level, yuv := "cq-level=25", "420"
	if h.png {
		level, yuv = "cq-level=22", "444"
	}
	return []string{"--min", "0", "--max", "63", "-a", "end-usage=q", "-a", level, "-s", "6", "-j", "1", "-d", "8", "-y", yuv, "IN", "OUT"}
}

func (a *album) count() {
	for _, d := range a.list {
		w, v := max(d.Webp, 0), max(d.Avif, 0)
		a.r.Used += w + v
		if best := cmp.Or(v, w); best > 0 {
			a.r.Copies++
			a.r.Before += d.Size
			a.r.After += best
		}
		if d.Webp == 0 && there("webp") || d.Avif == 0 && there("avif") {
			a.r.Left++
		}
	}
}

func there(kind string) bool {
	_, err := os.Stat(Encoders[kind])
	return err == nil
}

// Look is a number that is another one when a picture or a .htaccess file came, went or changed. The engine asks for it.
func Look(ctx context.Context, dir, public string, ruled bool) (sum uint64, err error) {
	site, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer site.Close()
	base, err := site.OpenRoot(cmp.Or(public, "."))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	defer base.Close()
	Walk(ctx, base, func(name string, st fs.FileInfo) {
		if path.Base(name) != ".htaccess" || ruled {
			// Added up, because folders come in any order.
			sum += hash(fmt.Sprint(name, "\n", st.Size(), "\n", st.ModTime().UnixNano()))
		}
	})
	return sum, ctx.Err()
}

func hash(s string) uint64 { // FNV-1a
	h := uint64(14695981039346656037)
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return h
}
