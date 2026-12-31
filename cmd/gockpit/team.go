package main

import (
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// People who work in an account with a sign-in of their own.

type mate struct {
	panel.Mate
	What  core.Text `json:"what"`
	Where []string  `json:"websites"`
}

func (c *cmd) mates() (out struct {
	People []mate       `json:"people"`
	Roles  []panel.Role `json:"roles"`
	Parts  []panel.Part `json:"parts"`
}, err error) {
	return out, c.Get(c, "/team", &out)
}

func team(c *cmd) error {
	t, err := c.mates()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, m := range t.People {
		state := "●"
		if m.Paused {
			state = tr("paused", "duraklatıldı")
		}
		where, seen := tr("all", "hepsi"), tr("never", "hiç")
		if m.Rights.Only {
			where = strings.Join(m.Where, ", ")
		}
		if m.Seen > 0 {
			seen = when(m.Seen)
		}
		rows = append(rows, []string{m.Email, m.Name, m.What.In(locale), where, seen, state})
	}
	return c.show(t.People, []string{tr("e-mail", "e-posta"), tr("name", "ad"), tr("may", "yetkisi"), tr("websites", "siteler"), tr("last here", "son ziyaret"), tr("state", "durum")}, rows)
}

func (c *cmd) mate(email string) (mate, error) {
	t, err := c.mates()
	if err != nil {
		return mate{}, err
	}
	for _, m := range t.People {
		if strings.EqualFold(m.Email, email) {
			return m, nil
		}
	}
	return mate{}, none("There is nobody in the team with this address:", "Ekipte bu adresle kimse yok:", email)
}

func listed(s string) []string {
	return slices.DeleteFunc(strings.Split(s, ","), func(x string) bool { return strings.TrimSpace(x) == "" })
}

func teamSave(add bool) func(*cmd) error {
	return func(c *cmd) error {
		in, path := map[string]any{"email": c.args[0]}, "/team"
		if add {
			in["invite"], in["locale"] = c.on("invite"), locale
			if in["name"], _, _ = strings.Cut(c.args[0], "@"); c.get("may") == "" && !c.on("parts") {
				t, err := c.mates()
				if err != nil {
					return err
				}
				rows := [][]string{}
				for _, r := range t.Roles {
					rows = append(rows, []string{"--may " + r.Key, r.Title.In(locale), r.Note.In(locale)})
				}
				for _, p := range t.Parts {
					rows = append(rows, []string{"--parts " + p.Key, p.Title.In(locale), p.Note.In(locale)})
				}
				rows = append(rows, []string{"--sites a.com,b.com", tr("Only these websites", "Yalnızca bu siteler"), tr("The panel hides the others. A program put into a website cannot read them, but it can stop them. Only an account of its own keeps people apart for certain", "Panel diğerlerini gizler. Bir siteye konan program onları okuyamaz ama durdurabilir. Kesin ayrım için ayrı bir hesap gerekir")})
				if err := c.show(nil, nil, rows); err != nil {
					return err
				}
				return say("Say what this person may do.", "Bu kişinin ne yapabileceğini yazın.")
			}
		} else {
			m, err := c.mate(c.args[0])
			if err != nil {
				return err
			}
			delete(in, "email")
			path += "/" + id(m.ID)
			if c.on("email") {
				in["email"] = c.get("email")
			}
		}
		for flag, key := range map[string]string{"name": "name", "may": "role", "password": "password"} {
			if c.get(flag) != "" {
				in[key] = c.get(flag)
			}
		}
		if c.on("parts") {
			in["role"], in["parts"] = panel.RoleOwn, listed(c.get("parts"))
		}
		if c.on("look") {
			in["look"] = c.get("look") != "off"
		}
		if c.on("sites") {
			in["websites"] = listed(strings.TrimSpace(strings.TrimPrefix(c.get("sites"), "all")))
		}
		return c.done(c.Post(c, path, in))
	}
}

func teamDo(what string, in any) func(*cmd) error {
	return func(c *cmd) error {
		m, err := c.mate(c.args[0])
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/team/"+id(m.ID)+"/"+what, in))
	}
}
