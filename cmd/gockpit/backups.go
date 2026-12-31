package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

var backupCommands = []command{
	{"backup [DOMAIN|ACCOUNT|panel] [--file FILE]", core.T("back up one site, a whole account, or the panel itself now; the panel also into a file", "bir siteyi, bütün bir hesabı ya da panelin kendisini şimdi yedekle; panel dosyaya da yazılabilir"), backup},
	{"backups [DOMAIN|ACCOUNT]", core.T("list backups; without a name all accounts", "yedekleri listele; ad yoksa bütün hesaplar"), backups},
	{"backups files ACCOUNT BACKUP [FOLDER]", core.T("look into a backup", "yedeğin içine bak"), backupFiles},
	{"backups get ACCOUNT BACKUP FILE [--path home/sites/…]", core.T("download a backup, or one part of it", "yedeği ya da bir parçasını indir"), backupGet},
	{"backups remove ACCOUNT BACKUP --yes", core.T("delete a backup", "yedeği sil"), backupRemove},
	{"backups when [WHEN] [--keep 7] [--user EMAIL] [--standard]", core.T("when backups are made and how many stay", "yedekler ne zaman alınır, kaç tanesi kalır"), backupWhen},
	{"backups places", core.T("where backups go: your own places and those you may use", "yedekler nereye gider: kendi yerleriniz ve kullanabildikleriniz"), backupPlaces},
	{"backups places add KIND [--name N] [--endpoint URL] [--bucket B] [--region R] [--host SERVER:22] [--path FOLDER] [--user U] [--password P] [--key FILE] [--when WHEN] [--keep 7] [--share all|none|EMAIL,EMAIL]", core.T("add s3, sftp, webdav, google, azure, and for administrators local; tests it first", "s3, sftp, webdav, google, azure ya da yöneticiler için local ekle; önce dener"), backupPlaceAdd},
	{"backups places change NAME [--when WHEN] [--keep 7] [--share all|none|EMAIL,EMAIL] [--off] [--on] …", core.T("change a place; everything that add knows; --when never means only by hand", "yeri değiştir; add ile aynı seçenekler; --when never yalnızca elle demektir"), backupPlaceChange},
	{"backups places test NAME", core.T("send a small backup there and back", "küçük bir yedek gönderip geri al"), backupPlaceDo("test")},
	{"backups places remove NAME --yes", core.T("take a place out; what lies there stays", "yeri çıkar; oradaki yedekler kalır"), backupPlaceDo("remove")},
	{"backups password", core.T("make the password for the backups of the panel itself", "panelin kendi yedekleri için parola oluştur"), backupPassword},
	{"restore DOMAIN|ACCOUNT BACKUP --yes [--files] [--databases] [--settings] [--site DOMAIN] [--database NAME] [--mailbox ADDRESS] [--dns DOMAIN] [--path sites/…]", core.T("bring a backup back; BACKUP is its short name or latest", "yedeği geri yükle; BACKUP kısa adı ya da latest"), restore},
	{"restore all --yes [--server NAME]", core.T("bring every account back, on a server that was set up anew", "yeni kurulmuş bir sunucuda bütün hesapları geri getir"), restoreAll},
}

type backupPage struct {
	Vault   panel.Vault      `json:"vault"`
	Backups []panel.Snap     `json:"backups"`
	Copies  []panel.Copy     `json:"copies"`
	Plan    panel.BackupPlan `json:"plan"`
	Places  []panel.Depot    `json:"places"`
	All     []panel.VaultRow `json:"all"`
}

func (b *backupPage) place(id int64) string {
	for _, p := range b.Places {
		if p.ID == id {
			return p.Title(locale)
		}
	}
	return ""
}

// vault finds the backups of a site or an account. site is 0 for an account.
func (c *cmd) vault(name string) (b backupPage, site int64, err error) {
	if strings.Contains(name, ".") && !strings.Contains(name, "@") {
		s, err := c.site(name)
		if err != nil {
			return b, 0, err
		}
		if err := c.Get(c, "/backups?user="+id(s.User), &b); err != nil {
			return b, 0, err
		}
		keep := []panel.Snap{}
		for _, x := range b.Backups {
			if x.Site == 0 || x.Site == s.ID {
				keep = append(keep, x)
			}
		}
		b.Backups = keep
		return b, s.ID, nil
	}
	var all backupPage
	if err := c.Get(c, "/backups", &all); err != nil {
		return b, 0, err
	}
	if name == "" || name == all.Vault.Account || strings.EqualFold(name, all.Vault.Email) {
		return all, 0, nil
	}
	for _, v := range all.All {
		if v.Account != name && !strings.EqualFold(v.Email, name) {
			continue
		}
		at := "/backups/gone/" + id(v.ID)
		if v.User != 0 {
			at = "/backups?user=" + id(v.User)
		}
		return b, 0, c.Get(c, at, &b)
	}
	if p, err := c.person(name); err == nil {
		return b, 0, c.Get(c, "/backups?user="+id(p.ID), &b)
	}
	return b, 0, none("There is no account", "Böyle bir hesap yok:", name)
}

