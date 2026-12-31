package tui

import (
	"cmp"
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// signin shows where and how people sign in: the names of the panel, Google, passkeys and the second step.
func signin(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Addresses []struct {
			panel.Address
			Ready  bool `json:"ready"`
			Google bool `json:"google"`
		} `json:"addresses"`
		Panel struct {
			Name   string `json:"name"`
			Google bool   `json:"google"`
		} `json:"panel"`
		Duty      string `json:"duty"`
		Resellers []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"resellers"`
	}
	if err := c.Get(ctx, "/signin", &v); err != nil {
		return nil, nil, nil, err
	}
	var me struct {
		Passkeys []panel.Passkey `json:"passkeys"`
	}
	if err := c.Get(ctx, "/account", &me); err != nil {
		return nil, nil, nil, err
	}
	google := func(at string, on bool) []action {
		out := []action{{title: core.T("Sign-in with Google", "Google ile giriş"), fields: []field{
			{key: "client", label: core.T("Client ID", "İstemci kimliği"), hint: core.T("From console.cloud.google.com. The web page of the panel shows the steps.", "console.cloud.google.com adresinden. Adımlar panelin web sayfasında.")},
			{key: "secret", label: core.T("Client secret", "İstemci gizli anahtarı"), secret: true},
		}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			var now struct {
				Google panel.GoogleSet `json:"google"`
			}
			if err := c.Get(ctx, at, &now); err != nil {
				return api.Done{}, err
			}
			return c.Post(ctx, at+"/google", map[string]any{"client": cmp.Or(v["client"], now.Google.Client), "secret": v["secret"], "by_mail": now.Google.ByMail})
		}}}
		if on {
			out = append(out, action{title: core.T("Switch Google off here", "Burada Google'ı kapat"), ask: core.T("Nobody signs in with Google here any more. Passwords and passkeys go on working.", "Burada kimse Google ile giremez. Parolalar ve geçiş anahtarları çalışmaya devam eder."), do: post(c, at+"/google/off", nil)})
		}
		return out
	}
	with := func(on bool) string {
		if on {
			return "Google"
		}
		return ""
	}
	rows := []row{{cells: []string{cmp.Or(v.Panel.Name, core.T("this server, without a name", "bu sunucu, adı yok").In(l)), core.T("everybody", "herkes").In(l), "●", with(v.Panel.Google)}, acts: append(google("/signin/0", v.Panel.Google), look(c, 0))}}
	for _, a := range v.Addresses {
		at := "/signin/" + itoa(a.ID)
		r := row{cells: []string{a.Title(), a.Owner, "●", with(a.Google)}}
		if !a.Ready {
			r.cells[2] = core.T("getting ready", "hazırlanıyor").In(l)
			if a.CertError != nil {
				r.cells[2], r.bad, r.note = core.T("not ready", "hazır değil").In(l), true, a.CertError.In(l)
			}
		}
		r.acts = append([]action{{title: core.T("Look again", "Yeniden bak"), do: post(c, at+"/check", nil)}}, google(at, a.Google)...)
		r.acts = append(r.acts, action{title: core.T("Take away…", "Kaldır…"), ask: core.Tf("Nobody can sign in at %s any more, and passkeys made there stop working.", "%s adresinden artık kimse giremez, orada yapılan geçiş anahtarları da çalışmaz.", a.Name), do: post(c, at+"/remove", nil)})
		r.acts = append(r.acts, look(c, a.User))
		rows = append(rows, r)
	}
	for _, k := range me.Passkeys {
		at := "/account/passkeys/" + itoa(k.ID)
		rows = append(rows, row{cells: []string{k.Name, core.T("your passkey", "geçiş anahtarınız").In(l), k.Host, when(k.Used)}, acts: []action{
			{title: core.T("Rename", "Yeniden adlandır"), fields: []field{{key: "name", label: core.T("Name", "Ad"), value: k.Name}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) { return c.Post(ctx, at, v) }},
			{title: core.T("Take away…", "Kaldır…"), ask: core.Tf("The passkey %s no longer opens your account.", "%s geçiş anahtarı artık hesabınızı açmaz.", k.Name), do: post(c, at+"/remove", nil)},
		}})
	}
	var news []action
	if len(v.Resellers) > 0 {
		who := []option{}
		for _, x := range v.Resellers {
			who = append(who, option{itoa(x.ID), x.Name})
		}
		news = append(news, action{title: core.T("New address for a reseller", "Bayi için yeni adres"), fields: []field{{key: "name", label: core.T("Address", "Adres"), hint: core.T("For instance panel.agency.com. Only the reseller and their customers sign in there.", "Örneğin panel.ajans.com. Oradan yalnızca bayi ve müşterileri girer.")}, {key: "user", label: core.T("For", "Kimin için"), options: who}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			n, _ := strconv.ParseInt(v["user"], 10, 64)
			return c.Post(ctx, "/signin/addresses", map[string]any{"name": v["name"], "user": n})
		}})
	}
	news = append(news, action{title: core.T("Who needs a second step", "İkinci adım kime zorunlu"), fields: []field{{key: "who", label: core.T("Besides the password", "Parolanın yanında"), value: v.Duty, options: []option{
		{"", core.T("everybody decides alone", "herkes kendi karar verir").In(l)}, {"staff", core.T("administrators and resellers", "yöneticiler ve bayiler").In(l)}, {"all", core.T("everybody", "herkes").In(l)},
	}}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, "/signin/duty", v)
	}})
	return []string{core.T("address", "adres").In(l), core.T("for", "kimin").In(l), core.T("state", "durum").In(l), ""}, rows, news, nil
}

// look is the form for the name, the colour and the logo of a reseller, or with 0 of the whole panel.
func look(c *api.Client, owner int64) action {
	keep := core.T("Empty: it stays. A minus sign takes it away.", "Boş: olduğu gibi kalır. Eksi işareti kaldırır.")
	return action{title: core.T("Name, colour and logo", "Ad, renk ve logo"), fields: []field{
		{key: "name", label: core.T("Name", "Ad"), hint: keep},
		{key: "colour", label: core.T("Colour of buttons and links", "Düğme ve bağlantıların rengi"), hint: core.Tf("For instance #3a6ea5. %s", "Örneğin #3a6ea5. %s", keep.In(c.Locale))},
		{key: "logo", label: core.T("Logo", "Logo"), hint: core.Tf("A PNG, JPEG or WebP file on this computer, at most 1 MB. %s", "Bu bilgisayardaki bir PNG, JPEG ya da WebP dosyası, en fazla 1 MB. %s", keep.In(c.Locale))},
	}, do: func(ctx context.Context, v map[string]string) (done api.Done, err error) {
		in := map[string]any{"user": owner}
		for _, k := range []string{"name", "colour"} {
			if x := strings.TrimSpace(v[k]); x == "-" {
				in[k] = ""
			} else if x != "" {
				in[k] = x
			}
		}
		if len(in) > 1 {
			if done, err = c.Post(ctx, "/signin/brand", in); err != nil {
				return done, err
			}
		}
		switch file := strings.TrimSpace(v["logo"]); file {
		case "":
			return done, nil
		case "-":
			return c.Post(ctx, "/signin/logo/remove", map[string]any{"user": owner})
		default:
			st, err := os.Stat(file)
			if err != nil {
				return done, err
			}
			if st.Size() > panel.MostLogo {
				return done, core.Bad("logo", core.T("The picture is larger than 1 MB.", "Resim 1 MB'tan büyük."))
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				return done, err
			}
			return c.Put(ctx, "/signin/logo?user="+itoa(owner), raw)
		}
	}}
}
