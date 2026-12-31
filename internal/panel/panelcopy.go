package panel

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/lockbox"
)

// The backup of the panel itself: its database and its keys in one file, locked with a password the administrator
// writes down. Without it the backups of the accounts cannot be opened when this server is lost.

// CopyFiles are the files of a panel that make it the same panel on another server.
var CopyFiles = []string{"panel.db", "secret.key", "engines.crt", "engines.key", "panel.crt", "panel.key"}

// CopyInfo lies in front of the files.
type CopyInfo struct {
	Format   int    `json:"format"`
	Version  string `json:"version"`
	Made     int64  `json:"made"`
	Accounts int    `json:"accounts"`
	Door     string `json:"door,omitempty"` // who needed the VPN; the network itself belongs to its server and is not in here
}

// PanelBackup says how the backups of the panel go.
type PanelBackup struct {
	On     bool   `json:"on"` // there is a password
	Copies []Copy `json:"copies"`
}

func (p *Panel) panelPassword(ctx context.Context) string {
	s, _ := p.Box.Open("backup:panel", p.Setting(ctx, "backup:panel"))
	return s
}

func (p *Panel) PanelBackup(ctx context.Context, u *User) (b PanelBackup, err error) {
	if u.Role != Admin {
		return b, core.ErrDenied
	}
	b.On, b.Copies = p.panelPassword(ctx) != "", []Copy{}
	places, err := p.openDepots(ctx)
	for _, pl := range places {
		var c Copy
		_ = json.Unmarshal([]byte(p.Setting(ctx, "backup:panel:"+itoa(pl.ID))), &c)
		c.Place, c.Name = pl.ID, pl.Title(u.Locale)
		b.Copies = append(b.Copies, c)
	}
	return b, err
}

// InPerson keeps programs with an app password away from the backup of the panel. What everybody signs in with is in it, so
// it would make more of the app password than it is.
func InPerson(u *User) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	if u.Via != "" {
		return core.Conflict(core.T("A program with an app password cannot do this. Sign in to the panel yourself.", "Uygulama parolasıyla bağlanan bir program bunu yapamaz. Panele kendiniz girin."))
	}
	return nil
}

// NewPanelPassword makes a password and shows it once. Backups with an old one are deleted once there are new ones.
func (p *Panel) NewPanelPassword(ctx context.Context, u *User) (string, error) {
	if err := InPerson(u); err != nil {
		return "", err
	}
	old := p.panelPassword(ctx)
	word := lockbox.Password()
	if err := p.SetSetting(ctx, "backup:panel", p.Box.Seal("backup:panel", word)); err != nil {
		return "", err
	}
	p.Audit(ctx, u, "backup.panel_password", "")
	_, err := p.Start(ctx, u, core.T("Back up the panel", "Panel yedekleniyor"), "/backups", func(ctx context.Context, log func(string)) error {
		if err := p.copyPanel(ctx, log); err != nil || old == "" {
			return err
		}
		places, err := p.openDepots(ctx)
		if err != nil {
			return err
		}
		c, err := p.Engine(ctx, 1)
		if err != nil {
			return err
		}
		for _, pl := range places {
			err = errors.Join(err, c.Call(ctx, "vault.erase", engine.Repo{Place: pl.Place, Name: lockbox.Name(old), Secret: old}, nil, log))
		}
		return err
	})
	return word, err
}

var errNoPassword = core.Conflict(core.T("Make a password for these backups first.", "Önce bu yedekler için bir parola oluşturun."))

// WritePanel writes the locked file.
func (p *Panel) WritePanel(ctx context.Context, w io.Writer) error {
	word := p.panelPassword(ctx)
	if word == "" {
		return errNoPassword
	}
	dir, err := os.MkdirTemp(p.Dir, ".copy-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := p.DB.ExecContext(ctx, `VACUUM INTO ?`, filepath.Join(dir, "panel.db")); err != nil {
		return err
	}
	info := CopyInfo{Format: 1, Version: brand.Version, Made: p.now(), Door: p.VPN().Door}
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&info.Accounts); err != nil {
		return err
	}
	box, err := lockbox.NewWriter(w, word)
	if err != nil {
		return err
	}
	t := tar.NewWriter(box)
	raw, err := json.Marshal(info)
	if err == nil {
		err = t.WriteHeader(&tar.Header{Name: "info.json", Mode: 0o600, Size: int64(len(raw)), ModTime: time.Unix(info.Made, 0)})
	}
	if err == nil {
		_, err = t.Write(raw)
	}
	for _, name := range CopyFiles {
		if err != nil {
			return err
		}
		from := p.Dir
		if name == "panel.db" {
			from = dir
		}
		err = func() error {
			f, err := os.Open(filepath.Join(from, name))
			if errors.Is(err, os.ErrNotExist) {
				return nil // panel.crt is there only once the server has a public name
			}
			if err != nil {
				return err
			}
			defer f.Close()
			st, err := f.Stat()
			if err != nil {
				return err
			}
			if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
				return err
			}
			_, err = io.Copy(t, f)
			return err
		}()
	}
	return errors.Join(err, t.Close(), box.Close())
}

