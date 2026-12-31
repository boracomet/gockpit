package main

import (
	"cmp"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Addresses of the panel, and how people sign in.

type panelAddress struct {
	panel.Address
	URL    string `json:"url"`
	Ready  bool   `json:"ready"`
	Google bool   `json:"google"`
}

type signinPage struct {
	Addresses []panelAddress `json:"addresses"`
	Panel     *struct {
		Name   string `json:"name"`
		Google bool   `json:"google"`
	} `json:"panel,omitempty"`
	Duty     string             `json:"duty"`
	Reseller *panel.ResellerSet `json:"reseller,omitempty"`
}

func (c *cmd) signin() (s signinPage, err error) { return s, c.Get(c, "/signin", &s) }

func (c *cmd) address(name string) (panelAddress, error) {
	s, err := c.signin()
	if err != nil {
		return panelAddress{}, err
	}
	for _, a := range s.Addresses {
		if strings.EqualFold(a.Name, name) || a.Title() == name {
			return a, nil
		}
	}
	return panelAddress{}, none("The panel has no address", "Panelin böyle bir adresi yok:", name)
}

func (a panelAddress) state() string {
	switch {
	case a.Ready:
		return tr("ready", "hazır")
	case a.CertError != nil:
		return a.CertError.In(locale)
	}
	return tr("getting ready", "hazırlanıyor")
}

func addresses(c *cmd) error {
	s, err := c.signin()
	if err != nil {
		return err
	}
	rows := [][]string{}
	if s.Panel != nil && s.Panel.Name != "" {
		rows = append(rows, []string{s.Panel.Name, tr("everybody", "herkes"), onOff(s.Panel.Google), ""})
	}
	for _, a := range s.Addresses {
		rows = append(rows, []string{a.Title(), a.Owner, onOff(a.Google), a.state()})
	}
	return c.show(s, []string{tr("address", "adres"), tr("for", "kimin"), "google", tr("state", "durum")}, rows)
}

func addressAdd(c *cmd) error {
	in := map[string]any{"name": c.args[0]}
	if c.As == "" {
		if !c.on("for") {
			return say("Say which reseller it is for: --for EMAIL", "Hangi bayi için olduğunu yazın: --for EPOSTA")
		}
		p, err := c.person(c.get("for"))
		if err != nil {
			return err
		}
		in["user"] = p.ID
	}
	d, err := c.Post(c, "/signin/addresses", in)
	if err := c.done(d, err); err != nil || c.on("json") {
		return err
	}
	return addressShow(c)
}

func addressShow(c *cmd) error {
	a, err := c.address(c.args[0])
	if err != nil {
		return err
	}
	var x struct {
		Address panelAddress `json:"address"`
		Record  core.Record  `json:"record"`
	}
	if err := c.Get(c, "/signin/"+id(a.ID), &x); err != nil {
		return err
	}
	rows := [][]string{{tr("address", "adres"), x.Address.URL}, {tr("for", "kimin"), x.Address.Owner}, {tr("state", "durum"), x.Address.state()}, {"DNS", x.Record.Type + "  " + x.Record.Name + "  " + x.Record.Value}}
	if x.Address.CertUntil > 0 {
		rows = append(rows, []string{tr("certificate until", "sertifika bitişi"), when(x.Address.CertUntil)})
	}
	return c.show(x, nil, append(rows, []string{"google", onOff(x.Address.Google)}))
}

func addressDo(what string) func(*cmd) error {
	return func(c *cmd) error {
		a, err := c.address(c.args[0])
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/signin/"+id(a.ID)+"/"+what, nil))
	}
}

func addressAllow(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	on, err := yesNo(c.args[1])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/addresses", map[string]bool{"on": on}))
}

func yesNo(s string) (bool, error) {
	if s != "on" && s != "off" {
		return false, say("Write on or off.", "on ya da off yazın.")
	}
	return s == "on", nil
}

// reseller is who a command is for: the one after --for, or the person of --as.
func (c *cmd) reseller() (int64, error) {
	if !c.on("for") {
		if c.As == "" {
			return 0, say("Say which reseller it is for: --for EMAIL", "Hangi bayi için olduğunu yazın: --for EPOSTA")
		}
		return strconv.ParseInt(c.As, 10, 64)
	}
	p, err := c.person(c.get("for"))
	return p.ID, err
}

func brandCmd(c *cmd) error {
	who, err := int64(0), error(nil) // the whole panel
	if c.on("for") || c.As != "" {
		if who, err = c.reseller(); err != nil {
			return err
		}
	}
	if c.on("name") {
		name := c.get("name")
		if name == "on" { // nothing after it
			name = ""
		}
		if err := c.done(c.Post(c, "/signin/brand", map[string]any{"user": who, "name": name})); err != nil {
			return err
		}
	}
	if c.on("colour") {
		colour := c.get("colour")
		if colour == "off" || colour == "on" {
			colour = ""
		}
		if err := c.done(c.Post(c, "/signin/brand", map[string]any{"user": who, "colour": colour})); err != nil {
			return err
		}
	}
	if c.on("no-logo") {
		return c.done(c.Post(c, "/signin/logo/remove", map[string]any{"user": who}))
	}
	if c.on("logo") {
		st, err := os.Stat(c.get("logo"))
		if err != nil {
			return err
		}
		if st.Size() > panel.MostLogo {
			return say("The picture is larger than 1 MB.", "Resim 1 MB'tan büyük.")
		}
		raw, err := os.ReadFile(c.get("logo"))
		if err != nil {
			return err
		}
		return c.done(c.Put(c, "/signin/logo?user="+id(who), raw))
	}
	if c.on("name") || c.on("colour") {
		return nil
	}
	var v struct {
		Brand, Reseller *panel.ResellerSet
	}
	at := "/signin"
	if c.on("for") {
		at = "/customers/" + id(who)
	}
	if err := c.Get(c, at, &v); err != nil {
		return err
	}
	b := cmp.Or(v.Reseller, v.Brand)
	if b == nil {
		return say("Only resellers and the whole panel have a name and a logo of their own.", "Yalnızca bayilerin ve panelin kendi adı ve logosu olur.")
	}
	return c.show(b, nil, [][]string{{tr("name", "ad"), cmp.Or(b.Name, "-")}, {tr("colour", "renk"), cmp.Or(b.Colour, "-")}, {"logo", onOff(b.Logo != "")}})
}

func google(c *cmd) error {
	at := "/signin/0"
	if len(c.args) > 0 {
		a, err := c.address(c.args[0])
		if err != nil {
			return err
		}
		at = "/signin/" + id(a.ID)
	}
	if c.on("off") {
		return c.done(c.Post(c, at+"/google/off", nil))
	}
	var x struct {
		Google panel.GoogleSet `json:"google"`
	}
	if err := c.Get(c, at, &x); err != nil {
		return err
	}
	if !c.on("client") && !c.on("secret") && !c.on("by-mail") {
		return c.show(x.Google, nil, [][]string{{"google", onOff(x.Google.On)}, {tr("client ID", "istemci kimliği"), x.Google.Client}, {tr("redirect address for Google", "Google için yönlendirme adresi"), cmp.Or(x.Google.Back, tr("the server has no name yet", "sunucunun henüz adı yok"))}, {tr("first time by e-mail", "ilk giriş e-postayla"), onOff(x.Google.ByMail)}})
	}
	in := map[string]any{"client": x.Google.Client, "secret": c.get("secret"), "by_mail": x.Google.ByMail}
	if c.on("client") {
		in["client"] = c.get("client")
	}
	if c.on("by-mail") {
		in["by_mail"] = c.get("by-mail") != "off"
	}
	return c.done(c.Post(c, at+"/google", in))
}

func passkeys(c *cmd) error {
	var x struct {
		Keys []panel.Passkey `json:"passkeys"`
	}
	if err := c.Get(c, "/account", &x); err != nil {
		return err
	}
	rows := [][]string{}
	for _, k := range x.Keys {
		rows = append(rows, []string{id(k.ID), k.Name, k.Host, when(k.Created), when(k.Used)})
	}
	return c.show(x.Keys, []string{tr("number", "numara"), tr("name", "ad"), tr("works at", "çalıştığı yer"), tr("made", "eklendi"), tr("last used", "son kullanım")}, rows)
}

func passkeyRemove(c *cmd) error {
	return c.done(c.Post(c, "/account/passkeys/"+c.args[0]+"/remove", nil))
}

func secondStep(c *cmd) error {
	if len(c.args) > 0 {
		who := c.args[0]
		if who == "off" {
			who = ""
		}
		return c.done(c.Post(c, "/signin/duty", map[string]string{"who": who}))
	}
	s, err := c.signin()
	if err != nil {
		return err
	}
	word := map[string]string{"": tr("nobody", "kimse"), "staff": tr("administrators and resellers", "yöneticiler ve bayiler"), "all": tr("everybody", "herkes")}[s.Duty]
	rows := [][]string{{tr("needed by", "zorunlu olanlar"), word}}
	if s.Reseller != nil {
		rows = [][]string{{tr("needed by customers", "müşteriler için zorunlu"), onOff(s.Reseller.Duty)}}
	}
	return c.show(s, nil, rows)
}

func secondCustomers(c *cmd) error {
	who, err := c.reseller()
	if err != nil {
		return err
	}
	if len(c.args) == 0 {
		return say("Write on or off.", "on ya da off yazın.")
	}
	on, err := yesNo(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/signin/customers", map[string]any{"user": who, "on": on}))
}

func secondDrop(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	if p.Role == panel.Admin {
		return fmt.Errorf("%s %s password %s --drop-code", tr("For an administrator:", "Yönetici için:"), brand.Bin, p.Email)
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/second/remove", nil))
}

func secondCodes(c *cmd) error { return c.done(c.Post(c, "/account/2fa/codes", nil)) }
