package main

import (
	"cmp"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func mailWhere(c *cmd) error {
	d, err := c.mailDomain(c.args[0])
	if err != nil {
		return err
	}
	where := c.args[1]
	if where == "here" {
		where = core.MailHere
	}
	return c.done(c.Post(c, "/mail/"+id(d.ID)+"/ways", map[string]string{"where": where, "main": c.get("main")}))
}

func mailCopy(c *cmd) error {
	d, err := c.mailDomain(c.args[0])
	if err != nil {
		return err
	}
	to := c.args[1]
	if to == "off" {
		to = ""
	}
	return c.done(c.Post(c, "/mail/"+id(d.ID)+"/copy", map[string]string{"copy": to}))
}

func mailOut(c *cmd) error {
	var now core.MailOut
	at := ""
	if len(c.args) > 0 {
		d, err := c.mailDomain(c.args[0])
		if err != nil {
			return err
		}
		now, at = d.Ways.Out, "/mail/"+id(d.ID)+"/out"
	} else {
		s, err := c.server()
		if err != nil {
			return err
		}
		var v struct {
			Settings panel.MailServer `json:"settings"`
		}
		if err := c.Get(c, "/servers/"+id(s)+"/mail", &v); err != nil {
			return err
		}
		now, at = v.Settings.Out, "/servers/"+id(s)+"/out"
	}
	switch {
	case c.on("off"), c.on("straight"):
		return c.done(c.Post(c, at, core.MailOut{Straight: c.on("straight")}))
	case !c.on("host") && !c.on("port") && !c.on("user") && !c.on("password"):
		way := tr("straight to the receivers", "doğrudan alıcılara")
		if now.Set() {
			way = now.Host + ":" + strconv.Itoa(now.Port) + " " + now.User
		} else if len(c.args) > 0 && !now.Straight {
			way = tr("the way of the server", "sunucunun yolundan")
		}
		return c.show(now, nil, [][]string{{tr("mail goes", "posta gider"), way}})
	}
	port, err := strconv.Atoi(cmp.Or(c.get("port"), strconv.Itoa(cmp.Or(now.Port, 587))))
	if err != nil {
		return say("Write a number.", "Bir sayı yazın.")
	}
	return c.done(c.Post(c, at, core.MailOut{Host: cmp.Or(c.get("host"), now.Host), Port: port, User: cmp.Or(c.get("user"), now.User), Password: c.get("password")}))
}

func mailImport(c *cmd) error {
	d, err := c.mailDomain(c.args[0])
	if err != nil {
		return err
	}
	in := io.Reader(os.Stdin)
	if c.args[1] != "-" {
		f, err := os.Open(c.args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/mail/"+id(d.ID)+"/import", map[string]string{"list": string(raw)}))
}

func mailFetch(c *cmd) error {
	_, at, err := c.mailAt(c.args[0])
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(cmp.Or(c.get("port"), "993"))
	if err != nil {
		return say("Write a number.", "Bir sayı yazın.")
	}
	return c.done(c.Post(c, at+"/fetch", core.MailFetch{Host: strings.TrimSpace(c.get("host")), Port: port, User: c.get("user"), Password: c.get("password"), All: c.on("all"), AnyCert: c.on("any-cert")}))
}

func mailEmpty(c *cmd) error {
	_, at, err := c.mailAt(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{"what": "spam"}
	switch {
	case c.on("older"):
		days, err := strconv.Atoi(c.get("older"))
		if err != nil {
			return say("Write a number.", "Bir sayı yazın.")
		}
		in = map[string]any{"what": "old", "days": days}
	case c.on("all"):
		in["what"] = "all"
	}
	return c.done(c.Post(c, at+"/empty", in))
}
