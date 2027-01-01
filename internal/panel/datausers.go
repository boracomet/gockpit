package panel

import (
	"context"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// A database can have more users than the one it was made with: a program for reports that only reads, or a colleague whose
// password can be taken back alone.

// mostDataUsers is how many of them a database can have.
const mostDataUsers = 10

// NewDataUser is one more user of a database.
type NewDataUser struct {
	Name     string `json:"name" form:"name"` // with or without the account in front
	Access   string `json:"access" form:"access"`
	Password string `json:"password" form:"password"`
}

// What a user may do.
const (
	AccessRead = "read"
	AccessAll  = "all"
)

func onlyRead(access string) (bool, error) {
	if access != AccessRead && access != AccessAll {
		return false, core.Bad("access", core.T("Choose whether this user may change something or only read.", "Bu kullanıcı değiştirebilsin mi yoksa yalnızca okusun mu, seçin."))
	}
	return access == AccessRead, nil
}

// withUsers fills in the other users of databases.
func (p *Panel) withUsers(ctx context.Context, all []Database) error {
	for i := range all {
		var err error
		if all[i].Users, err = p.dataUsers(ctx, all[i].ID); err != nil {
			return err
		}
	}
	return nil
}

func (p *Panel) dataUsers(ctx context.Context, id int64) ([]core.DBUser, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (u core.DBUser, err error) { return u, scan(&u.Name, &u.Read) }, `SELECT name, only_read FROM database_users WHERE database = ? ORDER BY name`, id)
}

// dataNameTaken tells whether a user of this name reaches a database already.
func (p *Panel) dataNameTaken(ctx context.Context, server int64, kind, name string) (bool, error) {
	n := 0
	err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM databases WHERE server = ?1 AND engine = ?2 AND login = ?3) + (SELECT count(*) FROM database_users x JOIN databases d ON d.id = x.database WHERE d.server = ?1 AND d.engine = ?2 AND x.name = ?3)`, server, kind, name).Scan(&n)
	return n > 0, err
}

// extraNamed tells whether one of the other users of any database has this name.
func (p *Panel) extraNamed(ctx context.Context, server int64, kind, name string) (bool, error) {
	n := 0
	err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM database_users x JOIN databases d ON d.id = x.database WHERE d.server = ? AND d.engine = ? AND x.name = ?`, server, kind, name).Scan(&n)
	return n > 0, err
}

// dataUser finds one that is there.
func (p *Panel) dataUser(ctx context.Context, u *User, id int64, name string) (d Database, x core.DBUser, account string, err error) {
	if d, account, err = p.Database(ctx, u, id); err != nil {
		return d, x, "", err
	}
	name = account + "_" + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), account+"_")
	i := slices.IndexFunc(d.Users, func(x core.DBUser) bool { return x.Name == name })
	if i < 0 {
		return d, x, "", core.ErrNotFound
	}
	return d, d.Users[i], account, nil
}

type extraCall struct {
	engine.Database
	Read bool
}

func (d Database) extra(account string, x core.DBUser, password string) extraCall {
	w := extraCall{Database: d.wire(account), Read: x.Read}
	w.User, w.Password = x.Name, password
	return w
}

