package tui

import (
	"context"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// access shows how programs reach the files: SFTP, SSH keys and FTP.
func access(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Keys    []panel.Key `json:"keys"`
		FTP     []panel.FTP `json:"ftp"`
		Host    string      `json:"host"`
		Ready   bool        `json:"ftp_ready"`
		Account string      `json:"account"`
		Open    struct{ SSH, FTP bool }
	}
	if err := c.Get(ctx, "/access", &v); err != nil {
		return nil, nil, nil, err
	}
	password := field{key: "password", label: core.T("Password", "Parola"), value: core.Password(), hint: core.T("Write it down now, it is not shown again.", "Şimdi not edin, bir daha gösterilmez.")}
	rows, news := []row{}, []action{}
	if v.Open.SSH {
		rows = append(rows, row{cells: []string{"SFTP", v.Account + "@" + v.Host, ""}, acts: []action{{title: core.T("New password", "Yeni parola"), fields: []field{password}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return c.Post(ctx, "/access/password", v)
		}}}})
		news = append(news, action{title: core.T("New SSH key", "Yeni SSH anahtarı"), fields: []field{
			{key: "name", label: core.T("Name", "Ad")},
			{key: "key", label: core.T("Key", "Anahtar"), hint: core.T("The line in the file that ends in .pub.", ".pub ile biten dosyadaki satır.")},
		}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return c.Post(ctx, "/access/keys", v)
		}})
	}
	for _, k := range v.Keys {
		kind, _, _ := strings.Cut(k.Key, " ")
		rows = append(rows, row{cells: []string{core.T("SSH key", "SSH anahtarı").In(l), k.Name, kind}, acts: []action{
			{title: core.T("Take away…", "Kaldır…"), ask: core.Tf("The key %s no longer opens your files.", "%s anahtarı artık dosyalarınızı açmaz.", k.Name), do: post(c, "/access/keys/"+itoa(k.ID)+"/remove", nil)},
		}})
	}
	for _, f := range v.FTP {
		rows = append(rows, row{cells: []string{"FTP", f.Name, f.Path}, acts: []action{
			{title: core.T("Delete…", "Sil…"), ask: core.Tf("%s can no longer sign in. The files stay.", "%s artık giremez. Dosyalar kalır.", f.Name), do: post(c, "/access/ftp/"+itoa(f.ID)+"/remove", nil)},
		}})
	}
	if v.Ready && v.Open.FTP {
		news = append(news, action{title: core.T("New FTP account", "Yeni FTP hesabı"), fields: []field{
			{key: "name", label: core.Tf("Name, after %s-", "Ad, %s- sonrası", v.Account)}, password,
			{key: "path", label: core.T("Folder", "Klasör"), value: "sites"},
		}, do: func(ctx context.Context, v map[string]string) (api.Done, error) { return c.Post(ctx, "/access/ftp", v) }})
	}
	return []string{core.T("kind", "tür").In(l), core.T("name", "ad").In(l), ""}, rows, news, nil
}
