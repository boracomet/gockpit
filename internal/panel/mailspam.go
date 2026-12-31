package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/boracomet/gockpit/internal/core"
)

// BoxSpam says what goes into the spam folder of a mailbox.
func (p *Panel) BoxSpam(ctx context.Context, b *Box, in core.SpamRules) error {
	r := b.BoxRules
	r.Spam = in
	return p.changeRules(ctx, b, "mail.spam", r, nil)
}

func (p *Panel) AddFilter(ctx context.Context, b *Box, f core.MailFilter) error {
	if err := f.Check(); err != nil {
		return err
	}
	if f.Do == "forward" && f.To == b.Address {
		return core.Bad("to", core.T("This is the same mailbox.", "Bu aynı posta kutusu."))
	}
	r := b.BoxRules
	r.Filters = append(slices.Clone(r.Filters), f)
	return p.changeRules(ctx, b, "mail.filter", r, nil)
}

// RemoveFilter takes out a filter. has is its text, so that nobody deletes another one after the list has changed.
func (p *Panel) RemoveFilter(ctx context.Context, b *Box, n int, has string) error {
	r := b.BoxRules
	if n < 0 || n >= len(r.Filters) || r.Filters[n].Has != has {
		return core.ErrNotFound
	}
	r.Filters = slices.Delete(slices.Clone(r.Filters), n, n+1)
	return p.changeRules(ctx, b, "mail.filter", r, nil)
}

func (p *Panel) readSettings(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64, s *domainSettings) error {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT settings FROM mail_domains WHERE id = ?`, id).Scan(&raw); err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), s)
}

// changeDomain changes the settings of a mail domain.
func (p *Panel) changeDomain(ctx context.Context, u *User, id int64, action string, f func(s *domainSettings) error) error {
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return err
	}
	return p.changeMail(ctx, u, id, action, d.Name, func(tx *sql.Tx, _ MailDomain) error {
		var s domainSettings
		if err := p.readSettings(ctx, tx, id, &s); err != nil {
			return err
		}
		if err := f(&s); err != nil {
			return err
		}
		out, err := json.Marshal(s)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE mail_domains SET settings = ? WHERE id = ?`, string(out), id)
		return err
	})
}

func (p *Panel) DomainSpam(ctx context.Context, u *User, id int64, in core.SpamRules) error {
	if err := in.Check(); err != nil {
		return err
	}
	return p.changeDomain(ctx, u, id, "mail.spam", func(s *domainSettings) error { s.Spam = in; return nil })
}
