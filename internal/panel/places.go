package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// Place is somewhere the backups of all accounts go. The first one is the server an account lives on.
type Place struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // local, s3, sftp or webdav
	Off  bool   `json:"off"`  // nothing new goes there
	engine.Place
}

func (pl Place) Title(locale string) string {
	if pl.Name != "" {
		return pl.Name
	}
	if pl.ID == 1 {
		return core.T("This server", "Bu sunucu").In(locale)
	}
	return map[string]string{"local": pl.Path, "s3": "S3 " + pl.Bucket, "sftp": "SFTP " + pl.Host, "webdav": "WebDAV " + pl.Endpoint}[pl.Kind]
}

func scopePlace(id int64) string { return "place:" + itoa(id) }

func (p *Panel) scanPlace(scan func(...any) error) (pl Place, err error) {
	var spec string
	if err = scan(&pl.ID, &pl.Name, &pl.Kind, &spec, &pl.Off); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return pl, err
	}
	if spec != "" {
		plain, err := p.Box.Open(scopePlace(pl.ID), spec)
		if err != nil {
			return pl, err
		}
		if err := json.Unmarshal([]byte(plain), &pl.Place); err != nil {
			return pl, err
		}
	}
	pl.Place.Kind = pl.Kind
	return pl, nil
}

const placeCols = `SELECT id, name, kind, spec, off FROM places `

// places lists them with their passwords, so it stays inside the panel.
func (p *Panel) places(ctx context.Context) ([]Place, error) {
	return store.Query(ctx, p.DB, p.scanPlace, placeCols+`ORDER BY id`)
}

func (p *Panel) place(ctx context.Context, id int64) (Place, error) {
	return p.scanPlace(p.DB.QueryRowContext(ctx, placeCols+`WHERE id = ?`, id).Scan)
}

// Places lists where backups go. Only administrators see more than names, and nobody sees a password.
func (p *Panel) Places(ctx context.Context, u *User) ([]Place, error) {
	all, err := p.places(ctx)
	for i := range all {
		all[i].Password, all[i].Key = "", ""
		if u.Role != Admin {
			all[i].Name = all[i].Title(u.Locale)
			all[i].Place = engine.Place{Kind: all[i].Kind}
		}
	}
	return all, err
}

// SavePlace keeps a place once a tiny backup has gone there and back.
func (p *Panel) SavePlace(ctx context.Context, u *User, in Place) (print string, err error) {
	if u.Role != Admin {
		return "", core.ErrDenied
	}
	if in.Name, err = core.Line("name", in.Name, 100); err != nil {
		return "", err
	}
	in.Place.Kind = in.Kind
	if in.ID != 0 {
		old, err := p.place(ctx, in.ID)
		if err != nil {
			return "", err
		}
		if in.Kind = old.Kind; in.ID == 1 {
			in.Place = old.Place
		}
		in.Place.Kind = in.Kind
		if in.Password == "" && in.Key == "" {
			in.Password, in.Key = old.Password, old.Key
		}
		if in.Host == old.Host {
			in.HostKey = old.HostKey
		}
	} else if in.HostKey != "" {
		return "", core.ErrDenied
	}
	if err := in.Place.Check(); err != nil {
		return "", err
	}
	if in.ID != 1 && !in.Off {
		if print, err = p.testPlace(ctx, &in); err != nil {
			return "", err
		}
	}
	if in.Off {
		var others int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM places WHERE off = 0 AND id <> ?`, in.ID).Scan(&others); err != nil || others == 0 {
			return "", errors.Join(err, core.Conflict(core.T("At least one place has to be on.", "En az bir yer açık olmalı.")))
		}
	}
	raw, err := json.Marshal(in.Place)
	if err != nil {
		return "", err
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if in.ID == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO places (name, kind, created) VALUES (?,?,?)`, in.Name, in.Kind, p.now())
			if err != nil {
				return err
			}
			if in.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE places SET name = ?, off = ?, spec = ? WHERE id = ?`, in.Name, in.Off, p.Box.Seal(scopePlace(in.ID), string(raw)), in.ID)
		return err
	})
	if err == nil {
		_, err = p.DB.ExecContext(ctx, `UPDATE copies SET next = CASE WHEN ?1 THEN 0 ELSE ?2 END WHERE place = ?3 AND error <> ''`, in.Off, p.now(), in.ID)
		p.Audit(ctx, u, "backup.place", in.Title("en"))
	}
	return print, err
}

// TestPlace tries a place that is already there.
func (p *Panel) TestPlace(ctx context.Context, u *User, id int64) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	pl, err := p.place(ctx, id)
	if err != nil {
		return err
	}
	_, err = p.testPlace(ctx, &pl)
	return err
}

// testPlace lets every server try a place, because each of them sends its backups itself. It learns the key of an SFTP
// server that is new.
func (p *Panel) testPlace(ctx context.Context, pl *Place) (print string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	servers, err := p.Servers(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range servers {
		if !s.Joined {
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
			if len(servers) > 1 && s.Name != "" {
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
	if raw := p.Setting(ctx, "backup:check"); raw != "" {
		return p.Box.Open("backup:check", raw)
	}
	s := core.Secret(32)
	return s, p.SetSetting(ctx, "backup:check", p.Box.Seal("backup:check", s))
}

// RemovePlace forgets a place. What lies there stays there.
func (p *Panel) RemovePlace(ctx context.Context, u *User, id int64) error {
	if u.Role != Admin || id == 1 {
		return core.ErrDenied
	}
	pl, err := p.place(ctx, id)
	if err != nil {
		return err
	}
	res, err := p.DB.ExecContext(ctx, `DELETE FROM places WHERE id = ? AND (off = 1 OR (SELECT count(*) FROM places WHERE off = 0) > 1)`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.Conflict(core.T("At least one place has to be on.", "En az bir yer açık olmalı."))
	}
	p.Audit(ctx, u, "backup.place_remove", pl.Title("en"))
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

func cleanPlan(b *BackupPlan) error {
	b.When = strings.Join(strings.Fields(b.When), " ")
	if b.When != "" {
		c, err := core.ParseCron(b.When)
		if err != nil {
			return core.Bad("when", core.AsError(err).Msg)
		}
		at := c.Next(time.Now())
		for i := 0; i < 30 && !at.IsZero(); i++ {
			next := c.Next(at)
			if !next.IsZero() && next.Sub(at) < time.Hour {
				return core.Bad("when", core.T("Leave at least an hour between two backups.", "İki yedek arasında en az bir saat bırakın."))
			}
			at = next
		}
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
