package core

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Source is where the settings of another web server are read from: this server itself, or an archive somebody uploaded.
type Source struct {
	Read func(name string) (string, bool)
	List func(pattern string) []string // the files that fit a name with * and ?, in their order

	// Only the server itself knows these. They are nil for an archive.
	Has  func(name string) bool // whether there is such a file or folder
	Port func(n int) string     // the program that listens there: node, python …

	Own string // the file of the panel itself, whose sites are not taken over once more
}

// Bundle holds the files of an archive in memory. Nothing of it is ever written to a disk, so a link or a name with ..
// in it leads nowhere but to another file of the same archive.
type Bundle struct {
	Files map[string]string
	Links map[string]string
	Has   func(name string) bool // the disk these files were on, when it is there too
	Big   bool                   // a file was left out because of its size
	kept  int
}

const (
	MaxArchive   = 4 << 20  // as it comes
	maxUnpacked  = 64 << 20 // everything in it, also what is skipped
	maxKept      = 8 << 20  // the texts together
	maxOldFile   = 1 << 20
	maxOldFiles  = 3000
	maxOldLinks  = 3000
	maxOldPlaces = 60_000 // statements of all files together
)

// put keeps a file when it is a text.
func (b *Bundle) put(name string, r io.Reader) error {
	text, err := io.ReadAll(io.LimitReader(r, maxOldFile+1))
	if err != nil {
		return err
	}
	if len(text) > maxOldFile {
		b.Big = true
		return nil
	}
	if !utf8.Valid(text) || bytes.IndexByte(text, 0) >= 0 || len(b.Files) >= maxOldFiles {
		return nil // certificates in other forms, modules, pictures: nothing to read
	}
	if b.kept += len(text); b.kept > maxKept {
		return ErrTooMuch
	}
	b.Files[inBundle(name)] = string(text)
	return nil
}

func (b *Bundle) link(name, to string) {
	if len(b.Links) < maxOldLinks && len(to) < 1000 {
		b.Links[inBundle(name)] = to
	}
}

// FolderBundle reads a folder of this server the way it reads an archive: nothing outside of it, whatever links say.
func FolderBundle(root *os.Root) (*Bundle, error) {
	b := &Bundle{Files: map[string]string{}, Links: map[string]string{}}
	seen := 0
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if seen++; seen > 20_000 || strings.Count(name, "/") > 20 {
			return ErrTooMuch
		}
		if d.Type()&fs.ModeSymlink != 0 {
			to, err := root.Readlink(name)
			b.link(name, to)
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
			return err
		}
		return b.put(name, f)
	})
	return b, err
}

// OpenBundle reads a .tar.gz, .tar or .zip. Everything else is taken for the text of a single file.
func OpenBundle(raw []byte) (*Bundle, error) {
	b := &Bundle{Files: map[string]string{}, Links: map[string]string{}}
	broken := Conflict(T("This archive is damaged.", "Bu arşiv bozuk."))
	if len(raw) > MaxArchive {
		return nil, Bad("file", T("This is too large. Pack only the folder with the settings of the web server, such as /etc/nginx.", "Bu çok büyük. Yalnızca web sunucusunun ayar klasörünü paketleyin, örneğin /etc/nginx."))
	}
	switch {
	case bytes.HasPrefix(raw, []byte("PK\x03\x04")), bytes.HasPrefix(raw, []byte("PK\x05\x06")):
		z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, broken.With(err)
		}
		for _, x := range z.File {
			m := x.Mode()
			if !m.IsRegular() && m&fs.ModeSymlink == 0 || len(x.Name) > 1000 {
				continue
			}
			r, err := x.Open()
			if err != nil {
				continue // locked with a password, or packed in a way nobody uses
			}
			if m&fs.ModeSymlink != 0 {
				to, _ := io.ReadAll(io.LimitReader(r, 1000))
				b.link(x.Name, string(to))
			} else {
				err = b.put(x.Name, r)
			}
			_ = r.Close()
			if err == ErrTooMuch {
				return nil, err
			}
			if err != nil {
				return nil, broken.With(err)
			}
		}
	case bytes.HasPrefix(raw, []byte{0x1f, 0x8b}), len(raw) > 262 && string(raw[257:262]) == "ustar":
		var r io.Reader = bytes.NewReader(raw)
		if raw[0] == 0x1f {
			g, err := gzip.NewReader(r)
			if err != nil {
				return nil, broken.With(err)
			}
			r = g
		}
		l := &io.LimitedReader{R: r, N: maxUnpacked}
		for t := tar.NewReader(l); ; {
			h, err := t.Next()
			if err == io.EOF && l.N > 0 {
				break
			}
			if l.N <= 0 {
				return nil, ErrTooMuch
			}
			if err != nil {
				return nil, broken.With(err)
			}
			if len(h.Name) > 1000 {
				continue
			}
			switch h.Typeflag {
			case tar.TypeReg:
				if err := b.put(h.Name, t); err == ErrTooMuch {
					return nil, err
				} else if err != nil {
					return nil, broken.With(err)
				}
			case tar.TypeSymlink:
				b.link(h.Name, h.Linkname)
			case tar.TypeLink: // the same file once more
				b.link(h.Name, "/"+strings.TrimPrefix(h.Linkname, "/"))
			}
		}
	default:
		text := strings.ToValidUTF8(string(raw), "?")
		if strings.ContainsRune(text, 0) {
			return nil, Bad("file", T("This is neither a text nor a .zip or .tar.gz.", "Bu ne bir metin ne de .zip ya da .tar.gz dosyası."))
		}
		if len(text) > maxOldFile {
			return nil, ErrTooMuch
		}
		b.Files[""] = text
	}
	return b, nil
}

