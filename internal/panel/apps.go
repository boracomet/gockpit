package panel

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// Installed is a program that lives in a site.
type Installed struct {
	ID      int64     `json:"id"`
	Site    int64     `json:"site"`
	Domain  string    `json:"domain"`
	Path    string    `json:"path"` // /blog, or nothing for the whole site
	App     string    `json:"app"`
	Title   string    `json:"title"`
	User    int64     `json:"user"`
	Owner   string    `json:"owner"`
	Version string    `json:"version"`
	Newest  string    `json:"newest,omitempty"` // when there is a newer one
	Size    int64     `json:"size"`             // files and database, in bytes
	Auto    string    `json:"auto"`             // off, small or all: which updates come by themselves
	Admin   string    `json:"admin,omitempty"`
	Live    int64     `json:"live,omitempty"` // this is a test copy of that one
	LiveAt  string    `json:"live_at,omitempty"`
	State   string    `json:"state"` // new or ready
	Tried   string    `json:"tried,omitempty"`
	Looked  int64     `json:"looked"`
	Created int64     `json:"created"`
	DB      int64     `json:"db,omitempty"`
	Off     bool      `json:"off,omitempty"` // the account is paused
	Of      App       `json:"-"`
	Kind    core.Kind `json:"kind"`
	server  int64
}

// Address is where it opens.
func (i Installed) Address() string { return "https://" + i.Domain + i.Path }

// Shown is the address as people read it.
func (i Installed) Shown() string { return core.ShowDomain(i.Domain) + i.Path }

func appLink(id int64) string { return "/apps/" + itoa(id) }

const appCols = `SELECT a.id, a.site, s.domain, a.path, a.app, s.user, u.email, a.version, a.size, a.auto, a.admin, coalesce(a.live, 0), coalesce((SELECT x.domain || l.path FROM apps l JOIN sites x ON x.id = l.site WHERE l.id = a.live), ''),
	a.state, a.newest, a.tried, a.looked, a.created, coalesce(a.db, 0), (u.suspended <> 0 OR u.over <> 0), s.server, json_extract(s.spec, '$.kind') FROM apps a JOIN sites s ON s.id = a.site JOIN users u ON u.id = s.user WHERE `

func (p *Panel) installed(ctx context.Context, where string, args ...any) ([]Installed, error) {
	all, err := store.Query(ctx, p.DB, func(scan func(...any) error) (i Installed, err error) {
		return i, scan(&i.ID, &i.Site, &i.Domain, &i.Path, &i.App, &i.User, &i.Owner, &i.Version, &i.Size, &i.Auto, &i.Admin, &i.Live, &i.LiveAt, &i.State, &i.Newest, &i.Tried, &i.Looked, &i.Created, &i.DB, &i.Off, &i.server, &i.Kind)
	}, appCols+where+` ORDER BY s.domain, a.path`, args...)
	if err != nil {
		return nil, err
	}
	known := p.knownReleases(ctx)
	for n := range all {
		i := &all[n]
		i.Of, _ = AppByName(i.App)
		i.Title = cmp.Or(i.Of.Title, i.App)
		if !i.Of.perPHP && !i.Of.perBase { // the others depend on their server: lookApp wrote theirs down
			i.Newest = known[i.App]
		}
		if i.Of.Fixed || i.Version == "" || !newer(i.Newest, i.Version) {
			i.Newest = ""
		}
	}
	return all, nil
}

// Apps lists the programs u may see. site limits it to one site.
func (p *Panel) Apps(ctx context.Context, u *User, site int64) ([]Installed, error) {
	where, args := p.below(u, "s.user")
	if site != 0 {
		where, args = where+" AND a.site = ?", append(args, site)
	}
	return p.installed(ctx, where+u.only("a.site"), args...)
}

// AppOf is one of them.
func (p *Panel) AppOf(ctx context.Context, u *User, id int64) (i Installed, err error) {
	where, args := p.below(u, "s.user")
	all, err := p.installed(ctx, where+u.only("a.site")+" AND a.id = ?", append(args, id)...)
	if err != nil {
		return i, err
	}
	if len(all) == 0 {
		return i, core.ErrNotFound
	}
	return all[0], nil
}

// place is everything needed to work on one program.
type place struct {
	Installed
	s    Site
	t    User
	c    caller
	at   engine.AppAt
	db   *Database
	arch string
}

type caller interface {
	Call(ctx context.Context, op string, in, out any, log func(string)) error
}

func (p *Panel) placeOf(ctx context.Context, u *User, id int64) (x *place, err error) {
	x = &place{}
	if x.Installed, err = p.AppOf(ctx, u, id); err != nil {
		return nil, err
	}
	if x.Of.Name == "" {
		return nil, core.Conflict(core.T("The shop does not have this program any more.", "Bu program artık mağazada yok."))
	}
	if x.Off {
		return nil, errPaused
	}
	return x, p.fill(ctx, x)
}

