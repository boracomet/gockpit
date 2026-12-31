package tui

import (
	"context"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// backups lists the backups of all accounts this person looks after, the newest first.
func backups(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	type page struct {
		Vault   panel.Vault      `json:"vault"`
		Backups []panel.Snap     `json:"backups"`
		Places  []panel.Place    `json:"places"`
		All     []panel.VaultRow `json:"all"`
	}
	var own page
	if err := c.Get(ctx, "/backups", &own); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	list := func(v *page, title string) {
		b := "/backups/of/" + itoa(v.Vault.ID) + "/"
		for _, s := range v.Backups {
			at, place, what := b+itoa(s.Place)+"/"+s.ID, "", core.T("everything", "her şey").In(l)
			for _, p := range own.Places {
				if p.ID == s.Place {
					place = p.Title(l)
				}
			}
			if s.Site != 0 {
				what = core.T("one site", "tek site").In(l)
			}
			rows = append(rows, row{cells: []string{title, when(s.At), what, place, size(s.Size)}, acts: []action{
				{title: core.T("Restore everything…", "Her şeyi geri yükle…"), ask: core.Tf("%s goes back to %s. Mail that is there now stays.", "%s, %s gününe döner. Şu anki postalar kalır.", title, when(s.At)), do: post(c, at+"/restore", panel.Pick{All: true})},
				{title: core.T("Restore some files", "Bazı dosyaları geri yükle"), fields: []field{{key: "path", label: core.T("Files or folders", "Dosyalar ya da klasörler"), hint: core.T("For instance sites/example.com/public, a comma between several", "Örneğin sites/ornek.com/public, birden çoksa araya virgül")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					return c.Post(ctx, at+"/restore", panel.Pick{Files: strings.FieldsFunc(v["path"], func(r rune) bool { return r == ',' })})
				}},
				{title: core.T("Delete…", "Sil…"), ask: core.T("This backup is deleted. It cannot come back.", "Bu yedek silinir. Geri gelmez."), do: post(c, at+"/remove", nil)},
			}})
		}
	}
	list(&own, own.Vault.Account)
	who := []option{}
	for _, v := range own.All {
		if v.User != 0 {
			who = append(who, option{itoa(v.User), v.Account + "  " + v.Email})
		}
		if v.ID == own.Vault.ID || v.ID == 0 {
			continue
		}
		at := "/backups/gone/" + itoa(v.ID)
		if v.User != 0 {
			at = "/backups?user=" + itoa(v.User)
		}
		var one page
		if err := c.Get(ctx, at, &one); err != nil {
			return nil, nil, nil, err
		}
		list(&one, v.Account)
	}
	n := action{title: core.T("Make a backup now", "Şimdi yedek al"), do: post(c, "/backups", nil)}
	if len(who) > 1 {
		n.fields = []field{{key: "user", label: core.T("Account", "Hesap"), options: who}}
		n.do = func(ctx context.Context, v map[string]string) (api.Done, error) {
			id, _ := strconv.ParseInt(v["user"], 10, 64)
			return c.Post(ctx, "/backups", map[string]int64{"user": id})
		}
	}
	return []string{core.T("account", "hesap").In(l), core.T("made", "tarih").In(l), core.T("holds", "içerik").In(l), core.T("place", "yer").In(l), core.T("size", "boyut").In(l)}, rows, []action{n}, nil
}
