package panel

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// FTP

type FTP struct {
	ID    int64  `json:"id"`
	User  int64  `json:"user"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Owner string `json:"owner"`
}

func (p *Panel) FTPs(ctx context.Context, u *User) ([]FTP, error) {
	where, args := p.below(u, "f.user")
	return store.Query(ctx, p.DB, func(scan func(...any) error) (f FTP, err error) {
		return f, scan(&f.ID, &f.User, &f.Name, &f.Path, &f.Owner)
	}, `SELECT f.id, f.user, f.name, f.path, u.email FROM ftp f JOIN users u ON u.id = f.user WHERE `+where+` ORDER BY f.name`, args...)
}

func (p *Panel) AddFTP(ctx context.Context, u *User, user int64, name, password, path string) (string, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return "", err
	}
	if !t.ready {
		return "", core.Conflict(core.T("Add a site first.", "Önce bir site ekleyin."))
	}
	if err := p.room(ctx, &t, "ftp"); err != nil {
		return "", err
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if err := core.MailLocal(name); err != nil {
		return "", err
	}
	name = t.Account + "-" + strings.TrimPrefix(name, t.Account+"-")
	if path, err = core.PlainPath("path", path); err != nil {
		return "", err
	}
	if path == "." {
		path = "sites"
	}
	if err := p.checkPassword(password, t.Email, name); err != nil {
		return "", err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return "", err
	}
	hash := ""
	if err := c.Call(ctx, "sys.hash", map[string]string{"password": password}, &hash, nil); err != nil {
		return "", err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO ftp (user, name, hash, path) VALUES (?,?,?,?)`, t.ID, name, hash, path)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return "", core.Bad("name", core.T("This name is already taken.", "Bu ad zaten kullanılıyor."))
		}
		return "", err
	}
	if err := p.pushFTP(ctx, t.Server); err != nil {
		id, _ := res.LastInsertId()
		_, _ = p.DB.ExecContext(ctx, `DELETE FROM ftp WHERE id = ?`, id)
		return "", err
	}
	p.Audit(ctx, u, "ftp.add", name)
	return name, nil
}

func (p *Panel) RemoveFTP(ctx context.Context, u *User, id int64) error {
	var user int64
	if err := p.DB.QueryRowContext(ctx, `SELECT user FROM ftp WHERE id = ?`, id).Scan(&user); err != nil {
		return core.ErrNotFound
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM ftp WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "ftp.remove", "")
	return p.pushFTP(ctx, t.Server)
}

func (p *Panel) pushFTP(ctx context.Context, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	shut := []string{} // those whose package has no FTP
	owners, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE server = ? AND id IN (SELECT user FROM ftp)`, server)
	if err != nil {
		return err
	}
	for _, u := range owners {
		if slices.Contains(u.Off, PartFTP) {
			shut = append(shut, u.Account)
		}
	}
	users, err := store.Query(ctx, p.DB, func(scan func(...any) error) (f core.FTPUser, err error) {
		return f, scan(&f.Name, &f.Hash, &f.Account, &f.Path)
	}, `SELECT f.name, f.hash, u.account, f.path FROM ftp f JOIN users u ON u.id = f.user WHERE u.server = ? AND u.suspended = 0 AND NOT EXISTS (SELECT 1 FROM moves WHERE user = u.id AND state = 'away')`, server)
	if err != nil {
		return err
	}
	users = slices.DeleteFunc(users, func(f core.FTPUser) bool { return slices.Contains(shut, f.Account) })
	key := "ftp:" + strconv.FormatInt(server, 10)
	if len(users) == 0 && p.Setting(ctx, key) == "" {
		return nil
	}
	if err := c.Call(ctx, "ftp.apply", map[string]any{"users": users}, nil, nil); err != nil {
		return err
	}
	return p.SetSetting(ctx, key, "1")
}
