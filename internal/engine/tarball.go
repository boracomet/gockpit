package engine

import (
	"archive/tar"
	"errors"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/boracomet/gockpit/internal/core"
)

// tarRoot writes a folder below root as an archive. Links are kept as links and nothing outside is ever opened. only
// leaves out everything it does not agree to.
func tarRoot(root *os.Root, at string, w io.Writer, only ...func(p string, st fs.FileInfo) bool) error {
	sub := root
	if at = strings.Trim(at, "/"); at != "" {
		var err error
		if sub, err = root.OpenRoot(at); err != nil {
			return err
		}
		defer sub.Close()
	}
	t := tar.NewWriter(w)
	err := walk(sub, ".", 0, func(p string, st fs.FileInfo) (err error) {
		if len(only) > 0 && !only[0](p, st) {
			return nil
		}
		h := &tar.Header{Name: p, Mode: int64(st.Mode().Perm()), ModTime: st.ModTime(), Format: tar.FormatPAX}
		switch {
		case st.IsDir():
			h.Typeflag, h.Name = tar.TypeDir, p+"/"
		case st.Mode()&fs.ModeSymlink != 0:
			h.Typeflag = tar.TypeSymlink
			if h.Linkname, err = sub.Readlink(p); err != nil {
				return err
			}
		case st.Mode().IsRegular():
			f, err := sub.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			if st, err = f.Stat(); err != nil {
				return err
			}
			h.Typeflag, h.Size = tar.TypeReg, st.Size()
			if err := t.WriteHeader(h); err != nil {
				return err
			}
			_, err = io.CopyN(t, f, h.Size)
			return err
		default:
			return nil // sockets and the like
		}
		return t.WriteHeader(h)
	})
	return errors.Join(err, t.Close())
}

// walk calls f for everything below a folder, a folder before what is in it. A customer can put millions of files into one
// folder, so it never has all their names at once. What goes away meanwhile is left out.
func walk(root *os.Root, at string, deep int, f func(p string, st fs.FileInfo) error) error {
	if deep > 300 {
		return core.Conflict(core.T("Folders lie too deep in each other here.", "Burada klasörler iç içe çok derin.")).With(errors.New(at))
	}
	d, err := root.Open(at)
	if err != nil {
		if deep > 0 && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer d.Close()
	for {
		some, err := d.ReadDir(500)
		for _, e := range some {
			p := path.Join(at, e.Name())
			st, err := root.Lstat(p)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil {
				err = f(p, st)
			}
			if err == nil && st.IsDir() {
				err = walk(root, p, deep+1, f)
			}
			if err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// letters remembers the names of messages. A mailbox can hold millions, so it keeps only a number for each.
type letters struct {
	seed maphash.Seed
	all  map[uint64]struct{}
}

func (l *letters) number(p string) uint64 { return maphash.String(l.seed, message(p)) }

func (l *letters) has(p string) bool { _, ok := l.all[l.number(p)]; return ok }

// lettersIn reads which messages are in a mailbox.
func lettersIn(box *os.Root) (*letters, error) {
	l := &letters{maphash.MakeSeed(), map[uint64]struct{}{}}
	return l, walk(box, ".", 0, func(p string, st fs.FileInfo) error {
		if !st.IsDir() {
			l.all[l.number(p)] = struct{}{}
		}
		return nil
	})
}

// onlyNew passes on the messages of a mailbox that are not there any more. have knows those that are.
func onlyNew(w io.Writer, r io.Reader, have *letters) error {
	out := tar.NewWriter(w)
	for in := tar.NewReader(r); ; {
		h, err := in.Next()
		if err == io.EOF {
			return out.Close()
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg || h.Typeflag == tar.TypeReg && have.has(h.Name) {
			continue
		}
		if err := out.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
	}
}
