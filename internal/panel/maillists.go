package panel

import (
	"context"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// Mailing lists of a domain. The settings are kept here, who is on a list is kept on its server.

// SplitAddresses takes a text apart in which somebody wrote or pasted addresses.
func SplitAddresses(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(", ;\t\r\n", r) })
}

func (p *Panel) listOf(ctx context.Context, u *User, domain int64, name string) (MailDomain, core.MailList, error) {
	d, err := p.MailDomain(ctx, u, domain)
	if err != nil {
		return d, core.MailList{}, err
	}
	for _, l := range d.Lists {
		if l.Name == name {
			return d, l, nil
		}
	}
	return d, core.MailList{}, core.ErrNotFound
}

// SaveList makes a list, or changes the one that is called old.
func (p *Panel) SaveList(ctx context.Context, u *User, domain int64, old string, in core.MailList) (core.MailList, error) {
	d, err := p.MailDomain(ctx, u, domain)
	if err != nil {
		return in, err
	}
	if old != "" {
		in.Name = old // members and letters know it by this name
	}
	if err := in.Check(d.Name); err != nil {
		return in, err
	}
	for _, a := range core.ListNames(in.Name, d.Name) {
		if err := p.opens(ctx, u, d.User, a); err != nil {
			return in, err
		}
	}
	at := slices.IndexFunc(d.Lists, func(l core.MailList) bool { return l.Name == in.Name })
	switch {
	case old == "" && at >= 0:
		return in, core.Bad("name", core.T("This address is already there.", "Bu adres zaten var."))
	case old != "" && at < 0:
		return in, core.ErrNotFound
	case old == "" && len(d.Lists) >= core.MostLists:
		return in, core.Conflict(core.Tf("A domain can have %d lists.", "Bir alan adının en çok %d listesi olabilir.", core.MostLists))
	case old == "":
		// The people of an earlier list with this name must not be on the new one.
		if err := p.clearMail(ctx, d.Server, []string{in.Name + "@" + d.Name}, nil); err != nil {
			return in, err
		}
	}
	return in, p.changeDomain(ctx, u, domain, "mail.list", func(s *domainSettings) error {
		s.Lists = slices.DeleteFunc(s.Lists, func(l core.MailList) bool { return l.Name == in.Name })
		s.Lists = append(s.Lists, in)
		slices.SortFunc(s.Lists, func(a, b core.MailList) int { return strings.Compare(a.Name, b.Name) })
		return nil
	})
}

func (p *Panel) RemoveList(ctx context.Context, u *User, domain int64, name string) error {
	d, _, err := p.listOf(ctx, u, domain, name)
	if err != nil {
		return err
	}
	if err := p.changeDomain(ctx, u, domain, "mail.list_remove", func(s *domainSettings) error {
		s.Lists = slices.DeleteFunc(s.Lists, func(l core.MailList) bool { return l.Name == name })
		return nil
	}); err != nil {
		return err
	}
	return p.clearMail(ctx, d.Server, []string{name + "@" + d.Name}, nil)
}

// ListPeople changes who is on a list and returns everybody. Without a change it only looks.
func (p *Panel) ListPeople(ctx context.Context, u *User, domain int64, name string, add, remove []string) (l core.MailList, out core.ListPeople, err error) {
	d, l, err := p.listOf(ctx, u, domain, name)
	if err != nil {
		return l, out, err
	}
	in := core.ListChange{Address: name + "@" + d.Name, Add: add, Remove: remove}
	if err := in.Check(); err != nil {
		return l, out, err
	}
	if len(add)+len(remove) > 0 { // the last round of a move would miss it
		done, err := p.writing(ctx, d.User)
		if err != nil {
			return l, out, err
		}
		defer done()
		if d, err = p.MailDomain(ctx, u, domain); err != nil { // it may have moved while this waited
			return l, out, err
		}
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return l, out, err
	}
	if err := c.Call(ctx, "mail.list_people", in, &out, nil); err != nil {
		return l, out, err
	}
	if len(add)+len(remove) > 0 {
		p.Audit(ctx, u, "mail.list_people", in.Address)
	}
	return l, out, nil
}

// listClash finds an address that a list and something else want to have.
func listClash(m core.MailState) error {
	used := map[string]bool{}
	for _, b := range m.Boxes {
		used[b.Address] = true
	}
	for _, a := range m.Aliases {
		used[a.From] = true
	}
	for _, d := range m.Domains {
		for _, l := range d.Lists {
			for _, a := range core.ListNames(l.Name, d.Name) {
				if used[a] {
					return core.Bad("name", core.Tf("The address %s is already there.", "%s adresi zaten var.", a))
				}
				used[a] = true
			}
		}
	}
	return nil
}
