package tui

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// imports lists what was brought from other panels.
func imports(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Imports []panel.Import `json:"imports"`
	}
	if err := c.Get(ctx, "/imports", &v); err != nil {
		return nil, nil, nil, err
	}
	var people struct {
		People []panel.User `json:"people"`
		Plans  []panel.Plan `json:"plans"`
	}
	if err := c.Get(ctx, "/customers", &people); err != nil {
		return nil, nil, nil, err
	}
	plans := []option{}
	for _, p := range people.Plans {
		if p.Role == panel.Customer {
			plans = append(plans, option{itoa(p.ID), p.Name})
		}
	}
	states := map[string]core.Text{"new": core.T("waits for files", "dosya bekliyor"), "looking": core.T("looking", "bakılıyor"), "ready": core.T("ready", "hazır"), "importing": core.T("importing", "aktarılıyor"), "done": core.T("●", "●")}
	var rows []row
	for _, i := range v.Imports {
		at := "/imports/" + itoa(i.ID)
		r := row{cells: []string{core.ShowDomain(i.Title()), i.KindName(), when(i.Created), "", states[i.State].In(l)}, bad: i.Error != nil}
		notes := []string{}
		if i.Error != nil {
			notes = append(notes, i.Error.In(l))
		}
		if f := i.Found; f != nil {
			boxes := 0
			for _, m := range f.Parcel.Mail {
				boxes += len(m.Boxes)
			}
			r.cells[3] = core.Tf("%d websites, %d databases, %d mailboxes", "%d site, %d veritabanı, %d posta kutusu", len(f.Parcel.Sites), len(f.Parcel.Databases), boxes).In(l)
			for _, n := range f.Notes {
				notes = append(notes, n.In(l))
			}
		}
		r.note = strings.Join(notes, " ")
		if i.State == "ready" {
			who := []option{}
			for _, p := range people.People {
				if p.Role == panel.Customer && p.Server == i.Server {
					who = append(who, option{itoa(p.ID), p.Account + "  " + p.Email})
				}
			}
			if len(plans) > 0 {
				r.acts = append(r.acts, action{title: core.T("Bring it over for a new customer", "Yeni müşteriye taşı"), fields: []field{{key: "email", label: core.T("E-mail", "E-posta"), value: i.Found.Email}, {key: "name", label: core.T("Name or company", "Ad ya da şirket"), value: i.Title()}, {key: "plan", label: core.T("Package", "Paket"), options: plans}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					plan, _ := strconv.ParseInt(v["plan"], 10, 64)
					return c.Post(ctx, at+"/take", panel.NewPerson{Email: v["email"], Name: v["name"], Plan: plan, Locale: l})
				}})
			}
			if len(who) > 0 {
				r.acts = append(r.acts, action{title: core.T("Bring it over for a customer who is here", "Buradaki bir müşteriye taşı"), fields: []field{{key: "user", label: core.T("Customer", "Müşteri"), hint: core.T("A website with the same domain is replaced.", "Aynı alan adlı site varsa yerine geçer."), options: who}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					id, _ := strconv.ParseInt(v["user"], 10, 64)
					return c.Post(ctx, at+"/take", map[string]int64{"user": id})
				}})
			}
			if i.Found.Kind == "files" {
				r.acts = append(r.acts, action{title: core.T("Add a database dump", "Veritabanı dökümü ekle"), fields: []field{{key: "file", label: core.T("File on this server", "Bu sunucudaki dosya"), hint: core.T("a .sql or .sql.gz", ".sql ya da .sql.gz")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					return send(ctx, c, at+"/dump", v["file"])
				}})
			}
		}
		if i.State != "looking" && i.State != "importing" {
			r.acts = append(r.acts, action{title: core.T("Delete…", "Sil…"), ask: core.T("What was unpacked is deleted. What a customer has got stays.", "Açılan dosyalar silinir. Müşteriye geçenler kalır."), do: post(c, at+"/remove", nil)})
		}
		rows = append(rows, r)
	}
	domain := field{key: "domain", label: core.T("Domain of the website", "Sitenin alan adı")}
	start := func(ctx context.Context, domain string, send func(at string) (api.Done, error)) (api.Done, error) {
		d, err := c.Post(ctx, "/imports", map[string]string{"domain": domain})
		if err != nil {
			return d, err
		}
		var made struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(d.Data, &made); err != nil {
			return d, err
		}
		at := "/imports/" + itoa(made.ID)
		if d, err = send(at); err != nil {
			_, _ = c.Post(ctx, at+"/remove", nil)
		}
		return d, err
	}
	either := domain
	either.hint = core.T("only when the file does not come from a panel", "yalnızca dosya bir panelden gelmiyorsa")
	news := []action{
		{title: core.T("Look into a backup of another panel", "Başka panelin yedeğine bak"), fields: []field{{key: "file", label: core.T("File on this server", "Bu sunucudaki dosya"), hint: core.T("cPanel, Plesk, CyberPanel, or the files of one site", "cPanel, Plesk, CyberPanel ya da tek sitenin dosyaları")}, either}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return start(ctx, v["domain"], func(at string) (api.Done, error) { return send(ctx, c, at+"/archive", v["file"]) })
		}},
		{title: core.T("Copy the files of a site from another server", "Sitenin dosyalarını başka sunucudan kopyala"), fields: []field{domain, {key: "kind", label: core.T("How", "Nasıl"), options: []option{{"sftp", "SFTP"}, {"ftps", "FTPS"}, {"ftp", "FTP"}}}, {key: "host", label: core.T("Server", "Sunucu")}, {key: "user", label: core.T("User name", "Kullanıcı adı")}, {key: "password", label: core.T("Password", "Parola"), secret: true}, {key: "path", label: core.T("Folder", "Klasör")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return start(ctx, v["domain"], func(at string) (api.Done, error) {
				return c.Post(ctx, at+"/fetch", panel.Fetch{Login: bridge.Login{Kind: v["kind"], Host: v["host"], User: v["user"], Password: v["password"]}, Path: v["path"], Domain: v["domain"]})
			})
		}},
	}
	return []string{core.T("domain", "alan adı").In(l), core.T("from", "nereden").In(l), core.T("made", "tarih").In(l), core.T("holds", "içerik").In(l), ""}, rows, news, nil
}

func send(ctx context.Context, c *api.Client, at, file string) (api.Done, error) {
	f, err := os.Open(file)
	if err != nil {
		return api.Done{}, core.Bad("file", core.T("This file cannot be opened.", "Bu dosya açılamıyor.")).With(err)
	}
	defer f.Close()
	return c.Upload(ctx, at, f)
}
