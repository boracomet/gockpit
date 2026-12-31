package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

var watchCommands = []command{
	{"watch [DOMAIN] [--every 1|5|15|0] [--path /shop] [--word TEXT] [--slow SECONDS]", core.T("are the sites up? with a name: its last weeks and how it is watched; 0 stops it", "siteler açık mı? adla: son haftaları ve nasıl izlendiği; 0 durdurur"), watch},
	{"watch now DOMAIN", core.T("look at a site at once", "bir siteye hemen bak"), watchNow},
	{"notices", core.T("where messages go: e-mail, Telegram, Slack, Discord, an own address", "iletilerin gittiği yerler: e-posta, Telegram, Slack, Discord, kendi adresiniz"), notices},
	{"notices add KIND [--token T --chat ID] [--url ADDRESS] [--name NAME] [--for site,disk,…] [--others on]", core.T("KIND is telegram, slack, discord or address", "KIND: telegram, slack, discord ya da address"), noticeAdd},
	{"notices set NAME [--for site,disk,…] [--others on|off]", core.T("choose what is written there; mail is the e-mail", "oraya nelerin yazılacağını seç; mail, e-postadır"), noticeSet},
	{"notices try NAME", core.T("send a try", "deneme gönder"), noticeDo("try")},
	{"notices secret NAME", core.T("a new secret for the signature", "imza için yeni gizli anahtar"), noticeDo("secret")},
	{"notices remove NAME", core.T("send nothing there any more", "oraya artık ileti gönderme"), noticeDo("remove")},
	{"doctor aside NAME [--back] [--server NAME]", core.T("put advice away that you do not want to follow; --back lists it again", "uymak istemediğiniz öneriyi kenara koy; --back yeniden listeler"), doctorAside},
	{"doctor [DOMAIN] [--repair] [--only NAME,…] [--server NAME]", core.T("what is wrong and how to repair it; --repair does what is safe", "neyin bozuk olduğu ve nasıl onarılacağı; --repair güvenli olanları yapar"), doctor},
}

func upWord(s string) string {
	return map[string]string{panel.Up: "● " + tr("online", "yayında"), panel.Slow: "◆ " + tr("slow", "yavaş"), panel.Wrong: "▲ " + tr("wrong answer", "yanlış yanıt"), panel.Down: "▲ " + tr("down", "kapalı")}[s]
}

func share(p float64) string {
	if p < 0 {
		return "-"
	}
	return strconv.FormatFloat(float64(int(p*100))/100, 'f', -1, 64) + " %"
}

type watchView struct {
	Extra struct {
		Watch   panel.Watch   `json:"watch"`
		History panel.History `json:"history"`
	} `json:"extra"`
}

