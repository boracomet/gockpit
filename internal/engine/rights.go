package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/crate"
)

// Files of a site that belong to somebody else or that nobody can read. The customer controls the names, the links and
// how many there are, so everything goes through os.Root and is looked at again after it was opened.

// wrongs is what a walk through the files of a site found.
type wrongs struct {
	missing, door bool // the folder is gone, or the web server cannot get in
	owner, rights int
	first         string // one of them, to show
	cut           bool   // there were more files than the walk may look at
}

const deepest = 60

// shown are files the web server itself hands out. It is not the customer, so everybody has to be able to read them.
var shown = []string{".html", ".htm", ".css", ".js", ".mjs", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".avif", ".ico", ".woff", ".woff2", ".ttf", ".otf", ".pdf", ".mp4", ".webm", ".mp3"}

func uidOf(st fs.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Uid)
	}
	return -1
}

// lacks returns the rights that are missing, 0 when all is well.
func lacks(name string, st fs.FileInfo, inPublic bool) fs.FileMode {
	need := fs.FileMode(0)
	switch {
	case st.IsDir():
		if need = 0o700; inPublic && !strings.HasPrefix(path.Base(name), ".") {
			need |= 0o005
		}
	case st.Mode().IsRegular():
		// The web server looks into index.php before it hands it on. Other programs may be closed on purpose.
		if need = 0o400; inPublic && (path.Base(name) == "index.php" || slices.Contains(shown, strings.ToLower(path.Ext(name)))) {
			need |= 0o004
		}
	}
	return need &^ st.Mode().Perm()
}

// walkSite goes through the folder of a site and calls f for everything that is not as it should be, at most `most` files.
func walkSite(ctx context.Context, root *os.Root, s *core.Site, uid, most int, f func(name string, st fs.FileInfo, owner bool, lack fs.FileMode) error) (cut bool, err error) {
	left := most
	public := path.Join(s.Dir, s.Public)
	theirs := ownersOf(s, uid)
	top, err := root.Lstat(s.Dir)
	if err != nil {
		return false, err
	}
	var walk func(dir string, deep int) error
	walk = func(dir string, deep int) error {
		if deep > deepest {
			cut = true
			return nil
		}
		d, err := root.Open(dir)
		if err != nil {
			return nil //nolint:nilerr // it went away in the meantime
		}
		defer d.Close()
		for {
			list, err := d.Readdirnames(256)
			for _, n := range list {
				if ctx.Err() != nil || left <= 0 {
					cut = true
					return nil
				}
				left--
				name := path.Join(dir, n)
				st, err := root.Lstat(name)
				if err != nil || diskOf(st) != diskOf(top) || name == s.Dir+"/"+crate.Store {
					continue
				}
				inside := name == public || strings.HasPrefix(name, public+"/")
				owner, lack := !theirs(uidOf(st)), lacks(name, st, inside)
				if !owner && uidOf(st) != uid {
					lack = 0 // a user of a container keeps the own files as they are
				}
				if owner || lack != 0 {
					if err := f(name, st, owner, lack); err != nil {
						return err
					}
				}
				if st.IsDir() {
					if err := walk(name, deep+1); err != nil {
						return err
					}
				}
			}
			if errors.Is(err, io.EOF) || len(list) == 0 {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	err = walk(s.Dir, 0)
	return cut, err
}

// lookFiles finds what is wrong and changes nothing.
func lookFiles(ctx context.Context, s *core.Site, most int) (w wrongs, err error) {
	uid, _, err := idsOf(s.Account)
	if err != nil {
		return w, err
	}
	web, err := webGroup()
	if err != nil {
		return w, err
	}
	root, err := os.OpenRoot(home(s.Account) + "/sites")
	if err != nil {
		return w, err
	}
	defer root.Close()
	st, err := root.Lstat(s.Dir)
	if err != nil || !st.IsDir() {
		w.missing = true
		return w, nil
	}
	if _, err := root.Stat(path.Join(s.Dir, s.Public)); err != nil {
		w.missing = true
	}
	need := fs.FileMode(0o710)
	if s.Public == "." {
		need = 0o750
	}
	if gid := gidOf(st); uidOf(st) != uid || gid != web || st.Mode().Perm()&need != need {
		w.door = true
	}
	w.cut, err = walkSite(ctx, root, s, uid, most, func(name string, _ fs.FileInfo, owner bool, _ fs.FileMode) error {
		if w.first == "" || owner && w.owner == 0 {
			w.first = strings.TrimPrefix(name, s.Dir+"/")
		}
		if owner {
			w.owner++
		} else {
			w.rights++
		}
		return nil
	})
	return w, err
}

// diskOf tells which disk something is on, so that a walk does not leave through a folder where another one is mounted.
func diskOf(st fs.FileInfo) uint64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Dev)
	}
	return 0
}

func gidOf(st fs.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Gid)
	}
	return -1
}

