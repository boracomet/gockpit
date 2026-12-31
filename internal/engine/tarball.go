package engine

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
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
	err := fs.WalkDir(sub.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		st, err := sub.Lstat(p)
		if err != nil {
			return err
		}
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

// onlyNew passes on the messages of a mailbox that are not there any more. have holds the names of those that are.
func onlyNew(w io.Writer, r io.Reader, have map[string]bool) error {
	out := tar.NewWriter(w)
	for in := tar.NewReader(r); ; {
		h, err := in.Next()
		if err == io.EOF {
			return out.Close()
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg || h.Typeflag == tar.TypeReg && have[message(path.Base(h.Name))] {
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
