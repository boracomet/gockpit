package main

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// list finds a mailing list by its address.
func (c *cmd) mailList(address string) (at string, l core.MailList, err error) {
	name, domain, _ := strings.Cut(strings.ToLower(address), "@")
	d, err := c.mailDomain(domain)
	if err != nil {
		return "", l, err
	}
	for _, l := range d.Lists {
		if l.Name == name {
			return "/mail/" + id(d.ID) + "/lists/" + name, l, nil
		}
	}
	return "/mail/" + id(d.ID) + "/lists", l, core.ErrNotFound
}

func mailLists(c *cmd) error {
	d, err := c.mailDomain(c.args[0])
	if err != nil {
		return err
	}
	var rows [][]string
	for _, l := range d.Lists {
		rows = append(rows, []string{l.Name + "@" + d.Name, l.Title, map[bool]string{true: tr("everybody on it writes", "listedeki herkes yazar"), false: tr("for news", "duyurular için")}[l.Talk]})
	}
	return c.show(d.Lists, []string{tr("list", "liste"), tr("title", "başlık"), tr("kind", "tür")}, rows)
}

func mailListSave(c *cmd) error {
	at, l, err := c.mailList(c.args[0])
	name, _, _ := strings.Cut(c.args[0], "@")
	in := map[string]any{}
	if err != nil {
		if l.Name != "" || at == "" {
			return err
		}
		in["name"] = name
	}
	for _, k := range []string{"title", "owners", "writers"} {
		if c.on(k) {
			in[k] = c.get(k)
		}
	}
	switch {
	case c.on("talk"):
		in["kind"] = "talk"
	case c.on("news"):
		in["kind"] = "news"
	}
	for _, k := range []string{"join", "tag"} {
		if c.on(k) {
			in[k] = c.get(k) != "off"
		}
	}
	return c.done(c.Post(c, at, in))
}

func mailListPeople(c *cmd) error {
	at, _, err := c.mailList(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]string{"add": c.get("add"), "remove": c.get("remove")}
	if f := c.get("file"); f != "" {
		var raw []byte
		if f == "-" {
			raw, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		} else {
			raw, err = os.ReadFile(f)
		}
		if err != nil {
			return err
		}
		in["add"] += "\n" + string(raw)
	}
	if strings.TrimSpace(in["add"]+in["remove"]) != "" {
		return c.done(c.Post(c, at+"/people", in))
	}
	var v struct {
		People core.ListPeople `json:"people"`
	}
	if err := c.Get(c, at, &v); err != nil {
		return err
	}
	var rows [][]string
	for _, m := range v.People.Members {
		state := ""
		if m.Paused {
			state = tr("gets nothing, letters came back", "e-posta gitmiyor, geri geldi")
		}
		rows = append(rows, []string{m.Address, when(m.Since), state})
	}
	if v.People.Waiting > 0 {
		rows = append(rows, []string{strconv.Itoa(v.People.Waiting) + " " + tr("questions wait for an answer", "soru yanıt bekliyor"), "", ""})
	}
	return c.show(v.People, []string{tr("address", "adres"), tr("since", "ekleniş"), ""}, rows)
}

func mailListRemove(c *cmd) error {
	at, _, err := c.mailList(c.args[0])
	if err != nil {
		return err
	}
	if !c.on("yes") {
		return say("Add --yes to delete the list and forget who is on it.", "Listeyi silmek ve üyelerini unutmak için --yes ekleyin.")
	}
	return c.done(c.Post(c, at+"/remove", nil))
}