func watch(c *cmd) error {
	if len(c.args) == 0 {
		var all []panel.Site
		if err := c.Get(c, "/sites", &all); err != nil {
			return err
		}
		rows := [][]string{}
		for _, s := range all {
			r := []string{s.Title(), "-", "", "", ""}
			if w := s.Watch; w != nil {
				r[1], r[2] = upWord(w.State), strconv.Itoa(w.MS)+" ms"
				r[3], r[4] = strconv.Itoa(w.Every)+" min", when(w.Seen)
				if w.Failing() {
					r[2] = panel.WhyText(w).In(locale)
				}
			}
			rows = append(rows, r)
		}
		return c.show(all, []string{tr("site", "site"), tr("state", "durum"), tr("answer", "yanıt"), tr("every", "sıklık"), tr("looked", "bakıldı")}, rows)
	}
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	at, set := "/sites/"+id(s.ID)+"/watch", map[string]any{}
	for _, k := range []string{"every", "slow"} {
		if c.on(k) {
			n, err := strconv.ParseFloat(c.get(k), 64)
			if err != nil {
				return say("Write a number.", "Bir sayı yazın.")
			}
			if k == "slow" {
				n *= 1000
			}
			set[k] = int(n)
		}
	}
	for _, k := range []string{"path", "word"} {
		if c.on(k) {
			set[k] = c.get(k)
		}
	}
	if len(set) > 0 {
		return c.done(c.Post(c, at, set))
	}
	var v watchView
	if err := c.Get(c, at, &v); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v.Extra, nil, nil)
	}
	w, h := v.Extra.Watch, v.Extra.History
	every := tr("nobody looks", "kimse bakmıyor")
	if w.Every > 0 {
		every = fmt.Sprintf(tr("every %d min, page %s", "%d dakikada bir, sayfa %s"), w.Every, w.Path)
	}
	state := upWord(w.State)
	if w.Failing() {
		state += " · " + panel.WhyText(&w).In(locale)
	}
	rows := [][]string{{tr("state", "durum"), state}, {tr("watched", "izleme"), every}, {tr("looked", "bakıldı"), when(w.Seen)}, {tr("answer took", "yanıt süresi"), strconv.Itoa(w.MS) + " ms"},
		{tr("certificate until", "sertifika bitişi"), when(w.Until)}, {tr("24 hours", "24 saat"), share(h.Day)}, {tr("7 days", "7 gün"), share(h.Week)}, {tr("30 days", "30 gün"), share(h.Month)}}
	for _, o := range h.Outages {
		end := tr("still going on", "hâlâ sürüyor")
		if o.Ended > 0 {
			end = (time.Duration(o.Ended-o.Began) * time.Second).Round(time.Minute).String()
		}
		rows = append(rows, []string{tr("away", "kapalı"), when(o.Began) + " · " + end})
	}
	return c.show(v, nil, rows)
}

func watchNow(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/watch/now", nil))
}

func (c *cmd) places() (out struct {
	Places []panel.Place `json:"places"`
	Topics []panel.Topic `json:"topics"`
}, err error) {
	err = c.Get(c, "/notices", &out)
	return out, err
}

func notices(c *cmd) error {
	v, err := c.places()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, l := range v.Places {
		state := "●"
		if l.Error != nil {
			state = "▲ " + l.Error.In(locale)
		}
		rows = append(rows, []string{id(l.ID), l.Kind, l.Name, strings.Join(l.Wants, ","), when(l.Sent), state})
	}
	if err := c.show(v, []string{"id", tr("kind", "tür"), tr("name", "ad"), tr("for", "konular"), tr("last", "son"), ""}, rows); err != nil || c.on("json") {
		return err
	}
	fmt.Println()
	for _, t := range v.Topics {
		fmt.Printf("  %-12s %s\n", t.Name, t.Title.In(locale))
	}
	return nil
}

// wanted reads --for and --others.
func (c *cmd) wanted(in map[string]any) {
	if c.on("for") {
		in["wants"] = strings.FieldsFunc(c.get("for"), func(r rune) bool { return r == ',' || r == ' ' })
	}
	if c.on("others") {
		in["others"] = c.get("others") != "off"
	}
}

func noticeAdd(c *cmd) error {
	in := map[string]any{"kind": c.args[0]}
	for _, k := range []string{"token", "chat", "url", "name"} {
		in[k] = c.get(k)
	}
	if !c.on("for") {
		v, err := c.places()
		if err != nil {
			return err
		}
		all := []string{}
		for _, t := range v.Topics {
			all = append(all, t.Name)
		}
		in["wants"] = all
	}
	c.wanted(in)
	return c.done(c.Post(c, "/notices", in))
}

// placeAt finds a place by its name, its number or, for the e-mail address, by "mail".
func (c *cmd) placeAt(name string) (string, error) {
	v, err := c.places()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(v.Places, func(l panel.Place) bool {
		return strings.EqualFold(l.Name, name) || l.Kind == "mail" && name == "mail" || l.ID > 0 && id(l.ID) == name
	})
	if i < 0 {
		return "", none("There is no place", "Böyle bir yer yok:", name)
	}
	if v.Places[i].Kind == "mail" {
		return "/notices/mail", nil
	}
	return "/notices/" + id(v.Places[i].ID), nil
}

