package panel

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// Depot is somewhere backups go. The first one is the server an account lives on. A place belongs to one person or to the
// administrators; who is above others can share it with them.
type Depot struct {
	ID     int64   `json:"id"`
	Owner  int64   `json:"owner,omitempty"` // 0: the administrators
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`             // local, s3, sftp, webdav, azure or google
	Off    bool    `json:"off"`              // nothing new goes there
	Shared string  `json:"shared,omitempty"` // with the accounts below the owner: none, all or some
	With   []int64 `json:"with,omitempty"`   // these ones
	When   string  `json:"when"`             // "" goes with the other backups of an account, "never" only by hand
	Keep   int     `json:"keep"`             // 0 as many as of the other backups
	Mine   bool    `json:"mine"`             // who looks at it may change it
	Over   bool    `json:"over,omitempty"`   // more than the package allows: nothing new goes there
	engine.Place

	created int64
}

// Title is for the one it belongs to.
func (pl Depot) Title(locale string) string {
	if pl.Name != "" {
		return pl.Name
	}
	if pl.ID == 1 {
		return core.T("This server", "Bu sunucu").In(locale)
	}
	return map[string]string{"local": pl.Path, "s3": "S3 " + pl.Bucket, "sftp": "SFTP " + pl.Host, "webdav": "WebDAV " + pl.Endpoint, "azure": "Azure " + pl.Bucket, "google": "Google " + pl.Bucket}[pl.Kind]
}

func (pl *Depot) belongsTo(u *User) bool {
	return pl.Owner == u.ID || pl.Owner == 0 && u.Role == Admin
}

// serves says whether an account has this place, because it is its own or somebody above shares it.
func (pl *Depot) serves(t *User) bool {
	switch {
	case pl.belongsTo(t):
		return true
	case pl.Owner != 0 && pl.Owner != t.Parent:
		return false
	case pl.Shared == "all":
		return true
	}
	// What a reseller gets from the administrators is for the own customers too.
	return pl.Shared == "some" && (slices.Contains(pl.With, t.ID) || pl.Owner == 0 && t.Parent != 0 && slices.Contains(pl.With, t.Parent))
}

// takes says whether new backups of an account go there.
func (pl *Depot) takes(t *User) bool {
	return !pl.Off && !pl.Over && (pl.Owner == t.ID || t.Limits.Backups != 0)
}

// when and most are what holds for an account at this place. b is the plan of its other backups.
func (pl *Depot) when(b *BackupPlan) string {
	switch pl.When {
	case "":
		return b.When
	case "never":
		return ""
	}
	return pl.When
}

func (pl *Depot) keep(t *User, b *BackupPlan, byHand bool) int {
	most := b.Most
	if pl.Owner == t.ID {
		most = mostKept // it is their own room
	}
	if byHand {
		return most
	}
	return min(cmp.Or(pl.Keep, b.Keep, 7), most)
}

// seenBy is what somebody may know about a place. Nobody gets a password or a key back, and whom it does not belong to
// sees only its name.
func (pl Depot) seenBy(u *User) Depot {
	pl.Password, pl.Key, pl.Guard, pl.Quiet = "", "", false, false
	if pl.Mine = pl.belongsTo(u); pl.Mine {
		return pl
	}
	out := Depot{ID: pl.ID, Name: pl.Name, Off: pl.Off || pl.Over}
	switch {
	case pl.ID == 1:
		out.Kind, out.Name = "local", pl.Title(u.Locale)
	case pl.Name != "":
	case u.Staff() && pl.Owner != 0:
		out.Name = core.T("A place of the customer", "Müşterinin kendi yeri").In(u.Locale)
	default:
		out.Name = core.T("Storage of your provider", "Barındırma firmanızın deposu").In(u.Locale)
	}
	return out
}

func (pl *Depot) titleFor(u *User) string {
	x := pl.seenBy(u)
	return x.Title(u.Locale)
}

func scopeDepot(id int64) string { return "place:" + itoa(id) }

func (p *Panel) scanDepot(scan func(...any) error) (pl Depot, err error) {
	var spec, with, limits string
	var before int
	if err = scan(&pl.ID, &pl.Owner, &pl.Name, &pl.Kind, &spec, &pl.Off, &pl.Shared, &pl.When, &pl.Keep, &pl.created, &with, &limits, &before); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return pl, err
	}
	if spec != "" {
		plain, err := p.Box.Open(scopeDepot(pl.ID), spec)
		if err != nil {
			return pl, err
		}
		if err := json.Unmarshal([]byte(plain), &pl.Place); err != nil {
			return pl, err
		}
	}
	for id := range strings.SplitSeq(with, ",") {
		if id != "" {
			pl.With = append(pl.With, atoi(id))
		}
	}
	if limits != "" {
		var l core.Limits
		if err := readLimits(limits, &l); err != nil {
			return pl, err
		}
		pl.Over = l.Targets >= 0 && before >= l.Targets
	}
	pl.Place.Kind, pl.Guard, pl.Quiet = pl.Kind, pl.Owner != 0, false
	return pl, nil
}

const depotCols = `SELECT l.id, COALESCE(l.owner, 0), l.name, l.kind, l.spec, l.off, l.shared, l.whenever, l.keep, l.created, COALESCE((SELECT string_agg(CAST(user AS TEXT), ',') FROM depot_shares WHERE place = l.id), ''),
	COALESCE((SELECT limits FROM users WHERE id = l.owner), ''), (SELECT count(*) FROM depots o WHERE o.owner = l.owner AND o.id < l.id) FROM depots l WHERE `

// All of these come with their passwords, so they stay inside the panel. places are those of one owner.
func (p *Panel) depots(ctx context.Context, u *User) ([]Depot, error) {
	if u.Role == Admin {
		return store.Query(ctx, p.DB, p.scanDepot, depotCols+`l.owner IS NULL ORDER BY l.id`)
	}
	return store.Query(ctx, p.DB, p.scanDepot, depotCols+`l.owner = ? ORDER BY l.id`, u.ID)
}

// openDepots are where the backups of the panel itself go.
func (p *Panel) openDepots(ctx context.Context) ([]Depot, error) {
	all, err := p.depots(ctx, &User{Role: Admin})
	return slices.DeleteFunc(all, func(pl Depot) bool { return pl.Off }), err
}

// far tells whether something of the administrators leaves this server.
func (p *Panel) far(ctx context.Context) bool {
	all, err := p.openDepots(ctx)
	return err != nil || slices.ContainsFunc(all, func(pl Depot) bool { return pl.Kind != "local" })
}

// ownDepot finds a place that u may change.
func (p *Panel) ownDepot(ctx context.Context, u *User, id int64) (Depot, error) {
	pl, err := p.scanDepot(p.DB.QueryRowContext(ctx, depotCols+`l.id = ?`, id).Scan)
	if err == nil && !pl.belongsTo(u) {
		return Depot{}, core.ErrNotFound
	}
	return pl, err
}

// depotsOf are those an account can use.
func (p *Panel) depotsOf(ctx context.Context, t *User) ([]Depot, error) {
	all, err := store.Query(ctx, p.DB, p.scanDepot, depotCols+`l.owner IS NULL OR l.owner IN (?, ?) ORDER BY l.id`, t.ID, t.Parent)
	return slices.DeleteFunc(all, func(pl Depot) bool { return !pl.serves(t) }), err
}

// seenFor are the places where u may see and use the backups of a vault: those the account has, and those of u where
// something of the account may still lie. When the account is gone, what was above it counts.
func (p *Panel) seenFor(ctx context.Context, u *User, v *Vault) ([]Depot, error) {
	t := User{Parent: v.Parent}
	if v.User != 0 {
		var err error
		if t, err = p.user(ctx, p.DB, v.User); err != nil {
			return nil, err
		}
	}
	all, err := store.Query(ctx, p.DB, p.scanDepot, depotCols+`l.owner IS NULL OR l.owner IN (?, ?) ORDER BY l.id`, t.ID, t.Parent)
	return slices.DeleteFunc(all, func(pl Depot) bool { return t.ID != 0 && !pl.serves(&t) && !pl.belongsTo(u) }), err
}

// Places lists where backups of a vault can lie, as u may see them.
func (p *Panel) Depots(ctx context.Context, u *User, v *Vault) ([]Depot, error) {
	all, err := p.seenFor(ctx, u, v)
	for i := range all {
		all[i] = all[i].seenBy(u)
	}
	return all, err
}

// MyDepots lists the places of u, and the others u can use.
func (p *Panel) MyDepots(ctx context.Context, u *User) (own, others []Depot, err error) {
	if own, err = p.depots(ctx, u); err != nil {
		return nil, nil, err
	}
	all, err := p.depotsOf(ctx, u)
	others = []Depot{}
	for _, pl := range all {
		if !pl.belongsTo(u) {
			others = append(others, pl.seenBy(u))
		}
	}
	for i := range own {
		own[i] = own[i].seenBy(u)
	}
	return own, others, err
}

// Below lists with whom u can share a place.
func (p *Panel) Below(ctx context.Context, u *User) ([]User, error) {
	if !u.Staff() {
		return []User{}, nil
	}
	if u.Role == Admin {
		return p.People(ctx, u, Reseller)
	}
	return p.People(ctx, u, Customer)
}

var errNoTargets = core.Conflict(core.T("The package of this account has no backup places of its own.", "Bu hesabın paketinde kendi yedek yeri yok."))

var ruleDepot = auth.Rule{Name: "place", Free: 10, First: 20 * time.Second, Max: 15 * time.Minute, Forget: time.Hour}

// SaveDepot keeps a place once a tiny backup has gone there and back.
func (p *Panel) SaveDepot(ctx context.Context, u *User, in Depot) (id int64, print string, err error) {
	if u.Role == Admin { // the panel itself goes to these places, with everything it knows
		if err := byHand(u); err != nil {
			return 0, "", err
		}
	}
	if in.Name, err = core.Line("name", in.Name, 100); err != nil {
		return 0, "", err
	}
	var old Depot
	if in.ID != 0 {
		if old, err = p.ownDepot(ctx, u, in.ID); err != nil {
			return 0, "", err
		}
		if in.Kind = old.Kind; in.ID == 1 {
			in.Place = old.Place
		}
		if in.Password == "" && in.Key == "" {
			// Somebody else may be looking through the eyes of the owner. The keys must not follow them to another address.
			if in.Host != old.Host || in.Endpoint != old.Endpoint {
				if old.Password != "" || old.Key != "" {
					return 0, "", core.Bad("password", core.T("The address is another one, so write the password or key again.", "Adres değişti, bu yüzden parolayı ya da anahtarı yeniden yazın."))
				}
			}
			in.Password, in.Key = old.Password, old.Key
		}
	}
	in.HostKey = ""
	if in.Host == old.Host {
		in.HostKey = old.HostKey
	}
	in.Owner = u.ID
	if u.Role == Admin {
		in.Owner = 0
	}
	in.Place.Kind, in.Guard, in.Quiet = in.Kind, in.Owner != 0, false
	if err := in.Place.Check(); err != nil {
		return 0, "", err
	}
	if err := p.cleanSharing(ctx, u, &in, &old); err != nil {
		return 0, "", err
	}
	if in.When != "never" {
		if in.When, err = cleanWhen(in.When); err != nil {
			return 0, "", err
		}
	}
	if in.Keep < 0 || in.Keep > mostKept {
		return 0, "", core.Bad("keep", core.Tf("Keep 1 to %d backups.", "1 ile %d arasında yedek saklayın.", mostKept))
	}
	if in.ID == 0 && in.Owner != 0 {
		if u.Limits.Targets == 0 {
			return 0, "", errNoTargets
		}
		if err := p.room(ctx, u, "targets"); err != nil {
			return 0, "", err
		}
	}
	if in.ID != 1 && !in.Off {
		if print, err = p.testDepot(ctx, u, &in); err != nil {
			return 0, "", err
		}
	}
	if in.Off && in.Owner == 0 {
		var others int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM depots WHERE owner IS NULL AND off = 0 AND id <> ?`, in.ID).Scan(&others); err != nil || others == 0 {
			return 0, "", errors.Join(err, core.Conflict(core.T("At least one place has to be on.", "En az bir yer açık olmalı.")))
		}
	}
	spec := in.Place
	spec.Guard = false // that follows from the owner
	raw, err := json.Marshal(spec)
	if err != nil {
		return 0, "", err
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if in.ID == 0 {
			var owner any
			if in.Owner != 0 {
				owner = in.Owner
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO depots (owner, kind, created) VALUES (?,?,?)`, owner, in.Kind, p.now())
			if err != nil {
				return err
			}
			if in.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE depots SET name = ?, off = ?, shared = ?, whenever = ?, keep = ?, spec = ? WHERE id = ?`, in.Name, in.Off, in.Shared, in.When, in.Keep, p.Box.Seal(scopeDepot(in.ID), string(raw)), in.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM depot_shares WHERE place = ?`, in.ID); err != nil {
			return err
		}
		for _, id := range in.With {
			if _, err := tx.ExecContext(ctx, `INSERT INTO depot_shares (place, user) VALUES (?,?) ON CONFLICT DO NOTHING`, in.ID, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE copies SET next = CASE WHEN ?1 THEN 0 ELSE ?2 END WHERE place = ?3 AND error <> ''`, in.Off, p.now(), in.ID)
		return err
	})
	if err == nil {
		p.Audit(ctx, u, "backup.place", cmp.Or(in.Name, in.Kind))
	}
	return in.ID, print, err
}

