package web

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/panel"
)

// view is what every page gets.
type view struct {
	U      *panel.User // whom the page is about
	In     *panel.User // whose account is open. Not the same when somebody of a team looks at their own page
	D      any
	Path   string
	Query  url.Values
	Locale string
	Page   string
	Skin   string
	Stamp  string
	Host   string
	Brand  panel.Brand // whose name, logo and colour the page has
	Bare   bool        // without a menu
	Menu   []group
	Used   []panel.Share
	Sites  []panel.Site
}

// Open tells whether a link leads somewhere for this person. Without a method it is about looking.
func (v *view) Open(path string, method ...string) bool {
	return v.In != nil && opens(v.In, append(method, http.MethodGet)[0], path)
}

// May tells the same about a part of the panel. "whole" is the account as such, "change" anything at all.
func (v *view) May(part string) bool {
	switch part {
	case "whole":
		return whole(v.In)
	case "change":
		return !v.U.ReadOnly
	}
	return v.In.May(part)
}

// fits leaves out what somebody has nothing to do with. A tile of another layout can lead to a part of a site one still
// has to choose.
func fits(u *panel.User, all []group) []group {
	for g := range all {
		all[g].Items = slices.DeleteFunc(all[g].Items, func(i item) bool {
			if _, part, ok := strings.Cut(i.Path, "?for="); ok {
				return !opens(u, http.MethodGet, "/sites/1/"+part)
			}
			page, part, ok := strings.Cut(i.Path, "#by-") // one page for two parts
			return ok && !u.May(part) || !opens(u, http.MethodGet, page)
		})
	}
	return slices.DeleteFunc(all, func(g group) bool { return len(g.Items) == 0 })
}

type group struct {
	Title core.Text
	Items []item
}

type item struct {
	Title core.Text
	Note  core.Text
	Icon  string
	Path  string
	Here  bool
}

// menu is the way through our own layout. The other two layouts arrange the same pages in their own order.
func menu(u *panel.User, at string) []group {
	out := []group{{Items: []item{
		{core.T("Home", "Ana sayfa"), core.Text{}, "home", "/", false},
		{core.T("Websites", "Web siteleri"), core.Text{}, "globe", "/sites", false},
		{appsTitle(), core.Text{}, "grid", "/apps", false},
		{core.T("Files", "Dosyalar"), core.Text{}, "folder", "/files", false},
		{core.T("Databases", "Veritabanları"), core.Text{}, "database", "/databases", false},
		{core.T("E-mail", "E-posta"), core.Text{}, "mail", "/mail", false},
		{core.T("Domains", "Alan adları"), core.Text{}, "signpost", "/dns", false},
		{core.Text{EN: "Cloudflare", TR: "Cloudflare"}, core.Text{}, "link", "/cloudflare", false},
		{core.T("Schedule", "Zamanlama"), core.Text{}, "clock", "/cron", false},
		{core.T("File access", "Dosya erişimi"), core.Text{}, "key", "/access", false},
		{core.T("Backups", "Yedekler"), core.Text{}, "archive", "/backups", false},
		{core.T("Notifications", "Bildirimler"), core.Text{}, "bell", "/notices", false},
		{core.T("Virus scan", "Virüs taraması"), core.Text{}, "shield", "/scan", false},
		{core.T("AI assistant", "Yapay zekâ"), core.Text{}, "spark", "/ai", false},
		{core.T("Team", "Ekip"), core.Text{}, "people", "/team", false},
		{core.T("Extensions", "Eklentiler"), core.Text{}, "link", "/extensions", false},
	}}}
	if u.Limits.Shell {
		all := out[0].Items
		out[0].Items = slices.Insert(all, len(all)-2, item{core.T("Terminal", "Terminal"), core.Text{}, "terminal", "/terminal", false})
	}
	if u.Role != panel.Customer {
		out = append(out, group{core.T("Customers", "Müşteriler"), []item{
			{core.T("Accounts", "Hesaplar"), core.Text{}, "people", "/customers", false},
			{core.T("Packages", "Paketler"), core.Text{}, "box", "/plans", false},
			{core.T("Orders", "Siparişler"), core.Text{}, "cart", "/orders", false},
			{core.T("Sign-in", "Giriş ayarları"), core.Text{}, "lock", "/signin", false},
		}})
	}
	if u.Role == panel.Admin {
		out = append(out, group{core.T("Server", "Sunucu"), []item{
			{core.T("Servers", "Sunucular"), core.Text{}, "server", "/servers", false},
			{core.T("Programs", "Programlar"), core.Text{}, "box", "/software", false},
			{core.T("Security", "Güvenlik"), core.Text{}, "shield", "/security", false},
			{core.T("Doctor", "Doktor"), core.Text{}, "heal", "/doctor", false},
			{core.T("Settings", "Ayarlar"), core.Text{}, "sliders", "/settings", false},
		}})
	}
	if at == "/vpn" {
		at = "/security" // it lies behind that page
	}
	for g := range out {
		for i := range out[g].Items {
			p := out[g].Items[i].Path
			out[g].Items[i].Here = at == p || p != "/" && strings.HasPrefix(at+"/", p+"/")
		}
	}
	return fits(u, out)
}

// pages keeps the pages that were shown lately. A page is a copy of all shared parts, so keeping every page in both
// languages would cost more memory than everything else in the panel together. Making one takes a few milliseconds.
type pages struct {
	mu    sync.Mutex
	base  map[string]*template.Template
	ready map[string]*template.Template
}

const pagesKept = 16

func (s *Server) parse() error {
	s.pages.base = map[string]*template.Template{}
	s.pages.ready = map[string]*template.Template{}
	_, err := s.pages.shared("en") // the other languages when somebody speaks them: each costs memory
	return err
}

// shared are the parts all pages have, in one language.
func (p *pages) shared(locale string) (*template.Template, error) {
	if t := p.base[locale]; t != nil {
		return t, nil
	}
	t, err := template.New("").Funcs(helpers(locale)).ParseFS(assets, "templates/_*.html")
	if err == nil {
		p.base[locale] = t
	}
	return t, err
}

func (p *pages) get(locale, name string) (*template.Template, error) {
	locale = cmp.Or(core.Locale(locale), "en")
	p.mu.Lock()
	defer p.mu.Unlock()
	key := locale + "/" + name
	if t := p.ready[key]; t != nil {
		return t, nil
	}
	base, err := p.shared(locale)
	if err != nil {
		return nil, err
	}
	t, err := base.Clone()
	if err != nil {
		return nil, err
	}
	if t, err = t.ParseFS(assets, "templates/"+name+".html"); err != nil {
		return nil, err
	}
	if len(p.ready) >= pagesKept {
		clear(p.ready)
	}
	p.ready[key] = t
	return t, nil
}

