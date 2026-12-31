package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Done says what came of a piece of work.
type Done struct {
	Names []string `json:"names,omitempty"` // where things are now
	Out   int      `json:"out,omitempty"`   // links, pipes and closed folders that were left out
}

// there asks what to do with a name that is taken.
func there(name string) error {
	return &core.Error{Status: 409, Code: "exists", Msg: core.Tf("%s is already there.", "%s zaten var.", Look(Show(path.Base(name))))}
}

type pair struct{ from, to string }

// pairs says what goes where: several things into a folder, or one thing to a new name.
func (h *Home) pairs(in *In) ([]pair, error) {
	if len(in.Paths) == 0 {
		if in.Path == "." || in.To == "." || in.Path == Bin || inside(in.Path, locked) {
			return nil, errStays
		}
		return []pair{{in.Path, in.To}}, nil
	}
	if st, err := h.root.Stat(in.To); err != nil || !st.IsDir() {
		return nil, cmpErr(err, core.Conflict(core.T("The place to put this is not a folder.", "Bunun konacağı yer bir klasör değil.")))
	}
	var out []pair
	for _, p := range in.Paths {
		if p == "." || p == Bin || inside(p, locked) {
			return nil, errStays
		}
		out = append(out, pair{p, path.Join(in.To, path.Base(p))})
	}
	return out, nil
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (h *Home) taken(name string) bool {
	_, err := h.root.Lstat(name)
	return !errors.Is(err, fs.ErrNotExist)
}

// settle puts a finished file where it belongs and says what it is called there. "" means that it was left out.
func settle(r folder, part, name, exists string) (string, error) {
	st, err := r.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case exists == "both":
		name = free(name, func(n string) bool { _, err := r.Lstat(n); return !errors.Is(err, fs.ErrNotExist) })
	case exists == "skip":
		return "", r.Remove(part)
	case exists != "replace":
		return "", there(name)
	case st.IsDir():
		return "", core.Conflict(core.Tf("%s is a folder.", "%s bir klasör.", Look(Show(path.Base(name)))))
	case st.Mode().IsRegular():
		_ = r.Chmod(part, st.Mode().Perm()) // a new version keeps the rights of the old one
	}
	return name, r.Rename(part, name)
}

// Copying