// ReadPanel opens such a file and puts its content into dir.
func ReadPanel(r io.Reader, word, dir string) (info CopyInfo, err error) {
	box, err := lockbox.NewReader(r, word)
	if errors.Is(err, lockbox.ErrFormat) {
		return info, core.Conflict(core.T("This file is not a backup of the panel.", "Bu dosya bir panel yedeği değil."))
	}
	bad := core.Conflict(core.T("The password is wrong or the file is damaged.", "Parola yanlış ya da dosya bozuk."))
	if err != nil {
		return info, bad.With(err)
	}
	wanted := map[string]bool{}
	for _, n := range CopyFiles {
		wanted[n] = true
	}
	for t := tar.NewReader(box); ; {
		h, err := t.Next()
		if err == io.EOF {
			// The end of the archive is not the end of the file: only its last piece proves that nothing is missing.
			if _, err := io.Copy(io.Discard, box); err != nil {
				return info, bad.With(err)
			}
			break
		}
		if err != nil {
			return info, bad.With(err)
		}
		if h.Name == "info.json" {
			if err := json.NewDecoder(io.LimitReader(t, 1<<20)).Decode(&info); err != nil {
				return info, err
			}
			continue
		}
		if h.Typeflag != tar.TypeReg || !wanted[h.Name] {
			continue
		}
		delete(wanted, h.Name)
		f, err := os.OpenFile(filepath.Join(dir, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return info, err
		}
		_, err = io.Copy(f, t)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			return info, err
		}
	}
	if info.Format != 1 || wanted["panel.db"] || wanted["secret.key"] {
		return info, core.Conflict(core.T("This backup is not complete, or a newer version made it.", "Bu yedek eksik ya da daha yeni bir sürüm yapmış."))
	}
	return info, nil
}

// copyPanel sends the file to every place.
func (p *Panel) copyPanel(ctx context.Context, log func(string)) error {
	word := p.panelPassword(ctx)
	if word == "" {
		return errNoPassword
	}
	places, err := p.openDepots(ctx)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, 1)
	if err != nil {
		return err
	}
	var bad error
	for _, pl := range places {
		log("› " + pl.Title("en"))
		key := "backup:panel:" + itoa(pl.ID)
		var was Copy
		_ = json.Unmarshal([]byte(p.Setting(ctx, key)), &was)
		was.Tried = p.now()
		err := func() error {
			var ticket string
			if err := c.Call(ctx, "vault.open", map[string]any{"place": pl.Place, "name": lockbox.Name(word), "secret": word, "put": true}, &ticket, nil); err != nil {
				return err
			}
			r, w := io.Pipe()
			defer r.Close()
			go func() { w.CloseWithError(p.WritePanel(ctx, w)) }()
			return c.Put(ctx, "vault.put", url.Values{"ticket": {ticket}}, r)
		}()
		if err == nil {
			was.OK, was.Tries, was.Error = p.now(), 0, nil
		} else {
			msg := core.AsError(err).Msg
			was.Tries++
			was.Error, bad = &msg, err
			log("! " + msg.EN)
		}
		raw, err := json.Marshal(was)
		if err != nil {
			return err
		}
		if err := p.SetSetting(context.WithoutCancel(ctx), key, string(raw)); err != nil {
			return err
		}
	}
	return bad
}

// CopyPanel does it now.
func (p *Panel) CopyPanel(ctx context.Context, u *User) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	if p.panelPassword(ctx) == "" {
		return 0, errNoPassword
	}
	p.Audit(ctx, u, "backup.make", "panel")
	return p.Start(ctx, u, core.T("Back up the panel", "Panel yedekleniyor"), "/backups", p.copyPanel)
}

// savePanel makes the planned one, once a day at the time that holds for everybody. What failed is tried again after an hour.
func (p *Panel) savePanel(ctx context.Context) {
	if p.panelPassword(ctx) == "" {
		return
	}
	b := p.StandardPlan(ctx)
	if b.When == "" {
		return
	}
	c, err := core.ParseCron(b.When)
	if err != nil {
		return
	}
	places, err := p.openDepots(ctx)
	if err != nil {
		return
	}
	for _, pl := range places {
		var was Copy
		_ = json.Unmarshal([]byte(p.Setting(ctx, "backup:panel:"+itoa(pl.ID))), &was)
		next := c.Next(time.Unix(max(was.OK, p.now()-8*86400), 0))
		if !next.IsZero() && !next.After(p.Now()) && was.Tried < p.now()-3600 {
			if err := p.copyPanel(ctx, func(string) {}); err != nil && ctx.Err() == nil {
				p.aboutServer(ctx, report{topic: "backup", state: "warn", letter: true, Letter: Letter{Mark: "backup:panel:" + p.day(), Must: true, Subject: core.T("The panel could not be backed up", "Panel yedeklenemedi"), Lines: []core.Text{core.AsError(err).Msg}, Button: core.T("Look at the backups", "Yedeklere bak"), Path: "/backups"}})
			}
			return
		}
	}
}
