package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

func (c *cmd) mailDomains() ([]panel.MailDomain, error) {
	var v struct {
		Domains []panel.MailDomain `json:"domains"`
	}
	err := c.Get(c, "/mail", &v)
	return v.Domains, err
}

func (c *cmd) mailDomain(name string) (panel.MailDomain, error) {
	all, err := c.mailDomains()
	if err != nil {
		return panel.MailDomain{}, err
	}
	d, err := core.Domain("domain", name)
	if err != nil {
		return panel.MailDomain{}, err
	}
	for _, m := range all {
		if m.Name == d {
			return m, nil
		}
	}
	return panel.MailDomain{}, none("This domain has no mail here:", "Bu alan adının burada e-postası yok:", name)
}

func mailList(c *cmd) error {
	all, err := c.mailDomains()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, d := range all {
		for _, b := range d.Boxes {
			limit := tr("no limit", "sınırsız")
			if b.Quota > 0 {
				limit = size(int64(b.Quota) << 20)
			}
			rows = append(rows, []string{b.Address, size(b.Used) + " / " + limit})
		}
		for _, a := range d.Alias {
			rows = append(rows, []string{a.From, "→ " + strings.Join(a.To, ", ")})
		}
		if len(d.Boxes)+len(d.Alias) == 0 {
			rows = append(rows, []string{core.ShowDomain(d.Name), "-"})
		}
	}
	return c.show(all, nil, rows)
}

func mailAdd(c *cmd) error {
	return c.done(c.Post(c, "/mail", map[string]string{"domain": c.args[0]}))
}

// mailAt finds a mailbox and its address in the panel.
func (c *cmd) mailAt(address string) (b panel.Mailbox, at string, err error) {
	name, domain, ok := strings.Cut(strings.ToLower(address), "@")
	if !ok {
		return b, "", say("Write the whole address.", "Adresin tamamını yazın.")
	}
	d, err := c.mailDomain(domain)
	if err != nil {
		return b, "", err
	}
	for _, b := range d.Boxes {
		if b.Address == name+"@"+d.Name {
			return b, "/mail/" + id(d.ID) + "/boxes/" + id(b.ID), nil
		}
	}
	return b, "/mail/" + id(d.ID) + "/boxes", none("There is no such mailbox:", "Böyle bir posta kutusu yok:", address)
}

func mailBox(c *cmd) error {
	b, at, err := c.mailAt(c.args[0])
	if err != nil && at == "" {
		return err
	}
	quota := 1024
	if q := c.get("quota"); q != "" {
		if quota, err = strconv.Atoi(q); err != nil {
			return say("--quota is a number of megabytes.", "--quota megabayt cinsinden bir sayıdır.")
		}
	}
	password := c.get("password")
	if b.ID == 0 {
		if password == "" {
			password = core.Password()
			defer func() { fmt.Printf("  %s: %s\n", tr("Password", "Parola"), password) }()
		}
		name, _, _ := strings.Cut(c.args[0], "@")
		return c.done(c.Post(c, at, panel.SaveBox{Name: name, Password: password, Quota: quota}))
	}
	if password == "" && c.get("quota") == "" {
		return say("This mailbox is there already. Change it with --password or --quota.", "Bu posta kutusu zaten var. --password ya da --quota ile değiştirin.")
	}
	if password != "" {
		if err := c.done(c.Post(c, at+"/password", map[string]string{"password": password})); err != nil || c.get("quota") == "" {
			return err
		}
	}
	return c.done(c.Post(c, at+"/size", map[string]any{"quota": quota, "off": b.Off}))
}

func mailOpen(c *cmd) error {
	_, at, err := c.mailAt(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		URL string `json:"url"`
	}
	if err := c.Get(c, at+"/open", &v); err != nil {
		return err
	}
	return c.show(v, nil, [][]string{{v.URL}})
}

func mailAway(c *cmd) error {
	b, at, err := c.mailAt(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, at+"/away", panel.Away{On: !c.on("off"), Subject: cmp.Or(c.get("subject"), b.Subject), Text: cmp.Or(c.get("text"), b.Reply, b.Kept), From: c.get("from"), Until: c.get("until")}))
}

func mailSpam(c *cmd) error {
	var now core.SpamRules
	at := ""
	if strings.Contains(c.args[0], "@") {
		b, path, err := c.mailAt(c.args[0])
		if err != nil {
			return err
		}
		now, at = b.Spam, path+"/spam"
	} else {
		d, err := c.mailDomain(c.args[0])
		if err != nil {
			return err
		}
		now, at = d.Spam, "/mail/"+id(d.ID)+"/spam"
	}
	if !c.on("strength") && !c.on("allow") && !c.on("block") && !c.on("forget") {
		return c.show(now, nil, [][]string{{tr("how strict", "ne kadar sıkı"), cmp.Or(now.Strength, "-")}, {tr("never spam", "asla spam değil"), strings.Join(now.Allow, ", ")}, {tr("always spam", "her zaman spam"), strings.Join(now.Block, ", ")}})
	}
	if c.on("strength") {
		now.Strength = c.get("strength")
	}
	gone := core.SpamRules{Allow: names(c.get("forget"))}
	if err := gone.Check(); err != nil {
		return err
	}
	without := func(l []string) []string {
		return slices.DeleteFunc(l, func(s string) bool { return slices.Contains(gone.Allow, s) })
	}
	now.Allow, now.Block = append(without(now.Allow), names(c.get("allow"))...), append(without(now.Block), names(c.get("block"))...)
	return c.done(c.Post(c, at, map[string]any{"strength": now.Strength, "allow": now.Allow, "block": now.Block}))
}