// fill looks up what belongs to a program: its site, its customer, its server and its database.
func (p *Panel) fill(ctx context.Context, x *place) (err error) {
	if x.s, err = scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, x.Site).Scan); err != nil {
		return err
	}
	if x.t, err = p.user(ctx, p.DB, x.s.User); err != nil {
		return err
	}
	if x.c, err = p.Engine(ctx, x.s.Server); err != nil {
		return err
	}
	x.at = engine.AppAt{ID: x.Site, Dir: "."}
	if x.Path != "" {
		x.at.Dir = path.Join(x.s.Public, x.Path)
	}
	others, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT path FROM apps WHERE site = ? AND id <> ? AND path <> ''`, x.Site, x.ID)
	if err != nil {
		return err
	}
	for _, o := range others {
		if d := path.Join(x.s.Public, o); x.at.Dir == "." || strings.HasPrefix(d, x.at.Dir+"/") {
			x.at.Skip = append(x.at.Skip, d)
		}
	}
	x.db = nil
	if x.DB != 0 {
		all, err := p.databases(ctx, "d.id = ? AND d.user = ?", x.DB, x.s.User)
		if err != nil {
			return err
		}
		if len(all) > 0 {
			x.db, x.at.DB = &all[0], all[0].wire(x.s.Account)
		}
	}
	return nil
}

// whole says no when the panel does not know the database: a copy without it would be worth nothing.
func (x *place) whole() error {
	if x.Of.DB != "" && x.db == nil && !slices.Contains(x.Of.Databases(), "file") {
		return core.Conflict(core.T("The panel does not know the database of this program, so it cannot make a backup of it.", "Panel bu programın veritabanını tanımıyor, bu yüzden yedeğini alamaz."))
	}
	return nil
}

var errAppBusy = core.Conflict(core.T("Something else is going on with a program of this site. Wait until it has ended.", "Bu sitedeki bir programda başka bir iş sürüyor. Bitmesini bekleyin."))

// workOn is hold for work that writes to the account: the last round of a move waits for it, and none begins during that round.
func (p *Panel) workOn(ctx context.Context, user int64, sites ...int64) (func(), error) {
	done, err := p.writing(ctx, user)
	if err != nil {
		return nil, err
	}
	free, err := p.hold(sites...)
	if err != nil {
		done()
		return nil, err
	}
	return func() { free(); done() }, nil
}

// hold keeps other work on the programs of these sites out until the returned function is called.
func (p *Panel) hold(sites ...int64) (func(), error) {
	slices.Sort(sites)
	sites = slices.Compact(sites)
	for n, s := range sites {
		if _, taken := p.busy.LoadOrStore(s, true); taken {
			for _, back := range sites[:n] {
				p.busy.Delete(back)
			}
			return nil, errAppBusy
		}
	}
	return func() {
		for _, s := range sites {
			p.busy.Delete(s)
		}
	}, nil
}

// values are what a script gets on its input, in this order.
type values struct {
	DBPass, Pass, Email, Title, Language, OldURL, Trial, Live, Key, Auto, What string
	Release
}

var valueNames = []string{"ROOT", "URL", "DBTYPE", "DBNAME", "DBPASS", "ADMIN", "PASS", "EMAIL", "TITLE", "LANGUAGE", "KEY", "VERSION", "FILE", "SUM", "OLDURL", "OTHERS", "MORE", "TRIAL", "LIVE", "AUTO", "WHAT"}

var plainTitle = strings.NewReplacer("'", "", `"`, "", "$", "", "`", "", `\`, "", "\n", " ", "\r", "")

// script runs one part of the script of a program. Without loud its answer comes back, otherwise it goes into the log.
func (x *place) script(ctx context.Context, do string, v values, loud bool, log func(string)) (string, error) {
	root := x.at.Dir
	if root == "." && x.Of.Public == "" && x.Of.Kind == core.KindPHP {
		root = x.s.Public
	}
	if v.Key == "" {
		v.Key = core.Secret(40)
	}
	in := []string{root, x.Address(), x.at.DB.Engine, x.at.DB.Name, v.DBPass, x.Admin, v.Pass, v.Email, plainTitle.Replace(v.Title), cmp.Or(v.Language, "en"), v.Key, v.Version, v.File, v.Sum, v.OldURL, strings.Join(x.at.Skip, " "), x.Of.more, v.Trial, v.Live, v.Auto, v.What}
	var b strings.Builder
	for n, name := range valueNames {
		b.WriteString("IFS= read -r " + name + "\n")
		in[n] = strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == 0 {
				return -1
			}
			return r
		}, in[n])
	}
	b.WriteString(x.Of.source() + "\n" + do + "\n")
	var out, last string
	quiet := log == nil
	if quiet { // nobody sees a log, so the reason belongs into the answer
		log = func(l string) { last = cmp.Or(strings.TrimSpace(l), last) }
	}
	err := x.c.Call(ctx, "app.ask", map[string]any{"id": x.Site, "script": b.String(), "input": strings.Join(in, "\n") + "\n", "loud": loud, "fresh": do == "install", "still": do == "update" || do == "password"}, &out, log)
	var e *core.Error
	if quiet && last != "" && errors.As(err, &e) && e.Code == "command" {
		last = string([]rune(last)[:min(len([]rune(last)), 300)])
		err = &core.Error{Status: e.Status, Code: e.Code, Msg: core.Tf("%s did not take it: %s", "%s bunu kabul etmedi: %s", x.Of.Title, last)}
	}
	return strings.TrimSpace(out), err
}

// reshape changes the settings of a site in the middle of other work. That may have taken minutes, so it begins with the
// settings of this moment: a site that is gone stays gone, and one that was paused stays paused.
func (p *Panel) reshape(ctx context.Context, s *Site, change func(*core.Site), log func(string)) error {
	now, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, s.ID).Scan)
	if err != nil {
		return err
	}
	t, err := p.user(ctx, p.DB, now.User)
	if err != nil {
		return err
	}
	*s = now
	s.Suspended, s.Over = t.Suspended || t.Over, t.Over && !t.Suspended
	change(&s.Site)
	if err := s.Clean(); err != nil {
		return err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "site.apply", s.Site, nil, log); err != nil {
		return err
	}
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return keepSpec(ctx, tx, &s.Site) }); err != nil {
		return err
	}
	p.stale(*s)
	return nil
}

// runs gives the site the web server the program works with. nginx sends /remote.php/files to index.php, and then the
// Nextcloud of a phone finds nothing. Somebody who chose LiteSpeed keeps it: that one knows such addresses.
func (a *App) runs(s *core.Site) {
	if a.web != "" && (s.Web == "" || s.Web == "nginx") {
		s.Web = a.web
	}
}

// needs gives PHP what the program asks for, and never takes anything away.
func (a *App) needs(s *core.Site) {
	s.PHP.Memory, s.PHP.Upload, s.PHP.Time, s.PHP.Vars = max(s.PHP.Memory, a.php.Memory), max(s.PHP.Upload, a.php.Upload), max(s.PHP.Time, a.php.Time), max(s.PHP.Vars, a.php.Vars)
	s.PHP.Exec = s.PHP.Exec || a.php.Exec
	for k, v := range a.php.Ini {
		if s.PHP.Ini == nil {
			s.PHP.Ini = map[string]string{}
		}
		if s.PHP.Ini[k] == "" {
			s.PHP.Ini[k] = v
		}
	}
}

// runsOn tells whether a program can live with a version of PHP, Node.js or Python.
func (a *App) runsOn(version string) error {
	if version != "" && (a.From != "" && compare(version, a.From) < 0 || a.To != "" && compare(version, a.To) > 0) {
		what := a.From + "+"
		if a.To != "" {
			what = cmp.Or(a.From, "…") + " – " + a.To
		}
		name := map[core.Kind]string{core.KindPHP: "PHP", core.KindNode: "Node.js", core.KindPython: "Python"}[a.Kind]
		return core.Bad("version", core.Tf("%s needs %s %s; this site has %s.", "%s için %s %s gerekir; bu sitede %s var.", a.Title, name, what, version))
	}
	return nil
}

// fits is the version of PHP, Node.js or Python a new site gets for a program: the usual one, or the closest it runs on.
func (p *Panel) fits(ctx context.Context, server int64, a *App) string {
	v := p.usual(ctx, server, a.Kind)
	switch {
	case v == "" || a.runsOn(v) == nil:
		return v
	case a.To != "" && compare(v, a.To) > 0:
		return a.To
	}
	return a.From
}

// NewApp is what the form of the shop sends.
type NewApp struct {
	App      string                               `json:"app"`
	Site     int64                                `json:"site"`   // an existing site, or
	Domain   string                               `json:"domain"` // a new one
	WWW      bool                                 `json:"www"`
	User     int64                                `json:"user"`
	Path     string                               `json:"path"`    // /blog, or nothing
	Version  string                               `json:"version"` // of PHP, Node.js or Python, for a new site
	DB       string                               `json:"db"`
	Language string                               `json:"language"`
	Title    string                               `json:"title"`
	Admin    string                               `json:"admin"`
	Password string                               `json:"password"`
	Email    string                               `json:"email"`
	Auto     string                               `json:"auto"`
	Release  string                               `json:"release"` // an older version of the program
	after    func(ctx context.Context, err error) // told when the installation ends
}

// MadeApp is the answer to an installation.
type MadeApp struct {
	Site     int64  `json:"site"`
	Task     int64  `json:"task"`
	Admin    string `json:"admin,omitempty"`
	Password string `json:"password,omitempty"`
	Address  string `json:"address"`
}

var autoWays = []string{"off", "small", "all"}

// wish checks what somebody asks for and fills in the rest.
func (p *Panel) wish(t *User, a *App, in *NewApp, domain string) (err error) {
	if in.DB == "" && a.DB != "" {
		in.DB = a.Databases()[0]
	}
	if a.DB != "" && !slices.Contains(a.Databases(), in.DB) {
		return core.Bad("db", core.Tf("%s cannot use this database.", "%s bu veritabanını kullanamaz.", a.Title))
	}
	if in.Language == "" {
		in.Language = t.Locale
	}
	if !slices.Contains(a.Langs, in.Language) {
		in.Language = "en"
	}
	if in.Auto = cmp.Or(in.Auto, "off"); !slices.Contains(autoWays, in.Auto) {
		return core.Bad("auto", core.T("Choose which updates come by themselves.", "Hangi güncellemelerin kendiliğinden yapılacağını seçin."))
	}
	if t.Limits.RAM > 0 && a.Memory > t.Limits.RAM {
		return core.Conflict(core.Tf("%s needs %d MB of memory; the package of this account has %d MB.", "%s için %d MB bellek gerekir; bu hesabın paketinde %d MB var.", a.Title, a.Memory, t.Limits.RAM))
	}
	if a.Kind.App() && !t.Limits.Apps {
		return core.Conflict(core.T("The package of this account has no Node.js, Python or other programs.", "Bu hesabın paketinde Node.js, Python ve diğer programlar yok."))
	}
	if in.Path = strings.TrimSpace(in.Path); in.Path == "/" {
		in.Path = ""
	}
	if in.Path != "" {
		if in.Path, err = core.FolderPath("path", in.Path); err != nil {
			return err
		}
		if !a.Folder {
			return core.Bad("path", core.Tf("%s needs a site of its own; it does not work in a folder.", "%s kendi sitesini ister; bir klasörde çalışmaz.", a.Title))
		}
		if strings.Contains(in.Path, "/.") {
			return core.Bad("path", core.T("The name of the folder cannot begin with a dot.", "Klasör adı noktayla başlayamaz."))
		}
	}
	if in.Email, err = core.Email("email", cmp.Or(strings.TrimSpace(in.Email), t.Email)); err != nil {
		return err
	}
	in.Admin = cmp.Or(strings.TrimSpace(in.Admin), t.Account)
	if err := core.LoginName("admin", in.Admin); err != nil {
		return err
	}
	if in.Password == "" {
		in.Password = core.Password()
	} else if err := p.checkPassword(in.Password, in.Email, in.Admin); err != nil {
		return err
	}
	in.Title = cmp.Or(strings.TrimSpace(in.Title), core.ShowDomain(domain))
	in.Title, err = core.Line("title", in.Title, 100)
	return err
}

// who is the name people sign in with.
func (a *App) who(in *NewApp) string {
	if a.Mail {
		return in.Email
	}
	return in.Admin
}

// AddApp installs a program into a new site, an existing one or a folder of it.
func (p *Panel) AddApp(ctx context.Context, u *User, in NewApp) (m MadeApp, err error) {
	a, ok := AppByName(in.App)
	if !ok {
		return m, core.ErrNotFound
	}
	if in.Site == 0 {
		if in.Path != "" {
			return m, core.Bad("path", core.T("A folder needs a site that is there already.", "Klasör için var olan bir site gerekir."))
		}
		made, err := p.AddSite(ctx, u, NewSite{User: in.User, Domain: in.Domain, WWW: in.WWW, Kind: a.Kind, Version: in.Version, App: in.App, more: &in})
		if err != nil {
			return m, err
		}
		return MadeApp{Site: made.ID, Task: made.Task, Admin: made.Admin, Password: made.Password, Address: "https://" + made.name}, nil
	}
	s, err := p.Site(ctx, u, in.Site)
	if err != nil {
		return m, err
	}
	t, err := p.user(ctx, p.DB, s.User)
	if err != nil {
		return m, err
	}
	if t.Suspended || t.Over {
		return m, errPaused
	}
	if err := p.wish(&t, &a, &in, s.Domain); err != nil {
		return m, err
	}
	version := s.PHP.Version
	if s.Kind.App() {
		version = s.App.Version
	}
	if s.Kind != a.Kind {
		if in.Path != "" || s.Kind == core.KindContainer || s.Kind != core.KindPHP && s.Kind != core.KindStatic && !s.Kind.App() {
			return m, core.Bad("site", core.Tf("%s does not fit into this site. Make a new one for it.", "%s bu siteye uymuyor. Onun için yeni bir site oluşturun.", a.Title))
		}
		version = p.fits(ctx, s.Server, &a)
	}
	if err := a.runsOn(version); err != nil {
		return m, err
	}
	if in.DB != "" && in.DB != "file" {
		if err := p.room(ctx, &t, "databases"); err != nil {
			return m, err
		}
	}
	var n int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE site = ? AND (path = ? OR ? <> '' AND path = '')`, s.ID, in.Path, a.Public).Scan(&n); err != nil {
		return m, err
	}
	if n > 0 {
		return m, core.Bad("path", core.T("There is a program in this place already.", "Bu yerde zaten bir program var."))
	}
	free, err := p.workOn(ctx, s.User, s.ID)
	if err != nil {
		return m, err
	}
	p.Audit(ctx, u, "app.add", s.Domain+in.Path+" "+a.Name)
	m = MadeApp{Site: s.ID, Address: "https://" + core.ShowDomain(s.Domain) + in.Path}
	if a.Login {
		m.Admin, m.Password = a.who(&in), in.Password
	}
	m.Task, err = p.Start(ctx, u, core.Tf("Install %s", "%s kuruluyor", a.Title), "/apps/mine", func(ctx context.Context, log func(string)) (err error) {
		if in.after != nil {
			defer func() { in.after(ctx, err) }()
		}
		defer free()
		if s.Kind != a.Kind {
			if err := p.vacant(ctx, &s, &a, "", log); err != nil {
				return err
			}
			if err := p.reshape(ctx, &s, func(c *core.Site) { a.shape(c, version) }, log); err != nil {
				return err
			}
		}
		_, err = p.putApp(ctx, &t, &s, &a, &in, log)
		return err
	})
	if err != nil {
		free()
	}
	return m, err
}

