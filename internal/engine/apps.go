package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
)

// Programs people install into their sites. The engine does not know them: it runs what the panel sends as the customer,
// and keeps copies of a program, its files and its database, where the customer cannot change them.

// AppAt says where a program lives: a folder below that of the site, "." for all of it. Skip are folders in it that
// belong to other programs.
type AppAt struct {
	ID   int64    `json:"id"` // the site
	Dir  string   `json:"dir"`
	Skip []string `json:"skip,omitempty"`
	DB   Database `json:"db"`
}

// AppCopy is one kept state of a program.
type AppCopy struct {
	Name    string `json:"name"` // 20261231-030000
	At      int64  `json:"at"`
	Size    int64  `json:"size"`
	Version string `json:"version"`
	Why     string `json:"why,omitempty"` // update, live, or "" when somebody asked for it
	DB      string `json:"db,omitempty"`
}

const (
	maxSaid    = 4 << 20
	copiesKept = 5
)

var reBase = regexp.MustCompile(`[0-9]+\.[0-9.]*[0-9]`)

func (a *AppAt) site() (core.Site, error) {
	s, err := siteByID(a.ID)
	if err != nil {
		return s, err
	}
	for _, d := range append([]string{a.Dir}, a.Skip...) {
		if d == "." {
			continue
		}
		if p, err := core.FolderPath("dir", d); err != nil || p != "/"+d || strings.HasPrefix(d, ".home") {
			return s, core.ErrDenied
		}
	}
	if a.DB.Name != "" {
		if err := a.DB.check(); err != nil {
			return s, err
		}
		if a.DB.Account != s.Account {
			return s, core.ErrDenied
		}
	}
	return s, nil
}

// not writes the folders that stay out as options of tar and as a question of find. The names were checked: they hold
// letters, digits and - _ . / only.
func (a *AppAt) not() (tar, find string) {
	out := []string{}
	if a.Dir == "." {
		out = append(out, ".home", pictures.Folder)
	}
	for _, d := range a.Skip {
		if a.Dir == "." {
			out = append(out, d)
		} else if in, ok := strings.CutPrefix(d, a.Dir+"/"); ok {
			out = append(out, in)
		}
	}
	for i, d := range out {
		tar += " --exclude=./" + d
		if i > 0 {
			find += " -o "
		}
		find += "-path ./" + d
	}
	if find != "" {
		find = `\( ` + find + ` \) -prune -o `
	}
	return tar, find
}

func (a *AppAt) pack(ctx context.Context, s *core.Site, w io.Writer, log func(string)) error {
	tar, _ := a.not()
	return runApp(ctx, s, "cd '"+a.Dir+"' && { tar --anchored"+tar+" --warning=no-file-changed -cf - . || [ $? -eq 1 ]; }", nil, w, log)
}

// unpack puts files in the place of those that are there. Everything runs as the customer, so a link leads nowhere else.
func (a *AppAt) unpack(ctx context.Context, s *core.Site, r io.Reader, log func(string)) error {
	return runApp(ctx, s, a.clear()+" && tar -xf -", r, nil, log)
}

func (a *AppAt) clear() string {
	_, find := a.not()
	// Some programs, Drupal for one, take the right to write away from a folder of theirs.
	return "mkdir -p '" + a.Dir + "' && cd '" + a.Dir + "' && find . -mindepth 1 " + find + "-type d ! -perm -u=wx -exec chmod u+wx {} \\; && find . -mindepth 1 " + find + "! -type d -exec rm -f {} + && find . -mindepth 1 -depth -type d -empty -not -path './.home/*' -delete"
}

// still stops a program while its files are read or written, because it may keep a database among them.
func (e *Engine) still(ctx context.Context, s *core.Site, log func(string)) (again func() error, err error) {
	if !s.Kind.App() || s.App.Stopped || s.Suspended {
		return func() error { return nil }, nil
	}
	if err := systemctl(ctx, "stop", s.Unit()); err != nil {
		return nil, err
	}
	return func() error { return e.startUnit(context.WithoutCancel(ctx), s, true, log) }, nil
}

