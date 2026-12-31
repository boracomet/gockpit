package tui

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// whereMail says where the mailboxes of a domain are.
func whereMail(c *api.Client, b string, d panel.MailDomain) action {
	l := c.Locale
	return action{title: core.T("Where are the mailboxes?", "Posta kutuları nerede?"), fields: []field{
		{key: "where", label: core.T("Mail to this domain", "Bu alan adına gelen posta"), value: d.Ways.Where, options: []option{{core.MailHere, core.T("comes into the mailboxes here", "buradaki kutulara gelir").In(l)}, {core.MailElse, core.T("goes to another provider", "başka bir sağlayıcıya gider").In(l)}, {core.MailSpare, core.T("waits here while the main server is away", "asıl sunucu kapalıyken burada bekler").In(l)}}},
		{key: "main", label: core.T("Name of the main server", "Asıl sunucunun adı"), value: d.Ways.Main, hint: core.T("Only for the last one. Empty: the DNS says it", "Yalnızca sonuncusu için. Boşsa DNS söyler")},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		if v["where"] != core.MailSpare {
			v["main"] = ""
		}
		return c.Post(ctx, b+"/ways", map[string]string{"where": v["where"], "main": v["main"]})
	}}
}

// sendThrough sends the mail of a server or of a domain over another server.
func sendThrough(c *api.Client, path string, now core.MailOut) action {
	return action{title: core.T("Send through another server", "Başka bir sunucudan gönder"), fields: []field{
		{key: "host", label: core.T("Name of the server", "Sunucunun adı"), value: now.Host, hint: core.T("Empty turns it off", "Boşsa kapanır")},
		{key: "port", label: core.T("Port", "Bağlantı noktası"), value: strconv.Itoa(cmp.Or(now.Port, 587)), options: []option{{"587", "587"}, {"465", "465"}, {"2525", "2525"}, {"25", "25"}}},
		{key: "user", label: core.T("User name", "Kullanıcı adı"), value: now.User},
		{key: "password", label: core.T("Password or key", "Parola ya da anahtar"), secret: true, hint: core.T("Empty keeps the one that is there", "Boşsa eskisi kalır")},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		port, _ := strconv.Atoi(v["port"])
		return c.Post(ctx, path, core.MailOut{Host: strings.TrimSpace(v["host"]), Port: port, User: v["user"], Password: v["password"]})
	}}
}

// boxesFrom makes the mailboxes of a list, a file on the computer where this view runs.
func boxesFrom(c *api.Client, b string) action {
	return action{title: core.T("Mailboxes from a list", "Listeden posta kutuları"), fields: []field{
		{key: "list", label: core.T("File with the list", "Listenin dosyası"), hint: core.T("A line for each: address, password, MB. The last two may be missing", "Her satırda: adres, parola, MB. Son ikisi olmayabilir")},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		name := strings.TrimSpace(v["list"])
		if rest, ok := strings.CutPrefix(name, "~/"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				name = filepath.Join(home, rest)
			}
		}
		not := core.Bad("list", core.T("This file cannot be read.", "Bu dosya okunamıyor."))
		if i, err := os.Stat(name); err != nil || !i.Mode().IsRegular() || i.Size() > 1<<20 {
			return api.Done{}, not
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			return api.Done{}, not
		}
		return c.Post(ctx, b+"/import", map[string]string{"list": string(raw)})
	}}
}

// bringMail copies a mailbox from another provider.
func bringMail(c *api.Client, at, address string) action {
	return action{title: core.T("Bring old mail here", "Eski postaları buraya getir"), fields: []field{
		{key: "host", label: core.T("Mail server of the old provider", "Eski sağlayıcının posta sunucusu"), hint: core.T("Like imap.example.com", "imap.example.com gibi")},
		{key: "user", label: core.T("User name there", "Oradaki kullanıcı adı"), value: address},
		{key: "password", label: core.T("Password there", "Oradaki parola"), secret: true, hint: core.T("Used for this only. Gmail wants an app password", "Yalnızca bunun için. Gmail bir uygulama parolası ister")},
		{key: "all", label: core.T("The spam folder and the trash too", "Spam klasörü ve çöp kutusu da"), options: yesNo(c.Locale)},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, at+"/fetch", core.MailFetch{Host: strings.TrimSpace(v["host"]), Port: 993, User: v["user"], Password: v["password"], All: v["all"] == "on"})
	}}
}

// dropLetters deletes letters. The address has to be typed, because they do not come back.
func dropLetters(c *api.Client, at, address string) action {
	l := c.Locale
	return action{title: core.T("Delete letters", "Posta sil"), fields: []field{
		{key: "what", label: core.T("Which", "Hangileri"), options: []option{{"spam", core.T("Spam folder and trash", "Spam klasörü ve çöp kutusu").In(l)}, {"old", core.T("Older than some days", "Belirli bir günden eski olanlar").In(l)}, {"all", core.T("All letters in all folders", "Bütün klasörlerdeki bütün postalar").In(l)}}},
		{key: "days", label: core.T("Days", "Gün"), value: "365"},
		{key: "sure", label: core.Tf("Type %s to be sure", "Emin olmak için %s yazın", address), hint: core.T("They cannot come back", "Geri gelmezler")},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		if strings.TrimSpace(v["sure"]) != address {
			return api.Done{}, core.Bad("sure", core.T("This is not the address.", "Adres bu değil."))
		}
		days, _ := strconv.Atoi(strings.TrimSpace(v["days"]))
		return c.Post(ctx, at+"/empty", map[string]any{"what": v["what"], "days": days})
	}}
}