func helpers(locale string) template.FuncMap {
	return template.FuncMap{
		"t":         func(en, tr string) string { return core.T(en, tr).In(locale) },
		"languages": func() []core.Language { return core.Languages },
		"tx": func(v any) string {
			switch t := v.(type) {
			case core.Text:
				return t.In(locale)
			case *core.Text:
				if t != nil {
					return t.In(locale)
				}
			}
			return ""
		},
		"toolname": func(name string) string { return panel.ToolTitles[name] },
		"brand":    func() string { return brand.Name },
		"version":  func() string { return brand.Version },
		"icon":     icon,
		"mark":     appMark,
		"appicon":  func(group string) string { return appIcons[group] },
		"logo":     func() template.HTML { return template.HTML(logoSVG) },
		"domain":   core.ShowDomain,
		"many": func(n any, one, more string) string { // 1 mailbox, 2 mailboxes
			if k := toFloat(n); k != 1 {
				one = more
			}
			return fmt.Sprint(n) + " " + one
		},
		"bytes": func(n any) string { return size(toFloat(n)) },
		"mb":    func(n int) string { return size(float64(n) * (1 << 20)) },
		"ago":   func(at int64) string { return ago(time.Unix(at, 0), time.Now(), locale) },
		"when": func(at any) string {
			var t time.Time
			switch v := at.(type) {
			case int64:
				t = time.Unix(v, 0)
			case time.Time:
				t = v
			}
			switch locale {
			case "tr", "de":
				return t.Format("02.01.2006 15:04")
			case "es":
				return t.Format("02/01/2006 15:04")
			}
			return t.Format("2006-01-02 15:04")
		},
		"days": func(at any) int {
			switch v := at.(type) {
			case int64:
				return int(time.Until(time.Unix(v, 0)).Hours() / 24)
			case time.Time:
				return int(time.Until(v).Hours() / 24)
			}
			return 0
		},
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"list":     func(v ...string) []string { return v },
		"file":     fileURL,
		"image":    func(s string) template.URL { return template.URL(s) }, // only for pictures made here
		"brandbin": func() string { return brand.Bin },
		"devicekind": func(name string) string {
			for _, g := range deviceGuides("") {
				if g.Name == name {
					return g.Title
				}
			}
			return name
		},
		"lines": func(v []string) string { return strings.Join(v, "\n") },
		"envs": func(m map[string]string) string {
			keys := []string{}
			for k := range m {
				keys = append(keys, k+"="+m[k])
			}
			slices.Sort(keys)
			return strings.Join(keys, "\n")
		},
		"join":    strings.Join,
		"cut":     func(s, p string) string { return strings.TrimPrefix(s, p) },
		"newmate": func() mateRow { return mateRow{} },
		"has":     func(l []string, s string) bool { return slices.Contains(l, s) },
		"prefix":  strings.HasPrefix,
		"add":     func(a, b int) int { return a + b },
		"chart":   chart,
		"bars":    bars,
		"course": func(points []engine.Sample, of string, most any, days int) template.HTML {
			return course(points, of, most, days, locale)
		},
		"daily":    daily,
		"clock":    func(at int64) string { return clock(at, locale) },
		"month":    func(m string) string { return monthName(m, locale) },
		"share":    func(f panel.Share) string { return shareText(f, locale) },
		"kind":     func(k core.Kind) string { return kindName(k).In(locale) },
		"action":   func(a string) string { return actionName(a).In(locale) },
		"limit":    func(f panel.Field, l core.Limits) string { return f.Show(f.Of(l), locale) },
		"limitval": func(f panel.Field, l core.Limits) string { return limitValue(f, l) },
		"cron":     func(w string) string { return cronWords(w, locale) },
		"web":      webName,
		"role": func(r string) string {
			return map[string]core.Text{panel.Admin: core.T("Administrator", "Yönetici"), panel.Reseller: core.T("Reseller", "Bayi"), panel.Customer: core.T("Customer", "Müşteri")}[r].In(locale)
		},
		"runtime": func(s panel.Site) string { return runtimeName(s, locale) },
		"port": func(s panel.Site) int {
			if s.App.Port != 0 {
				return s.App.Port
			}
			return int(20000 + s.ID%40000)
		},
		"last": func(l []engine.Sample) engine.Sample {
			if len(l) == 0 {
				return engine.Sample{}
			}
			return l[len(l)-1]
		},
		"percent": func(a, b int64) int {
			if b <= 0 {
				return 0
			}
			return int(a * 100 / b)
		},
		"crumbs":   crumbs,
		"landname": func(code string) string { return landName(code, locale) },
		"says":     func(m core.Move) string { return m.Says().In(locale) },
		"filesay":  func(f string) string { return core.FilesSay(f).In(locale) },
		"howlong":  func(n int) string { return core.Span(n).In(locale) },
		"from":     func(r core.GateRule) string { return fromText(r, locale) },
		"part": func(p string) string { // where a tile of another layout wants to go
			if !slices.Contains([]string{"settings", "build", "domains", "ssl", "security", "gate", "rules", "speed", "cloudflare", "deploy", "backups", "watch", "logs", "stats", "terminal"}, p) {
				return ""
			}
			return p
		},
		"bin":      func() string { return brand.Bin },
		"digest":   core.Short,
		"nosite":   func() core.Site { return core.Site{} },
		"kindname": func(k string) string { return kindName(core.Kind(k)).In(locale) },
		"primary": func(l []panel.Site) *panel.Site { // the first one somebody made
			if len(l) == 0 {
				return nil
			}
			s := slices.MinFunc(l, func(a, b panel.Site) int { return int(a.ID - b.ID) })
			return &s
		},
		"cpanel":   cpanelGroups,
		"plesk":    pleskMenu,
		"under":    path.Join,
		"base":     path.Base,
		"editable": editable,
		"packed":   packed,
		"shows":    shows,
		"look":     files.Look,
		"rights":   rightsOf,
		"charset":  charsetName,
		"filewords": func(which string) (string, error) { // what a script of the file manager says
			list := map[string]map[string]core.Text{"files": fileWords, "edit": editWords}[which]
			out := make(map[string]string, len(list))
			for k, v := range list {
				out[k] = v.In(locale)
			}
			b, err := json.Marshal(out)
			return string(b), err
		},
		"cmwords": func() (string, error) {
			if locale == "en" {
				return "{}", nil
			}
			out := map[string]string{}
			for en, tr := range cmWords {
				out[en] = core.T(en, tr).In(locale)
			}
			b, err := json.Marshal(out)
			return string(b), err
		},
		"recordform": recordForm,
		"json": func(v any) (string, error) {
			b, err := json.Marshal(v)
			return string(b), err
		},
		"deref": func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		},
		"num": func(s *string) string {
			if s == nil {
				return ""
			}
			n, err := strconv.ParseFloat(*s, 64)
			if err != nil {
				return *s
			}
			return size(n)
		},
		"short": func(s *string) string {
			if r := []rune(*s); len(r) > 200 {
				return string(r[:200]) + "…"
			}
			return *s
		},
		"upto": func(s, sep string) string { a, _, _ := strings.Cut(s, sep); return a },
		"middle": func(s string) string {
			if len(s) > 60 {
				return s[:30] + "…" + s[len(s)-22:]
			}
			return s
		},
		"unit": func(u string) string {
			if u == "MB" {
				return "GB" // people think in gigabytes
			}
			return u
		},
		"extra": func(l core.Limits) string { return panel.ExtraText(l, locale) },
		"extraval": func(f panel.Field, l core.Limits) string {
			if f.Of(l) == 0 {
				return ""
			}
			return limitValue(f, l)
		},
		"switches": func() []panel.Switch { return panel.Switches },
		"parts":    func(keys []string) string { return panel.PartNames(keys, locale) },
		"planval": func(f panel.Field, p any) string {
			if x, ok := p.(panel.Plan); ok {
				return limitValue(f, x.Limits)
			}
			return limitText(f, f.Standard)
		},
		"span":      func(n any) string { return span(int64(toFloat(n)), locale) },
		"ports":     portText,
		"browser":   browser,
		"keep":      func(n int) string { return keepFor(n).In(locale) },
		"inzone":    shortName,
		"percentof": func(w float64) int { return int(math.Round(w * 100)) },
		"upshare":   func(p float64) string { return upShare(p, locale) },
		"secs":      func(ms any) string { return seconds(ms, locale) },
		"hours":     func(l []panel.Hour) template.HTML { return hours(l, time.Now(), locale) },
		"why":       func(w panel.Watch) string { return whyWatch(w, locale) },
		"whyout":    func(o panel.Outage) string { return whyOutage(o, locale) },
		"lasted":    func(o panel.Outage) string { return span(o.Ended-o.Began, locale) },
		"signer":    signatureHeader,
	}
}

