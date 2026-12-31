package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Branch is a folder in the tree beside the files.
type Branch struct {
	Name  string   `json:"name"`
	Path  string   `json:"path"`
	Here  bool     `json:"here,omitempty"`
	Open  bool     `json:"open,omitempty"`
	More  bool     `json:"more,omitempty"` // it has folders of its own
	Under []Branch `json:"under,omitempty"`
}

// tree shows the folders from the top down to one of them, and those beside the way.
func (h *Home) tree(j *job, in *In) (any, error) {
	const most = 300
	var grow func(at, rest string) ([]Branch, error)
	grow = func(at, rest string) ([]Branch, error) {
		out := []Branch{}
		next, rest, _ := strings.Cut(rest, "/")
		err := h.each(j, at, func(name string, st fs.FileInfo) error {
			if !st.IsDir() || ours(at, name) {
				return nil
			}
			if len(out) >= most && name != next {
				return nil
			}
			b := Branch{Name: Show(name), Path: Show(path.Join(at, name))}
			b.More = h.branches(j, path.Join(at, name))
			if name == next {
				b.Open, b.Here = true, rest == ""
				var err error
				if b.Under, err = grow(path.Join(at, name), rest); err != nil {
					return err
				}
			}
			out = append(out, b)
			return nil
		})
		slices.SortFunc(out, func(a, b Branch) int { return before(File{Name: a.Name}, File{Name: b.Name}) })
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
			err = nil // the way goes on without it
		}
		return out, err
	}
	to := in.To
	if to == "." {
		to = ""
	}
	return grow(in.Path, to)
}

// branches tells whether a folder has folders. It looks at a few hundred entries and then takes it for granted.
func (h *Home) branches(ctx context.Context, dir string) bool {
	d, err := h.dir(dir)
	if err != nil || ctx.Err() != nil {
		return false
	}
	defer d.Close()
	some, err := d.ReadDir(400)
	return slices.ContainsFunc(some, func(x fs.DirEntry) bool { return x.IsDir() }) || err == nil && len(some) == 400
}

// Info is everything about one file or folder.
type Info struct {
	File
	Path   string `json:"path"`
	Folder string `json:"folder"`
	Owner  string `json:"owner"`
	Can    bool   `json:"can"` // it can be renamed and deleted
}

func (h *Home) info(_ *job, in *In) (any, error) {
	st, err := h.root.Lstat(in.Path)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(in.Path)
	i := Info{File: h.file(dir, path.Base(in.Path), st), Path: Show(in.Path), Folder: Show(dir)}
	if i.Owner = strconv.Itoa(ownerOf(st)); !i.Alien {
		i.Owner = ""
	} else if u, err := user.LookupId(i.Owner); err == nil {
		i.Owner = u.Username
	}
	if d, err := h.dir(dir); err == nil {
		i.Can = writable(d) && in.guard(in.Path) == nil
		_ = d.Close()
	}
	return i, nil
}

// Size is what a folder holds. More says that the time was over before everything was counted.
type Size struct {
	Bytes   int64 `json:"bytes"`
	Files   int64 `json:"files"`
	Folders int64 `json:"folders"`
	More    bool  `json:"more,omitempty"`
	disk    int64 // what it takes on the disk; a file with holes takes less than it says
}

func (h *Home) size(j *job, in *In) (any, error) {
	paths := in.Paths
	if len(paths) == 0 {
		paths = []string{in.Path}
	}
	return h.count(j, paths, 20*time.Second)
}

func (h *Home) count(ctx context.Context, paths []string, most time.Duration) (s Size, err error) {
	ctx, stop := context.WithTimeout(ctx, most)
	defer stop()
	for _, p := range paths {
		err := h.walk(ctx, p, func(_ string, st fs.FileInfo) error {
			s.disk += taken(st)
			if st.IsDir() {
				s.Folders++
			} else {
				s.Files++
				s.Bytes += st.Size()
			}
			return nil
		})
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errDeep) {
			s.More = true
			return s, nil
		}
		if err != nil {
			return s, err
		}
	}
	return s, nil
}

