package files

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
)

const (
	mostEntries = 500_000
	mostPeek    = 5000 // what is shown of an archive
)

var (
	errKind   = core.Conflict(core.T("This kind of archive cannot be opened here. Zip, tar, tar.gz, tar.bz2, tar.xz and tar.zst can.", "Bu tür bir arşiv burada açılamaz. Zip, tar, tar.gz, tar.bz2, tar.xz ve tar.zst açılabilir."))
	errLocked = core.Conflict(core.T("This archive is locked with a password and cannot be opened here.", "Bu arşiv parolayla kilitli, burada açılamaz."))
	errMany   = core.Conflict(core.T("There are too many files in this archive.", "Bu arşivde çok fazla dosya var."))
)

// packs are the kinds of archive this server can make.
func packs() []string {
	out := []string{"zip", "tar.gz"}
	if tool("zstd") != "" {
		out = append(out, "tar.zst")
	}
	return append(out, "tar")
}

func tool(name string) string {
	for _, dir := range []string{"/usr/bin/", "/bin/", "/opt/homebrew/bin/"} {
		if st, err := os.Stat(dir + name); err == nil && st.Mode().IsRegular() {
			return dir + name
		}
	}
	return ""
}

// KindOf tells the kind of an archive by its name, "" when it is none that can be opened.
func KindOf(name string) string {
	l := strings.ToLower(name)
	for _, k := range [][2]string{{".zip", "zip"}, {".tar.gz", "tar.gz"}, {".tgz", "tar.gz"}, {".tar.zst", "tar.zst"}, {".tzst", "tar.zst"}, {".tar.xz", "tar.xz"}, {".txz", "tar.xz"}, {".tar.bz2", "tar.bz2"}, {".tbz2", "tar.bz2"}, {".tbz", "tar.bz2"}, {".tar", "tar"}, {".jar", "zip"}, {".war", "zip"}} {
		if strings.HasSuffix(l, k[0]) {
			return k[1]
		}
	}
	return ""
}

// Packing

// packer writes one kind of archive.
type packer interface {
	add(name string, st fs.FileInfo, link string, body io.Reader) error
	Close() error
}

type zipper struct{ *zip.Writer }

func (z zipper) add(name string, st fs.FileInfo, link string, body io.Reader) error {
	h, err := zip.FileInfoHeader(st)
	if err != nil {
		return err
	}
	if h.Name = name; st.IsDir() {
		h.Name += "/"
	} else if h.Method = zip.Deflate; pressed(name) {
		h.Method = zip.Store
	}
	w, err := z.CreateHeader(h)
	if err != nil || st.IsDir() {
		return err
	}
	if link != "" {
		_, err = io.WriteString(w, link)
		return err
	}
	_, err = io.Copy(w, body)
	return err
}

// pressed are files that do not get smaller any more.
func pressed(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".mp4", ".webm", ".mov", ".mp3", ".zip", ".gz", ".zst", ".xz", ".bz2", ".7z", ".rar", ".woff2":
		return true
	}
	return false
}

type tarrer struct {
	*tar.Writer
	under io.Closer
}

func (t tarrer) add(name string, st fs.FileInfo, link string, body io.Reader) error {
	h := &tar.Header{Name: name, Mode: int64(st.Mode().Perm()), ModTime: st.ModTime().Truncate(time.Second), Typeflag: tar.TypeReg, Size: st.Size(), Format: tar.FormatPAX}
	switch {
	case st.IsDir():
		h.Typeflag, h.Size, h.Name = tar.TypeDir, 0, name+"/"
	case link != "":
		h.Typeflag, h.Size, h.Linkname = tar.TypeSymlink, 0, link
	}
	if !utf8.ValidString(name) || !utf8.ValidString(link) {
		h.Format = tar.FormatGNU // the other one wants text
	}
	if err := t.WriteHeader(h); err != nil || h.Size == 0 {
		return err
	}
	// The size stands before the content, so a file that shrinks meanwhile is filled up.
	n, err := io.Copy(t.Writer, io.LimitReader(body, h.Size))
	if err == nil && n < h.Size {
		_, err = io.CopyN(t.Writer, nothing{}, h.Size-n)
	}
	return err
}

