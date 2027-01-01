package panel

import (
	"cmp"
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
	} else if !u.Staff() || u.Role != Admin && v.Parent != u.ID {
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
		if r.Error = decodeText(bad); r.Error != nil && u.Role != Admin {
			r.Error = &notArrived
		}
		return r, err
	}, `SELECT v.id, v.account, COALESCE(v.user, 0), v.server, v.email, v.name, v.last, v.gone, COALESCE((SELECT max(at) FROM snaps WHERE vault = v.id), 0),
		COALESCE((SELECT size FROM snaps WHERE vault = v.id AND tag NOT LIKE '%-%' ORDER BY at DESC LIMIT 1), 0), COALESCE((SELECT error FROM copies c JOIN depots l ON l.id = c.place WHERE c.vault = v.id AND l.off = 0 AND error <> '' LIMIT 1), '')
		FROM vaults v WHERE `+where+` ORDER BY v.gone > 0, v.account`, args...)
}

// repo is what the engine needs to know about the backups of an account at a place. The folder there is always named by
// the account. u reads what the engine says about it.
func (p *Panel) repo(u *User, v *Vault, pl *Depot) (engine.Repo, error) {
	secret, err := p.Box.Open("vault:"+v.Account, v.secret)
	r := engine.Repo{Place: pl.Place, Name: v.Account, Secret: secret}
	r.Place.Quiet = !pl.belongsTo(u)
	return r, err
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

// Snaps lists the backups the panel knows and u may use. site 0 means all; otherwise those a site is in.
func (p *Panel) Snaps(ctx context.Context, u *User, v *Vault, site int64) ([]Snap, error) {
	where, args := "vault = ?", []any{v.ID}
	if site != 0 {
		where, args = where+" AND (tag NOT LIKE '%-%' OR tag LIKE '%-' || ?)", append(args, site)
	}
	places, err := p.seenFor(ctx, u, v)
	if err != nil {
		return nil, err
	}
	all, err := store.Query(ctx, p.DB, scanSnap, snapCols+where+` ORDER BY at DESC, place`, args...)
	return slices.DeleteFunc(all, func(s Snap) bool {
		return !slices.ContainsFunc(places, func(pl Depot) bool { return pl.ID == s.Place })
	}), err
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

// notArrived is all that others learn about a place of the administrators.
var notArrived = core.T("The last copy did not arrive.", "Son kopya ulaşmadı.")

func (p *Panel) Copies(ctx context.Context, u *User, v *Vault) ([]Copy, error) {
	t, err := p.user(ctx, p.DB, v.User)
	if err != nil {
		return nil, err
	}
	places, err := p.depotsOf(ctx, &t)
	if err != nil {
		return nil, err
	}
	out := []Copy{}
	for _, pl := range places {
		if !pl.takes(&t) {
			continue
		}
		c := Copy{Place: pl.ID, Name: pl.titleFor(u)}
		var bad string
		err := p.DB.QueryRowContext(ctx, `SELECT ok, tried, tries, next, error FROM copies WHERE vault = ? AND place = ?`, v.ID, pl.ID).Scan(&c.OK, &c.Tried, &c.Tries, &c.Next, &bad)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if c.Error = decodeText(bad); c.Error != nil && pl.Owner == 0 && u.Role != Admin {
			c.Error = &notArrived
		}
		out = append(out, c)
	}
	return out, nil
}

// again says how long to wait after each failed try.
var again = []time.Duration{10 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

func (p *Panel) noteCopy(ctx context.Context, v *Vault, pl *Depot, err error) {
	ctx = context.WithoutCancel(ctx)
	if err == nil {
		_, _ = p.DB.ExecContext(ctx, `INSERT INTO copies (vault, place, ok, tried) VALUES (?1,?2,?3,?3) ON CONFLICT (vault, place) DO UPDATE SET ok = ?3, tried = ?3, tries = 0, next = 0, error = ''`, v.ID, pl.ID, p.now())
		return
	}
	msg := core.AsError(err).Msg
	tries := 0
	_ = p.DB.QueryRowContext(ctx, `SELECT tries FROM copies WHERE vault = ? AND place = ?`, v.ID, pl.ID).Scan(&tries)
	next := p.now() + int64(again[min(tries, len(again)-1)].Seconds())
	_, _ = p.DB.ExecContext(ctx, `INSERT INTO copies (vault, place, tried, tries, next, error) VALUES (?1,?2,?3,1,?4,?5) ON CONFLICT (vault, place) DO UPDATE SET tried = ?3, tries = copies.tries + 1, next = ?4, error = ?5`, v.ID, pl.ID, p.now(), next, msg.EN+"\n"+msg.TR)
	slog.Warn("backup failed", "account", v.Account, "place", pl.ID, "err", err)
	if tries+1 != 3 {
		return
	}
	look := core.T("Look at the backups", "Yedeklere bak")
	r := report{topic: "backup", state: "warn", letter: true, Letter: Letter{Mark: "backup:" + itoa(pl.ID) + ":" + p.day(),
		Subject: core.Tf("Backups do not reach %s", "Yedekler %s konumuna ulaşmıyor", pl.Title("en")),
		Lines:   []core.Text{core.Tf("The backup of %s failed three times.", "%s hesabının yedeği üç kez başarısız oldu.", v.Account), msg, core.T("The panel goes on trying.", "Panel denemeye devam ediyor.")},
		Button:  look, Path: "/backups/places"}}
	if pl.Owner != 0 {
		if o, err := p.user(ctx, p.DB, pl.Owner); err == nil {
			p.give(ctx, &o, true, r)
		}
		return
	}
	p.aboutServer(ctx, r)
	t, err := p.user(ctx, p.DB, v.User)
	if err != nil || t.Role == Admin || t.Suspended {
		return
	}
	// Whoever does not look after this place only hears that there is no new backup.
	r.Letter = Letter{Mark: "backup:" + itoa(pl.ID) + ":" + p.day(), Subject: core.T("Your backup did not work", "Yedeğiniz alınamadı"),
		Lines:  []core.Text{core.T("The older backups are still there. The panel tries again; you can also make one now.", "Eski yedekler duruyor. Panel yeniden dener; isterseniz şimdi de yedek alabilirsiniz.")},
		Button: look, Path: "/backups"}
	p.give(ctx, &t, true, r)
}

// putOff puts a planned backup off for a moment, because something else is going on with the account or the place.
func (p *Panel) putOff(ctx context.Context, v *Vault, places ...Depot) {
	for _, pl := range places {
		_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO copies (vault, place, next) VALUES (?1,?2,?3) ON CONFLICT (vault, place) DO UPDATE SET next = ?3`, v.ID, pl.ID, p.now()+600)
	}
}

// A gate stands before every account: several backups may go on at once, but nothing else while it is brought back. Copies
// on their way to somebody's own place make room then, because such a place may take hours.
type gate struct {
	sync.RWMutex
	mu   sync.Mutex
	slow map[*context.CancelFunc]bool
}

func (p *Panel) gate(user int64) *gate {
	g, _ := p.gates.LoadOrStore(user, &gate{slow: map[*context.CancelFunc]bool{}})
	return g.(*gate)
}

// lockAccount keeps an account for one change.
func (p *Panel) lockAccount(user int64) func() {
	g := p.gate(user)
	g.mu.Lock()
	for stop := range g.slow {
		(*stop)()
	}
	g.mu.Unlock()
	g.Lock()
	return g.Unlock
}

// copyLock keeps two copies of an account to the same place apart.
func (p *Panel) copyLock(vault, place int64) *sync.Mutex {
	m, _ := p.locks.LoadOrStore([2]int64{vault, place}, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func (p *Panel) lockVault(id int64) func() { return p.lock(-2_000_000_000 - id) }

// save makes a backup of an account at every place given. site 0 means everything. u reads the log.
func (p *Panel) save(ctx context.Context, u *User, user, site int64, kind string, places []Depot, log func(string)) error {
	g := p.gate(user)
	if kind != "plan" {
		g.RLock()
	} else if !g.TryRLock() { // others are waiting behind this account
		if t, err := p.user(ctx, p.DB, user); err == nil {
			if v, err := p.vaultOf(ctx, &t); err == nil {
				p.putOff(ctx, &v, places...)
			}
		}
		return nil
	}
	defer g.RUnlock()
	t, err := p.user(ctx, p.DB, user) // it may have changed while this waited
	if err != nil {
		return err
	}
	v, err := p.vaultOf(ctx, &t)
	if err != nil {
		return err
	}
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
	one := func(pl *Depot) (put bool, err error) {
		m := p.copyLock(v.ID, pl.ID)
		if kind != "plan" {
			m.Lock()
		} else if !m.TryLock() {
			return true, nil
		}
		defer m.Unlock()
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		if pl.Guard {
			g.mu.Lock()
			g.slow[&stop] = true
			g.mu.Unlock()
			defer func() {
				g.mu.Lock()
				delete(g.slow, &stop)
				g.mu.Unlock()
			}()
		}
		r, err := p.repo(u, &v, pl)
		if err != nil {
			return false, err
		}
		var s engine.Snap
		if err = c.Call(ctx, "vault.save", map[string]any{"place": r.Place, "name": r.Name, "secret": r.Secret, "parcel": parcel, "tags": []string{tag}, "home": home, "leave": leave, "count": tag, "keep": pl.keep(&t, &plan, kind == "hand")}, &s, log); err == nil {
			log("✓ " + size(s.Size) + " (+" + size(s.Added) + ")")
			err = p.lookAgain(ctx, u, &v, pl)
		}
		return err != nil && ctx.Err() != nil, err
	}
	var bad error
	for _, pl := range places {
		log("› " + pl.titleFor(u))
		put, err := one(&pl)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if put {
			log("  " + core.T("Something else is going on with this account. The copy is made a little later.", "Bu hesapta başka bir işlem sürüyor. Kopya biraz sonra alınacak.").In(u.Locale))
			p.putOff(ctx, &v, pl)
			continue
		}
		if kind != "move" {
			p.noteCopy(ctx, &v, &pl, err)
		}
		if err != nil {
			log("! " + core.AsError(err).Msg.In(u.Locale))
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
func (p *Panel) lookAgain(ctx context.Context, u *User, v *Vault, pl *Depot) error {
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return err
	}
	r, err := p.repo(u, v, pl)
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
	places, err := p.seenFor(ctx, u, &v)
	if err != nil {
		return err
	}
	for _, pl := range places {
		if !pl.Off {
			err = errors.Join(err, p.lookAgain(ctx, u, &v, &pl))
		}
	}
	return err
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
	if site == 0 {
		if u.only("") != "" {
			return 0, ErrPart
		}
		title = core.Tf("Back up %s", "%s yedekleniyor", t.Account)
		if t.ID != u.ID {
			link += "?user=" + itoa(t.ID)
		}
	}
	places, err := p.depotsOf(ctx, &t)
	if err != nil {
		return 0, err
	}
	if places = slices.DeleteFunc(places, func(pl Depot) bool { return !pl.takes(&t) }); len(places) == 0 {
		return 0, errNoBackups
	}
	if _, busy := p.byHand.LoadOrStore(t.ID, true); busy {
		return 0, core.Conflict(core.T("A backup of this account is already being made.", "Bu hesabın yedeği zaten alınıyor."))
	}
	p.Audit(ctx, u, "backup.make", title.EN[len("Back up "):])
	id, err := p.start(ctx, u, title, link, 24*time.Hour, func(ctx context.Context, log func(string)) error {
		defer p.byHand.Delete(t.ID)
		return p.save(ctx, u, t.ID, site, "hand", places, log)
	})
	if err != nil {
		p.byHand.Delete(t.ID)
	}
	return id, err
}

// source finds a backup u may use: of an account u looks after, at a place within reach.
func (p *Panel) source(ctx context.Context, u *User, vault, place int64, id string) (v Vault, s Snap, src engine.Source, title string, err error) {
	if v, err = p.Vault(ctx, u, vault); err != nil {
		return
	}
	places, err := p.seenFor(ctx, u, &v)
	if err != nil {
		return
	}
	i := slices.IndexFunc(places, func(pl Depot) bool { return pl.ID == place })
	if i < 0 {
		err = core.ErrNotFound
		return
	}
	if s, err = scanSnap(p.DB.QueryRowContext(ctx, snapCols+`vault = ? AND place = ? AND id = ?`, v.ID, place, id).Scan); err != nil {
		return
	}
	src.Snap, title = s.ID, places[i].titleFor(u)
	src.Repo, err = p.repo(u, &v, &places[i])
	return
}

// mayRead tells whether somebody of a team may read this place in a backup. A backup of the whole account is nothing for
// somebody who looks after single websites. The passwords and keys in meta are for those who may do everything anyway.
func (u *User) mayRead(s *Snap, at string) error {
	if u.Mate == nil {
		return nil
	}
	top, _, _ := strings.Cut(at, "/")
	ok := top == "home" || strings.HasPrefix(at, "meta/databases/") || top == "mail" && u.May(PartMail) || u.Everything()
	if u.only("") != "" {
		ok = ok && s.Site != 0 && u.sees(s.Site)
	}
	if !ok {
		return ErrPart
	}
	return nil
}

// mayBring asks the same for what comes back.
func (u *User) mayBring(s *Snap, k *Pick) error {
	if u.Mate == nil {
		return nil
	}
	ok := (!k.All || u.Everything() || s.Site != 0) && (len(k.Boxes) == 0 || u.May(PartMail)) && (len(k.Zones) == 0 || u.May(PartDNS)) && (!k.Settings || u.May(PartSites))
	if u.only("") != "" {
		if s.Site != 0 {
			ok = ok && u.sees(s.Site)
		} else {
			ok = ok && !k.All && len(k.Files) == 0 && !slices.ContainsFunc(k.Databases, func(n string) bool { return n != "site" })
		}
		ok = ok && !slices.ContainsFunc(k.Sites, func(id int64) bool { return !u.sees(id) })
	}
	if !ok {
		return ErrPart
	}
	return nil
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
	if in.Vault, in.Snap, src, in.Place, err = p.source(ctx, u, vault, place, id); err != nil {
		return in, err
	}
	if err := u.mayRead(&in.Snap, "home"); err != nil {
		return in, err
	}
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
		for i := range in.Parcel.Sites {
			in.Parcel.Sites[i].Hook = ""
			in.Parcel.Sites[i].Site = u.Show(Site{Site: in.Parcel.Sites[i].Site}).Site
		}
		for i := range in.Parcel.Mail {
			if s := in.Parcel.Mail[i].Settings; s != nil {
				s.Ways.Out.Password = ""
			}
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
	v, s, src, _, err := p.source(ctx, u, vault, place, id)
	if err != nil {
		return nil, "", err
	}
	if at, err = core.Rel("path", at); err != nil {
		return nil, "", err
	}
	if err := u.mayRead(&s, at); err != nil {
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
	v, s, src, _, err := p.source(ctx, u, vault, place, id)
	if err != nil {
		return err
	}
	if err := u.mayRead(&s, "home"); err != nil {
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
		return p.eraseVault(ctx, u, &v, log)
	})
}

func (p *Panel) eraseVault(ctx context.Context, u *User, v *Vault, log func(string)) error {
	defer p.lockVault(v.ID)()
	places, err := p.seenFor(ctx, u, v)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return err
	}
	for _, pl := range places {
		log("› " + pl.titleFor(u))
		r, err := p.repo(u, v, &pl)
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

// nightly makes the backups that are due, and tries again what failed. What goes to the places of the administrators runs
// server by server, one account after the other. What goes to other people's own places runs beside it, a few at a time:
// nobody else has to wait when such a place is slow.
func (p *Panel) nightly(ctx context.Context) {
	p.savePanel(ctx)
	type due struct {
		t      User
		places []Depot
	}
	const own = 1
	var open [2]bool
	for i := range open {
		if open[i] = p.saving[i].TryLock(); open[i] {
			defer func() {
				if open[i] {
					p.saving[i].Unlock()
				}
			}()
		}
	}
	people, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE suspended = 0 AND (EXISTS (SELECT 1 FROM sites WHERE user = users.id) OR EXISTS (SELECT 1 FROM mail_domains WHERE user = users.id)
		OR EXISTS (SELECT 1 FROM zones WHERE user = users.id) OR EXISTS (SELECT 1 FROM databases WHERE user = users.id)) ORDER BY server, id`)
	if err != nil {
		return
	}
	work, turn := [2]map[int64][]due{{}, {}}, int64(0)
	for _, t := range people {
		v, err := p.vaultOf(ctx, &t)
		if err != nil {
			continue
		}
		b, err := p.PlanOf(ctx, &t)
		if err != nil {
			continue
		}
		places, err := p.depotsOf(ctx, &t)
		if err != nil {
			continue
		}
		type mark struct{ place, last, next int64 }
		marks := must(store.Query(ctx, p.DB, func(scan func(...any) error) (m mark, err error) { return m, scan(&m.place, &m.last, &m.next) }, `SELECT place, last, next FROM copies WHERE vault = ?`, v.ID))
		d := [2]due{{t: t}, {t: t}}
		for _, pl := range places {
			i := 0
			if pl.Guard {
				i = own
			}
			if !open[i] || !pl.takes(&t) {
				continue
			}
			m := mark{}
			if k := slices.IndexFunc(marks, func(m mark) bool { return m.place == pl.ID }); k >= 0 {
				m = marks[k]
			}
			again, planned := m.next > 0 && m.next <= p.now(), false
			if when := pl.when(&b); when != "" {
				if c, err := core.ParseCron(when); err == nil {
					next := c.Next(time.Unix(cmp.Or(m.last, max(v.Last, pl.created)), 0))
					planned = !next.IsZero() && !next.After(p.Now())
				}
			}
			if planned {
				if _, err := p.DB.ExecContext(ctx, `INSERT INTO copies (vault, place, last) VALUES (?1,?2,?3) ON CONFLICT (vault, place) DO UPDATE SET last = ?3`, v.ID, pl.ID, p.now()); err != nil {
					continue
				}
			}
			if planned || again {
				d[i].places = append(d[i].places, pl)
			}
		}
		for i := range d {
			if len(d[i].places) > 0 {
				key := t.Server
				if i == own {
					key, turn = turn%4, turn+1
				}
				work[i][key] = append(work[i][key], d[i])
			}
		}
	}
	root, err := p.Root(ctx)
	if err != nil {
		return
	}
	for i, title := range []core.Text{core.T("Planned backups", "Planlı yedekler"), core.T("Planned backups at people's own places", "Kişilerin kendi yerlerine planlı yedekler")} {
		if len(work[i]) == 0 {
			continue
		}
		if _, err = p.start(ctx, root, title, "/backups", 20*time.Hour, func(ctx context.Context, log func(string)) error {
			defer p.saving[i].Unlock()
			var wg sync.WaitGroup
			var mu sync.Mutex
			var bad error
			for _, list := range work[i] {
				wg.Go(func() {
					for _, d := range list {
						say := func(l string) { log(d.t.Account + ": " + strings.TrimSpace(l)) }
						if err := p.save(ctx, root, d.t.ID, 0, "plan", d.places, say); err != nil {
							mu.Lock()
							bad = err
							mu.Unlock()
						}
					}
				})
			}
			wg.Wait()
			return bad
		}); err == nil {
			open[i] = false // the task gives it back
		}
	}
}
