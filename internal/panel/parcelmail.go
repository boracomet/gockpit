package panel

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// The settings of mail in a backup.

// scopeParcel seals the password for another mail server in a backup. The number of a domain is not the same afterwards.
const scopeParcel = "parcel:mail"

// packWays collects the settings of a mail domain for a backup.
func (p *Panel) packWays(ctx context.Context, d *MailDomain) (*core.ParcelMailSettings, error) {
	w, err := p.sealedWays(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	if w.Out, err = p.openOut(outScope(d.Server, d.ID), w.Out); err != nil {
		return nil, err
	}
	if w.Out.Password != "" {
		w.Out.Password = p.Box.Seal(scopeParcel, w.Out.Password)
	}
	return &core.ParcelMailSettings{Spam: d.Spam, Ways: w, Lists: d.Lists}, nil
}

// mayBringMail leaves out what this person may not change by hand either: the addresses others sign in with, and the way
// of the letters with links for a new password.
func (p *Panel) mayBringMail(ctx context.Context, b *back, m core.ParcelMail) core.ParcelMail {
	may := func(what string, err error) bool { return b.step(ctx, what, err) }
	m.Boxes = slices.DeleteFunc(slices.Clone(m.Boxes), func(x core.Mailbox) bool { return !may(x.Address, p.opens(ctx, b.u, b.t.ID, x.Address)) })
	m.Aliases = slices.DeleteFunc(slices.Clone(m.Aliases), func(x core.MailAlias) bool { return !may(x.From, p.opens(ctx, b.u, b.t.ID, x.From)) })
	if m.Settings == nil || !b.pick.All {
		return m
	}
	s := *m.Settings
	s.Lists = slices.DeleteFunc(slices.Clone(s.Lists), func(l core.MailList) bool {
		for _, a := range core.ListNames(l.Name, m.Domain) {
			if !may(a, p.opens(ctx, b.u, b.t.ID, a)) {
				return true
			}
		}
		return false
	})
	m.Settings = &s
	return m
}

// taken are the addresses of the mailing lists a domain has now. Two of a kind would stop the mail of the whole server.
func taken(domain string, all []core.MailList) map[string]bool {
	out := map[string]bool{}
	for _, l := range all {
		for _, a := range core.ListNames(l.Name, domain) {
			out[a] = true
		}
	}
	return out
}

// backWays writes the settings of a mail domain back. all and out are the reasons why this person may not change where all
// its mail goes, or which way it leaves.
func (p *Panel) backWays(ctx context.Context, tx *sql.Tx, b *back, id int64, m *core.ParcelMail, all, out error) error {
	var now domainSettings
	if err := p.readSettings(ctx, tx, id, &now); err != nil {
		return err
	}
	say := func(why core.Text) { b.log("! " + m.Domain + ": " + why.In(b.u.Locale)) }
	s := domainSettings{Spam: m.Settings.Spam, Ways: m.Settings.Ways}
	if err := s.Spam.Check(); err != nil {
		return err
	}

	used, err := store.Query(ctx, tx, func(scan func(...any) error) (a string, err error) { return a, scan(&a) }, `SELECT address FROM mailboxes WHERE domain = ?1 UNION ALL SELECT address FROM mail_aliases WHERE domain = ?1`, id)
	if err != nil {
		return err
	}
	var lists []core.MailList
	for _, l := range m.Settings.Lists {
		if err := l.Check(m.Domain); err != nil {
			return err
		}
		if i := slices.IndexFunc(core.ListNames(l.Name, m.Domain), func(a string) bool { return slices.Contains(used, a) }); i >= 0 {
			say(core.Tf("The mailing list %s stays away: its address is in use.", "%s e-posta listesi gelmedi: adresi kullanılıyor.", l.Name))
			b.bad++
			continue
		}
		lists = append(lists, l)
	}
	// A list that was made since the backup stays, as mailboxes do.
	s.Lists = lists
	for _, l := range now.Lists {
		if !slices.ContainsFunc(lists, func(o core.MailList) bool { return o.Name == l.Name }) {
			s.Lists = append(s.Lists, l)
		}
	}
	if len(s.Lists) > core.MostLists {
		return core.Conflict(core.Tf("A domain can have %d lists.", "Bir alan adının en çok %d listesi olabilir.", core.MostLists))
	}
	slices.SortFunc(s.Lists, func(a, b core.MailList) int { return strings.Compare(a.Name, b.Name) })
	m.Settings.Lists = lists // only their people come back

	keep := false
	if s.Ways.Out.Password != "" {
		if s.Ways.Out.Password, err = p.Box.Open(scopeParcel, s.Ways.Out.Password); err != nil {
			say(core.Tf("The password for %s was written by another panel. Set this way of the mail again.", "%s için parolayı başka bir panel yazmış. Postanın bu yolunu yeniden ayarlayın.", s.Ways.Out.Host))
			s.Ways.Out, keep = core.MailOut{}, true
		}
	}
	if err := s.Ways.Check(m.Domain); err != nil {
		return err
	}
	if s.Ways.Out.Password != "" {
		s.Ways.Out.Password = p.Box.Seal(outScope(b.t.Server, id), s.Ways.Out.Password)
	}
	if keep || out != nil {
		s.Ways.Out = now.Ways.Out
	}
	if all != nil {
		s.Ways.Where, s.Ways.Main = now.Ways.Where, now.Ways.Main
	}
	if why := cmp.Or(all, out); why != nil {
		s.Ways.Copy = now.Ways.Copy
		say(core.AsError(why).Msg)
	}
	if b.u.Role != Admin && s.Ways.Main != now.Ways.Main {
		s.Ways.Main = "" // only an administrator names it; the DNS says where it is
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE mail_domains SET settings = ? WHERE id = ?`, string(raw), id)
	return err
}
