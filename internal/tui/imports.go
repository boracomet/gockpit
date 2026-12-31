package tui

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// imports lists what comes in from other panels, with the next step for each.
func imports(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		All    []panel.ImportRow `json:"all"`
		People []panel.User      `json:"people"`
	}
	if err := c.Get(ctx, "/import", &v); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, i := range v.All {
		r := row{cells: []string{i.Email, i.Name, "", importState(i.State).In(l)}, bad: i.Error != nil}
		if i.Error != nil {
			r.note = i.Error.In(l)
		}
		at := map[string]int64{"user": i.User}
		drop := action{title: core.T("Throw away…", "At…"), ask: core.T("What was read goes. What came over already stays.", "Okunanlar silinir. Aktarılmış olanlar kalır."), do: post(c, "/import/drop", at)}
		switch i.State {
		case "new":
			r.acts = []action{{title: core.T("Tell its domain", "Alan adını yaz"), fields: []field{{key: "domain", label: core.T("Domain of the website", "Sitenin alan adı")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, "/import/again", map[string]any{"user": i.User, "domain": v["domain"]})
			}}, drop}
		case "found", "partly":
			full, err := importOf(ctx, c, i.User)
			if err != nil {
				return nil, nil, nil, err
			}
			r.cells[2] = summary(full, l)
			if notes := remarks(full, l); r.note == "" {
				r.note = notes
			}
			start := action{title: core.T("Take over everything", "Hepsini al"), ask: core.T("Websites, mailboxes and domains of the same name in this account are replaced.", "Bu hesapta aynı adlı siteler, posta kutuları ve alan adları bunların yerine geçer."), do: post(c, "/import/start", map[string]any{"user": i.User, "all": true})}
			dump := action{title: core.T("Add a database", "Veritabanı ekle"), fields: []field{{key: "file", label: core.T("SQL file on this server", "Bu sunucudaki SQL dosyası")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return sendFile(ctx, c, "/import/dump?user="+itoa(i.User), v["file"])
			}}
			if r.acts = []action{start, drop}; i.State == "found" {
				r.acts = []action{start, dump, drop}
			}
		case "failed", "done":
			r.acts = []action{drop}
		}
		rows = append(rows, r)
	}
	who := []field{}
	if len(v.People) > 0 {
		o := []option{{"0", core.T("me", "ben").In(l)}}
		for _, p := range v.People {
			o = append(o, option{itoa(p.ID), p.Email})
		}
		who = append(who, field{key: "user", label: core.T("Into account", "Hangi hesaba"), value: "0", options: o})
	}
	file := action{title: core.T("Read a backup file", "Yedek dosyası oku"), fields: append([]field{
		{key: "file", label: core.T("File on this server", "Bu sunucudaki dosya"), hint: core.T("A backup of cPanel, Plesk or CyberPanel, or the files of one website", "cPanel, Plesk ya da CyberPanel yedeği ya da bir sitenin dosyaları")},
		{key: "domain", label: core.T("Domain", "Alan adı"), hint: core.T("Only when the archive has nothing but files", "Yalnızca arşivde sadece dosyalar varsa")},
	}, who...), do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		q := url.Values{"user": {v["user"]}, "domain": {v["domain"]}, "name": {filepath.Base(v["file"])}}
		return sendFile(ctx, c, "/import/file?"+q.Encode(), v["file"])
	}}
	fetch := action{title: core.T("Copy from another server", "Başka sunucudan kopyala"), fields: append([]field{
		{key: "domain", label: core.T("Domain of the website", "Sitenin alan adı")},
		{key: "kind", label: core.T("Way in", "Bağlantı"), value: "sftp", options: []option{{"sftp", "SFTP"}, {"ftps", core.T("FTP, encrypted", "FTP, şifreli").In(l)}, {"ftp", core.T("FTP, readable on the way", "FTP, yolda okunabilir").In(l)}}},
		{key: "host", label: core.T("Server", "Sunucu")},
		{key: "login", label: core.T("User name there", "Oradaki kullanıcı adı")},
		{key: "password", label: core.T("Password there", "Oradaki parola"), secret: true},
		{key: "path", label: core.T("Folder", "Klasör"), value: "public_html"},
	}, who...), do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		in := map[string]any{}
		for k, x := range v {
			in[k] = x
		}
		in["user"], _ = strconv.ParseInt(v["user"], 10, 64)
		return c.Post(ctx, "/import/fetch", in)
	}}
	return []string{core.T("account", "hesap").In(l), core.T("from", "nereden").In(l), core.T("found", "bulunan").In(l), core.T("state", "durum").In(l)}, rows, []action{file, fetch}, nil
}

func importState(s string) core.Text {
	return map[string]core.Text{"new": core.T("needs its domain", "alan adı gerekli"), "reading": core.T("being read", "okunuyor"), "found": core.T("ready to be taken over", "alınmaya hazır"), "working": core.T("coming over", "aktarılıyor"),
		"done": core.T("done", "tamam"), "partly": core.T("not everything came over", "hepsi gelmedi"), "failed": core.T("failed", "olmadı")}[s]
}

func sendFile(ctx context.Context, c *api.Client, to, name string) (api.Done, error) {
	f, err := os.Open(name)
	if err != nil {
		return api.Done{}, core.Bad("file", core.Tf("%s cannot be read.", "%s okunamıyor.", name)).With(err)
	}
	defer f.Close()
	return c.Send(ctx, to, f)
}

func importOf(ctx context.Context, c *api.Client, user int64) (*panel.Import, error) {
	var v struct {
		Import *panel.Import `json:"import"`
	}
	err := c.Get(ctx, "/import?user="+itoa(user), &v)
	return v.Import, err
}

func summary(i *panel.Import, l string) string {
	if i == nil || i.Found == nil {
		return ""
	}
	a, boxes := i.Found.Parcel, 0
	for _, m := range a.Mail {
		boxes += len(m.Boxes)
	}
	out := []string{}
	for _, x := range []struct {
		n    int
		what core.Text
	}{{len(a.Sites), core.T("websites", "site")}, {len(a.Databases), core.T("databases", "veritabanı")}, {boxes, core.T("mailboxes", "posta kutusu")}, {len(a.Zones), core.T("DNS", "DNS")}} {
		if x.n > 0 {
			out = append(out, strconv.Itoa(x.n)+" "+x.what.In(l))
		}
	}
	return strings.Join(out, ", ")
}

// remarks are what stays behind or needs a hand, in one line.
func remarks(i *panel.Import, l string) string {
	if i == nil || i.Found == nil {
		return ""
	}
	out := []string{}
	for _, s := range i.Short {
		out = append(out, s.In(l))
	}
	if all := append(append([]string{}, i.Found.Boxes...), i.Found.Lost...); len(all) > 0 {
		out = append(out, core.T("New password needed:", "Yeni parola gerekli:").In(l)+" "+strings.Join(all, ", "))
	}
	for _, n := range i.Found.Notes {
		out = append(out, n.In(l))
	}
	return strings.Join(out, " ")
}