func (h *Home) copy(j *job, in *In) (any, error) {
	all, err := h.pairs(in)
	if err != nil {
		return nil, err
	}
	var from []string
	for _, p := range all {
		from = append(from, p.from)
	}
	s, err := h.count(j, from, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if !s.More {
		if j.all = s.Bytes; j.limited && s.disk > j.left {
			return nil, errFull
		}
	}
	out := Done{}
	for _, p := range all {
		to, err := h.copyTree(j, p.from, p.to, in.Exists)
		if err != nil {
			return nil, err
		}
		if to != "" {
			out.Names = append(out.Names, Show(to))
		}
	}
	out.Out = j.out
	return out, nil
}

func (h *Home) copyTree(j *job, from, to, exists string) (string, error) {
	st, err := h.root.Lstat(from)
	if err != nil {
		return "", err
	}
	if st.IsDir() && inside(to, from) && from != to {
		return "", errInside
	}
	isNew := !h.taken(to)
	if !isNew {
		switch {
		case exists == "both":
			to, isNew = free(to, h.taken), true
		case exists == "":
			return "", there(to)
		case from == to:
			return "", nil
		}
	}
	var root fs.FileInfo // the new folder, which must not be copied into itself by way of a link
	err = h.walk(j, from, func(name string, st fs.FileInfo) error {
		at := to + strings.TrimPrefix(name, from)
		switch {
		case st.IsDir():
			if root != nil && os.SameFile(root, st) {
				return fs.SkipDir
			}
			if err := h.folder(j, at, st.Mode().Perm()); err != nil {
				return err
			}
			if root == nil {
				if root, err = h.root.Lstat(at); err != nil {
					return err
				}
			}
			return j.step(0, Show(path.Base(name)))
		case st.Mode().Type() == fs.ModeSymlink:
			return h.copyLink(j, name, at, exists)
		case !st.Mode().IsRegular():
			j.out++
			return nil
		}
		return h.copyFile(j, name, at, exists)
	})
	if err != nil && isNew {
		// Half a copy is worth nothing and takes space.
		ctx, stop := context.WithTimeout(context.WithoutCancel(j), 5*time.Minute)
		defer stop()
		_ = h.clear(&job{Context: ctx, h: h}, to)
	}
	return to, err
}

// folder makes a folder, or takes the one that is there.
func (h *Home) folder(j *job, name string, mode fs.FileMode) error {
	if err := j.take(block); err != nil {
		return err
	}
	err := h.root.Mkdir(name, mode|0o700)
	if errors.Is(err, fs.ErrExist) {
		if st, e := h.root.Stat(name); e == nil && st.IsDir() {
			return nil
		}
		return there(name)
	}
	if err == nil && mode&0o022 != 0 {
		err = h.root.Chmod(name, mode|0o700)
	}
	return err
}

func (h *Home) copyLink(j *job, from, to, exists string) error {
	where, err := h.root.Readlink(from)
	if err != nil {
		return err
	}
	if st, err := h.root.Lstat(to); err == nil {
		if exists == "skip" {
			return nil
		}
		if st.IsDir() {
			return there(to)
		}
		if err := h.root.Remove(to); err != nil {
			return err
		}
	}
	if err := j.take(block); err != nil {
		return err
	}
	return h.root.Symlink(where, to)
}

func (h *Home) copyFile(j *job, from, to, exists string) error {
	if exists == "skip" && h.taken(to) {
		return nil
	}
	src, st, err := h.open(from)
	if errors.Is(err, fs.ErrPermission) {
		j.out++
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	if err := j.take(block); err != nil {
		return err
	}
	dst, part, err := fresh(h.root, to)
	if err != nil {
		return err
	}
	name := Show(path.Base(from))
	err = func() error {
		// Holes stay holes, so a file that says it is huge does not become it.
		for at, size := int64(0), st.Size(); at < size; {
			a, b := piece(src, at, size)
			if a > at {
				if err := j.step(a-at, name); err != nil {
					return err
				}
			}
			for a < b {
				n := min(b-a, 8<<20)
				if err := j.take(n); err != nil {
					return err
				}
				if _, err := src.Seek(a, io.SeekStart); err != nil {
					return err
				}
				if _, err := dst.Seek(a, io.SeekStart); err != nil {
					return err
				}
				if _, err := io.CopyN(dst, src, n); err != nil && err != io.EOF {
					return err
				}
				if err := j.step(n, name); err != nil {
					return err
				}
				a += n
			}
			at = max(b, at+1)
		}
		return errors.Join(dst.Truncate(st.Size()), dst.Chmod(st.Mode().Perm()))
	}()
	if err = errors.Join(err, dst.Close()); err == nil {
		_ = h.root.Chtimes(part, st.ModTime(), st.ModTime())
		if _, err = settle(h.root, part, to, exists); err == nil {
			return nil
		}
	}
	_ = h.root.Remove(part)
	return err
}

// Moving

func (h *Home) move(j *job, in *In) (any, error) {
	all, err := h.pairs(in)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if err := in.guard(p.from); err != nil {
			return nil, err
		}
		if in.Exists == "" && p.from != p.to && h.taken(p.to) {
			return nil, there(p.to)
		}
	}
	out := Done{}
	for _, p := range all {
		to, err := h.moveTree(j, p.from, p.to, in.Exists, 0)
		if err != nil {
			return nil, err
		}
		if to != "" {
			out.Names = append(out.Names, Show(to))
		}
	}
	return out, nil
}

func (h *Home) moveTree(j *job, from, to, exists string, deep int) (string, error) {
	if from == to {
		return "", nil
	}
	st, err := h.root.Lstat(from)
	if err != nil {
		return "", err
	}
	if st.IsDir() && inside(to, from) {
		return "", errInside
	}
	if deep > maxDepth {
		return "", errDeep
	}
	if err := j.step(0, Show(path.Base(from))); err != nil {
		return "", err
	}
	old, err := h.root.Lstat(to)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case exists == "both":
		to = free(to, h.taken)
	case exists == "":
		return "", there(to)
	case st.IsDir() && old.IsDir():
		if os.SameFile(st, old) {
			return "", nil
		}
		// Two folders of the same name become one.
		var names []string
		if err := h.each(j, from, func(name string, _ fs.FileInfo) error { names = append(names, name); return nil }); err != nil {
			return "", err
		}
		for _, n := range names {
			if _, err := h.moveTree(j, path.Join(from, n), path.Join(to, n), exists, deep+1); err != nil {
				return "", err
			}
		}
		if err := h.root.Remove(from); err != nil && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		return to, nil
	case exists == "skip":
		return "", nil
	case st.IsDir() != old.IsDir():
		return "", there(to)
	}
	return to, h.root.Rename(from, to)
}

func (h *Home) mkdir(j *job, in *In) (any, error) {
	if err := j.take(block); err != nil {
		return nil, err
	}
	if in.Path == "." {
		return nil, fs.ErrExist
	}
	if err := h.root.Mkdir(in.Path, 0o755); err != nil {
		return nil, err
	}
	return Done{Names: []string{Show(in.Path)}}, nil
}