// shape makes a site of the kind the program needs.
func (a *App) shape(s *core.Site, version string) {
	s.Kind, s.Rules.Follow = a.Kind, a.Kind == core.KindPHP
	if a.Kind == core.KindPHP {
		s.PHP.Version, s.App = version, core.App{}
	} else {
		s.App, s.PHP = core.App{Version: version}, core.PHP{}
	}
	if s.Web == "" || a.Kind != core.KindPHP {
		s.Web = ""
	}
}

// vacant makes sure that nothing is written over: a program only goes where there is nothing yet.
func (p *Panel) vacant(ctx context.Context, s *Site, a *App, folder string, log func(string)) error {
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	at, others := ".", ""
	if folder != "" {
		if a.web != "" && s.Web == "nginx" && s.Cache {
			return core.Conflict(core.Tf("%s needs Apache, and this site keeps finished pages with nginx (Speed). Choose another site, or turn that off first.", "%s için Apache gerekir, bu site ise hazır sayfaları nginx ile saklıyor (Hız). Başka bir site seçin ya da önce bunu kapatın.", a.Title))
		}
		at = path.Join(s.Public, folder)
	} else {
		all, err := p.installed(ctx, "a.site = ? AND a.path <> ''", s.ID)
		if err != nil {
			return err
		}
		if len(all) > 0 && (a.Public != "" || s.Kind != a.Kind) {
			return core.Conflict(core.Tf("%s needs the whole site, and there is a program in %s.", "%s sitenin tamamını ister, ama %s içinde bir program var.", a.Title, all[0].Path))
		}
		for _, o := range all {
			others += " ! -path './" + path.Join(s.Public, o.Path) + "/*'"
		}
	}
	var out string
	line := "[ -d '" + at + "' ] || exit 0; cd '" + at + "' && find . -mindepth 1 ! -type d ! -path './.home/*' ! -path './.venv/*' ! -path './.pictures/*'" + others + " 2>/dev/null | head -n 3"
	if err := c.Call(ctx, "app.ask", map[string]any{"id": s.ID, "script": line, "fresh": true}, &out, log); err != nil {
		return err
	}
	if out = strings.TrimSpace(out); out != "" {
		files := strings.ReplaceAll(strings.ReplaceAll(out, "./", ""), "\n", ", ")
		return core.Conflict(core.Tf("There are files in this place already (%s). Choose a folder such as /blog, or move them away first.", "Bu yerde zaten dosyalar var (%s). /blog gibi bir klasör seçin ya da önce onları taşıyın.", files))
	}
	return nil
}

func (p *Panel) machineOf(ctx context.Context, c caller, s *Site, a *App, db string) (on machine, err error) {
	var i engine.Info
	err = c.Call(ctx, "sys.info", struct{}{}, &i, nil)
	on = machine{Arch: cmp.Or(i.Arch, "amd64"), PHP: s.PHP.Version, DB: db}
	if err == nil && a.perBase {
		all := map[string]string{}
		err = c.Call(ctx, "app.base", struct{}{}, &all, nil)
		on.Base = all[db]
	}
	return on, err
}

// putApp does the work. When it fails, nothing of the program stays behind.
func (p *Panel) putApp(ctx context.Context, t *User, s *Site, a *App, in *NewApp, log func(string)) (id int64, err error) {
	log("› " + a.Title)
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	on, err := p.machineOf(ctx, c, s, a, in.DB)
	if err != nil {
		return 0, err
	}
	r, err := p.release(ctx, a, in.Release, on)
	if err != nil {
		return 0, err
	}
	if err := p.vacant(ctx, s, a, in.Path, log); err != nil {
		return 0, err
	}
	if a.web != "" && s.Web == "nginx" {
		log("› " + core.Tf("Apache runs this site from now on, %s needs it.", "Bu siteyi artık Apache çalıştırıyor, %s bunu istiyor.", a.Title).In(t.Locale))
	}
	if err := p.reshape(ctx, s, func(c *core.Site) {
		if in.Path == "" && a.Public != "" {
			c.Public = a.Public
		}
		a.runs(c)
		if a.Kind == core.KindPHP {
			a.needs(c)
		} else if a.start != "" { // the first page would answer where the program is set up
			c.App.Stopped = true
		}
	}, log); err != nil {
		return 0, err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO apps (site, path, app, auto, admin, created) VALUES (?,?,?,?,?,?)`, s.ID, in.Path, a.Name, in.Auto, a.who(in), p.now())
	if err != nil {
		return 0, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, err
	}
	x, row := &place{}, id // an early return sets id to 0
	defer func() {
		if err != nil {
			p.undo(context.WithoutCancel(ctx), row, x, log)
		}
	}()
	pass := ""
	if in.DB != "" && in.DB != "file" {
		if pass, err = p.appDB(ctx, t, c, s.ID, id, in.DB, log); err != nil {
			return 0, err
		}
	}
	if x.Installed, err = p.anyApp(ctx, id); err != nil {
		return 0, err
	}
	if err = p.fill(ctx, x); err != nil {
		return 0, err
	}
	log("› " + a.Title + " " + r.Version)
	if _, err = x.script(ctx, "install", values{DBPass: pass, Pass: in.Password, Email: in.Email, Title: in.Title, Language: in.Language, Release: r}, true, log); err != nil {
		return 0, err
	}
	if a.start != "" {
		if err = p.reshape(ctx, &x.s, func(c *core.Site) { a.run(c, x.Address()) }, log); err != nil {
			return 0, err
		}
		if err = c.Call(ctx, "site.do", map[string]any{"id": s.ID, "do": "restart"}, nil, log); err != nil {
			return 0, err
		}
	}
	if err = p.appRules(ctx, x, log); err != nil {
		return 0, err
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE apps SET state = 'ready' WHERE id = ?`, id); err != nil {
		return 0, err
	}
	p.lookApp(ctx, x, r.Version)
	*s = x.s
	if a.Later != (core.Text{}) {
		log("› " + a.Later.In(t.Locale))
	}
	log("✓ " + x.Address() + a.Door)
	return id, nil
}

