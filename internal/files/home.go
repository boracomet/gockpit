// Package files is the file manager itself. On a server it runs as the customer, in their slice and in a sandbox where
// nothing but their own home folder exists. Still everything in that folder may have been put there to do harm: links,
// pipes, names that are no text, files that grow while they are read. So all of it is opened below one folder that no
// link leads out of, and every loop can be stopped and has an end.
package files

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// File is one entry of a folder.
type File struct {
	Name  string `json:"name"` // as Show writes it
	Dir   bool   `json:"dir"`
	Link  bool   `json:"link,omitempty"`
	To    string `json:"to,omitempty"`    // where the link leads
	Lost  bool   `json:"lost,omitempty"`  // it leads nowhere, or out of the home folder
	Odd   bool   `json:"odd,omitempty"`   // neither a file nor a folder
	Alien bool   `json:"alien,omitempty"` // belongs to somebody else
	Size  int64  `json:"size"`
	Mode  string `json:"mode"`
	At    int64  `json:"at"`
}

// Folder is what one window shows.
type Folder struct {
	Path  string   `json:"path"`
	Files []File   `json:"files"`
	More  bool     `json:"more,omitempty"` // there are more than anybody can look at
	Can   bool     `json:"can"`            // something new can be put here
	Packs []string `json:"packs"`          // the kinds of archive this server can make
}

const (
	Bin      = ".trash" // what was deleted, and what is on its way
	parts    = Bin + "/.parts"
	locked   = ".quarantine" // what the virus scan took away; it belongs to root and has a page of its own
	maxList  = 20_000
	maxDepth = 200
	block    = 4096 // what even an empty folder takes
)

// Home is the folder of one customer.
type Home struct {
	root  *tree
	uid   int
	reach func(netip.Addr) bool // where a download may come from
	trust *tls.Config           // nil outside of the tests
}

func Open(dir string) (*Home, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	_ = r.MkdirAll(parts, 0o700) // on a server the engine made the bin, because the folder around it belongs to root
	return &Home{root: &tree{home: r}, uid: os.Getuid(), reach: core.Public}, nil
}

func (h *Home) Close() error { return h.root.Close() }