// AddDataUser makes one more user and shows its password once.
func (p *Panel) AddDataUser(ctx context.Context, u *User, id int64, in NewDataUser) (a Access, err error) {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return a, err
	}
	x := core.DBUser{}
	if x.Read, err = onlyRead(in.Access); err != nil {
		return a, err
	}
	x.Name = account + "_" + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(in.Name)), account+"_")
	if x.Name == account+"_" || core.DBName("name", x.Name) != nil || len(x.Name) > 32 {
		return a, core.Bad("name", core.T("Use up to 15 small letters, digits and _.", "En fazla 15 küçük harf, rakam ve _ kullanın."))
	}
	if in.Password == "" {
		in.Password = core.Password()
	} else if err := p.checkPassword(in.Password, "", x.Name); err != nil {
		return a, err
	}
	done, err := p.writing(ctx, d.User)
	if err != nil {
		return a, err
	}
	defer done()
	defer p.turn("datausers:" + itoa(d.User))()
	if now, err := p.dataUsers(ctx, d.ID); err != nil {
		return a, err
	} else if len(now) >= mostDataUsers {
		return a, core.Conflict(core.Tf("A database can have %d more users.", "Bir veritabanının en çok %d ek kullanıcısı olabilir.", mostDataUsers))
	}
	if yes, err := p.dataNameTaken(ctx, d.Server, d.Engine, x.Name); err != nil {
		return a, err
	} else if yes {
		return a, core.Bad("name", core.T("A user of this name is there already. Choose another name.", "Bu adda bir kullanıcı zaten var. Başka bir ad seçin."))
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return a, err
	}
	// Written down first: a user the panel does not know of could never be taken away.
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO database_users (database, name, only_read, created) VALUES (?,?,?,?)`, d.ID, x.Name, x.Read, p.now()); err != nil {
		return a, err
	}
	if err := c.Call(ctx, "db.extra", d.extra(account, x, in.Password), nil, nil); err != nil {
		ctx := context.WithoutCancel(ctx)
		w := d.wire(account)
		w.User = x.Name
		if c.Call(ctx, "db.extra.drop", w, nil, nil) == nil {
			_, _ = p.DB.ExecContext(ctx, `DELETE FROM database_users WHERE database = ? AND name = ?`, d.ID, x.Name)
		}
		return a, err
	}
	p.Audit(ctx, u, "db.user.add", d.Name+" "+x.Name)
	kind := core.DBKindOf(d.Engine)
	a = Access{ID: d.ID, Engine: d.Engine, Host: kind.Host, Port: kind.Port, Name: d.Name, Login: x.Name, Password: in.Password}
	a.URL = a.address()
	return a, nil
}

// SetDataUser changes what a user may do.
func (p *Panel) SetDataUser(ctx context.Context, u *User, id int64, name, access string) error {
	d, x, account, err := p.dataUser(ctx, u, id, name)
	if err != nil {
		return err
	}
	if x.Read, err = onlyRead(access); err != nil {
		return err
	}
	done, err := p.writing(ctx, d.User)
	if err != nil {
		return err
	}
	defer done()
	defer p.turn("datausers:" + itoa(d.User))()
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "db.extra", d.extra(account, x, ""), nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "db.user.set", d.Name+" "+x.Name+" "+access)
	_, err = p.DB.ExecContext(ctx, `UPDATE database_users SET only_read = ? WHERE database = ? AND name = ?`, x.Read, d.ID, x.Name)
	return err
}

// RemoveDataUser takes a user away. The data stays.
func (p *Panel) RemoveDataUser(ctx context.Context, u *User, id int64, name string) error {
	d, x, account, err := p.dataUser(ctx, u, id, name)
	if err != nil {
		return err
	}
	done, err := p.writing(ctx, d.User)
	if err != nil {
		return err
	}
	defer done()
	defer p.turn("datausers:" + itoa(d.User))()
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return err
	}
	w := d.wire(account)
	w.User = x.Name
	if err := c.Call(ctx, "db.extra.drop", w, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "db.user.remove", d.Name+" "+x.Name)
	_, err = p.DB.ExecContext(ctx, `DELETE FROM database_users WHERE database = ? AND name = ?`, d.ID, x.Name)
	return err
}

// backUsers picks the users of a database in a backup who can come back. id is 0 when the database is not there.
func (p *Panel) backUsers(ctx context.Context, b *back, d core.ParcelDB, id int64, login string) (out []core.DBUser, err error) {
	mine := map[string]bool{}
	if id != 0 {
		now, err := p.dataUsers(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, x := range now {
			mine[x.Name] = true
		}
	}
	for _, x := range d.Users {
		if !strings.HasPrefix(x.Name, b.t.Account+"_") || core.DBName("name", x.Name) != nil || len(mine)+len(out) > mostDataUsers {
			return nil, core.ErrDenied
		}
		taken := x.Name == login || slices.ContainsFunc(out, func(o core.DBUser) bool { return o.Name == x.Name })
		if !taken && !mine[x.Name] {
			if taken, err = p.dataNameTaken(ctx, b.t.Server, d.Engine, x.Name); err != nil {
				return nil, err
			}
		}
		if taken {
			b.log("! " + x.Name + ": " + core.T("A user of this name is there already, so this one did not come back.", "Bu adda bir kullanıcı zaten var, bu yüzden bu kullanıcı geri gelmedi.").In(b.u.Locale))
			b.bad++
			continue
		}
		out = append(out, x)
	}
	return out, nil
}
