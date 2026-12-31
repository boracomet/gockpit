package panel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// Vault holds the backups of one account. It outlives the account.
type Vault struct {
	ID      int64  `json:"id"`
	Account string `json:"account"`
	User    int64  `json:"user,omitempty"` // 0 when the account is gone
	Parent  int64  `json:"-"`
	Server  int64  `json:"server"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Last    int64  `json:"last"` // when a planned backup began
	Gone    int64  `json:"gone,omitempty"`
	secret  string
}

func scanVault(scan func(...any) error) (v Vault, err error) {
	err = scan(&v.ID, &v.Account, &v.User, &v.Parent, &v.Server, &v.Email, &v.Name, &v.Last, &v.Gone, &v.secret)
	if errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	return v, err
}

const vaultCols = `SELECT id, account, COALESCE(user, 0), COALESCE(parent, 0), server, email, name, last, gone, secret FROM vaults WHERE `

// vaultOf finds the vault of an account, or makes it. Its password is random and leaves the panel only sealed.
func (p *Panel) vaultOf(ctx context.Context, t *User) (Vault, error) {
	var parent any
	if t.Parent != 0 {
		parent = t.Parent
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO vaults (account, secret, user, parent, server, email, name, last) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)
		ON CONFLICT (user) DO UPDATE SET parent = ?4, server = ?5, email = ?6, name = ?7`, t.Account, p.Box.Seal("vault:"+t.Account, core.Secret(40)), t.ID, parent, t.Server, t.Email, t.Name, p.now()); err != nil {
		return Vault{}, err
	}
	return scanVault(p.DB.QueryRowContext(ctx, vaultCols+`user = ?`, t.ID).Scan)
}

// VaultFor is the vault of somebody u may manage.
func (p *Panel) VaultFor(ctx context.Context, u *User, user int64) (Vault, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return Vault{}, err
	}
	return p.vaultOf(ctx, &t)
}

func (p *Panel) Vault(ctx context.Context, u *User, id int64) (Vault, error) {
	v, err := scanVault(p.DB.QueryRowContext(ctx, vaultCols+`id = ?`, id).Scan)
	if err != nil {
		return v, err
	}
	if v.User != 0 {
		_, err = p.Person(ctx, u, v.User)
	} else if u.Role != Admin && (u.Role != Reseller || v.Parent != u.ID) {
		err = core.ErrNotFound
	}
	if err != nil {
		return Vault{}, err
	}
	return v, nil
}

// VaultRow is a vault in the list for people who look after others.
type VaultRow struct {
	Vault
	Newest int64      `json:"newest"`
	Size   int64      `json:"size"`
	Error  *core.Text `json:"error,omitempty"`
}

func (p *Panel) Vaults(ctx context.Context, u *User) ([]VaultRow, error) {
	if !u.Staff() {
		return nil, core.ErrDenied
	}
	where, args := "1 = 1", []any(nil)
	if u.Role == Reseller {
		where, args = "(v.parent = ? OR v.user = ?)", []any{u.ID, u.ID}
	}
	return store.Query(ctx, p.DB, func(scan func(...any) error) (r VaultRow, err error) {
		var bad string
		err = scan(&r.ID, &r.Account, &r.User, &r.Server, &r.Email, &r.Name, &r.Last, &r.Gone, &r.Newest, &r.Size, &bad)
		r.Error = decodeText(bad)
		return r, err
	}, `SELECT v.id, v.account, COALESCE(v.user, 0), v.server, v.email, v.name, v.last, v.gone, COALESCE((SELECT max(at) FROM snaps WHERE vault = v.id), 0),
		COALESCE((SELECT size FROM snaps WHERE vault = v.id AND tag NOT LIKE '%-%' ORDER BY at DESC LIMIT 1), 0), COALESCE((SELECT error FROM copies c JOIN places l ON l.id = c.place WHERE c.vault = v.id AND l.off = 0 AND error <> '' LIMIT 1), '')
		FROM vaults v WHERE `+where+` ORDER BY v.gone > 0, v.account`, args...)
}

func (p *Panel) repo(v *Vault, pl *Place) (engine.Repo, error) {
	secret, err := p.Box.Open("vault:"+v.Account, v.secret)
	return engine.Repo{Place: pl.Place, Name: v.Account, Secret: secret}, err
}

// Snap is one backup of an account at one place.
type Snap struct {
	ID    string `json:"id"`
	Place int64  `json:"place"`
	At    int64  `json:"at"`
	Kind  string `json:"kind"`           // plan, hand or move
	Site  int64  `json:"site,omitempty"` // it holds only this site
	Size  int64  `json:"size"`
	Added int64  `json:"added"` // what had to travel
}

