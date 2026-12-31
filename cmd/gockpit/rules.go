package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// Rules about addresses and files, and files of other servers.

func siteAddress(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	b := "/sites/" + id(s.ID) + "/rules"
	if len(c.args) == 1 {
		if as := c.get("as"); as != "" {
			switch as {
			case "nginx":
				fmt.Print(s.Rules.Server(s.Domain))
			case "litespeed", "openlitespeed":
				fmt.Print(s.Rules.LiteSpeed())
			case "htaccess":
				fmt.Print(s.Rules.Htaccess())
			default:
				return say("Say htaccess, nginx or litespeed.", "htaccess, nginx ya da litespeed yazın.")
			}
			return nil
		}
		rows := [][]string{}
		for i, m := range s.Rules.Moves {
			var when []string
			for _, q := range m.If {
				when = append(when, q.Says().In(locale))
			}
			off := ""
			if m.Off {
				off = tr("off", "kapalı")
			}
			rows = append(rows, []string{fmt.Sprint(i + 1), m.Says().In(locale), strings.Join(when, " · "), m.Note, off})
		}
		for _, h := range s.Rules.Headers {
			rows = append(rows, []string{"", h.Name + ": " + h.Value, core.FilesSay(h.Files).In(locale), "", ""})
		}
		for _, k := range s.Rules.Keep {
			what := k.Type
			if what == "" {
				what = core.FilesSay(k.Files).In(locale)
			}
			rows = append(rows, []string{"", tr("browsers keep: ", "tarayıcı saklar: ") + core.Span(k.Time).In(locale), what, "", ""})
		}
		return c.show(s.Rules, []string{"#", tr("does", "ne yapar"), tr("only if", "yalnızca"), tr("note", "not"), ""}, rows)
	}
	switch what := c.args[1]; what {
	case "up", "down", "on", "off", "remove":
		n := 0
		if len(c.args) > 2 {
			n, _ = strconv.Atoi(c.args[2])
		}
		if n < 1 {
			return say("Say the number of the rule. “sites address DOMAIN” lists them.", "Kuralın numarasını yazın. “sites address ALANADI” hepsini listeler.")
		}
		return c.done(c.Post(c, b+"/do/"+what, map[string]any{"at": n}))
	case "clear":
		return c.done(c.Post(c, b+"/do/clear", nil))
	case "ready":
		if len(c.args) > 2 {
			return c.done(c.Post(c, b+"/ready", map[string]any{"name": c.args[2], "address": c.get("from")}))
		}
		rows := [][]string{}
		for _, r := range core.RulesReady {
			rows = append(rows, []string{r.Name, r.Title.In(locale)})
		}
		return c.show(core.RulesReady, []string{tr("name", "ad"), tr("what it does", "ne yapar")}, rows)
	}
	in := map[string]any{"path": c.args[1], "how": "same", "code": 301, "note": c.get("note")}
	if h := c.get("match"); h != "" {
		in["how"] = h
	}
	if len(c.args) > 2 {
		in["to"] = c.args[2]
	}
	if n := c.get("code"); n != "" {
		if in["code"], err = strconv.Atoi(n); err != nil {
			return say("--code needs a number such as 301.", "--code için 301 gibi bir sayı yazın.")
		}
	}
	return c.done(c.Post(c, b+"/move", in))
}

func siteHeader(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	if len(c.args) < 2 {
		return say("Say the name of the header.", "Başlığın adını yazın.")
	}
	b := "/sites/" + id(s.ID) + "/rules"
	if c.on("remove") {
		for i, h := range s.Rules.Headers {
			if strings.EqualFold(h.Name, c.args[1]) {
				return c.done(c.Post(c, b+"/do/no-header", map[string]any{"at": i + 1}))
			}
		}
		return core.ErrNotFound
	}
	return c.done(c.Post(c, b+"/header", map[string]any{"name": c.args[1], "value": strings.Join(c.args[2:], " "), "files": c.get("files")}))
}

