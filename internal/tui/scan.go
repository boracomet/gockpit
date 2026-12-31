package tui

import (
	"context"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

func scans(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Scan engine.Scan `json:"scan"`
	}
	if err := c.Get(ctx, "/scan", &v); err != nil {
		return nil, nil, nil, err
	}
	if !v.Scan.Ready {
		return nil, []row{{cells: []string{"ClamAV"}, note: core.T("The scanner is not installed. An administrator finds it under Programs.", "Tarayıcı kurulu değil. Yönetici onu Programlar'da bulur.").In(l)}}, nil, nil
	}
	do := func(what, path string) func(context.Context, map[string]string) (api.Done, error) {
		return post(c, "/scan/"+what, map[string][]string{"paths": {path}})
	}
	var rows []row
	for _, f := range v.Scan.Found {
		rows = append(rows, row{cells: []string{"▲ " + f.Path, f.Name, core.T("suspicious", "şüpheli").In(l)}, bad: true, acts: []action{
			{title: core.T("Lock up", "Kilitle"), do: do("lock", f.Path)},
			{title: core.T("It is harmless…", "Zararsız…"), ask: core.T("The scan will not mention it again.", "Tarama bundan bir daha söz etmez."), do: do("fine", f.Path)}}})
	}
	for _, f := range v.Scan.Locked {
		rows = append(rows, row{cells: []string{"● " + f.Path, f.Name, core.T("locked up", "kilitli").In(l)}, acts: []action{
			{title: core.T("Bring back…", "Geri koy…"), ask: core.T("The website can use this file again.", "Web sitesi bu dosyayı yeniden kullanabilir."), do: do("back", f.Path)},
			{title: core.T("Delete…", "Sil…"), ask: core.T("The file is gone for good.", "Dosya kalıcı olarak silinir."), do: do("remove", f.Path)}}})
	}
	return []string{core.T("file", "dosya").In(l), core.T("virus", "virüs").In(l), core.T("state", "durum").In(l)}, rows, []action{{title: core.T("Scan now", "Şimdi tara"), do: post(c, "/scan", nil)}}, nil
}
