package panel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

func scanLink(t *User) string { return "/scan?user=" + strconv.FormatInt(t.ID, 10) }

// Scan is what the last virus scan found in the files of somebody.
func (p *Panel) Scan(ctx context.Context, u *User, user int64) (s engine.Scan, err error) {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return s, err
	}
	return s, c.Call(ctx, "scan.get", engine.Named{Name: t.Account}, &s, nil)
}

// RunScan looks through all files of somebody in the background.
func (p *Panel) RunScan(ctx context.Context, u *User, user int64) (int64, error) {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return 0, err
	}
	if err := p.Away(ctx, t.ID); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "scan.run", t.Account)
	return p.Start(ctx, u, core.T("Virus scan", "Virüs taraması"), scanLink(t), func(ctx context.Context, log func(string)) error {
		return c.Call(ctx, "scan.run", engine.Named{Name: t.Account}, nil, log)
	})
}

// ScanDo does something about findings: lock, back, fine or remove.
func (p *Panel) ScanDo(ctx context.Context, u *User, user int64, what string, paths []string) error {
	if !slices.Contains([]string{"lock", "back", "fine", "remove"}, what) {
		return core.ErrNotFound
	}
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return err
	}
	done, err := p.writing(ctx, t.ID)
	if err != nil {
		return err
	}
	defer done()
	if err := c.Call(ctx, "scan.do", map[string]any{"account": t.Account, "what": what, "paths": paths}, nil, nil); err != nil {
		return err
	}
	for _, f := range paths {
		p.Audit(ctx, u, "scan_"+what, f)
	}
	if what == "lock" || what == "back" {
		p.staleFiles(ctx, t.ID, paths...)
	}
	return nil
}

// ScanNights turns the scan of all accounts on a server on or off.
func (p *Panel) ScanNights(ctx context.Context, u *User, server int64, on bool) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "scan.nights", map[string]bool{"on": on}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "scan.nights", map[bool]string{true: "on", false: "off"}[on])
	return nil
}

// WatchScans writes to people whose files hold something bad. The same findings are written about once.
func (p *Panel) WatchScans(ctx context.Context, s Server) {
	c, err := p.Engine(ctx, s.ID)
	if err != nil {
		return
	}
	var all []engine.Scan
	if c.Call(ctx, "scan.news", struct{}{}, &all, nil) != nil {
		return
	}
	for _, x := range all {
		u, err := scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE server = ? AND account = ?`, s.ID, x.Account).Scan)
		if err != nil || u.Suspended || len(x.Found) == 0 {
			continue
		}
		h := sha256.New()
		lines := []core.Text{core.T("The virus scan does not like these files. Nothing was changed: look at them, then lock them up or say that they are fine.", "Virüs taraması şu dosyaları beğenmedi. Hiçbir şey değiştirilmedi: bakın, sonra kilitleyin ya da zararsız deyin.")}
		for i, f := range x.Found {
			_, _ = h.Write([]byte(f.Path + "\x00" + f.Name + "\x00"))
			if i < 10 {
				lines = append(lines, core.Text{EN: f.Path + " (" + f.Name + ")", TR: f.Path + " (" + f.Name + ")"})
			}
		}
		if n := len(x.Found) - 10; n > 0 {
			lines = append(lines, core.Tf("and %d more", "ve %d tane daha", n))
		}
		l := Letter{Must: true, Mark: "virus:" + hex.EncodeToString(h.Sum(nil)[:12]), Subject: core.Tf("Suspicious files: %d", "Şüpheli dosya: %d", len(x.Found)), Lines: lines, Path: scanLink(&u), Button: core.T("Look at them", "Onlara bak")}
		p.tell(ctx, &u, l)
		l.Lines = append(l.Lines, core.Tf("Account: %s.", "Hesap: %s.", u.Email))
		l.Mark += ":" + itoa(u.ID)
		p.about(ctx, u.ID, report{Letter: l, topic: "virus", state: "warn"})
	}
}
