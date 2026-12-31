package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/integrations"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// What a shop sold.

func orderCommands() []command {
	return []command{
		{"orders", core.T("what a shop sold, and how it stands", "bir mağazanın sattıkları ve durumları"), orders},
		{"orders show NUMBER", core.T("one order, with the letter for the customer", "bir sipariş, müşteriye yazılacak iletiyle"), orderShow},
		{"orders add NUMBER EMAIL --package NAME [--domain a.com] [--app wordpress] [--name NAME] [--password P] [--server NAME] [--invite]", core.T("set an order up by hand; the same number makes nothing twice", "bir siparişi elle kur; aynı numara hiçbir şeyi iki kez yapmaz"), orderAdd},
		{"orders set NUMBER [--package NAME] [--password P] [--email NEW] [--name NAME]", core.T("change its account", "hesabını değiştir"), orderSet},
		{"orders pause NUMBER", core.T("switch its account and sites off", "hesabını ve sitelerini duraklat"), orderPause(true)},
		{"orders resume NUMBER", core.T("switch them on again", "yeniden aç"), orderPause(false)},
		{"orders link NUMBER [--open files]", core.T("a link that signs in to its account once, within two minutes; --open app for the installed program", "hesabını iki dakika içinde bir kez açan bağlantı; kurulu program için --open app"), orderLink},
		{"orders adopt NUMBER EMAIL", core.T("give an account that is there already the number of an order", "var olan bir hesaba sipariş numarası ver"), orderAdopt},
		{"orders remove NUMBER --yes", core.T("delete its account; the backups stay", "hesabını sil; yedekleri kalır"), orderRemove},
		{"orders connect SHOP", core.T("an app password for a shop, only for orders: whmcs, hostbill, blesta, wisecp, fossbilling, clientexec, php, node, python or golang", "bir mağaza için yalnızca siparişleri açan uygulama parolası: whmcs, hostbill, blesta, wisecp, fossbilling, clientexec, php, node, python ya da golang"), orderConnect},
		{"orders module SHOP [--out FILE]", core.T("save the module or library for a shop as a zip file", "bir mağazanın modülünü ya da kitaplığını zip olarak kaydet"), orderModule},
	}
}

var orderStates = map[string]core.Text{"ready": core.T("ready", "hazır"), "working": core.T("being set up", "kuruluyor"), "failed": core.T("did not work", "kurulamadı"), "paused": core.T("paused", "duraklatıldı"), "gone": core.T("deleted", "silindi")}

func orders(c *cmd) error {
	var v struct {
		Orders []panel.Order `json:"orders"`
	}
	if err := c.Get(c, "/orders", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, o := range v.Orders {
		rows = append(rows, []string{o.Number, o.Shop, o.Email, o.Package, o.Domain, orderStates[o.State].In(locale)})
	}
	return c.show(v.Orders, []string{tr("number", "numara"), tr("shop", "mağaza"), tr("e-mail", "e-posta"), tr("package", "paket"), tr("domain", "alan adı"), tr("state", "durum")}, rows)
}

func orderShow(c *cmd) error {
	var d panel.Delivery
	if err := c.Get(c, "/orders/"+c.args[0], &d); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(d, nil, nil)
	}
	fmt.Println(d.Number, "·", orderStates[d.State].In(locale))
	if d.Error != nil {
		fmt.Println("▲", d.Error.In(locale))
	}
	if d.State != "gone" {
		fmt.Print("\n" + d.Letter.Text)
	}
	return nil
}

func orderAdd(c *cmd) error {
	err := c.done(c.Post(c, "/orders", panel.NewOrder{Number: c.args[0], Email: c.args[1], Shop: "CLI", Package: c.get("package"), Domain: c.get("domain"), App: c.get("app"), Name: c.get("name"), Password: c.get("password"), Server: c.get("server"), Locale: locale, Invite: c.on("invite")}))
	for err == nil {
		var d panel.Delivery
		if err = c.Get(c, "/orders/"+c.args[0], &d); err != nil || d.State != "working" {
			if err == nil && d.Error != nil {
				err = errors.New(d.Error.In(locale))
			}
			break
		}
		time.Sleep(time.Second)
	}
	return err
}

func orderSet(c *cmd) error {
	return c.done(c.Post(c, "/orders/"+c.args[0], panel.ChangeOrder{Package: c.get("package"), Password: c.get("password"), Email: c.get("email"), Name: c.get("name")}))
}

func orderPause(on bool) func(*cmd) error {
	return func(c *cmd) error {
		return c.done(c.Post(c, "/orders/"+c.args[0]+"/pause", map[string]bool{"on": on}))
	}
}

func orderLink(c *cmd) error {
	d, err := c.Post(c, "/orders/"+c.args[0]+"/link", map[string]string{"open": c.get("open")})
	if err != nil {
		return err
	}
	var out struct {
		Link string `json:"link"`
	}
	if err := json.Unmarshal(d.Data, &out); err != nil {
		return err
	}
	fmt.Println(out.Link)
	return nil
}

func orderAdopt(c *cmd) error {
	p, err := c.person(c.args[1])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/orders/adopt", map[string]any{"order": c.args[0], "account": p.ID}))
}

func orderRemove(c *cmd) error {
	return c.done(c.Post(c, "/orders/"+c.args[0]+"/remove", map[string]string{"confirm": c.args[0]}))
}

func orderConnect(c *cmd) error {
	return c.done(c.Post(c, "/orders/shops", map[string]string{"kit": strings.ToLower(c.args[0])}))
}

func orderModule(c *cmd) error {
	name := strings.ToLower(c.args[0])
	i := slices.IndexFunc(integrations.Kits, func(k integrations.Kit) bool { return k.Name == name })
	if i < 0 {
		return none("There is no module for this:", "Bunun için bir modül yok:", c.args[0])
	}
	to := c.get("out")
	if to == "" {
		to = brand.Bin + "-" + name + ".zip"
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := errors.Join(integrations.Kits[i].Zip(f), f.Close()); err != nil {
		return err
	}
	fmt.Println("● " + to)
	return nil
}