// In is what every operation gets. Each one uses what it needs.
type In struct {
	Path    string   `json:"path,omitempty"`
	To      string   `json:"to,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	Name    string   `json:"name,omitempty"`
	Text    string   `json:"text,omitempty"`
	URL     string   `json:"url,omitempty"`
	Mode    string   `json:"mode,omitempty"`
	Deep    bool     `json:"deep,omitempty"`
	Forever bool     `json:"forever,omitempty"`
	Exists  string   `json:"exists,omitempty"` // what to do with a name that is there: ask when empty, replace, both or skip
	Kind    string   `json:"kind,omitempty"`
	Charset string   `json:"charset,omitempty"`
	Lines   string   `json:"lines,omitempty"` // the end of a line: "" or crlf
	Mark    string   `json:"mark,omitempty"`  // the content somebody started from
	Check   bool     `json:"check,omitempty"` // look at the grammar first
	PHP     string   `json:"php,omitempty"`
	Size    int64    `json:"size,omitempty"`
	At      int64    `json:"at,omitempty"`
	Days    int      `json:"days,omitempty"`
	Most    int64    `json:"most,omitempty"` // bytes that may be added, 0 = no limit
	Within  []string `json:"within"`         // the only folders these paths may lie in; nil = the whole home folder, and none at all is none
	Keep    []string `json:"keep"`           // the folders of websites, which stay where they are; nil = all folders below sites
}

// job is one piece of work: how far it is, what it may still write, and whether somebody stopped it.
type job struct {
	context.Context
	h         *Home
	log       func(string)
	last      time.Time
	done, all int64
	what      string
	left      int64
	limited   bool
	wrote     int64
	looked    int64
	out       int // things that were left out
}

var (
	errFull    = core.Conflict(core.T("This needs more space than your package has left.", "Bunun için paketinizde kalan yerden fazlası gerekiyor."))
	errDisk    = core.Conflict(core.T("The disk of the server is almost full, so this was stopped.", "Sunucunun diski dolmak üzere, bu yüzden durduruldu."))
	errStays   = core.Conflict(core.T("This folder has to stay.", "Bu klasör kalmalı."))
	errSite    = core.Conflict(core.T("The folder of a website keeps its name and place. To get rid of it, delete the website.", "Bir web sitesinin klasörünün adı ve yeri değişmez. Kaldırmak için web sitesini silin."))
	errInside  = core.Conflict(core.T("A folder cannot go into itself.", "Bir klasör kendi içine giremez."))
	errDeep    = core.Conflict(core.T("These folders are nested too deeply.", "Bu klasörler çok fazla iç içe."))
	errDamaged = core.Conflict(core.T("This archive is damaged.", "Bu arşiv bozuk."))
)

func (h *Home) job(ctx context.Context, in *In, log func(string)) *job {
	return &job{Context: ctx, h: h, log: log, left: in.Most, limited: in.Most > 0, last: time.Now()}
}

// step says that n more bytes are done. It is where work ends that somebody stopped.
func (j *job) step(n int64, what string) error {
	j.done += n
	if what != "" {
		j.what = what
	}
	if j.log != nil && time.Since(j.last) > 300*time.Millisecond {
		j.last = time.Now()
		j.log(wire.Step(j.done, j.all, Look(j.what)))
	}
	return j.Err()
}

// take asks for room before n bytes are written. Without a limit of the package the disk itself is watched, because an
// archive of some kilobytes can hold more than a server has.
func (j *job) take(n int64) error {
	if j.limited {
		if j.left -= n; j.left < 0 {
			return errFull
		}
	}
	if j.wrote += n; j.looked == 0 || j.wrote-j.looked > 64<<20 {
		j.looked = max(j.wrote, 1)
		if !roomy(j.h.root.home) {
			return errDisk
		}
	}
	return nil
}

// roomy tells whether the disk has a little more left than the server itself needs to live.
func roomy(r *os.Root) bool {
	d, err := r.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		return true
	}
	defer d.Close()
	var st unix.Statfs_t
	if unix.Fstatfs(int(d.Fd()), &st) != nil || st.Blocks == 0 {
		return true
	}
	free, all := uint64(st.Bavail)*uint64(st.Bsize), uint64(st.Blocks)*uint64(st.Bsize)
	return free > min(all/50, 1<<30)
}

// readable turns the errors of files into sentences.
func readable(err error) error {
	var known *core.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &known):
		return err
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return core.Conflict(core.T("This was stopped.", "Durduruldu.")).With(err)
	case errors.Is(err, fs.ErrNotExist):
		return core.ErrNotFound.With(err)
	case errors.Is(err, fs.ErrExist):
		return core.Conflict(core.T("Something with this name is already there.", "Bu adda bir şey zaten var.")).With(err)
	case errors.Is(err, syscall.EDQUOT):
		return errFull.With(err)
	case errors.Is(err, syscall.ENOSPC):
		return core.Conflict(core.T("There is no space left.", "Yer kalmadı.")).With(err)
	case errors.Is(err, fs.ErrPermission):
		return core.Conflict(core.T("Your account may not change this. If it belongs to somebody else, repair the owner.", "Hesabınız bunu değiştiremez. Başkasına aitse sahibini onarın.")).With(err)
	case errors.Is(err, syscall.ENAMETOOLONG):
		return core.Conflict(core.T("This name is too long.", "Bu ad çok uzun.")).With(err)
	case errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EISDIR), errors.Is(err, syscall.ENOTDIR):
		return core.Conflict(core.T("This does not work with a folder.", "Bu, bir klasörle yapılamaz.")).With(err)
	case errors.Is(err, syscall.EINVAL):
		return errInside.With(err)
	case errors.Is(err, syscall.ELOOP), strings.Contains(err.Error(), "escapes from parent"), strings.Contains(err.Error(), "too many symlinks"):
		return core.Conflict(core.T("This link leads nowhere, or out of your files.", "Bu bağlantı hiçbir yere ya da dosyalarınızın dışına çıkıyor.")).With(err)
	}
	return err
}

// Opening

// open opens a real file. A pipe would let the reader wait for ever, so it never waits and looks what it got.
func (h *Home) open(name string) (*os.File, os.FileInfo, error) { return openIn(h.root, name) }

func openIn(r folder, name string) (*os.File, os.FileInfo, error) {
	f, err := r.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = core.Conflict(core.Tf("%s is not a file.", "%s bir dosya değil.", Look(Show(path.Base(name)))))
	}
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return f, st, nil
}

func (h *Home) dir(name string) (*os.File, error) {
	return h.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
}

// fresh opens a new file beside the place it will take. The old one stays whole until done has put the new one there.
func fresh(r folder, name string) (f *os.File, part string, err error) {
	part = path.Join(path.Dir(name), ".new-"+core.Secret(6))
	f, err = r.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	return f, part, err
}

// each calls f for everything in a folder, some hundred at a time, because nobody knows how many there are.
func (h *Home) each(ctx context.Context, dir string, f func(name string, st fs.FileInfo) error) error {
	d, err := h.dir(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	for {
		some, err := d.ReadDir(500)
		for _, x := range some {
			if err := ctx.Err(); err != nil {
				return err
			}
			st, err := x.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if err := f(x.Name(), st); err != nil {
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

func (h *Home) file(dir, name string, st fs.FileInfo) File {
	f := File{Name: Show(name), Dir: st.IsDir(), Size: st.Size(), Mode: octal(st.Mode()), At: st.ModTime().Unix(), Alien: ownerOf(st) != h.uid}
	switch t := st.Mode().Type(); {
	case t == fs.ModeSymlink:
		f.Link, f.Size = true, 0
		if to, err := h.root.Readlink(path.Join(dir, name)); err == nil {
			f.To = Show(to)
		}
		if to, err := h.root.Stat(path.Join(dir, name)); err == nil {
			f.Dir, f.Size, f.Odd = to.IsDir(), to.Size(), !to.IsDir() && !to.Mode().IsRegular()
		} else {
			f.Lost = true
		}
	case t != 0 && t != fs.ModeDir:
		f.Odd = true
	}
	if f.Dir {
		f.Size = 0
	}
	return f
}

func (h *Home) list(j *job, in *In) (any, error) {
	d, err := h.dir(in.Path)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	all, err := d.ReadDir(maxList + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	out := Folder{Path: Show(in.Path), Files: []File{}, Can: writable(d), Packs: packs(), More: len(all) > maxList}
	for _, x := range all[:min(len(all), maxList)] {
		if err := j.Err(); err != nil {
			return nil, err
		}
		if st, err := x.Info(); err == nil && !ours(in.Path, x.Name()) {
			out.Files = append(out.Files, h.file(in.Path, x.Name(), st))
		}
	}
	slices.SortFunc(out.Files, before)
	return out, nil
}

func writable(d *os.File) bool {
	return unix.Faccessat(int(d.Fd()), ".", unix.W_OK|unix.X_OK, 0) == nil
}

func ownerOf(st fs.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Uid)
	}
	return -1
}

// taken is the space something needs on the disk.
func taken(st fs.FileInfo) int64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Blocks * 512
	}
	return st.Size()
}

func octal(m fs.FileMode) string {
	s := strconv.FormatUint(uint64(m.Perm()), 8)
	return strings.Repeat("0", max(0, 3-len(s))) + s
}

func itoa(n int) string { return strconv.Itoa(n) }

// guard keeps the frame of an account: the home folder, the one for the websites and the folder of each website.
func (in *In) guard(p string) error {
	switch {
	case p == "." || p == "sites" || p == Bin || inside(p, locked):
		return errStays
	case path.Dir(p) == "sites" && (in.Keep == nil || slices.Contains(in.Keep, Show(path.Base(p)))):
		return errSite
	}
	return nil
}

func inside(p, dir string) bool { return p == dir || dir == "." || strings.HasPrefix(p, dir+"/") }

// ours tells whether something in a home folder belongs to the panel. Such folders have pages of their own, and are not
// shown among the files.
func ours(dir, name string) bool { return dir == "." && (name == Bin || name == locked) }
