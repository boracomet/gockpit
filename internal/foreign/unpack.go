// Package foreign reads the backups of other hosting panels. It turns an archive into the layout of our own backups, so
// that it comes back the same way. Everything in an archive is hostile: names, links, sizes, and what its files say.
// All work happens below one folder that only root may enter, through os.Root, which never follows a link out of it.
package foreign

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/boracomet/gockpit/internal/core"
)

var (
	errBroken  = core.Bad("file", core.T("The archive is damaged or not complete.", "Arşiv bozuk ya da eksik."))
	errTooBig  = core.Conflict(core.T("What is in this archive does not fit on this server.", "Bu arşivdekiler bu sunucuya sığmıyor."))
	errUnknown = core.Bad("file", core.T("This is not a backup this panel can read. It knows cPanel, Plesk and CyberPanel, and archives with the files of one website.", "Panel bu yedeği okuyamıyor. cPanel, Plesk ve CyberPanel yedeklerini ve tek bir sitenin dosyalarını içeren arşivleri tanır."))
)

// budget is what may still be written. It stops small archives that grow without an end.
type budget struct {
	bytes   int64
	entries int
	skipped int // devices, links that lead away, names that make no sense
}

func (b *budget) entry() error {
	if b.entries--; b.entries < 0 {
		return errTooBig
	}
	return nil
}

// plain opens whatever compression a file has. The second answer says what is inside: tar, zip or something else.
func plain(r io.Reader) (io.Reader, string, func(), error) {
	b, done := bufio.NewReaderSize(r, 256<<10), func() {}
	for range 3 { // an archive inside another one happens
		head, _ := b.Peek(262)
		switch {
		case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
			z, err := gzip.NewReader(b)
			if err != nil {
				return nil, "", done, errBroken
			}
			b = bufio.NewReaderSize(z, 256<<10)
		case bytes.HasPrefix(head, []byte{0x28, 0xb5, 0x2f, 0xfd}):
			z, err := zstd.NewReader(b, zstd.WithDecoderMaxWindow(128<<20), zstd.WithDecoderConcurrency(1))
			if err != nil {
				return nil, "", done, errBroken
			}
			was := done
			done = func() { z.Close(); was() }
			b = bufio.NewReaderSize(z, 256<<10)
		case bytes.HasPrefix(head, []byte("BZh")):
			b = bufio.NewReaderSize(bzip2.NewReader(b), 256<<10)
		case len(head) == 262 && string(head[257:262]) == "ustar":
			return b, "tar", done, nil
		case bytes.HasPrefix(head, []byte("PK\x03\x04")):
			return b, "zip", done, nil
		default:
			return b, "", done, nil
		}
	}
	return nil, "", done, errBroken
}

// inside makes a name of an archive one below its folder. Names that try to leave are no names.
func inside(name string) (string, bool) {
	if len(name) > 4000 || strings.ContainsRune(name, 0) || strings.Count(name, "/") > 200 {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", false
		}
	}
	name = path.Clean(strings.TrimLeft(name, "/"))
	return name, name != "." && name != "/"
}

func fileMode(m fs.FileMode) fs.FileMode { return m.Perm()&0o755 | 0o600 }

// put writes one file. What an archive says about its size does not count, only what comes.
func (b *budget) put(root *os.Root, name string, mode fs.FileMode, at time.Time, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		b.skipped++
		return nil
	}
	if st, err := root.Lstat(name); err == nil && !st.IsDir() {
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode(mode))
	if err != nil {
		b.skipped++
		return nil
	}
	n, err := io.Copy(f, io.LimitReader(r, b.bytes+1))
	if err = errors.Join(err, f.Close()); err != nil {
		if errors.Is(err, errTooBig) {
			return errTooBig
		}
		if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
			return err // this server could not write
		}
		return errBroken.With(err)
	}
	if b.bytes -= n; b.bytes < 0 {
		return errTooBig
	}
	if !at.IsZero() && at.Unix() > 0 && at.Before(time.Now().Add(24*time.Hour)) {
		return root.Chtimes(name, at, at)
	}
	return nil
}

