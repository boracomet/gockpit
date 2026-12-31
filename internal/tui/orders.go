package tui

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/boracomet/gockpit/integrations"
	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// orders are what a shop sold.
func orders(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Orders []panel.Order `json:"orders"`
	}
	if err := c.Get(ctx, "/orders", &v); err != nil {
		return nil, nil, nil, err
	}
	states := map[string]core.Text{"ready": core.T("ready", "hazır"), "working": core.T("being set up", "kuruluyor"), "failed": core.T("did not work", "kurulamadı"), "paused": core.T("paused", "duraklatıldı"), "gone": core.T("deleted", "silindi")}
	var rows []row
	for _, o := range v.Orders {
		at := "/orders/" + o.Number
		r := row{cells: []string{o.Number, o.Shop, o.Email, o.Package, states[o.State].In(l)}, bad: o.State == "failed"}
		if o.Error != nil {
			r.note = o.Error.In(l)
		}
		if o.State != "gone" {
			r.acts = append(r.acts, action{title: core.T("What the customer has to know", "Müşterinin bilmesi gerekenler"), told: true, do: func(ctx context.Context, _ map[string]string) (d api.Done, err error) {
				var x panel.Delivery
				err = c.Get(ctx, at, &x)
				for _, v := range [][2]string{{"Panel", x.Panel}, {core.T("E-mail", "E-posta").In(l), x.Login}, {core.T("Password", "Parola").In(l), x.Password}, {core.T("Website", "Web sitesi").In(l), x.Site}, {x.AppTitle, x.AppUser}, {core.T("Its password", "Parolası").In(l), x.AppPassword},
					{core.T("Name servers", "Ad sunucuları").In(l), strings.Join(x.NameServers, ", ")}, {core.T("Points to", "Yönleneceği yer").In(l), strings.Join(x.Addresses, ", ")}} {
					if v[1] != "" {
						d = d.With(v[0], v[1])
					}
				}
				return d, err
			}})
			if o.State == "paused" {
				r.acts = append(r.acts, action{title: core.T("Switch on again", "Yeniden aç"), do: post(c, at+"/pause", map[string]bool{"on": false})})
			} else {
				r.acts = append(r.acts, action{title: core.T("A link that signs in once", "Bir kez giriş yapan bağlantı"), told: true, do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
					d, err := c.Post(ctx, at+"/link", struct{}{})
					var x struct {
						Link string `json:"link"`
					}
					if err == nil {
						err = json.Unmarshal(d.Data, &x)
					}
					return d.With(core.T("Works once, for two minutes", "İki dakika içinde bir kez çalışır").In(l), x.Link), err
				}}, action{title: core.T("Pause", "Duraklat"), ask: core.Tf("The sites of %s show a notice. Nothing is deleted.", "%s hesabının siteleri bir bildirim gösterir. Hiçbir şey silinmez.", o.Email), do: post(c, at+"/pause", map[string]bool{"on": true})})
			}
			r.acts = append(r.acts, action{title: core.T("Delete the account…", "Hesabı sil…"), ask: core.Tf("Delete %s with its websites, databases and letters? Its backups stay.", "%s; siteleri, veritabanları ve iletileriyle silinsin mi? Yedekleri kalır.", o.Email), do: post(c, at+"/remove", map[string]string{"confirm": o.Number})})
		}
		rows = append(rows, r)
	}
	kits := []option{}
	for _, k := range integrations.Kits {
		kits = append(kits, option{k.Name, k.Title})
	}
	head := []string{core.T("number", "numara").In(l), core.T("shop", "mağaza").In(l), core.T("e-mail", "e-posta").In(l), core.T("package", "paket").In(l), core.T("state", "durum").In(l)}
	return head, rows, []action{{title: core.T("Connect a shop", "Mağaza bağla"), fields: []field{{key: "kit", label: core.T("Which shop?", "Hangi mağaza?"), value: kits[0].value, options: kits}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, "/orders/shops", map[string]string{"kit": v["kit"]})
	}}}, nil
}
