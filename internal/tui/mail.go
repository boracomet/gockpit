package tui

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func mail(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Domains []panel.MailDomain `json:"domains"`
	}
	if err := c.Get(ctx, "/mail", &v); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, d := range v.Domains {
		b := "/mail/" + itoa(d.ID)
		title := core.ShowDomain(d.Name)
		rows = append(rows, row{cells: []string{title, fmt.Sprintf("%d %s", len(d.Boxes), core.T("mailboxes", "posta kutusu").In(l)), d.Owner}, acts: []action{
			{title: core.T("New mailbox", "Yeni posta kutusu"), fields: []field{{key: "name", label: core.Tf("Address, before @%s", "Adres, @%s öncesi", title)}, {key: "password", label: core.T("Password", "Parola"), value: core.Password(), hint: core.T("Copy it now, or type your own", "Şimdi kopyalayın ya da kendinizinkini yazın")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/boxes", panel.SaveBox{Name: v["name"], Password: v["password"], Quota: 1024})
			}},
			{title: core.T("New forward", "Yeni yönlendirme"), fields: []field{{key: "name", label: core.Tf("From, before @%s", "Nereden, @%s öncesi", title)}, {key: "to", label: core.T("To", "Nereye")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/aliases", map[string]string{"name": v["name"], "to": v["to"]})
			}},
			spamForm(c, b+"/spam", d.Spam, false),
			{title: core.T("Get its certificate now", "Sertifikasını şimdi al"), do: post(c, b+"/certificate", nil)},
			{title: core.T("Turn mail off…", "E-postayı kapat…"), ask: core.Tf("All mailboxes of %s and their mail are deleted.", "%s adresindeki bütün posta kutuları ve postalar silinir.", title), do: post(c, b+"/remove", map[string]string{"confirm": d.Name})},
		}})
		for _, x := range d.Boxes {
			limit := core.T("no limit", "sınırsız").In(l)
			if x.Quota > 0 {
				limit = size(int64(x.Quota) << 20)
			}
			at := b + "/boxes/" + itoa(x.ID)
			rows = append(rows, row{cells: []string{"  " + x.Address, size(x.Used) + " / " + limit, ""}, acts: []action{
				{title: core.T("New password", "Yeni parola"), fields: []field{{key: "password", label: core.T("Password", "Parola"), value: core.Password()}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					return c.Post(ctx, at+"/password", map[string]string{"password": v["password"]})
				}},
				{title: core.T("Link that opens it in the browser", "Tarayıcıda açan bağlantı"), do: func(ctx context.Context, _ map[string]string) (d api.Done, err error) {
					var v struct {
						URL string `json:"url"`
					}
					err = c.Get(ctx, at+"/open", &v)
					return d.With(core.T("Works once, within a minute", "Bir kez, bir dakika içinde çalışır").In(l), v.URL), err
				}},
				{title: core.T("Answer when away", "Yokken otomatik yanıt"), fields: []field{{key: "text", label: core.T("Text", "Metin"), value: cmp.Or(x.Reply, x.Kept), hint: core.T("Empty turns it off", "Boşsa kapanır")}, {key: "subject", label: core.T("Subject", "Konu"), value: x.Subject}, {key: "until", label: core.T("Last day, like 2027-01-05", "Son gün, 2027-01-05 gibi"), value: x.Until}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					return c.Post(ctx, at+"/away", panel.Away{On: v["text"] != "", Text: v["text"], Subject: v["subject"], From: x.From, Until: v["until"]})
				}},
				spamForm(c, at+"/spam", x.Spam, true),
				{title: core.T("New filter", "Yeni süzgeç"), fields: []field{
					{key: "in", label: core.T("Look at", "Şuraya bak"), options: []option{{"from", core.T("Sender", "Gönderen").In(l)}, {"subject", core.T("Subject", "Konu").In(l)}, {"to", core.T("Receiver", "Alıcı").In(l)}}},
					{key: "has", label: core.T("It contains", "Şunu içerirse")},
					{key: "do", label: core.T("Then", "O zaman"), options: []option{{"move", core.T("Put it into a folder", "Bir klasöre koy").In(l)}, {"forward", core.T("Send a copy to another address", "Başka bir adrese kopyasını gönder").In(l)}, {"trash", core.T("Put it into the trash", "Çöp kutusuna at").In(l)}}},
					{key: "to", label: core.T("Folder or address", "Klasör ya da adres")},
				}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					return c.Post(ctx, at+"/filters", core.MailFilter{In: v["in"], Has: v["has"], Do: v["do"], To: v["to"]})
				}},
				{title: core.T("Delete…", "Sil…"), ask: core.Tf("%s is deleted with all its mail.", "%s bütün postalarıyla silinir.", x.Address), do: post(c, at+"/remove", nil)},
			}})
		}
		for _, x := range d.Boxes {
			for n, f := range x.Filters {
				rows = append(rows, row{cells: []string{"    " + x.Address + ": " + f.Has, "→ " + cmp.Or(f.To, core.T("trash", "çöp kutusu").In(l)), ""}, acts: []action{{title: core.T("Delete…", "Sil…"), ask: core.T("Delete this filter?", "Bu süzgeç silinsin mi?"), do: post(c, b+"/boxes/"+itoa(x.ID)+"/filters/remove", map[string]any{"n": n, "has": f.Has})}}})
			}
		}
		for _, x := range d.Alias {
			rows = append(rows, row{cells: []string{"  " + x.From, "→ " + strings.Join(x.To, ", "), ""}, acts: []action{{title: core.T("Delete…", "Sil…"), ask: core.T("Delete this forward?", "Bu yönlendirme silinsin mi?"), do: post(c, b+"/aliases/"+itoa(x.ID)+"/remove", nil)}}})
		}
	}
	return nil, rows, []action{domainForm(c, "/mail", core.T("Mail for a domain", "Alan adı için e-posta"))}, nil
}