func (t tarrer) Close() error {
	err := t.Writer.Close()
	if t.under != nil {
		err = errors.Join(err, t.under.Close())
	}
	return err
}

type nothing struct{}

func (nothing) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func newPacker(ctx context.Context, kind string, w io.Writer) (packer, error) {
	switch kind {
	case "zip":
		return zipper{zip.NewWriter(w)}, nil
	case "tar":
		return tarrer{tar.NewWriter(w), nil}, nil
	case "tar.gz":
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed+2)
		return tarrer{tar.NewWriter(z), z}, nil
	case "tar.zst":
		if tool("zstd") == "" {
			break
		}
		p, err := pipeTo(ctx, w, tool("zstd"), "-q", "-c")
		if err != nil {
			return nil, err
		}
		return tarrer{tar.NewWriter(p), p}, nil
	}
	return nil, core.Bad("kind", core.T("This kind of archive cannot be made here.", "Bu tür bir arşiv burada yapılamaz."))
}

// outward is a program that packs what is written to it.
type outward struct {
	io.WriteCloser
	run *exec.Cmd
}

func pipeTo(ctx context.Context, w io.Writer, name string, args ...string) (*outward, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout, c.Env, c.WaitDelay = w, []string{}, 5*time.Second
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	return &outward{in, c}, c.Start()
}

func (o *outward) Close() error { return errors.Join(o.WriteCloser.Close(), o.run.Wait()) }

// copies tells whether this is the folder where a website keeps the smaller copies of its pictures.
func copies(name string) bool {
	ok, _ := path.Match("sites/*/"+pictures.Folder, name)
	return ok
}

