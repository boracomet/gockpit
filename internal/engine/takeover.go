package engine

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Taking over the sites of an nginx or Apache that was here before the panel. The old settings and files are only read.

type oldCopy struct {
	ID     int64
	Folder string // what visitors saw
	Copy   string // what is copied: that folder, or the project around it
	Beside []core.OldFolder
	Most   int64 // bytes that may be added, 0 = no limit
}

// Copied says how much was copied, and what was not.
type Copied struct {
	Files  int   `json:"files"`
	Bytes  int64 `json:"bytes"`
	Links  int   `json:"links"`  // links that lead out of the folder
	Closed int   `json:"closed"` // files that also belong to somebody else
}

func (e *Engine) takeover() {
	add(e, "old.look", func(ctx context.Context, in struct{ Path string }, _ func(string)) (any, error) {
		if in.Path == "" {
			return hereBefore(ctx), nil
		}
		b, err := oldBundle(in.Path)
		if err != nil {
			return nil, readable(err)
		}
		disk, whole := oldDisk(in.Path)
		if whole {
			b.Has = func(name string) bool { return exists(disk + name) }
		}
		o := b.ReadOld()
		for i := range o.Sites {
			s := &o.Sites[i]
			if s.Copy = disk + s.Copy; !whole || s.Copy == disk || !core.OldFolderFits(s.Copy) {
				s.Copy = ""
			} else {
				s.Folder = disk + s.Folder
			}
			for j := range s.Beside {
				s.Beside[j].From = disk + s.Beside[j].From
			}
			if s.Copy == "" {
				s.Beside = nil
			}
		}
		return o, nil
	})
	add(e, "old.copy", func(ctx context.Context, in oldCopy, log func(string)) (any, error) {
		c, err := copyOld(ctx, in, log)
		return c, readable(err)
	})
}

// hereBefore reads the settings of this server.
func hereBefore(ctx context.Context) *core.Old {
	first := func(names ...string) string {
		for _, n := range names {
			if exists(n) {
				return n
			}
		}
		return ""
	}
	src := &core.Source{Read: oldText, List: oldList, Has: exists, Own: "/etc/nginx/conf.d/" + brand.Bin + ".conf", Port: func(n int) string {
		s, _ := output(ctx, "ss", "-Hltnp", "sport = :"+strconv.Itoa(n))
		_, name, _ := strings.Cut(s, `users:(("`)
		name, _, _ = strings.Cut(name, `"`)
		return name[:min(len(name), 40)]
	}}
	apache := first("/etc/apache2/apache2.conf", "/etc/httpd/conf/httpd.conf")
	base := "/etc/apache2"
	if strings.HasPrefix(apache, "/etc/httpd/") {
		base = "/etc/httpd"
	}
	return src.ReadOld(first("/etc/nginx/nginx.conf"), apache, base)
}

// oldDisk finds the root of a disk that hangs somewhere on this server: /mnt/old for /mnt/old/etc/nginx.
func oldDisk(name string) (root string, ok bool) {
	name = path.Clean(name)
	for _, etc := range []string{"/etc", "/etc/nginx", "/etc/apache2", "/etc/httpd"} {
		if root, ok := strings.CutSuffix(name, etc); ok {
			return root, true
		}
	}
	return "", false
}

func oldPath(name string) string {
	if !strings.HasPrefix(name, "/") {
		name = "/etc/nginx/" + name
	}
	return path.Clean(name)
}