// The bin

// Gone is something in the bin.
type Gone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	From string `json:"from,omitempty"` // the folder it was in
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	At   int64  `json:"at"` // when it was deleted
}

const stamp = "20060102-150405"

// When says when a thing in the bin was deleted, by its name there.
func When(id string) time.Time {
	t, err := time.Parse(stamp, id[:min(len(id), len(stamp))])
	if err != nil {
		return time.Time{}
	}
	return t
}

// from is a link beside each thing in the bin. It leads nowhere: its text is the place the thing came from. A link needs
// no space of its own, so deleting works with a full disk as well.
func from(id string) string { return Bin + "/" + id + ".from" }

func (h *Home) remove(j *job, in *In) (any, error) {
	out := Done{} // the names in the bin, for somebody who wants it all back at once
	for _, p := range in.Paths {
		if err := in.guard(p); err != nil {
			return nil, err
		}
	}
	for _, p := range in.Paths {
		if err := j.step(0, Show(path.Base(p))); err != nil {
			return nil, err
		}
		if in.Forever || inside(p, Bin) {
			if err := h.clear(j, p); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := h.root.Lstat(p); err != nil {
			return nil, err
		}
		id := time.Now().UTC().Format(stamp) + "-" + core.Secret(5)
		if err := h.root.Symlink(p, from(id)); err != nil {
			return nil, err
		}
		if err := h.root.Rename(p, Bin+"/"+id); err != nil {
			_ = h.root.Remove(from(id))
			return nil, err
		}
		out.Names = append(out.Names, id)
	}
	return out, nil
}

// clear deletes a thing for good, with all that is in it and never through a link.
func (h *Home) clear(j *job, p string) error {
	var deeper []string
	var down func(p string, deep int) error
	down = func(p string, deep int) error {
		if err := j.step(1, Show(path.Base(p))); err != nil {
			return err
		}
		st, err := h.root.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return h.root.Remove(p)
		}
		if st.Mode()&0o700 != 0o700 {
			_ = h.root.Chmod(p, 0o700)
		}
		if deep > 40 { // up it goes, and is deleted from there: the way down is walked again for every single file
			at := Bin + "/deep-" + core.Secret(6)
			if err := h.root.Rename(p, at); err != nil {
				return err
			}
			deeper = append(deeper, at)
			return nil
		}
		for range 100 { // a folder that is read while it empties may forget something
			err := h.each(j, p, func(name string, _ fs.FileInfo) error { return down(path.Join(p, name), deep+1) })
			if err != nil {
				return err
			}
			if err = h.root.Remove(p); !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
		return core.Conflict(core.Tf("Something keeps putting new files into %s.", "Bir şey %s içine sürekli yeni dosya koyuyor.", Look(Show(path.Base(p)))))
	}
	if err := down(p, 0); err != nil {
		return err
	}
	for i := 0; i < len(deeper); i++ {
		if err := down(deeper[i], 0); err != nil {
			return err
		}
	}
	return nil
}

func (h *Home) gone(ctx context.Context) ([]Gone, error) {
	out := []Gone{}
	err := h.each(ctx, Bin, func(name string, st fs.FileInfo) error {
		if strings.HasSuffix(name, ".from") || strings.HasPrefix(name, ".") {
			return nil
		}
		g := Gone{ID: Show(name), Name: Show(name), Dir: st.IsDir(), Size: st.Size(), At: st.ModTime().Unix()}
		if t := When(name); !t.IsZero() {
			g.At = t.Unix()
		}
		if g.Dir {
			g.Size = 0
		}
		if was, err := h.root.Readlink(from(name)); err == nil {
			g.Name, g.From = Show(path.Base(was)), Show(path.Dir(was))
		}
		if !h.mine(name) {
			return nil
		}
		if out = append(out, g); len(out) > maxList {
			return errors.New("enough")
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) || len(out) > maxList {
		err = nil
	}
	slices.SortFunc(out, func(a, b Gone) int { return int(b.At - a.At) })
	return out, err
}

func (h *Home) bin(j *job, _ *In) (any, error) { return h.gone(j) }

// inBin finds things of the bin by their name there. Nothing else can be meant.
func inBin(ids []string) ([]string, error) {
	for _, id := range ids {
		if id == "." || strings.Contains(id, "/") || strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".from") {
			return nil, core.ErrNotFound
		}
	}
	return ids, nil
}

func (h *Home) restore(j *job, in *In) (any, error) {
	ids, err := inBin(in.Paths)
	if err != nil {
		return nil, err
	}
	out := Done{}
	for _, id := range ids {
		if !h.mine(id) {
			return nil, core.ErrNotFound
		}
		was, err := h.root.Readlink(from(id))
		if err != nil {
			was = "sites/" + id
		}
		// The text of the link may have been changed by a program of the customer.
		to := path.Clean("/" + was)[1:]
		if to == "" || inside(to, Bin) {
			return nil, core.ErrNotFound
		}
		if err := h.root.MkdirAll(path.Dir(to), 0o755); err != nil {
			return nil, err
		}
		to, err = h.moveTree(j, Bin+"/"+id, to, in.Exists, 0)
		if err != nil {
			return nil, err
		}
		if to != "" {
			_ = h.root.Remove(from(id))
			out.Names = append(out.Names, Show(to))
		}
	}
	return out, nil
}

// empty deletes things in the bin for good: some, or all.
func (h *Home) empty(j *job, in *In) (any, error) {
	ids, err := inBin(in.Paths)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 && h.root.own == nil {
		return Done{}, h.old(j, 0)
	}
	if len(ids) == 0 {
		if ids, err = h.thrown(j); err != nil {
			return nil, err
		}
	}
	if !slices.ContainsFunc(ids, func(id string) bool { return !h.mine(id) }) {
		return Done{}, h.away(j, ids)
	}
	return nil, core.ErrNotFound
}

func (h *Home) away(j *job, ids []string) error {
	for _, id := range ids {
		if err := errors.Join(h.clear(j, Bin+"/"+id), gone(h.root.Remove(from(id)))); err != nil {
			return err
		}
	}
	return nil
}

func gone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// sweep empties the bin of what has been there for long, and drops halves of uploads nobody went on with.
func (h *Home) sweep(j *job, in *In) (any, error) {
	return Done{}, h.old(j, max(in.Days, 1))
}

func (h *Home) old(j *job, days int) error {
	since := time.Now().AddDate(0, 0, -days)
	var out []string
	err := h.each(j, Bin, func(name string, st fs.FileInfo) error {
		at := When(name)
		if at.IsZero() {
			at = st.ModTime()
		}
		if name != path.Base(parts) && (days == 0 || at.Before(since)) {
			out = append(out, Bin+"/"+name)
		}
		return nil
	})
	if err != nil {
		return gone(err)
	}
	if days > 0 {
		since = time.Now().AddDate(0, 0, -2)
		if err := gone(h.each(j, parts, func(name string, st fs.FileInfo) error {
			if st.ModTime().Before(since) {
				out = append(out, parts+"/"+name)
			}
			return nil
		})); err != nil {
			return err
		}
	}
	for _, p := range out {
		if err := h.clear(j, p); err != nil {
			return err
		}
	}
	return nil
}

// Rights

func (h *Home) chmod(j *job, in *In) (any, error) {
	n, err := strconv.ParseUint(in.Mode, 8, 32)
	if err != nil || n > 0o777 || len(in.Mode) < 3 {
		return nil, core.Bad("mode", core.T("Use three digits such as 644 or 755.", "644 ya da 755 gibi üç rakam kullanın."))
	}
	mode := fs.FileMode(n)
	paths := in.Paths
	if len(paths) == 0 {
		paths = []string{in.Path}
	}
	for _, p := range paths {
		if p == "." || p == "sites" || p == Bin || inside(p, locked) {
			return nil, errStays
		}
		if !in.Deep {
			if st, err := h.root.Lstat(p); err != nil {
				return nil, err
			} else if st.Mode().Type() == fs.ModeSymlink {
				return nil, core.Conflict(core.T("A link has no rights of its own. Change those of the file it leads to.", "Bağlantının kendi izinleri olmaz. Gösterdiği dosyanın izinlerini değiştirin."))
			}
			if err := h.root.Chmod(p, mode); err != nil {
				return nil, err
			}
			continue
		}
		err := h.walk(j, p, func(name string, st fs.FileInfo) error {
			m := mode
			switch {
			case st.IsDir():
				// Who may read a folder may also open it, and its owner always can.
				if m |= m&0o444>>2 | 0o700; in.Kind == "files" {
					return j.step(0, Show(path.Base(name)))
				}
			case !st.Mode().IsRegular() || in.Kind == "folders":
				return nil
			case in.Kind == "" && name != p && st.Mode()&0o100 == 0:
				m &^= 0o111 // 755 opens folders, but makes no programs of pictures
			}
			if st.Mode().Perm() != m {
				if err := h.root.Chmod(name, m); errors.Is(err, fs.ErrPermission) {
					j.out++
				} else if err != nil {
					return gone(err)
				}
			}
			return j.step(1, Show(path.Base(name)))
		})
		if err != nil {
			return nil, err
		}
	}
	return Done{Out: j.out}, nil
}