// one finds a backup by the beginning of its name. The newest one is "latest".
func (b *backupPage) one(name string) (panel.Snap, error) {
	for _, s := range b.Backups {
		if name == "latest" || len(name) >= 4 && strings.HasPrefix(s.ID, name) {
			return s, nil
		}
	}
	return panel.Snap{}, none("There is no backup", "Böyle bir yedek yok:", name)
}

func (b *backupPage) path(s panel.Snap) string {
	return "/backups/of/" + id(b.Vault.ID) + "/" + id(s.Place) + "/" + s.ID
}

func backup(c *cmd) error {
	if len(c.args) == 0 {
		return c.done(c.Post(c, "/backups", nil))
	}
	if c.args[0] == "panel" {
		if c.on("file") {
			return c.save("/backups/panel/file", c.get("file"))
		}
		return c.done(c.Post(c, "/backups/panel", nil))
	}
	b, site, err := c.vault(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/backups", map[string]int64{"user": b.Vault.User, "site": site}))
}

func backups(c *cmd) error {
	if len(c.args) == 0 {
		b, _, err := c.vault("")
		if err != nil {
			return err
		}
		if len(b.All) > 0 {
			rows := [][]string{}
			for _, v := range b.All {
				state := "●"
				if v.Error != nil {
					state = "▲ " + v.Error.In(locale)
				} else if v.Gone > 0 {
					state = tr("deleted account", "silinmiş hesap")
				}
				rows = append(rows, []string{v.Account, v.Email, when(v.Newest), size(v.Size), state})
			}
			return c.show(b.All, []string{tr("account", "hesap"), tr("e-mail", "e-posta"), tr("newest", "en yeni"), tr("size", "boyut"), tr("state", "durum")}, rows)
		}
	}
	name := ""
	if len(c.args) > 0 {
		name = c.args[0]
	}
	b, _, err := c.vault(name)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, s := range b.Backups {
		what := tr("everything", "her şey")
		if s.Site != 0 {
			what = tr("one site", "tek site")
		}
		rows = append(rows, []string{s.ID[:8], when(s.At), b.place(s.Place), what, size(s.Size), size(s.Added)})
	}
	if err := c.show(b.Backups, []string{tr("name", "ad"), tr("made", "tarih"), tr("place", "yer"), tr("holds", "içerik"), tr("size", "boyut"), tr("new", "yeni")}, rows); err != nil || c.on("json") {
		return err
	}
	for _, x := range b.Copies {
		if x.Error != nil {
			fmt.Printf("▲ %s: %s\n", x.Name, x.Error.In(locale))
		}
	}
	return nil
}

func (c *cmd) backupOf(name, short string) (b backupPage, s panel.Snap, site int64, err error) {
	if b, site, err = c.vault(name); err == nil {
		s, err = b.one(short)
	}
	return b, s, site, err
}

func backupFiles(c *cmd) error {
	b, s, _, err := c.backupOf(c.args[0], c.args[1])
	if err != nil {
		return err
	}
	at := ""
	if len(c.args) > 2 {
		at = c.args[2]
	}
	var in panel.Inside
	if err := c.Get(c, b.path(s)+"?path="+url.QueryEscape(at), &in); err != nil {
		return err
	}
	rows := [][]string{}
	for _, x := range in.Parcel.Sites {
		rows = append(rows, []string{tr("site", "site"), x.Domain, ""})
	}
	for _, x := range in.Parcel.Databases {
		rows = append(rows, []string{tr("database", "veritabanı"), x.Name, ""})
	}
	for _, m := range in.Parcel.Mail {
		for _, x := range m.Boxes {
			rows = append(rows, []string{tr("mailbox", "posta kutusu"), x.Address, ""})
		}
	}
	for _, x := range in.Parcel.Zones {
		rows = append(rows, []string{"DNS", x.Name, ""})
	}
	for _, f := range in.Files {
		n, much := f.Name, size(f.Size)
		if f.Dir {
			n, much = n+"/", ""
		}
		rows = append(rows, []string{tr("file", "dosya"), strings.TrimPrefix(in.Path+"/"+n, "/"), much})
	}
	return c.show(in, nil, rows)
}

func backupGet(c *cmd) error {
	b, s, _, err := c.backupOf(c.args[0], c.args[1])
	if err != nil {
		return err
	}
	return c.save(b.path(s)+"/get?path="+url.QueryEscape(c.get("path")), c.args[2])
}

// save writes a download into a new file that only its owner can read.
func (c *cmd) save(from, to string) error {
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(c.Fetch(c, from, f), f.Close()); err != nil {
		_ = os.Remove(to)
		return err
	}
	fmt.Println("● " + to)
	return nil
}

func backupRemove(c *cmd) error {
	b, s, _, err := c.backupOf(c.args[0], c.args[1])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, b.path(s)+"/remove", nil))
}