func oldText(name string) (string, bool) {
	f, err := os.OpenFile(oldPath(name), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return string(raw), err == nil && utf8.Valid(raw) && !slices.Contains(raw, 0)
}

func oldList(pattern string) (out []string) {
	pattern = oldPath(pattern)
	if !strings.ContainsAny(pattern, "*?[") {
		if st, err := os.Stat(pattern); err == nil && st.Mode().IsRegular() {
			return []string{pattern}
		}
		return nil
	}
	all, _ := filepath.Glob(pattern)
	if n := "/etc/nginx/sites-available/default"; pattern == "/etc/nginx/sites-enabled/*" && !slices.Contains(all, "/etc/nginx/sites-enabled/default") {
		// The set-up of the panel takes the link to this sample away. Some people wrote their own site into it.
		if text, ok := oldText(n); ok && core.OldNamed(text) {
			all = append(all, n)
		}
	}
	for _, n := range all {
		if st, err := os.Stat(n); err == nil && st.Mode().IsRegular() && !strings.HasPrefix(path.Base(n), ".") && len(out) < 3000 {
			out = append(out, n)
		}
	}
	return out
}

// oldBundle reads a folder with settings, or an archive with them. What leads out of the folder is not read.
func oldBundle(name string) (*core.Bundle, error) {
	name, err := core.Line("path", name, 1000)
	if err != nil || !strings.HasPrefix(name, "/") {
		return nil, core.Bad("path", core.T("Write the whole path, such as /root/old/nginx.", "Yolun tamamını yazın, /root/eski/nginx gibi."))
	}
	f, err := os.OpenFile(path.Clean(name), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Mode().IsRegular() {
		raw, err := io.ReadAll(io.LimitReader(f, core.MaxArchive+1))
		if err != nil {
			return nil, err
		}
		return core.OpenBundle(raw)
	}
	if !st.IsDir() {
		return nil, core.ErrNotFound
	}
	root, err := os.OpenRoot(path.Clean(name))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return core.FolderBundle(root)
}

// copyOld copies the files of a site to its new place. The old folder is hostile like everything else that visitors or
// their programs could write to: links are not followed, and what belongs to somebody else stays where it is.
func copyOld(ctx context.Context, in oldCopy, log func(string)) (c Copied, err error) {
	s, err := siteByID(in.ID)
	if err != nil {
		return c, err
	}
	b, err := openBox(s.Account)
	if err != nil {
		return c, err
	}
	defer b.Close()
	left := in.Most
	into := "sites/" + s.Dir
	if in.Copy != "" {
		to := into
		if in.Copy == in.Folder {
			to = path.Join(into, s.Public)
		}
		if err := copyFolder(ctx, b, in.Copy, to, &left, in.Most > 0, &c, log); err != nil {
			return c, err
		}
	}
	for _, f := range in.Beside {
		to, err := core.PlainPath("to", f.To)
		if err != nil || to == "" || to == "." {
			return c, errors.Join(err, core.ErrDenied)
		}
		// Such a folder often is no longer there. The site works without it.
		if err := copyFolder(ctx, b, f.From, path.Join(into, s.Public, to), &left, in.Most > 0, &c, log); errors.Is(err, fs.ErrNotExist) {
			log(f.From + ": " + core.ErrNotFound.Msg.EN)
		} else if err != nil {
			return c, err
		}
	}
	if c.Files > 0 {
		err = dropStarter(&s)
	}
	return c, err
}

func copyFolder(ctx context.Context, b *box, from, to string, left *int64, limited bool, c *Copied, log func(string)) error {
	denied := core.Conflict(core.Tf("%s belongs to the server and cannot be copied into a site.", "%s sunucuya ait, bir siteye kopyalanamaz.", from))
	real, err := filepath.EvalSymlinks(path.Clean(from))
	if err != nil {
		return err
	}
	if !core.OldFolderFits(path.Clean(from)) || !core.OldFolderFits(real) {
		return denied
	}
	for _, own := range []string{brand.Lib, brand.Etc, brand.Log, brand.Opt, brand.Backups, b.Name()} {
		if at, err := filepath.EvalSymlinks(own); err == nil {
			own = at
		}
		if real == own || strings.HasPrefix(real, own+"/") || strings.HasPrefix(own, real+"/") {
			return denied
		}
	}
	src, err := os.OpenRoot(real)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := b.mkdirs(to); err != nil {
		return err
	}
	log("› " + from)
	return fs.WalkDir(src.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if name == ".home" {
			return fs.SkipDir
		}
		at := path.Join(to, name)
		st, err := src.Lstat(name)
		if err != nil {
			return err
		}
		mode := st.Mode().Perm() | 0o600
		mode |= mode >> 3 & 0o005 // the web server used to be in the group of the files, here it is not
		switch {
		case d.IsDir():
			if err := b.mkdirs(at); err != nil {
				return err
			}
			return b.Chmod(at, mode|0o700)
		case st.Mode()&fs.ModeSymlink != 0:
			link, err := src.Readlink(name)
			if err != nil {
				return err
			}
			if in := path.Join(path.Dir(name), link); path.IsAbs(link) || in == ".." || strings.HasPrefix(in, "../") {
				// It leaves the folder, and perhaps it comes back by its old name. There the new one stands.
				if !path.IsAbs(link) {
					link = path.Join(real, in)
				}
				rest, ok := strings.CutPrefix(path.Clean(link)+"/", real+"/")
				if !ok {
					c.Links++
					return nil
				}
				link = strings.Repeat("../", strings.Count(name, "/")) + path.Clean(rest)
			}
			if _, err := b.Lstat(at); err == nil {
				if err := b.Remove(at); err != nil {
					return err
				}
			}
			return errors.Join(b.Symlink(link, at), b.Lchown(at, b.uid, b.gid))
		case !st.Mode().IsRegular():
			return nil
		}
		f, err := src.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		if st, err = f.Stat(); err != nil || !st.Mode().IsRegular() {
			return err
		}
		// A second name for a file of somebody else, such as /etc/shadow, is a trap.
		if x, ok := st.Sys().(*syscall.Stat_t); ok && x.Nlink > 1 && st.Mode().Perm()&0o004 == 0 {
			c.Closed++
			return nil
		}
		if have, err := b.Lstat(at); err == nil && have.Mode()&fs.ModeSymlink != 0 {
			if err := b.Remove(at); err != nil {
				return err
			}
		}
		w, err := b.create(at)
		if err != nil {
			return err
		}
		if err := errors.Join(atMost(w, f, left, limited), w.Chmod(mode), w.Close()); err != nil {
			return err
		}
		c.Files++
		c.Bytes += st.Size()
		if c.Files%5000 == 0 {
			log(strconv.Itoa(c.Files) + " …")
		}
		return b.Chtimes(at, time.Time{}, st.ModTime())
	})
}
