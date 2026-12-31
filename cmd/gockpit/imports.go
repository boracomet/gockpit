package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

var importCommands = []command{
	{"imports", core.T("what was brought from other panels", "başka panellerden getirilenler"), imports},
	{"imports add FILE [--sql DUMP] [--domain DOMAIN] [--server NAME]", core.T("look into a backup of cPanel, Plesk or CyberPanel, or into the files of one site; changes nothing yet", "cPanel, Plesk ya da CyberPanel yedeğinin veya tek sitenin dosyalarının içine bak; henüz bir şey değişmez"), importAdd},
	{"imports fetch DOMAIN ADDRESS [--password P] [--key FILE] [--sql DUMP] [--server NAME]", core.T("copy the files of a site from another server; ADDRESS is sftp://user@server/folder, or ftps:// or ftp://", "sitenin dosyalarını başka sunucudan kopyala; ADDRESS sftp://kullanici@sunucu/klasor ya da ftps:// veya ftp://"), importFetch},
	{"imports show NUMBER", core.T("what is in it, and what does not come along", "içinde ne var, neler gelmiyor"), importShow},
	{"imports take NUMBER [--to ACCOUNT] [--email EMAIL] [--name NAME] [--plan NAME]", core.T("give it to a customer, or to a new one", "bir müşteriye ya da yeni bir müşteriye ver"), importTake},
	{"imports remove NUMBER --yes", core.T("delete what was unpacked", "açılan dosyaları sil"), importRemove},
}

func init() { commands = append(commands, importCommands...) }

func (c *cmd) imports() ([]panel.Import, error) {
	var v struct {
		Imports []panel.Import `json:"imports"`
	}
	return v.Imports, c.Get(c, "/imports", &v)
}

// importState says how far an import is.
func importState(i panel.Import) string {
	if i.State == "ready" && i.Error != nil {
		return tr("not finished", "bitmedi")
	}
	return map[string]string{"new": tr("waits for files", "dosya bekliyor"), "looking": tr("looking", "bakılıyor"), "ready": tr("ready", "hazır"), "importing": tr("importing", "aktarılıyor"), "done": "●"}[i.State]
}

func imports(c *cmd) error {
	all, err := c.imports()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, i := range all {
		rows = append(rows, []string{id(i.ID), core.ShowDomain(i.Title()), i.KindName(), when(i.Created), importState(i)})
	}
	return c.show(all, []string{tr("number", "numara"), tr("domain", "alan adı"), tr("from", "nereden"), tr("made", "tarih"), tr("state", "durum")}, rows)
}

// newImport makes one, lets send fill it and shows what is in it. One that could not be read is taken away again.
func (c *cmd) newImport(domain string, send func(at string) error) error {
	server, err := c.server()
	if err != nil {
		return err
	}
	d, err := c.Post(c, "/imports", map[string]any{"server": server, "domain": domain})
	if err != nil {
		return err
	}
	var made struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(d.Data, &made); err != nil {
		return err
	}
	at := "/imports/" + id(made.ID)
	if err := send(at); err != nil {
		_, _ = c.Post(c, at+"/remove", nil)
		return err
	}
	if dump := c.get("sql"); dump != "" {
		if err := c.sendFile(at+"/dump", dump); err != nil {
			fmt.Fprintln(os.Stderr, "! "+dump+": "+err.Error())
		}
	}
	return c.importOne(made.ID)
}

func (c *cmd) sendFile(at, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	d, err := c.Upload(c, at, f)
	if err != nil {
		return err
	}
	return c.Watch(c, d.Task, c.talk)
}

func (c *cmd) talk(s string) {
	if !c.on("json") {
		fmt.Print(s)
	}
}

func importAdd(c *cmd) error {
	return c.newImport(c.get("domain"), func(at string) error { return c.sendFile(at+"/archive", c.args[0]) })
}

func importFetch(c *cmd) error {
	u, err := url.Parse(c.args[1])
	if err != nil || u.Host == "" || !slices.Contains([]string{"sftp", "ftps", "ftp"}, u.Scheme) {
		return say("Write the address like sftp://user@server/folder.", "Adresi sftp://kullanici@sunucu/klasor biçiminde yazın.")
	}
	in := panel.Fetch{Login: bridge.Login{Kind: u.Scheme, Host: u.Host, User: u.User.Username(), Password: c.get("password")}, Path: strings.TrimPrefix(u.Path, "/~/"), Domain: c.args[0]}
	if p, ok := u.User.Password(); ok && in.Password == "" {
		in.Password = p
	}
	if k := c.get("key"); k != "" {
		raw, err := os.ReadFile(k)
		if err != nil {
			return err
		}
		in.Key = string(raw)
	}
	return c.newImport(in.Domain, func(at string) error {
		d, err := c.Post(c, at+"/fetch", in)
		if err != nil {
			return err
		}
		return c.Watch(c, d.Task, c.talk)
	})
}