// ErrTooMuch is also the answer when nothing is found and large files were left out.
var ErrTooMuch = Bad("file", T("There is too much in it. Pack only the folder with the settings of the web server, such as /etc/nginx.", "İçinde çok fazla şey var. Yalnızca web sunucusunun ayar klasörünü paketleyin, örneğin /etc/nginx."))

// inBundle cleans the name of a file in an archive. It cannot lead out of it.
func inBundle(name string) string {
	return path.Clean("/" + strings.ReplaceAll(name, "\\", "/"))[1:]
}

// origin is where the main file of a web server lies in the archive and where it lay on its server.
type origin struct{ here, there string }

func (o origin) file(name string) string {
	if !strings.HasPrefix(name, "/") {
		return inBundle(o.here + "/" + name)
	}
	if rest, ok := strings.CutPrefix(path.Clean(name)+"/", o.there+"/"); ok && o.there != "" {
		return inBundle(o.here + "/" + rest)
	}
	return inBundle(name)
}

// real follows the links of the archive.
func (b *Bundle) real(o origin, name string) (string, bool) {
	hops := 0
	at := ""
	left := strings.Split(name, "/")
	for len(left) > 0 {
		if hops > 40 || len(left) > 200 {
			return "", false
		}
		part := left[0]
		left = left[1:]
		if part == "" {
			continue
		}
		at = inBundle(at + "/" + part)
		to, ok := b.Links[at]
		if !ok {
			continue
		}
		hops++
		if strings.HasPrefix(to, "/") {
			// A hard link names a file of the archive itself, a link a place on the old server.
			if at = inBundle(to); b.Files[at] == "" {
				at = o.file(to)
			}
		} else {
			at = inBundle(path.Dir("/"+at) + "/" + to)
		}
		left = append(strings.Split(at, "/"), left...)
		at = ""
	}
	return at, true
}

