package panel

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// Which way the letters of a domain take, and how mailboxes come here from somewhere else.

// outScope names the place of a sealed password: of a whole server, or of a domain.
func outScope(server, domain int64) string {
	if domain == 0 {
		return "mail:out:server:" + strconv.FormatInt(server, 10)
	}
	return "mail:out:domain:" + strconv.FormatInt(domain, 10)
}

func (p *Panel) openOut(scope string, o core.MailOut) (core.MailOut, error) {
	if !o.Set() {
		return o, nil
	}
	var err error
	o.Password, err = p.Box.Open(scope, o.Password)
	return o, err
}

// tryOut looks whether the other server takes letters from here and seals its password. An empty password stands for the
// one that is there, but only at the same server with the same name.
func (p *Panel) tryOut(ctx context.Context, u *User, server int64, scope string, was, in core.MailOut) (core.MailOut, error) {
	in.Host = strings.ToLower(strings.TrimSpace(in.Host))
	in.User = strings.TrimSpace(in.User)
	if in.Password == "" && in.User != "" && in.Host == was.Host && in.User == was.User {
		var err error
		if in.Password, err = p.Box.Open(scope, was.Password); err != nil {
			return in, core.Bad("password", core.T("Write the password again.", "Parolayı yeniden yazın.")).With(err)
		}
	}
	if err := in.Check(); err != nil || !in.Set() {
		return in, err
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return in, err
	}
	if err := c.Call(ctx, "mail.try_out", struct {
		core.MailOut
		Inside bool `json:"inside"`
	}{in, u.Role == Admin}, nil, nil); err != nil {
		return in, err
	}
	if in.Password != "" {
		in.Password = p.Box.Seal(scope, in.Password)
	}
	return in, nil
}

// ServerOut sends everything that goes out over another server. Without a host it goes straight again.
func (p *Panel) ServerOut(ctx context.Context, u *User, server int64, in core.MailOut) error {
	in.Straight = false
	in, err := p.tryOut(ctx, u, server, outScope(server, 0), p.mailServer(ctx, server).Out, in)
	if err != nil {
		return err
	}
	return p.ChangeMailServer(ctx, u, server, "mail.out", in.Host, func(s *MailServer) error { s.Out = in; return nil })
}

// DomainOut does the same for the letters of one domain.
func (p *Panel) DomainOut(ctx context.Context, u *User, id int64, in core.MailOut) error {
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return err
	}
	if err := p.sendsAs(ctx, u, d.Name); err != nil {
		return err
	}
	was, err := p.sealedWays(ctx, id)
	if err != nil {
		return err
	}
	if in, err = p.tryOut(ctx, u, d.Server, outScope(d.Server, id), was.Out, in); err != nil {
		return err
	}
	return p.changeDomain(ctx, u, id, "mail.out", func(s *domainSettings) error { s.Ways.Out = in; return nil })
}

func (p *Panel) sealedWays(ctx context.Context, id int64) (w core.MailWays, err error) {
	var s domainSettings
	err = p.readSettings(ctx, p.DB, id, &s)
	return s.Ways, err
}

// DomainWhere says where the mailboxes of a domain are.
func (p *Panel) DomainWhere(ctx context.Context, u *User, id int64, where, main string) error {
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return err
	}
	if err := p.opens(ctx, u, "@"+d.Name); err != nil {
		return err
	}
	w := core.MailWays{Where: where, Main: main}
	if err := w.Check(d.Name); err != nil {
		return err
	}
	if u.Role != Admin { // else mail for a domain that is not theirs could be led anywhere
		if w.Main != "" && w.Main != d.Ways.Main {
			return core.Bad("main", core.T("Only an administrator can name the main server. Leave it empty: the DNS says where it is.", "Asıl sunucunun adını yalnızca yönetici yazabilir. Boş bırakın: nerede olduğunu DNS söyler."))
		}
	}
	return p.changeDomain(ctx, u, id, "mail.where", func(s *domainSettings) error { s.Ways.Where, s.Ways.Main = w.Where, w.Main; return nil })
}

// DomainCopy gives an address a copy of every letter from and to a domain. "" ends it.
func (p *Panel) DomainCopy(ctx context.Context, u *User, id int64, address string) error {
	w := core.MailWays{Copy: address}
	if err := w.Check(""); err != nil {
		return err
	}
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return err
	}
	if err := cmp.Or(p.opens(ctx, u, "@"+d.Name), p.sendsAs(ctx, u, d.Name)); err != nil {
		return err
	}
	return p.changeDomain(ctx, u, id, "mail.copy", func(s *domainSettings) error { s.Ways.Copy = w.Copy; return nil })
}