// cleanSharing checks with whom a place is shared. Nobody shares with somebody who is not below them.
func (p *Panel) cleanSharing(ctx context.Context, u *User, in, old *Depot) error {
	if in.Shared == "" {
		if in.Shared, in.With = old.Shared, old.With; in.Shared == "" {
			in.Shared = "none"
			if u.Role == Admin {
				in.Shared = "all"
			}
		}
	}
	if in.ID == 1 {
		in.Shared = "all"
	}
	switch {
	case in.Shared == "none" || in.Shared == "all" && u.Staff():
		in.With = nil
		return nil
	case in.Shared != "some" || !u.Staff():
		return core.ErrDenied
	}
	below, err := p.Below(ctx, u)
	if err != nil {
		return err
	}
	if len(in.With) == 0 {
		return core.Bad("with", core.T("Choose at least one account.", "En az bir hesap seçin."))
	}
	for _, id := range in.With {
		if !slices.ContainsFunc(below, func(x User) bool { return x.ID == id }) {
			return core.ErrNotFound
		}
	}
	return nil
}

// TestDepot tries a place that is already there.
func (p *Panel) TestDepot(ctx context.Context, u *User, id int64) error {
	pl, err := p.ownDepot(ctx, u, id)
	if err != nil {
		return err
	}
	_, err = p.testDepot(ctx, u, &pl)
	return err
}

