package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// importCommands bring accounts and websites over from other panels.
var importCommands = []command{
	{"import", core.T("imports from other panels, and how they stand", "başka panellerden aktarımlar ve durumları"), imports},
	{"import file FILE [--user EMAIL] [--domain DOMAIN] [--server NAME]", core.T("read a backup of cPanel, Plesk or CyberPanel, or an archive with one website (then with its domain)", "cPanel, Plesk ya da CyberPanel yedeğini ya da tek siteli bir arşivi oku (bu durumda alan adıyla)"), importFile},
	{"import from KIND SERVER FOLDER --domain DOMAIN --login NAME [--password P] [--key FILE] [--user EMAIL] [--server NAME]", core.T("copy a website from another server; KIND is sftp, ftps or ftp", "başka bir sunucudan site kopyala; KIND: sftp, ftps ya da ftp"), importFrom},
	{"import database FILE [--user EMAIL]", core.T("add an SQL dump to what was found", "bulunanlara bir SQL dökümü ekle"), importDump},
	{"import show [--user EMAIL]", core.T("what was found, and what cannot come along", "neler bulundu, neler gelemiyor"), importShow},
	{"import new [EMAIL] [--plan NAME] [--name NAME] [--account SHORT] [--parent EMAIL] [--invite] [--user EMAIL]", core.T("make a customer for what was found; without EMAIL with the address in the backup", "bulunanlar için müşteri oluştur; EMAIL yoksa yedekteki adresle"), importNew},
	{"import give EMAIL [--user EMAIL]", core.T("hand what was found to a customer who is there already", "bulunanları var olan bir müşteriye ver"), importGive},
	{"import start [--user EMAIL] [--site DOMAIN] [--database NAME] [--mailbox ADDRESS] [--dns DOMAIN]", core.T("take over what was found, or only parts of it", "bulunanları ya da yalnızca bir kısmını al"), importStart},
	{"import drop [--user EMAIL]", core.T("throw away what was read", "okunanları at"), importDrop},
}

type importPage struct {
	Import *panel.Import     `json:"import"`
	All    []panel.ImportRow `json:"all"`
	Person panel.User        `json:"person"`
}

// ofWhom is the account an import belongs to: --user, or whoever calls.
func (c *cmd) ofWhom() (int64, error) {
	if !c.on("user") {
		return 0, nil
	}
	p, err := c.person(c.get("user"))
	return p.ID, err
}

func importState(s string) string {
	return map[string]string{"new": tr("needs its domain", "alan adı gerekli"), "reading": tr("being read", "okunuyor"), "found": tr("ready to be taken over", "alınmaya hazır"), "working": tr("coming over", "aktarılıyor"),
		"done": tr("done", "tamam"), "partly": tr("not everything came over", "hepsi gelmedi"), "failed": tr("failed", "olmadı")}[s]
}