// reCopy is the name of a copy: when it was made.
var reCopy = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}$`)

func sizeOf(dir string) (n int64, err error) {
	all, err := os.ReadDir(dir)
	for _, f := range all {
		if st, err := f.Info(); err == nil {
			n += st.Size()
		}
	}
	return n, err
}

func appCopies(account string, app int64) string {
	return filepath.Join(brand.Backups, account, "app-"+strconv.FormatInt(app, 10))
}

func (e *Engine) saveApp(ctx context.Context, app int64, at *AppAt, c AppCopy, log func(string)) (_ *AppCopy, err error) {
	s, err := at.site()
	if err != nil {
		return nil, err
	}
	dir := appCopies(s.Account, app)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	now := time.Now()
	c.Name, c.At, c.DB = now.UTC().Format("20060102-150405"), now.Unix(), at.DB.Name
	if exists(filepath.Join(dir, c.Name)) {
		return nil, core.Conflict(core.T("There is a copy of this very second already.", "Bu saniyeye ait bir kopya zaten var."))
	}
	tmp, err := os.MkdirTemp(dir, ".new-*") // a half-made copy never carries the name of a finished one
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	again, err := e.still(ctx, &s, log)
	if err != nil {
		return nil, err
	}
	err = keep(tmp+"/files.tar", func(w io.Writer) error { return at.pack(ctx, &s, w, log) })
	if err = errors.Join(err, again()); err != nil {
		return nil, err
	}
	if at.DB.Name != "" {
		if err := keep(tmp+"/db.sql.gz", func(w io.Writer) error { return dumpDB(ctx, at.DB, w) }); err != nil {
			return nil, err
		}
		login, err := loginOf(ctx, at.DB)
		if err != nil {
			return nil, err
		}
		if err := keep(tmp+"/login", func(w io.Writer) error { _, err := io.WriteString(w, login); return err }); err != nil {
			return nil, err
		}
	}
	if c.Size, err = sizeOf(tmp); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	if err := keep(tmp+"/app.json", func(w io.Writer) error { _, err := w.Write(raw); return err }); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, filepath.Join(dir, c.Name)); err != nil {
		return nil, err
	}
	all, err := listAppCopies(s.Account, app)
	if err != nil {
		return nil, err
	}
	for _, old := range all[min(copiesKept, len(all)):] {
		if err := os.RemoveAll(filepath.Join(dir, old.Name)); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

var reLogin = regexp.MustCompile(`^(\*[0-9A-F]{40}|md5[0-9a-f]{32}|SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+)$`)

// loginOf reads what the database keeps in the place of a password. The names in d were checked.
func loginOf(ctx context.Context, d Database) (string, error) {
	var b strings.Builder
	var err error
	if d.Engine == "mariadb" {
		err = mariadb(ctx, "SELECT authentication_string FROM mysql.user WHERE User = '"+d.User+"' AND Host = 'localhost';", &b)
	} else {
		err = postgres(ctx, "SELECT rolpassword FROM pg_authid WHERE rolname = "+literal(d.User)+";", &b)
	}
	if err != nil {
		return "", err
	}
	if l := strings.TrimSpace(b.String()); reLogin.MatchString(l) {
		return l, nil
	}
	return "", nil // somebody changed how this user signs in; that stays as it is
}

func setLogin(ctx context.Context, d Database, login string) error {
	if !reLogin.MatchString(login) || (login[0] == '*') != (d.Engine == "mariadb") {
		return core.ErrDenied
	}
	if d.Engine == "mariadb" {
		return mariadb(ctx, "ALTER USER '"+d.User+"'@'localhost' IDENTIFIED BY PASSWORD '"+login+"', '"+d.User+"'@'127.0.0.1' IDENTIFIED BY PASSWORD '"+login+"';", nil)
	}
	return postgres(ctx, `ALTER ROLE "`+d.User+`" PASSWORD `+literal(login)+";", nil)
}

func keep(path string, f func(io.Writer) error) error {
	w, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(f(w), w.Sync(), w.Close())
}

func listAppCopies(account string, app int64) ([]AppCopy, error) {
	files, err := filepath.Glob(appCopies(account, app) + "/*/app.json")
	if err != nil {
		return nil, err
	}
	out := []AppCopy{}
	for _, f := range files {
		var c AppCopy
		if raw, err := os.ReadFile(f); err != nil || json.Unmarshal(raw, &c) != nil {
			continue
		}
		c.Name = filepath.Base(filepath.Dir(f))
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b AppCopy) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}

func (e *Engine) backApp(ctx context.Context, app int64, at *AppAt, name string, log func(string)) error {
	s, err := at.site()
	if err != nil {
		return err
	}
	dir := filepath.Join(appCopies(s.Account, app), name)
	if !reCopy.MatchString(name) || !exists(dir+"/app.json") {
		return core.ErrNotFound
	}
	if at.DB.Name != "" {
		if err := run(ctx, "gzip", "-t", dir+"/db.sql.gz"); err != nil {
			return core.Conflict(core.T("This backup is damaged, so nothing was changed.", "Bu yedek bozuk, bu yüzden hiçbir şey değiştirilmedi.")).With(err)
		}
	}
	f, err := os.Open(dir + "/files.tar")
	if err != nil {
		return err
	}
	defer f.Close()
	again, err := e.still(ctx, &s, log)
	if err != nil {
		return err
	}
	err = at.unpack(ctx, &s, f, log)
	if err == nil && at.DB.Name != "" {
		err = func() error {
			f, err := os.Open(dir + "/db.sql.gz")
			if err != nil {
				return err
			}
			defer f.Close()
			r, err := unzipped(f)
			if err != nil {
				return err
			}
			if err := loadDB(ctx, at.DB, r, true); err != nil {
				return err
			}
			// The files that came back hold the password of that time.
			login, err := os.ReadFile(dir + "/login")
			if errors.Is(err, os.ErrNotExist) || err == nil && len(login) == 0 {
				return nil // nobody knew it then
			} else if err != nil {
				return err
			}
			return setLogin(ctx, at.DB, string(login))
		}()
	}
	return errors.Join(err, again(), e.fresh(ctx, &s, log))
}

// fresh lets PHP forget the files it had read.
func (e *Engine) fresh(ctx context.Context, s *core.Site, log func(string)) error {
	if s.Kind != core.KindPHP || s.Suspended {
		return nil
	}
	return e.startUnit(ctx, s, true, log)
}

// copyApp puts one program in the place of another one of the same customer, files and database.
func (e *Engine) copyApp(ctx context.Context, from, to *AppAt, files, db bool, log func(string)) error {
	a, err := from.site()
	if err != nil {
		return err
	}
	b, err := to.site()
	if err != nil {
		return err
	}
	if a.Account != b.Account || a.ID == b.ID && from.Dir == to.Dir || db && (from.DB.Name == "") != (to.DB.Name == "") || db && from.DB.Engine != to.DB.Engine {
		return core.ErrDenied
	}
	// The other end tells apart a stream that is complete from one that broke off.
	pipe := func(write func(io.Writer) error, read func(io.Reader) error) error {
		r, w := io.Pipe()
		wrote := make(chan error, 1)
		go func() {
			err := write(w)
			_ = w.CloseWithError(err)
			wrote <- err
		}()
		err := read(r)
		_ = r.CloseWithError(errors.New("the reader has ended"))
		if bad := <-wrote; err == nil && bad != nil {
			err = bad
		}
		return err
	}
	againA, err := e.still(ctx, &a, log)
	if err != nil {
		return err
	}
	againB, err := e.still(ctx, &b, log)
	if err != nil {
		return errors.Join(err, againA())
	}
	if files {
		log("› " + a.Dir + " → " + b.Dir)
		err = pipe(func(w io.Writer) error { return from.pack(ctx, &a, w, log) }, func(r io.Reader) error { return to.unpack(ctx, &b, r, log) })
	}
	if err == nil && db && from.DB.Name != "" {
		log("› " + from.DB.Name + " → " + to.DB.Name)
		err = pipe(func(w io.Writer) error { return dumpDB(ctx, from.DB, w) }, func(r io.Reader) error {
			r, err := unzipped(r)
			if err != nil {
				return err
			}
			return loadDB(ctx, to.DB, r, true)
		})
	}
	return errors.Join(err, againA(), againB(), e.fresh(ctx, &b, log))
}

func (e *Engine) apps() {
	// What a script of the panel says comes back as text. It ran among the files of a customer, so it can be anything.
	add(e, "app.ask", func(ctx context.Context, in struct {
		ID     int64
		Script string
		Input  string
		Fresh  bool // take the first page away
		Loud   bool // what it says goes into the log
		Still  bool // the program stands still meanwhile, and who asks starts it again
	}, log func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		if in.Script == "" || len(in.Script) > 90<<10 {
			return nil, core.ErrDenied
		}
		if in.Fresh {
			if err := dropStarter(&s); err != nil {
				return nil, err
			}
		}
		again := func() error { return nil }
		if in.Still {
			if again, err = e.still(ctx, &s, log); err != nil {
				return nil, err
			}
		}
		b := &cut{left: maxSaid}
		if in.Loud {
			err = runApp(ctx, &s, in.Script, strings.NewReader(in.Input), nil, log)
		} else {
			err = runApp(ctx, &s, in.Script, strings.NewReader(in.Input), b, log)
		}
		if err != nil {
			err = errors.Join(err, again())
		}
		return strings.ToValidUTF8(b.String(), "\uFFFD"), err
	})
	// Some programs want a certain age of the database.
	add(e, "app.base", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		out := map[string]string{}
		for name, file := range map[string]string{"mariadb": "/usr/sbin/mariadbd", "postgresql": "/usr/bin/psql"} {
			if exists(file) {
				said, _ := output(ctx, file, "--version")
				out[name] = reBase.FindString(said)
			}
		}
		return out, nil
	})
	add(e, "app.clear", func(ctx context.Context, in AppAt, log func(string)) (any, error) {
		s, err := in.site()
		if err != nil {
			return nil, err
		}
		again, err := e.still(ctx, &s, log)
		if err != nil {
			return nil, err
		}
		line := in.clear()
		if in.Dir == "." {
			line += " && mkdir -p '" + s.Public + "'"
		} else {
			line += " && { cd / && rmdir '" + siteDir(&s) + "/" + in.Dir + "' 2>/dev/null || true; }"
		}
		return nil, errors.Join(runApp(ctx, &s, line, nil, nil, log), again())
	})
	add(e, "app.save", func(ctx context.Context, in struct {
		App     int64
		At      AppAt
		Version string
		Why     string
	}, log func(string)) (any, error) {
		return e.saveApp(ctx, in.App, &in.At, AppCopy{Version: in.Version, Why: in.Why}, log)
	})
	add(e, "app.back", func(ctx context.Context, in struct {
		App  int64
		At   AppAt
		Name string
	}, log func(string)) (any, error) {
		return nil, e.backApp(ctx, in.App, &in.At, in.Name, log)
	})
	add(e, "app.copies", func(ctx context.Context, in struct {
		App int64
		ID  int64
	}, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		return listAppCopies(s.Account, in.App)
	})
	// forget removes one copy, or all of them when no name is given.
	add(e, "app.forget", func(ctx context.Context, in struct {
		App  int64
		ID   int64
		Name string
	}, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		dir := appCopies(s.Account, in.App)
		if in.Name != "" {
			if !reCopy.MatchString(in.Name) {
				return nil, core.ErrNotFound
			}
			dir = filepath.Join(dir, in.Name)
		}
		return nil, os.RemoveAll(dir)
	})
	add(e, "app.copy", func(ctx context.Context, in struct {
		From, To  AppAt
		Files, DB bool
	}, log func(string)) (any, error) {
		return nil, e.copyApp(ctx, &in.From, &in.To, in.Files, in.DB, log)
	})
}

// cut keeps the beginning of what is written and lets the rest go.
type cut struct {
	bytes.Buffer
	left int
}

func (c *cut) Write(p []byte) (int, error) {
	n := min(len(p), c.left)
	c.left -= n
	c.Buffer.Write(p[:n])
	return len(p), nil
}