func scanSnap(scan func(...any) error) (s Snap, err error) {
	var tag string
	if err = scan(&s.ID, &s.Place, &s.At, &tag, &s.Size, &s.Added); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return s, err
	}
	kind, site, _ := strings.Cut(tag, "-")
	s.Kind, s.Site = kind, atoi(site)
	return s, nil
}

const snapCols = `SELECT id, place, at, tag, size, added FROM snaps WHERE `

// Snaps lists the backups the panel knows. site 0 means all; otherwise those a site is in.
func (p *Panel) Snaps(ctx context.Context, v *Vault, site int64) ([]Snap, error) {
	where, args := "vault = ?", []any{v.ID}
	if site != 0 {
		where, args = where+" AND (tag NOT LIKE '%-%' OR tag LIKE '%-' || ?)", append(args, site)
	}
	return store.Query(ctx, p.DB, scanSnap, snapCols+where+` ORDER BY at DESC, place`, args...)
}

func (p *Panel) snap(ctx context.Context, v *Vault, place int64, id string) (Snap, error) {
	return scanSnap(p.DB.QueryRowContext(ctx, snapCols+`vault = ? AND place = ? AND id = ?`, v.ID, place, id).Scan)
}

// Copy says how the last backup of an account at a place went.
type Copy struct {
	Place int64      `json:"place"`
	Name  string     `json:"name"`
	OK    int64      `json:"ok"`
	Tried int64      `json:"tried"`
	Tries int        `json:"tries"`
	Next  int64      `json:"next,omitempty"`
	Error *core.Text `json:"error,omitempty"`
}

func (p *Panel) Copies(ctx context.Context, u *User, v *Vault) ([]Copy, error) {
	places, err := p.places(ctx)
	if err != nil {
		return nil, err
	}
	out := []Copy{}
	for _, pl := range places {
		c := Copy{Place: pl.ID, Name: pl.Title(u.Locale)}
		var bad string
		err := p.DB.QueryRowContext(ctx, `SELECT ok, tried, tries, next, error FROM copies WHERE vault = ? AND place = ?`, v.ID, pl.ID).Scan(&c.OK, &c.Tried, &c.Tries, &c.Next, &bad)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if c.Error = decodeText(bad); !pl.Off {
			out = append(out, c)
		}
	}
	return out, nil
}