// names cuts a list with commas.
func names(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func mailFilter(c *cmd) error {
	b, at, err := c.mailAt(c.args[0])
	if err != nil {
		return err
	}
	if n := c.get("remove"); n != "" || c.on("remove") {
		if n == "" && len(c.args) > 1 {
			n = c.args[1]
		}
		k, err := strconv.Atoi(n)
		if err != nil || k < 1 || k > len(b.Filters) {
			return say("Write the number of the filter from the list.", "Listedeki süzgecin numarasını yazın.")
		}
		return c.done(c.Post(c, at+"/filters/remove", map[string]any{"n": k - 1, "has": b.Filters[k-1].Has}))
	}
	if !c.on("has") {
		rows := [][]string{}
		for i, f := range b.Filters {
			rows = append(rows, []string{strconv.Itoa(i + 1), f.In, f.Has, f.Do, f.To})
		}
		return c.show(b.Filters, []string{"", tr("look at", "bakılan"), tr("contains", "içeren"), tr("then", "o zaman"), ""}, rows)
	}
	f := core.MailFilter{In: cmp.Or(c.get("in"), "from"), Has: c.get("has"), Do: "trash"}
	switch {
	case c.on("folder"):
		f.Do, f.To = "move", c.get("folder")
	case c.on("forward"):
		f.Do, f.To = "forward", c.get("forward")
	case !c.on("trash"):
		return say("Say what to do with it: --folder, --forward or --trash.", "Ne yapılacağını yazın: --folder, --forward ya da --trash.")
	}
	return c.done(c.Post(c, at+"/filters", f))
}

func mailServer(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	at := "/servers/" + id(s) + "/mail"
	in := map[string]any{}
	for _, k := range []string{"lists", "grey"} {
		if c.on(k) {
			in[k] = c.get(k) != "off"
		}
	}
	if len(in) > 0 {
		return c.done(c.Post(c, at, in))
	}
	var v struct {
		Switches core.MailSwitches `json:"switches"`
	}
	if err := c.Get(c, at, &v); err != nil {
		return err
	}
	word := map[bool]string{true: tr("on", "açık"), false: tr("off", "kapalı")}
	return c.show(v.Switches, nil, [][]string{{"lists", word[!v.Switches.NoLists]}, {"grey", word[!v.Switches.NoGrey]}})
}

func mailForward(c *cmd) error {
	name, domain, _ := strings.Cut(c.args[0], "@")
	d, err := c.mailDomain(domain)
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/mail/"+id(d.ID)+"/aliases", map[string]string{"name": name, "to": strings.Join(c.args[1:], "\n")}))
}

func mailRemove(c *cmd) error {
	address := strings.ToLower(c.args[0])
	_, domain, _ := strings.Cut(address, "@")
	d, err := c.mailDomain(domain)
	if err != nil {
		return err
	}
	for _, b := range d.Boxes {
		if b.Address == address {
			return c.done(c.Post(c, "/mail/"+id(d.ID)+"/boxes/"+id(b.ID)+"/remove", nil))
		}
	}
	for _, a := range d.Alias {
		if a.From == address {
			return c.done(c.Post(c, "/mail/"+id(d.ID)+"/aliases/"+id(a.ID)+"/remove", nil))
		}
	}
	return none("There is no mailbox or forward:", "Böyle bir posta kutusu ya da yönlendirme yok:", c.args[0])
}

func mailQueue(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	at := "/servers/" + id(s) + "/queue"
	if len(c.args) > 0 {
		if !slices.Contains([]string{"send", "empty"}, c.args[0]) {
			return say("Write send or empty.", "send ya da empty yazın.")
		}
		return c.done(c.Post(c, at+"/"+c.args[0], map[string]string{}))
	}
	var in struct {
		Queue struct {
			List []engine.Waiting `json:"list"`
			All  int              `json:"all"`
		} `json:"queue"`
	}
	if err := c.Get(c, at, &in); err != nil {
		return err
	}
	rows := [][]string{}
	for _, w := range in.Queue.List {
		for _, t := range w.To {
			rows = append(rows, []string{w.From, t.Address, t.Why})
		}
	}
	if len(rows) == 0 && !c.on("json") {
		fmt.Println(tr("No mail waits.", "Bekleyen posta yok."))
		return nil
	}
	return c.show(in.Queue, []string{tr("from", "gönderen"), tr("to", "alıcı"), tr("why it waits", "neden bekliyor")}, rows)
}

func mailRecords(c *cmd) error {
	d, err := c.mailDomain(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		Records []core.Record `json:"records"`
		More    []core.Record `json:"more"`
	}
	if err := c.Get(c, "/mail/"+id(d.ID)+"/dns", &v); err != nil {
		return err
	}
	return records(c, append(v.Records, v.More...))
}

func mailSetup(c *cmd) error {
	_, domain, ok := strings.Cut(c.args[0], "@")
	if !ok {
		domain = c.args[0]
	}
	d, err := c.mailDomain(domain)
	if err != nil {
		return err
	}
	var v struct {
		Place core.MailPlace `json:"place"`
	}
	if err := c.Get(c, "/mail/"+id(d.ID)+"/setup", &v); err != nil {
		return err
	}
	rows := [][]string{
		{tr("user name", "kullanıcı adı"), c.args[0]}, {tr("receiving (IMAP)", "gelen (IMAP)"), v.Place.Host + ", 993, SSL/TLS"},
		{tr("sending (SMTP)", "giden (SMTP)"), v.Place.Host + ", 465, SSL/TLS"},
	}
	if v.Place.Web != "" {
		rows = append(rows, []string{tr("page for everybody", "herkes için sayfa"), v.Place.Web + "/setup"})
	}
	return c.show(v.Place, nil, rows)
}

func mailCert(c *cmd) error {
	d, err := c.mailDomain(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/mail/"+id(d.ID)+"/certificate", nil))
}