// run is how a program starts that is a server itself.
func (a *App) run(s *core.Site, url string) {
	if s.App.Env == nil {
		s.App.Env = map[string]string{}
	}
	s.App.Start, s.App.Stopped = a.start, false
	for k, v := range a.env {
		s.App.Env[k] = strings.NewReplacer("$URL", url, "$HOST", strings.TrimPrefix(url, "https://")).Replace(v)
	}
}

func (p *Panel) anyApp(ctx context.Context, id int64) (i Installed, err error) {
	all, err := p.installed(ctx, "a.id = ?", id)
	if err == nil && len(all) == 0 {
		err = core.ErrNotFound
	}
	if err != nil {
		return i, err
	}
	return all[0], nil
}

// appDB makes a database for a program and returns its password.
func (p *Panel) appDB(ctx context.Context, t *User, c caller, site, app int64, kind string, log func(string)) (string, error) {
	var list []engine.Software
	if err := c.Call(ctx, "software.list", struct{}{}, &list, nil); err != nil {
		return "", err
	}
	for _, x := range list {
		if x.Name == kind && !x.Installed {
			log("› " + x.Title)
			if err := c.Call(ctx, "software.install", engine.Named{Name: kind}, nil, log); err != nil {
				return "", err
			}
		}
	}
	db, err := p.AddDatabase(ctx, t, NewDatabase{User: t.ID, Site: site, Engine: kind, Name: "app" + itoa(app)})
	if err != nil {
		return "", err
	}
	log("› " + db.Name)
	_, err = p.DB.ExecContext(ctx, `UPDATE apps SET db = ? WHERE id = ?`, db.ID, app)
	return db.Password, err
}

// undo takes away what an installation that failed has left.
func (p *Panel) undo(ctx context.Context, id int64, x *place, log func(string)) {
	i, err := p.anyApp(ctx, id)
	if err == nil {
		x.Installed = i
		err = p.fill(ctx, x)
	}
	if err == nil {
		err = p.takeAway(ctx, x, log)
	}
	if err != nil {
		slog.Error("a failed installation was not cleaned up", "app", id, "err", err)
	}
}

// takeAway removes files, database, rules and copies of a program.
func (p *Panel) takeAway(ctx context.Context, x *place, log func(string)) error {
	if x.Path == "" && x.Kind.App() && x.s.App.Start != "" { // nothing may write while the files go
		if err := p.reshape(ctx, &x.s, func(c *core.Site) { c.App.Stopped = true }, log); err != nil {
			return err
		}
	}
	if err := x.c.Call(ctx, "app.clear", x.at, nil, log); err != nil {
		return err
	}
	if x.db != nil {
		var others int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE db = ? AND id <> ?`, x.DB, x.ID).Scan(&others); err != nil {
			return err
		}
		if others == 0 {
			if err := p.dropDatabase(ctx, *x.db, x.s.Account); err != nil {
				return err
			}
		}
	}
	if err := x.c.Call(ctx, "app.forget", map[string]any{"app": x.ID, "id": x.Site}, nil, nil); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, x.ID); err != nil {
		return err
	}
	return p.reshape(ctx, &x.s, func(c *core.Site) {
		c.Rules.Moves = x.otherMoves(c, false)
		if x.Path == "" {
			c.Public = ""
			if x.Kind.App() {
				c.App.Start, c.App.Stopped = "", true
				for k := range x.Of.env {
					delete(c.App.Env, k)
				}
			}
		}
	}, log)
}

// Rules a program brings along

func (x *place) mark() string { return brand.Name + " Apps " + cmp.Or(x.Path, "/") }

// otherMoves are the rules of the site without those the program brought. The ones of its safety page stay when guards is true.
func (x *place) otherMoves(s *core.Site, guards bool) []core.Move {
	return slices.DeleteFunc(slices.Clone(s.Rules.Moves), func(m core.Move) bool { return m.Note == x.mark() || !guards && m.Note == x.guard() })
}

const cutHere = "=====htaccess====="

// appRules reads the .htaccess files a program brought along and writes them down as rules of the site. nginx reads only
// the one in the main folder, so without this a folder that has to stay shut would be open.
func (p *Panel) appRules(ctx context.Context, x *place, log func(string)) error {
	if x.Kind != core.KindPHP {
		return nil
	}
	root := path.Join(x.s.Public, x.Path)
	var out string
	line := "cd '" + root + "' && find . -name .htaccess -type f -size -64k | sort | head -n 300 | while IFS= read -r f; do printf '%s %s\\n' '" + cutHere + "' \"$f\"; cat \"$f\"; echo; done"
	if err := x.c.Call(ctx, "app.ask", map[string]any{"id": x.Site, "script": line}, &out, log); err != nil {
		return err
	}
	mine := readMoves(out, x.Path, x.mark())
	if len(mine) == 0 && len(x.otherMoves(&x.s.Site, true)) == len(x.s.Rules.Moves) {
		return nil
	}
	// Those of the program stand first: a shut folder stays shut, whatever else is written below.
	return p.reshape(ctx, &x.s, func(c *core.Site) { c.Rules.Moves = append(mine, x.otherMoves(c, true)...) }, log)
}

// readMoves translates the .htaccess files of a program that opens at base.
func readMoves(files, base, mark string) (out []core.Move) {
	shut := []string{}
	var rest []core.Move
	for _, part := range strings.Split(files, cutHere+" ")[1:] {
		name, text, _ := strings.Cut(part, "\n")
		folder := path.Join("/", base, path.Dir(name))
		if folder == "/" {
			continue // that one is followed as it is
		}
		if _, err := core.FolderPath("path", folder); err != nil {
			continue
		}
		t := core.ReadHtaccess(text, folder)
		if t.Clean() != nil {
			continue
		}
		for _, g := range t.Gate { // "deny from all", perhaps with a few addresses that may
			if g.Do == "block" && len(g.From) == 0 && g.Method == "" && len(g.Agents) == 0 && !g.Off && strings.HasPrefix(g.Path, base+"/") {
				if len(t.Open) == 0 {
					shut = append(shut, g.Path)
					continue
				}
				// Only what a page needs may be fetched: pictures, styles, scripts.
				in, err := core.PathPattern("begins", g.Path+"/")
				if err != nil {
					continue
				}
				m := core.Move{Match: in, Code: 403, Note: mark}
				for _, f := range t.Open {
					m.If = append(m.If, core.Cond{What: "path", Is: "like", Text: f, Not: true})
				}
				rest = append(rest, m)
			}
		}
		for _, m := range t.Rules.Moves {
			if m.Code == 403 && len(m.If) == 0 && !m.Not && strings.HasPrefix(folder, base+"/") && isWhole(m.Match, folder) {
				shut = append(shut, folder)
				break
			}
			if m.Note = mark; folder == base || m.Code == 403 {
				rest = append(rest, m)
			}
		}
	}
	// A folder below a shut one needs no line of its own.
	slices.Sort(shut)
	for _, f := range shut {
		if !slices.ContainsFunc(out, func(m core.Move) bool { return isBelow(m.Match, f) }) {
			pattern, err := core.PathPattern("begins", f+"/")
			if err == nil {
				out = append(out, core.Move{Match: pattern, Code: 403, Note: mark})
			}
		}
	}
	out = append(out, rest...)
	return out[:min(len(out), 80)]
}

// isWhole tells whether a pattern covers everything in a folder.
func isWhole(match, folder string) bool {
	p, err := core.PathPattern("begins", folder)
	if err != nil {
		return false
	}
	rest, ok := strings.CutPrefix(match, p)
	return ok && slices.Contains([]string{"", "/", "(/|$)", "(?:/|$)", "/.*", "/.*$", "/(.*)$"}, rest)
}

func isBelow(match, folder string) bool {
	p, err := core.PathPattern("begins", folder+"/")
	return err == nil && strings.HasPrefix(p, match)
}

// lookApp asks a program for its version and its size.
func (p *Panel) lookApp(ctx context.Context, x *place, version string) {
	if out, err := x.script(ctx, "version", values{}, false, nil); err == nil && reVersion.MatchString(out) {
		version = out
	} else if err != nil || version == "" {
		slog.Warn("a program does not say its version", "app", x.ID, "said", out, "err", err)
	}
	var out string
	size := int64(0)
	if x.c.Call(ctx, "app.ask", map[string]any{"id": x.Site, "script": "du -sk --exclude=./.home --exclude=./.pictures '" + x.at.Dir + "' | cut -f1"}, &out, nil) == nil {
		size = atoi(strings.TrimSpace(out)) << 10
	}
	if x.db != nil {
		sizes := map[string]int64{}
		_ = x.c.Call(ctx, "db.sizes", struct{}{}, &sizes, nil)
		size += sizes[x.db.Name]
	}
	x.Version, x.Size = version, size
	newest := ""
	if x.Of.perPHP || x.Of.perBase {
		if on, err := p.machineOf(ctx, x.c, &x.s, &x.Of, x.at.DB.Engine); err == nil {
			r, _ := p.release(ctx, &x.Of, "", on)
			newest = r.Version
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE apps SET version = ?, newest = ?, size = ?, looked = ? WHERE id = ?`, version, newest, size, p.now(), x.ID); err != nil {
		slog.Error("a program was not written down", "app", x.ID, "err", err)
	}
}

