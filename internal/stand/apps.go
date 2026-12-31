package stand

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

const wordpressCare = `=====care=====
{"plugins":[{"name":"woocommerce","title":"WooCommerce","version":"11.2.0","newest":"11.2.1","on":true,"auto":false,"note":"Ürün satmak için."},{"name":"contact-form-7","title":"Contact Form 7","version":"6.3","newest":"","on":true,"auto":true,"note":"Basit iletişim formları."},{"name":"hello","title":"Hello Dolly","version":"1.7.2","newest":"","on":false,"auto":false,"note":""}],
"themes":[{"name":"kahve","title":"Kahve","version":"1.4","newest":"","on":true,"parent":false,"auto":false},{"name":"twentytwentysix","title":"Twenty Twenty-Six","version":"1.2","newest":"1.3","on":false,"parent":true,"auto":false}],
"maintenance":false,"debug":false,"shows":false,"log":true,"editor":true,"open":false,"admin":true,"signup":false,"role":"subscriber","keys":false,"https":true,"admins":["defne"],"left":["yedek.sql"],"hidden":false,"php":"8.3.27"}`

// version is what the programs of the sample say about themselves; the shop knows a newer one.
const version = "7.1.4"

func (e *Engine) apps() {
	now := time.Now().Unix()
	e.On("app.ask", func(raw json.RawMessage) (any, error) {
		var in struct {
			Script string `json:"script"`
			Loud   bool   `json:"loud"`
		}
		_ = json.Unmarshal(raw, &in)
		line := strings.TrimSpace(in.Script)
		switch line = line[strings.LastIndexByte(line, '\n')+1:]; {
		case line == "version":
			return version, nil
		case line == "care":
			return wordpressCare, nil
		case line == "files":
			return "Warning: File doesn't verify against checksum: wp-includes/load.php\nWarning: File should not exist: wp-includes/x.php", nil
		case line == "login":
			return "https://kahve.example/panel-login-sample.php", nil
		case line == "debuglog":
			return "[31-Dec-2026 14:02:11 UTC] PHP Warning:  Undefined variable $fiyat in wp-content/themes/kahve/menu.php on line 31", nil
		case strings.HasPrefix(line, "du "):
			return "91420", nil
		case strings.HasPrefix(in.Script, "PUBLIC="):
			return "/eski\t6.9.1\tdefne_wp\tdefne\n", nil
		}
		return "", nil
	})
	e.Say("app.base", map[string]string{"mariadb": "11.8.3", "postgresql": "17.6"})
	e.Say("app.save", engine.AppCopy{Name: "20261231-140000", At: now, Size: 41 << 20, Version: version})
	e.Say("app.copies", []engine.AppCopy{{Name: "20261230-041200", At: now - 34*3600, Size: 41 << 20, Version: "7.1.3", Why: "update"}, {Name: "20261221-101500", At: now - 10*86400, Size: 40 << 20, Version: "7.1.3"}})
}

// programs lets the panel know the newest versions without asking anybody, and gives Defne two programs.
func programs(ctx context.Context, p *panel.Panel, d *panel.User, site int64) error {
	for _, a := range panel.Catalog {
		for _, key := range []string{a.Name, a.Name + "/amd64", a.Name + "/arm64", a.Name + "/8.3", a.Name + "/8.4", a.Name + "/8.3/mariadb 11.8", a.Name + "/8.4/mariadb 11.8"} {
			r, _ := json.Marshal(panel.Release{Version: "7.2.0", File: "https://download.example/" + a.Name + ".zip", Sum: "sha256:" + strings.Repeat("0", 64)})
			if _, err := p.DB.ExecContext(ctx, `INSERT INTO releases (app, data, at) VALUES (?1, ?2, ?3) ON CONFLICT (app) DO UPDATE SET data = ?2, at = ?3`, key, string(r), time.Now().AddDate(10, 0, 0).Unix()); err != nil {
				return err
			}
		}
	}
	p.Makers = func(context.Context, string) ([]byte, error) {
		return []byte(`{"plugins":[{"name":"Classic Editor","slug":"classic-editor","version":"1.6.7","short_description":"The editor from before."}],"themes":[{"name":"Astra","slug":"astra","version":"4.11.1"}]}`), nil
	}
	for _, in := range []panel.NewApp{{App: "wordpress", Site: site, Title: "Defne Kahve", Admin: "defne", Email: "defne@kahve.example", Auto: "small"}, {App: "phpbb", Site: site, Path: "/forum", Title: "Forum", Admin: "defne", Email: "defne@kahve.example", Auto: "off"}} {
		if _, err := p.AddApp(ctx, d, in); err != nil {
			return core.AsError(err)
		}
		p.Wait(10 * time.Second)
	}
	return nil
}
