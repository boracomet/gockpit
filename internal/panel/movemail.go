package panel

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// What a move does with mail beside the letters: the pages of mail in the browser, calendars and mailing lists.

// doors tells a server about the pages of its mail again.
func (p *Panel) doors(ctx context.Context, server int64) error {
	defer p.lock(-server)()
	return p.pushMail(ctx, server)
}

// mailIDs are the mail domains of somebody with their numbers.
func (p *Panel) mailIDs(ctx context.Context, user int64) (map[string]int64, error) {
	out := map[string]int64{}
	_, err := store.Query(ctx, p.DB, func(scan func(...any) error) (struct{}, error) {
		var id int64
		var name string
		err := scan(&id, &name)
		out[name] = id
		return struct{}{}, err
	}, `SELECT id, name FROM mail_domains WHERE user = ?`, user)
	return out, err
}

// doorIn says how a server answers for the mail of a domain in the browser while its account moves, and afterwards.
func doorIn(server int64, state string, source, target int64, raw string) (door string, behind []string, err error) {
	switch {
	case state == "away" && server == source:
		return core.DoorShut, nil, nil
	case state != "moved":
		return "", nil, nil
	}
	var r rest
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return "", nil, err
	}
	if to := address(r.Is); server == source && to != "" {
		return "https://" + to, nil, nil
	}
	if server == target {
		return "", r.Was, nil
	}
	return "", nil, nil
}

// followLists brings over who joined or left a mailing list by a letter to the old server after the move.
func (p *Panel) followLists(ctx context.Context, m *Moving, from, to *wire.Client) error {
	if m.rest.Turned == 0 {
		return nil
	}
	all, err := p.mailDomains(ctx, "user = ?", m.User)
	if err != nil {
		return err
	}
	for _, d := range all {
		if !slices.Contains(m.rest.Domains, d.Name) {
			continue
		}
		for _, l := range d.Lists {
			ask := core.ListChange{Address: l.Name + "@" + d.Name}
			var old, now core.ListPeople
			if err := from.Call(ctx, "mail.list_people", ask, &old, nil); err != nil {
				if core.AsError(err).Code == "not_found" {
					continue // it was made after the move
				}
				return err
			}
			if old.Changed < m.synced {
				continue
			}
			if err := to.Call(ctx, "mail.list_people", ask, &now, nil); err != nil {
				return err
			}
			change := lateChange(ask.Address, old.Members, now.Members, m.synced, m.rest.Turned)
			if len(change.Add)+len(change.Remove) > 0 {
				if err := to.Call(ctx, "mail.list_people", change, nil, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// lateChange compares the people of a list on both servers. Whoever came to the old one since the last look is new. Whoever
// was there when the account moved and is not any more has left; the ones who came to the new server since then stay.
func lateChange(address string, old, now []core.ListMember, looked, turned int64) core.ListChange {
	on := func(all []core.ListMember, a string) bool {
		return slices.ContainsFunc(all, func(m core.ListMember) bool { return m.Address == a })
	}
	c := core.ListChange{Address: address}
	for _, m := range old {
		if m.Since >= looked && !on(now, m.Address) {
			c.Add = append(c.Add, m.Address)
		}
	}
	for _, m := range now {
		if m.Since < turned && !on(old, m.Address) {
			c.Remove = append(c.Remove, m.Address)
		}
	}
	return c
}
