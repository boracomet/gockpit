package tui

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// places lists where backups go: the own places first, then those somebody above shares.
func places(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var all struct {
		Places []panel.Place `json:"places"`
		Others []panel.Place `json:"others"`
		Below  []panel.User  `json:"below"`
		Copies []panel.Copy  `json:"copies"`
		Most   int           `json:"most"`
	}
	if err := c.Get(ctx, "/backups/places", &all); err != nil {
		return nil, nil, nil, err
	}
	state := func(p panel.Place) (string, bool) {
		if p.Over {
			return core.T("more than the package allows", "paketin izin verdiğinden fazla").In(l), true
		}
		if p.Off {
			return core.T("off", "kapalı").In(l), false
		}
		for _, x := range all.Copies {
			if x.Place == p.ID && x.Error != nil {
				return x.Error.In(l), true
			}
		}
		return core.T("on", "açık").In(l), false
	}
	var rows []row
	add := func(p panel.Place, acts ...action) {
		say, bad := state(p)
		times := p.When
		if p.Keep > 0 {
			times = strings.TrimSpace(times + " ×" + strconv.Itoa(p.Keep))
		}
		rows = append(rows, row{cells: []string{p.Title(l), p.Kind, times, say}, bad: bad, acts: acts})
	}
	save := func(p panel.Place) func(context.Context, map[string]string) (api.Done, error) {
		return func(ctx context.Context, v map[string]string) (api.Done, error) {
			if err := fillPlace(&p, v, all.Below, l); err != nil {
				return api.Done{}, err
			}
			return c.Post(ctx, "/backups/places", p)
		}
	}
	times := func(p panel.Place) []field {
		return []field{
			{key: "when", label: core.T("When", "Ne zaman"), value: p.When, hint: core.T("Empty: with the other backups. never: only by hand. Or like 0 3 * * 1", "Boş: diğer yedeklerle birlikte. never: yalnızca elle. Ya da 0 3 * * 1 gibi")},
			{key: "keep", label: core.T("How many stay", "Kaç tanesi kalsın"), value: strconv.Itoa(p.Keep), hint: core.T("0: as many as of the other backups", "0: diğer yedekler kadar")},
		}
	}
	for _, p := range all.Places {
		at := "/backups/places/" + itoa(p.ID)
		turned, title := p, core.T("Turn off", "Kapat")
		if turned.Off = !p.Off; p.Off {
			title = core.T("Turn on", "Aç")
		}
		acts := []action{{title: core.T("Change times", "Zamanları değiştir"), fields: times(p), do: save(p)}, {title: title, do: post(c, "/backups/places", turned)}}
		if p.ID != 1 {
			acts = append([]action{{title: core.T("Test", "Dene"), do: post(c, at+"/test", nil)}}, acts...)
			acts = append(acts, action{title: core.T("Take out…", "Çıkar…"), ask: core.T("The backups there stay, but the panel does not see them any more.", "Oradaki yedekler kalır ama panel onları artık görmez."), do: post(c, at+"/remove", nil)})
		}
		add(p, acts...)
	}
	for _, p := range all.Others {
		add(p)
	}
	head := []string{core.T("place", "yer").In(l), core.T("kind", "tür").In(l), core.T("times", "zaman").In(l), core.T("state", "durum").In(l)}
	admin := slices.ContainsFunc(all.Places, func(p panel.Place) bool { return p.ID == 1 })
	if all.Most == 0 && !admin {
		return head, rows, nil, nil
	}
	kinds := []option{{"s3", "S3"}, {"sftp", "SFTP"}, {"webdav", "WebDAV"}, {"google", "Google Cloud"}, {"azure", "Azure"}}
	if admin {
		kinds = append(kinds, option{"local", core.T("another disk of this server", "bu sunucudaki başka bir disk").In(l)})
	}
	fields := []field{
		{key: "kind", label: core.T("Kind", "Tür"), options: kinds},
		{key: "name", label: core.T("Name", "Ad")},
		{key: "endpoint", label: core.T("Address", "Adres"), hint: core.T("S3 and WebDAV: https://…", "S3 ve WebDAV: https://…")},
		{key: "bucket", label: core.T("Bucket or container", "Kova ya da konteyner"), hint: core.T("S3, Google and Azure", "S3, Google ve Azure")},
		{key: "region", label: core.T("Region", "Bölge"), hint: core.T("S3, may be empty", "S3, boş olabilir")},
		{key: "host", label: core.T("Server", "Sunucu"), hint: core.T("SFTP: backup.example.com:22", "SFTP: backup.example.com:22")},
		{key: "user", label: core.T("User name or access key", "Kullanıcı adı ya da erişim anahtarı")},
		{key: "password", label: core.T("Password or secret key", "Parola ya da gizli anahtar"), secret: true},
		{key: "key", label: core.T("Key file", "Anahtar dosyası"), hint: core.T("Where it lies. For Google, and for SFTP without a password", "Dosyanın yolu. Google için ve parolasız SFTP için")},
		{key: "path", label: core.T("Folder", "Klasör")},
	}
	first := panel.Place{Shared: "none"}
	if admin {
		first.Shared = "all"
	}
	if len(all.Below) > 0 {
		fields = append(fields, field{key: "share", label: core.T("For whom", "Kimin için"), value: first.Shared, hint: core.T("all, none, or e-mail addresses with commas between them", "all, none ya da aralarına virgül konmuş e-posta adresleri")})
	}
	return head, rows, []action{{title: core.T("New place", "Yeni yer"), fields: append(fields, times(first)...), do: save(first)}}, nil
}

func fillPlace(p *panel.Place, v map[string]string, below []panel.User, l string) error {
	for key, at := range map[string]*string{"kind": &p.Kind, "name": &p.Name, "endpoint": &p.Endpoint, "bucket": &p.Bucket, "region": &p.Region, "host": &p.Host, "user": &p.User, "password": &p.Password, "path": &p.Path, "when": &p.When} {
		if s, ok := v[key]; ok {
			*at = strings.TrimSpace(s)
		}
	}
	p.Place.Kind = p.Kind
	if s := strings.TrimSpace(v["key"]); s != "" {
		raw, err := os.ReadFile(s)
		if err != nil {
			return err
		}
		p.Key = string(raw)
	}
	if s := strings.TrimSpace(v["keep"]); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return core.Bad("keep", core.T("Write a number.", "Bir sayı yazın."))
		}
		p.Keep = n
	}
	s, ok := v["share"]
	if !ok {
		return nil
	}
	if p.Shared, p.With = strings.TrimSpace(s), nil; p.Shared == "all" || p.Shared == "none" {
		return nil
	}
	for mail := range strings.SplitSeq(p.Shared, ",") {
		i := slices.IndexFunc(below, func(u panel.User) bool { return strings.EqualFold(u.Email, strings.TrimSpace(mail)) })
		if i < 0 {
			return core.Bad("share", core.Tf("There is no account %s.", "Böyle bir hesap yok: %s", mail))
		}
		p.With = append(p.With, below[i].ID)
	}
	p.Shared = "some"
	return nil
}