func editable(name string, size int64) bool {
	if size > 1<<20 {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".ico", ".pdf", ".zip", ".gz", ".tgz", ".tar", ".rar", ".7z", ".mp3", ".mp4", ".webm", ".mov", ".woff", ".woff2", ".ttf", ".otf", ".eot", ".exe", ".so", ".phar", ".sqlite", ".db", ".jar", ".bin":
		return false
	}
	return true
}

// span is a length of time in its two largest parts.
func span(n int64, locale string) string {
	d, h, m := n/86400, n%86400/3600, n%3600/60
	switch {
	case d > 0:
		return core.Tf("%d d %d h", "%d gün %d saat", d, h).In(locale)
	case h > 0:
		return core.Tf("%d h %d min", "%d saat %d dk", h, m).In(locale)
	}
	return core.Tf("%d min", "%d dk", max(m, 1)).In(locale)
}

func portText(l []core.Port) string {
	out := []string{}
	for _, p := range l {
		s := strconv.Itoa(p.Number)
		if p.To != 0 {
			s += "-" + strconv.Itoa(p.To)
		}
		s += "/" + p.Proto
		if p.Note != "" {
			s += " " + p.Note
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

// browser says in two words what somebody signed in with.
func browser(agent string) string {
	name, on := "", ""
	for _, b := range [][2]string{{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}, {"curl/", "curl"}} {
		if strings.Contains(agent, b[0]) {
			name = b[1]
			break
		}
	}
	for _, o := range [][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Mac OS", "Mac"}, {"Windows", "Windows"}, {"Linux", "Linux"}} {
		if strings.Contains(agent, o[0]) {
			on = " · " + o[1]
			break
		}
	}
	if name == "" {
		return "?" + on
	}
	return name + on
}

func toFloat(n any) float64 {
	switch v := n.(type) {
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case float64:
		return v
	}
	return 0
}

func size(n float64) string {
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if n < 1024 {
			if u == "B" || n >= 100 {
				return fmt.Sprintf("%.0f %s", n, u)
			}
			return strings.TrimSuffix(fmt.Sprintf("%.1f", n), ".0") + " " + u
		}
		n /= 1024
	}
	return fmt.Sprintf("%.1f TB", n)
}

func ago(t, now time.Time, locale string) string {
	d := now.Sub(t)
	past := [3][2]core.Text{
		{core.T("1 minute ago", "1 dakika önce"), core.T("%d minutes ago", "%d dakika önce")},
		{core.T("1 hour ago", "1 saat önce"), core.T("%d hours ago", "%d saat önce")},
		{core.T("1 day ago", "1 gün önce"), core.T("%d days ago", "%d gün önce")}}
	if d < 0 {
		d = -d
		past = [3][2]core.Text{
			{core.T("in 1 minute", "1 dakika sonra"), core.T("in %d minutes", "%d dakika sonra")},
			{core.T("in 1 hour", "1 saat sonra"), core.T("in %d hours", "%d saat sonra")},
			{core.T("in 1 day", "1 gün sonra"), core.T("in %d days", "%d gün sonra")}}
	}
	var n, unit int
	switch {
	case d < time.Minute:
		return core.T("just now", "az önce").In(locale)
	case d < time.Hour:
		n = int(d.Minutes())
	case d < 24*time.Hour:
		n, unit = int(d.Hours()), 1
	default:
		n, unit = int(d.Hours()/24), 2
	}
	if n == 1 {
		return past[unit][0].In(locale)
	}
	return core.Tf(past[unit][1].EN, past[unit][1].TR, n).In(locale)
}

func kindName(k core.Kind) core.Text {
	return map[core.Kind]core.Text{core.KindPHP: core.T("PHP", "PHP"), core.KindNode: core.T("Node.js", "Node.js"), core.KindPython: core.T("Python", "Python"),
		core.KindStatic: core.T("Plain files", "Düz dosyalar"), core.KindProxy: core.T("Forward", "Yönlendirme"), core.KindOther: core.T("Other program", "Başka program"), core.KindContainer: core.T("Container", "Kapsayıcı")}[k]
}

func runtimeName(s panel.Site, locale string) string {
	switch s.Kind {
	case core.KindPHP:
		return "PHP " + s.PHP.Version
	case core.KindNode:
		return "Node.js " + s.App.Version
	case core.KindPython:
		return "Python " + s.App.Version
	case core.KindContainer:
		return s.Container.Title()
	}
	return kindName(s.Kind).In(locale)
}

func webName(w string) string {
	return map[string]string{"": "Nginx", "nginx": "Nginx", "apache": "Apache", "openlitespeed": "OpenLiteSpeed", "litespeed": "LiteSpeed"}[w]
}

func limitValue(f panel.Field, l core.Limits) string {
	return limitText(f, f.Of(l))
}

func limitText(f panel.Field, n int) string {
	if n < 0 {
		return ""
	}
	if f.Unit == "MB" {
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", float64(n)/1024), "0"), ".")
	}
	return fmt.Sprint(n)
}

// monthName turns 2026-12 into December 2026.
func monthName(m, locale string) string {
	t, err := time.Parse("2006-01", m)
	if err != nil {
		return m
	}
	return months[t.Month()-1].In(locale) + t.Format(" 2006")
}

var months = []core.Text{core.T("January", "Ocak"), core.T("February", "Şubat"), core.T("March", "Mart"), core.T("April", "Nisan"), core.T("May", "Mayıs"), core.T("June", "Haziran"),
	core.T("July", "Temmuz"), core.T("August", "Ağustos"), core.T("September", "Eylül"), core.T("October", "Ekim"), core.T("November", "Kasım"), core.T("December", "Aralık")}

// weekdays as they stand in "Every … at 04:00".
var weekdays = []core.Text{core.T("Sunday", "pazar"), core.T("Monday", "pazartesi"), core.T("Tuesday", "salı"), core.T("Wednesday", "çarşamba"), core.T("Thursday", "perşembe"), core.T("Friday", "cuma"), core.T("Saturday", "cumartesi")}

func shareText(f panel.Share, locale string) string {
	return f.Show(f.Used, locale) + " / " + f.Show(f.Most, locale)
}

// cronWords reads the common times aloud.
func cronWords(w string, locale string) string {
	say := func(en, tr string, args ...any) string { return core.Tf(en, tr, args...).In(locale) }
	f := strings.Fields(w)
	if len(f) != 5 {
		return w
	}
	rest := strings.Join(f[2:], " ")
	switch {
	case w == "* * * * *":
		return say("Every minute", "Her dakika")
	case strings.HasPrefix(f[0], "*/") && f[1] == "*" && rest == "* * *":
		return say("Every %s minutes", "Her %s dakikada bir", f[0][2:])
	case f[1] == "*" && rest == "* * *":
		return say("Every hour at minute %s", "Her saatin %s. dakikasında", f[0])
	case rest == "* * *" && !strings.ContainsAny(f[0]+f[1], "*/,-"):
		return say("Every day at %02s:%02s", "Her gün %02s:%02s", f[1], f[0])
	case f[2] == "*" && f[3] == "*" && !strings.ContainsAny(f[0]+f[1]+f[4], "*/,-"):
		day := int(f[4][0]-'0') % 7
		return say("Every %s at %02s:%02s", "Her %s %02s:%02s", weekdays[day], f[1], f[0])
	case f[3] == "*" && f[4] == "*" && !strings.ContainsAny(f[0]+f[1]+f[2], "*/,-"):
		return say("On day %s of every month at %02s:%02s", "Her ayın %s. günü %02s:%02s", f[2], f[1], f[0])
	}
	return w
}

func actionName(a string) core.Text {
	if t, ok := actions[a]; ok {
		return t
	}
	return core.Text{EN: a, TR: a}
}

var actions = map[string]core.Text{
	"login": core.T("Signed in", "Giriş yaptı"), "login.wrong": core.T("Wrong password", "Yanlış parola"), "login.as": core.T("Signed in as a customer", "Müşteri olarak giriş yaptı"), "logout": core.T("Signed out", "Çıkış yaptı"),
	"order.add": core.T("Took an order", "Sipariş aldı"), "order.adopt": core.T("Gave an account an order number", "Hesaba sipariş numarası verdi"), "order.remove": core.T("Ended an order", "Siparişi sonlandırdı"),
	"person.add": core.T("Added an account", "Hesap ekledi"), "person.edit": core.T("Changed an account", "Hesabı değiştirdi"), "person.extra": core.T("Changed what an account has on top of its package", "Hesabın paketi dışındaki haklarını değiştirdi"), "person.suspend": core.T("Paused an account", "Hesabı duraklattı"), "person.resume": core.T("Resumed an account", "Hesabı devam ettirdi"), "person.remove": core.T("Deleted an account", "Hesabı sildi"), "traffic.full": core.T("Paused the sites, traffic used up", "Trafik bitti, siteleri duraklattı"), "traffic.open": core.T("Opened the sites again", "Siteleri yeniden açtı"), "traffic.extend": core.T("Opened the sites until the end of the month", "Siteleri ay sonuna kadar açtı"), "person.invite": core.T("Sent an invitation", "Davet gönderdi"),
	"person.shell_on": core.T("Switched the terminal on", "Terminali açtı"), "person.shell_off": core.T("Switched the terminal off", "Terminali kapattı"), "terminal.open": core.T("Opened a terminal", "Terminal açtı"), "terminal.close": core.T("Closed a terminal", "Terminali kapattı"), "terminal.wrong": core.T("Wrong password or passkey for the terminal", "Terminal için yanlış parola ya da geçiş anahtarı"),
	"account.forgot": core.T("Asked for a new password", "Yeni parola istedi"), "account.reset": core.T("Chose a new password by e-mail", "E-postayla yeni parola belirledi"), "scan.run": core.T("Scanned files for viruses", "Dosyalarda virüs taradı"), "scan_lock": core.T("Locked up a suspicious file", "Şüpheli dosyayı kilitledi"), "scan_back": core.T("Brought a locked file back", "Kilitli dosyayı geri koydu"), "scan_fine": core.T("Called a file harmless", "Bir dosyaya zararsız dedi"), "scan_remove": core.T("Deleted a locked file", "Kilitli dosyayı sildi"), "scan.nights": core.T("Changed the scan of every night", "Gece taramasını değiştirdi"), "updates.install": core.T("Installed updates", "Güncellemeleri kurdu"), "updates.auto": core.T("Changed the nightly updates", "Gece güncellemelerini değiştirdi"), "updates.self": core.T("Installed a new version of the panel", "Panelin yeni sürümünü kurdu"), "updates.selfauto": core.T("Changed whether new versions install themselves", "Yeni sürümlerin kendiliğinden kurulmasını değiştirdi"),
	"team.add": core.T("Added somebody to the team", "Ekibe birini ekledi"), "team.edit": core.T("Changed what somebody of the team may do", "Ekipten birinin yetkilerini değiştirdi"), "team.pause": core.T("Paused somebody of the team", "Ekipten birini duraklattı"), "team.resume": core.T("Let somebody of the team in again", "Ekipten birine yeniden izin verdi"), "team.invite": core.T("Invited somebody of the team", "Ekipten birini davet etti"), "team.remove": core.T("Took somebody off the team", "Ekipten birini çıkardı"),
	"person.move": core.T("Moved an account to another server", "Hesabı başka sunucuya taşıdı"), "person.move.clear": core.T("Deleted the old copy of an account", "Hesabın eski kopyasını sildi"), "import.give": core.T("Gave a read backup to an account", "Okunan yedeği bir hesaba verdi"), "import.read": core.T("Read a backup of another panel", "Başka bir panelin yedeğini okudu"), "import.start": core.T("Took over a backup of another panel", "Başka bir panelin yedeğini aldı"), "import.dump": core.T("Added a database to an import", "İçe aktarmaya veritabanı ekledi"), "import.drop": core.T("Threw away an import", "İçe aktarmayı attı"),
	"watch.set": core.T("Changed how a site is watched", "Bir sitenin izlenmesini değiştirdi"), "extension.add": core.T("Added an extension", "Eklenti ekledi"), "extension.set": core.T("Changed an extension", "Bir eklentiyi değiştirdi"),
	"extension.secret": core.T("Made a new secret for an extension", "Bir eklenti için yeni gizli anahtar oluşturdu"), "extension.remove": core.T("Removed an extension", "Bir eklentiyi kaldırdı"), "place.add": core.T("Added a place for messages", "İletiler için yer ekledi"), "place.set": core.T("Changed a place for messages", "İletiler için bir yeri değiştirdi"), "place.remove": core.T("Removed a place for messages", "İletiler için bir yeri kaldırdı"), "place.secret": core.T("Made a new secret for messages", "İletiler için yeni gizli anahtar oluşturdu"),
	"doctor.fix": core.T("Repaired a server", "Bir sunucuyu onardı"), "doctor.aside": core.T("Put a piece of advice aside", "Bir öneriyi kenara koydu"), "doctor.mind": core.T("Took a piece of advice back", "Bir öneriyi geri aldı"), "server.levels": core.T("Changed when a server warns", "Sunucunun ne zaman uyaracağını değiştirdi"), "site.heal": core.T("Repaired a site", "Bir siteyi onardı"),
	"plan.add": core.T("Added a package", "Paket ekledi"), "plan.edit": core.T("Changed a package", "Paketi değiştirdi"), "plan.remove": core.T("Deleted a package", "Paketi sildi"),
	"app.add": core.T("Installed a program", "Program kurdu"), "app.update": core.T("Updated a program", "Programı güncelledi"), "app.auto": core.T("Chose which updates come by themselves", "Kendiliğinden güncellemeyi ayarladı"), "app.password": core.T("New password in a program", "Programda yeni parola"), "app.login": core.T("Signed in to a program", "Programa giriş yaptı"),
	"app.copy": core.T("Copied a program", "Programı kopyaladı"), "app.live": core.T("Put a test copy live", "Deneme kopyasını canlıya aldı"), "app.save": core.T("Backed up a program", "Programı yedekledi"), "app.back": core.T("Restored a program", "Programı yedekten geri yükledi"), "app.forget": core.T("Deleted a backup of a program", "Program yedeğini sildi"), "app.remove": core.T("Removed a program", "Programı kaldırdı"), "app.find": core.T("Found programs", "Kurulu programları buldu"),
	"app.part": core.T("Changed a plugin or theme", "Eklenti ya da temayı değiştirdi"), "app.fix": core.T("Put a weak place right", "Güvenlik açığını düzeltti"), "app.mode": core.T("Changed a mode of WordPress", "WordPress modunu değiştirdi"),
	"site.add": core.T("Added a site", "Site ekledi"), "site.edit": core.T("Changed a site", "Siteyi değiştirdi"), "site.remove": core.T("Deleted a site", "Siteyi sildi"), "site.run": core.T("Ran a command", "Komut çalıştırdı"), "site.deploy": core.T("Updated a site from git", "Siteyi git'ten güncelledi"), "site.publish": core.T("Put pages of the site builder online", "Site oluşturucunun sayfalarını yayımladı"), "site.copy": core.T("Copied a site", "Siteyi kopyaladı"), "takeover": core.T("Took over sites of another server", "Başka sunucunun sitelerini aktardı"),
	"files.move": core.T("Moved files", "Dosyaları taşıdı"), "files.copy": core.T("Copied files to another account", "Dosyaları başka hesaba kopyaladı"), "files.remove": core.T("Deleted files", "Dosyaları sildi"), "files.empty": core.T("Emptied the bin", "Çöp kutusunu boşalttı"), "files.unpack": core.T("Unpacked an archive", "Arşiv açtı"), "files.fetch": core.T("Loaded a file from an address", "Adresten dosya indirdi"), "files.own": core.T("Repaired the owner of files", "Dosyaların sahibini onardı"),
	"cert.get": core.T("Asked for a certificate", "Sertifika istedi"), "db.add": core.T("Added a database", "Veritabanı ekledi"), "db.user.add": core.T("Added a user to a database", "Veritabanına kullanıcı ekledi"), "db.user.set": core.T("Changed what a database user may do", "Veritabanı kullanıcısının yetkisini değiştirdi"), "db.user.remove": core.T("Removed a user of a database", "Veritabanı kullanıcısını sildi"), "db.password": core.T("Changed a database password", "Veritabanı parolasını değiştirdi"), "db.remove": core.T("Deleted a database", "Veritabanını sildi"), "db.import": core.T("Imported a database", "Veritabanı içe aktardı"), "db.open": core.T("Opened a database in a tool", "Bir veritabanını araçla açtı"), "db.tool": core.T("Chose the tool for databases", "Veritabanı aracını seçti"), "cache.on": core.T("Switched fast memory on", "Hızlı belleği açtı"), "cache.off": core.T("Switched fast memory off", "Hızlı belleği kapattı"), "db.export": core.T("Downloaded a database", "Veritabanını indirdi"),
	"cron.save": core.T("Saved a scheduled job", "Zamanlanmış iş kaydetti"), "cron.remove": core.T("Deleted a scheduled job", "Zamanlanmış işi sildi"), "backup.make": core.T("Made a backup", "Yedek aldı"), "backup.restore": core.T("Restored a backup", "Yedeği geri yükledi"), "backup.download": core.T("Downloaded a backup", "Yedeği indirdi"),
	"backup.remove": core.T("Deleted a backup", "Yedeği sildi"), "backup.erase": core.T("Deleted all backups of an account", "Bir hesabın bütün yedeklerini sildi"), "backup.plan": core.T("Changed when backups are made", "Yedek zamanını değiştirdi"),
	"backup.place": core.T("Saved a place for backups", "Yedek yeri kaydetti"), "backup.place_remove": core.T("Took out a place for backups", "Yedek yerini çıkardı"), "backup.panel_password": core.T("Made a password for the backups of the panel", "Panel yedekleri için parola oluşturdu"),
	"mail.spam": core.T("Changed the spam settings", "Spam ayarlarını değiştirdi"), "mail.filter": core.T("Changed the filters of a mailbox", "Posta kutusunun süzgeçlerini değiştirdi"), "mail.out": core.T("Changed the server mail is sent through", "Postanın gönderildiği sunucuyu değiştirdi"), "mail.where": core.T("Changed where the mailboxes of a domain are", "Bir alan adının kutularının yerini değiştirdi"), "mail.copy": core.T("Changed who gets a copy of all mail", "Bütün postaların kopyasını alan adresi değiştirdi"), "mail.list": core.T("Changed a mailing list", "Posta listesini değiştirdi"), "mail.list_remove": core.T("Deleted a mailing list", "Posta listesini sildi"), "mail.list_people": core.T("Changed who is on a mailing list", "Posta listesindeki kişileri değiştirdi"), "mail.import": core.T("Added many mailboxes", "Toplu posta kutusu ekledi"), "mail.fetch": core.T("Brought mail over from another provider", "Başka bir sağlayıcıdan posta getirdi"), "mail.empty": core.T("Deleted letters of a mailbox", "Bir kutudaki postaları sildi"), "mail.limit": core.T("Changed how much a sender may send", "Bir göndericinin sınırını değiştirdi"), "mail.release": core.T("Let a held sender go on", "Durdurulan göndericiyi yeniden açtı"), "mail.switches": core.T("Changed the mail settings of a server", "Sunucunun e-posta ayarlarını değiştirdi"),
	"mail.open": core.T("Opened a mailbox in the browser", "Bir posta kutusunu tarayıcıda açtı"), "mail.away": core.T("Changed an automatic answer", "Otomatik yanıtı değiştirdi"), "mail.box_password": core.T("Set a new mailbox password", "Yeni posta kutusu parolası belirledi"),
	"mail.cert":       core.T("Asked for a mail certificate", "E-posta sertifikası istedi"),
	"mail.domain_add": core.T("Turned mail on for a domain", "Alan adı için e-postayı açtı"), "mail.domain_remove": core.T("Turned mail off for a domain", "Alan adı için e-postayı kapattı"), "mail.box": core.T("Saved a mailbox", "Posta kutusu kaydetti"), "mail.box_remove": core.T("Deleted a mailbox", "Posta kutusunu sildi"), "mail.alias": core.T("Added a mail forward", "E-posta yönlendirmesi ekledi"), "mail.alias_remove": core.T("Deleted a mail forward", "E-posta yönlendirmesini sildi"), "mail.queue_send": core.T("Sent waiting mail again", "Bekleyen postaları yeniden gönderdi"), "mail.queue_remove": core.T("Deleted a waiting letter", "Bekleyen bir postayı sildi"), "mail.queue_empty": core.T("Deleted all waiting mail", "Bekleyen bütün postaları sildi"),
	"dns.add": core.T("Added a domain", "Alan adı ekledi"), "dns.remove": core.T("Deleted a domain", "Alan adını sildi"), "dns.record": core.T("Saved a DNS record", "DNS kaydı kaydetti"), "dns.record_remove": core.T("Deleted a DNS record", "DNS kaydını sildi"), "dns.dnssec": core.T("Changed DNSSEC", "DNSSEC'i değiştirdi"), "dns.mail": core.T("Added the mail records", "E-posta kayıtlarını ekledi"), "dns.import": core.T("Took DNS records over from elsewhere", "Başka yerden DNS kayıtlarını aktardı"), "dns.soa": core.T("Changed the times of a domain", "Alan adının sürelerini değiştirdi"), "dns.template": core.T("Changed the template for new domains", "Yeni alan adları için şablonu değiştirdi"), "dns.second_add": core.T("Added a second name server", "İkinci ad sunucusu ekledi"), "dns.second_key": core.T("Made a new key for a second name server", "İkinci ad sunucusuna yeni anahtar oluşturdu"), "dns.second_remove": core.T("Removed a second name server", "İkinci ad sunucusunu kaldırdı"), "dns.second_use": core.T("Led domains to a second name server", "Alan adlarını ikinci ad sunucusuna yönlendirdi"), "dns.acme": core.T("Proved a domain for a certificate", "Sertifika için alan adını kanıtladı"),
	"site.test": core.T("Opened a test address", "Test adresi açtı"), "cloud.link": core.T("Linked a Cloudflare account", "Cloudflare hesabı bağladı"), "cloud.unlink": core.T("Unlinked the Cloudflare account", "Cloudflare hesabını ayırdı"),
	"cloud.record": core.T("Saved a record at Cloudflare", "Cloudflare'de kayıt kaydetti"), "cloud.record.remove": core.T("Deleted a record at Cloudflare", "Cloudflare'de kayıt sildi"), "cloud.setting": core.T("Changed a setting at Cloudflare", "Cloudflare'de ayar değiştirdi"),
	"cloud.purge": core.T("Cleared the copies at Cloudflare", "Cloudflare'deki kopyaları temizledi"), "cloud.balance": core.T("Changed load balancing at Cloudflare", "Cloudflare'de yük dağıtımını değiştirdi"), "cloud.point": core.T("Led a site here", "Siteyi buraya yönlendirdi"),
	"cloud.site": core.T("Changed what Cloudflare keeps of a site", "Cloudflare'in siteden sakladıklarını değiştirdi"), "cloud.tunnel": core.T("Switched the tunnel of a site", "Sitenin tünelini açtı ya da kapattı"),
	"ftp.add": core.T("Added an FTP account", "FTP hesabı ekledi"), "ftp.remove": core.T("Deleted an FTP account", "FTP hesabını sildi"), "key.add": core.T("Added an SSH key", "SSH anahtarı ekledi"), "key.remove": core.T("Deleted an SSH key", "SSH anahtarını sildi"), "access.password": core.T("Changed the SFTP password", "SFTP parolasını değiştirdi"),
	"account.password": core.T("Changed the password", "Parolasını değiştirdi"), "account.2fa_on": core.T("Turned two-step sign-in on", "İki adımlı girişi açtı"), "account.2fa_off": core.T("Turned two-step sign-in off", "İki adımlı girişi kapattı"), "token.add": core.T("Made an access token", "Erişim anahtarı oluşturdu"), "token.remove": core.T("Deleted an access token", "Erişim anahtarını sildi"),
	"person.second_off": core.T("Took away a second step", "İkinci adımı kaldırdı"), "login.google": core.T("Signed in with Google", "Google ile giriş yaptı"), "login.passkey": core.T("Signed in with a passkey", "Geçiş anahtarıyla giriş yaptı"), "login.link": core.T("Signed in with a link from another program", "Başka bir programın verdiği bağlantıyla giriş yaptı"), "login.link_made": core.T("Made a link that signs somebody in once", "Birinin bir kez giriş yapması için bağlantı oluşturdu"), "login.copied": core.T("Refused a passkey that may have been copied", "Kopyalanmış olabilecek bir geçiş anahtarı reddedildi"), "passkey.add": core.T("Added a passkey", "Geçiş anahtarı ekledi"), "passkey.remove": core.T("Removed a passkey", "Geçiş anahtarını kaldırdı"), "google.connect": core.T("Connected Google", "Google hesabını bağladı"), "google.disconnect": core.T("Disconnected Google", "Google bağlantısını kaldırdı"), "account.codes": core.T("Made new recovery codes", "Yeni kurtarma kodları oluşturdu"),
	"address.add": core.T("Added an address of the panel", "Panel adresi ekledi"), "address.remove": core.T("Removed an address of the panel", "Panel adresini kaldırdı"), "address.let": core.T("Changed who may add addresses", "Kimlerin adres ekleyebileceğini değiştirdi"), "brand.name": core.T("Changed the name on the sign-in page", "Giriş sayfasındaki adı değiştirdi"), "brand.colour": core.T("Changed the colour of the panel", "Panelin rengini değiştirdi"), "brand.logo": core.T("Changed the logo", "Logoyu değiştirdi"), "brand.no_logo": core.T("Removed the logo", "Logoyu kaldırdı"), "google.set": core.T("Set up sign-in with Google", "Google ile girişi kurdu"), "google.off": core.T("Turned sign-in with Google off", "Google ile girişi kapattı"), "duty.set": core.T("Changed who needs a second step", "İkinci adımın kime zorunlu olduğunu değiştirdi"), "duty.customers": core.T("Changed whether customers need a second step", "Müşteriler için ikinci adım zorunluluğunu değiştirdi"),
	"server.add": core.T("Added a server", "Sunucu ekledi"), "server.remove": core.T("Removed a server", "Sunucuyu kaldırdı"), "server.token": core.T("Made a new join command", "Yeni katılım komutu oluşturdu"), "software.install": core.T("Installed a program", "Program kurdu"), "software.remove": core.T("Removed a program", "Program kaldırdı"), "service": core.T("Controlled a service", "Bir servisi yönetti"), "firewall": core.T("Changed the firewall", "Güvenlik duvarını değiştirdi"), "settings": core.T("Changed the settings", "Ayarları değiştirdi"), "reboot": core.T("Restarted a server", "Sunucuyu yeniden başlattı"), "web.front": core.T("Changed the web server", "Web sunucusunu değiştirdi"), "web.http3": core.T("Switched HTTP/3 on or off", "HTTP/3'ü açtı ya da kapattı"),
	"vpn.make": core.T("Made the VPN of the panel", "Panelin VPN'ini kurdu"), "vpn.drop": core.T("Removed the VPN of the panel", "Panelin VPN'ini kaldırdı"), "vpn.device": core.T("Added a device to the VPN", "VPN'e bir cihaz ekledi"), "vpn.device_remove": core.T("Removed a device from the VPN", "VPN'den bir cihazı çıkardı"), "vpn.own": core.T("Named the VPN that leads to the panel", "Panele giden VPN'i belirledi"),
	"vpn.close": core.T("Closed the panel to the outside, on trial", "Paneli deneme için dışarıya kapattı"), "vpn.keep": core.T("Closed the panel to the outside", "Paneli dışarıya kapattı"), "vpn.open": core.T("Opened the panel to everyone", "Paneli herkese açtı"),
}

type crumb struct{ Name, Path string }

// crumbs are the folders above a path.
func crumbs(p string) []crumb {
	out := []crumb{}
	at := ""
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." {
			continue
		}
		at = path.Join(at, part)
		out = append(out, crumb{part, at})
	}
	return out
}