// Updates

// pause is how long a program gets between two looks.
var pause = 3 * time.Second

// answers tells how the page of a program looks from the server itself. When before is given, it waits until the page is as good as it was then: some
// programs say "not found" while they start.
func (p *Panel) answers(ctx context.Context, x *place, before ...core.Seen) core.Seen {
	var out []core.Seen
	for try := 0; ; try++ {
		err := x.c.Call(ctx, "site.look", []core.Look{{ID: x.Site, Path: x.Path + "/"}}, &out, nil)
		if err != nil || len(out) == 0 {
			return core.Seen{Why: "gone"}
		}
		if fine(out[0]) && (len(before) == 0 || !worse(before[0], out[0])) || try == 30 || !x.Kind.App() && try == 2 {
			return out[0]
		}
		select { // a program of its own may need a moment
		case <-ctx.Done():
			return out[0]
		case <-time.After(pause):
		}
	}
}

func fine(s core.Seen) bool { return s.Why == "" && s.Code < 500 }

// worse tells whether a page that was there does not come any more. "Not found" and "no entry" count too.
func worse(before, after core.Seen) bool {
	return fine(before) && (!fine(after) || before.Code < 400 && after.Code >= 400)
}

// UpdateApp brings a program to a new version. A copy is made first and comes back when the site does not answer afterwards.
func (p *Panel) UpdateApp(ctx context.Context, u *User, id int64, want string) (int64, error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if err := x.whole(); err != nil {
		return 0, err
	}
	if !x.Of.Updates() {
		return 0, x.Of.noUpdate()
	}
	free, err := p.workOn(ctx, x.User, x.Site)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "app.update", x.Domain+x.Path)
	task, err := p.Start(ctx, u, core.Tf("Update %s", "%s güncelleniyor", x.Title+" · "+x.Shown()), appLink(id), func(ctx context.Context, log func(string)) error {
		defer free()
		return p.update(ctx, x, want, "", log)
	})
	if err != nil {
		free()
	}
	return task, err
}

// update gets the newest version, or the one called want. parts says which plugins and themes come along: none, small or all.
func (p *Panel) update(ctx context.Context, x *place, want, parts string, log func(string)) error {
	on, err := p.machineOf(ctx, x.c, &x.s, &x.Of, x.at.DB.Engine)
	if err != nil {
		return err
	}
	r, err := p.release(ctx, &x.Of, want, on)
	if err != nil {
		return err
	}
	if want == "" && parts == "" && x.Version != "" && !newer(r.Version, x.Version) {
		log("✓ " + core.Tf("%s is the newest version.", "%s en yeni sürüm.", x.Version).In(x.t.Locale))
		return nil
	}
	return p.careful(ctx, x, func() error {
		log("› " + x.Title + " " + cmp.Or(x.Version, "?") + " → " + r.Version)
		_, err := x.script(ctx, "update", values{Release: r, Email: x.t.Email, Auto: parts}, true, log)
		if why := x.Of.runsOn(cmp.Or(x.s.PHP.Version, x.s.App.Version)); err != nil && why != nil {
			return why // that is the reason, most likely
		}
		return err
	}, r.Version, log)
}

// careful does something risky to a program: a copy first, a look at the page afterwards, and the copy back when it is broken.
func (p *Panel) careful(ctx context.Context, x *place, work func() error, version string, log func(string)) error {
	before := p.answers(ctx, x)
	log("› " + core.T("Backup", "Yedek").In(x.t.Locale))
	var kept engine.AppCopy
	if err := x.c.Call(ctx, "app.save", map[string]any{"app": x.ID, "at": x.at, "version": x.Version, "why": "update"}, &kept, log); err != nil {
		return err
	}
	if err := p.unsafe(ctx, x, kept.Name); err != nil {
		return err
	}
	err := work()
	if err == nil {
		err = p.wake(ctx, x, log)
	}
	if err == nil {
		err = p.appRules(ctx, x, log)
	}
	if after := p.answers(ctx, x, before); err == nil && worse(before, after) {
		err = core.Conflict(core.Tf("The site does not answer any more (%s).", "Site artık yanıt vermiyor (%s).", cmp.Or(after.Why, strconv.Itoa(after.Code))))
	}
	if err == nil {
		if err := p.unsafe(ctx, x, ""); err != nil {
			return err
		}
		p.lookApp(ctx, x, version)
		log("✓ " + x.Title + " " + x.Version)
		return nil
	}
	if ctx.Err() != nil { // the panel ends or this took too long; mend brings the copy back in its own time
		return err
	}
	log("▲ " + core.AsError(err).Msg.In(x.t.Locale))
	log("› " + core.T("The version from before comes back.", "Önceki sürüm geri geliyor.").In(x.t.Locale))
	if bad := x.c.Call(context.WithoutCancel(ctx), "app.back", map[string]any{"app": x.ID, "at": x.at, "name": kept.Name}, nil, log); bad != nil {
		return errors.Join(bad, err)
	}
	if err := p.unsafe(ctx, x, ""); err != nil {
		return err
	}
	return &core.Error{Status: 409, Code: "undone", Msg: core.T("The update did not work, so everything is as it was before. The log shows why.", "Güncelleme olmadı, bu yüzden her şey eskisi gibi. Nedeni günlükte yazıyor.")}
}