// again says how long to wait after each failed try.
var again = []time.Duration{10 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

func (p *Panel) noteCopy(ctx context.Context, v *Vault, pl *Place, err error) {
	ctx = context.WithoutCancel(ctx)
	if err == nil {
		_, _ = p.DB.ExecContext(ctx, `INSERT INTO copies (vault, place, ok, tried) VALUES (?1,?2,?3,?3) ON CONFLICT DO UPDATE SET ok = ?3, tried = ?3, tries = 0, next = 0, error = ''`, v.ID, pl.ID, p.now())
		return
	}
	msg := core.AsError(err).Msg
	tries := 0
	_ = p.DB.QueryRowContext(ctx, `SELECT tries FROM copies WHERE vault = ? AND place = ?`, v.ID, pl.ID).Scan(&tries)
	next := p.now() + int64(again[min(tries, len(again)-1)].Seconds())
	_, _ = p.DB.ExecContext(ctx, `INSERT INTO copies (vault, place, tried, tries, next, error) VALUES (?1,?2,?3,1,?4,?5) ON CONFLICT DO UPDATE SET tried = ?3, tries = tries + 1, next = ?4, error = ?5`, v.ID, pl.ID, p.now(), next, msg.EN+"\n"+msg.TR)
	slog.Warn("backup failed", "account", v.Account, "place", pl.Title("en"), "err", err)
	if tries+1 == 3 {
		p.tellAdmins(ctx, Letter{Mark: "backup:" + itoa(pl.ID) + ":" + p.day(), Must: true,
			Subject: core.Tf("Backups do not reach %s", "Yedekler %s konumuna ulaşmıyor", pl.Title("en")),
			Lines:   []core.Text{core.Tf("The backup of %s failed three times.", "%s hesabının yedeği üç kez başarısız oldu.", v.Account), msg, core.T("The panel goes on trying.", "Panel denemeye devam ediyor.")},
			Button:  core.T("Look at the backups", "Yedeklere bak"), Path: "/backups"})
	}
}

// The locks of accounts lie far below those of servers, mail and DNS.
func (p *Panel) lockAccount(user int64) func() { return p.lock(-1_000_000_000 - user) }

func (p *Panel) lockVault(id int64) func() { return p.lock(-2_000_000_000 - id) }

// save makes a backup of an account at every place given. site 0 means everything.
func (p *Panel) save(ctx context.Context, user, site int64, kind string, places []Place, log func(string)) error {
	defer p.lockAccount(user)()
	t, err := p.user(ctx, p.DB, user) // it may have changed while this waited
	if err != nil {
		return err
	}
	v, err := p.vaultOf(ctx, &t)
	if err != nil {
		return err
	}
	defer p.lockVault(v.ID)()
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return err
	}
	if !t.ready {
		if err := p.applyAccount(ctx, t.ID, core.Password()); err != nil {
			return err
		}
	}
	plan, err := p.PlanOf(ctx, &t)
	if err != nil {
		return err
	}
	keep := plan.Keep
	if kind == "hand" {
		keep = plan.Most
	}
	parcel, err := p.parcel(ctx, &t, site, kind == "plan")
	if err != nil {
		return err
	}
	tag, home, leave := kind, []string{}, []string{}
	if site != 0 {
		tag, home = kind+"-"+itoa(site), []string{"sites/" + parcel.Sites[0].Dir}
	}
	for _, s := range parcel.Sites {
		if !s.Files {
			leave = append(leave, "sites/"+s.Dir)
		}
	}
	var bad error
	for _, pl := range places {
		log("› " + pl.Title(t.Locale))
		r, err := p.repo(&v, &pl)
		if err == nil {
			var s engine.Snap
			err = c.Call(ctx, "vault.save", map[string]any{"place": r.Place, "name": r.Name, "secret": r.Secret, "parcel": parcel, "tags": []string{tag}, "home": home, "leave": leave, "count": tag, "keep": min(keep, mostKept)}, &s, log)
			if err == nil {
				log("✓ " + size(s.Size) + " (+" + size(s.Added) + ")")
				err = p.lookAgain(ctx, &v, &pl)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if kind != "move" {
			p.noteCopy(ctx, &v, &pl, err)
		}
		if err != nil {
			log("! " + core.AsError(err).Msg.In(t.Locale))
			bad = err
		}
	}
	return bad
}

func size(n int64) string {
	f, unit := float64(n), "B"
	for _, u := range []string{"KB", "MB", "GB", "TB"} {
		if f < 1000 {
			break
		}
		f, unit = f/1024, u
	}
	return fmt.Sprintf("%.3g %s", f, unit)
}

// lookAgain asks a place which backups are really there.
func (p *Panel) lookAgain(ctx context.Context, v *Vault, pl *Place) error {
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return err
	}
	r, err := p.repo(v, pl)
	if err != nil {
		return err
	}
	var all []engine.Snap
	if err := c.Call(ctx, "vault.list", r, &all, nil); err != nil {
		return err
	}
	return store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM snaps WHERE vault = ? AND place = ?`, v.ID, pl.ID); err != nil {
			return err
		}
		for _, s := range all {
			if len(s.Tags) == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO snaps (place, vault, id, at, tag, size, added) VALUES (?,?,?,?,?,?,?)`, pl.ID, v.ID, s.ID, s.At, s.Tags[0], s.Size, s.Added); err != nil {
				return err
			}
		}
		return nil
	})
}

// LookAgain does this for one account at all places.
func (p *Panel) LookAgain(ctx context.Context, u *User, vault int64) error {
	v, err := p.Vault(ctx, u, vault)
	if err != nil {
		return err
	}
	places, err := p.places(ctx)
	if err != nil {
		return err
	}
	for _, pl := range places {
		if !pl.Off {
			err = errors.Join(err, p.lookAgain(ctx, &v, &pl))
		}
	}
	return err
}

func (p *Panel) openPlaces(ctx context.Context) ([]Place, error) {
	all, err := p.places(ctx)
	return slices.DeleteFunc(all, func(pl Place) bool { return pl.Off }), err
}

var errNoBackups = core.Conflict(core.T("The package of this account has no backups.", "Bu hesabın paketinde yedekleme yok."))