func backupWhen(c *cmd) error {
	who, user := c.get("user"), int64(0)
	var plan panel.BackupPlan
	if who != "" {
		b, _, err := c.vault(who)
		if err != nil {
			return err
		}
		plan, user = b.Plan, b.Vault.User
	} else {
		var in struct {
			Plan panel.BackupPlan `json:"plan"`
		}
		if err := c.Get(c, "/backups/places", &in); err != nil {
			return err
		}
		if plan = in.Plan; plan.Keep == 0 { // only administrators choose for everybody; the others mean themselves
			b, _, err := c.vault("")
			if err != nil {
				return err
			}
			plan, user, who = b.Plan, b.Vault.User, b.Vault.Email
		}
	}
	if len(c.args) == 0 && !c.on("keep") && !c.on("standard") {
		w := plan.When
		if w == "" {
			w = tr("never", "hiç")
		}
		return c.show(plan, []string{tr("when", "ne zaman"), tr("stay", "kalır"), tr("next", "sıradaki")}, [][]string{{w, strconv.Itoa(plan.Keep), when(plan.Next)}})
	}
	if len(c.args) > 0 {
		if plan.When = strings.Join(c.args, " "); plan.When == "never" {
			plan.When = ""
		}
	}
	if c.on("keep") {
		n, err := strconv.Atoi(c.get("keep"))
		if err != nil {
			return err
		}
		plan.Keep = n
	}
	if who == "" {
		return c.done(c.Post(c, "/backups/standard", map[string]any{"when": plan.When, "keep": plan.Keep}))
	}
	return c.done(c.Post(c, "/backups/plan", map[string]any{"user": user, "when": plan.When, "keep": plan.Keep, "standard": c.on("standard")}))
}

type placesPage struct {
	Places []panel.Depot      `json:"places"`
	Others []panel.Depot      `json:"others"`
	Below  []panel.User       `json:"below"`
	Copies []panel.Copy       `json:"copies"`
	Panel  *panel.PanelBackup `json:"panel"`
}

func (c *cmd) places() (out placesPage, err error) { return out, c.Get(c, "/backups/places", &out) }

func backupPlaces(c *cmd) error {
	all, err := c.places()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for i, p := range append(slices.Clone(all.Places), all.Others...) {
		state, whose, times := "●", tr("own", "kendi"), p.When
		switch {
		case p.Over:
			state = "▲ " + tr("more than the package allows", "paketin izin verdiğinden fazla")
		case p.Off:
			state = tr("off", "kapalı")
		}
		for _, x := range all.Copies {
			if x.Place == p.ID && x.Error != nil {
				state = "▲ " + x.Error.In(locale)
			}
		}
		if i >= len(all.Places) {
			whose = tr("from above", "yukarıdan")
		} else if p.Shared == "all" || p.Shared == "some" {
			whose = tr("shared", "paylaşılan")
		}
		if p.Keep > 0 {
			times = strings.TrimSpace(times + " ×" + strconv.Itoa(p.Keep))
		}
		rows = append(rows, []string{id(p.ID), p.Title(locale), p.Kind, whose, times, state})
	}
	if err := c.show(all, []string{tr("number", "numara"), tr("name", "ad"), tr("kind", "tür"), tr("whose", "kimin"), tr("times", "zaman"), tr("state", "durum")}, rows); err != nil || c.on("json") {
		return err
	}
	if all.Panel != nil && !all.Panel.On {
		fmt.Println("▲ " + tr("The panel itself is not backed up yet: backups password", "Panelin kendisi henüz yedeklenmiyor: backups password"))
	}
	return nil
}

