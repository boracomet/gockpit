package engine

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
	"syscall"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"

	"github.com/boracomet/gockpit/internal/core"
)

// An archive from another panel is written by somebody we do not know. Nothing in it decides where a file lands: names
// are cut to what lies below the folder, links are only written down, and there is an end to sizes and numbers.

// unpacker writes the content of archives below root.
type unpacker struct {
	root  *os.Root
	left  int64             // bytes that may still be written
	wrote int64             // bytes that were written
	fresh int64             // of them, since somebody last looked at the disk
	files int               // names that may still be made
	links map[string]string // where a link lies and where it leads. They are made last, when nothing is written any more.
	held  int               // what links takes in memory
	odd   int               // names, devices and the like that were left out
}

var (
	errTooMuch = core.Conflict(core.T("There is not enough room on this server to unpack the archive.", "Arşivi açmak için bu sunucuda yeterli yer yok."))
	errTooMany = core.Conflict(core.T("The archive holds too many files.", "Arşivde çok fazla dosya var."))
	errArchive = core.Bad("file", core.T("This archive is damaged or not of a kind the panel can open.", "Bu arşiv bozuk ya da panelin açabildiği bir türde değil."))
)

const (
	mostFiles = 5_000_000
	mostDepth = 60
	mostHeld  = 32 << 20 // bytes of names that stay in memory
	block     = 4 << 10  // what even an empty file takes
)

// roomOn counts what may be written to a disk: a tenth of it stays free, and at least 1 GB.
func roomOn(root *os.Root) (left, files int64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root.Name(), &st); err != nil {
		return 0, 0, err
	}
	size := int64(st.Bsize)
	files = mostFiles
	if st.Files > 0 { // some file systems do not count
		files = min(files, int64(st.Ffree)/2)
	}
	return int64(st.Bavail)*size - max(int64(st.Blocks)*size/10, 1<<30), files, nil
}

func roomFor(root *os.Root) (*unpacker, error) {
	left, files, err := roomOn(root)
	if err != nil {
		return nil, err
	}
	if left <= 0 {
		return nil, errTooMuch
	}
	return &unpacker{root: root, left: left, files: int(files), links: map[string]string{}}, nil
}

// spend counts what was written. Others write as well, so it looks at the disk again from time to time.
func (u *unpacker) spend(n int64) error {
	u.wrote += n
	u.left -= n
	if u.fresh += n; u.fresh > 64<<20 {
		u.fresh = 0
		left, _, err := roomOn(u.root)
		if err != nil {
			return err
		}
		u.left = min(u.left, left)
	}
	if u.left < 0 {
		return errTooMuch
	}
	return nil
}

