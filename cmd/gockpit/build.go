package main

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/boracomet/gockpit/internal/builder"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/panel"
)

// siteBuild is the site builder without a browser: begin, take in a whole website as a file, put it online. What --json
// prints is what --from reads.
func siteBuild(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	b := "/sites/" + id(s.ID) + "/build"
	did := false
	if c.on("start") {
		did = true
		if err := c.done(c.Post(c, b+"/start", map[string]any{"start": c.get("start"), "name": c.get("name"), "again": c.on("again")})); err != nil {
			return err
		}
	}
	if from := c.get("from"); from != "" {
		did = true
		var raw []byte
		if from == "-" {
			raw, err = io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
		} else {
			raw, err = os.ReadFile(from)
		}
		if err != nil {
			return err
		}
		var in builder.Site
		if err := json.Unmarshal(raw, &in); err != nil {
			return core.Bad("", core.Tf("This file is no website of the builder: %s", "Bu dosya oluşturucunun bir sitesi değil: %s", err.Error()))
		}
		if err := c.done(c.Post(c, b, map[string]any{"site": in})); err != nil {
			return err
		}
	}
	if c.on("forms") { // a form needs PHP
		did = true
		if err := c.done(c.Post(c, b+"/do/php", nil)); err != nil {
			return err
		}
	}
	if c.on("publish") {
		return c.done(c.Post(c, b+"/publish", map[string]any{"replace": c.on("replace")}))
	}
	if did {
		return nil
	}
	var v struct {
		Extra panel.Build `json:"extra"`
	}
	if err := c.Get(c, b, &v); err != nil {
		return err
	}
	if v.Extra.Not != nil {
		return core.Conflict(*v.Extra.Not)
	}
	if v.Extra.Site == nil {
		rows := [][]string{}
		for _, x := range builder.Starts {
			rows = append(rows, []string{x.Name, x.Title.In(locale), x.Note.In(locale)})
		}
		return c.show(v.Extra, []string{"--start", tr("for", "ne için"), ""}, rows)
	}
	rows := [][]string{}
	for _, p := range v.Extra.Site.Pages {
		var parts []string
		for _, t := range p.Parts {
			k, _ := builder.KindOf(t.Kind)
			parts = append(parts, k.Title.In(locale))
		}
		rows = append(rows, []string{p.File(), p.Title, strings.Join(parts, ", ")})
	}
	if err := c.show(v.Extra.Site, []string{tr("page", "sayfa"), tr("title", "başlık"), tr("parts", "bölümler")}, rows); err != nil || c.on("json") {
		return err
	}
	for _, x := range v.Extra.Left {
		if _, err := os.Stdout.WriteString(core.Tf("%s: %s left", "%s: %s tane kaldı", files.Look(x.Title), x.Left).In(locale) + "\n"); err != nil {
			return err
		}
	}
	if v.Extra.Open {
		_, err = os.Stdout.WriteString(tr("There are changes visitors do not see yet. --publish puts them online.", "Ziyaretçilerin henüz görmediği değişiklikler var. --publish yayımlar.") + "\n")
	}
	return err
}

func siteMessages(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	at := "/sites/" + id(s.ID) + "/messages"
	if x := c.get("remove"); c.on("remove") {
		if x == "" {
			return core.ErrNotFound
		}
		return c.done(c.Post(c, at+"/"+url.PathEscape(x)+"/remove", nil))
	}
	var v struct {
		Extra struct {
			Messages []builder.Message `json:"messages"`
		} `json:"extra"`
	}
	if err := c.Get(c, at, &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, m := range v.Extra.Messages {
		text := m.Text
		for _, x := range m.More {
			text = x.Title + ": " + x.Text + " · " + text
		}
		rows = append(rows, []string{m.ID, when(m.At), files.Look(m.Name), files.Look(m.Email), files.Look(strings.Join(strings.Fields(text), " "))})
	}
	return c.show(v.Extra.Messages, []string{"id", tr("when", "zaman"), tr("name", "ad"), tr("e-mail", "e-posta"), tr("message", "mesaj")}, rows)
}