// placeOf finds one of the own places by its name or number.
func (c *cmd) placeOf(name string) (p panel.Depot, all placesPage, err error) {
	if all, err = c.places(); err != nil {
		return p, all, err
	}
	for _, p := range all.Places {
		if id(p.ID) == name || p.Name == name || p.Title(locale) == name {
			return p, all, nil
		}
	}
	return p, all, none("There is no place", "Böyle bir yer yok:", name)
}

// fill puts what was written at the command line into a place and leaves the rest as it is.
func (f flags) fill(p *panel.Depot) error {
	for name, at := range map[string]*string{"name": &p.Name, "endpoint": &p.Endpoint, "bucket": &p.Bucket, "region": &p.Region, "host": &p.Host, "path": &p.Path, "user": &p.User, "password": &p.Password, "when": &p.When} {
		if f.on(name) {
			*at = f.get(name)
		}
	}
	if f.on("off") || f.on("on") {
		p.Off = f.on("off")
	}
	if k := f.get("key"); k != "" {
		raw, err := os.ReadFile(k)
		if err != nil {
			return err
		}
		p.Key = string(raw)
	}
	if f.on("keep") {
		n, err := strconv.Atoi(f.get("keep"))
		if err != nil {
			return err
		}
		p.Keep = n
	}
	return nil
}

func (f flags) place(kind string) (p panel.Depot, err error) {
	p.Kind, p.Place.Kind = kind, kind
	if err := f.fill(&p); err != nil {
		return p, err
	}
	if p.Password == "" && p.Key == "" && p.User != "" {
		p.Password, err = askPassword(tr("Password", "Parola"), "BACKUP_PASSWORD")
	}
	return p, err
}

// share reads all, none or some e-mail addresses.
func (c *cmd) share(p *panel.Depot, below []panel.User) error {
	if !c.on("share") {
		return nil
	}
	p.With = nil
	if p.Shared = c.get("share"); p.Shared == "all" || p.Shared == "none" {
		return nil
	}
	for mail := range strings.SplitSeq(p.Shared, ",") {
		i := slices.IndexFunc(below, func(u panel.User) bool {
			return strings.EqualFold(u.Email, strings.TrimSpace(mail)) || u.Account == strings.TrimSpace(mail)
		})
		if i < 0 {
			return none("There is no account", "Böyle bir hesap yok:", mail)
		}
		p.With = append(p.With, below[i].ID)
	}
	p.Shared = "some"
	return nil
}

func backupPlaceAdd(c *cmd) error {
	p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	all, err := c.places()
	if err != nil {
		return err
	}
	if err := c.share(&p, all.Below); err != nil {
		return err
	}
	return c.done(c.Post(c, "/backups/places", p))
}

func backupPlaceChange(c *cmd) error {
	p, all, err := c.placeOf(strings.Join(c.args, " "))
	if err != nil {
		return err
	}
	if err := errors.Join(c.fill(&p), c.share(&p, all.Below)); err != nil {
		return err
	}
	return c.done(c.Post(c, "/backups/places", p))
}

func backupPlaceDo(what string) func(*cmd) error {
	return func(c *cmd) error {
		p, _, err := c.placeOf(strings.Join(c.args, " "))
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/backups/places/"+id(p.ID)+"/"+what, nil))
	}
}

func backupPassword(c *cmd) error { return c.done(c.Post(c, "/backups/panel/password", nil)) }

func restore(c *cmd) error {
	b, s, site, err := c.backupOf(c.args[0], c.args[1])
	if err != nil {
		return err
	}
	k := panel.Pick{Content: c.on("files"), Settings: c.on("settings")}
	if v := c.get("site"); v != "" {
		x, err := c.site(v)
		if err != nil {
			return err
		}
		site = x.ID
	}
	list := func(name string) []string {
		return strings.FieldsFunc(c.get(name), func(r rune) bool { return r == ',' })
	}
	k.Databases, k.Boxes, k.Zones, k.Files = list("database"), list("mailbox"), list("dns"), list("path")
	single := len(k.Databases)+len(k.Boxes)+len(k.Zones)+len(k.Files) > 0
	switch {
	case site != 0:
		k.Sites = []int64{site}
		if !single && !k.Content && !k.Settings && !c.on("databases") {
			k.Content, k.Databases = true, []string{"site"}
		} else if c.on("databases") {
			k.Databases = append(k.Databases, "site")
		}
	case !single && !k.Content && !k.Settings && !c.on("databases"):
		k.All = true
	case !single:
		return say("Say which site: --site DOMAIN.", "Hangi site olduğunu yazın: --site ALANADI.")
	}
	return c.done(c.Post(c, b.path(s)+"/restore", k))
}

func restoreAll(c *cmd) error {
	server, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/backups/all", map[string]int64{"server": server}))
}