// copy writes as long as there is room.
func (u *unpacker) copy(w io.Writer, r io.Reader) error {
	for {
		n, err := io.CopyN(w, r, min(64<<20, u.left+1))
		if e := u.spend(n); e != nil {
			return e
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// tame cuts a name out of an archive to a path below the folder. An empty answer means that it cannot be used.
func tame(name string) string {
	if len(name) > 4000 || strings.ContainsRune(name, 0) {
		return ""
	}
	name = strings.Trim(name, "/")
	for p := range strings.SplitSeq(name, "/") {
		if p == ".." || len(p) > 255 {
			return ""
		}
	}
	name = path.Clean(name)
	if name == "." || strings.Count(name, "/") > mostDepth {
		return ""
	}
	return name
}

// decompressed finds out how a stream is packed. Whoever reads it sets the limits.
func decompressed(r io.Reader) (io.Reader, error) {
	b := bufio.NewReaderSize(r, 256<<10)
	head, _ := b.Peek(4)
	switch {
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		return gzip.NewReader(b)
	case bytes.HasPrefix(head, []byte("BZh")):
		return bzip2.NewReader(b), nil
	case bytes.HasPrefix(head, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		d, err := zstd.NewReader(b, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(256<<20), zstd.WithDecoderMaxWindow(128<<20))
		if err != nil {
			return nil, err
		}
		return d.IOReadCloser(), nil
	}
	return b, nil
}

// archive unpacks a file into the folder to. keep may leave names out.
func (u *unpacker) archive(from, to string, keep func(name string) bool) error {
	f, err := u.root.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil {
		return errArchive.With(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if string(head) == "PK\x03\x04" {
		st, err := f.Stat()
		if err != nil {
			return err
		}
		return u.zip(f, st.Size(), to, keep)
	}
	r, err := decompressed(f)
	if err != nil {
		return errArchive.With(err)
	}
	if c, ok := r.(io.Closer); ok {
		defer c.Close()
	}
	return u.tar(r, to, keep)
}

func (u *unpacker) tar(r io.Reader, to string, keep func(name string) bool) error {
	n := 0
	for t := tar.NewReader(r); ; n++ {
		h, err := t.Next()
		if err == io.EOF {
			if n == 0 {
				return errArchive
			}
			return nil
		}
		if err != nil {
			return errArchive.With(err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := tame(h.Name)
		if name == "" {
			if path.Clean(h.Name) != "." && path.Clean(h.Name) != "/" {
				u.odd++
			}
			continue
		}
		if keep != nil && !keep(name) {
			continue
		}
		at := path.Join(to, name)
		switch h.Typeflag {
		case tar.TypeDir:
			err = u.dir(at)
		case tar.TypeReg:
			err = u.file(at, t, h.FileInfo())
		case tar.TypeSymlink:
			err = u.link(at, h.Linkname)
		case tar.TypeLink:
			err = u.same(path.Join(to, tame(h.Linkname)), at)
		default:
			u.odd++
		}
		if err != nil {
			return err
		}
	}
}

// index lets the list of names in a zip file be only so long: it is read into memory as a whole.
type index struct {
	io.ReaderAt
	left int64
}

func (x *index) ReadAt(b []byte, at int64) (int, error) {
	if x.left -= int64(len(b)); x.left < 0 {
		return 0, errTooMany
	}
	return x.ReaderAt.ReadAt(b, at)
}

func (u *unpacker) zip(r io.ReaderAt, size int64, to string, keep func(name string) bool) error {
	x := &index{r, mostHeld}
	z, err := zip.NewReader(x, size)
	if x.left < 0 {
		return errTooMany
	}
	if err != nil {
		return errArchive.With(err)
	}
	x.left = math.MaxInt64
	for _, x := range z.File {
		raw := strings.ReplaceAll(x.Name, `\`, "/") // archives from Windows
		name := tame(raw)
		if name == "" {
			u.odd++
			continue
		}
		if keep != nil && !keep(name) {
			continue
		}
		at, st := path.Join(to, name), x.FileInfo()
		if strings.HasSuffix(raw, "/") || st.IsDir() {
			if err := u.dir(at); err != nil {
				return err
			}
			continue
		}
		if !st.Mode().IsRegular() && st.Mode()&fs.ModeSymlink == 0 {
			u.odd++
			continue
		}
		if err := func() error {
			f, err := x.Open()
			if err != nil {
				return errArchive.With(err)
			}
			defer f.Close()
			if st.Mode()&fs.ModeSymlink != 0 {
				target, err := io.ReadAll(io.LimitReader(f, 4097))
				if err != nil {
					return errArchive.With(err)
				}
				return u.link(at, string(target))
			}
			return u.file(at, f, st)
		}(); err != nil {
			return err
		}
	}
	return nil
}

func (u *unpacker) count() error {
	if u.files--; u.files < 0 {
		return errTooMany
	}
	return u.spend(block)
}

// folder makes a folder and those above it.
func (u *unpacker) folder(at string) error {
	for d := at; d != "."; d = path.Dir(d) {
		if _, err := u.root.Lstat(d); err == nil {
			break
		}
		if err := u.count(); err != nil {
			return err
		}
	}
	return u.root.MkdirAll(at, 0o755)
}

// inTheWay tells that a file lies where a folder is wanted.
func inTheWay(err error) bool {
	return errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EEXIST)
}

func (u *unpacker) dir(at string) error {
	if st, err := u.root.Lstat(at); err == nil && !st.IsDir() {
		u.odd++
		return nil
	}
	if err := u.folder(at); inTheWay(err) {
		u.odd++
	} else if err != nil {
		return err
	}
	return nil
}

// file writes one file. The size an archive promises counts for nothing, only what really comes does.
func (u *unpacker) file(at string, r io.Reader, st fs.FileInfo) error {
	if err := u.count(); err != nil {
		return err
	}
	if err := u.folder(path.Dir(at)); err != nil {
		if inTheWay(err) {
			u.odd++ // a file lies where this one wants a folder
			return nil
		}
		return err
	}
	if old, err := u.root.Lstat(at); err == nil {
		if old.IsDir() {
			u.odd++
			return nil
		}
		if err := u.root.Remove(at); err != nil {
			return err
		}
	}
	f, err := u.root.OpenFile(at, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	err = u.copy(f, r)
	// Nobody but the owner may write, and nothing may run as somebody else.
	if err = errors.Join(err, f.Chmod(st.Mode().Perm()&0o755|0o600), f.Close()); err != nil {
		if errors.Is(err, errTooMuch) || errors.Is(err, syscall.ENOSPC) {
			return errTooMuch
		}
		return errArchive.With(err)
	}
	return u.root.Chtimes(at, st.ModTime(), st.ModTime())
}

func (u *unpacker) link(at, target string) error {
	if target == "" || len(target) > 4096 || strings.ContainsRune(target, 0) || !utf8.ValidString(target) {
		u.odd++
		return nil
	}
	if err := u.count(); err != nil {
		return err
	}
	if u.held += len(at) + len(target) + 100; u.held > mostHeld {
		return errTooMany
	}
	u.links[at] = target
	return nil
}

// same copies a file that the archive holds only once, under two names.
func (u *unpacker) same(from, at string) error {
	f, err := u.root.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		u.odd++
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || from == at {
		u.odd++
		return nil
	}
	return u.file(at, f, st)
}
