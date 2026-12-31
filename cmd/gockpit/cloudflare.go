package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func cloudCommands() []command {
	return []command{
		{"sites test DOMAIN [--for MINUTES] [--end]", core.T("a public test address for a while, without an account", "bir süreliğine herkese açık test adresi, hesap gerekmez"), siteTest},
		{"cloudflare", core.T("the linked Cloudflare account and its domains", "bağlı Cloudflare hesabı ve alan adları"), cloud},
		{"cloudflare link [--token T]", core.T("link an account; without --token it asks for the token", "hesap bağla; --token yoksa anahtarı sorar"), cloudLink},
		{"cloudflare unlink --yes", core.T("forget the token; everything at Cloudflare stays", "anahtarı unut; Cloudflare'dekiler kalır"), func(c *cmd) error { return c.done(c.Post(c, "/cloudflare/remove", nil)) }},
		{"cloudflare auto [--records on|off] [--orange on|off]", core.T("what happens with the names of new sites", "yeni sitelerin adlarına ne olacağı"), cloudAuto},
		{"cloudflare show DOMAIN", core.T("records and settings of a domain", "alan adının kayıtları ve ayarları"), cloudShow},
		{"cloudflare set DOMAIN [--ssl strict|full|flexible|off] [--attack on] [--development on]", core.T("encryption, attack mode, development mode", "şifreleme, saldırı modu, geliştirme modu"), cloudSet},
		{"cloudflare record DOMAIN NAME TYPE VALUE [--straight] [--ttl 300] [--prio 10]", core.T("add a record; --straight goes past Cloudflare", "kayıt ekle; --straight Cloudflare'i atlar"), cloudRecord},
		{"cloudflare orange DOMAIN NAME [on|off]", core.T("send the visitors of a name through Cloudflare or straight", "bir adın ziyaretçilerini Cloudflare üzerinden ya da doğrudan gönder"), cloudOrange},
		{"cloudflare remove DOMAIN NAME [TYPE] --yes", core.T("delete the records of a name", "bir adın kayıtlarını sil"), cloudRemove},
		{"cloudflare purge DOMAIN [ADDRESS…]", core.T("clear the copies at Cloudflare, all or some", "Cloudflare'deki kopyaları temizle, hepsini ya da bazılarını"), cloudPurge},
		{"cloudflare site DOMAIN [--static on] [--browser DAYS] [--pages on] [--only on] [--tunnel on] [--lead]", core.T("what Cloudflare does for a site; --lead makes its names lead here", "Cloudflare'in bir site için yaptıkları; --lead adları buraya yönlendirir"), cloudSite},
	}
}

func siteTest(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	if c.on("end") {
		return c.done(c.Post(c, "/sites/"+id(s.ID)+"/test/end", nil))
	}
	in := map[string]int{"minutes": 60}
	if c.on("for") {
		if in["minutes"], err = strconv.Atoi(c.get("for")); err != nil {
			return say("--for takes minutes, for instance --for 30", "--for dakika ister, örneğin --for 30")
		}
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/test", in))
}

func onOff(b bool) string {
	if b {
		return tr("on", "açık")
	}
	return tr("off", "kapalı")
}

func cloud(c *cmd) error {
	var v struct {
		Cloud   panel.Cloud       `json:"cloud"`
		Zones   []cloudflare.Zone `json:"zones"`
		Trouble *core.Text        `json:"trouble"`
	}
	if err := c.Get(c, "/cloudflare", &v); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v, nil, nil)
	}
	if !v.Cloud.On {
		fmt.Println(tr("No account is linked. Make a token here:", "Bağlı hesap yok. Anahtarı burada oluşturun:"))
		fmt.Println("  " + v.Cloud.Link)
		fmt.Println(tr("It needs these rights:", "Gereken yetkiler:"))
		for _, r := range v.Cloud.Rights {
			fmt.Println("  " + r.Name + " · " + r.For.In(locale))
		}
		fmt.Println(tr("Then: ", "Sonra: ") + brand.Bin + " cloudflare link")
		return nil
	}
	fmt.Printf("%s   %s %s   %s %s\n", v.Cloud.Account, tr("records by themselves:", "kendiliğinden kayıt:"), onOff(v.Cloud.Auto), tr("through Cloudflare:", "Cloudflare üzerinden:"), onOff(v.Cloud.Orange))
	for _, r := range v.Cloud.Rights {
		if r.State == "no" && !r.Extra {
			fmt.Println("▲ " + tr("missing right: ", "eksik yetki: ") + r.Name)
		}
	}
	if v.Trouble != nil {
		fmt.Println("▲ " + v.Trouble.In(locale))
		return nil
	}
	fmt.Println()
	rows := [][]string{}
	for _, z := range v.Zones {
		state := "●"
		if !z.Live() {
			state = "◐ " + strings.Join(z.NameServers, ", ")
		}
		rows = append(rows, []string{core.ShowDomain(z.Name), z.Plan.Name, state})
	}
	return c.show(nil, []string{tr("domain", "alan adı"), tr("package", "paket"), tr("state", "durum")}, rows)
}

