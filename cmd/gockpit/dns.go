package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
	"github.com/boracomet/gockpit/internal/panel"
)

func dnsCommands() []command {
	return []command{
		{"dns", core.T("domains whose DNS is here", "DNS'i burada olan alan adları"), dnsList},
		{"dns add DOMAIN", core.T("keep the DNS of a domain here", "alan adının DNS'ini burada tut"), dnsAdd},
		{"dns show DOMAIN", core.T("its records, and what every name server says", "kayıtları ve ad sunucularının durumu"), dnsShow},
		{"dns kinds", core.T("all kinds of records, with an example", "bütün kayıt türleri, örnekleriyle"), dnsKinds},
		{"dns set DOMAIN NAME TYPE VALUE [--ttl 3600] [--prio 10]", core.T("add a record", "kayıt ekle"), dnsSet},
		{"dns remove DOMAIN NAME [TYPE] [VALUE] --yes", core.T("delete the records of a name", "bir adın kayıtlarını sil"), dnsRemove},
		{"dns drop DOMAIN --yes", core.T("stop answering for a domain", "bir alan adı için yanıt vermeyi bırak"), dnsDrop},
		{"dns sign DOMAIN on|off", core.T("DNSSEC; shows what your registrar needs", "DNSSEC; alan adını aldığınız yere gerekenleri gösterir"), dnsSign},
		{"dns times DOMAIN [--mail ADDRESS] [--refresh 7200] [--retry 3600] [--expire 1209600] [--minimum 3600]", core.T("the head of the zone (SOA), rarely needed", "bölgenin başı (SOA), nadiren gerekir"), dnsTimes},
		{"dns export DOMAIN", core.T("write its records as a zone file (BIND)", "kayıtlarını bölge dosyası (BIND) olarak yaz"), dnsExport},
		{"dns import DOMAIN [FILE] [--ask [SERVER]] [--usual] [--keep] [--clear] [--yes]", core.T("take records over from a zone file, or from the name servers that answer now (--ask); shows what would change until you add --yes; --keep leaves the domain itself and www as they are, --clear deletes everything else, --usual brings back what new domains get", "kayıtları bir bölge dosyasından ya da şu an yanıt veren ad sunucularından (--ask) aktar; --yes eklenene kadar yalnızca neyin değişeceğini gösterir; --keep alan adının kendisini ve www'yi olduğu gibi bırakır, --clear diğer her şeyi siler, --usual yeni alan adlarının aldıklarını geri getirir"), dnsImport},
		{"dns template", core.T("what new domains begin with", "yeni alan adları neyle başlar"), dnsTemplate},
		{"dns template add NAME TYPE VALUE [--ttl 3600] [--prio 10]", core.T("a line more; words such as {{ip}} are filled in", "bir satır ekle; {{ip}} gibi sözcüklerin yerine değer yazılır"), dnsTemplateAdd},
		{"dns template remove NUMBER", core.T("a line less", "bir satır sil"), func(c *cmd) error {
			return c.done(c.Post(c, "/dns/template/lines/"+c.args[0]+"/remove", nil))
		}},
		{"dns template reset --yes", core.T("back to the usual one", "alışılmış şablona dön"), func(c *cmd) error { return c.done(c.Post(c, "/dns/template/reset", nil)) }},
		{"dns second", core.T("the second name servers, and whether they are up to date", "ikinci ad sunucuları ve güncel olup olmadıkları"), dnsSecond},
		{"dns second add [SERVER | --address IP [--name NAME] [--no-key]]", core.T("let another server of this panel, or one that belongs to somebody else, answer for all domains too", "bu panelin başka bir sunucusu ya da başkasına ait bir sunucu da bütün alan adları için yanıt versin"), dnsSecondAdd},
		{"dns second use NUMBER", core.T("let the second name of all domains lead there", "bütün alan adlarının ikinci adını oraya yönlendir"), dnsSecondDo("use")},
		{"dns second key NUMBER --yes", core.T("a new key for a server that belongs to somebody else", "başkasına ait bir sunucu için yeni anahtar"), dnsSecondDo("key")},
		{"dns second remove NUMBER --yes", core.T("it stops answering", "artık yanıt vermez"), dnsSecondDo("remove")},
	}
}