// far marks links that name a full path of the old server. Programs make such links into their own folder, so they get
// their new goal when everything lies in its place. Until then they lead nowhere.
const far = "\x01"

// link keeps links that stay in the archive.
func (b *budget) link(root *os.Root, name, to string) {
	if strings.HasPrefix(to, "/") && len(to) < 1000 {
		to = far + to
	}
	target := path.Join(path.Dir(name), to)
	if to == "" || target == ".." || strings.HasPrefix(target, "../") || root.MkdirAll(path.Dir(name), 0o755) != nil {
		b.skipped++
		return
	}
	if st, err := root.Lstat(name); err == nil && !st.IsDir() {
		_ = root.Remove(name)
	}
	if root.Symlink(to, name) != nil {
		b.skipped++
	}
}

// unpack writes an archive into a folder of root.
func (b *budget) unpack(root *os.Root, file, to string) error {
	f, err := root.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := root.MkdirAll(to, 0o755); err != nil {
		return err
	}
	sub, err := root.OpenRoot(to)
	if err != nil {
		return err
	}
	defer sub.Close()
	r, kind, done, err := plain(f)
	defer done()
	if err != nil {
		return err
	}
	switch kind {
	case "tar":
		return b.untar(sub, r)
	case "zip":
		st, err := f.Stat()
		if err != nil {
			return err
		}
		return b.unzip(sub, f, st.Size())
	}
	return errUnknown
}

func (b *budget) untar(root *os.Root, r io.Reader) error {
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errBroken.With(err)
		}
		if err := b.entry(); err != nil {
			return err
		}
		name, ok := inside(h.Name)
		if !ok {
			if h.Typeflag != tar.TypeDir {
				b.skipped++
			}
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if root.MkdirAll(name, 0o755) != nil {
				b.skipped++
			}
		case tar.TypeReg:
			if err := b.put(root, name, h.FileInfo().Mode(), h.ModTime, t); err != nil {
				return err
			}
		case tar.TypeSymlink:
			b.link(root, name, h.Linkname)
		case tar.TypeLink:
			if old, ok := inside(h.Linkname); !ok || root.MkdirAll(path.Dir(name), 0o755) != nil || root.Link(old, name) != nil {
				b.skipped++
			}
		default:
			b.skipped++
		}
	}
}

// index lets the list of names in a zip be only so long: it is read into memory as a whole, before anybody can count.
type index struct {
	io.ReaderAt
	left int64
}

const mostIndex = 32 << 20

func (x *index) ReadAt(p []byte, at int64) (int, error) {
	if x.left -= int64(len(p)); x.left < 0 {
		return 0, ErrHuge
	}
	return x.ReaderAt.ReadAt(p, at)
}

func (b *budget) unzip(root *os.Root, f io.ReaderAt, size int64) error {
	list := &index{f, mostIndex}
	z, err := zip.NewReader(list, size)
	if list.left < 0 {
		return ErrHuge
	}
	if err != nil {
		return errBroken.With(err)
	}
	list.left = math.MaxInt64 // from here on files are read, and those are counted
	for _, x := range z.File {
		if err := b.entry(); err != nil {
			return err
		}
		name, ok := inside(strings.ReplaceAll(x.Name, `\`, "/"))
		if !ok {
			b.skipped++
			continue
		}
		m := x.Mode()
		if m.IsDir() {
			if root.MkdirAll(name, 0o755) != nil {
				b.skipped++
			}
			continue
		}
		if !m.IsRegular() && m&fs.ModeSymlink == 0 {
			b.skipped++
			continue
		}
		r, err := x.Open()
		if err != nil {
			return errBroken.With(err)
		}
		if m&fs.ModeSymlink != 0 {
			to, _ := io.ReadAll(io.LimitReader(r, 4000))
			b.link(root, name, string(to))
		} else {
			err = b.put(root, name, m, x.Modified, r)
		}
		if err = errors.Join(err, r.Close()); err != nil {
			return err
		}
	}
	return nil
}