// testDepot lets every server try a place that sends backups there, because each of them does it itself. It learns the
// key of an SFTP server that is new.
func (p *Panel) testDepot(ctx context.Context, u *User, pl *Depot) (print string, err error) {
	from := []int64(nil)
	if pl.Owner != 0 {
		if wait := p.limit.Take(ruleDepot, itoa(u.ID)); wait > 0 {
			return "", tooMany(wait)
		}
		if from, err = store.Query(ctx, p.DB, func(scan func(...any) error) (id int64, err error) { return id, scan(&id) }, `SELECT DISTINCT server FROM users WHERE id = ?1 OR parent = ?1`, pl.Owner); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	servers, err := p.Servers(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range servers {
		if !s.Joined || pl.Owner != 0 && !slices.Contains(from, s.ID) {
			continue
		}
		c, err := p.Engine(ctx, s.ID)
		if err != nil {
			return "", err
		}
		secret, err := p.checkSecret(ctx)
		if err != nil {
			return "", err
		}
		var out struct {
			HostKey string `json:"host_key"`
			Print   string `json:"print"`
		}
		if err := c.Call(ctx, "vault.test", engine.Repo{Place: pl.Place, Name: "check-" + itoa(s.ID), Secret: secret}, &out, nil); err != nil {
			if len(servers) > 1 && s.Name != "" && u.Role == Admin {
				e := *core.AsError(err)
				e.Msg = core.Text{EN: s.Name + ": " + e.Msg.EN, TR: s.Name + ": " + e.Msg.TR}
				return "", &e
			}
			return "", err
		}
		pl.HostKey, print = out.HostKey, out.Print
	}
	return print, nil
}

// checkSecret is the password of the tiny collection the test writes. It stays the same, or a second test would fail.
func (p *Panel) checkSecret(ctx context.Context) (string, error) {
	defer p.lock(-3_000_000_000)() // two places tried at once must not make two passwords
	if raw := p.Setting(ctx, "backup:check"); raw != "" {
		return p.Box.Open("backup:check", raw)
	}
	s := core.Secret(32)
	return s, p.SetSetting(ctx, "backup:check", p.Box.Seal("backup:check", s))
}

// RemoveDepot forgets a place. What lies there stays there.
func (p *Panel) RemoveDepot(ctx context.Context, u *User, id int64) error {
	if id == 1 {
		return core.ErrDenied
	}
	pl, err := p.ownDepot(ctx, u, id)
	if err != nil {
		return err
	}
	res, err := p.DB.ExecContext(ctx, `DELETE FROM depots WHERE id = ? AND (owner IS NOT NULL OR off = 1 OR (SELECT count(*) FROM depots WHERE owner IS NULL AND off = 0) > 1)`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.Conflict(core.T("At least one place has to be on.", "En az bir yer açık olmalı."))
	}
	p.Audit(ctx, u, "backup.place_remove", cmp.Or(pl.Name, pl.Kind))
	return nil
}

// When and how many

// BackupPlan says when an account is backed up and how many backups stay.
type BackupPlan struct {
	When string `json:"when" form:"when"` // like a scheduled job: "0 3 * * *"
	Keep int    `json:"keep" form:"keep"`
	Own  bool   `json:"own" form:"-"`  // the account chose it itself
	Most int    `json:"most" form:"-"` // what the package allows
	Next int64  `json:"next" form:"-"`
}

const mostKept = 365

func cleanWhen(when string) (string, error) {
	when = strings.Join(strings.Fields(when), " ")
	if when == "" {
		return "", nil
	}
	c, err := core.ParseCron(when)
	if err != nil {
		return "", core.Bad("when", core.AsError(err).Msg)
	}
	at := c.Next(time.Now())
	for i := 0; i < 30 && !at.IsZero(); i++ {
		next := c.Next(at)
		if !next.IsZero() && next.Sub(at) < time.Hour {
			return "", core.Bad("when", core.T("Leave at least an hour between two backups.", "İki yedek arasında en az bir saat bırakın."))
		}
		at = next
	}
	return when, nil
}

func cleanPlan(b *BackupPlan) (err error) {
	if b.When, err = cleanWhen(b.When); err != nil {
		return err
	}
	if b.Keep < 1 || b.Keep > mostKept {
		return core.Bad("keep", core.Tf("Keep 1 to %d backups.", "1 ile %d arasında yedek saklayın.", mostKept))
	}
	return nil
}

// StandardPlan is what holds for everybody who chose nothing. An empty When means no backups by themselves.
func (p *Panel) StandardPlan(ctx context.Context) BackupPlan {
	b := BackupPlan{When: "0 3 * * *", Keep: 7}
	_ = json.Unmarshal([]byte(p.Setting(ctx, "backup:plan")), &b)
	return b
}

func (p *Panel) SetStandardPlan(ctx context.Context, u *User, b BackupPlan) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	if err := cleanPlan(&b); err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]any{"when": b.When, "keep": b.Keep})
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "backup.plan", b.When)
	return p.SetSetting(ctx, "backup:plan", string(raw))
}