// unsafe writes down which copy has to come back when the panel ends in the middle of the work. "" says that all is well.
func (p *Panel) unsafe(ctx context.Context, x *place, back string) error {
	state := "ready"
	if back != "" {
		state = "back:" + back
	}
	_, err := p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE apps SET state = ? WHERE id = ?`, state, x.ID)
	return err
}

// mend finishes what was cut through when the panel ended: a program that was being changed gets its copy back, and one
// that was being installed goes away again, so that it can be installed anew.
func (p *Panel) mend(ctx context.Context) {
	all, err := p.installed(ctx, "a.state <> 'ready'")
	if err != nil {
		slog.Error("programs were not looked at", "err", err)
		return
	}
	for _, i := range all {
		free, err := p.workOn(ctx, i.User, i.Site)
		if err != nil { // somebody is at work on it, or the account is moving
			continue
		}
		x := &place{}
		if x.Installed, err = p.anyApp(ctx, i.ID); err != nil || x.State == "ready" || p.fill(ctx, x) != nil || x.c.Call(ctx, "app.copies", map[string]any{"app": x.ID, "id": x.Site}, new([]engine.AppCopy), nil) != nil {
			free() // it ended meanwhile, or its server does not answer: another time
			continue
		}
		title := core.Tf("Remove %s", "%s kaldırılıyor", x.Title+" · "+x.Shown())
		name, changed := strings.CutPrefix(x.State, "back:")
		if changed {
			title = core.Tf("Restore %s", "%s geri yükleniyor", x.Title+" · "+x.Shown())
		}
		_, err = p.Start(ctx, &x.t, title, "/apps/mine", func(ctx context.Context, log func(string)) error {
			defer free()
			log(core.T("The panel was restarted in the middle of the work. So that nothing stays half done, it goes back to how it was before.", "Bu iş sürerken panel yeniden başladı. Yarım kalmasın diye her şey önceki hâline dönüyor.").In(x.t.Locale))
			if !changed {
				return p.takeAway(ctx, x, log)
			}
			err := x.c.Call(ctx, "app.back", map[string]any{"app": x.ID, "at": x.at, "name": name}, nil, log)
			if ctx.Err() != nil {
				return err
			}
			if err = errors.Join(err, p.unsafe(ctx, x, "")); err != nil { // trying again and again would not help
				return err
			}
			p.lookApp(ctx, x, x.Version)
			return errors.Join(p.wake(ctx, x, log), p.appRules(ctx, x, log))
		})
		if err != nil {
			free()
		}
	}
}

// wake starts a program of its own again, so that it runs with its new files.
func (p *Panel) wake(ctx context.Context, x *place, log func(string)) error {
	if x.s.App.Stopped && x.Kind.App() {
		return nil
	}
	return x.c.Call(ctx, "site.do", map[string]any{"id": x.Site, "do": "restart"}, nil, log)
}

// AppAuto says which updates come by themselves.
func (p *Panel) AppAuto(ctx context.Context, u *User, id int64, way string) error {
	x, err := p.AppOf(ctx, u, id)
	if err != nil {
		return err
	}
	if !slices.Contains(autoWays, way) {
		return core.Bad("auto", core.T("Choose which updates come by themselves.", "Hangi güncellemelerin kendiliğinden yapılacağını seçin."))
	}
	if !x.Of.Updates() && way != "off" {
		return x.Of.noUpdate()
	}
	p.Audit(ctx, u, "app.auto", x.Domain+x.Path+" "+way)
	_, err = p.DB.ExecContext(ctx, `UPDATE apps SET auto = ?, tried = '' WHERE id = ?`, way, id)
	return err
}

// appNight looks after all programs, an hour after the backups of the night.
func (p *Panel) appNight(ctx context.Context) {
	now := p.Now()
	day := now.Format(time.DateOnly)
	if now.Hour() != 4 || p.Setting(ctx, "apps") == day {
		return
	}
	if err := p.SetSetting(ctx, "apps", day); err != nil {
		return
	}
	p.AppRound(ctx)
}

// AppRound asks the makers for new versions and does the updates that come by themselves.
func (p *Panel) AppRound(ctx context.Context) {
	all, err := p.installed(ctx, "a.state = 'ready' AND u.suspended = 0 AND u.over = 0")
	if err != nil || len(all) == 0 {
		return
	}
	root, err := p.Root(ctx)
	if err != nil {
		return
	}
	_, _ = p.Start(ctx, root, core.T("New versions of the programs", "Programların yeni sürümleri"), "/apps/mine", func(ctx context.Context, log func(string)) error {
		for _, i := range all {
			if i.Of.Name == "" {
				continue
			}
			if err := p.oneNight(ctx, i, log); err != nil {
				log("▲ " + i.Shown() + ": " + core.AsError(err).Msg.In(root.Locale))
			}
		}
		return nil
	})
}

func (p *Panel) oneNight(ctx context.Context, i Installed, log func(string)) error {
	free, err := p.workOn(ctx, i.User, i.Site)
	if err != nil {
		return err
	}
	defer free()
	x := &place{Installed: i}
	if err := p.fill(ctx, x); err != nil {
		return err
	}
	p.lookApp(ctx, x, x.Version)
	if !x.Of.Updates() {
		return nil
	}
	on, err := p.machineOf(ctx, x.c, &x.s, &x.Of, x.at.DB.Engine)
	if err != nil {
		return err
	}
	r, err := p.release(ctx, &x.Of, "", on)
	if err != nil {
		return err
	}
	if x.Auto == "off" || x.whole() != nil {
		return nil
	}
	due := newer(r.Version, x.Version) && (x.Auto == "all" || small(x.Version, r.Version))
	want, news, parts := x.Version, []string{}, ""
	if due {
		want, news = r.Version, []string{r.Version}
	}
	if x.Of.WordPress() {
		if waiting := p.waitingParts(ctx, x); len(waiting) > 0 {
			news, parts = append(news, waiting...), x.Auto
		}
	}
	what := strings.Join(news, " ")
	if what == "" || what == x.Tried {
		return nil
	}
	log("› " + x.Shown())
	if err := p.update(ctx, x, want, parts, log); err != nil {
		_, _ = p.DB.ExecContext(ctx, `UPDATE apps SET tried = ? WHERE id = ?`, what, x.ID) // not every night again
		p.tellUpdate(ctx, x, what)
		return err
	}
	return nil
}

func (p *Panel) tellUpdate(ctx context.Context, x *place, what string) {
	r := report{topic: "app", state: "warn", letter: true, sites: []string{x.Domain}}
	r.Letter = Letter{Mark: "app:" + itoa(x.ID) + ":" + what, Path: appLink(x.ID), Button: core.T("Look at the program", "Programa bak"),
		Subject: core.Tf("%s on %s could not be updated", "%s güncellenemedi: %s", x.Title, x.Shown()),
		Lines:   []core.Text{core.Tf("The new version (%s) did not work there, so the one from before is back and the site runs as it did. You can try it by hand.", "Yeni sürüm (%s) orada çalışmadı; önceki sürüm geri konuldu ve site eskisi gibi çalışıyor. Elle de deneyebilirsiniz.", what)}}
	p.about(ctx, x.User, r)
}

// Signing in

// AppPassword sets a new password for the administrator of a program.
func (p *Panel) AppPassword(ctx context.Context, u *User, id int64, password string) (name, pw string, err error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return "", "", err
	}
	if !x.Of.Reset {
		return "", "", core.Conflict(core.Tf("%s can only change its passwords itself.", "%s parolalarını yalnızca kendisi değiştirebilir.", x.Title))
	}
	if password == "" {
		password = core.Password()
	} else if err := p.checkPassword(password, x.t.Email, x.Admin); err != nil {
		return "", "", err
	}
	free, err := p.workOn(ctx, x.User, x.Site)
	if err != nil {
		return "", "", err
	}
	defer free()
	p.Audit(ctx, u, "app.password", x.Domain+x.Path)
	mail := x.t.Email
	if x.Of.Mail {
		mail = x.Admin
	}
	out, err := x.script(ctx, "password", values{Pass: password, Email: mail}, false, nil)
	if err != nil {
		return "", "", err
	}
	if _, q, ok := strings.Cut(out, "=====sql====="); ok {
		err = p.changeOne(ctx, x, q)
	}
	if x.Kind.App() { // it stood still, and some read their users only when they start
		err = errors.Join(err, p.wake(ctx, x, nil))
	}
	return x.Admin, password, err
}

// changeOne runs SQL that ends with an UPDATE, in the database of a program and with rights for nothing else. The UPDATE has to find something.
func (p *Panel) changeOne(ctx context.Context, x *place, q string) error {
	if x.db == nil {
		return core.ErrNotFound
	}
	if q = strings.TrimSpace(q); x.db.Engine == "postgresql" {
		q = strings.TrimSuffix(q, ";") + " RETURNING 1;"
	} else {
		q += "\nSELECT ROW_COUNT();"
	}
	var out []engine.Result
	if err := x.c.Call(ctx, "db.query", map[string]any{"engine": x.db.Engine, "account": x.s.Account, "name": x.db.Name, "sql": q}, &out, nil); err != nil {
		return err
	}
	if n := len(out); n == 0 || len(out[n-1].Rows) == 0 || out[n-1].Rows[0][0] == nil || *out[n-1].Rows[0][0] == "0" {
		return core.Conflict(core.Tf("%s does not know the administrator %s any more. Change the password in the program itself.", "%s, %s adlı yöneticiyi artık tanımıyor. Parolayı programın kendisinden değiştirin.", x.Title, x.Admin))
	}
	return nil
}

// AppLogin makes an address that signs in once.
func (p *Panel) AppLogin(ctx context.Context, u *User, id int64) (string, error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return "", err
	}
	if !x.Of.Enter {
		return "", core.Conflict(core.Tf("%s does not let the panel sign in for you.", "%s panelin sizin yerinize giriş yapmasına izin vermiyor.", x.Title))
	}
	p.Audit(ctx, u, "app.login", x.Domain+x.Path)
	out, err := x.script(ctx, "login", values{}, false, nil)
	if err != nil {
		return "", err
	}
	out = out[strings.LastIndex(out, "\n")+1:]
	if !strings.HasPrefix(out, "https://"+x.Domain+"/") || strings.ContainsAny(out, " \"'<>\\") { // the site itself said it, so it can be anything
		return "", &core.Error{Status: 502, Code: "login", Msg: core.T("The program did not make a way in.", "Program bir giriş bağlantısı vermedi.")}
	}
	return out, nil
}

// Copies

// AppCopies are the kept states of a program.
func (p *Panel) AppCopies(ctx context.Context, u *User, id int64) (out []engine.AppCopy, err error) {
	i, err := p.AppOf(ctx, u, id)
	if err != nil {
		return nil, err
	}
	c, err := p.Engine(ctx, i.server)
	if err != nil {
		return nil, err
	}
	return out, c.Call(ctx, "app.copies", map[string]any{"app": id, "id": i.Site}, &out, nil)
}

func (p *Panel) SaveApp(ctx context.Context, u *User, id int64) (int64, error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if err := x.whole(); err != nil {
		return 0, err
	}
	if x.t.Limits.Backups == 0 {
		return 0, core.Conflict(core.T("The package of this account has no backups.", "Bu hesabın paketinde yedek yok."))
	}
	return p.appTask(ctx, u, x, "app.save", core.Tf("Backup of %s", "%s yedekleniyor", x.Title+" · "+x.Shown()), func(ctx context.Context, log func(string)) error {
		return x.c.Call(ctx, "app.save", map[string]any{"app": x.ID, "at": x.at, "version": x.Version}, nil, log)
	})
}

// appTask runs work on one program and keeps everything else out meanwhile.
func (p *Panel) appTask(ctx context.Context, u *User, x *place, what string, title core.Text, work func(ctx context.Context, log func(string)) error, also ...int64) (int64, error) {
	free, err := p.workOn(ctx, x.User, append(also, x.Site)...)
	if err != nil {
		return 0, err
	}
	return p.heldTask(ctx, u, x, what, title, free, work)
}

func (p *Panel) heldTask(ctx context.Context, u *User, x *place, what string, title core.Text, free func(), work func(ctx context.Context, log func(string)) error) (int64, error) {
	p.Audit(ctx, u, what, x.Domain+x.Path)
	task, err := p.Start(ctx, u, title, appLink(x.ID), func(ctx context.Context, log func(string)) error {
		defer free()
		return work(ctx, log)
	})
	if err != nil {
		free()
	}
	return task, err
}

func (p *Panel) BackApp(ctx context.Context, u *User, id int64, name string) (int64, error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return 0, err
	}
	all, err := p.AppCopies(ctx, u, id)
	if err != nil {
		return 0, err
	}
	n := slices.IndexFunc(all, func(c engine.AppCopy) bool { return c.Name == name })
	if n < 0 {
		return 0, core.ErrNotFound
	}
	if (all[n].DB == "") != (x.db == nil) {
		return 0, core.Conflict(core.T("This backup and the program do not have the same kind of database.", "Bu yedek ile programın veritabanı türü aynı değil."))
	}
	return p.appTask(ctx, u, x, "app.back", core.Tf("Restore %s", "%s geri yükleniyor", x.Title+" · "+x.Shown()), func(ctx context.Context, log func(string)) error {
		if err := p.unsafe(ctx, x, name); err != nil {
			return err
		}
		err := x.c.Call(ctx, "app.back", map[string]any{"app": x.ID, "at": x.at, "name": name}, nil, log)
		if ctx.Err() == nil {
			err = errors.Join(err, p.unsafe(ctx, x, ""))
		}
		if err != nil {
			return err
		}
		if err := p.appRules(ctx, x, log); err != nil {
			return err
		}
		p.lookApp(ctx, x, all[n].Version)
		return nil
	})
}

func (p *Panel) ForgetCopy(ctx context.Context, u *User, id int64, name string) error {
	i, err := p.AppOf(ctx, u, id)
	if err != nil {
		return err
	}
	if name == "" {
		return core.ErrNotFound
	}
	free, err := p.workOn(ctx, i.User, i.Site) // it may be the one that has to come back
	if err != nil {
		return err
	}
	defer free()
	c, err := p.Engine(ctx, i.server)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "app.forget", i.Domain+i.Path+" "+name)
	return c.Call(ctx, "app.forget", map[string]any{"app": id, "id": i.Site, "name": name}, nil, nil)
}

// CopyTo says where a copy of a program goes.
type CopyTo struct {
	Site   int64  `json:"site"`   // an existing site, or
	Domain string `json:"domain"` // a new one
	Path   string `json:"path"`
	Trial  bool   `json:"trial"` // to try things out: search engines stay away, and it can take the place of the live one later
}

// CopyApp puts a second one of a program somewhere else.
func (p *Panel) CopyApp(ctx context.Context, u *User, id int64, in CopyTo) (site, task int64, err error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return 0, 0, err
	}
	if !x.Of.Copies {
		return 0, 0, core.Conflict(core.Tf("%s does not move to another address without losing something.", "%s bir şey kaybetmeden başka bir adrese taşınamaz.", x.Title))
	}
	if err := x.whole(); err != nil {
		return 0, 0, err
	}
	if in.Trial && x.Live != 0 {
		return 0, 0, core.Conflict(core.T("This is a test copy already.", "Bu zaten bir deneme kopyası."))
	}
	if in.Path = strings.TrimSpace(in.Path); in.Path == "/" {
		in.Path = ""
	}
	if in.Path != "" {
		if in.Path, err = core.FolderPath("path", in.Path); err != nil {
			return 0, 0, err
		}
		if !x.Of.Folder || strings.Contains(in.Path, "/.") {
			return 0, 0, core.Bad("path", core.Tf("%s needs a site of its own; it does not work in a folder.", "%s kendi sitesini ister; bir klasörde çalışmaz.", x.Title))
		}
	}
	if x.db != nil {
		if err := p.room(ctx, &x.t, "databases"); err != nil {
			return 0, 0, err
		}
	}
	held := []int64{x.Site}
	if in.Site != 0 {
		held = append(held, in.Site)
	}
	free, err := p.workOn(ctx, x.User, held...) // before a new site is made, or it would stay behind
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			free()
		}
	}()
	var to Site
	var make func(ctx context.Context, log func(string)) error
	if in.Site != 0 {
		if to, err = p.Site(ctx, u, in.Site); err != nil {
			return 0, 0, err
		}
		if to.User != x.s.User || to.Kind != x.s.Kind {
			return 0, 0, core.Bad("site", core.T("Choose a site of the same customer that runs on the same thing.", "Aynı müşterinin, aynı türde çalışan bir sitesini seçin."))
		}
		if err := x.Of.runsOn(cmp.Or(to.PHP.Version, to.App.Version)); err != nil {
			return 0, 0, err
		}
		var n int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE site = ? AND path = ?`, to.ID, in.Path).Scan(&n); err != nil {
			return 0, 0, err
		}
		if n > 0 {
			return 0, 0, core.Bad("path", core.T("There is a program in this place already.", "Bu yerde zaten bir program var."))
		}
	} else {
		if in.Domain = strings.TrimSpace(in.Domain); in.Domain == "" && in.Trial {
			in.Domain = "test." + strings.TrimPrefix(x.Domain, "www.")
		}
		if in.Domain == "" {
			return 0, 0, core.Bad("domain", core.T("Write the domain of the copy.", "Kopyanın alan adını yazın."))
		}
		m, work, err := p.newSite(ctx, u, NewSite{User: x.s.User, Domain: in.Domain, Kind: x.s.Kind, Version: cmp.Or(x.s.PHP.Version, x.s.App.Version), Web: x.s.Web})
		if err != nil {
			return 0, 0, err
		}
		make = work
		if to, err = p.Site(ctx, u, m.ID); err != nil {
			return 0, 0, err
		}
		also, err := p.hold(m.ID)
		if err != nil {
			return 0, 0, err
		}
		first := free
		free = func() { first(); also() }
	}
	title := core.Tf("Copy %s to %s", "%s kopyalanıyor: %s", x.Shown(), to.Title()+in.Path)
	task, err = p.heldTask(ctx, u, x, "app.copy", title, free, func(ctx context.Context, log func(string)) error {
		if make != nil {
			if err := make(ctx, log); err != nil {
				return err
			}
			if to, err = scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, to.ID).Scan); err != nil {
				return err
			}
		}
		return p.copyInto(ctx, x, &to, in, log)
	})
	if err != nil {
		free = func() {} // heldTask did it
	}
	return to.ID, task, err
}