// chart draws one line over time. top is the largest value, 0 = the largest one in the data.
func chart(points []engine.Sample, of string, most any) template.HTML {
	top := toFloat(most)
	const w, h = 600.0, 120.0
	pick := func(s engine.Sample) float64 {
		switch of {
		case "cpu":
			return s.CPU
		case "memory":
			return float64(s.Memory)
		case "in":
			return float64(s.In)
		case "out":
			return float64(s.Out)
		case "disk":
			return float64(s.Disk)
		}
		return s.Load
	}
	if len(points) < 2 {
		return ""
	}
	if top == 0 {
		for _, p := range points {
			top = math.Max(top, pick(p))
		}
		top = math.Max(top*1.15, 1)
	}
	step := max(len(points)/200, 1)
	var line strings.Builder
	last := 0.0
	n := 0
	for i := 0; i < len(points); i += step {
		n++
	}
	k := 0
	for i := 0; i < len(points); i += step {
		x := float64(k) / float64(max(n-1, 1)) * w
		y := h - math.Min(pick(points[i])/top, 1)*(h-6) - 2
		cmd := "L"
		if k == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&line, "%s%.1f %.1f", cmd, x, y)
		last = x
		k++
	}
	return template.HTML(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %g %g" preserveAspectRatio="none" aria-hidden="true"><path class="area" d="%sL%.1f %gL0 %gZ"/><path class="line" d="%s" vector-effect="non-scaling-stroke"/></svg>`, w, h, line.String(), last, h, h, line.String()))
}