func dnsList(c *cmd) error {
	all, err := c.zones()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, z := range all {
		sec := "-"
		if z.DNSSEC {
			sec = "DNSSEC"
		}
		rows = append(rows, []string{core.ShowDomain(z.Name), strconv.Itoa(len(z.Records)), sec, z.Owner})
	}
	return c.show(all, []string{tr("domain", "alan adı"), tr("records", "kayıt"), "dnssec", tr("owner", "sahip")}, rows)
}

func dnsAdd(c *cmd) error {
	return c.done(c.Post(c, "/dns", map[string]string{"domain": c.args[0]}))
}

func (c *cmd) zonePage(name string) (v struct {
	Zone    panel.Zone     `json:"zone"`
	DS      []string       `json:"ds"`
	Answers []panel.Answer `json:"answers"`
}, err error) {
	z, err := c.zone(name)
	if err != nil {
		return v, err
	}
	return v, c.Get(c, "/dns/"+id(z.ID), &v)
}

func dnsShow(c *cmd) error {
	v, err := c.zonePage(c.args[0])
	if err != nil {
		return err
	}
	if err := records(c, v.Zone.Records); err != nil || c.on("json") {
		return err
	}
	for _, d := range v.DS {
		fmt.Println("\nDS  " + d)
	}
	if len(v.Answers) > 0 {
		fmt.Println()
		rows := [][]string{}
		for _, a := range v.Answers {
			rows = append(rows, []string{map[bool]string{true: "●", false: "▲"}[a.Same], a.Name, a.Addr, fmt.Sprint(a.Serial), a.Why.In(locale)})
		}
		return c.show(nil, nil, rows)
	}
	return nil
}

func dnsKinds(c *cmd) error {
	rows := [][]string{}
	for _, k := range dns.Kinds {
		rows = append(rows, []string{k.Name, k.Title.In(locale), brief(k.Example, 44)})
	}
	return c.show(dns.Kinds, []string{tr("kind", "tür"), tr("what for", "ne için"), tr("example", "örnek")}, rows)
}