func (c *cmd) importNumber() (int64, error) {
	n, err := strconv.ParseInt(c.args[0], 10, 64)
	if err != nil {
		return 0, none("There is no import", "Böyle bir içe aktarma yok:", c.args[0])
	}
	return n, nil
}

func importShow(c *cmd) error {
	n, err := c.importNumber()
	if err != nil {
		return err
	}
	return c.importOne(n)
}

func (c *cmd) importOne(n int64) error {
	var v struct {
		Import panel.Import `json:"import"`
	}
	if err := c.Get(c, "/imports/"+id(n), &v); err != nil {
		return err
	}
	i := v.Import
	rows := [][]string{{tr("number", "numara"), id(i.ID)}, {tr("state", "durum"), importState(i)}}
	add := func(what, name string) { rows = append(rows, []string{what, name}) }
	if i.Error != nil {
		add(tr("error", "hata"), i.Error.In(locale))
	}
	if f := i.Found; f != nil {
		add(tr("from", "nereden"), strings.TrimSpace(i.KindName()+" "+size(f.Size)))
		for _, s := range f.Parcel.Sites {
			add(tr("website", "site"), strings.TrimSpace(core.ShowDomain(s.Domain)+" "+string(s.Kind)+" "+s.PHP.Version))
		}
		for _, d := range f.Parcel.Databases {
			add(tr("database", "veritabanı"), d.Name)
		}
		for _, m := range f.Parcel.Mail {
			for _, b := range m.Boxes {
				add(tr("mailbox", "posta kutusu"), b.Address)
			}
			for _, a := range m.Aliases {
				add(tr("forward", "yönlendirme"), a.From+" → "+strings.Join(a.To, ", "))
			}
		}
		for _, z := range f.Parcel.Zones {
			add("DNS", core.ShowDomain(z.Name)+" "+strconv.Itoa(len(z.Records)))
		}
		for _, j := range f.Parcel.Jobs {
			add(tr("job", "iş"), j.When+" "+j.Command)
		}
		for _, x := range f.Parcel.FTP {
			add("FTP", x.Name)
		}
		for _, t := range f.Notes {
			add("!", t.In(locale))
		}
	}
	return c.show(i, nil, rows)
}

func importTake(c *cmd) error {
	n, err := c.importNumber()
	if err != nil {
		return err
	}
	in := struct {
		User int64 `json:"user"`
		panel.NewPerson
	}{}
	people, plans, err := c.people()
	if err != nil {
		return err
	}
	if to := c.get("to"); to != "" {
		at := slices.IndexFunc(people, func(p panel.User) bool { return strings.EqualFold(p.Email, to) || p.Account == to })
		if at < 0 {
			return none("There is no account", "Böyle bir hesap yok:", to)
		}
		in.User = people[at].ID
	} else {
		in.Email, in.Name, in.Locale = c.get("email"), c.get("name"), locale
		if in.Email == "" {
			return say("Say who gets it: --to ACCOUNT, or --email for a new customer.", "Kimin olacağını yazın: --to HESAP ya da yeni müşteri için --email.")
		}
		if in.Name == "" {
			in.Name, _, _ = strings.Cut(in.Email, "@")
		}
		for _, p := range plans {
			if p.Role == panel.Customer && in.Plan == 0 && (c.get("plan") == "" || strings.EqualFold(p.Name, c.get("plan"))) {
				in.Plan = p.ID
			}
		}
	}
	d, err := c.Post(c, "/imports/"+id(n)+"/take", in)
	if err == nil && len(d.Show) > 0 && !c.on("json") { // also when something does not work out later
		for _, s := range d.Show {
			fmt.Printf("  %s: %s\n", s.Name, s.Value)
		}
		d.Show = nil
	}
	return c.done(d, err)
}

func importRemove(c *cmd) error {
	n, err := c.importNumber()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/imports/"+id(n)+"/remove", nil))
}