func (p *Panel) copyInto(ctx context.Context, x *place, to *Site, in CopyTo, log func(string)) (err error) {
	if err := p.vacant(ctx, to, &x.Of, in.Path, log); err != nil {
		return err
	}
	public := to.Public
	if in.Path == "" && x.Path == "" && public != x.s.Public {
		public = x.s.Public
		all, err := p.installed(ctx, "a.site = ?", to.ID)
		if err != nil {
			return err
		}
		if len(all) > 0 {
			return core.Conflict(core.Tf("The files everybody may see would move to another folder, and the program in %s would be gone. Choose another site.", "Herkesin gördüğü dosyalar başka bir klasöre taşınır, %s içindeki program da görünmez olurdu. Başka bir site seçin.", all[0].Path))
		}
	}
	if err := p.reshape(ctx, to, func(c *core.Site) {
		c.Public = public
		if c.Kind == core.KindPHP {
			c.PHP.Memory, c.PHP.Upload, c.PHP.Time, c.PHP.Vars = max(c.PHP.Memory, x.s.PHP.Memory), max(c.PHP.Upload, x.s.PHP.Upload), max(c.PHP.Time, x.s.PHP.Time), max(c.PHP.Vars, x.s.PHP.Vars)
			c.PHP.Exec, c.PHP.IonCube = c.PHP.Exec || x.s.PHP.Exec, c.PHP.IonCube || x.s.PHP.IonCube
			x.Of.runs(c)
		}
		c.NoRobots = c.NoRobots || in.Trial
	}, log); err != nil {
		return err
	}
	var live any
	if in.Trial {
		live = x.ID
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO apps (site, path, app, admin, live, version, created) VALUES (?,?,?,?,?,?,?)`, to.ID, in.Path, x.App, x.Admin, live, x.Version, p.now())
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	y := &place{}
	defer func() {
		if err != nil {
			p.undo(context.WithoutCancel(ctx), id, y, log)
		}
	}()
	pass := ""
	if x.db != nil {
		if pass, err = p.appDB(ctx, &x.t, x.c, to.ID, id, x.db.Engine, log); err != nil {
			return err
		}
	}
	if y.Installed, err = p.anyApp(ctx, id); err != nil {
		return err
	}
	if err = p.fill(ctx, y); err != nil {
		return err
	}
	from, target := x.at, y.at
	if x.Path == "" && y.Path != "" { // from a whole site into a folder
		from.Dir = x.s.Public
	} else if x.Path != "" && y.Path == "" {
		target.Dir = y.s.Public
	}
	if err = x.c.Call(ctx, "app.copy", map[string]any{"from": from, "to": target, "files": true, "db": x.db != nil}, nil, log); err != nil {
		return err
	}
	trial := ""
	if in.Trial {
		trial = "1"
	}
	log("› " + x.Address() + " → " + y.Address())
	if _, err = y.script(ctx, "moved", values{DBPass: pass, OldURL: x.Address(), Trial: trial}, true, log); err != nil {
		return err
	}
	if x.Of.start != "" {
		if err = p.reshape(ctx, &y.s, func(c *core.Site) {
			c.App.Env = maps.Clone(x.s.App.Env)
			x.Of.run(c, y.Address())
		}, log); err != nil {
			return err
		}
		if err = p.wake(ctx, y, log); err != nil {
			return err
		}
	}
	if err = p.appRules(ctx, y, log); err != nil {
		return err
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE apps SET state = 'ready' WHERE id = ?`, id); err != nil {
		return err
	}
	p.lookApp(ctx, y, x.Version)
	log("✓ " + y.Address())
	return nil
}

