package files

import (
	"io/fs"
	"os"
	"path"
	"slices"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/boracomet/gockpit/internal/core"
)

// Somebody of a team may look after single websites of an account and see nothing of the others. The programs of a site
// can put links into its folder, so it is not enough to look at the names that come from outside.

var errFence = core.Conflict(core.T("Choose files of your own websites.", "Kendi web sitelerinizin dosyalarını seçin."))

// tree is the home folder, or only the folders of some websites in it. Each of those is a root of its own, so no link in
// one leads into the next, and still everything keeps the name it has in the home folder.
type tree struct {
	home *os.Root
	own  map[string]*os.Root // nil: the whole home folder
}

// Narrow opens a folder as a root of its own, if it really is one: a link that lies in its place leads nowhere.
func Narrow(r *os.Root, dir string) (*os.Root, error) {
	is, err := r.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !is.IsDir() {
		return nil, core.ErrNotFound
	}
	in, err := r.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if got, err := in.Stat("."); err != nil || !os.SameFile(is, got) {
		_ = in.Close()
		return nil, core.ErrNotFound
	}
	return in, nil
}

// fenced is the same home folder for somebody who may only see these folders of it. nil is everything.
func (h *Home) fenced(dirs []string) (*Home, error) {
	if dirs == nil {
		return h, nil
	}
	out := *h
	out.root = &tree{home: h.root.home, own: map[string]*os.Root{}}
	for _, d := range dirs {
		d, err := Real("within", d)
		if err != nil {
			return nil, err
		}
		if path.Dir(d) != "sites" {
			return nil, errFence
		}
		// A site whose folder is gone does not close those of the others.
		if r, err := Narrow(h.root.home, d); err == nil {
			out.root.own[d] = r
		}
	}
	return &out, nil
}

func (h *Home) unfence() {
	for _, r := range h.root.own {
		_ = r.Close()
	}
}

// of is the folder of the website that a path lies in.
func (t *tree) of(name string) (string, bool) {
	if t.own == nil {
		return ".", true
	}
	for d := range t.own {
		if inside(name, d) {
			return d, true
		}
	}
	return "", false
}

// folder is what a home folder, a part of it and the folder of an archive have in common.
type folder interface {
	OpenFile(name string, flag int, mode fs.FileMode) (*os.File, error)
	Lstat(name string) (fs.FileInfo, error)
	Chmod(name string, mode fs.FileMode) error
	Remove(name string) error
	Rename(from, to string) error
}

// admit looks at the paths somebody sent. The bin is not among them: what lies there is reached by its number.
func (t *tree) admit(in *In, op string) error {
	if t.own == nil {
		return nil
	}
	all := []string{in.Path}
	if op != "tree" { // there it is the way down from the other one
		all = append(all, in.To)
	}
	if op != "restore" && op != "empty" { // there the list has numbers of the bin
		all = append(all, in.Paths...)
	}
	for _, p := range all {
		if _, ok := t.of(p); !ok && p != "." { // "." is what an empty path becomes, and at does not open it
			return errFence
		}
	}
	return nil
}

func (t *tree) at(name string) (*os.Root, string, error) {
	if t.own == nil || inside(name, Bin) {
		return t.home, name, nil
	}
	d, ok := t.of(name)
	if !ok {
		return nil, "", errFence
	}
	if name == d {
		return t.own[d], ".", nil
	}
	return t.own[d], name[len(d)+1:], nil
}

func (t *tree) Close() error { return t.home.Close() }

func (t *tree) OpenFile(name string, flag int, mode fs.FileMode) (*os.File, error) {
	r, n, err := t.at(name)
	if err != nil {
		return nil, err
	}
	return r.OpenFile(n, flag, mode)
}

func (t *tree) OpenRoot(name string) (*os.Root, error) {
	r, n, err := t.at(name)
	if err != nil {
		return nil, err
	}
	return r.OpenRoot(n)
}

func (t *tree) Lstat(name string) (fs.FileInfo, error) {
	r, n, err := t.at(name)
	if err != nil {
		return nil, err
	}
	return r.Lstat(n)
}

func (t *tree) Stat(name string) (fs.FileInfo, error) {
	r, n, err := t.at(name)
	if err != nil {
		return nil, err
	}
	return r.Stat(n)
}

func (t *tree) Readlink(name string) (string, error) {
	r, n, err := t.at(name)
	if err != nil {
		return "", err
	}
	return r.Readlink(n)
}

// change calls f for a path that is not the folder of the website itself.
func (t *tree) change(name string, f func(r *os.Root, name string) error) error {
	r, n, err := t.at(name)
	if err != nil {
		return err
	}
	if n == "." {
		return errStays
	}
	return f(r, n)
}

func (t *tree) Remove(name string) error { return t.change(name, (*os.Root).Remove) }

func (t *tree) Mkdir(name string, mode fs.FileMode) error {
	return t.change(name, func(r *os.Root, n string) error { return r.Mkdir(n, mode) })
}

func (t *tree) MkdirAll(name string, mode fs.FileMode) error {
	r, n, err := t.at(name)
	if err != nil {
		return err
	}
	return r.MkdirAll(n, mode)
}

func (t *tree) Chmod(name string, mode fs.FileMode) error {
	r, n, err := t.at(name)
	if err != nil {
		return err
	}
	return r.Chmod(n, mode)
}

func (t *tree) Chtimes(name string, a, m time.Time) error {
	return t.change(name, func(r *os.Root, n string) error { return r.Chtimes(n, a, m) })
}

func (t *tree) Symlink(to, name string) error {
	return t.change(name, func(r *os.Root, n string) error { return r.Symlink(to, n) })
}

func (t *tree) Rename(from, to string) error {
	return t.change(from, func(a *os.Root, x string) error {
		return t.change(to, func(b *os.Root, y string) error {
			if a == b {
				return a.Rename(x, y)
			}
			// From one root to another. Both folders are held, so nothing on the way can become a link in between.
			const dir = os.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NONBLOCK
			p, err := a.OpenFile(path.Dir(x), dir, 0)
			if err != nil {
				return err
			}
			defer p.Close()
			q, err := b.OpenFile(path.Dir(y), dir, 0)
			if err != nil {
				return err
			}
			defer q.Close()
			return unix.Renameat(int(p.Fd()), path.Base(x), int(q.Fd()), path.Base(y))
		})
	})
}

// mine tells whether something in the bin came from a place somebody may see.
func (h *Home) mine(id string) bool {
	if h.root.own == nil {
		return true
	}
	was, err := h.root.Readlink(from(id))
	if err != nil {
		return false
	}
	_, ok := h.root.of(path.Clean("/" + was)[1:])
	return ok
}

// thrown are the numbers of everything in the bin that somebody may see.
func (h *Home) thrown(j *job) ([]string, error) {
	gone, err := h.gone(j)
	out := []string{}
	for _, g := range gone {
		if id, err := Real("paths", g.ID); err == nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, err
}