// clock is a moment without its year: 5 Ocak 14:00.
func clock(at int64, locale string) string {
	t := time.Unix(at, 0)
	m, _, _ := strings.Cut(monthName(t.Format("2006-01"), locale), " ")
	return t.Format("2 ") + m + t.Format(" 15:04")
}

// course draws one line over the last days. Where the server was off there is a hole, and the mouse shows what a place
// of the line stands for. most is the top of the chart, 0 = a little above the largest value.
func course(points []engine.Sample, of string, most any, days int, locale string) template.HTML {
	const w, h, low = 900.0, 150.0, 3.0
	pick := map[string]func(engine.Sample) (float64, string){
		"cpu":    func(s engine.Sample) (float64, string) { return s.CPU, fmt.Sprintf("%.0f %%", s.CPU) },
		"memory": func(s engine.Sample) (float64, string) { return float64(s.Memory), size(float64(s.Memory)) },
		"disk":   func(s engine.Sample) (float64, string) { return float64(s.Disk), size(float64(s.Disk)) },
		"traffic": func(s engine.Sample) (float64, string) {
			return float64(s.In + s.Out), size(float64(s.In+s.Out)) + "/s"
		},
	}[of]
	if len(points) < 2 || pick == nil {
		return ""
	}
	top := toFloat(most)
	if top == 0 {
		for _, p := range points {
			v, _ := pick(p)
			top = math.Max(top, v)
		}
		top = math.Max(top*1.1, 1)
	}
	end := points[len(points)-1].At
	from := min(end-int64(days)*86400, points[0].At)
	x := func(at int64) float64 { return float64(at-from) / float64(max(end-from, 1)) * w }
	y := func(p engine.Sample) float64 { v, _ := pick(p); return h - math.Min(v/top, 1)*(h-6) - low }
	gaps := make([]int64, 0, len(points))
	for i := 1; i < len(points); i++ {
		gaps = append(gaps, points[i].At-points[i-1].At)
	}
	slices.Sort(gaps)
	hole := gaps[len(gaps)/2] * 3
	var line, area, hits strings.Builder
	open := -1
	shut := func(i int) {
		if open >= 0 {
			fmt.Fprintf(&area, "L%.1f %gL%.1f %gZ", x(points[i].At), h, x(points[open].At), h)
		}
	}
	for i, p := range points {
		cmd := "L"
		if i == 0 || p.At-points[i-1].At > hole {
			if i > 0 {
				shut(i - 1)
			}
			open, cmd = i, "M"
		}
		fmt.Fprintf(&line, "%s%.1f %.1f", cmd, x(p.At), y(p))
		fmt.Fprintf(&area, "%s%.1f %.1f", cmd, x(p.At), y(p))
	}
	shut(len(points) - 1)
	step := (len(points) + 99) / 100
	for i := 0; i < len(points); i += step {
		p := points[min(i+step/2, len(points)-1)]
		left, right := x(points[i].At), w
		if i+step < len(points) {
			right = x(points[i+step].At)
		}
		_, said := pick(p)
		fmt.Fprintf(&hits, `<g><title>%s: %s</title><rect class="hit" x="%.1f" y="0" width="%.1f" height="%g"/></g>`, clock(p.At, locale), said, left, math.Max(right-left, 1), h)
	}
	edge := func(at int64) string {
		if days > 90 { // the same day of two years would look the same
			t := time.Unix(at, 0)
			return t.Format("2 ") + monthName(t.Format("2006-01"), locale)
		}
		return clock(at, locale)
	}
	return template.HTML(fmt.Sprintf(`<svg class="chart course" viewBox="0 0 %g %g" preserveAspectRatio="none" aria-hidden="true"><path class="rule" d="M0 %g H%g M0 %g H%g" vector-effect="non-scaling-stroke"/>%s<path class="area" d="%s"/><path class="line" d="%s" vector-effect="non-scaling-stroke"/></svg><p class="axis"><span>%s</span><span>%s</span></p>`,
		w, h, low, w, h/2, w, hits.String(), area.String(), line.String(), edge(from), edge(end)))
}

