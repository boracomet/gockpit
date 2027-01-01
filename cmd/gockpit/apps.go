package main

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// Programs of the shop on the command line. An installed one is named by its address: example.com or example.com/blog.

func appCommands() []command {
	return []command{
		{"apps", core.T("the programs that are installed", "kurulu programlar"), apps},
		{"apps shop [WORD]", core.T("every program that can be installed", "kurulabilecek bütün programlar"), appShop},
		{"apps add NAME ADDRESS [--title TEXT] [--admin NAME] [--email ADDRESS] [--password P] [--language tr] [--db postgresql] [--auto off|small|all] [--php 8.4|--node 24|--python 3.13] [--release VERSION] [--user EMAIL]", core.T("install one: apps add wordpress example.com/blog; a site that is not there yet is made", "program kur: apps add wordpress ornek.com/blog; site yoksa oluşturulur"), appAdd},
		{"apps show ADDRESS", core.T("everything about one, with its backups", "birinin bütün bilgileri ve yedekleri"), appShow},
		{"apps open ADDRESS", core.T("an address that signs you in once", "bir kez giriş yapan adres"), appOpen},
		{"apps update ADDRESS|--all [--release VERSION]", core.T("get the newest version; a backup is made first and comes back when the site breaks", "en yeni sürümü kur; önce yedek alınır, site bozulursa geri gelir"), appUpdate},
		{"apps auto ADDRESS off|small|all", core.T("which updates come by themselves", "hangi güncellemeler kendiliğinden gelsin"), appAuto},
		{"apps password ADDRESS [--password P]", core.T("a new password for its administrator", "yöneticisine yeni parola"), appPassword},
		{"apps copy ADDRESS TO [--test]", core.T("copy it to another address; --test keeps search engines away", "başka bir adrese kopyala; --test arama motorlarını uzak tutar"), appCopy},
		{"apps live ADDRESS --yes [--no-database]", core.T("put a test copy in the place of the live one", "deneme kopyasını canlının yerine geçir"), appLive},
		{"apps backup ADDRESS", core.T("make a backup of it now", "şimdi yedeğini al"), appSave},
		{"apps restore ADDRESS BACKUP --yes", core.T("bring a backup of it back", "yedeğini geri yükle"), appBack},
		{"apps remove ADDRESS --yes", core.T("delete it with its files and its database", "dosyaları ve veritabanıyla sil"), appRemove},
		{"apps find [DOMAIN]", core.T("take over WordPress that is there already", "kurulu olan WordPress'leri listeye al"), appFind},
		{"apps plugins ADDRESS [search WORDS | add|on|off|update|remove|auto|manual NAME] [--theme] [--all]", core.T("plugins of a WordPress, or its themes with --theme", "WordPress eklentileri, --theme ile temaları"), appPlugins},
		{"apps safety ADDRESS [fix NAME|fix all]", core.T("the usual weak places of a WordPress, and put them right", "WordPress'in bilinen zayıf noktaları; istenirse düzeltir"), appSafety},
		{"apps mode ADDRESS maintenance|debug on|off", core.T("close a WordPress for repairs, or write its errors down", "WordPress'i bakıma al ya da hatalarını yaz"), appMode},
		{"apps log ADDRESS", core.T("the errors a WordPress wrote down", "WordPress'in yazdığı hatalar"), appLog},
	}
}

// app finds an installed program by its address or its number.
func (c *cmd) app(at string) (panel.Installed, error) {
	var all []panel.Installed
	if err := c.Get(c, "/apps/mine", &all); err != nil {
		return panel.Installed{}, err
	}
	at = strings.TrimSuffix(strings.TrimPrefix(at, "https://"), "/")
	host, path, _ := strings.Cut(at, "/")
	if d, err := core.Domain("domain", host); err == nil {
		host = d
	}
	if path != "" {
		path = "/" + path
	}
	for _, a := range all {
		if a.Domain == host && a.Path == path || id(a.ID) == at {
			return a, nil
		}
	}
	return panel.Installed{}, none("There is no program at", "Bu adreste program yok:", at)
}

func apps(c *cmd) error {
	var all []panel.Installed
	if err := c.Get(c, "/apps/mine", &all); err != nil {
		return err
	}
	rows := [][]string{}
	for _, a := range all {
		news := "●"
		switch {
		case a.Off:
			news = tr("paused", "duraklatıldı")
		case a.State == "new":
			news = tr("is being installed", "kuruluyor")
		case a.State != "ready":
			news = tr("is being changed", "değiştiriliyor")
		case a.Newest != "":
			news = "▲ " + a.Newest + " " + tr("is out", "çıktı")
		}
		if a.LiveAt != "" {
			news += " " + tr("test copy of", "deneme kopyası:") + " " + core.ShowDomain(a.LiveAt)
		}
		rows = append(rows, []string{a.Shown(), a.Title, a.Version, size(a.Size), a.Auto, news})
	}
	return c.show(all, []string{tr("address", "adres"), tr("program", "program"), tr("version", "sürüm"), tr("size", "boyut"), tr("by itself", "kendiliğinden"), ""}, rows)
}

