package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Site is a site with what only the panel knows about it.
type Site struct {
	core.Site
	User      int64      `json:"user"`
	Owner     string     `json:"owner"`
	Server    int64      `json:"server"`
	Commit    string     `json:"commit,omitempty"`
	Backup    bool       `json:"backup"` // every night
	CertError *core.Text `json:"cert_error,omitempty"`
	CertUntil int64      `json:"cert_until,omitempty"`
	Cloud     Edge       `json:"cloud"` // what Cloudflare does for it
	Created   int64      `json:"created"`
	Watch     *Watch     `json:"watch,omitempty"` // only in lists
	hook      string
}

func (s Site) Title() string { return core.ShowDomain(s.Domain) }

func scanSite(scan func(...any) error) (s Site, err error) {
	var spec, domain string
	var bad, cloud string
	if err = scan(&s.ID, &s.User, &s.Owner, &s.Server, &domain, &spec, &s.Commit, &s.Backup, &bad, &s.CertUntil, &s.Created, &s.hook, &cloud); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return s, err
	}
	s.CertError = decodeText(bad)
	_ = json.Unmarshal([]byte(cloud), &s.Cloud)
	return s, json.Unmarshal([]byte(spec), &s.Site)
}

const siteCols = `s.id, s.user, u.email, s.server, s.domain, s.spec, s.version, s.backup, s.cert_error, s.cert_until, s.created, s.hook, s.cloud FROM sites s JOIN users u ON u.id = s.user`

