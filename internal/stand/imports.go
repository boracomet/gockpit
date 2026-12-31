package stand

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// imports answers like an engine that was given a backup of cPanel.
func (e *Engine) imports() {
	found := func() engine.Found {
		return engine.Found{Kind: "cpanel", Account: "gezi", Email: "deniz@gezi.example", Size: 212 << 20, Files: 4120,
			Parcel: core.Parcel{Format: core.ParcelFormat, Account: "gezi", IPs: []string{"192.0.2.44"},
				Sites:     []core.ParcelSite{{Site: core.Site{ID: 1, Domain: "gezi.example", Aliases: []string{"www.gezi.example"}, Kind: core.KindPHP, Dir: "gezi.example", Public: "public", Web: "apache", PHP: core.PHP{Version: "8.3"}}, Files: true}},
				Databases: []core.ParcelDB{{Engine: "mariadb", Name: "gezi_wp", User: "gezi_wp", Site: 1}},
				Mail:      []core.ParcelMail{{Domain: "gezi.example", Boxes: []core.Mailbox{{Address: "bilgi@gezi.example", Hash: "$6$sample$sample", Quota: 1024}}, Aliases: []core.MailAlias{{From: "satis@gezi.example", To: []string{"bilgi@gezi.example"}}}}},
				Zones:     []core.Zone{{Name: "gezi.example", Records: []core.Record{{ID: 1, Name: "@", Type: "NS", Value: "ns1.eski.example"}, {ID: 2, Name: "@", Type: "A", Value: "192.0.2.44"}, {ID: 3, Name: "@", Type: "MX", Value: "gezi.example", Prio: 10}, {ID: 4, Name: "blog", Type: "CNAME", Value: "gezi.example"}}}},
				Jobs:      []core.Job{{ID: 1, Site: 1, When: "*/15 * * * *", Command: "php wp-cron.php"}}},
			Notes: []core.Text{core.Tf("The mailing list %s cannot come along.", "%s e-posta listesi gelemiyor.", "haber@gezi.example")}}
	}
	e.Say("import.put", nil)
	e.Say("import.fetch", nil)
	e.Say("import.drop", nil)
	e.On("import.new", func(json.RawMessage) (any, error) { return core.Secret(20), nil })
	var mu sync.Mutex
	all := map[string]engine.Found{}
	do := func(op string, f func(x engine.Found, stage, account, domain string) (engine.Found, any)) {
		e.On(op, func(raw json.RawMessage) (any, error) {
			var in struct{ Stage, Account, Domain string }
			_ = json.Unmarshal(raw, &in)
			mu.Lock()
			defer mu.Unlock()
			now, out := f(all[in.Stage], in.Stage, in.Account, in.Domain)
			all[in.Stage] = now
			return out, nil
		})
	}
	do("import.look", func(_ engine.Found, _, _, domain string) (engine.Found, any) {
		f := found()
		if domain != "" { // files of one site
			f = engine.Found{Kind: "files", Account: "files", Size: 48 << 20, Files: 912, Notes: []core.Text{}, Parcel: core.Parcel{Format: core.ParcelFormat, IPs: []string{},
				Sites: []core.ParcelSite{{Site: core.Site{ID: 1, Domain: domain, Kind: core.KindPHP, Dir: domain, Public: "public", PHP: core.PHP{Version: "8.4"}}, Files: true}}}}
		}
		return f, f
	})
	do("import.dump", func(f engine.Found, _, _, _ string) (engine.Found, any) {
		f.Parcel.Databases = []core.ParcelDB{{Engine: "mariadb", Name: "butik", User: "butik", Site: 1}}
		return f, f
	})
	do("import.ready", func(f engine.Found, _, account, _ string) (engine.Found, any) {
		raw, _ := json.Marshal(f.Parcel)
		var p core.Parcel // the sample itself stays as it is
		_ = json.Unmarshal(raw, &p)
		p.Account = account
		for n := range p.Sites {
			p.Sites[n].Account = account
		}
		for n := range p.Databases {
			d := &p.Databases[n]
			_, name, ok := strings.Cut(d.Name, "_")
			if !ok {
				name = d.Name
			}
			d.Name = account + "_" + name
			d.User = d.Name
		}
		return f, p
	})
}