func appShop(c *cmd) error {
	var v struct {
		Shelves []struct {
			Title core.Text   `json:"title"`
			Apps  []panel.App `json:"apps"`
		} `json:"shelves"`
	}
	if err := c.Get(c, "/apps", &v); err != nil {
		return err
	}
	word := strings.ToLower(strings.Join(c.args, " "))
	rows, list := [][]string{}, []panel.App{}
	for _, s := range v.Shelves {
		for _, a := range s.Apps {
			if strings.Contains(strings.ToLower(a.Name+" "+a.Title+" "+a.Note.In(locale)+" "+s.Title.In(locale)), word) {
				rows, list = append(rows, []string{a.Name, a.Title, s.Title.In(locale), a.Note.In(locale)}), append(list, a)
			}
		}
	}
	return c.show(list, []string{tr("name", "ad"), "", tr("shelf", "raf"), ""}, rows)
}

func appAdd(c *cmd) error {
	a, ok := panel.AppByName(strings.ToLower(c.args[0]))
	if !ok {
		return none("The shop does not have", "Mağazada yok:", c.args[0])
	}
	in := panel.NewApp{App: a.Name, Title: c.get("title"), Admin: c.get("admin"), Email: c.get("email"), Password: c.get("password"), Language: c.get("language"), DB: c.get("db"), Auto: c.get("auto"), Release: c.get("release")}
	host, path, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(c.args[1], "https://"), "/"), "/")
	if path != "" {
		in.Path = "/" + path
	}
	if s, err := c.site(host); err == nil {
		in.Site = s.ID
	} else {
		in.Domain = host
		in.WWW = strings.Count(host, ".") == 1
		in.Version = c.get(string(a.Kind))
	}
	if who := c.get("user"); who != "" {
		p, err := c.person(who)
		if err != nil {
			return err
		}
		in.User = p.ID
	}
	return c.done(c.Post(c, "/apps", in))
}

func appShow(c *cmd) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		App    panel.Installed  `json:"app"`
		Copies []engine.AppCopy `json:"copies"`
	}
	if err := c.Get(c, "/apps/"+id(a.ID), &v); err != nil {
		return err
	}
	rows := [][]string{{tr("address", "adres"), a.Address()}, {tr("program", "program"), a.Title + " " + a.Version}, {tr("newest", "en yeni"), a.Newest}, {tr("size", "boyut"), size(a.Size)}, {tr("updates by themselves", "kendiliğinden güncelleme"), a.Auto}, {tr("administrator", "yönetici"), a.Admin}, {tr("owner", "sahip"), a.Owner}}
	for _, x := range v.Copies {
		rows = append(rows, []string{tr("backup", "yedek"), x.Name + "   " + when(x.At) + "   " + size(x.Size) + "   " + x.Version})
	}
	return c.show(v, nil, rows)
}

func appOpen(c *cmd) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	d, err := c.Post(c, "/apps/"+id(a.ID)+"/login", nil)
	if err != nil {
		return err
	}
	fmt.Println(d.Go)
	return nil
}

func appUpdate(c *cmd) error {
	if c.on("all") {
		var all []panel.Installed
		if err := c.Get(c, "/apps/mine", &all); err != nil {
			return err
		}
		bad := 0
		for _, a := range all {
			if a.Newest == "" || a.Off {
				continue
			}
			fmt.Println("› " + a.Shown())
			if err := c.done(c.Post(c, "/apps/"+id(a.ID)+"/update", nil)); err != nil {
				fmt.Println("▲ " + err.Error())
				bad++
			}
		}
		if bad > 0 {
			return fmt.Errorf(tr("%d could not be updated", "%d program güncellenemedi"), bad)
		}
		return nil
	}
	if len(c.args) == 0 {
		return say("Say which one, or --all.", "Hangisi olduğunu yazın ya da --all kullanın.")
	}
	return c.appDo("update", map[string]any{"release": c.get("release")})
}

// appDo sends one action for the program named first.
func (c *cmd) appDo(what string, in any) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/apps/"+id(a.ID)+"/"+what, in))
}

func appAuto(c *cmd) error { return c.appDo("auto", map[string]any{"auto": c.args[1]}) }

func appPassword(c *cmd) error {
	return c.appDo("password", map[string]any{"password": c.get("password")})
}

func appCopy(c *cmd) error {
	host, path, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(c.args[1], "https://"), "/"), "/")
	in := panel.CopyTo{Trial: c.on("test")}
	if path != "" {
		in.Path = "/" + path
	}
	if s, err := c.site(host); err == nil {
		in.Site = s.ID
	} else {
		in.Domain = host
	}
	return c.appDo("copy", in)
}