// Sites lists what u may see. user limits it to one person.
func (p *Panel) Sites(ctx context.Context, u *User, user int64) ([]Site, error) {
	where, args := p.below(u, "s.user")
	if user != 0 {
		where, args = where+" AND s.user = ?", append(args, user)
	}
	return store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE `+where+u.only("s.id")+` ORDER BY s.domain`, args...)
}

func (p *Panel) Site(ctx context.Context, u *User, id int64) (Site, error) {
	s, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, id).Scan)
	if err == nil && s.User != u.ID {
		_, err = p.Person(ctx, u, s.User)
	}
	if err == nil && !u.sees(s.ID) {
		err = core.ErrNotFound
	}
	if err != nil {
		return Site{}, err
	}
	return s, nil
}

func siteLink(id int64) string   { return "/sites/" + strconv.FormatInt(id, 10) }
func personLink(id int64) string { return "/customers/" + strconv.FormatInt(id, 10) }

// NewSite is what the form for a new site sends.
type NewSite struct {
	User    int64     `json:"user" form:"user"`
	Domain  string    `json:"domain" form:"domain"`
	WWW     bool      `json:"www" form:"www"`
	Kind    core.Kind `json:"kind" form:"kind"`
	Version string    `json:"version" form:"version"`
	Web     string    `json:"web" form:"web"`
	Start   string    `json:"start" form:"start"`
	Proxy   string    `json:"proxy" form:"proxy"`
	GitURL  string    `json:"git_url" form:"git_url"`
	Branch  string    `json:"git_branch" form:"git_branch"`
	App     string    `json:"app" form:"app"` // a program to install, see Apps
	Title   string    `json:"title" form:"title"`
	Admin   string    `json:"admin" form:"admin"`
	Pass    string    `json:"password" form:"password"`
	Email   string    `json:"email" form:"email"`
	IonCube bool      `json:"ioncube" form:"ioncube"`

	old  *core.OldSite // the site of another server it takes over
	copy bool          // with its files, which lie on this server
}

// Made is the answer to a new site.
type Made struct {
	ID       int64  `json:"id"`
	Task     int64  `json:"task"`
	Admin    string `json:"admin,omitempty"`
	Password string `json:"password,omitempty"`
	name     string
}

// usual is the version a site gets when nobody chose one: the newest that is installed and still looked after.
func (p *Panel) usual(ctx context.Context, server int64, kind core.Kind) string {
	best := map[core.Kind]string{core.KindPHP: "8.4", core.KindNode: "24", core.KindPython: "3.13"}[kind]
	var list []engine.Software
	if c, err := p.Engine(ctx, server); best == "" || err != nil || c.Call(ctx, "software.list", struct{}{}, &list, nil) != nil {
		return best
	}
	for _, x := range list { // the newest comes first
		if v, ok := strings.CutPrefix(x.Name, string(kind)+"-"); ok && x.Installed && !x.Old {
			return v
		}
	}
	return best
}

func (p *Panel) AddSite(ctx context.Context, u *User, in NewSite) (Made, error) {
	m, work, err := p.newSite(ctx, u, in)
	if err != nil {
		return m, err
	}
	m.Task, err = p.Start(ctx, u, core.Tf("Create %s", "%s oluşturuluyor", m.name), siteLink(m.ID), work)
	return m, err
}

// newSite writes a new site down. The work that makes it true comes back, for whoever runs it.
func (p *Panel) newSite(ctx context.Context, u *User, in NewSite) (m Made, work func(ctx context.Context, log func(string)) error, err error) {
	if u.only("") != "" || in.GitURL != "" && !u.May(PartGit) {
		return m, nil, ErrPart
	}
	t, err := p.Person(ctx, u, in.User)
	if err != nil {
		return m, nil, err
	}
	if t.Suspended {
		return m, nil, errPaused
	}
	if t.Over {
		return m, nil, core.Conflict(core.T("The traffic of this month is used up, so new websites wait too. A larger package opens them at once.", "Bu ayın trafiği bitti, yeni siteler de bekliyor. Daha büyük bir paket hemen açar."))
	}
	if err := p.room(ctx, &t, "domains"); err != nil {
		return m, nil, err
	}
	s := core.Site{ID: 1, Account: t.Account, Domain: in.Domain, Kind: in.Kind, Web: in.Web, Cert: "acme", ForceHTTPS: true, Proxy: in.Proxy, Git: core.Git{URL: in.GitURL, Branch: in.Branch}}
	if in.App != "" {
		a, ok := AppByName(in.App)
		if !ok {
			return m, nil, core.ErrNotFound
		}
		s.Kind, s.Public = a.Kind, a.Public
		if a.DB != "" {
			if err := p.room(ctx, &t, "databases"); err != nil {
				return m, nil, err
			}
		}
	}
	if in.Version == "" {
		in.Version = p.usual(ctx, t.Server, s.Kind)
	}
	switch {
	case s.Kind == core.KindPHP:
		s.PHP = core.PHP{Version: in.Version, IonCube: in.IonCube}
	case s.Kind.App():
		s.App = core.App{Version: in.Version, Start: in.Start}
		if !t.Limits.Apps {
			return m, nil, core.Conflict(core.T("The package of this account has no Node.js, Python or other programs.", "Bu hesabın paketinde Node.js, Python ve diğer programlar yok."))
		}
	}
	// People who come from other panels expect that a .htaccess file works.
	s.Rules.Follow = s.Kind == core.KindPHP || s.Kind == core.KindStatic
	if in.old != nil {
		o := in.old.Site
		o.ID, o.Account, o.Web, o.Cert, o.App, o.PHP.Version = s.ID, s.Account, s.Web, s.Cert, s.App, s.PHP.Version
		s = o
	}
	if strings.TrimSpace(in.Domain) == "" {
		// Somebody who has no domain yet gets a name that leads nowhere. A test address shows the site to others.
		in.Domain, in.WWW = strings.ReplaceAll(t.Account, "_", "-")+"-"+strings.ToLower(rand.Text()[:4])+core.NoName, false
	}
	if s.Domain, err = core.Domain("domain", in.Domain); err != nil {
		return m, nil, err
	}
	if s.Nameless() {
		s.Cert, s.ForceHTTPS = "self", s.ForceHTTPS && in.old != nil // an old site keeps its way
	}
	if in.WWW && !strings.HasPrefix(s.Domain, "www.") {
		s.Aliases = []string{"www." + s.Domain}
	}
	if err := s.Clean(); err != nil {
		return m, nil, err
	}
	if err := p.rules(ctx, u, &core.Site{}, &s); err != nil {
		return m, nil, err
	}
	if in.App != "" {
		if in.Email == "" {
			in.Email = t.Email
		}
		if in.Admin == "" {
			in.Admin = t.Account
		}
		if err := core.LoginName("admin", in.Admin); err != nil {
			return m, nil, err
		}
		if in.Pass == "" {
			in.Pass = core.Password()
		} else if err := p.checkPassword(in.Pass, in.Email, in.Admin); err != nil {
			return m, nil, err
		}
		if in.Title == "" {
			in.Title = core.ShowDomain(s.Domain)
		}
		m.Admin, m.Password = in.Admin, in.Pass
	}
	// A server can hold sites of a panel that was here before. Their numbers stay theirs.
	var last int64
	c, err := p.Engine(ctx, t.Server)
	if err == nil {
		err = c.Call(ctx, "site.last", struct{}{}, &last, nil)
	}
	if err != nil {
		return m, nil, err
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if err := p.claim(ctx, tx, &t, 0, s.Names()); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO sites (id, user, server, domain, spec, hook, backup, created)
			VALUES (CASE WHEN ? > coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'sites'), 0) THEN ? + 1 END,?,?,?,'',?,?,?)`, last, last, t.ID, t.Server, s.Domain, core.Secret(20), t.Limits.Backups != 0, p.now())
		if err != nil {
			return err
		}
		if s.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return keepSpec(ctx, tx, &s)
	})
	if err != nil {
		return m, nil, err
	}
	m.ID, m.name = s.ID, core.ShowDomain(s.Domain)
	p.Audit(ctx, u, "site.add", s.Domain)
	return m, func(ctx context.Context, log func(string)) error {
		if err := p.bringUp(ctx, &t, &s, log); err != nil {
			_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `DELETE FROM sites WHERE id = ?`, s.ID)
			return err
		}
		site, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, s.ID).Scan)
		if err != nil {
			return err
		}
		if in.old != nil && in.copy {
			if err := p.copyOld(ctx, u, &t, &site, in.old, log); err != nil {
				return err
			}
		}
		p.cloudNames(ctx, &site, nil, log)
		log("› SSL")
		if err := p.certify(ctx, &site, log); err != nil {
			log(core.AsError(err).Msg.In(u.Locale))
		}
		if in.App != "" {
			return p.installApp(ctx, u, &t, &site, in, log)
		}
		if in.GitURL != "" {
			_, err := p.deploy(ctx, &site, log)
			return err
		}
		return nil
	}, nil
}