// MakeBackup saves an account now, or only one of its sites.
func (p *Panel) MakeBackup(ctx context.Context, u *User, user, site int64) (int64, error) {
	title, link := core.Text{}, "/backups"
	if site != 0 {
		s, err := p.Site(ctx, u, site)
		if err != nil {
			return 0, err
		}
		user, title, link = s.User, core.Tf("Back up %s", "%s yedekleniyor", s.Title()), siteLink(site)+"/backups"
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return 0, err
	}
	if t.Limits.Backups == 0 {
		return 0, errNoBackups
	}
	if site == 0 {
		title = core.Tf("Back up %s", "%s yedekleniyor", t.Account)
		if t.ID != u.ID {
			link += "?user=" + itoa(t.ID)
		}
	}
	places, err := p.openPlaces(ctx)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "backup.make", title.EN[len("Back up "):])
	return p.start(ctx, u, title, link, 24*time.Hour, func(ctx context.Context, log func(string)) error {
		return p.save(ctx, t.ID, site, "hand", places, log)
	})
}

// source finds a backup u may use.
func (p *Panel) source(ctx context.Context, u *User, vault, place int64, id string) (v Vault, s Snap, src engine.Source, err error) {
	if v, err = p.Vault(ctx, u, vault); err != nil {
		return
	}
	if s, err = p.snap(ctx, &v, place, id); err != nil {
		return
	}
	pl, err := p.place(ctx, place)
	if err != nil {
		return
	}
	src.Snap = s.ID
	src.Repo, err = p.repo(&v, &pl)
	return
}

// Inside is what one backup holds.
type Inside struct {
	Vault  Vault          `json:"vault"`
	Snap   Snap           `json:"snap"`
	Place  string         `json:"place"`
	Parcel core.Parcel    `json:"parcel"`
	Path   string         `json:"path"`
	Files  []engine.Entry `json:"files"`
}

func (p *Panel) Look(ctx context.Context, u *User, vault, place int64, id, at string) (in Inside, err error) {
	var src engine.Source
	if in.Vault, in.Snap, src, err = p.source(ctx, u, vault, place, id); err != nil {
		return in, err
	}
	pl, err := p.place(ctx, place)
	if err != nil {
		return in, err
	}
	in.Place = pl.Title(u.Locale)
	c, err := p.Engine(ctx, in.Vault.Server)
	if err != nil {
		return in, err
	}
	if in.Path, err = core.Rel("path", at); err != nil {
		return in, err
	}
	if in.Path == "." {
		in.Path = ""
		if err := c.Call(ctx, "vault.parcel", src, &in.Parcel, nil); err != nil {
			return in, err
		}
		in.Parcel.Owner.Private = ""
		for i := range in.Parcel.Mail {
			for k := range in.Parcel.Mail[i].Boxes {
				in.Parcel.Mail[i].Boxes[k].Hash = ""
			}
		}
		for i := range in.Parcel.FTP {
			in.Parcel.FTP[i].Hash = ""
		}
	}
	ask := map[string]any{"place": src.Place, "name": src.Name, "secret": src.Secret, "snap": src.Snap, "path": path.Join("/home", in.Path)}
	if err := c.Call(ctx, "vault.look", ask, &in.Files, nil); err != nil && core.AsError(err).Code != "not_found" {
		return in, err
	}
	slices.SortFunc(in.Files, func(a, b engine.Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return in, nil
}

// Download sends a folder as an archive or a file as it is. at begins with home, mail or meta; "" is the whole backup.
func (p *Panel) Download(ctx context.Context, u *User, vault, place int64, id, at string) (r io.ReadCloser, name string, err error) {
	v, s, src, err := p.source(ctx, u, vault, place, id)
	if err != nil {
		return nil, "", err
	}
	if at, err = core.Rel("path", at); err != nil {
		return nil, "", err
	}
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return nil, "", err
	}
	var word string
	if err := c.Call(ctx, "vault.open", map[string]any{"place": src.Place, "name": src.Name, "secret": src.Secret, "snap": src.Snap, "path": "/" + at}, &word, nil); err != nil {
		return nil, "", err
	}
	r, h, err := c.Get(ctx, "vault.get", url.Values{"ticket": {word}})
	if err != nil {
		return nil, "", err
	}
	name = path.Base(at)
	if at == "." {
		name = v.Account + "-" + time.Unix(s.At, 0).Format("2006-01-02-1504")
	}
	if h.Get("Content-Type") == "application/gzip" {
		name += ".tar.gz"
	}
	p.Audit(ctx, u, "backup.download", v.Account+" "+at)
	return r, name, nil
}

func (p *Panel) RemoveSnap(ctx context.Context, u *User, vault, place int64, id string) error {
	v, _, src, err := p.source(ctx, u, vault, place, id)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "vault.forget", map[string]any{"place": src.Place, "name": src.Name, "secret": src.Secret, "ids": []string{id}}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "backup.remove", v.Account+" "+id[:8])
	_, err = p.DB.ExecContext(ctx, `DELETE FROM snaps WHERE vault = ? AND place = ? AND id = ?`, v.ID, place, id)
	return err
}

