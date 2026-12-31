package tui

import (
	"context"
	"strconv"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// moving is what administrators get to know about servers together with the accounts.
type moving struct {
	Servers []panel.Server `json:"servers"`
	Moves   []panel.Moving `json:"moves"`
}

// actions offers to take an account to another server, or to delete what a move left behind.
func (v *moving) actions(c *api.Client, p *panel.User, at string) []action {
	for _, m := range v.Moves {
		if m.User != p.ID || m.State == "failed" {
			continue
		}
		if m.State == "going" || m.State == "away" {
			return nil
		}
		return []action{{title: core.T("Delete the old copy…", "Eski kopyayı sil…"), ask: core.Tf("The account stays on %s. The copy on %s is deleted.", "Hesap %s üzerinde kalır. %s üzerindeki kopya silinir.", m.To, m.From), do: post(c, at+"/move/clear", nil)}}
	}
	var to []option
	for _, s := range v.Servers {
		if s.ID != p.Server && s.Joined {
			to = append(to, option{itoa(s.ID), s.Name})
		}
	}
	if len(to) == 0 {
		return nil
	}
	return []action{{title: core.T("Move to another server", "Başka sunucuya taşı"), fields: []field{{key: "server", label: core.T("New server", "Yeni sunucu"), hint: core.T("The sites are away only for the last changes.", "Siteler yalnızca son değişiklikler için kapanır."), options: to}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		id, _ := strconv.ParseInt(v["server"], 10, 64)
		return c.Post(ctx, at+"/move", map[string]int64{"server": id})
	}}}
}