func (p *Panel) bringUp(ctx context.Context, t *User, s *core.Site, log func(string)) error {
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return err
	}
	if !i.Ready {
		log("› " + i.OS)
		if err := c.Call(ctx, "sys.setup", struct{}{}, nil, log); err != nil {
			return err
		}
	}
	if !t.ready {
		password := core.Password() // nobody knows it: people set their own under Access
		if err := p.applyAccount(ctx, t.ID, password); err != nil {
			return err
		}
	}
	return c.Call(ctx, "site.apply", s, nil, log)
}

func keepSpec(ctx context.Context, tx *sql.Tx, s *core.Site) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sites SET spec = ?, domain = ? WHERE id = ?`, string(raw), s.Domain, s.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM names WHERE site = ?`, s.ID); err != nil {
		return err
	}
	for _, n := range s.Names() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO names (name, site) VALUES (?, ?)`, n, s.ID); err != nil {
			return err
		}
	}
	return nil
}

// claim makes sure that names are free, and that nobody takes a name below the domain of somebody else.
func (p *Panel) claim(ctx context.Context, q querier, t *User, site int64, names []string) error {
	for _, n := range names {
		if err := p.keepAddresses(ctx, q, t, n); err != nil {
			return err
		}
		for at := strings.TrimPrefix(n, "*."); strings.Contains(at, "."); _, at, _ = strings.Cut(at, ".") {
			for _, look := range []string{at, "*." + at} {
				var other, owner int64
				err := q.QueryRowContext(ctx, `SELECT s.id, s.user FROM names n JOIN sites s ON s.id = n.site WHERE n.name = ?`, look).Scan(&other, &owner)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				if look == n && other != site || owner != t.ID {
					return core.Bad("domain", core.Tf("%s already belongs to a site on this panel.", "%s bu paneldeki bir siteye ait.", core.ShowDomain(look)))
				}
			}
			var owner int64
			err := q.QueryRowContext(ctx, `SELECT user FROM mail_domains WHERE name = ?1 UNION SELECT user FROM zones WHERE name = ?1`, at).Scan(&owner)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && owner != t.ID {
				return core.Bad("domain", core.Tf("%s already belongs to somebody on this panel.", "%s bu panelde başka birine ait.", core.ShowDomain(at)))
			}
		}
	}
	return nil
}

// keepsTo refuses changes to a part of a site that is not for somebody. All of the settings come over one address.
func (p *Panel) keepsTo(u *User, old, s Site) error {
	if s.Git != old.Git && !u.May(PartGit) || s.Backup != old.Backup && !u.May(PartBackups) {
		return ErrPart
	}
	if u.May(PartSites) {
		return nil
	}
	old.Git, old.Backup = s.Git, s.Backup
	a, err := json.Marshal(old)
	if err != nil {
		return err
	}
	if b, err := json.Marshal(s); err != nil || !bytes.Equal(a, b) {
		return errors.Join(err, ErrPart)
	}
	return nil
}

// EditSite changes a site. The engine tries the new settings first; what it refuses is never kept. A change that has to
// install a program runs in the background and returns the number of its task.
func (p *Panel) EditSite(ctx context.Context, u *User, id int64, change func(s *Site) error) (int64, error) {
	old, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	t, err := p.user(ctx, p.DB, old.User)
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(old)
	if err != nil {
		return 0, err
	}
	var s Site
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, err
	}
	if err := change(&s); err != nil {
		return 0, err
	}
	if err := p.keepsTo(u, old, s); err != nil {
		return 0, err
	}
	// These do not change here, whatever the request says.
	s.ID, s.Account, s.Dir, s.User, s.Server, s.Cloud = old.ID, old.Account, old.Dir, old.User, old.Server, old.Cloud
	s.Suspended, s.Over = t.Suspended || t.Over, t.Over && !t.Suspended
	if s.Kind != old.Kind && s.Kind.App() && !t.Limits.Apps {
		return 0, core.Conflict(core.T("The package of this account has no Node.js, Python or other programs.", "Bu hesabın paketinde Node.js, Python ve diğer programlar yok."))
	}
	if err := s.Clean(); err != nil {
		return 0, err
	}
	if old.Nameless() && !s.Nameless() && s.Cert == "self" {
		s.Cert, s.ForceHTTPS = "acme", true // now there is a real name, so there can be a real certificate
	}
	if err := p.rules(ctx, u, &old.Site, &s.Site); err != nil {
		return 0, err
	}
	if s.App.Env == nil {
		s.App.Env = map[string]string{}
	}
	// Names the site already has stay its own, even when somebody else brought mail or DNS of the domain above it here later.
	fresh := slices.DeleteFunc(s.Names(), func(n string) bool { return slices.Contains(old.Names(), n) })
	if err := p.claim(ctx, p.DB, &t, id, fresh); err != nil {
		return 0, err
	}
	if err := p.apart(ctx, u, fresh); err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "site.edit", s.Domain)
	named := !slices.Equal(s.Names(), old.Names())
	work := func(ctx context.Context, log func(string)) error {
		if err := c.Call(ctx, "site.apply", s.Site, nil, log); err != nil {
			return err
		}
		if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `UPDATE sites SET backup = ? WHERE id = ?`, s.Backup, id); err != nil {
				return err
			}
			return keepSpec(ctx, tx, &s.Site)
		}); err != nil {
			return err
		}
		p.cloudNames(ctx, &s, old.Names(), log)
		p.stale(s)
		if s.Cert == "acme" && (old.Cert != "acme" || named) {
			if err := p.certify(ctx, &s, log); err != nil && log != nil {
				log(core.AsError(err).Msg.In(u.Locale)) // the change itself is done; the certificate is tried again by itself
			}
		}
		return nil
	}
	slow := s.Pictures && !old.Pictures || s.Kind != old.Kind || s.PHP.Version != old.PHP.Version || s.App.Version != old.App.Version || s.Web != old.Web || s.Cert == "acme" && (old.Cert != "acme" || named)
	if slow {
		return p.Start(ctx, u, core.Tf("Change %s", "%s değiştiriliyor", s.Title()), siteLink(id), work)
	}
	return 0, work(ctx, nil)
}

// applyAll writes all sites of somebody again, for instance after they were paused.
func (p *Panel) applyAll(ctx context.Context, user int64, log func(string)) error {
	defer p.inTurn(user)()
	t, err := p.user(ctx, p.DB, user)
	if err != nil {
		return err
	}
	sites, err := store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE s.user = ?`, user)
	if err != nil {
		return err
	}
	var bad error
	for _, s := range sites {
		log("› " + s.Domain)
		bad = errors.Join(bad, p.setUp(ctx, &t, &s, log))
	}
	return bad
}

