package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// What one account has on top of its package. It is kept apart from the package, so it stays when that changes.

const mostLimit = 100_000_000

// with adds what one account has of its own to its package. No limit stays no limit.
func with(plan, extra core.Limits) core.Limits {
	for _, f := range Fields {
		if n := f.at(&plan); *n >= 0 {
			*n = min(*n+max(f.Of(extra), 0), mostLimit)
		}
	}
	plan.Apps, plan.Shell, plan.Soft = plan.Apps || extra.Apps, plan.Shell || extra.Shell, plan.Soft || extra.Soft
	return plan
}

// ExtraText says what somebody has on top of the package, for instance "Disk space +5 GB". Empty when it is nothing.
func ExtraText(x core.Limits, locale string) string {
	var out []string
	for _, f := range Fields {
		if n := f.Of(x); n > 0 {
			out = append(out, f.Title.In(locale)+" +"+f.Show(n, locale))
		}
	}
	for _, r := range Switches {
		if *r.at(&x) {
			out = append(out, r.Title.In(locale))
		}
	}
	return strings.Join(out, ", ")
}

// Switch is a yes or no of a package that one account can also have by itself.
type Switch struct {
	Key   string
	Title core.Text
	at    func(*core.Limits) *bool
}

var Switches = []Switch{
	{"apps", core.T("Node.js, Python and other programs", "Node.js, Python ve diğer programlar"), func(l *core.Limits) *bool { return &l.Apps }},
	{"shell", core.T("Command line over SSH", "SSH ile komut satırı"), func(l *core.Limits) *bool { return &l.Shell }},
	{"soft", core.T("Websites stay open when the traffic is used up", "Trafik bitince siteler açık kalır"), func(l *core.Limits) *bool { return &l.Soft }},
}

func (r Switch) Of(l core.Limits) bool { return *r.at(&l) }

func (r Switch) Set(l *core.Limits, on bool) { *r.at(l) = on }

// SetExtra gives one account more than its package has, or takes it back.
func (p *Panel) SetExtra(ctx context.Context, u *User, id int64, x core.Limits) error {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return err
	}
	if u.Mate != nil {
		return errTeam
	}
	if !u.Staff() || t.ID == u.ID {
		return core.ErrDenied
	}
	if t.Role != Reseller {
		x.Customers = 0
	}
	x.Oversell, x.Addresses = false, false // these have places of their own
	for _, f := range Fields {
		if n := f.Of(x); n < 0 || n > mostLimit {
			return core.Bad(f.Key, core.T("Write how much more, or leave the field empty.", "Ne kadar fazla olacağını yazın ya da alanı boş bırakın."))
		}
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		var raw string
		var plan core.Limits
		err := tx.QueryRowContext(ctx, `SELECT p.limits FROM users u JOIN plans p ON p.id = u.plan WHERE u.id = ?`, t.ID).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return core.Conflict(core.T("This account has no package, so it has no limits.", "Bu hesabın paketi yok, bu yüzden sınırı da yok."))
		} else if err != nil {
			return err
		}
		if err := readLimits(raw, &plan); err != nil {
			return err
		}
		limits := with(plan, x)
		if t.Role == Customer {
			if err := p.promise(ctx, tx, t.Parent, t.ID, limits); err != nil {
				return err
			}
		}
		all, err := json.Marshal(limits)
		if err != nil {
			return err
		}
		own, err := json.Marshal(x)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET limits = ?, extra = ? WHERE id = ?`, string(all), string(own), t.ID)
		return err
	})
	if err != nil {
		return err
	}
	what := ExtraText(x, u.Locale)
	if what == "" {
		what = "–"
	}
	p.Audit(ctx, u, "person.extra", t.Email+": "+what)
	if err := p.applyAccount(ctx, t.ID, ""); err != nil {
		return err
	}
	p.meter(ctx)
	return nil
}