// FetchMail brings the letters of a mailbox over from another provider. It can take hours and goes on by itself.
func (p *Panel) FetchMail(ctx context.Context, u *User, domain, box int64, in core.MailFetch) (int64, error) {
	d, b, err := p.boxOf(ctx, u, domain, box)
	if err != nil {
		return 0, err
	}
	in.Address, in.Inside = b.Address, u.Role == Admin
	if err := in.Check(); err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "mail.fetch", b.Address+" "+in.Host)
	return p.Start(ctx, u, core.Tf("Mail comes over to %s", "Postalar %s kutusuna geliyor", b.Address), "/mail/"+itoa(d.ID)+"/boxes/"+itoa(b.ID), func(ctx context.Context, log func(string)) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 24*time.Hour) // longer than other work may take
		defer cancel()
		defer context.AfterFunc(p.life, cancel)()
		var got engine.Fetched
		if err := c.Call(ctx, "mail.fetch", in, &got, log); err != nil {
			return err
		}
		log(core.Tf("%d letters came over, %d were here already.", "%d posta geldi, %d tanesi zaten buradaydı.", got.Letters, got.Known).In(u.Locale))
		if got.Failed > 0 {
			log(core.Tf("%d letters could not be stored here.", "%d posta burada saklanamadı.", got.Failed).In(u.Locale))
		}
		return nil
	})
}

func (p *Panel) boxOf(ctx context.Context, u *User, domain, box int64) (d MailDomain, b Mailbox, err error) {
	if d, err = p.MailDomain(ctx, u, domain); err != nil {
		return d, b, err
	}
	i := slices.IndexFunc(d.Boxes, func(b Mailbox) bool { return b.ID == box })
	if i < 0 {
		return d, b, core.ErrNotFound
	}
	return d, d.Boxes[i], nil
}

// EmptyMailbox deletes letters: "all", "spam" for the spam folder and the trash, or "old" for those older than some days.
func (p *Panel) EmptyMailbox(ctx context.Context, u *User, domain, box int64, what string, days int) error {
	d, b, err := p.boxOf(ctx, u, domain, box)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "mail.empty", map[string]any{"address": b.Address, "what": what, "days": days}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "mail.empty", b.Address+" "+what)
	return nil
}

// NewMailbox is a mailbox from a list. Password is only there when it was made up.
type NewMailbox struct {
	Address  string `json:"address"`
	Password string `json:"password,omitempty"`
}

// ImportBoxes makes all mailboxes of a list, or none when something is wrong with it.
func (p *Panel) ImportBoxes(ctx context.Context, u *User, domain int64, list string) ([]NewMailbox, error) {
	d, err := p.MailDomain(ctx, u, domain)
	if err != nil {
		return nil, err
	}
	all, err := core.ParseBoxes(list, d.Name)
	if err != nil {
		return nil, err
	}
	t, err := p.Person(ctx, u, d.User)
	if err != nil {
		return nil, err
	}
	if err := p.roomFor(ctx, &t, "mailboxes", len(all)); err != nil {
		return nil, err
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return nil, err
	}
	wrong := func(b core.NewBox, why core.Text) error {
		return core.Bad("list", core.Text{EN: "Line " + strconv.Itoa(b.Line) + ": " + why.EN, TR: strconv.Itoa(b.Line) + ". satır: " + why.TR})
	}
	made := make([]NewMailbox, len(all))
	addresses := make([]string, len(all))
	for i, b := range all {
		addresses[i] = b.Name + "@" + d.Name
		if slices.ContainsFunc(d.Boxes, func(x Mailbox) bool { return x.Address == addresses[i] }) || slices.ContainsFunc(d.Alias, func(x MailAlias) bool { return x.From == addresses[i] }) {
			return nil, wrong(b, core.T("This address is already there.", "Bu adres zaten var."))
		}
		if err := p.opens(ctx, u, addresses[i]); err != nil {
			return nil, wrong(b, core.AsError(err).Msg)
		}
		if made[i].Address = addresses[i]; b.Password == "" {
			all[i].Password = core.Password()
			made[i].Password = all[i].Password
		} else if err := p.checkPassword(b.Password, addresses[i], ""); err != nil {
			return nil, wrong(b, core.AsError(err).Msg)
		}
	}
	hashes := make([]string, len(all))
	for i, b := range all {
		if err := c.Call(ctx, "sys.hash", map[string]string{"password": b.Password}, &hashes[i], nil); err != nil {
			return nil, err
		}
	}
	if err := p.clearMail(ctx, d.Server, addresses, nil); err != nil {
		return nil, err
	}
	err = p.changeMail(ctx, u, domain, "mail.import", strconv.Itoa(len(all)), func(tx *sql.Tx, d MailDomain) error {
		for i, b := range all {
			quota := b.Quota
			if quota == 0 {
				quota = 1024
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO mailboxes (user, domain, address, hash, quota) VALUES (?,?,?,?,?)`, d.User, domain, addresses[i], hashes[i], quota); err != nil {
				return errors.Join(err)
			}
		}
		return nil
	})
	return made, err
}