func noticeSet(c *cmd) error {
	at, err := c.placeAt(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{}
	c.wanted(in)
	if c.on("name") {
		in["name"] = c.get("name")
	}
	return c.done(c.Post(c, at, in))
}

func noticeDo(what string) func(*cmd) error {
	return func(c *cmd) error {
		at, err := c.placeAt(strings.Join(c.args, " "))
		if err != nil {
			return err
		}
		return c.done(c.Post(c, at+"/"+what, nil))
	}
}

func doctorAside(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	name := core.Advice + strings.TrimPrefix(c.args[0], core.Advice)
	return c.done(c.Post(c, "/doctor/aside?server="+id(n), map[string]any{"id": name, "back": c.on("back")}))
}

func doctor(c *cmd) error {
	var v struct {
		Findings []core.Finding  `json:"findings"`
		Aside    []core.Finding  `json:"aside,omitempty"`
		Rescues  []engine.Rescue `json:"rescues"`
		Away     *core.Text      `json:"away"`
	}
	at := ""
	if len(c.args) > 0 {
		s, err := c.site(c.args[0])
		if err != nil {
			return err
		}
		at = "/sites/" + id(s.ID) + "/doctor"
	} else {
		n, err := c.server()
		if err != nil {
			return err
		}
		at = "/doctor?server=" + id(n)
	}
	if c.on("repair") || c.on("only") {
		ids := strings.FieldsFunc(c.get("only"), func(r rune) bool { return r == ',' || r == ' ' })
		if err := c.done(c.Post(c, at, map[string]any{"ids": ids})); err != nil {
			return err
		}
	}
	if len(c.args) > 0 {
		var x struct {
			Extra []core.Finding `json:"extra"`
		}
		if err := c.Get(c, at, &x); err != nil {
			return err
		}
		v.Findings = x.Extra
	} else if err := c.Get(c, at, &v); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v, nil, nil)
	}
	if v.Away != nil {
		return core.Conflict(*v.Away)
	}
	for _, f := range v.Findings {
		fmt.Printf("%s %s\n", map[string]string{core.Fine: "●", core.Warn: "◆", core.Sick: "▲"}[f.State], f.Title.In(locale))
		if f.State == core.Fine {
			continue
		}
		if s := f.Why.In(locale); s != "" {
			fmt.Println("    " + s)
		}
		for l := range strings.Lines(f.Detail) {
			fmt.Println("    | " + strings.TrimRight(l, "\n"))
		}
		if f.Fix != nil {
			how := "--repair"
			if f.Alone {
				how = "--only " + f.ID
			}
			fmt.Printf("    %s %s  (%s)\n", tr("Repair:", "Onarım:"), f.Fix.In(locale), how)
		}
		if name, ok := strings.CutPrefix(f.ID, core.Advice); ok {
			fmt.Printf("    %s  (doctor aside %s)\n", tr("Advice. If you want it this way, put it aside.", "Öneri. Böyle kalmasını istiyorsanız kenara koyun."), name)
		}
	}
	for i, f := range v.Aside {
		if i == 0 {
			fmt.Println("\n" + tr("Put aside:", "Kenara konanlar:"))
		}
		fmt.Printf("  %s  (%s)\n", f.Title.In(locale), strings.TrimPrefix(f.ID, core.Advice))
	}
	for i, r := range v.Rescues {
		if i == 0 {
			fmt.Println("\n" + tr("Started again by itself:", "Kendiliğinden yeniden başlayanlar:"))
		}
		if i < 5 {
			fmt.Printf("  %s  %s  %s\n", when(r.At), r.Title, map[string]string{"ended": tr("ended with an error", "hatayla kapandı"), "hung": tr("did not answer", "yanıt vermiyordu"), "stays": tr("restarting did not help", "yeniden başlatmak yetmedi")}[r.What])
		}
	}
	return nil
}
