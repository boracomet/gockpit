package core

import (
	_ "embed"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Gate says who may see a site. Rules are read from top to bottom and the first one that fits decides; who fits none is
// judged by the countries.
type Gate struct {
	Mode  string     `json:"mode,omitempty"`  // only: nobody but visitors from these countries, not: everybody but them
	Lands []string   `json:"lands,omitempty"` // TR, DE
	Rules []GateRule `json:"rules,omitempty"`
}

type GateRule struct {
	Do     string   `json:"do"`               // allow or block
	From   []string `json:"from,omitempty"`   // addresses, networks and countries; none means everybody
	Path   string   `json:"path,omitempty"`   // /wp-admin with everything below it; * stands for anything
	Method string   `json:"method,omitempty"` // GET, POST …
	Agents []string `json:"agents,omitempty"` // a part of the name of the browser or robot
	Note   string   `json:"note,omitempty"`
	Off    bool     `json:"off,omitempty"`
}

const (
	GateOnly = "only"
	GateNot  = "not"

	// AtHome stands for the server itself and for private networks. No lock on countries keeps them out.
	AtHome = "-"
)

// Land is a country.
type Land struct {
	Code string `json:"code"`
	Name Text   `json:"name"`
}

//go:embed lands.txt
var landList string

// Lands are all countries, by their code.
func Lands() []Land {
	out := make([]Land, 0, 260)
	for l := range strings.Lines(landList) {
		if f := strings.Split(strings.TrimSpace(l), "|"); len(f) == 3 {
			out = append(out, Land{f[0], T(f[1], f[2])})
		}
	}
	return out
}

func hasLand(code string) bool {
	return len(code) == 2 && strings.Contains("\n"+landList, "\n"+code+"|")
}

// LandName is the name of a country, or its code when nobody knows it.
func LandName(code string) Text {
	if hasLand(code) {
		_, rest, _ := strings.Cut("\n"+landList, "\n"+code+"|")
		line, _, _ := strings.Cut(rest, "\n")
		en, tr, _ := strings.Cut(line, "|")
		return T(en, tr)
	}
	return T(code, code)
}

func land(field, s string) (string, error) {
	c := strings.ToUpper(strings.TrimSpace(s))
	if !hasLand(c) {
		return "", Bad(field, Tf("“%s” is not a country. Use its two letters, such as TR or DE.", "“%s” bir ülke değil. TR ya da DE gibi iki harfli kodunu yazın.", clip(s, 40)))
	}
	return c, nil
}

func clip(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

// GateMethods are the kinds of requests a rule can ask for.
var GateMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

var (
	reGatePath  = regexp.MustCompile(`^[/*][A-Za-z0-9._~/*+,=@-]*$`)
	reGateAgent = regexp.MustCompile(`^[A-Za-z0-9 ._/+;:()-]{2,80}$`)
)

func (g *Gate) clean() error {
	var err error
	for i, c := range g.Lands {
		if g.Lands[i], err = land("lands", c); err != nil {
			return err
		}
	}
	slices.Sort(g.Lands)
	g.Lands = slices.Compact(g.Lands)
	switch g.Mode {
	case GateOnly, GateNot:
		if len(g.Lands) == 0 {
			return Bad("lands", T("Choose at least one country.", "En az bir ülke seçin."))
		}
	case "":
	default: // a wrong word must not open the site
		return Bad("mode", T("Choose who gets in: everybody, only some countries, or everybody but some.", "Kimlerin gireceğini seçin: herkes, yalnızca bazı ülkeler ya da bazıları dışında herkes."))
	}
	if len(g.Rules) > 100 {
		return Bad("rules", T("A site can have at most 100 rules.", "Bir sitede en fazla 100 kural olabilir."))
	}
	for i := range g.Rules {
		if err := g.Rules[i].clean(); err != nil {
			return err
		}
	}
	return nil
}

func (r *GateRule) clean() (err error) {
	if r.Do != "allow" && r.Do != "block" {
		return Bad("do", T("Choose whether the rule lets visitors in or stops them.", "Kuralın ziyaretçiyi içeri mi alacağını yoksa durduracağını mı seçin."))
	}
	if len(r.From) > 500 {
		return Bad("from", T("One rule can have at most 500 addresses.", "Bir kuralda en fazla 500 adres olabilir."))
	}
	var from []string
	for _, f := range r.From {
		if f = strings.TrimSpace(f); len(f) == 2 && !strings.Contains(f, ":") {
			f, err = land("from", f)
		} else {
			f, err = Net("from", f)
		}
		if err != nil {
			return err
		}
		if !slices.Contains(from, f) {
			from = append(from, f)
		}
	}
	r.From = from
	if r.Path = strings.TrimSpace(r.Path); r.Path != "" {
		if r.Path[0] != '/' && r.Path[0] != '*' {
			r.Path = "/" + r.Path
		}
		if len(r.Path) > 200 || !reGatePath.MatchString(r.Path) || strings.Contains(r.Path, "//") {
			return Bad("path", T("Write a page or folder such as /wp-admin. * stands for anything, for instance *.sql.", "/wp-admin gibi bir sayfa ya da klasör yazın. * her şeyin yerini tutar, örneğin *.sql."))
		}
		if r.Path = strings.TrimSuffix(r.Path, "/"); r.Path == "*" {
			r.Path = ""
		}
	}
	if r.Method = strings.ToUpper(strings.TrimSpace(r.Method)); r.Method != "" && !slices.Contains(GateMethods, r.Method) {
		return Bad("method", T("Choose one of the listed kinds of requests.", "Listedeki istek türlerinden birini seçin."))
	}
	if len(r.Agents) > 100 {
		return Bad("agents", T("These are too many names.", "Bu kadar çok ad olamaz."))
	}
	var agents []string
	for _, a := range r.Agents {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if !reGateAgent.MatchString(a) {
			return Bad("agents", T("Write a part of the name, such as GPTBot, with plain letters and digits.", "GPTBot gibi adın bir parçasını, düz harf ve rakamlarla yazın."))
		}
		if !slices.Contains(agents, a) {
			agents = append(agents, a)
		}
	}
	r.Agents = agents
	r.Note, err = Line("note", r.Note, 200)
	return err
}

// On tells whether anybody is kept out.
func (g *Gate) On() bool { return g.Mode != "" || len(g.Active()) > 0 }

// Active are the rules that are switched on.
func (g *Gate) Active() []GateRule {
	return slices.DeleteFunc(slices.Clone(g.Rules), func(r GateRule) bool { return r.Off })
}

// Used are the countries that somebody has to be able to recognise.
func (g *Gate) Used() (out []string) {
	if g.Mode != "" {
		out = append(out, g.Lands...)
	}
	for _, r := range g.Active() {
		lands, _ := r.Split()
		out = append(out, lands...)
	}
	return out
}

// Split separates countries from addresses.
func (r *GateRule) Split() (lands, nets []string) {
	for _, f := range r.From {
		if len(f) == 2 && !strings.Contains(f, ":") {
			lands = append(lands, f)
		} else {
			nets = append(nets, f)
		}
	}
	return lands, nets
}

// PathPattern is the path of a rule as a regular expression for the whole address, "" for every address.
func (r *GateRule) PathPattern() string {
	if r.Path == "" {
		return ""
	}
	p := strings.ReplaceAll(regexp.QuoteMeta(r.Path), `\*`, ".*")
	if !strings.HasSuffix(r.Path, "*") {
		p += "(?:/.*)?"
	}
	return p
}

// AgentPattern fits every name the rule asks for, "" for every one.
func (r *GateRule) AgentPattern() string {
	var all []string
	for _, a := range r.Agents {
		all = append(all, regexp.QuoteMeta(a))
	}
	return strings.Join(all, "|")
}

// Visitor is somebody who knocks.
type Visitor struct {
	Address netip.Addr
	Land    string // "" when nobody knows it
	Path    string
	Method  string
	Agent   string
}

// Judge tells whether somebody gets in, and the place of the rule that said so in the list: -1 stands for the countries
// and -2 for nothing at all.
func (g *Gate) Judge(v Visitor) (in bool, by int) {
	for i, r := range g.Rules {
		if !r.Off && r.fits(v) {
			return r.Do == "allow", i
		}
	}
	switch g.Mode {
	case GateOnly:
		return v.Land == AtHome || slices.Contains(g.Lands, v.Land), -1
	case GateNot:
		return !slices.Contains(g.Lands, v.Land), -1
	}
	return true, -2
}

// StopsSelf tells whether the rules keep out the server itself when it asks for a page, so that "forbidden" is the right
// answer to it and says nothing bad about the site.
func (g *Gate) StopsSelf(address, agent string) bool {
	path, _, _ := strings.Cut(address, "?")
	in, _ := g.Judge(Visitor{netip.AddrFrom4([4]byte{127, 0, 0, 1}), AtHome, path, "GET", agent})
	return !in
}

func (r *GateRule) fits(v Visitor) bool {
	lands, nets := r.Split()
	if len(r.From) > 0 && !slices.Contains(lands, v.Land) && !slices.ContainsFunc(nets, func(n string) bool {
		if a, err := netip.ParseAddr(n); err == nil {
			return a == v.Address.Unmap()
		}
		p, err := netip.ParsePrefix(n)
		return err == nil && p.Contains(v.Address.Unmap())
	}) {
		return false
	}
	if r.Method != "" && r.Method != v.Method && !(r.Method == "GET" && v.Method == "HEAD") {
		return false
	}
	match := func(before, p, after, s string) bool {
		re, err := regexp.Compile(before + p + after)
		return p == "" || err == nil && re.MatchString(s)
	}
	return match(`(?s)^(?:`, r.PathPattern(), `)$`, v.Path) && match(`(?i)(?:`, r.AgentPattern(), `)`, v.Agent)
}

// GateReady are rules many sites want.
var GateReady = []struct {
	Name  string
	Title Text
	Note  Text
	Rules []GateRule
}{
	{"wordpress-login", T("WordPress: sign in only from my address", "WordPress: girişi yalnızca benim adresime aç"), T("The sign-in page and the administration answer only to the address you have now. The shop and the pages stay open.", "Giriş sayfası ve yönetim yalnızca şu anki adresinize yanıt verir. Mağaza ve sayfalar açık kalır."), []GateRule{
		{Do: "allow", Path: "/wp-admin/admin-ajax.php", Note: "WordPress: admin-ajax"}, {Do: "allow", From: []string{"me"}, Path: "/wp-login.php", Note: "WordPress"}, {Do: "allow", From: []string{"me"}, Path: "/wp-admin", Note: "WordPress"}, {Do: "block", Path: "/wp-login.php", Note: "WordPress"}, {Do: "block", Path: "/wp-admin", Note: "WordPress"}}},
	{"xmlrpc", T("WordPress: close xmlrpc.php", "WordPress: xmlrpc.php dosyasını kapat"), T("Robots try passwords there. Only the phone app of WordPress and Jetpack need it.", "Robotlar parola denemek için kullanır. Yalnızca WordPress'in telefon uygulaması ve Jetpack için gerekir."), []GateRule{{Do: "block", Path: "/xmlrpc.php", Note: "WordPress: xmlrpc"}}},
	{"ai", T("Keep AI robots away", "Yapay zekâ robotlarını uzak tut"), T("Stops the robots that collect texts for AI and give their name. Search engines stay welcome.", "Yapay zekâ için metin toplayan ve adını söyleyen robotları durdurur. Arama motorları gelmeye devam eder."), []GateRule{{Do: "block", Agents: []string{"GPTBot", "ClaudeBot", "CCBot", "Bytespider", "PerplexityBot", "Amazonbot", "meta-externalagent", "Diffbot", "cohere-ai"}, Note: "AI"}}},
	{"scanners", T("Stop scanners", "Tarama araçlarını durdur"), T("Stops tools that look for holes and give their name.", "Açık arayan ve adını söyleyen araçları durdurur."), []GateRule{{Do: "block", Agents: []string{"sqlmap", "nikto", "masscan", "zgrab", "nuclei", "wpscan", "dirbuster", "gobuster", "acunetix", "nessus"}, Note: "Scanners"}}},
	{"files", T("Hide leftovers", "Unutulmuş dosyaları gizle"), T("Copies of databases, logs and archives that somebody left in the site cannot be fetched.", "Sitede unutulmuş veritabanı kopyaları, günlükler ve arşivler indirilemez."), []GateRule{{Do: "block", Path: "*.sql", Note: "*.sql"}, {Do: "block", Path: "*.sql.gz", Note: "*.sql.gz"}, {Do: "block", Path: "*.log", Note: "*.log"}, {Do: "block", Path: "*.bak", Note: "*.bak"}, {Do: "block", Path: "*.old", Note: "*.old"}}},
}