// walk visits everything below a path, a folder before what is in it, and never goes through a link. What cannot be
// opened is passed over.
func (h *Home) walk(ctx context.Context, p string, f func(name string, st fs.FileInfo) error) error {
	st, err := h.root.Lstat(p)
	if err != nil {
		return err
	}
	var down func(name string, st fs.FileInfo, deep int) error
	down = func(name string, st fs.FileInfo, deep int) error {
		if err := f(name, st); err != nil || !st.IsDir() {
			if err == fs.SkipDir {
				return nil
			}
			return err
		}
		if deep > maxDepth {
			return errDeep
		}
		err := h.each(ctx, name, func(n string, st fs.FileInfo) error { return down(path.Join(name, n), st, deep+1) })
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
			if j, ok := ctx.(*job); ok {
				j.out++
			}
			return nil
		}
		return err
	}
	return down(p, st, 0)
}

// Hit is one thing a search found.
type Hit struct {
	File
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

type Hits struct {
	Hits []Hit `json:"hits"`
	More bool  `json:"more,omitempty"` // it ended before everything was looked at
}

const (
	mostHits = 500
	mostRead = 5 << 20 // larger files are no texts somebody wrote
)

// find looks for names and for text in files. A * in the name stands for anything.
func (h *Home) find(j *job, in *In) (any, error) {
	name, text := loose(strings.TrimSpace(in.Name)), loose(in.Text)
	if name == "" && text == "" {
		return nil, core.Bad("name", core.T("Write what you are looking for.", "Ne aradığınızı yazın."))
	}
	if strings.ContainsAny(name, "*?") {
		if _, err := path.Match(name, ""); err != nil {
			return nil, core.Bad("name", core.T("This cannot be searched for.", "Bu aranamaz.")).With(err)
		}
	}
	ctx, stop := context.WithTimeout(j, 20*time.Second)
	defer stop()
	out := Hits{Hits: []Hit{}}
	full := errors.New("enough")
	err := h.walk(ctx, in.Path, func(p string, st fs.FileInfo) error {
		if ours(path.Dir(p), path.Base(p)) {
			return fs.SkipDir
		}
		if p == in.Path {
			return nil
		}
		if name != "" {
			n := loose(Show(path.Base(p)))
			ok := strings.Contains(n, name)
			if strings.ContainsAny(name, "*?") {
				ok, _ = path.Match(name, n)
			}
			if !ok {
				return nil
			}
		}
		hit := Hit{File: h.file(path.Dir(p), path.Base(p), st), Path: Show(p)}
		if text != "" {
			if !st.Mode().IsRegular() || st.Size() > mostRead {
				return nil
			}
			if hit.Line, hit.Text = h.grep(p, text); hit.Line == 0 {
				return nil
			}
		}
		if out.Hits = append(out.Hits, hit); len(out.Hits) >= mostHits {
			return full
		}
		return nil
	})
	if err == full || errors.Is(err, context.DeadlineExceeded) && j.Err() == nil || errors.Is(err, errDeep) {
		out.More, err = true, nil
	}
	return out, err
}

// grep returns the first line of a file that holds a text.
func (h *Home) grep(name, text string) (line int, says string) {
	f, _, err := h.open(name)
	if err != nil {
		return 0, ""
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, mostRead))
	if err != nil || bytes.IndexByte(raw[:min(len(raw), 8000)], 0) >= 0 {
		return 0, ""
	}
	n := 0
	for l := range bytes.Lines(raw) {
		n++
		if s := string(l); strings.Contains(loose(s), text) {
			s = strings.TrimSpace(strings.ToValidUTF8(s, "�"))
			if r := []rune(s); len(r) > 200 {
				at := max(0, len([]rune(s[:max(0, strings.Index(loose(s), text))]))-60)
				s = "…" + string(r[min(at, len(r)-1):min(at+200, len(r))]) + "…"
			}
			return n, Look(s)
		}
	}
	return 0, ""
}

// clash names what is in the way before several things go into a folder. With Deep they keep their own folders, as in an
// upload.
func (h *Home) clash(_ *job, in *In) (any, error) {
	out := []string{}
	for _, p := range in.Paths {
		if !in.Deep {
			p = path.Base(p)
		}
		if _, err := h.root.Lstat(path.Join(in.To, p)); err == nil {
			out = append(out, Show(p))
		} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return nil, err
		}
	}
	return out, nil
}