func brief(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// record reads NAME TYPE VALUE and the options beside them.
func (c *cmd) record(args []string) (r core.Record, err error) {
	r = core.Record{Name: args[0], Type: strings.ToUpper(args[1]), Value: strings.Join(args[2:], " ")}
	for name, at := range map[string]*int{"ttl": &r.TTL, "prio": &r.Prio} {
		if v := c.get(name); v != "" {
			if *at, err = strconv.Atoi(v); err != nil {
				return r, errors.New(core.Tf("--%s takes a number", "--%s bir sayı ister", name).In(locale))
			}
		}
	}
	return r, nil
}

func dnsSet(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	r, err := c.record(c.args[1:])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/dns/"+id(z.ID)+"/records", r))
}

func dnsRemove(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	name := strings.ToLower(strings.TrimSuffix(c.args[1], "."))
	if name = strings.TrimSuffix(name, "."+z.Name); name == z.Name {
		name = "@"
	}
	var last api.Done
	n := 0
	for _, r := range z.Records {
		if r.Name != name || len(c.args) > 2 && !strings.EqualFold(c.args[2], r.Type) || len(c.args) > 3 && strings.Join(c.args[3:], " ") != r.Value {
			continue
		}
		if last, err = c.Post(c, "/dns/"+id(z.ID)+"/records/"+id(r.ID)+"/remove", nil); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return none("There is no such record:", "Böyle bir kayıt yok:", strings.Join(c.args[1:], " "))
	}
	return c.done(last, nil)
}

func dnsDrop(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/dns/"+id(z.ID)+"/remove", map[string]string{"confirm": z.Name}))
}

func dnsSign(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	if len(c.args) < 2 || c.args[1] != "on" && c.args[1] != "off" {
		return say("Say on or off.", "on ya da off yazın.")
	}
	if err := c.done(c.Post(c, "/dns/"+id(z.ID)+"/dnssec", map[string]bool{"on": c.args[1] == "on"})); err != nil || c.args[1] == "off" || c.on("json") {
		return err
	}
	fmt.Println(tr("The keys take a moment. Then this shows what your registrar needs:", "Anahtarların oluşması biraz sürer. Sonra alan adını aldığınız yere gerekenleri şu gösterir:"), brand.Bin, "dns show", c.args[0])
	return nil
}

func dnsTimes(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	s := core.SOA{}
	if z.SOA != nil {
		s = *z.SOA
	}
	changed := c.on("mail")
	if changed {
		s.Mail = c.get("mail")
	}
	for name, at := range map[string]*int{"refresh": &s.Refresh, "retry": &s.Retry, "expire": &s.Expire, "minimum": &s.Minimum} {
		if v := c.get(name); v != "" {
			changed = true
			if *at, err = strconv.Atoi(v); err != nil {
				return errors.New(core.Tf("--%s takes seconds", "--%s saniye ister", name).In(locale))
			}
		}
	}
	if changed {
		return c.done(c.Post(c, "/dns/"+id(z.ID)+"/times", s))
	}
	or := func(n, usual int) string {
		if n == 0 {
			n = usual
		}
		return strconv.Itoa(n)
	}
	if s.Mail == "" {
		s.Mail = "hostmaster@" + z.Name
	}
	return c.show(s, nil, [][]string{{"mail", s.Mail}, {"refresh", or(s.Refresh, 7200)}, {"retry", or(s.Retry, 3600)}, {"expire", or(s.Expire, 1209600)}, {"minimum", or(s.Minimum, 3600)}})
}

func dnsExport(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if err := c.Get(c, "/dns/"+id(z.ID)+"/file", &v); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v, nil, nil)
	}
	fmt.Print(v.Text)
	return nil
}

