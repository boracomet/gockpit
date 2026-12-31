package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
)

// listForm makes a mailing list, or changes the one that is given.
func listForm(c *api.Client, path string, now core.MailList) action {
	l := c.Locale
	kind := "news"
	if now.Talk {
		kind = "talk"
	}
	a := action{title: core.T("New mailing list", "Yeni posta listesi"), fields: []field{
		{key: "name", label: core.T("Address, before the @", "Adres, @ öncesi")},
		{key: "title", label: core.T("Title", "Başlık"), value: now.Title, hint: core.T("People see it as the sender", "Alıcılar gönderen olarak bunu görür")},
		{key: "kind", label: core.T("Who may write to it", "Kim yazabilir"), value: kind, options: []option{{"news", core.T("Only a few people: for news", "Yalnızca birkaç kişi: duyurular için").In(l)}, {"talk", core.T("Everybody on it", "Listedeki herkes").In(l)}}},
		{key: "owners", label: core.T("Who looks after it", "Kim ilgileniyor"), value: strings.Join(now.Owners, ", "), hint: core.T("Addresses, with commas between them", "Adresler, aralarında virgülle")},
		{key: "writers", label: core.T("Others who may write", "Yazabilecek başka kişiler"), value: strings.Join(now.Writers, ", ")},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, path, v)
	}}
	if now.Name != "" {
		a.title, a.fields = core.T("Settings of the list", "Listenin ayarları"), a.fields[1:]
	}
	return a
}

func listRow(c *api.Client, b, domain string, x core.MailList) row {
	at := b + "/lists/" + x.Name
	people := func(key string, title, label core.Text) action {
		return action{title: title, fields: []field{{key: key, label: label, hint: core.T("Addresses, with commas between them", "Adresler, aralarında virgülle")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return c.Post(ctx, at+"/people", v)
		}}
	}
	return row{cells: []string{"  " + x.Name + "@" + domain, core.T("list", "liste").In(c.Locale) + ": " + x.Title, ""}, acts: []action{
		{title: core.T("Who is on it", "Listede kimler var"), do: func(ctx context.Context, _ map[string]string) (d api.Done, err error) {
			var v struct {
				People core.ListPeople `json:"people"`
			}
			if err = c.Get(ctx, at, &v); err != nil {
				return d, err
			}
			var all []string
			for _, m := range v.People.Members {
				if m.Paused {
					m.Address += " (" + core.T("gets nothing, letters came back", "e-posta gitmiyor, geri geldi").In(c.Locale) + ")"
				}
				all = append(all, m.Address)
			}
			return d.With(fmt.Sprintf(core.T("%d people", "%d kişi").In(c.Locale), len(all)), strings.Join(all, "\n")), nil
		}},
		people("add", core.T("Add people", "Kişi ekle"), core.T("Who", "Kim")),
		people("remove", core.T("Take people off the list", "Listeden kişi çıkar"), core.T("Who", "Kim")),
		listForm(c, at, x),
		{title: core.T("Delete…", "Sil…"), ask: core.Tf("The list %s is deleted, and who is on it is forgotten.", "%s listesi silinir, üyeleri unutulur.", x.Title), do: post(c, at+"/remove", nil)},
	}}
}