// setUp sends the settings of a site to its server.
func (p *Panel) setUp(ctx context.Context, t *User, s *Site, log func(string)) error {
	s.Suspended, s.Over = t.Suspended || t.Over, t.Over && !t.Suspended
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "site.apply", s.Site, nil, log); err != nil {
		return err
	}
	return store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return keepSpec(ctx, tx, &s.Site) })
}

func (p *Panel) RemoveSite(ctx context.Context, u *User, id int64, confirm string, files, dbs bool) error {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(confirm), s.Title()) && confirm != s.Domain {
		return core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", s.Title()))
	}
	if u.only("") != "" || dbs && !u.May(PartDatabases) {
		return ErrPart
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	if dbs {
		all, err := p.databases(ctx, "site = ?", id)
		if err != nil {
			return err
		}
		for _, d := range all {
			if err := p.dropDatabase(ctx, d, s.Account); err != nil {
				return err
			}
		}
	}
	if err := c.Call(ctx, "site.remove", map[string]any{"id": id, "files": files}, nil, nil); err != nil && core.AsError(err).Code != "not_found" {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "site.remove", s.Domain)
	p.leaveCloud(ctx, &s)
	return nil
}

// Ask passes a question about one site on to the engine of its server.
func (p *Panel) Ask(ctx context.Context, u *User, id int64, op string, in map[string]any, out any) error {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	if in == nil {
		in = map[string]any{}
	}
	in["id"] = id
	return c.Call(ctx, op, in, out, nil)
}