func dnsImport(c *cmd) error {
	z, err := c.zone(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{"ask": c.on("ask"), "server": c.get("ask"), "usual": c.on("usual"), "keep": c.on("keep"), "clear": c.on("clear")}
	if !c.on("ask") && !c.on("usual") {
		if len(c.args) < 2 {
			return say("Name a file, or use --ask.", "Bir dosya adı verin ya da --ask kullanın.")
		}
		if in["text"], err = readFile(c.args[1]); err != nil {
			return err
		}
	}
	at := "/dns/" + id(z.ID) + "/import"
	d, err := c.Post(c, at, in)
	if err != nil {
		return err
	}
	var p panel.ZonePlan
	if err := json.Unmarshal(d.Data, &p); err != nil {
		return err
	}
	take := func() error { // exactly what was found now, even when the other server says something else a second later
		return c.done(c.Post(c, at, map[string]any{"text": p.Text, "keep": in["keep"], "clear": in["clear"], "take": true}))
	}
	if c.on("yes") {
		return take()
	}
	if c.on("json") {
		return c.show(p, nil, nil)
	}
	rows := [][]string{}
	row := func(mark string, r core.Record) {
		v := r.Value
		if r.Prio > 0 {
			v = strconv.Itoa(r.Prio) + " " + v
		}
		rows = append(rows, []string{mark, r.Name, r.Type, brief(v, 70)})
	}
	for _, r := range p.New {
		row("+", r)
	}
	for _, r := range p.Gone {
		row("-", r)
	}
	for _, l := range p.Left {
		rows = append(rows, []string{"·", tr("left out", "alınmaz"), strconv.Itoa(l.Line), brief(l.Text, 40) + "  " + l.Why.In(locale)})
	}
	if len(rows) > 0 {
		if err := c.show(p, nil, rows); err != nil {
			return err
		}
	}
	if !p.Whole {
		fmt.Println(tr("The name server does not hand out its whole list. The usual names were asked for one by one, so a rare one may be missing.", "Ad sunucusu listenin tamamını vermiyor. Alışılmış adlar tek tek soruldu, nadir bir ad eksik olabilir."))
	}
	if len(p.New)+len(p.Gone) == 0 {
		fmt.Println(tr("There is nothing to take over: everything is here already.", "Aktarılacak bir şey yok: hepsi zaten burada."))
		return nil
	}
	if terminal() {
		switch strings.ToLower(line(tr("+ comes, - goes. Take this over? (y/n)", "+ eklenir, - silinir. Aktarılsın mı? (e/h)"))) {
		case "y", "yes", "e", "evet", "j", "ja", "s", "si", "sí":
			return take()
		}
		fmt.Println(tr("Nothing has changed.", "Hiçbir şey değişmedi."))
		return nil
	}
	fmt.Println(tr("Nothing has changed yet. Say it again with --yes to take it over.", "Henüz hiçbir şey değişmedi. Aktarmak için --yes ile yeniden çalıştırın."))
	return nil
}

func dnsTemplate(c *cmd) error {
	var v panel.Template
	if err := c.Get(c, "/dns/template", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, r := range v.Records {
		x := r.Value
		if r.Prio > 0 {
			x = strconv.Itoa(r.Prio) + " " + x
		}
		rows = append(rows, []string{id(r.ID), r.Name, r.Type, x})
	}
	if err := c.show(v, []string{tr("number", "numara"), tr("name", "ad"), tr("kind", "tür"), tr("value", "değer")}, rows); err != nil || c.on("json") {
		return err
	}
	fmt.Println()
	for _, w := range panel.TemplateWords {
		fmt.Printf("%-13s %s\n", w.Word, w.Text.In(locale))
	}
	return nil
}

func dnsTemplateAdd(c *cmd) error {
	r, err := c.record(c.args)
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/dns/template", r))
}

func dnsSecond(c *cmd) error {
	var v struct {
		Seconds []panel.SecondState `json:"seconds"`
	}
	if err := c.Get(c, "/dns/second", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, s := range v.Seconds {
		rows = append(rows, []string{id(s.ID), map[bool]string{true: "●", false: "▲"}[s.Good], s.Name, strings.Join(s.Addrs, " "), fmt.Sprintf(tr("%d of %d up to date", "%[2]d alan adından %[1]d tanesi güncel"), s.Fine, s.Zones)})
		for _, a := range s.Behind {
			rows = append(rows, []string{"", "", core.ShowDomain(a.Name), a.Why.In(locale), ""})
		}
	}
	if err := c.show(v.Seconds, nil, rows); err != nil || c.on("json") {
		return err
	}
	for _, s := range v.Seconds {
		if s.Conf != "" {
			fmt.Printf("\n%s %s:\n%s", tr("For the BIND of", "Şunun BIND'i için:"), s.Name, s.Conf)
		}
	}
	return nil
}

func dnsSecondAdd(c *cmd) error {
	in := panel.NewSecond{Address: c.get("address"), Name: c.get("name"), NoKey: c.on("no-key")}
	if len(c.args) > 0 {
		var v struct {
			Servers []panel.Server `json:"servers"`
		}
		if err := c.Get(c, "/dns/second", &v); err != nil {
			return err
		}
		i := slices.IndexFunc(v.Servers, func(s panel.Server) bool { return s.Name == c.args[0] || id(s.ID) == c.args[0] })
		if i < 0 {
			return none("This server cannot become one:", "Bu sunucu olamaz:", c.args[0])
		}
		in.Server = v.Servers[i].ID
	} else if in.Address == "" {
		return say("Name a server of this panel, or --address.", "Bu panelin bir sunucusunu ya da --address yazın.")
	}
	return c.done(c.Post(c, "/dns/second", in))
}

func dnsSecondDo(what string) func(*cmd) error {
	return func(c *cmd) error { return c.done(c.Post(c, "/dns/second/"+c.args[0]+"/"+what, nil)) }
}