// EraseVault deletes all backups of an account that is gone.
func (p *Panel) EraseVault(ctx context.Context, u *User, vault int64, confirm string) (int64, error) {
	v, err := p.Vault(ctx, u, vault)
	if err != nil {
		return 0, err
	}
	if v.User != 0 {
		return 0, core.ErrDenied
	}
	if confirm != v.Account {
		return 0, core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", v.Account))
	}
	p.Audit(ctx, u, "backup.erase", v.Account)
	return p.Start(ctx, u, core.Tf("Delete the backups of %s", "%s yedekleri siliniyor", v.Account), "/backups", func(ctx context.Context, log func(string)) error {
		return p.eraseVault(ctx, &v, log)
	})
}

func (p *Panel) eraseVault(ctx context.Context, v *Vault, log func(string)) error {
	defer p.lockVault(v.ID)()
	places, err := p.places(ctx)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return err
	}
	for _, pl := range places {
		log("› " + pl.Title("en"))
		r, err := p.repo(v, &pl)
		if err != nil {
			return err
		}
		if err := c.Call(ctx, "vault.erase", r, nil, log); err != nil {
			return err
		}
	}
	_, err = p.DB.ExecContext(ctx, `DELETE FROM vaults WHERE id = ?`, v.ID)
	return err
}

// nightly makes the backups that are due, and tries again what failed. Accounts of one server come one after the other.
func (p *Panel) nightly(ctx context.Context) {
	if !p.saving.TryLock() {
		return
	}
	free := true
	defer func() {
		if free {
			p.saving.Unlock()
		}
	}()
	p.savePanel(ctx)
	type due struct {
		t      User
		places []Place
		kind   string
	}
	open, err := p.openPlaces(ctx)
	if err != nil || len(open) == 0 {
		return
	}
	people, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE suspended = 0 AND (EXISTS (SELECT 1 FROM sites WHERE user = users.id) OR EXISTS (SELECT 1 FROM mail_domains WHERE user = users.id)
		OR EXISTS (SELECT 1 FROM zones WHERE user = users.id) OR EXISTS (SELECT 1 FROM databases WHERE user = users.id)) ORDER BY server, id`)
	if err != nil {
		return
	}
	work, n := map[int64][]due{}, 0
	for _, t := range people {
		if t.Limits.Backups == 0 {
			continue
		}
		v, err := p.vaultOf(ctx, &t)
		if err != nil {
			continue
		}
		b, err := p.PlanOf(ctx, &t)
		if err != nil {
			continue
		}
		d := due{t: t, kind: "plan"}
		if c, err := core.ParseCron(b.When); err == nil && b.When != "" && b.Keep > 0 {
			if next := c.Next(time.Unix(v.Last, 0)); !next.IsZero() && !next.After(p.Now()) {
				d.places = open
				if _, err := p.DB.ExecContext(ctx, `UPDATE vaults SET last = ? WHERE id = ?`, p.now(), v.ID); err != nil {
					continue
				}
			}
		}
		if len(d.places) == 0 {
			failed := must(store.Query(ctx, p.DB, func(scan func(...any) error) (id int64, err error) { return id, scan(&id) }, `SELECT place FROM copies WHERE vault = ? AND next > 0 AND next <= ?`, v.ID, p.now()))
			for _, pl := range open {
				if slices.Contains(failed, pl.ID) {
					d.places = append(d.places, pl)
				}
			}
		}
		if len(d.places) > 0 {
			work[t.Server] = append(work[t.Server], d)
			n++
		}
	}
	if n == 0 {
		return
	}
	root, err := p.Root(ctx)
	if err != nil {
		return
	}
	free = false
	if _, err = p.start(ctx, root, core.T("Planned backups", "Planlı yedekler"), "/backups", 20*time.Hour, func(ctx context.Context, log func(string)) error {
		defer p.saving.Unlock()
		var wg sync.WaitGroup
		var mu sync.Mutex
		var bad error
		for _, list := range work {
			wg.Go(func() {
				for _, d := range list {
					say := func(l string) { log(d.t.Account + ": " + strings.TrimSpace(l)) }
					if err := p.save(ctx, d.t.ID, 0, d.kind, d.places, say); err != nil {
						mu.Lock()
						bad = err
						mu.Unlock()
					}
				}
			})
		}
		wg.Wait()
		return bad
	}); err != nil {
		free = true
	}
}