type State struct {
	State  string         `json:"state"`
	Memory int64          `json:"memory"`
	Cert   *core.CertInfo `json:"cert"`
	Rules  string         `json:"rules,omitempty"` // why the last change of the .htaccess file is not in place
	Test   *engine.Test   `json:"test,omitempty"`  // an address for a while, see TestAddress

	Small *engine.Pictures `json:"pictures,omitempty"` // what the smaller copies of its pictures bring
}

// RunCommand runs one line as the customer, inside the sandbox of the site.
func (p *Panel) RunCommand(ctx context.Context, u *User, id int64, line string) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	if line, err = core.Line("command", line, 4000); err != nil || line == "" {
		return 0, core.Bad("command", core.T("Write a command in one line.", "Tek satırlık bir komut yazın."))
	}
	p.Audit(ctx, u, "site.run", s.Domain)
	return p.Start(ctx, u, core.Text{EN: line, TR: line}, siteLink(id)+"/terminal", func(ctx context.Context, log func(string)) error {
		log("$ " + line)
		return c.Call(ctx, "site.run", map[string]any{"id": id, "command": line}, nil, log)
	})
}

// Deploy fetches the newest version from git and builds it.
func (p *Panel) Deploy(ctx context.Context, u *User, id int64) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "site.deploy", s.Domain)
	return p.Start(ctx, u, core.Tf("Update %s", "%s güncelleniyor", s.Title()), siteLink(id)+"/deploy", func(ctx context.Context, log func(string)) error {
		_, err := p.deploy(ctx, &s, log)
		return err
	})
}

func (p *Panel) deploy(ctx context.Context, s *Site, log func(string)) (k engine.Commit, err error) {
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return k, err
	}
	if err := c.Call(ctx, "site.deploy", map[string]any{"id": s.ID}, &k, log); err != nil {
		return k, err
	}
	if k.Root {
		s.Public = "."
		if err := c.Call(ctx, "site.apply", s.Site, nil, log); err != nil {
			return k, err
		}
		if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return keepSpec(ctx, tx, &s.Site) }); err != nil {
			return k, err
		}
	}
	p.stale(*s)
	_, err = p.DB.ExecContext(ctx, `UPDATE sites SET version = ? WHERE id = ?`, strings.TrimSpace(k.ID+" "+k.Subject), s.ID)
	return k, err
}

// Hook is the secret address a git server calls after a push.
func (p *Panel) Hook(ctx context.Context, u *User, id int64) (string, error) {
	s, err := p.Site(ctx, u, id)
	p.tendDoor(ctx)
	return s.hook, err
}

var ruleHook = auth.Rule{Name: "hook", Free: 20, First: time.Second, Max: time.Minute, Forget: time.Hour}

