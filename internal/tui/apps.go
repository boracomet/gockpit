package tui

import (
	"context"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// apps lists the programs that are installed, with everything that can be done to them.
func apps(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var all []panel.Installed
	if err := c.Get(ctx, "/apps/mine", &all); err != nil {
		return nil, nil, nil, err
	}
	send := func(path string, more map[string]any, keys ...string) func(context.Context, map[string]string) (api.Done, error) {
		return func(ctx context.Context, v map[string]string) (api.Done, error) {
			in := map[string]any{}
			for k, x := range more {
				in[k] = x
			}
			for _, k := range keys {
				if x := strings.TrimSpace(v[k]); x == "on" || k == "trial" || k == "db" || k == "on" {
					in[k] = x == "on"
				} else {
					in[k] = x
				}
			}
			return c.Post(ctx, path, in)
		}
	}
	auto := []option{{"off", core.T("none", "hiçbiri").In(l)}, {"small", core.T("the small ones, 1.2.3 to 1.2.4", "küçükler, 1.2.3 → 1.2.4").In(l)}, {"all", core.T("all of them", "hepsi").In(l)}}
	var rows []row
	for _, i := range all {
		of, _ := panel.AppByName(i.App)
		b, name := "/apps/"+itoa(i.ID), i.Domain+i.Path
		r := row{cells: []string{i.Title, i.Shown(), i.Version, size(i.Size), i.Owner}, note: "https://" + i.Shown() + of.Door}
		if i.LiveAt != "" {
			r.note = core.Tf("test copy of %s", "%s sitesinin deneme kopyası", core.ShowDomain(i.LiveAt)).In(l)
		}
		if i.Newest != "" {
			r.cells[2], r.note = i.Version+" → "+i.Newest, core.Tf("Version %s is out.", "%s sürümü çıktı.", i.Newest).In(l)
		}
		if i.State != "ready" && i.State != "new" {
			r.note = core.T("It is being changed right now.", "Şu anda değiştiriliyor.").In(l)
		} else if i.State != "ready" {
			r.note = core.T("The installation is not finished.", "Kurulum bitmedi.").In(l)
		}
		if of.Enter {
			r.acts = append(r.acts, action{title: core.T("Sign in", "Giriş yap"), do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
				d, err := c.Post(ctx, b+"/login", nil)
				if err == nil && d.Go != "" {
					d.Show = append(d.Show, api.Shown{Name: core.T("Open", "Aç").In(l), Value: d.Go})
				}
				return d, err
			}})
		}
		if of.Updates() {
			r.acts = append(r.acts, action{title: core.T("Update", "Güncelle"), ask: core.T("A backup is made first. When the site does not work afterwards, it comes back by itself.", "Önce yedek alınır. Site sonrasında çalışmazsa yedek kendiliğinden geri gelir."), do: send(b+"/update", nil)},
				action{title: core.T("Updates by themselves", "Kendiliğinden güncelleme"), fields: []field{{key: "auto", label: core.T("Which ones", "Hangileri"), value: i.Auto, options: auto}}, do: send(b+"/auto", nil, "auto")})
		}
		if of.Reset {
			r.acts = append(r.acts, action{title: core.T("New password", "Yeni parola"), fields: []field{{key: "password", label: core.T("Password", "Parola"), hint: core.T("empty: one is made", "boş: biz oluştururuz"), secret: true}}, do: send(b+"/password", nil, "password")})
		}
		if of.Copies {
			r.acts = append(r.acts, action{title: core.T("Copy it", "Kopyala"), fields: []field{{key: "domain", label: core.T("Domain of the copy", "Kopyanın alan adı"), hint: core.T("test.example.com", "deneme.ornek.com")}, {key: "trial", label: core.T("Only to try things out", "Yalnızca denemek için"), value: "on", options: yesNo(l)}}, do: send(b+"/copy", nil, "domain", "trial")})
		}
		if i.Live != 0 {
			r.acts = append(r.acts, action{title: core.T("Make it the live one…", "Canlıya al…"), ask: core.Tf("%s is replaced by this copy. A backup of it is made first.", "%s yerine bu kopya geçer. Önce yedeği alınır.", core.ShowDomain(i.LiveAt)), fields: []field{{key: "db", label: core.T("Its database too", "Veritabanı da"), value: "on", options: yesNo(l)}}, do: send(b+"/live", nil, "db")})
		}
		if of.WordPress() {
			part := []field{{key: "kind", label: core.T("What", "Ne"), options: []option{{"plugin", core.T("plugin", "eklenti").In(l)}, {"theme", core.T("theme", "tema").In(l)}}},
				{key: "do", label: core.T("What to do", "Ne yapılsın"), options: []option{{"add", core.T("install", "kur").In(l)}, {"on", core.T("switch on", "aç").In(l)}, {"off", core.T("switch off", "kapat").In(l)}, {"update", core.T("update", "güncelle").In(l)}, {"remove", core.T("remove", "kaldır").In(l)}}},
				{key: "name", label: core.T("Name", "Ad"), hint: core.T("contact-form-7", "contact-form-7")}}
			r.acts = append(r.acts,
				action{title: core.T("Show plugins and themes", "Eklentileri ve temaları göster"), told: true, do: func(ctx context.Context, _ map[string]string) (api.Done, error) { return parts(ctx, c, b) }},
				action{title: core.T("Plugin or theme", "Eklenti ya da tema"), fields: part, do: send(b+"/parts", nil, "kind", "do", "name")},
				action{title: core.T("Check its safety", "Güvenliğine bak"), told: true, do: func(ctx context.Context, _ map[string]string) (api.Done, error) { return safety(ctx, c, b) }},
				action{title: core.T("Put right what can be put right", "Düzeltilebilenleri düzelt"), do: send(b+"/fix", map[string]any{"which": "all"})},
				action{title: core.T("Maintenance or debug mode", "Bakım ya da hata ayıklama modu"), fields: []field{{key: "name", label: core.T("Mode", "Mod"), options: []option{{"maintenance", core.T("maintenance: visitors see a note", "bakım: ziyaretçi not görür").In(l)}, {"debug", core.T("debug: errors are written down", "hata ayıklama: hatalar yazılır").In(l)}}}, {key: "on", label: core.T("On", "Açık"), options: yesNo(l)}}, do: send(b+"/mode", nil, "name", "on")})
		}
		r.acts = append(r.acts,
			action{title: core.T("Back it up", "Yedekle"), do: send(b+"/save", nil)},
			action{title: core.T("Show its backups", "Yedeklerini göster"), told: true, do: func(ctx context.Context, _ map[string]string) (api.Done, error) { return copies(ctx, c, b) }},
			action{title: core.T("Bring a backup back…", "Yedeği geri yükle…"), ask: core.Tf("The files and the database of %s are replaced.", "%s dosyaları ve veritabanı değiştirilir.", i.Shown()), fields: []field{{key: "name", label: core.T("Backup", "Yedek"), hint: core.T("20261231-030000", "20261231-030000")}}, do: send(b+"/back", nil, "name")},
			action{title: core.T("Remove…", "Kaldır…"), ask: core.Tf("%s is deleted with its files, its database and its backups.", "%s; dosyaları, veritabanı ve yedekleriyle silinir.", i.Shown()), do: send(b+"/remove", map[string]any{"confirm": name})})
		rows = append(rows, r)
	}
	shop := []option{}
	for _, g := range panel.AppGroups {
		for _, a := range panel.Catalog {
			if a.Group == g.Name {
				shop = append(shop, option{a.Name, a.Title + " · " + g.Title.In(l)})
			}
		}
	}
	news := []action{
		{title: core.T("Install a program", "Program kur"), fields: []field{{key: "app", label: core.T("Program", "Program"), options: shop}, {key: "domain", label: core.T("Domain", "Alan adı"), hint: core.T("a new one is made", "yoksa oluşturulur")}, {key: "path", label: core.T("Folder", "Klasör"), hint: core.T("/blog, or empty for the whole site", "/blog ya da bütün site için boş")}, {key: "title", label: core.T("Title", "Başlık")}, {key: "admin", label: core.T("User name", "Kullanıcı adı")}, {key: "email", label: core.T("E-mail", "E-posta")}, {key: "auto", label: core.T("Updates by themselves", "Kendiliğinden güncelleme"), value: "small", options: auto}},
			do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				in := panel.NewApp{App: v["app"], Domain: strings.ToLower(strings.TrimSpace(v["domain"])), Path: strings.TrimSpace(v["path"]), Title: v["title"], Admin: v["admin"], Email: v["email"], Auto: v["auto"], Language: l}
				var sites []panel.Site
				if err := c.Get(ctx, "/sites", &sites); err != nil {
					return api.Done{}, err
				}
				for _, s := range sites {
					if s.Domain == in.Domain || core.ShowDomain(s.Domain) == in.Domain {
						in.Site, in.Domain = s.ID, ""
					}
				}
				return c.Post(ctx, "/apps", in)
			}},
		{title: core.T("Find WordPress that is there already", "Kurulu WordPress'leri bul"), do: post(c, "/apps/find", map[string]any{})},
	}
	return []string{core.T("program", "program").In(l), core.T("address", "adres").In(l), core.T("version", "sürüm").In(l), core.T("size", "boyut").In(l), core.T("owner", "sahip").In(l)}, rows, news, nil
}