func appLive(c *cmd) error {
	if !c.on("yes") {
		return say("This replaces the live site. Add --yes.", "Bu, canlı sitenin yerine geçer. --yes ekleyin.")
	}
	return c.appDo("live", map[string]any{"db": !c.on("no-database")})
}

func appSave(c *cmd) error { return c.appDo("save", nil) }

func appBack(c *cmd) error {
	if !c.on("yes") {
		return say("What changed since the backup is lost. Add --yes.", "Yedekten sonra değişenler kaybolur. --yes ekleyin.")
	}
	return c.appDo("back", map[string]any{"name": c.args[1]})
}

func appRemove(c *cmd) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	if !c.on("yes") {
		return say("Its files, its database and its backups are deleted. Add --yes.", "Dosyaları, veritabanı ve yedekleri silinir. --yes ekleyin.")
	}
	return c.done(c.Post(c, "/apps/"+id(a.ID)+"/remove", map[string]any{"confirm": a.Domain + a.Path}))
}

func appFind(c *cmd) error {
	in := map[string]any{}
	if len(c.args) > 0 {
		s, err := c.site(c.args[0])
		if err != nil {
			return err
		}
		in["site"] = s.ID
	}
	return c.done(c.Post(c, "/apps/find", in))
}

func (c *cmd) partKind() string {
	if c.on("theme") {
		return "theme"
	}
	return "plugin"
}

func appPlugins(c *cmd) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	kind := c.partKind()
	if len(c.args) > 2 && c.args[1] == "search" {
		var v struct {
			Found []panel.Addon `json:"found"`
		}
		if err := c.Get(c, "/apps/"+id(a.ID)+"/plugins?"+url.Values{"kind": {kind}, "q": {strings.Join(c.args[2:], " ")}}.Encode(), &v); err != nil {
			return err
		}
		rows := [][]string{}
		for _, p := range v.Found {
			rows = append(rows, []string{p.Name, p.Title, p.Version})
		}
		return c.show(v.Found, []string{tr("name", "ad"), "", tr("version", "sürüm")}, rows)
	}
	if len(c.args) > 1 {
		in := map[string]any{"kind": kind, "do": c.args[1]}
		if c.args[1] == "update" && c.on("all") {
			in["do"] = "all"
		} else if len(c.args) < 3 {
			return say("Say which one.", "Hangisi olduğunu yazın.")
		} else {
			in["name"] = c.args[2]
		}
		return c.done(c.Post(c, "/apps/"+id(a.ID)+"/parts", in))
	}
	q := url.Values{}
	if c.on("fresh") {
		q.Set("fresh", "1")
	}
	var v struct {
		Care panel.Care `json:"care"`
	}
	if err := c.Get(c, "/apps/"+id(a.ID)+"/plugins?"+q.Encode(), &v); err != nil {
		return err
	}
	list := v.Care.Plugins
	if kind == "theme" {
		list = v.Care.Themes
	}
	rows := [][]string{}
	for _, p := range list {
		state, news := tr("off", "kapalı"), ""
		if p.On {
			state = "●"
		}
		if p.Newest != "" {
			news = "▲ " + p.Newest + " " + tr("is out", "çıktı")
		}
		rows = append(rows, []string{p.Name, p.Title, p.Version, state, news})
	}
	return c.show(list, []string{tr("name", "ad"), "", tr("version", "sürüm"), "", ""}, rows)
}

func appSafety(c *cmd) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	if len(c.args) > 1 {
		if c.args[1] != "fix" || len(c.args) < 3 {
			return say("Write fix and the name of the line, or fix all.", "fix ve satırın adını yazın ya da fix all.")
		}
		return c.done(c.Post(c, "/apps/"+id(a.ID)+"/fix", map[string]any{"which": c.args[2]}))
	}
	var v struct {
		Checks []panel.Check `json:"checks"`
	}
	if err := c.Get(c, "/apps/"+id(a.ID)+"/safety", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, k := range v.Checks {
		fix := ""
		if k.Fix {
			fix = "fix " + k.Name
		}
		rows = append(rows, []string{map[string]string{"good": "●", "warn": "◆", "bad": "▲"}[k.State], k.Title.In(locale), strings.Join(k.More, ", "), fix})
	}
	return c.show(v.Checks, nil, rows)
}

func appMode(c *cmd) error {
	way := map[string]bool{"on": true, "off": false}
	on, ok := way[c.args[2]]
	if !ok {
		return say("Write on or off.", "on ya da off yazın.")
	}
	if !slices.Contains([]string{"maintenance", "debug", "xmlrpc", "uploads"}, c.args[1]) {
		return say("Write maintenance or debug.", "maintenance ya da debug yazın.")
	}
	return c.appDo("mode", map[string]any{"name": c.args[1], "on": on})
}

func appLog(c *cmd) error {
	a, err := c.app(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		Log []string `json:"log"`
	}
	if err := c.Get(c, "/apps/"+id(a.ID)+"/log", &v); err != nil {
		return err
	}
	for _, l := range v.Log {
		fmt.Println(l)
	}
	return nil
}
