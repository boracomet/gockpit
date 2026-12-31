package main

import (
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

var accessCommands = []command{
	{"access", core.T("how to reach the files: SFTP, SSH keys and FTP, with --as EMAIL", "dosyalara erişim: SFTP, SSH anahtarları ve FTP, --as EPOSTA ile"), access},
	{"access password [--password P]", core.T("new password for SFTP and SSH", "SFTP ve SSH için yeni parola"), accessPassword},
	{"access key KEY|FILE [--name NAME]", core.T("let an SSH key in", "bir SSH anahtarına izin ver"), accessKey},
	{"access key remove NUMBER --yes", core.T("this key no longer works", "bu anahtar artık geçmez"), accessKeyRemove},
	{"access ftp NAME [--password P] [--path FOLDER]", core.T("an FTP account for one folder", "tek klasör için FTP hesabı"), accessFTP},
	{"access ftp remove NAME --yes", core.T("delete an FTP account", "FTP hesabını sil"), accessFTPRemove},
}

type accessPage struct {
	Keys    []panel.Key `json:"keys"`
	FTP     []panel.FTP `json:"ftp"`
	Host    string      `json:"host"`
	Account string      `json:"account"`
	Open    struct {
		SSH bool `json:"ssh"`
		FTP bool `json:"ftp"`
	} `json:"open"`
}

func (c *cmd) access() (p accessPage, err error) { return p, c.Get(c, "/access", &p) }

func access(c *cmd) error {
	p, err := c.access()
	if err != nil {
		return err
	}
	rows := [][]string{}
	if p.Open.SSH {
		rows = append(rows, []string{"SFTP", "", p.Account + "@" + p.Host, ""})
	}
	for _, k := range p.Keys {
		kind, _, _ := strings.Cut(k.Key, " ")
		rows = append(rows, []string{tr("key", "anahtar"), id(k.ID), k.Name, kind})
	}
	for _, f := range p.FTP {
		rows = append(rows, []string{"FTP", "", f.Name, f.Path})
	}
	return c.show(p, []string{tr("kind", "tür"), tr("number", "numara"), tr("name", "ad"), ""}, rows)
}

func accessPassword(c *cmd) error {
	word := c.get("password")
	if word == "" {
		word = core.Password()
	}
	d, err := c.Post(c, "/access/password", map[string]string{"password": word})
	if err == nil && c.get("password") == "" {
		d.Show = append(d.Show, api.Shown{Name: tr("Password", "Parola"), Value: word})
	}
	return c.done(d, err)
}

func accessKey(c *cmd) error {
	key := strings.Join(c.args, " ")
	if raw, err := os.ReadFile(c.args[0]); err == nil {
		if key = string(raw); strings.Contains(key, "PRIVATE KEY") {
			return say("This is the private half of the key. It stays with you; give the file that ends in .pub.", "Bu, anahtarın gizli yarısı. O sizde kalır; .pub ile biten dosyayı verin.")
		}
	}
	return c.done(c.Post(c, "/access/keys", map[string]string{"name": c.get("name"), "key": strings.TrimSpace(key)}))
}

func accessKeyRemove(c *cmd) error {
	n, err := strconv.ParseInt(c.args[0], 10, 64)
	if err != nil {
		return say("Give the number of the key. \"access\" shows it.", "Anahtarın numarasını yazın. \"access\" gösterir.")
	}
	return c.done(c.Post(c, "/access/keys/"+id(n)+"/remove", nil))
}

func accessFTP(c *cmd) error {
	word := c.get("password")
	if word == "" {
		word = core.Password()
	}
	d, err := c.Post(c, "/access/ftp", map[string]string{"name": c.args[0], "password": word, "path": c.get("path")})
	if err == nil && c.get("password") == "" {
		d.Show = append(d.Show, api.Shown{Name: tr("Password", "Parola"), Value: word})
	}
	return c.done(d, err)
}

func accessFTPRemove(c *cmd) error {
	p, err := c.access()
	if err != nil {
		return err
	}
	for _, f := range p.FTP {
		if f.Name == c.args[0] || f.Name == p.Account+"-"+c.args[0] {
			return c.done(c.Post(c, "/access/ftp/"+id(f.ID)+"/remove", nil))
		}
	}
	return say("There is no FTP account with this name.", "Bu adda bir FTP hesabı yok.")
}