// putRight gives the files of a site back to the customer and adds the rights those lack. With all it also adds them to
// files that are the customer's already, which can open what somebody closed on purpose. It never takes any away.
func putRight(ctx context.Context, s *core.Site, all bool) (n int, err error) {
	uid, gid, err := idsOf(s.Account)
	if err != nil {
		return 0, err
	}
	if err := siteFolders(ctx, s, false); err != nil {
		return 0, err
	}
	web, err := webGroup()
	if err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(home(s.Account) + "/sites")
	if err != nil {
		return 0, err
	}
	defer root.Close()
	need := fs.FileMode(0o710)
	if s.Public == "." {
		need = 0o750
	}
	if err := ownFolder(root, s.Dir, uid, web, need); err != nil {
		return 0, err
	}
	_, err = walkSite(ctx, root, s, uid, 5_000_000, func(name string, st fs.FileInfo, owner bool, lack fs.FileMode) error {
		if st.Mode()&fs.ModeSymlink != 0 && owner {
			n++
			return root.Lchown(name, uid, gid) // the link itself, not what it points to
		}
		if !st.IsDir() && !st.Mode().IsRegular() || !owner && !all {
			return nil
		}
		done, err := ownOne(root, name, st, uid, gid, owner, lack)
		if done {
			n++
		}
		return err
	})
	return n, errors.Join(err, ctx.Err())
}

// ownOne changes one file or folder. It is opened first and compared with what was seen before, so nothing can be put in
// its place meanwhile. A file with several names is left alone: one of them may belong to somebody else.
func ownOne(root *os.Root, name string, was fs.FileInfo, uid, gid int, owner bool, lack fs.FileMode) (bool, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, nil //nolint:nilerr // it is gone, or something else by now
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(st, was) {
		return false, err
	}
	if x, ok := st.Sys().(*syscall.Stat_t); !ok || !st.IsDir() && uint64(x.Nlink) > 1 {
		return false, nil
	}
	if owner {
		if err := f.Chown(uid, gid); err != nil {
			return false, err
		}
	}
	if lack != 0 {
		if err := f.Chmod(st.Mode()&(fs.ModePerm|fs.ModeSticky) | st.Mode()&fs.ModeSetgid&dirOnly(st) | lack); err != nil {
			return false, err
		}
	}
	return true, nil
}

// dirOnly keeps a special right only on folders, where it means who new files belong to and not who a program runs as.
func dirOnly(st fs.FileInfo) fs.FileMode {
	if st.IsDir() {
		return ^fs.FileMode(0)
	}
	return 0
}

func ownFolder(root *os.Root, name string, uid, gid int, need fs.FileMode) error {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := f.Chown(uid, gid); err != nil {
		return err
	}
	return f.Chmod(st.Mode()&(fs.ModePerm|fs.ModeSticky|fs.ModeSetgid) | need)
}

func (e *Engine) fileAils(ctx context.Context, s *core.Site, name string, most int) (out []ail) {
	w, err := lookFiles(ctx, s, most)
	if err != nil {
		return nil
	}
	fix := func(all bool) func(context.Context, func(string)) error {
		return func(ctx context.Context, log func(string)) error {
			n, err := putRight(ctx, s, all)
			log("  " + strconv.Itoa(n))
			return err
		}
	}
	example := func(n int) string { return fmt.Sprintf("%d · %q", n, clip(w.first)) }
	switch {
	case w.missing:
		a := ill(siteID(s.ID, "folder"), core.Sick, core.Tf("%s: its folder is gone", "%s: klasörü yok", name), core.T("The web server finds nothing to show.", "Web sunucusu gösterecek bir şey bulamaz."))
		a.Detail = "sites/" + path.Join(s.Dir, s.Public)
		a.Link = "/sites/" + siteName(s.ID) + "/backups"
		a.repair(core.T("Makes the empty folder again. The files themselves only come back from a backup.", "Boş klasörü yeniden oluşturur. Dosyaların kendisi yalnızca bir yedekten geri gelir."), fix(false))
		return append(out, a)
	case w.owner > 0 || w.door:
		a := ill(siteID(s.ID, "owner"), core.Sick, core.Tf("%s: files belong to somebody else", "%s: dosyalar başkasına ait", name), core.T("The site cannot read or change them. This happens when somebody copies files as root.", "Site bunları okuyamaz ya da değiştiremez. Dosyalar root olarak kopyalanınca olur."))
		if w.first != "" {
			a.Detail = example(w.owner)
		}
		a.repair(core.T("Gives these files back to the customer of the site and lets the site read them. The content stays the same.", "Bu dosyaları sitenin müşterisine geri verir ve sitenin onları okumasını sağlar. İçerikleri değişmez."), fix(false))
		out = append(out, a)
	case w.rights > 0:
		a := ill(siteID(s.ID, "rights"), core.Warn, core.Tf("%s: some files cannot be read", "%s: bazı dosyalar okunamıyor", name), core.T("Pictures, styles or whole folders are missing on the page.", "Sayfada resimler, biçimler ya da bütün klasörler eksik kalır."))
		a.Detail = example(w.rights)
		a.Alone = true
		a.repair(core.T("Lets visitors read the folders, pictures and styles of this site. Do not do this when somebody closed a folder on purpose.", "Ziyaretçilerin bu sitenin klasörlerini, resimlerini ve biçimlerini okumasını sağlar. Birisi bir klasörü bilerek kapattıysa bunu yapmayın."), fix(true))
		out = append(out, a)
	}
	return out
}

func clip(s string) string {
	if r := []rune(s); len(r) > 120 {
		return string(r[:120]) + "…"
	}
	return s
}
