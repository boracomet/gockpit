package main

import (
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

func scanCommands() []command {
	return []command{
		{"scan [--user EMAIL]", core.T("what the last virus scan found", "son virüs taramasının buldukları"), scanShow},
		{"scan run [--user EMAIL]", core.T("look for viruses in all files of an account", "hesabın bütün dosyalarında virüs ara"), scanRun},
		{"scan lock PATH [--user EMAIL]", core.T("lock a suspicious file up, so that nothing can run it", "şüpheli dosyayı kilitle, hiçbir şey çalıştıramasın"), scanDo("lock")},
		{"scan back PATH [--user EMAIL]", core.T("bring a locked file back", "kilitli dosyayı geri koy"), scanDo("back")},
		{"scan fine PATH [--user EMAIL]", core.T("say that a file is harmless", "bir dosyaya zararsız de"), scanDo("fine")},
		{"scan remove PATH --yes [--user EMAIL]", core.T("delete a locked file for good", "kilitli dosyayı kalıcı olarak sil"), scanDo("remove")},
		{"scan nights [on|off] [--server NAME]", core.T("scan the files of all accounts every night", "bütün hesapların dosyalarını her gece tara"), scanNights},
	}
}

func (c *cmd) whose() (string, error) {
	if c.get("user") == "" {
		return "", nil
	}
	p, err := c.person(c.get("user"))
	return "?user=" + id(p.ID), err
}

func scanShow(c *cmd) error {
	q, err := c.whose()
	if err != nil {
		return err
	}
	var in struct {
		Scan engine.Scan `json:"scan"`
	}
	if err := c.Get(c, "/scan"+q, &in); err != nil {
		return err
	}
	rows := [][]string{}
	for _, f := range in.Scan.Found {
		rows = append(rows, []string{"▲ " + tr("suspicious", "şüpheli"), f.Path, f.Name})
	}
	for _, f := range in.Scan.Locked {
		rows = append(rows, []string{"● " + tr("locked up", "kilitli"), f.Path, f.Name})
	}
	return c.show(in.Scan, []string{tr("state", "durum"), tr("file", "dosya"), tr("virus", "virüs")}, rows)
}

func scanRun(c *cmd) error {
	q, err := c.whose()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/scan"+q, nil))
}

func scanDo(what string) func(*cmd) error {
	return func(c *cmd) error {
		q, err := c.whose()
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/scan/"+what+q, map[string][]string{"paths": c.args}))
	}
}

func scanNights(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/scan/nights?server="+id(s), map[string]bool{"on": len(c.args) == 0 || c.args[0] != "off"}))
}
