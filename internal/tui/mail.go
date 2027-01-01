package tui

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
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
		rows = append(rows, row{cells: []string{title, many(len(d.Boxes), core.T("mailbox", "posta kutusu"), core.T("mailboxes", "posta kutusu"), l), d.Owner}, acts: []action{
			{title: core.T("New mailbox", "Yeni posta kutusu"), fields: []field{{key: "name", label: core.Tf("Address, before @%s", "Adres, @%s öncesi", title)}, {key: "password", label: core.T("Password", "Parola"), value: core.Password(), hint: core.T("Copy it now, or type your own", "Şimdi kopyalayın ya da kendinizinkini yazın")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/boxes", panel.SaveBox{Name: v["name"], Password: v["password"], Quota: 1024})
			}},
			{title: core.T("New forward", "Yeni yönlendirme"), fields: []field{{key: "name", label: core.Tf("From, before @%s", "Nereden, @%s öncesi", title)}, {key: "to", label: core.T("To", "Nereye")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/aliases", map[string]string{"name": v["name"], "to": v["to"]})
			}},
			boxesFrom(c, b),
			spamForm(c, b+"/spam", d.Spam, false),
			findLetter(c, b),
			whereMail(c, b, d), sendThrough(c, b+"/out", d.Ways.Out),
			{title: core.T("A copy of everything", "Her şeyin bir kopyası"), fields: []field{{key: "copy", label: core.T("Address for the copies", "Kopyaların gideceği adres"), value: d.Ways.Copy, hint: core.T("Empty turns it off", "Boşsa kapanır")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/copy", map[string]string{"copy": v["copy"]})
			}},
			listForm(c, b+"/lists", core.MailList{}),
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
				bringMail(c, at, x.Address), dropLetters(c, at, x.Address),
				{title: core.T("Delete…", "Sil…"), ask: core.Tf("%s is deleted with all its mail.", "%s bütün postalarıyla silinir.", x.Address), do: post(c, at+"/remove", nil)},
			}})
		}
		for _, x := range d.Boxes {
			for n, f := range x.Filters {
				rows = append(rows, row{cells: []string{"    " + x.Address + ": " + f.Has, "→ " + cmp.Or(f.To, core.T("trash", "çöp kutusu").In(l)), ""}, acts: []action{{title: core.T("Delete…", "Sil…"), ask: core.T("Delete this filter?", "Bu süzgeç silinsin mi?"), do: post(c, b+"/boxes/"+itoa(x.ID)+"/filters/remove", map[string]any{"n": n, "has": f.Has})}}})
			}
		}
		for _, x := range d.Lists {
			rows = append(rows, listRow(c, b, d.Name, x))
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

func serverMail(c *api.Client, b string, now panel.MailServer) action {
	l := c.Locale
	on := func(off bool) string { return map[bool]string{false: "on"}[off] }
	usual := core.T("Empty is the usual number, -1 no limit", "Boş: olağan sayı, -1: sınırsız")
	number := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	return action{title: core.T("Mail settings", "E-posta ayarları"), fields: []field{{key: "lists", label: core.T("Ask the block lists of the internet", "İnternetteki engel listelerine sor"), value: on(now.NoLists), options: yesNo(l)}, {key: "grey", label: core.T("Make doubtful strangers try again", "Şüpheli göndericiler bir kez daha göndersin"), value: on(now.NoGrey), options: yesNo(l)},
		{key: "box", label: core.T("Receivers within an hour, each mailbox", "Saatte alıcı, her posta kutusu"), value: number(now.Limits.Box), hint: usual}, {key: "domain", label: core.T("…all mailboxes of a domain", "…bir alan adının bütün kutuları"), value: number(now.Limits.Domain), hint: usual}, {key: "site", label: core.T("…each website", "…her web sitesi"), value: number(now.Limits.Site), hint: usual}, {key: "list", label: core.T("…all mailing lists of a domain", "…bir alan adının bütün posta listeleri"), value: number(now.Limits.List), hint: usual}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		in := map[string]any{"lists": v["lists"] == "on", "grey": v["grey"] == "on"}
		for _, k := range []string{"box", "domain", "site", "list"} {
			n, err := strconv.Atoi(cmp.Or(strings.TrimSpace(v[k]), "0"))
			if err != nil {
				return api.Done{}, core.Bad(k, core.T("Write a number.", "Bir sayı yazın."))
			}
			in[k] = n
		}
		return c.Post(ctx, b+"/mail", in)
	}}
}

// findLetter tells what happened to the letters of an address. b is a server or a mail domain.
func findLetter(c *api.Client, b string) action {
	l := c.Locale
	return action{title: core.T("What happened to a letter?", "Bir postaya ne oldu?"), fields: []field{{key: "who", label: core.T("Address or a part of it", "Adres ya da bir parçası")}, {key: "day", label: core.T("Day", "Gün"), hint: core.T("2026-12-31, or empty for the last three days", "2026-12-31 gibi, son üç gün için boş")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		var out struct {
			Letters []engine.Trail `json:"letters"`
		}
		if err := c.Get(ctx, b+"/trace?"+url.Values{"who": {v["who"]}, "day": {v["day"]}}.Encode(), &out); err != nil {
			return api.Done{}, err
		}
		d := api.Done{Message: core.Tf("%d letters", "%d posta", len(out.Letters)).In(l)}
		for i, t := range out.Letters {
			if i == 12 {
				break
			}
			for _, f := range t.To {
				d = d.With(time.Unix(t.At, 0).Format("02.01. 15:04"), t.From+" → "+f.Address+": "+f.Words().In(l))
			}
		}
		return d, nil
	}}
}

// whoSends lists who sent how much, the ones that were stopped first.
func whoSends(c *api.Client, b string) action {
	l := c.Locale
	return action{title: core.T("Who sends how much", "Kim ne kadar gönderiyor"), do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
		var out struct {
			Senders []engine.Sending `json:"senders"`
		}
		if err := c.Get(ctx, b+"/sending", &out); err != nil {
			return api.Done{}, err
		}
		d := api.Done{Message: core.Tf("%d senders within a day", "Bir günde %d gönderici", len(out.Senders)).In(l)}
		for i, s := range out.Senders {
			if i == 15 {
				break
			}
			line := core.Tf("%d within an hour, %d within a day", "son bir saatte %d, bir günde %d", s.Hour, s.Day).In(l)
			if s.Held != 0 {
				line = "▲ " + core.T("stopped", "durduruldu").In(l) + " · " + line
			}
			d = d.With(s.Name, line)
		}
		return d, nil
	}}
}

// stopped are rows for the senders of a server that were stopped.
func stopped(ctx context.Context, c *api.Client, b string) (rows []row) {
	var out struct {
		Senders []engine.Sending `json:"senders"`
	}
	if c.Get(ctx, b+"/sending", &out) != nil {
		return nil
	}
	for _, s := range out.Senders {
		if s.Held != 0 {
			rows = append(rows, row{bad: true, cells: []string{"  " + s.Name, "", "", "", ""}, note: "▲ " + core.T("may not send mail at the moment", "şu anda posta gönderemiyor").In(c.Locale), acts: []action{{title: core.T("Let it send again", "Yeniden göndersin"), do: post(c, b+"/sending/release", map[string]string{"key": s.Key})}}})
		}
	}
	return rows
}

func ownLimit(c *api.Client, b string) action {
	return action{title: core.T("Limit for one sender", "Tek bir göndericinin sınırı"), fields: []field{{key: "who", label: core.T("Mailbox or mail domain", "Posta kutusu ya da alan adı")}, {key: "limit", label: core.T("Receivers within an hour", "Bir saatte alıcı sayısı"), hint: core.T("0 is the usual number, -1 no limit", "0: olağan sayı, -1: sınırsız")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		n, err := strconv.Atoi(strings.TrimSpace(v["limit"]))
		if err != nil {
			return api.Done{}, core.Bad("limit", core.T("Write a number.", "Bir sayı yazın."))
		}
		kind := "domain:"
		if strings.Contains(v["who"], "@") {
			kind = "box:"
		}
		return c.Post(ctx, b+"/sending/limit", map[string]any{"key": kind + strings.ToLower(strings.TrimSpace(v["who"])), "limit": n})
	}}
}