// spamForm changes what goes into the spam folder, of a domain or of one mailbox.
func spamForm(c *api.Client, path string, now core.SpamRules, box bool) action {
	l := c.Locale
	how := []option{{"normal", core.T("Normal", "Normal").In(l)}, {"gentle", core.T("Gentle", "Hafif").In(l)}, {"strict", core.T("Strict", "Sıkı").In(l)}, {"off", core.T("Off", "Kapalı").In(l)}}
	if box {
		how = append([]option{{"", core.T("Like the domain", "Alan adındaki gibi").In(l)}}, how...)
	}
	return action{title: core.T("Spam", "Spam"), fields: []field{{key: "strength", label: core.T("How strict", "Ne kadar sıkı"), value: now.Strength, options: how},
		{key: "allow", label: core.T("Never spam", "Asla spam değil"), value: strings.Join(now.Allow, " "), hint: core.T("Addresses or domains with spaces between", "Aralarında boşlukla adresler ya da alan adları")}, {key: "block", label: core.T("Always spam", "Her zaman spam"), value: strings.Join(now.Block, " ")}},
		do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return c.Post(ctx, path, map[string]any{"strength": v["strength"], "allow": strings.Fields(v["allow"]), "block": strings.Fields(v["block"])})
		}}
}

func serverMail(c *api.Client, b string, now core.MailSwitches) action {
	l := c.Locale
	on := func(off bool) string { return map[bool]string{false: "on"}[off] }
	return action{title: core.T("Mail settings", "E-posta ayarları"), fields: []field{{key: "lists", label: core.T("Ask the block lists of the internet", "İnternetteki engel listelerine sor"), value: on(now.NoLists), options: yesNo(l)}, {key: "grey", label: core.T("Make doubtful strangers try again", "Şüpheli göndericiler bir kez daha göndersin"), value: on(now.NoGrey), options: yesNo(l)}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, b+"/mail", map[string]bool{"lists": v["lists"] == "on", "grey": v["grey"] == "on"})
	}}
}
