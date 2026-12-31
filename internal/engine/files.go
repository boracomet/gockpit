package engine

import (
	"archive/tar"
	"archive/zip"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/boracomet/gockpit/internal/core"
)

// File is one entry of a folder.
type File struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Link bool   `json:"link,omitempty"`
	Size int64  `json:"size"`
	Mode string `json:"mode"`
	At   int64  `json:"at"`
}

const (
	maxEdit = 2 << 20
	trash   = ".trash"
)

// box is the home folder of a customer. os.Root keeps every path inside it, whatever links are in there, so root can
// work on files the customer controls.
type box struct {
	*os.Root
	uid, gid int
}

func openBox(account string) (*box, error) {
	if _, err := owned(account); err != nil {
		return nil, err
	}
	uid, gid, err := idsOf(account)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(home(account))
	if err != nil {
		return nil, err
	}
	return &box{r, uid, gid}, nil
}

// inside opens only one folder of a home, for somebody who may see no more of it. No link leads out of there either.
func (b *box) inside(dir string) (*box, error) {
	is, err := b.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !is.IsDir() {
		return nil, core.ErrNotFound
	}
	r, err := b.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if got, err := r.Stat("."); err != nil || !os.SameFile(is, got) {
		return nil, errors.Join(core.ErrNotFound, r.Close())
	}
	return &box{r, b.uid, b.gid}, nil
}

// cut makes a path of the home one of the folder within. What lies elsewhere is not there.
func cut(within, name string) (string, error) {
	if name == within {
		return ".", nil
	}
	if rest, ok := strings.CutPrefix(name, within+"/"); ok {
		return rest, nil
	}
	return "", core.ErrNotFound
}

// openWithin opens a home, or with within only that folder of it, and says how name is called there.
func openWithin(account, within, name string) (*box, string, error) {
	b, err := openBox(account)
	if err != nil || within == "" {
		return b, name, err
	}
	defer b.Close()
	if within, err = core.Rel("within", within); err != nil {
		return nil, "", err
	}
	if name, err = cut(within, name); err != nil {
		return nil, "", err
	}
	in, err := b.inside(within)
	return in, name, err
}

func (b *box) mkdirs(dir string) error { return mkdirAll(b.Root, dir, b.uid, b.gid) }

// create opens a file for writing. New ones belong to the customer; a pipe or a device is refused.
func (b *box) create(name string) (*os.File, error) {
	if st, err := b.Stat(name); err == nil && !st.Mode().IsRegular() {
		return nil, core.Conflict(core.Tf("%s is not a file.", "%s bir dosya değil.", path.Base(name)))
	}
	f, err := b.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, err
	}
	if err := f.Chown(b.uid, b.gid); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func (b *box) open(name string) (*os.File, os.FileInfo, error) {
	f, err := b.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = core.ErrNotFound
	}
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return f, st, nil
}

// folder opens a folder and nothing else: opening a pipe would wait for somebody at the other end.
func (b *box) folder(name string) (*os.File, error) {
	return b.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
}

// readable turns the errors of files into sentences.
func readable(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return core.ErrNotFound.With(err)
	case errors.Is(err, fs.ErrExist):
		return core.Conflict(core.T("Something with this name is already there.", "Bu adda bir şey zaten var.")).With(err)
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return core.Conflict(core.T("There is no space left.", "Yer kalmadı.")).With(err)
	case errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EISDIR), errors.Is(err, syscall.ENOTDIR):
		return core.Conflict(core.T("This does not work with a folder.", "Bu, bir klasörle yapılamaz.")).With(err)
	case strings.Contains(err.Error(), "escapes from parent"):
		return core.Conflict(core.T("This link leads out of your files.", "Bu bağlantı dosyalarınızın dışına çıkıyor.")).With(err)
	}
	return err
}

type fileArgs struct {
	Account string
	Path    string
	To      string
	Paths   []string
	Text    string
	Mode    string
	Most    int64  // bytes that may be added, 0 = no limit
	Within  string // the only folder these paths may be in, "" = the whole home
	home    *box   // where the bin is
}

