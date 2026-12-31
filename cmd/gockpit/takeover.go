package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// Taking over the sites of an nginx or Apache that runs without a panel.

func takeover(c *cmd) error {
	in := map[string]any{"files": !c.on("no-files")}
	if len(c.args) > 0 {
		switch from := c.args[0]; from {
		case "here":
			in["here"] = true
		case "-":
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, core.MaxArchive+1))
			if err != nil {
				return err
			}
			in["text"] = string(raw)
		default:
			at, err := filepath.Abs(from)
			if err != nil {
				return err
			}
			if _, err := os.Stat(at); err != nil {
				return err
			}
			in["path"] = at
		}
	}
	if c.get("server") != "" {
		n, err := c.server()
		if err != nil {
			return err
		}
		in["server"] = n
	}
	if who := c.get("user"); who != "" {
		p, err := c.person(who)
		if err != nil {
			return err
		}
		in["user"] = p.ID
	}
	old := &core.Old{}
	if len(c.args) == 0 {
		var v struct {
			Old *core.Old `json:"old"`
		}
		if err := c.Get(c, "/takeover", &v); err != nil {
			return err
		}
		if v.Old == nil {
			return say("Say where the old settings are: “takeover here” for this server, or a folder or archive, such as /root/old/nginx.", "Eski ayarların yerini yazın: bu sunucu için “takeover here”, ya da /root/eski/nginx gibi bir klasör ya da arşiv.")
		}
		old = v.Old
	} else {
		d, err := c.Post(c, "/takeover/read", in)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(d.Data, old); err != nil {
			return err
		}
	}
	var ready []string
	for _, s := range old.Sites {
		if s.Why == (core.Text{}) {
			ready = append(ready, s.Site.Domain)
		}
	}
	if c.on("yes") {
		if in["sites"] = ready; c.get("sites") != "" {
			in["sites"] = core.Lines(strings.ReplaceAll(c.get("sites"), ",", "\n"))
		}
		return c.done(c.Post(c, "/takeover", in))
	}
	if c.on("json") {
		return c.show(old, nil, nil)
	}
	lines := func(title string, all []core.OldLine) {
		if len(all) == 0 {
			return
		}
		fmt.Printf("  %s (%d)\n", title, len(all))
		for _, l := range all {
			at := ""
			if l.At > 0 {
				at = fmt.Sprintf("%s:%d  ", l.File, l.At)
			}
			fmt.Printf("    %s%s\n", at, l.Text)
			if n := l.Note.In(locale); n != "" {
				fmt.Println("        " + n)
			}
		}
	}
	for _, s := range old.Sites {
		name := core.ShowDomain(s.Site.Domain)
		if name == "" {
			name = tr("a site without a name", "adı olmayan bir site")
		}
		fmt.Printf("● %s  (%s)\n", name, s.At)
		if s.Why != (core.Text{}) {
			fmt.Printf("  ▲ %s: %s\n", tr("Cannot be taken over", "Aktarılamaz"), s.Why.In(locale))
		}
		for _, f := range s.Facts() {
			fmt.Printf("  %s: %s\n", f.Title.In(locale), f.Value.In(locale))
		}
		lines(tr("Left out", "Aktarılamayanlar"), s.Left())
		lines(tr("A little different here", "Burada biraz farklı"), s.Near())
		if c.on("all") {
			lines(tr("Works the same", "Aynı şekilde çalışır"), s.Exact())
		} else if n := len(s.Exact()); n > 0 {
			fmt.Printf("  %s: %d\n", tr("Lines that work the same", "Aynı şekilde çalışan satırlar"), n)
		}
		fmt.Println()
	}
	if c.on("all") {
		lines(tr("Settings outside of the sites", "Sitelerin dışındaki ayarlar"), old.Lines)
	}
	if len(old.Sites) == 0 {
		fmt.Println(tr("There is no website in these settings.", "Bu ayarlarda web sitesi yok."))
	} else if len(ready) > 0 {
		fmt.Println(tr("Nothing has changed yet. Say it again with --yes to make these sites, or with --sites for only some of them.", "Henüz hiçbir şey değişmedi. Bu siteleri oluşturmak için --yes ile, yalnızca bazıları için --sites ile yeniden çalıştırın."))
	}
	return nil
}
