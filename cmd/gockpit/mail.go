package main

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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
	for _, k := range []string{"box", "domain", "site", "list"} {
		if c.on("per-" + k) {
			n, err := strconv.Atoi(c.get("per-" + k))
			if err != nil {
				return say("Write a number.", "Bir sayı yazın.")
			}
			in[k] = n
		}
	}
	if len(in) > 0 {
		return c.done(c.Post(c, at, in))
	}
	var v struct {
		Settings panel.MailServer `json:"settings"`
	}
	if err := c.Get(c, at, &v); err != nil {
		return err
	}
	word := map[bool]string{true: tr("on", "açık"), false: tr("off", "kapalı")}
	l := v.Settings.Limits
	return c.show(v.Settings, nil, [][]string{{"lists", word[!v.Settings.NoLists]}, {"grey", word[!v.Settings.NoGrey]}, {"per-box", limitWord(l.Of("box:"))}, {"per-domain", limitWord(l.Of("domain:"))}, {"per-site", limitWord(l.Of("site:"))}, {"per-list", limitWord(l.Of("list:"))}})
}

func limitWord(n int) string {
	if n < 0 {
		return tr("no limit", "sınırsız")
	}
	return strconv.Itoa(n)
}

func mailTrace(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	var v struct {
		Letters []engine.Trail `json:"letters"`
	}
	if err := c.Get(c, "/servers/"+id(s)+"/trace?"+url.Values{"who": {c.args[0]}, "day": {c.get("day")}}.Encode(), &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, l := range v.Letters {
		rows = append(rows, []string{time.Unix(l.At, 0).Format("2006-01-02 15:04"), cmp.Or(l.From, "-"), "", l.Origin().In(locale)})
		for _, f := range l.To {
			rows = append(rows, []string{"", "", "→ " + f.Address, f.Words().In(locale)})
			if f.Why != "" && f.State != "sent" {
				rows = append(rows, []string{"", "", "", f.Why})
			}
		}
	}
	return c.show(v.Letters, []string{tr("when", "ne zaman"), tr("from", "gönderen"), tr("to", "alıcı"), tr("what happened", "ne oldu")}, rows)
}

func (c *cmd) senders() (at string, all []engine.Sending, err error) {
	s, err := c.server()
	if err != nil {
		return "", nil, err
	}
	at = "/servers/" + id(s) + "/sending"
	var v struct {
		Senders []engine.Sending `json:"senders"`
	}
	err = c.Get(c, at, &v)
	return at, v.Senders, err
}

func mailSending(c *cmd) error {
	_, all, err := c.senders()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, s := range all {
		held := ""
		if s.Held != 0 {
			held = tr("stopped", "durduruldu")
		}
		rows = append(rows, []string{s.Kind, s.Name, strconv.Itoa(s.Hour), limitWord(s.Limit), strconv.Itoa(s.Day), held})
	}
	return c.show(all, []string{"", tr("sender", "gönderen"), tr("this hour", "bu saat"), tr("limit", "sınır"), tr("this day", "bugün"), ""}, rows)
}

func mailRelease(c *cmd) error {
	at, all, err := c.senders()
	if err != nil {
		return err
	}
	for _, s := range all {
		if s.Held != 0 && (s.Name == c.args[0] || s.Key == c.args[0]) {
			return c.done(c.Post(c, at+"/release", map[string]string{"key": s.Key}))
		}
	}
	return say("This sender was not stopped.", "Bu gönderici durdurulmamış.")
}

func mailLimit(c *cmd) error {
	if len(c.args) < 2 {
		return say("Write the number too.", "Sayıyı da yazın.")
	}
	n, err := strconv.Atoi(c.args[1])
	if err != nil {
		return say("Write a number.", "Bir sayı yazın.")
	}
	s, err := c.server()
	if err != nil {
		return err
	}
	key := c.args[0]
	switch {
	case strings.Contains(key, ":"):
	case strings.Contains(key, "@"):
		key = "box:" + key
	case c.on("site"):
		x, err := c.site(key)
		if err != nil {
			return err
		}
		key = "site:" + id(x.ID)
	default:
		d, err := c.mailDomain(key)
		if err != nil {
			return err
		}
		key = "domain:" + d.Name
	}
	return c.done(c.Post(c, "/servers/"+id(s)+"/sending/limit", map[string]any{"key": key, "limit": n}))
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
	if v.Place.Dav != "" {
		rows = append(rows, []string{tr("calendar and contacts", "takvim ve kişiler"), v.Place.Dav})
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
