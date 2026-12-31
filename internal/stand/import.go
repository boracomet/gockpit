package stand

import (
	"encoding/json"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/foreign"
)

// imports answers as if every archive were the same small account of cPanel.
func (e *Engine) imports() {
	found := func() core.Found {
		s := core.Site{ID: 1, Domain: "eski.example", Aliases: []string{"eski2.example"}, Kind: core.KindPHP, Dir: "eski.example", Public: "public", Cert: "acme", ForceHTTPS: true, PHP: core.PHP{Version: "8.3"}}
		return core.Found{Kind: "cpanel", Name: "eski", Size: 48 << 20, Moved: []core.Moved{{From: "/home/eski/public_html", Site: 1, To: "public"}}, Lost: []string{}, Boxes: []string{"satis@eski.example"},
			Notes: []core.Text{core.T("Mailing lists are not taken over.", "E-posta listeleri alınmaz.")},
			Parcel: core.Parcel{Format: core.ParcelFormat, IPs: []string{"192.0.2.77"}, Sites: []core.ParcelSite{{Site: s, Files: true, Backup: true}},
				Databases: []core.ParcelDB{{Engine: "mariadb", Name: "eski_wp", User: "eski_wp", Site: 1}},
				Mail:      []core.ParcelMail{{Domain: "eski.example", Boxes: []core.Mailbox{{Address: "info@eski.example", Hash: "$6$sample$sample", Quota: 1024}, {Address: "satis@eski.example", Quota: 1024}}, Aliases: []core.MailAlias{{From: "bilgi@eski.example", To: []string{"info@eski.example"}}}}},
				Zones:     []core.Zone{{Name: "eski.example", Records: []core.Record{{ID: 1, Name: "@", Type: "A", Value: "192.0.2.77"}, {ID: 2, Name: "@", Type: "MX", Value: "eski.example"}, {ID: 3, Name: "uzak", Type: "A", Value: "198.51.100.9"}}}},
				Jobs:      []core.Job{{Site: 1, When: "0 3 * * *", Command: "php cron.php"}}, FTP: []core.FTPUser{}, Keys: []core.ParcelKey{}}}
	}
	var more []core.ParcelDB // dumps that were added on their own
	e.Say("import.drop", nil)
	e.Say("import.put", nil)
	e.Say("import.open", found())
	e.On("import.add", func(json.RawMessage) (any, error) {
		f := found()
		more = []core.ParcelDB{{Engine: "mariadb", Name: "db", User: "db"}}
		f.Parcel.Databases = append(f.Parcel.Databases, more...)
		return f, nil
	})
	e.On("import.fit", func(raw json.RawMessage) (any, error) {
		var in struct{ Account string }
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		f := found()
		f.Parcel.Databases = append(f.Parcel.Databases, more...)
		more = nil
		for i := range f.Parcel.Databases {
			d := &f.Parcel.Databases[i]
			d.Name = foreign.NewName(in.Account, "eski", d.Name)
			d.User = d.Name
		}
		f.Name, f.Account, f.Parcel.Account = in.Account, in.Account, in.Account
		return f, nil
	})
}
