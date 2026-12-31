package main

import (
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// moveCommands take accounts from one server of this panel to another one.
var moveCommands = []command{
	{"accounts move EMAIL SERVER", core.T("take an account to another server, with files, databases, mail and backups", "hesabı dosyaları, veritabanları, postası ve yedekleriyle başka sunucuya taşı"), accountMove},
	{"accounts old", core.T("old copies of accounts that moved", "taşınan hesapların eski kopyaları"), accountOld},
	{"accounts old remove EMAIL --yes [--anyway]", core.T("delete the old copy; --anyway even if names still lead there", "eski kopyayı sil; --anyway adlar hâlâ oraya gitse bile siler"), accountOldRemove},
}

func accountMove(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	to, err := c.serverNamed(c.args[1])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/move", map[string]int64{"server": to}))
}

// own is what everybody can ask about their own account.
func (c *cmd) own() (out struct {
	Me   panel.User    `json:"me"`
	Move *panel.Moving `json:"move"`
}, err error) {
	err = c.Get(c, "/account", &out)
	return out, err
}

func accountOld(c *cmd) error {
	var v struct {
		People []panel.User   `json:"people"`
		Moves  []panel.Moving `json:"moves"`
	}
	own, err := c.own()
	if err != nil {
		return err
	}
	if own.Me.Role == panel.Admin {
		if err := c.Get(c, "/customers", &v); err != nil {
			return err
		}
	} else if v.People = []panel.User{own.Me}; own.Move != nil {
		own.Move.User = own.Me.ID
		v.Moves = []panel.Moving{*own.Move}
	}
	states := map[string]string{"going": tr("on its way", "yolda"), "away": tr("on its way", "yolda"), "moved": tr("old copy is there", "eski kopya duruyor"), "clearing": tr("not fully deleted", "tam silinmedi"), "failed": tr("not moved", "taşınamadı")}
	rows := [][]string{}
	for _, m := range v.Moves {
		for _, p := range v.People {
			if p.ID == m.User {
				rows = append(rows, []string{p.Email, m.From, m.To, when(m.At), states[m.State]})
			}
		}
	}
	return c.show(v.Moves, []string{tr("e-mail", "e-posta"), tr("from", "nereden"), tr("to", "nereye"), tr("when", "zaman"), tr("state", "durum")}, rows)
}

func accountOldRemove(c *cmd) error {
	all := map[string]bool{"anyway": c.on("anyway")}
	own, err := c.own()
	if err != nil {
		return err
	}
	if own.Me.Role != panel.Admin {
		if !strings.EqualFold(own.Me.Email, c.args[0]) && own.Me.Account != c.args[0] {
			return none("There is no account", "Böyle bir hesap yok:", c.args[0])
		}
		return c.done(c.Post(c, "/account/move/clear", all))
	}
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/move/clear", all))
}