// daily makes one line of a table for each day, the newest first.
func daily(points []engine.Sample) (out []engine.Sample) {
	n := 0.0
	for _, p := range points {
		day := time.Unix(p.At, 0).Format(time.DateOnly)
		if len(out) == 0 || time.Unix(out[len(out)-1].At, 0).Format(time.DateOnly) != day {
			out, n = append(out, p), 1
			continue
		}
		n++
		l := &out[len(out)-1]
		near := func(have, next int64) int64 { return have + int64(float64(next-have)/n) }
		l.CPU += (p.CPU - l.CPU) / n
		l.Peak = max(l.Peak, p.Peak)
		l.Memory, l.In, l.Out = near(l.Memory, p.Memory), near(l.In, p.In), near(l.Out, p.Out)
		l.At, l.Disk, l.DiskAll, l.MemTotal = p.At, p.Disk, p.DiskAll, p.MemTotal
	}
	slices.Reverse(out)
	return out
}

// bars draws one bar for each day.
func bars(days []engine.Day) template.HTML {
	const h = 120.0
	top := 1
	for _, d := range days {
		top = max(top, d.Hits)
	}
	var b strings.Builder
	w := 600.0 / math.Max(float64(len(days)), 1)
	fmt.Fprintf(&b, `<svg class="chart bars" viewBox="0 0 600 %g" preserveAspectRatio="none" role="img">`, h)
	for i, d := range days {
		y := float64(d.Hits) / float64(top) * (h - 4)
		fmt.Fprintf(&b, `<g><title>%s: %d</title><rect class="hit" x="%.1f" y="0" width="%.1f" height="%g"/><rect class="col" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/></g>`,
			template.HTMLEscapeString(d.Date), d.Hits, float64(i)*w, w, h, float64(i)*w+w*.15, h-y, w*.7, y)
	}
	b.WriteString("</svg>")
	return template.HTML(b.String())
}