// PlanOf is the plan of one account.
func (p *Panel) PlanOf(ctx context.Context, t *User) (BackupPlan, error) {
	b := p.StandardPlan(ctx)
	err := p.DB.QueryRowContext(ctx, `SELECT whenever, keep FROM backup_plans WHERE user = ?`, t.ID).Scan(&b.When, &b.Keep)
	if b.Own = err == nil; errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	b.Most = t.Limits.Backups
	if b.Most < 0 {
		b.Most = mostKept
	}
	if b.Keep = min(b.Keep, b.Most); b.Keep > 0 && b.When != "" {
		if c, err := core.ParseCron(b.When); err == nil {
			b.Next = c.Next(p.Now()).Unix()
		}
	}
	return b, err
}

// SetPlan lets an account choose. standard goes back to what holds for everybody.
func (p *Panel) SetPlan(ctx context.Context, u *User, user int64, b BackupPlan, standard bool) error {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "backup.plan", t.Account)
	if standard {
		_, err := p.DB.ExecContext(ctx, `DELETE FROM backup_plans WHERE user = ?`, t.ID)
		return err
	}
	if err := cleanPlan(&b); err != nil {
		return err
	}
	if t.Limits.Backups >= 0 && b.Keep > t.Limits.Backups {
		return core.Bad("keep", core.Tf("The package allows %d backups.", "Paket %d yedeğe izin veriyor.", t.Limits.Backups))
	}
	_, err = p.DB.ExecContext(ctx, `INSERT INTO backup_plans (user, whenever, keep) VALUES (?1,?2,?3) ON CONFLICT (user) DO UPDATE SET whenever = ?2, keep = ?3`, t.ID, b.When, b.Keep)
	return err
}