func siteKeep(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	if len(c.args) < 3 {
		return say("Say which files and how long: pictures 30d", "Hangi dosyalar ve ne kadar: pictures 30d")
	}
	n, ok := core.Seconds(c.args[2])
	if !ok {
		return say("Write the time as 30d, 12h or 3600.", "Süreyi 30d, 12h ya da 3600 biçiminde yazın.")
	}
	in := map[string]any{"files": c.args[1], "time": n}
	if strings.Contains(c.args[1], "/") && !strings.ContainsAny(c.args[1], `^$\(`) {
		in = map[string]any{"type": c.args[1], "time": n}
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/rules/keep", in))
}

// readFile reads a small text file, or what comes in when it is called -.
func readFile(name string) (string, error) {
	f := os.Stdin
	if name != "-" {
		var err error
		if f, err = os.Open(name); err != nil {
			return "", err
		}
		defer f.Close()
	}
	raw, err := io.ReadAll(io.LimitReader(f, 256<<10))
	return string(raw), err
}

func (c *cmd) taken(kind string, t *core.Taken) error {
	state := map[string]string{"taken": tr("taken over", "aktarılır"), "already": tr("not needed", "gerekmez"), "left": tr("LEFT OUT", "AKTARILAMAZ")}
	rows := [][]string{}
	for _, l := range t.Lines {
		text := []rune(l.Text)
		if len(text) > 70 {
			text = append(text[:69], '…')
		}
		rows = append(rows, []string{fmt.Sprint(l.At), string(text), state[l.State], l.Note.In(locale)})
	}
	if !c.on("json") {
		fmt.Println(tr("Read as", "Okunan biçim") + ": " + kind)
	}
	return c.show(t, []string{tr("line", "satır"), tr("it says", "yazan"), tr("here", "burada"), ""}, rows)
}

func siteFollow(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	what := map[string]string{"on": "follow", "off": "unfollow"}[strings.Join(c.args[1:], " ")]
	if what == "" {
		return say("Say on or off.", "on ya da off yazın.")
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/rules/do/"+what, nil))
}

func siteTake(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{"folder": c.get("folder"), "found": len(c.args) < 2, "take": c.on("yes")}
	if len(c.args) > 1 {
		if in["text"], err = readFile(c.args[1]); err != nil {
			return err
		}
	}
	b := "/sites/" + id(s.ID) + "/rules/read"
	d, err := c.Post(c, b, in)
	if err != nil || c.on("yes") {
		return c.done(d, err)
	}
	var v struct {
		Kind string
		Read core.Taken
	}
	if err := json.Unmarshal(d.Data, &v); err != nil {
		return err
	}
	if err := c.taken(v.Kind, &v.Read); err != nil || c.on("json") {
		return err
	}
	if v.Read.Something() {
		fmt.Println(tr("Nothing has changed yet. Say it again with --yes to take it over.", "Henüz hiçbir şey değişmedi. Aktarmak için --yes ile yeniden çalıştırın."))
	}
	return nil
}

// convert needs no server and no site: a file goes in, the same rules for another web server come out.
func convert(c *cmd) error {
	text, err := readFile(c.args[0])
	if err != nil {
		return err
	}
	kind, t := core.ReadRules(text, c.get("folder"))
	if err := t.Clean(); err != nil {
		return err
	}
	to := c.get("to")
	if to == "" {
		if to = "nginx"; kind == "nginx" {
			to = "htaccess"
		}
	}
	switch to {
	case "nginx":
		fmt.Print(t.Rules.Server(""))
	case "htaccess":
		fmt.Print(t.Rules.Htaccess())
	case "litespeed", "openlitespeed":
		fmt.Print(t.Rules.LiteSpeed())
	default:
		return say("Say htaccess, nginx or litespeed.", "htaccess, nginx ya da litespeed yazın.")
	}
	for _, l := range t.Lines {
		if l.State == "left" {
			fmt.Fprintf(os.Stderr, "%s %d: %s\n    %s\n", tr("left out, line", "aktarılamadı, satır"), l.At, l.Text, l.Note.In(locale))
		}
	}
	return nil
}