// AppLive puts a test copy in the place of the live one. The live one is kept as a copy first.
func (p *Panel) AppLive(ctx context.Context, u *User, id int64, db bool) (int64, error) {
	x, err := p.placeOf(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if x.Live == 0 {
		return 0, core.Conflict(core.T("This is not a test copy.", "Bu bir deneme kopyası değil."))
	}
	y, err := p.placeOf(ctx, u, x.Live)
	if err != nil {
		return 0, err
	}
	if err := errors.Join(x.whole(), y.whole()); err != nil {
		return 0, err
	}
	title := core.Tf("%s takes the place of %s", "%s, %s yerine geçiyor", x.Shown(), y.Shown())
	return p.appTask(ctx, u, x, "app.live", title, func(ctx context.Context, log func(string)) error {
		public, err := y.script(ctx, "state", values{}, false, nil) // what the live one has to stay like
		if err != nil {
			return err
		}
		return p.careful(ctx, y, func() error {
			pass := ""
			if y.db != nil {
				w := y.db.wire(y.s.Account)
				pass = core.Password()
				w.Password = pass
				if err := x.c.Call(ctx, "db.password", w, nil, nil); err != nil {
					return err
				}
			}
			from, target := x.at, y.at
			if x.Path == "" && y.Path != "" {
				from.Dir = x.s.Public
			} else if x.Path != "" && y.Path == "" {
				target.Dir = y.s.Public
			}
			if err := x.c.Call(ctx, "app.copy", map[string]any{"from": from, "to": target, "files": true, "db": db && y.db != nil}, nil, log); err != nil {
				return err
			}
			_, err := y.script(ctx, "moved", values{DBPass: pass, OldURL: x.Address(), Live: public}, true, log)
			return err
		}, x.Version, log)
	}, y.Site)
}

// RemoveApp takes a program away with its files, its database and its copies.
func (p *Panel) RemoveApp(ctx context.Context, u *User, id int64, confirm string) (int64, error) {
	i, err := p.AppOf(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if c := strings.TrimSpace(confirm); !strings.EqualFold(c, i.Shown()) && c != i.Domain+i.Path {
		return 0, core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", i.Shown()))
	}
	x := &place{Installed: i}
	if err := p.fill(ctx, x); err != nil {
		return 0, err
	}
	free, err := p.workOn(ctx, x.User, x.Site)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "app.remove", x.Domain+x.Path+" "+x.App)
	task, err := p.Start(ctx, u, core.Tf("Remove %s", "%s kaldırılıyor", x.Title+" · "+x.Shown()), "/apps/mine", func(ctx context.Context, log func(string)) error {
		defer free()
		return p.takeAway(ctx, x, log)
	})
	if err != nil {
		free()
	}
	return task, err
}

// OldApp is a WordPress that was there already.
type OldApp struct {
	Address string    `json:"address"`
	Version string    `json:"version"`
	App     int64     `json:"app,omitempty"` // it is in the list now
	Why     core.Text `json:"why,omitzero"`  // or not
}

const findWordPress = `cd "$PUBLIC" 2>/dev/null || exit 0
find . -maxdepth 5 -path '*/wp-includes/version.php' -type f 2>/dev/null | sort | head -n 50 | while IFS= read -r f; do
	d=${f%/wp-includes/version.php}
	[ -f "$d/wp-config.php" ] || continue
	v=$(sed -n "s/^\$wp_version = '\([^']*\)'.*/\1/p" "$d/wp-includes/version.php")
	db=$(wp --path="$d" config get DB_NAME --skip-plugins --skip-themes 2>/dev/null </dev/null) || db=
	who=$(wp --path="$d" user list --role=administrator --field=user_login --orderby=ID --skip-plugins --skip-themes 2>/dev/null </dev/null | head -n 1) || who=
	printf '%s\t%s\t%s\t%s\n' "$d" "$v" "$db" "$who"
done`

// FindApps looks for WordPress in the sites of u and takes over what it finds. site limits it to one of them.
func (p *Panel) FindApps(ctx context.Context, u *User, site int64) ([]OldApp, error) {
	sites, err := p.Sites(ctx, u, 0)
	if err != nil {
		return nil, err
	}
	out := []OldApp{}
	for _, s := range sites {
		if s.Kind != core.KindPHP || site != 0 && s.ID != site || s.Suspended {
			continue
		}
		c, err := p.Engine(ctx, s.Server)
		if err != nil {
			return nil, err
		}
		var said string
		if err := c.Call(ctx, "app.ask", map[string]any{"id": s.ID, "script": "PUBLIC='" + s.Public + "'\n" + findWordPress}, &said, nil); err != nil {
			slog.Warn("a site was not searched for programs", "site", s.Domain, "err", err)
			continue
		}
		lines := strings.Split(strings.TrimRight(said, "\n"), "\n")
		slices.SortStableFunc(lines, func(a, b string) int { // the one of the whole site before an old copy in a folder of it
			return strings.Count(strings.Split(a, "\t")[0], "/") - strings.Count(strings.Split(b, "\t")[0], "/")
		})
		for _, l := range lines {
			f := strings.Split(l, "\t")
			if len(f) != 4 || !reVersion.MatchString(f[1]) {
				continue
			}
			at := strings.TrimPrefix(f[0], ".")
			x := OldApp{Address: core.ShowDomain(s.Domain) + at, Version: f[1]}
			if at != "" {
				if clean, err := core.FolderPath("path", at); err != nil || clean != at {
					continue
				}
			}
			if x.App, x.Why, err = p.takeApp(ctx, &s, at, f[1], f[2], f[3]); err != nil {
				return nil, err
			}
			if x.App != 0 || x.Why != (core.Text{}) {
				out = append(out, x)
			}
		}
	}
	if len(out) > 0 {
		p.Audit(ctx, u, "app.find", fmt.Sprint(len(out)))
	}
	return out, nil
}

func (p *Panel) takeApp(ctx context.Context, s *Site, at, version, db, admin string) (id int64, why core.Text, err error) {
	var n int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE site = ? AND path = ?`, s.ID, at).Scan(&n); err != nil || n > 0 {
		return 0, why, err
	}
	var known sql.NullInt64
	if err := p.DB.QueryRowContext(ctx, `SELECT id FROM databases WHERE user = ? AND engine = 'mariadb' AND name = ?`, s.User, db).Scan(&known); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, why, err
	}
	if !known.Valid {
		return 0, core.T("Its settings do not name a database of this account.", "Ayarlarında bu hesaba ait bir veritabanı yazmıyor."), nil
	}
	// Two in one database: an update of the one that goes wrong would take the other one back too.
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE db = ?`, known.Int64).Scan(&n); err != nil {
		return 0, why, err
	}
	if n > 0 {
		return 0, core.Tf("It shares the database %s with a program that is in the list already.", "%s veritabanını listede olan başka bir programla paylaşıyor.", db), nil
	}
	if core.LoginName("admin", admin) != nil {
		admin = ""
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO apps (site, path, app, db, version, admin, state, created) VALUES (?,?,'wordpress',?,?,?,'ready',?)`, s.ID, at, known, version, admin, p.now())
	if err != nil {
		return 0, why, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, why, err
	}
	i, err := p.anyApp(ctx, id)
	if err != nil {
		return 0, why, err
	}
	x := &place{Installed: i}
	if err := p.fill(ctx, x); err != nil {
		return 0, why, err
	}
	p.lookApp(ctx, x, version)
	return id, why, nil
}
