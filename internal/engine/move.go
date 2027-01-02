package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// An account moves to another server of the same panel by its backup: the collection of its backups on this server is
// copied over file by file, and only what the other server does not have yet. The names of these files are their own
// checksums, and what is in them is encrypted. Mail that still arrives afterwards follows message by message.

// VaultFile is one file of a collection.
type VaultFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Sum  string `json:"sum,omitempty"` // of the file "config", which has no checksum as its name
}

// MoveLook is what the panel has to know before it copies.
type MoveLook struct {
	Now   int64       `json:"now"` // the clock of this server
	Free  int64       `json:"free"`
	There bool        `json:"there"` // the server has this account
	Files []VaultFile `json:"files"`
}

var reVaultFile = regexp.MustCompile(`^(config|(keys|snapshots|index)/[0-9a-f]{64}|data/[0-9a-f]{2}/[0-9a-f]{64})$`)

func (e *Engine) moves() {
	add(e, "move.look", func(_ context.Context, in struct{ Name, Account string }, _ func(string)) (any, error) {
		if in.Name != "" && !reRepo.MatchString(in.Name) {
			return nil, core.ErrDenied
		}
		out := MoveLook{Now: time.Now().Unix(), Files: []VaultFile{}}
		var st syscall.Statfs_t
		if err := syscall.Statfs("/home", &st); err == nil {
			out.Free = int64(st.Bavail) * int64(st.Bsize)
		}
		if in.Account != "" {
			_, err := user.Lookup(in.Account)
			out.There = (err == nil || exists(home(in.Account))) && !bare(in.Account)
		}
		if in.Name == "" {
			return out, nil
		}
		dir := filepath.Join(vaultDir, in.Name)
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			name, _ := filepath.Rel(dir, p)
			if !reVaultFile.MatchString(name) {
				return nil // locks, and what a broken copy left
			}
			st, err := d.Info()
			if err != nil {
				return err
			}
			f := VaultFile{Name: name, Size: st.Size()}
			if name == "config" {
				raw, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(raw)
				f.Sum = hex.EncodeToString(sum[:])
			}
			out.Files = append(out.Files, f)
			return nil
		})
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return out, err
	})
	add(e, "move.drop", func(_ context.Context, in struct {
		Name  string
		Files []string
	}, _ func(string)) (any, error) {
		if !reRepo.MatchString(in.Name) {
			return nil, core.ErrDenied
		}
		for _, f := range in.Files {
			if !reVaultFile.MatchString(f) {
				return nil, core.ErrDenied
			}
			if err := os.Remove(filepath.Join(vaultDir, in.Name, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		return nil, nil
	})
	add(e, "move.sync", func(ctx context.Context, in struct {
		Source
		Account string
	}, _ func(string)) (any, error) {
		return nil, syncFiles(ctx, in.Source, in.Account)
	})
}

// signposts are the folders of the signposts in an account, see core.Signposts, and the number of its other sites. A
// signpost belongs to this server and not to the account: no backup has it, and it stays when the account goes to another
// server.
func signposts(account string) (dirs []string, others int, err error) {
	all, err := loadAll[core.Site]("sites")
	for _, s := range all {
		switch {
		case s.Account != account:
		case s.ID >= core.Signposts:
			dirs = append(dirs, s.Dir)
		default:
			others++
		}
	}
	return dirs, others, err
}

// bare tells whether an account holds nothing here but signposts, as strip leaves it.
func bare(account string) bool {
	if _, err := owned(account); err != nil {
		return false
	}
	posts, others, err := signposts(account)
	if err != nil || others > 0 || len(posts) == 0 {
		return false
	}
	root, err := sitesRoot(account)
	if err != nil {
		return false
	}
	defer root.Close()
	all, err := fs.ReadDir(root.FS(), ".")
	return err == nil && !slices.ContainsFunc(all, func(d fs.DirEntry) bool { return !slices.Contains(posts, d.Name()) })
}

// strip takes everything out of an account but its signposts. Nobody can sign in to it any more.
func strip(ctx context.Context, a core.Account, posts []string) error {
	root, err := os.OpenRoot(home(a.Name))
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range []string{".", "sites"} {
		all, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			return err
		}
		for _, d := range all {
			if dir == "." && d.Name() == "sites" || dir == "sites" && slices.Contains(posts, d.Name()) {
				continue
			}
			if err := root.RemoveAll(filepath.Join(dir, d.Name())); err != nil {
				return err
			}
		}
	}
	if err := drop(statePath("scans", a.Name)); err != nil {
		return err
	}
	return applyAccount(ctx, core.Account{Name: a.Name, Suspended: true})
}

// syncFiles makes the files of an account the same as in a backup. It writes only what is different and takes away what
// is too much, so a second round is quick. It runs with the rights of the customer.
func syncFiles(ctx context.Context, s Source, account string) error {
	if err := s.check(); err != nil {
		return err
	}
	if s.Stage != "" || s.Place.Kind != "local" {
		return core.ErrNotFound
	}
	a, err := owned(account)
	if err != nil {
		return err
	}
	uid, _, err := idsOf(a.Name)
	if err != nil {
		return err
	}
	// Without a command line the home folder belongs to root, and only "sites" to the customer.
	from, to := "/home", home(a.Name)
	if !a.Shell {
		from, to = from+"/sites", to+"/sites"
	}
	args := []string{"restore", "--no-lock", s.Snap + ":" + from, "--target", "/to", "--overwrite", "if-changed", "--delete"}
	posts, _, err := signposts(a.Name)
	if err != nil {
		return err
	}
	if a.Shell {
		args = append(args, "--exclude", "/"+locked)
	}
	for _, d := range posts { // not in the backup, and not too much either
		args = append(args, "--exclude", strings.TrimPrefix("/home/sites/", from)+d)
	}
	crates, err := cratesOf(a.Name, func(string) bool { return true })
	if err != nil {
		return err
	}
	for _, c := range crates { // the images are here already and not in the backup
		args = append(args, "--exclude", strings.TrimPrefix("/home/sites/", from)+c.Dir+"/.home/.cache")
	}
	if err := aroundCrates(ctx, &s, crates, func(d string) string { return "sites/" + d }, func() error {
		return s.do(ctx, false, job{uid: strconv.Itoa(uid), change: []string{to + ":/to"}, out: io.Discard}, args...)
	}); err != nil || a.Shell {
		return err
	}
	return s.beside(ctx, a.Name, true)
}

func vaultFile(r *http.Request) (string, string, error) {
	q := r.URL.Query()
	name, file := q.Get("name"), q.Get("file")
	if !reRepo.MatchString(name) || !reVaultFile.MatchString(file) {
		return "", "", core.ErrDenied
	}
	return filepath.Join(vaultDir, name, file), path.Base(file), nil
}

func (e *Engine) moveGet(w http.ResponseWriter, r *http.Request) {
	at, _, err := vaultFile(r)
	if err != nil {
		fail(w, err)
		return
	}
	f, err := os.Open(at)
	if err != nil {
		fail(w, core.ErrNotFound.With(err))
		return
	}
	defer f.Close()
	if _, err := io.Copy(w, f); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func (e *Engine) movePut(w http.ResponseWriter, r *http.Request) {
	err := func() error {
		at, sum, err := vaultFile(r)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(at), ".new-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(f, h), r.Body)
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
		if sum != "config" && hex.EncodeToString(h.Sum(nil)) != sum {
			return core.Conflict(core.T("A file was damaged on its way.", "Bir dosya yolda bozuldu."))
		}
		return os.Rename(f.Name(), at)
	}()
	if err != nil {
		fail(w, err)
	}
}

// mailGet sends the messages of a mailbox that came after a moment. The answer says what the clock of this server showed.
func (e *Engine) mailGet(w http.ResponseWriter, r *http.Request) {
	at, err := mailFolder(r.URL.Query().Get("address"))
	if err != nil {
		fail(w, err)
		return
	}
	since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if err != nil {
		fail(w, core.ErrDenied)
		return
	}
	w.Header().Set("X-Now", strconv.FormatInt(time.Now().Unix(), 10))
	root, err := os.OpenRoot(vmail + "/" + at)
	if errors.Is(err, fs.ErrNotExist) {
		return // nobody ever wrote to it
	}
	if err != nil {
		fail(w, err)
		return
	}
	defer root.Close()
	if err := tarRoot(root, "", w, func(p string, st fs.FileInfo) bool {
		in := path.Base(path.Dir(p))
		return st.IsDir() || st.Mode().IsRegular() && (in == "cur" || in == "new") && changed(st).Unix() >= since // the time of the file is the one of the letter, which may be old
	}); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func (e *Engine) mailPut(w http.ResponseWriter, r *http.Request) {
	at, err := mailFolder(r.URL.Query().Get("address"))
	if err == nil {
		err = putMail(r.Context(), at, r.Body)
	}
	if err != nil {
		fail(w, err)
	}
}
