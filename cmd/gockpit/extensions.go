package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func extensionCommands() []command {
	return []command{
		{"extensions", core.T("programs of others in the menu", "menüdeki başka programlar"), extensions},
		{"extensions add NAME URL [--for customer|reseller|admin] [--about TEXT]", core.T("put one into the menu; --for says who sees it", "menüye bir program koy; --for kimin göreceğini söyler"), extensionAdd},
		{"extensions set NAME [--name NEW] [--url URL] [--for WHO] [--about TEXT] [--off on|off]", core.T("change one, or switch it off", "birini değiştir ya da kapat"), extensionSet},
		{"extensions open NAME", core.T("an address that opens it for one minute", "bir dakika boyunca açan adres"), extensionOpen},
		{"extensions secret NAME", core.T("a new secret for the tickets", "biletler için yeni gizli anahtar"), extensionDo("secret")},
		{"extensions remove NAME", core.T("take it out of the menu", "menüden kaldır"), extensionDo("remove")},
	}
}

func (c *cmd) extensions() ([]panel.Extension, error) {
	var v struct {
		Extensions []panel.Extension `json:"extensions"`
	}
	err := c.Get(c, "/extensions", &v)
	return v.Extensions, err
}

func (c *cmd) extensionAt(name string) (string, error) {
	all, err := c.extensions()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(all, func(e panel.Extension) bool { return strings.EqualFold(e.Name, name) || id(e.ID) == name })
	if i < 0 {
		return "", none("There is no extension", "Böyle bir eklenti yok:", name)
	}
	return "/extensions/" + id(all[i].ID), nil
}

func extensions(c *cmd) error {
	all, err := c.extensions()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, e := range all {
		state := "●"
		if e.Off {
			state = "○"
		}
		rows = append(rows, []string{id(e.ID), e.Name, e.Who, e.URL, state})
	}
	return c.show(all, []string{"id", tr("name", "ad"), tr("for", "kimin için"), tr("address", "adres"), ""}, rows)
}

func extensionAdd(c *cmd) error {
	in := map[string]any{"name": c.args[0], "url": c.args[1], "about": c.get("about")}
	if c.on("for") {
		in["who"] = c.get("for")
	}
	return c.done(c.Post(c, "/extensions", in))
}

func extensionSet(c *cmd) error {
	at, err := c.extensionAt(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{}
	for flag, key := range map[string]string{"name": "name", "url": "url", "about": "about", "for": "who"} {
		if c.on(flag) {
			in[key] = c.get(flag)
		}
	}
	if c.on("off") {
		in["off"] = c.get("off") != "off"
	}
	return c.done(c.Post(c, at, in))
}

func extensionOpen(c *cmd) error {
	at, err := c.extensionAt(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		URL string `json:"url"`
	}
	if err := c.Get(c, at+"/open", &v); err != nil {
		return err
	}
	fmt.Println(v.URL)
	return nil
}

func extensionDo(what string) func(c *cmd) error {
	return func(c *cmd) error {
		at, err := c.extensionAt(c.args[0])
		if err != nil {
			return err
		}
		return c.done(c.Post(c, at+"/"+what, nil))
	}
}