func cloudLink(c *cmd) error {
	token := c.get("token")
	if token == "" {
		if terminal() {
			fmt.Print(tr("Token: ", "Anahtar: "))
		}
		token, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return c.done(c.Post(c, "/cloudflare", map[string]string{"token": strings.TrimSpace(token)}))
}

func cloudAuto(c *cmd) error {
	in := map[string]bool{}
	for flag, key := range map[string]string{"records": "auto", "orange": "orange"} {
		if c.on(flag) {
			in[key] = c.get(flag) != "off"
		}
	}
	if len(in) == 0 {
		return say("Say what to change, for instance --orange off", "Neyin değişeceğini yazın, örneğin --orange off")
	}
	return c.done(c.Post(c, "/cloudflare/settings", in))
}

// zoneName finds the domain a name lies in, so that a site works as well.
func (c *cmd) cloudZone(name string) (z panel.CloudZone, err error) {
	name, err = core.Domain("domain", name)
	if err != nil {
		return z, err
	}
	var v struct {
		Zone panel.CloudZone `json:"zone"`
	}
	for at := name; strings.Contains(at, "."); _, at, _ = strings.Cut(at, ".") {
		if err = c.Get(c, "/cloudflare/"+at, &v); err == nil {
			return v.Zone, nil
		}
	}
	if core.AsError(err).Code == "not_found" {
		err = none("This domain is not in the linked account:", "Bu alan adı bağlı hesapta değil:", name)
	}
	return z, err
}

func cloudShow(c *cmd) error {
	z, err := c.cloudZone(c.args[0])
	if err != nil {
		return err
	}
	if c.on("json") {
		return c.show(z, nil, nil)
	}
	fmt.Printf("ssl %s   %s %s   %s %s\n", z.SSL, tr("attack mode", "saldırı modu"), onOff(z.Attack), tr("development mode", "geliştirme modu"), onOff(z.Dev))
	if z.SSL == "flexible" || z.SSL == "off" {
		fmt.Println("▲ " + tr("The way from Cloudflare to this server is not encrypted. Use --ssl strict.", "Cloudflare'den bu sunucuya giden yol şifresiz. --ssl strict kullanın."))
	}
	if z.Error != nil {
		fmt.Println("▲ " + z.Error.In(locale))
	}
	fmt.Println()
	rows := [][]string{}
	for _, r := range z.Records {
		way := ""
		if r.Address() {
			way = map[bool]string{true: "Cloudflare", false: tr("straight", "doğrudan")}[r.Proxied]
		}
		v := r.Content
		if r.Priority != nil {
			v = strconv.Itoa(*r.Priority) + " " + v
		}
		rows = append(rows, []string{core.ShowDomain(r.Name), r.Type, v, way})
	}
	for _, p := range z.Pools {
		for _, o := range p.Origins {
			rows = append(rows, []string{p.Name + "/" + o.Name, "POOL", fmt.Sprintf("%s %.0f%%", o.Address, o.Weight*100), onOff(o.Enabled)})
		}
	}
	return c.show(nil, []string{tr("name", "ad"), tr("kind", "tür"), tr("value", "değer"), tr("visitors", "ziyaretçiler")}, rows)
}

func cloudSet(c *cmd) error {
	z, err := c.cloudZone(c.args[0])
	if err != nil {
		return err
	}
	var last api.Done
	n := 0
	for _, what := range []string{"ssl", "attack", "development"} {
		if c.on(what) {
			if last, err = c.Post(c, "/cloudflare/"+z.ID+"/set/"+what, map[string]string{"value": strings.ToLower(c.get(what))}); err != nil {
				return err
			}
			n++
		}
	}
	if n == 0 {
		return say("Say what to change, for instance --ssl strict", "Neyin değişeceğini yazın, örneğin --ssl strict")
	}
	return c.done(last, nil)
}

func cloudRecord(c *cmd) error {
	z, err := c.cloudZone(c.args[0])
	if err != nil {
		return err
	}
	r := panel.CloudRecord{Name: c.args[1], Type: strings.ToUpper(c.args[2]), Value: strings.Join(c.args[3:], " "), Proxied: !c.on("straight"), Prio: 10, TTL: 1}
	if c.on("ttl") {
		r.TTL, _ = strconv.Atoi(c.get("ttl"))
	}
	if c.on("prio") {
		r.Prio, _ = strconv.Atoi(c.get("prio"))
	}
	return c.done(c.Post(c, "/cloudflare/"+z.ID+"/records", r))
}

// named are the records of one name in a domain.
func named(z panel.CloudZone, name string) (out []cloudflare.Record) {
	name = strings.ToLower(name)
	if name == "@" {
		name = z.Name
	} else if name != z.Name && !strings.HasSuffix(name, "."+z.Name) {
		name += "." + z.Name
	}
	for _, r := range z.Records {
		if r.Name == name {
			out = append(out, r)
		}
	}
	return out
}

func cloudOrange(c *cmd) error {
	z, err := c.cloudZone(c.args[0])
	if err != nil {
		return err
	}
	on, n := len(c.args) < 3 || c.args[2] != "off", 0
	var last api.Done
	for _, r := range named(z, c.args[1]) {
		if r.Address() {
			if last, err = c.Post(c, "/cloudflare/"+z.ID+"/records/"+r.ID+"/orange", map[string]bool{"on": on}); err != nil {
				return err
			}
			n++
		}
	}
	if n == 0 {
		return none("There is no such record:", "Böyle bir kayıt yok:", c.args[1])
	}
	return c.done(last, nil)
}

func cloudRemove(c *cmd) error {
	z, err := c.cloudZone(c.args[0])
	if err != nil {
		return err
	}
	var last api.Done
	n := 0
	for _, r := range named(z, c.args[1]) {
		if len(c.args) > 2 && !strings.EqualFold(c.args[2], r.Type) {
			continue
		}
		if last, err = c.Post(c, "/cloudflare/"+z.ID+"/records/"+r.ID+"/remove", nil); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return none("There is no such record:", "Böyle bir kayıt yok:", c.args[1])
	}
	return c.done(last, nil)
}

func cloudPurge(c *cmd) error {
	z, err := c.cloudZone(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/cloudflare/"+z.ID+"/purge", map[string][]string{"files": c.args[1:]}))
}

func cloudSite(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	b := "/sites/" + id(s.ID) + "/cloudflare"
	in := map[string]any{}
	for _, flag := range []string{"static", "pages", "only", "tunnel"} {
		if c.on(flag) {
			in[flag] = c.get(flag) != "off"
		}
	}
	if c.on("browser") {
		n, err := strconv.ParseFloat(c.get("browser"), 64)
		if err != nil {
			return say("--browser takes days: 0, 1, 7, 30 or 365", "--browser gün ister: 0, 1, 7, 30 ya da 365")
		}
		in["browser"] = int(n * 86400)
	}
	if len(in) > 0 {
		if err := c.done(c.Post(c, b, in)); err != nil {
			return err
		}
	}
	if c.on("lead") {
		return c.done(c.Post(c, b+"/point", nil))
	}
	if len(in) > 0 {
		return nil
	}
	var v struct {
		Site  panel.Site      `json:"site"`
		Extra panel.CloudSite `json:"extra"`
	}
	if err := c.Get(c, b, &v); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v.Extra, nil, nil)
	}
	fmt.Printf("%s %s   %s %s   %s %s   %s %s\n", tr("files", "dosyalar"), onOff(v.Site.Cloud.Static), tr("pages", "sayfalar"), onOff(v.Site.Cloud.Pages), tr("only through Cloudflare", "yalnızca Cloudflare"), onOff(v.Site.OnlyCloud), tr("tunnel", "tünel"), onOff(v.Site.Cloud.Tunnel))
	if v.Extra.Loop {
		fmt.Println("▲ " + tr("Visitors turn in circles: use cloudflare set DOMAIN --ssl strict", "Ziyaretçiler kendi etrafında dönüyor: cloudflare set ALANADI --ssl strict kullanın"))
	}
	if v.Extra.Error != nil {
		fmt.Println("▲ " + v.Extra.Error.In(locale))
	}
	if t := v.Extra.Tunnel; t != nil && !t.Up {
		fmt.Println("▲ " + tr("The tunnel does not reach Cloudflare. ", "Tünel Cloudflare'e ulaşamıyor. ") + t.Why)
	}
	rows := [][]string{}
	for _, n := range v.Extra.Names {
		word := map[string]string{"tunnel": tr("through the tunnel", "tünelden"), "orange": tr("through Cloudflare", "Cloudflare üzerinden"), "grey": tr("straight", "doğrudan"), "away": "▲ " + tr("elsewhere", "başka yere"), "none": "▲ " + tr("no record", "kayıt yok"), "other": tr("not in this account", "bu hesapta değil")}[n.State]
		rows = append(rows, []string{core.ShowDomain(n.Name), word, n.Leads})
	}
	return c.show(nil, nil, rows)
}