// source makes the files of the archive readable by the names they had on their server.
func (b *Bundle) source(o origin) *Source {
	names := make([]string, 0, len(b.Files)+len(b.Links))
	for n := range b.Files {
		names = append(names, n)
	}
	for n := range b.Links {
		if _, ok := b.Files[n]; !ok {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	read := func(name string) (string, bool) {
		at, ok := b.real(o, o.file(name))
		if !ok {
			return "", false
		}
		text, ok := b.Files[at]
		return text, ok
	}
	return &Source{Read: read, Has: b.Has, List: func(pattern string) (out []string) {
		if !strings.ContainsAny(pattern, "*?[") {
			if _, ok := read(pattern); ok {
				return []string{"/" + o.file(pattern)}
			}
			return nil
		}
		dir, last := path.Split(o.file(pattern))
		if dir = strings.TrimSuffix(dir, "/"); !strings.ContainsAny(dir, "*?[") {
			if at, ok := b.real(o, dir); ok {
				dir = at
			}
		}
		full := inBundle(dir + "/" + last)
		for _, n := range names {
			if strings.HasPrefix(path.Base(n), ".") && !strings.HasPrefix(last, ".") {
				continue
			}
			if ok, _ := path.Match(full, n); !ok {
				continue
			}
			if at, ok := b.real(o, n); ok {
				if _, ok := b.Files[at]; ok {
					out = append(out, "/"+n)
				}
			}
		}
		return out
	}}
}

// ReadOld reads the settings of the server itself. nginx and apache are their main files, base the folder of Apache.
func (s *Source) ReadOld(nginx, apache, base string) *Old {
	out := &Old{Sites: []OldSite{}, Files: []string{}}
	if nginx != "" {
		out.join(oldNginx(s, []string{nginx}))
	}
	if apache != "" {
		out.join(oldApache(s, []string{apache}, base))
	}
	return out
}

// ReadOld finds the settings of nginx and Apache in an archive or a pasted text.
func (b *Bundle) ReadOld() *Old {
	out := &Old{Sites: []OldSite{}, Files: []string{}}
	if text, single := b.Files[""]; single && len(b.Files) == 1 {
		s := &Source{Read: func(n string) (string, bool) { return text, n == "" }, List: func(string) []string { return nil }}
		if kind, _ := ReadKind(text); kind == "nginx" {
			out.join(oldNginx(s, []string{""}))
		} else {
			out.join(oldApache(s, []string{""}, ""))
		}
		return out
	}
	names := make([]string, 0, len(b.Files))
	for n := range b.Files {
		names = append(names, n)
	}
	// The one that lies highest is the main file; copies in deeper folders are only copies.
	slices.SortFunc(names, func(x, y string) int {
		if d := strings.Count(x, "/") - strings.Count(y, "/"); d != 0 {
			return d
		}
		return strings.Compare(x, y)
	})
	main := func(name string) (dir string, ok bool) {
		i := slices.IndexFunc(names, func(n string) bool { return path.Base(n) == name })
		if i < 0 {
			return "", false
		}
		return strings.TrimSuffix(strings.TrimSuffix(names[i], name), "/"), true
	}
	found := map[string]bool{}
	if dir, ok := main("nginx.conf"); ok {
		o := oldNginx(b.source(origin{dir, "/etc/nginx"}), []string{"/" + inBundle(dir+"/nginx.conf")})
		found["nginx"] = len(o.Sites) > 0
		out.join(o)
	}
	if dir, ok := main("apache2.conf"); ok {
		o := oldApache(b.source(origin{dir, "/etc/apache2"}), []string{"/" + inBundle(dir+"/apache2.conf")}, "/etc/apache2")
		found["apache"] = len(o.Sites) > 0
		out.join(o)
	} else if dir, ok := main("httpd.conf"); ok {
		at := dir
		if path.Base(dir) == "conf" {
			at = path.Dir("/" + dir)[1:]
		}
		o := oldApache(b.source(origin{at, "/etc/httpd"}), []string{"/" + inBundle(dir+"/httpd.conf")}, "/etc/httpd")
		found["apache"] = len(o.Sites) > 0
		out.join(o)
	}
	// Somebody packed only a part, for instance the folder sites-available.
	loose := map[string][]string{}
	for _, n := range names {
		text := b.Files[n]
		if strings.Contains(n, "sites-available/") {
			if on := strings.Replace(n, "sites-available/", "sites-enabled/", 1); b.Files[on] != "" || b.Links[on] != "" {
				continue
			}
		}
		if kind, sites := ReadKind(text); sites && !found[kind] {
			loose[kind] = append(loose[kind], "/"+n)
		}
	}
	if len(loose["nginx"]) > 0 {
		out.join(oldNginx(b.source(looseOrigin(loose["nginx"][0], "/etc/nginx")), loose["nginx"]))
	}
	if len(loose["apache"]) > 0 {
		out.join(oldApache(b.source(looseOrigin(loose["apache"][0], "/etc/apache2")), loose["apache"], "/etc/apache2"))
	}
	return out
}

func looseOrigin(file, there string) origin {
	dir := path.Dir(file)
	if slices.Contains([]string{"sites-enabled", "sites-available", "conf.d", "vhosts.d"}, path.Base(dir)) {
		dir = path.Dir(dir)
	}
	return origin{strings.TrimPrefix(dir, "/"), there}
}

// ReadKind tells whether a text is meant for nginx or for Apache, and whether whole sites stand in it.
func ReadKind(text string) (kind string, sites bool) {
	nginx, apache := 0, 0
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		word, _, _ := strings.Cut(l, " ")
		word, _, _ = strings.Cut(word, "{")
		switch strings.ToLower(word) {
		case "server":
			sites = sites || strings.Contains(l, "{") || word == l
		case "<virtualhost":
			return "apache", true
		}
		if strings.HasSuffix(l, ";") || strings.HasSuffix(l, "{") || l == "}" {
			nginx++
		} else {
			apache++
		}
	}
	if sites || nginx > apache {
		return "nginx", sites
	}
	return "apache", false
}