func (p *Panel) Hooked(ctx context.Context, secret, ip string) (int64, error) {
	if wait := p.limit.Take(ruleHook, auth.Network(ip)); wait > 0 {
		return 0, tooMany(wait)
	}
	if len(secret) < 20 {
		return 0, core.ErrNotFound
	}
	s, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.hook = ?`, secret).Scan)
	if err != nil {
		return 0, err
	}
	u, err := p.user(ctx, p.DB, s.User)
	if err != nil {
		return 0, err
	}
	if u.Suspended || !u.May(PartGit) {
		return 0, core.ErrNotFound
	}
	u.IP = ip
	return p.Deploy(ctx, &u, s.ID)
}

// SetLogin puts a password in front of a site, or takes a name off the list when the password is empty.
func (p *Panel) SetLogin(ctx context.Context, u *User, id int64, name, password string) error {
	if err := core.LoginName("name", name); err != nil {
		return err
	}
	hash := ""
	if password != "" {
		if err := p.Ask(ctx, u, id, "sys.hash", map[string]any{"password": password}, &hash); err != nil {
			return err
		}
	}
	_, err := p.EditSite(ctx, u, id, func(s *Site) error {
		s.Lock = slices.DeleteFunc(s.Lock, func(l core.Login) bool { return l.Name == name })
		if hash != "" {
			s.Lock = append(s.Lock, core.Login{Name: name, Hash: hash})
		}
		return nil
	})
	return err
}

// SetFolder lets somebody into a folder of a site that asks for a password. Without a password they are taken off the
// list; a folder with nobody on its list is open again.
func (p *Panel) SetFolder(ctx context.Context, u *User, id int64, path, name, password string) error {
	path, err := core.FolderPath("path", path)
	if err != nil {
		return err
	}
	if err := core.LoginName("name", name); err != nil {
		return err
	}
	hash := ""
	if password != "" {
		if err := p.Ask(ctx, u, id, "sys.hash", map[string]any{"password": password}, &hash); err != nil {
			return err
		}
	}
	_, err = p.EditSite(ctx, u, id, func(s *Site) error {
		i := slices.IndexFunc(s.Folders, func(f core.Folder) bool { return f.Path == path })
		if i < 0 {
			if hash == "" {
				return core.ErrNotFound
			}
			s.Folders, i = append(s.Folders, core.Folder{Path: path}), len(s.Folders)
		}
		f := &s.Folders[i]
		f.Logins = slices.DeleteFunc(f.Logins, func(l core.Login) bool { return l.Name == name })
		if hash != "" {
			f.Logins = append(f.Logins, core.Login{Name: name, Hash: hash})
		}
		if len(f.Logins) == 0 {
			s.Folders = slices.Delete(s.Folders, i, i+1)
		}
		return nil
	})
	return err
}

// SetGate changes who may come into a site.
func (p *Panel) SetGate(ctx context.Context, u *User, id int64, change func(*core.Gate) error) error {
	_, err := p.EditSite(ctx, u, id, func(s *Site) error { return change(&s.Gate) })
	return err
}

// GateRule puts a rule in place number at of the list, or behind the last one when at is 0.
func GateRule(g *core.Gate, at int, r core.GateRule) error {
	if at == 0 {
		g.Rules = append(g.Rules, r)
		return nil
	}
	if at < 0 || at > len(g.Rules) {
		return core.ErrNotFound
	}
	r.Off = g.Rules[at-1].Off
	g.Rules[at-1] = r
	return nil
}

// GateDo moves, switches or removes rule number at.
func GateDo(g *core.Gate, what string, at int) error {
	if at < 1 || at > len(g.Rules) {
		return core.ErrNotFound
	}
	i := at - 1
	switch what {
	case "up", "down":
		to := i - 1
		if what == "down" {
			to = i + 1
		}
		if to >= 0 && to < len(g.Rules) {
			g.Rules[i], g.Rules[to] = g.Rules[to], g.Rules[i]
		}
	case "on", "off":
		g.Rules[i].Off = what == "off"
	case "remove":
		g.Rules = slices.Delete(g.Rules, i, at)
	default:
		return core.ErrNotFound
	}
	return nil
}

// GateReady adds rules many sites want. me is the address of whoever asks. Who asks again from another place gets in from
// both.
func GateReady(g *core.Gate, name, me string) error {
	for _, k := range core.GateReady {
		if k.Name != name {
			continue
		}
		for _, r := range k.Rules {
			r.From, r.Agents = slices.Clone(r.From), slices.Clone(r.Agents)
			if slices.Contains(r.From, "me") {
				a, err := core.Net("from", me)
				if err != nil {
					return err
				}
				r.From = []string{a}
			}
			i := slices.IndexFunc(g.Rules, func(o core.GateRule) bool {
				return o.Do == r.Do && o.Path == r.Path && o.Method == r.Method && o.Note == r.Note && slices.Equal(o.Agents, r.Agents) && (len(o.From) == 0) == (len(r.From) == 0)
			})
			if i < 0 {
				g.Rules = append(g.Rules, r)
				continue
			}
			g.Rules[i].Off = false
			for _, f := range r.From {
				if !slices.Contains(g.Rules[i].From, f) {
					g.Rules[i].From = append(g.Rules[i].From, f)
				}
			}
		}
		return nil
	}
	return core.ErrNotFound
}

// Verdict says what happens to a visitor.
type Verdict struct {
	In   bool   `json:"in"`
	By   int    `json:"by"`   // the number of the rule that decides, 0 for none of them
	Why  string `json:"why"`  // rule, countries, blocked or nothing
	Land string `json:"land"` // where the address belongs to, "" when nobody knows
}

// LandOf asks which country an address belongs to. Without fetch it does not wait for a list that is not there yet.
func (p *Panel) LandOf(ctx context.Context, u *User, id int64, address string, fetch bool) (string, error) {
	var out struct {
		Land string `json:"land"`
	}
	err := p.Ask(ctx, u, id, "land.of", map[string]any{"address": address, "fetch": fetch}, &out)
	return out.Land, err
}

// TryGate tells what would happen to a visitor.
func (p *Panel) TryGate(ctx context.Context, u *User, id int64, v core.Visitor) (out Verdict, err error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return out, err
	}
	if v.Land, err = p.LandOf(ctx, u, id, v.Address.String(), true); err != nil {
		return out, err
	}
	out.Land = v.Land
	block := core.Gate{Rules: []core.GateRule{{Do: "block", From: s.Block}}}
	if in, _ := block.Judge(v); len(s.Block) > 0 && !in {
		out.Why = "blocked"
		return out, nil
	}
	in, by := s.Gate.Judge(v)
	out.In, out.Why = in, "nothing"
	if by >= 0 {
		out.By, out.Why = by+1, "rule"
	} else if by == -1 {
		out.Why = "countries"
	}
	return out, nil
}

// Files

// FileCall runs an operation of the file manager in the home of somebody.
func (p *Panel) FileCall(ctx context.Context, u *User, user int64, op string, in map[string]any, out any) error {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return err
	}
	paths := []string{}
	for _, k := range []string{"path", "to"} {
		if f, _ := in[k].(string); f != "" {
			paths = append(paths, f)
		}
	}
	if more, ok := in["paths"].([]string); ok {
		paths = append(paths, more...)
	}
	in["within"], err = p.within(ctx, u, paths...)
	if err != nil {
		if op == "list" && len(paths) < 2 {
			return p.listOwn(ctx, u, append(paths, ".")[0], c, t, out, err)
		}
		return err
	}
	if op == "write" || op == "zip" || op == "unzip" || op == "mkdir" {
		most, err := p.spare(ctx, t)
		if err != nil {
			return err
		}
		in["most"] = most
	}
	in["account"] = t.Account
	if err := c.Call(ctx, "files."+op, in, out, nil); err != nil {
		return err
	}
	if op != "list" && op != "read" {
		p.staleFiles(ctx, t.ID, paths...)
	}
	return nil
}

func (p *Panel) homeOf(ctx context.Context, u *User, user int64) (*User, *wire.Client, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return nil, nil, err
	}
	if !t.ready {
		return nil, nil, core.Conflict(core.T("The files appear once there is a first site.", "Dosyalar, ilk site açılınca görünür."))
	}
	c, err := p.Engine(ctx, t.Server)
	return &t, c, err
}

func (p *Panel) FileGet(ctx context.Context, u *User, user int64, path string) (io.ReadCloser, string, error) {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return nil, "", err
	}
	within, err := p.within(ctx, u, path)
	if err != nil {
		return nil, "", err
	}
	r, h, err := c.Get(ctx, "files.get", url.Values{"account": {t.Account}, "path": {path}, "within": {within}})
	return r, h.Get("Content-Length"), err
}

func (p *Panel) FilePut(ctx context.Context, u *User, user int64, path string, r io.Reader) error {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return err
	}
	within, err := p.within(ctx, u, path)
	if err != nil {
		return err
	}
	most, err := p.spare(ctx, t)
	if err != nil {
		return err
	}
	if err := c.Put(ctx, "files.put", url.Values{"account": {t.Account}, "path": {path}, "within": {within}, "most": {strconv.FormatInt(most, 10)}}, r); err != nil {
		return err
	}
	p.staleFiles(ctx, t.ID, path)
	return nil
}

// Backups

func (p *Panel) backupArgs(ctx context.Context, s *Site) (map[string]any, error) {
	t, err := p.user(ctx, p.DB, s.User)
	if err != nil {
		return nil, err
	}
	dbs, err := p.databases(ctx, "site = ?", s.ID)
	if err != nil {
		return nil, err
	}
	list := []engine.Database{}
	for _, d := range dbs {
		list = append(list, d.wire(t.Account))
	}
	keep := t.Limits.Backups
	if keep < 0 {
		keep = 30
	}
	return map[string]any{"id": s.ID, "databases": list, "keep": keep, "far": p.Far(ctx)}, nil
}

func (p *Panel) MakeBackup(ctx context.Context, u *User, id int64) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	t, err := p.user(ctx, p.DB, s.User)
	if err != nil {
		return 0, err
	}
	if t.Limits.Backups == 0 {
		return 0, core.Conflict(core.T("The package of this account has no backups.", "Bu hesabın paketinde yedekleme yok."))
	}
	p.Audit(ctx, u, "backup.make", s.Domain)
	return p.Start(ctx, u, core.Tf("Back up %s", "%s yedekleniyor", s.Title()), siteLink(id)+"/backups", func(ctx context.Context, log func(string)) error {
		return p.makeBackup(ctx, &s, log)
	})
}

func (p *Panel) makeBackup(ctx context.Context, s *Site, log func(string)) error {
	args, err := p.backupArgs(ctx, s)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	return c.Call(ctx, "backup.create", args, nil, log)
}

func (p *Panel) RestoreBackup(ctx context.Context, u *User, id int64, name string, files, dbs bool) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if !files && !dbs {
		return 0, core.Bad("files", core.T("Choose what to bring back.", "Neyin geri geleceğini seçin."))
	}
	args, err := p.backupArgs(ctx, &s)
	if err != nil {
		return 0, err
	}
	args["name"], args["files"] = name, files
	if !dbs {
		args["databases"] = nil
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "backup.restore", s.Domain+" "+name)
	return p.Start(ctx, u, core.Tf("Restore %s", "%s geri yükleniyor", s.Title()), siteLink(id)+"/backups", func(ctx context.Context, log func(string)) error {
		if err := c.Call(ctx, "backup.restore", args, nil, log); err != nil {
			return err
		}
		p.stale(s)
		return nil
	})
}

func (p *Panel) BackupGet(ctx context.Context, u *User, id int64, name string) (io.ReadCloser, string, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return nil, "", err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return nil, "", err
	}
	p.Audit(ctx, u, "backup.download", s.Domain+" "+name)
	r, _, err := c.Get(ctx, "backup.get", url.Values{"id": {strconv.FormatInt(id, 10)}, "name": {name}})
	return r, fmt.Sprintf("%s-%s.tar", s.Domain, name), err
}

// nightly backs up every site that wants it, one after the other.
func (p *Panel) nightly(ctx context.Context) {
	now := p.Now()
	day := now.Format("2006-01-02")
	if now.Hour() != 3 || p.Setting(ctx, "nightly") == day {
		return
	}
	if err := p.SetSetting(ctx, "nightly", day); err != nil {
		return
	}
	root, err := p.Root(ctx)
	if err != nil {
		return
	}
	sites, err := store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE s.backup = 1 AND u.suspended = 0 ORDER BY s.server, s.id`)
	sites = slices.DeleteFunc(sites, func(s Site) bool { // nothing is kept for them, so nothing is made
		t, err := p.user(ctx, p.DB, s.User)
		return err == nil && t.Limits.Backups == 0
	})
	if err != nil || len(sites) == 0 {
		return
	}
	_, _ = p.Start(ctx, root, core.T("Backups of the night", "Gece yedekleri"), "/", func(ctx context.Context, log func(string)) error {
		var bad error
		failed := map[int64][]Site{}
		for _, s := range sites {
			log("› " + s.Domain)
			if err := p.makeBackup(ctx, &s, log); err != nil {
				log(core.AsError(err).Msg.EN)
				bad = err
				failed[s.User] = append(failed[s.User], s)
			}
		}
		for user, list := range failed {
			p.about(ctx, user, backupReport(list, day))
		}
		return bad
	})
}

func backupReport(list []Site, day string) report {
	names, sites := []string{}, []string{}
	for _, s := range list {
		names, sites = append(names, s.Title()), append(sites, s.Domain)
	}
	r := report{topic: "backup", state: "warn", letter: true, sites: sites}
	r.Letter = Letter{Mark: "backup:" + day + ":" + itoa(list[0].User), Path: siteLink(list[0].ID) + "/backups", Button: core.T("Look at the backups", "Yedeklere bak"),
		Subject: core.Tf("The backup of %s did not work", "%s yedeklenemedi", names[0]),
		Lines:   []core.Text{core.T("The older backups are still there. The panel tries again next night; you can also make one now.", "Eski yedekler duruyor. Panel gelecek gece yeniden dener; isterseniz şimdi de yedek alabilirsiniz.")}}
	if len(list) > 1 {
		all := strings.Join(names[:min(len(names), 10)], ", ")
		r.Subject = core.Tf("%d sites could not be backed up", "%d site yedeklenemedi", len(list))
		r.Lines = append([]core.Text{{EN: all, TR: all}}, r.Lines...)
	}
	return r
}