func parts(ctx context.Context, c *api.Client, b string) (d api.Done, err error) {
	var v struct {
		Care panel.Care `json:"care"`
	}
	if err = c.Get(ctx, b+"/plugins", &v); err != nil {
		return d, err
	}
	show := func(what core.Text, all []panel.Addon) {
		for _, p := range all {
			say := p.Version
			if p.Newest != "" {
				say += " → " + p.Newest
			}
			if !p.On && !p.Parent {
				say += core.T(", off", ", kapalı").In(c.Locale)
			}
			d.Show = append(d.Show, api.Shown{Name: what.In(c.Locale) + " " + p.Name, Value: say})
		}
	}
	show(core.T("Plugin", "Eklenti"), v.Care.Plugins)
	show(core.T("Theme", "Tema"), v.Care.Themes)
	return d, nil
}

func safety(ctx context.Context, c *api.Client, b string) (d api.Done, err error) {
	var v struct {
		Checks []panel.Check `json:"checks"`
	}
	if err = c.Get(ctx, b+"/safety", &v); err != nil {
		return d, err
	}
	for _, k := range v.Checks {
		sign := map[string]string{"good": "✓", "warn": "△", "bad": "▲"}[k.State]
		d.Show = append(d.Show, api.Shown{Name: sign + " " + k.Title.In(c.Locale), Value: k.Note.In(c.Locale)})
	}
	return d, nil
}

func copies(ctx context.Context, c *api.Client, b string) (d api.Done, err error) {
	var v struct {
		Copies []engine.AppCopy `json:"copies"`
	}
	if err = c.Get(ctx, b, &v); err != nil {
		return d, err
	}
	for _, x := range v.Copies {
		d.Show = append(d.Show, api.Shown{Name: x.Name, Value: x.Version + ", " + size(x.Size)})
	}
	if len(d.Show) == 0 {
		d.Show = []api.Shown{{Name: core.T("None yet", "Henüz yok").In(c.Locale)}}
	}
	return d, nil
}