// through writes several things into an archive. skip is the archive itself, when it lies among them.
func (h *Home) through(j *job, paths []string, z packer, skip string) error {
	for _, p := range paths {
		base := path.Dir(p)
		n := 0
		err := h.walk(j, p, func(name string, st fs.FileInfo) error {
			if ours(p, name) || name != p && copies(name) {
				return fs.SkipDir // copies of pictures can be made again at any time
			}
			if n++; n > mostEntries {
				return errMany
			}
			rel := strings.TrimPrefix(strings.TrimPrefix(name, base), "/")
			if p == "." {
				rel = name
			}
			if name == skip || rel == "." {
				return nil
			}
			link := ""
			switch {
			case st.IsDir():
				return z.add(rel, st, "", nil)
			case st.Mode().Type() == fs.ModeSymlink:
				var err error
				if link, err = h.root.Readlink(name); err != nil || link == "" {
					return gone(err)
				}
				return z.add(rel, st, link, nil)
			case !st.Mode().IsRegular():
				j.out++
				return nil
			}
			f, st, err := h.open(name)
			if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
				j.out++
				return nil
			}
			if err != nil {
				return err
			}
			defer f.Close()
			return z.add(rel, st, "", &steady{j, f, Show(path.Base(name))})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// steady reports what is read, and ends when somebody stops the work.
type steady struct {
	j    *job
	r    io.Reader
	name string
}

func (s *steady) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if e := s.j.step(int64(n), s.name); e != nil {
		return n, e
	}
	return n, err
}

// metered asks for room before it writes.
type metered struct {
	j *job
	w io.Writer
}

func (m *metered) Write(p []byte) (int, error) {
	if err := m.j.take(int64(len(p))); err != nil {
		return 0, err
	}
	return m.w.Write(p)
}

func (h *Home) pack(j *job, in *In) (any, error) {
	if len(in.Paths) == 0 || slices.Contains(in.Paths, ".") {
		return nil, core.Bad("paths", core.T("Choose what to pack.", "Neyin paketleneceğini seçin."))
	}
	if slices.ContainsFunc(in.Paths, func(p string) bool { return p == Bin || inside(p, locked) }) {
		return nil, errStays
	}
	kind := in.Kind
	if kind == "" {
		kind = KindOf(in.To)
	}
	to := in.To
	if to == "." {
		return nil, core.Bad("to", core.T("Give the archive a name.", "Arşive bir ad verin."))
	}
	if KindOf(to) != kind {
		to += "." + kind
	}
	if in.Exists == "" && h.taken(to) {
		return nil, there(to)
	}
	s, err := h.count(j, in.Paths, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if !s.More {
		j.all = s.Bytes
	}
	f, part, err := fresh(h.root, to)
	if err != nil {
		return nil, err
	}
	err = func() error {
		buf := bufio.NewWriterSize(&metered{j, f}, 256<<10)
		z, err := newPacker(j, kind, buf)
		if err != nil {
			return err
		}
		err = h.through(j, in.Paths, z, part)
		return errors.Join(err, z.Close(), buf.Flush())
	}()
	name := ""
	if err = errors.Join(err, f.Close()); err == nil {
		name, err = settle(h.root, part, to, in.Exists)
	}
	if err != nil {
		_ = h.root.Remove(part)
		return nil, first(j, err)
	}
	return Done{Names: []string{Show(name)}, Out: j.out}, nil
}

// first keeps the reason when one mistake led to others.
func first(ctx context.Context, err error) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	for _, known := range []error{errFull, errDisk, errMany, errDeep} {
		if errors.Is(err, known) {
			return known
		}
	}
	return err
}

// Unpacking

// Entry is one thing in an archive.
type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir,omitempty"`
	To   string `json:"to,omitempty"` // a link
	Size int64  `json:"size"`
	At   int64  `json:"at"`

	name string // where it goes, cleaned
	odd  bool
	mode fs.FileMode
	at   time.Time
	open func() (io.ReadCloser, error)
}

// within cleans a name out of an archive. "/etc/passwd" and "../../x" lose what leads away from the folder they are
// unpacked in.
func within(name string) string {
	if !strings.Contains(name, "/") {
		name = strings.ReplaceAll(name, `\`, "/") // from Windows
	}
	name, _, _ = strings.Cut(name, "\x00")
	return strings.TrimPrefix(path.Clean("/"+name), "/")
}

// entries reads an archive from its beginning to its end.
func entries(ctx context.Context, f *os.File, size int64, kind string, each func(e *Entry) error) error {
	n := 0
	give := func(e *Entry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if n++; n > mostEntries {
			return errMany
		}
		if e.name = within(e.Name); e.name == "" || len(e.name) > 4000 || strings.Count(e.name, "/") > maxDepth {
			return nil
		}
		if e.Name = Show(e.name); e.at.Year() < 1980 {
			e.at = time.Time{} // whoever packed it did not say when
		} else {
			e.At = e.at.Unix()
		}
		return each(e)
	}
	if kind == "zip" {
		z, err := zip.NewReader(f, size)
		if err != nil {
			return errDamaged.With(err)
		}
		for _, x := range z.File {
			if x.Flags&1 != 0 {
				return errLocked
			}
			name := x.Name
			if x.NonUTF8 && !utf8.ValidString(name) {
				if s, err := charmap.CodePage437.NewDecoder().String(name); err == nil {
					name = s
				}
			}
			m := x.Mode()
			e := &Entry{Name: name, Dir: m.IsDir(), Size: int64(min(x.UncompressedSize64, 1<<62)), mode: m, at: x.Modified, open: x.Open}
			if m.Type() == fs.ModeSymlink && x.UncompressedSize64 < 4096 {
				if r, err := x.Open(); err == nil {
					to, _ := io.ReadAll(io.LimitReader(r, 4096))
					e.To, e.Size = string(to), 0
					_ = r.Close()
				}
			}
			e.odd = e.To == "" && !m.IsRegular() && !e.Dir
			if err := give(e); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r, end, err := opened(ctx, f, kind)
	if err != nil {
		return err
	}
	defer end()
	return tarEntries(r, give)
}

func tarEntries(r io.Reader, give func(e *Entry) error) error {
	for t := tar.NewReader(r); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errDamaged.With(err)
		}
		e := &Entry{Name: h.Name, Dir: h.Typeflag == tar.TypeDir, Size: h.Size, mode: fs.FileMode(h.Mode) & 0o777, at: h.ModTime, open: func() (io.ReadCloser, error) { return io.NopCloser(t), nil }}
		switch h.Typeflag {
		case tar.TypeSymlink:
			e.To = h.Linkname
		case tar.TypeReg, tar.TypeDir, tar.TypeGNUSparse:
		default: // devices, pipes, and second names of a file, which could mean one that is not in the archive
			e.odd = true
		}
		if err := give(e); err != nil {
			return err
		}
	}
}

// opened takes the wrapping off a tar file.
func opened(ctx context.Context, f io.Reader, kind string) (io.Reader, func(), error) {
	no := func() {}
	switch kind {
	case "tar":
		return bufio.NewReaderSize(f, 256<<10), no, nil
	case "tar.gz":
		z, err := gzip.NewReader(bufio.NewReaderSize(f, 256<<10))
		if err != nil {
			return nil, no, errDamaged.With(err)
		}
		return z, no, nil
	case "tar.bz2":
		return bzip2.NewReader(bufio.NewReaderSize(f, 256<<10)), no, nil
	case "tar.xz", "tar.zst":
		name, args := tool("xz"), []string{"-dc", "--memlimit=256MiB"}
		if kind == "tar.zst" {
			name, args = tool("zstd"), []string{"-dcq", "--memory=256MB"}
		}
		if name == "" {
			break
		}
		ctx, stop := context.WithCancel(ctx)
		c := exec.CommandContext(ctx, name, args...)
		c.Stdin, c.Env, c.WaitDelay = f, []string{}, 5*time.Second
		out, err := c.StdoutPipe()
		if err == nil {
			err = c.Start()
		}
		if err != nil {
			stop()
			return nil, no, err
		}
		return out, func() { stop(); _ = c.Wait() }, nil
	}
	return nil, no, errKind
}

// Peek is what is in an archive.
type Peek struct {
	Files   []Entry `json:"files"`
	Count   int     `json:"count"`
	Bytes   int64   `json:"bytes"`
	Folders int     `json:"folders"`
	More    bool    `json:"more,omitempty"`
}

func (h *Home) peek(j *job, in *In) (any, error) {
	f, st, err := h.open(in.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ctx, stop := context.WithTimeout(j, 25*time.Second)
	defer stop()
	out := Peek{Files: []Entry{}}
	err = entries(ctx, f, st.Size(), KindOf(in.Path), func(e *Entry) error {
		if e.Dir {
			out.Folders++
		} else {
			out.Count++
			out.Bytes += max(e.Size, 0)
		}
		if len(out.Files) < mostPeek {
			e.To = Show(e.To)
			e.open = nil
			out.Files = append(out.Files, *e)
		} else {
			out.More = true
		}
		return nil
	})
	if ctx.Err() != nil && j.Err() == nil {
		out.More, err = true, nil
	}
	return out, err
}

func (h *Home) unpack(j *job, in *In) (any, error) {
	f, st, err := h.open(in.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	kind := KindOf(in.Path)
	if kind == "" {
		return nil, errKind
	}
	to, err := h.target(j, in.To)
	if err != nil {
		return nil, err
	}
	defer to.Close()
	want := func(e *Entry) bool {
		return len(in.Paths) == 0 || slices.ContainsFunc(in.Paths, func(p string) bool { return inside(e.name, p) })
	}
	// First only a look: is there room, and is anything in the way? An archive can lie about both, so everything is
	// counted again when it is written.
	var bytes int64
	seed, seen, twice := maphash.MakeSeed(), map[uint64]struct{}{}, map[string]bool{}
	err = entries(j, f, st.Size(), kind, func(e *Entry) error {
		if !want(e) {
			return nil
		}
		if !e.Dir && e.To == "" && !e.odd { // an archive that was added to holds a name again: the later one counts
			k := maphash.String(seed, e.name)
			if _, ok := seen[k]; ok {
				twice[e.name] = true
			}
			seen[k] = struct{}{}
		}
		if bytes += max(e.Size, 0); j.limited && bytes > j.left {
			return errFull
		}
		if in.Exists == "" && !e.Dir {
			if _, err := to.Lstat(e.name); err == nil {
				return there(e.name)
			}
		}
		return nil
	})
	if err != nil {
		return nil, first(j, err)
	}
	j.all = bytes
	u := &unpacker{j: j, to: to, exists: in.Exists, twice: twice}
	seen = nil
	err = entries(j, f, st.Size(), kind, func(e *Entry) error {
		if !want(e) {
			return nil
		}
		return u.put(e)
	})
	if err != nil {
		return nil, first(j, err)
	}
	u.end()
	return Done{Names: []string{Show(in.To)}, Out: j.out}, nil
}

// target opens the folder things are unpacked in, and makes it when it is not there. It is a root of its own: nothing in
// an archive reaches a file beside it.
func (h *Home) target(j *job, dir string) (*os.Root, error) {
	if !h.taken(dir) {
		if err := j.take(block); err != nil {
			return nil, err
		}
		if err := h.root.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	return h.root.OpenRoot(dir)
}

type unpacker struct {
	j      *job
	to     *os.Root
	exists string
	links  []Entry
	twice  map[string]bool   // names that are in the archive more than once
	names  map[string]string // when things keep apart as a whole: what the first folder of each is called now
}

func (u *unpacker) put(e *Entry) error {
	if u.names != nil {
		top, rest, _ := strings.Cut(e.name, "/")
		if u.names[top] == "" {
			u.names[top] = free(top, func(n string) bool { _, err := u.to.Lstat(n); return !errors.Is(err, fs.ErrNotExist) })
		}
		e.name = path.Join(u.names[top], rest)
	}
	if e.odd {
		u.j.out++
		return nil
	}
	if e.To != "" {
		// Links come last. Until then nothing can go through one.
		if len(u.links) < 50_000 {
			u.links = append(u.links, *e)
		}
		return nil
	}
	if err := u.j.take(block); err != nil {
		return err
	}
	if e.Dir {
		return u.folders(e.name)
	}
	if err := u.folders(path.Dir(e.name)); err != nil {
		return err
	}
	if u.exists == "skip" {
		if _, err := u.to.Lstat(e.name); err == nil {
			return nil
		}
	}
	r, err := e.open()
	if err != nil {
		return errDamaged.With(err)
	}
	defer r.Close()
	f, part, err := fresh(u.to, e.name)
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(&metered{u.j, onlyWriter{f}}, &steady{u.j, r, e.Name}, make([]byte, 256<<10))
	if errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = errDamaged.With(err)
	}
	if err == nil {
		// What others may write to, and what lets a program run as somebody else, is not taken over.
		err = f.Chmod(e.mode&0o755 | 0o600)
	}
	if err = errors.Join(err, f.Close()); err == nil {
		if !e.at.IsZero() {
			_ = u.to.Chtimes(part, e.at, e.at)
		}
		exists := u.exists
		if exists == "" && u.twice[e.name] {
			exists = "replace"
		}
		_, err = settle(u.to, part, e.name, exists)
	}
	if err != nil {
		_ = u.to.Remove(part)
	}
	return err
}

type onlyWriter struct{ io.Writer }

func (u *unpacker) folders(dir string) error {
	if dir == "." {
		return nil
	}
	return u.to.MkdirAll(dir, 0o755)
}

// end makes the links: those that stay inside of the folder. The others are left out.
func (u *unpacker) end() {
	for _, e := range u.links {
		dir := path.Dir(e.name)
		if !stays(dir, e.To) || u.folders(dir) != nil || !u.plain(dir) {
			u.j.out++
			continue
		}
		if _, err := u.to.Lstat(e.name); err == nil && (u.exists != "replace" || u.to.Remove(e.name) != nil) {
			u.j.out++
			continue
		}
		if err := u.to.Symlink(e.To, e.name); err != nil {
			u.j.out++
		}
	}
}

// plain tells whether a folder is reached without a link. Seen from behind one, ".." means another place.
func (u *unpacker) plain(dir string) bool {
	for ; dir != "."; dir = path.Dir(dir) {
		if st, err := u.to.Lstat(dir); err != nil || !st.IsDir() {
			return false
		}
	}
	return true
}

// stays tells whether a link in dir leads to a place below the top. It may go up at its beginning only: later on, the
// way up could start behind another link.
func stays(dir, to string) bool {
	if path.IsAbs(to) || strings.ContainsRune(to, 0) {
		return false
	}
	deep, down := 0, false
	if dir != "." {
		deep = strings.Count(dir, "/") + 1
	}
	for part := range strings.SplitSeq(to, "/") {
		switch part {
		case "", ".":
		case "..":
			if deep--; deep < 0 || down {
				return false
			}
		default:
			down = true
		}
	}
	return true
}