func (e *Engine) files() {
	op := func(name string, f func(b *box, in fileArgs) (any, error)) {
		add(e, name, func(ctx context.Context, in fileArgs, _ func(string)) (any, error) {
			var err error
			if in.Path, err = core.Rel("path", in.Path); err != nil {
				return nil, err
			}
			if in.To, err = core.Rel("to", in.To); err != nil {
				return nil, err
			}
			for i, p := range in.Paths {
				if in.Paths[i], err = core.Rel("paths", p); err != nil {
					return nil, err
				}
				if in.Paths[i] == "." || in.Paths[i] == "sites" {
					return nil, core.Conflict(core.T("This folder has to stay.", "Bu klasör kalmalı."))
				}
			}
			b, err := openBox(in.Account)
			if err != nil {
				return nil, err
			}
			defer b.Close()
			in.home = b
			if in.Within != "" {
				if b, err = in.narrow(b, name); err != nil {
					return nil, readable(err)
				}
				defer b.Close()
			}
			out, err := f(b, in)
			return out, readable(err)
		})
	}
	op("files.list", listFiles)
	op("files.read", func(b *box, in fileArgs) (any, error) {
		f, st, err := b.open(in.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if st.Size() > maxEdit {
			return nil, core.Conflict(core.T("This file is too large for the editor. Download it instead.", "Bu dosya düzenleyici için çok büyük. Bunun yerine indirin."))
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxEdit))
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(raw) || slices.Contains(raw, 0) {
			return nil, core.Conflict(core.T("This is not a text file.", "Bu bir metin dosyası değil."))
		}
		return map[string]any{"text": string(raw), "size": st.Size(), "at": st.ModTime().Unix()}, nil
	})
	op("files.write", func(b *box, in fileArgs) (any, error) {
		if len(in.Text) > maxEdit {
			return nil, core.Conflict(core.T("This text is too long.", "Bu metin çok uzun."))
		}
		f, err := b.create(in.Path)
		if err != nil {
			return nil, err
		}
		_, err = f.WriteString(in.Text)
		return nil, errors.Join(err, f.Close())
	})
	op("files.mkdir", func(b *box, in fileArgs) (any, error) {
		if err := b.Mkdir(in.Path, 0o755); err != nil {
			return nil, err
		}
		return nil, b.Lchown(in.Path, b.uid, b.gid)
	})
	op("files.move", func(b *box, in fileArgs) (any, error) {
		if in.Path == "." || in.Within == "" && (in.Path == "sites" || path.Dir(in.Path) == "sites") {
			return nil, core.Conflict(core.T("The folder of a site keeps its name.", "Bir sitenin klasörünün adı değişmez."))
		}
		if _, err := b.Lstat(in.To); err == nil {
			return nil, fs.ErrExist
		}
		return nil, b.Rename(in.Path, in.To)
	})
	op("files.chmod", func(b *box, in fileArgs) (any, error) {
		n, err := strconv.ParseUint(in.Mode, 8, 32)
		if err != nil || n > 0o777 {
			return nil, core.Bad("mode", core.T("Use three digits such as 644 or 755.", "644 ya da 755 gibi üç rakam kullanın."))
		}
		return nil, b.Chmod(in.Path, os.FileMode(n))
	})
	op("files.remove", func(b *box, in fileArgs) (any, error) {
		for _, p := range in.Paths {
			if in.Within == "" && path.Dir(p) == "sites" {
				return nil, core.Conflict(core.T("Delete the site itself, and its folder goes with it.", "Sitenin kendisini silin, klasörü de onunla gider."))
			}
			if p == trash || strings.HasPrefix(p, trash+"/") {
				if err := b.RemoveAll(p); err != nil {
					return nil, err
				}
				continue
			}
			to := trash + "/" + time.Now().Format("2006-01-02_15-04-05.000")
			if err := in.home.mkdirs(to); err != nil {
				return nil, err
			}
			if err := carry(b, p, in.home, to+"/"+path.Base(p)); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	op("files.zip", func(b *box, in fileArgs) (any, error) { return nil, b.zip(in.Paths, in.To, in.Most) })
	op("files.unzip", func(b *box, in fileArgs) (any, error) { return nil, b.unzip(in.Path, in.To, in.Most) })
}

// narrow makes the call one for the folder in.Within alone.
func (in *fileArgs) narrow(b *box, op string) (_ *box, err error) {
	if in.Within, err = core.Rel("within", in.Within); err != nil {
		return nil, err
	}
	if len(in.Paths) == 0 {
		if in.Path, err = cut(in.Within, in.Path); err != nil {
			return nil, err
		}
	}
	if op == "files.move" || op == "files.zip" || op == "files.unzip" {
		if in.To, err = cut(in.Within, in.To); err != nil {
			return nil, err
		}
	}
	for i, p := range in.Paths {
		if in.Paths[i], err = cut(in.Within, p); err != nil {
			return nil, err
		}
	}
	if slices.Contains(in.Paths, ".") || in.Path == "." && op != "files.list" && op != "files.chmod" && len(in.Paths) == 0 {
		return nil, core.Conflict(core.T("This folder has to stay.", "Bu klasör kalmalı."))
	}
	return b.inside(in.Within)
}

// carry moves something from one box to another one on the same disk.
func carry(from *box, name string, to *box, at string) error {
	if from == to {
		return from.Rename(name, at)
	}
	a, err := from.folder(path.Dir(name))
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := to.folder(path.Dir(at))
	if err != nil {
		return err
	}
	defer b.Close()
	return unix.Renameat(int(a.Fd()), path.Base(name), int(b.Fd()), path.Base(at))
}

func listFiles(b *box, in fileArgs) (any, error) {
	d, err := b.folder(in.Path)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	all, err := d.ReadDir(20_000)
	if err != nil && err != io.EOF {
		return nil, err
	}
	out := []File{}
	for _, x := range all {
		st, err := x.Info()
		if err != nil {
			continue
		}
		f := File{Name: x.Name(), Dir: st.IsDir(), Size: st.Size(), Mode: fmt.Sprintf("%03o", st.Mode().Perm()), At: st.ModTime().Unix(), Link: st.Mode()&fs.ModeSymlink != 0}
		if f.Link {
			if to, err := b.Stat(path.Join(in.Path, x.Name())); err == nil {
				f.Dir = to.IsDir()
			}
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b File) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

var errFull = core.Conflict(core.T("This needs more space than your package has left.", "Bunun için paketinizde kalan yerden fazlası gerekiyor."))

// atMost copies until a budget is used up.
func atMost(w io.Writer, r io.Reader, left *int64, limited bool) error {
	if !limited {
		_, err := io.Copy(w, r)
		return err
	}
	n, err := io.Copy(w, io.LimitReader(r, *left+1))
	if *left -= n; *left < 0 {
		return errFull
	}
	return err
}

func (b *box) zip(paths []string, to string, most int64) error {
	f, err := b.create(to)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	left := most
	for _, p := range paths {
		base := path.Dir(p)
		err := fs.WalkDir(b.FS(), p, func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel := strings.TrimPrefix(strings.TrimPrefix(name, base), "/")
			if d.IsDir() {
				if name != p && isCopies(name) {
					return fs.SkipDir // they can be made again at any time
				}
				_, err := z.Create(rel + "/")
				return err
			}
			if !d.Type().IsRegular() || name == to {
				return nil
			}
			src, st, err := b.open(name)
			if err != nil {
				return err
			}
			defer src.Close()
			h, err := zip.FileInfoHeader(st)
			if err != nil {
				return err
			}
			h.Name, h.Method = rel, zip.Deflate
			w, err := z.CreateHeader(h)
			if err != nil {
				return err
			}
			return atMost(w, src, &left, most > 0)
		})
		if err != nil {
			_ = b.Remove(to)
			return err
		}
	}
	return z.Close()
}

// unzip opens .zip, .tar and .tar.gz. Links inside are left out: a path through one could lead somewhere else.
func (b *box) unzip(from, to string, most int64) error {
	f, st, err := b.open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	left := most
	put := func(name string, dir bool, mode fs.FileMode, r io.Reader) error {
		rel, err := core.Rel("path", name)
		if err != nil || rel == "." {
			return err
		}
		at := path.Join(to, rel)
		if dir {
			return b.mkdirs(at)
		}
		if d := path.Dir(at); d != "." {
			if err := b.mkdirs(d); err != nil {
				return err
			}
		}
		w, err := b.create(at)
		if err != nil {
			return err
		}
		err = atMost(w, r, &left, most > 0)
		if mode&0o100 != 0 {
			err = errors.Join(err, w.Chmod(0o755))
		}
		return errors.Join(err, w.Close())
	}
	if strings.HasSuffix(strings.ToLower(from), ".zip") {
		z, err := zip.NewReader(f, st.Size())
		if err != nil {
			return core.Conflict(core.T("This archive is damaged.", "Bu arşiv bozuk.")).With(err)
		}
		for _, x := range z.File {
			if m := x.Mode(); !m.IsRegular() && !m.IsDir() {
				continue
			}
			r, err := x.Open()
			if err != nil {
				return err
			}
			err = put(x.Name, x.Mode().IsDir(), x.Mode(), r)
			_ = r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	var r io.Reader = f
	if l := strings.ToLower(from); strings.HasSuffix(l, "gz") {
		if r, err = gzip.NewReader(f); err != nil {
			return core.Conflict(core.T("This archive is damaged.", "Bu arşiv bozuk.")).With(err)
		}
	} else if !strings.HasSuffix(l, ".tar") {
		return core.Conflict(core.T("Only .zip, .tar and .tar.gz can be opened here.", "Burada yalnızca .zip, .tar ve .tar.gz açılabilir."))
	}
	for t := tar.NewReader(r); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return core.Conflict(core.T("This archive is damaged.", "Bu arşiv bozuk.")).With(err)
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
			continue
		}
		if err := put(h.Name, h.Typeflag == tar.TypeDir, fs.FileMode(h.Mode), t); err != nil {
			return err
		}
	}
}

func (e *Engine) fileGet(w http.ResponseWriter, r *http.Request) {
	err := func() error {
		name, err := core.Rel("path", r.URL.Query().Get("path"))
		if err != nil {
			return err
		}
		b, name, err := openWithin(r.URL.Query().Get("account"), r.URL.Query().Get("within"), name)
		if err != nil {
			return err
		}
		defer b.Close()
		f, st, err := b.open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		_, _ = io.CopyN(w, f, st.Size())
		return nil
	}()
	if err != nil {
		fail(w, readable(err))
	}
}

func (e *Engine) filePut(w http.ResponseWriter, r *http.Request) {
	err := func() error {
		name, err := core.Rel("path", r.URL.Query().Get("path"))
		if err != nil {
			return err
		}
		most, _ := strconv.ParseInt(r.URL.Query().Get("most"), 10, 64)
		b, name, err := openWithin(r.URL.Query().Get("account"), r.URL.Query().Get("within"), name)
		if err != nil {
			return err
		}
		defer b.Close()
		if d := path.Dir(name); d != "." {
			if err := b.mkdirs(d); err != nil {
				return err
			}
		}
		// The old file stays whole until the new one has arrived completely.
		part := path.Join(path.Dir(name), ".upload-"+core.Secret(5))
		f, err := b.create(part)
		if err != nil {
			return err
		}
		left := most
		err = errors.Join(atMost(f, r.Body, &left, most > 0), f.Close())
		if err == nil {
			err = b.Rename(part, name)
		}
		if err != nil {
			_ = b.Remove(part)
		}
		return err
	}()
	if err != nil {
		fail(w, readable(err))
	}
}
