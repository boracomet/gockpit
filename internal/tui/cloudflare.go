package tui

import (
	"context"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// cloudOf are the things Cloudflare does for one site.
func cloudOf(c *api.Client, s panel.Site) []action {
	b, l := "/sites/"+itoa(s.ID), c.Locale
	on := map[bool]string{true: "on"}
	return []action{
		{title: core.T("Test address", "Test adresi"), fields: []field{{key: "minutes", label: core.T("How long", "Ne kadar"), value: "60", options: []option{{"30", core.T("30 minutes", "30 dakika").In(l)}, {"60", core.T("1 hour", "1 saat").In(l)}, {"240", core.T("4 hours", "4 saat").In(l)}, {"1440", core.T("1 day", "1 gün").In(l)}, {"0", core.T("end it now", "şimdi kapat").In(l)}}}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			n, _ := strconv.Atoi(v["minutes"])
			if n == 0 {
				return c.Post(ctx, b+"/test/end", nil)
			}
			return c.Post(ctx, b+"/test", map[string]int{"minutes": n})
		}},
		{title: core.Text{EN: "Cloudflare", TR: "Cloudflare"}, fields: []field{
			{key: "static", label: core.T("Cloudflare serves pictures, scripts and styles", "Resim, betik ve stilleri Cloudflare sunsun"), value: on[s.Cloud.Static], options: yesNo(l)},
			{key: "pages", label: core.T("Whole pages too, only without sign-in", "Bütün sayfaları da, yalnızca giriş yoksa"), value: on[s.Cloud.Pages], options: yesNo(l)},
			{key: "only", label: core.T("Only through Cloudflare", "Yalnızca Cloudflare üzerinden"), value: on[s.OnlyCloud], options: yesNo(l)},
			{key: "tunnel", label: core.T("Come through a tunnel", "Tünelden gelsin"), value: on[s.Cloud.Tunnel], options: yesNo(l)},
		}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			in := map[string]bool{}
			for _, k := range []string{"static", "pages", "only", "tunnel"} {
				in[k] = v[k] == "on"
			}
			return c.Post(ctx, b+"/cloudflare", in)
		}},
	}
}

func cloudDomains(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Cloud   panel.Cloud       `json:"cloud"`
		Zones   []cloudflare.Zone `json:"zones"`
		Trouble *core.Text        `json:"trouble"`
	}
	if err := c.Get(ctx, "/cloudflare", &v); err != nil {
		return nil, nil, nil, err
	}
	link := action{title: core.T("Link an account", "Hesap bağla"), fields: []field{{key: "token", label: core.T("Token from Cloudflare", "Cloudflare anahtarı"), secret: true, hint: core.T("dash.cloudflare.com, My Profile, API Tokens", "dash.cloudflare.com, My Profile, API Tokens")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, "/cloudflare", map[string]string{"token": v["token"]})
	}}
	if v.Trouble != nil {
		return nil, []row{{cells: []string{"Cloudflare"}, note: v.Trouble.In(l), bad: true}}, []action{link}, nil
	}
	modes := []option{{"strict", "Full (strict)"}, {"full", "Full"}, {"flexible", "Flexible · " + core.T("not encrypted to this server", "bu sunucuya kadar şifresiz").In(l)}, {"off", "Off"}}
	types := []option{}
	for _, t := range panel.CloudTypes {
		types = append(types, option{t, t})
	}
	var rows []row
	for i, z := range v.Zones {
		b := "/cloudflare/" + z.ID
		var x struct {
			Zone panel.CloudZone `json:"zone"`
		}
		r := row{cells: []string{core.ShowDomain(z.Name), z.Plan.Name, ""}}
		if i < 5 { // the others are shown without their records, or this would take long
			if err := c.Get(ctx, b, &x); err != nil {
				r.bad, r.note = true, err.Error()
			}
			r.cells[2] = x.Zone.SSL
		}
		if !z.Live() {
			r.note = core.T("Waits for its name servers", "Ad sunucularını bekliyor").In(l) + ": " + strings.Join(z.NameServers, ", ")
		} else if x.Zone.SSL == "flexible" || x.Zone.SSL == "off" {
			r.bad, r.note = true, "▲ "+core.T("The way from Cloudflare to this server is not encrypted.", "Cloudflare'den bu sunucuya giden yol şifresiz.").In(l)
		}
		turn := func(what string, now bool) map[string]string {
			return map[string]string{"value": map[bool]string{true: "off", false: "on"}[now]}
		}
		r.acts = []action{
			{title: core.T("New record", "Yeni kayıt"), fields: []field{{key: "name", label: core.T("Name", "Ad"), value: "@"}, {key: "type", label: core.T("Kind", "Tür"), options: types}, {key: "value", label: core.T("Value", "Değer")}, {key: "proxied", label: core.T("Through Cloudflare", "Cloudflare üzerinden"), value: "on", options: yesNo(l)}, {key: "prio", label: core.T("Priority, only for MX and SRV", "Öncelik, yalnızca MX ve SRV için"), value: "10"}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				n, _ := strconv.Atoi(v["prio"])
				return c.Post(ctx, b+"/records", panel.CloudRecord{Name: v["name"], Type: v["type"], Value: v["value"], Prio: n, TTL: 1, Proxied: v["proxied"] == "on"})
			}},
			{title: core.T("Encryption to this server", "Bu sunucuya şifreleme"), fields: []field{{key: "value", label: core.T("Mode", "Mod"), value: x.Zone.SSL, options: modes}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/set/ssl", map[string]string{"value": v["value"]})
			}},
			{title: core.T("Clear the copies", "Kopyaları temizle"), do: post(c, b+"/purge", nil)},
			{title: core.T("Attack mode on or off", "Saldırı modunu aç ya da kapat"), do: post(c, b+"/set/attack", turn("attack", x.Zone.Attack))},
			{title: core.T("Development mode on or off", "Geliştirme modunu aç ya da kapat"), do: post(c, b+"/set/development", turn("development", x.Zone.Dev))},
		}
		rows = append(rows, r)
		for _, r := range x.Zone.Records {
			way := ""
			acts := []action{}
			if r.Address() {
				way = core.T("straight", "doğrudan").In(l)
				if r.Proxied {
					way = "Cloudflare"
				}
				acts = append(acts, action{title: core.T("Through Cloudflare or straight", "Cloudflare üzerinden ya da doğrudan"), do: post(c, b+"/records/"+r.ID+"/orange", map[string]bool{"on": !r.Proxied})})
			}
			acts = append(acts, action{title: core.T("Delete…", "Sil…"), ask: core.T("Delete this record?", "Bu kayıt silinsin mi?"), do: post(c, b+"/records/"+r.ID+"/remove", nil)})
			rows = append(rows, row{cells: []string{"  " + core.ShowDomain(r.Name), r.Type + " " + r.Content, way}, acts: acts})
		}
	}
	return nil, rows, []action{link}, nil
}