func imports(c *cmd) error {
	var v importPage
	if err := c.Get(c, "/import", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, i := range v.All {
		state := importState(i.State)
		if i.Error != nil {
			state += ": " + i.Error.In(locale)
		}
		rows = append(rows, []string{i.Email, i.Name, when(i.At), state})
	}
	return c.show(v.All, []string{tr("account", "hesap"), tr("from", "nereden"), tr("when", "zaman"), tr("state", "durum")}, rows)
}

func importFile(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	f, err := os.Open(c.args[0])
	if err != nil {
		return core.Bad("file", core.Tf("%s cannot be read.", "%s okunamıyor.", c.args[0])).With(err)
	}
	defer f.Close()
	q := url.Values{"name": {filepath.Base(c.args[0])}, "domain": {c.get("domain")}, "user": {id(user)}}
	if c.on("server") {
		s, err := c.server()
		if err != nil {
			return err
		}
		q.Set("server", id(s))
	}
	if err := c.done(c.Send(c, "/import/file?"+q.Encode(), f)); err != nil || c.on("json") {
		return err
	}
	return c.tellFound(user)
}

func importFrom(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	in := struct {
		User int64 `json:"user"`
		panel.ImportFrom
	}{user, panel.ImportFrom{Kind: c.args[0], Host: c.args[1], Path: c.args[2], Domain: c.get("domain"), Login: c.get("login"), Password: c.get("password")}}
	if c.on("server") {
		if in.Server, err = c.server(); err != nil {
			return err
		}
	}
	if c.on("key") {
		b, err := os.ReadFile(c.get("key"))
		if err != nil {
			return core.Bad("key", core.Tf("%s cannot be read.", "%s okunamıyor.", c.get("key"))).With(err)
		}
		in.Key = string(b)
	}
	if err := c.done(c.Post(c, "/import/fetch", in)); err != nil || c.on("json") {
		return err
	}
	return c.tellFound(user)
}

func importDump(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	f, err := os.Open(c.args[0])
	if err != nil {
		return core.Bad("file", core.Tf("%s cannot be read.", "%s okunamıyor.", c.args[0])).With(err)
	}
	defer f.Close()
	return c.done(c.Send(c, "/import/dump?user="+id(user), f))
}

// importTo is what the page for handing an import on takes.
type importTo struct {
	User int64 `json:"user"`
	To   int64 `json:"to"`
	panel.NewPerson
}

func importNew(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	in := importTo{User: user, NewPerson: panel.NewPerson{Role: panel.Customer, Name: c.get("name"), Account: c.get("account"), Password: c.get("password"), Locale: locale, Invite: c.on("invite")}}
	if len(c.args) > 0 {
		in.Email = c.args[0]
	}
	if in.Plan, in.Parent, err = c.planAndParent(in.Role); err != nil {
		return err
	}
	return c.done(c.Post(c, "/import/give", in))
}

func importGive(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	to, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/import/give", importTo{User: user, To: to.ID}))
}

func (c *cmd) importOf(user int64) (*panel.Import, error) {
	var v importPage
	if err := c.Get(c, "/import?user="+id(user), &v); err != nil {
		return nil, err
	}
	if v.Import == nil {
		return nil, errors.New(tr("There is no import for this account.", "Bu hesap için bir aktarım yok."))
	}
	return v.Import, nil
}

func importShow(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	return c.tellFound(user)
}

// tellFound prints what an import has to offer, and what will be missing.
func (c *cmd) tellFound(user int64) error {
	i, err := c.importOf(user)
	if err != nil {
		return err
	}
	rows := [][]string{}
	add := func(kind, name, more string) { rows = append(rows, []string{kind, name, more}) }
	if i.Found != nil {
		a := i.Found.Parcel
		for _, s := range a.Sites {
			add(tr("website", "site"), core.ShowDomain(s.Domain), "PHP "+s.PHP.Version)
		}
		for _, d := range a.Databases {
			add(tr("database", "veritabanı"), d.Name, "")
		}
		for _, m := range a.Mail {
			for _, b := range m.Boxes {
				add(tr("mailbox", "posta kutusu"), b.Address, "")
			}
			for _, f := range m.Aliases {
				add(tr("forward", "yönlendirme"), f.From, fmt.Sprint(f.To))
			}
		}
		for _, z := range a.Zones {
			add("DNS", core.ShowDomain(z.Name), strconv.Itoa(len(z.Records))+" "+tr("records", "kayıt"))
		}
		for _, j := range a.Jobs {
			add(tr("job", "iş"), j.Command, j.When)
		}
		for _, f := range a.FTP {
			add("FTP", f.Name, f.Path)
		}
	}
	if err := c.show(i, []string{tr("what", "ne"), tr("name", "ad"), ""}, rows); err != nil || c.on("json") {
		return err
	}
	fmt.Println("● " + importState(i.State))
	if i.Error != nil {
		fmt.Println("▲ " + i.Error.In(locale))
	}
	if i.Found != nil {
		for _, b := range i.Found.Boxes {
			fmt.Println("▲ " + b + ": " + tr("needs a new password", "yeni parola istiyor"))
		}
		for _, d := range i.Found.Lost {
			fmt.Println("▲ " + d + ": " + tr("needs a new password", "yeni parola istiyor"))
		}
		for _, n := range i.Found.Notes {
			fmt.Println("▲ " + n.In(locale))
		}
	}
	for _, s := range i.Short {
		fmt.Println("▲ " + s.In(locale))
	}
	return nil
}

func importStart(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	in := struct {
		User int64 `json:"user"`
		panel.Pick
	}{User: user}
	in.All = !c.on("site") && !c.on("database") && !c.on("mailbox") && !c.on("dns")
	if c.on("site") {
		i, err := c.importOf(user)
		if err != nil {
			return err
		}
		if i.Found != nil {
			for _, s := range i.Found.Parcel.Sites {
				if s.Domain == c.get("site") || core.ShowDomain(s.Domain) == c.get("site") {
					in.Sites = append(in.Sites, s.ID)
				}
			}
		}
		if len(in.Sites) == 0 {
			return none("There is no website", "Böyle bir site yok:", c.get("site"))
		}
	}
	for name, to := range map[string]*[]string{"database": &in.Databases, "mailbox": &in.Boxes, "dns": &in.Zones} {
		if c.on(name) {
			*to = []string{c.get(name)}
		}
	}
	return c.done(c.Post(c, "/import/start", in))
}

func importDrop(c *cmd) error {
	user, err := c.ofWhom()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/import/drop", map[string]int64{"user": user}))
}
