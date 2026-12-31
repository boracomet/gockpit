package tui

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// team shows who else works in the account, and what each one may do.
func team(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		People []struct {
			panel.Mate
			What  core.Text `json:"what"`
			Where []string  `json:"websites"`
		} `json:"people"`
		Roles []panel.Role `json:"roles"`
		Parts []panel.Part `json:"parts"`
		Post  bool         `json:"post"`
	}
	if err := c.Get(ctx, "/team", &v); err != nil {
		return nil, nil, nil, err
	}
	may := func(now string) field {
		f := field{key: "role", label: core.T("What may this person do?", "Bu kişi ne yapabilsin?"), value: now}
		for _, r := range v.Roles {
			if r.Key != panel.RoleOwn || now == panel.RoleOwn { // the parts have a window of their own
				f.options = append(f.options, option{r.Key, r.Title.In(l)})
			}
		}
		return f
	}
	where := func(now []string) field {
		return field{key: "websites", label: core.T("Only these websites", "Yalnızca bu siteler"), value: strings.Join(now, ", "), hint: core.T("Leave it empty for all. Otherwise their names, with commas between them. The panel hides the others. A program put into a website cannot read them, but it can stop them: only an account of its own keeps people apart for certain.", "Hepsi için boş bırakın. Yoksa adlarını virgülle ayırarak yazın. Panel diğerlerini gizler. Bir siteye konan program onları okuyamaz ama durdurabilir: kesin ayrım için ayrı bir hesap gerekir.")}
	}
	send := func(at string) func(context.Context, map[string]string) (api.Done, error) {
		return func(ctx context.Context, f map[string]string) (api.Done, error) {
			in := map[string]any{"look": f["look"] == "on", "websites": append([]string{}, words(f["websites"])...)}
			for _, k := range []string{"email", "name", "role", "password"} {
				if f[k] != "" {
					in[k] = f[k]
				}
			}
			if f["invite"] == "on" {
				in["invite"] = true
			}
			return c.Post(ctx, at, in)
		}
	}
	look := func(now bool) field {
		f := field{key: "look", label: core.T("May only look", "Yalnızca bakabilsin"), options: yesNo(l)}
		if now {
			f.value = "on"
		}
		return f
	}
	rows := []row{}
	for _, m := range v.People {
		at := "/team/" + itoa(m.ID)
		sites := core.T("all websites", "bütün siteler").In(l)
		if m.Rights.Only {
			sites = strings.Join(m.Where, ", ")
		}
		r := row{cells: []string{cmp.Or(m.Name, m.Email), m.Email, m.What.In(l), sites, "●"}}
		if m.Paused {
			r.cells[4] = core.T("paused", "duraklatıldı").In(l)
		}
		parts := make([]field, 0, len(v.Parts))
		for _, p := range v.Parts {
			f := field{key: p.Key, label: p.Title, hint: p.Note, options: yesNo(l)}
			if slices.Contains(m.Rights.Parts, p.Key) {
				f.value = "on"
			}
			parts = append(parts, f)
		}
		r.acts = []action{
			{title: core.T("What they may do", "Yapabildikleri"), fields: []field{may(m.Rights.Role), look(m.Rights.Look), where(m.Where)}, do: send(at)},
			{title: core.T("Choose single parts", "Tek tek bölüm seç"), fields: parts, do: func(ctx context.Context, f map[string]string) (api.Done, error) {
				chosen := []string{}
				for _, p := range v.Parts {
					if f[p.Key] == "on" {
						chosen = append(chosen, p.Key)
					}
				}
				return c.Post(ctx, at, map[string]any{"role": panel.RoleOwn, "parts": chosen})
			}},
			{title: core.T("Name, e-mail and password", "Ad, e-posta ve parola"), fields: []field{{key: "name", label: core.T("Name", "Ad"), value: m.Name}, {key: "email", label: core.T("E-mail", "E-posta"), value: m.Email}, {key: "password", label: core.T("New password", "Yeni parola"), hint: core.T("Leave it empty to keep the old one.", "Boş bırakırsanız eskisi kalır."), secret: true}}, do: func(ctx context.Context, f map[string]string) (api.Done, error) {
				return c.Post(ctx, at, f)
			}},
		}
		if m.Paused {
			r.acts = append(r.acts, action{title: core.T("Let in again", "Yeniden izin ver"), do: post(c, at+"/pause", map[string]bool{"on": false})})
		} else {
			r.acts = append(r.acts, action{title: core.T("Pause", "Duraklat"), do: post(c, at+"/pause", map[string]bool{"on": true})})
		}
		if v.Post {
			r.acts = append(r.acts, action{title: core.T("Send a link for the password", "Parola bağlantısı gönder"), do: post(c, at+"/invite", nil)})
		}
		r.acts = append(r.acts, action{title: core.T("Take off the team…", "Ekipten çıkar…"), ask: core.Tf("%s can no longer sign in, and their app passwords stop working.", "%s artık giriş yapamaz, uygulama parolaları da çalışmaz.", m.Email), do: post(c, at+"/remove", nil)})
		rows = append(rows, r)
	}
	fields := []field{{key: "email", label: core.T("E-mail", "E-posta"), hint: core.T("They sign in with this address.", "Bu adresle giriş yapar.")}, {key: "name", label: core.T("Name", "Ad")}, may(panel.RoleAll), look(false), where(nil)}
	if v.Post {
		fields = append(fields, field{key: "invite", label: core.T("Send them a letter", "Kendisine ileti gönder"), options: yesNo(l), value: "on"})
	}
	news := []action{{title: core.T("Let somebody in", "Birini içeri al"), fields: append(fields, field{key: "password", label: core.T("Password", "Parola"), hint: core.T("Leave it empty and we make a strong one.", "Boş bırakın, güçlü bir tane oluşturalım."), secret: true}), do: send("/team")}}
	return []string{core.T("name", "ad").In(l), core.T("e-mail", "e-posta").In(l), core.T("may", "yetkisi").In(l), core.T("websites", "siteler").In(l), ""}, rows, news, nil
}
