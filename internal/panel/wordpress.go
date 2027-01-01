package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// What the panel does for a WordPress beyond what it does for every program: plugins, themes and safety.

// Addon is a plugin or a theme.
type Addon struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Note    string `json:"note,omitempty"`
	Version string `json:"version"`
	Newest  string `json:"newest,omitempty"`
	On      bool   `json:"on"`
	Parent  bool   `json:"parent,omitempty"` // the theme in use is built on this one
	Auto    bool   `json:"auto"`             // WordPress updates it by itself
}

// Care is what a WordPress says about itself.
type Care struct {
	Plugins     []Addon  `json:"plugins"`
	Themes      []Addon  `json:"themes"`
	Maintenance bool     `json:"maintenance"`
	Debug       bool     `json:"debug"`
	Shows       bool     `json:"shows"` // visitors see the errors
	Log         bool     `json:"log"`   // and can read the log
	Editor      bool     `json:"editor"`
	Open        bool     `json:"open"`
	Admin       bool     `json:"admin"`
	Signup      bool     `json:"signup"`
	Role        string   `json:"role"`
	Keys        bool     `json:"keys"`
	HTTPS       bool     `json:"https"`
	Admins      []string `json:"admins"`
	Left        []string `json:"left"`
	Hidden      bool     `json:"hidden"` // search engines are asked to stay away
	PHP         string   `json:"php"`
}

// Waiting is how many plugins and themes have a newer version.
func (c *Care) Waiting() (n int) {
	for _, p := range slices.Concat(c.Plugins, c.Themes) {
		if p.Newest != "" {
			n++
		}
	}
	return n
}

// Check is one line of the safety page.
type Check struct {
	Name  string    `json:"name"`
	State string    `json:"state"` // good, warn or bad
	Title core.Text `json:"title"`
	Note  core.Text `json:"note,omitzero"`
	Fix   bool      `json:"fix,omitempty"` // the panel can put it right
	Link  string    `json:"link,omitempty"`
	More  []string  `json:"more,omitempty"`
}

var (
	rePart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._ -]{0,99}$`)
	reSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
)

func (p *Panel) wordpress(ctx context.Context, u *User, id int64) (*place, error) {
	x, err := p.placeOf(ctx, u, id)
	if err == nil && !x.Of.WordPress() {
		err = core.Conflict(core.T("This works for WordPress only.", "Bu yalnızca WordPress için."))
	}
	return x, err
}

// Care reads the plugins, themes and settings of a WordPress.
func (p *Panel) Care(ctx context.Context, u *User, id int64, fresh bool) (*Care, error) {
	x, err := p.wordpress(ctx, u, id)
	if err != nil {
		return nil, err
	}
	return p.care(ctx, x, fresh)
}

func (p *Panel) care(ctx context.Context, x *place, fresh bool) (*Care, error) {
	what := ""
	if fresh {
		what = "fresh"
	}
	out, err := x.script(ctx, "care", values{What: what}, false, nil)
	if err != nil {
		return nil, err
	}
	_, raw, ok := strings.Cut(out, "=====care=====\n")
	c := &Care{}
	if err := json.Unmarshal([]byte(raw), c); !ok || err != nil {
		return nil, (&core.Error{Status: 502, Code: "wordpress", Msg: core.T("WordPress does not answer. Look at the errors of the site.", "WordPress yanıt vermiyor. Sitenin hata günlüğüne bakın.")}).With(err)
	}
	// All of this was said by the site of a customer.
	c.Plugins, c.Themes = c.Plugins[:min(len(c.Plugins), 500)], c.Themes[:min(len(c.Themes), 200)]
	for _, l := range [][]Addon{c.Plugins, c.Themes} {
		slices.SortStableFunc(l, func(a, b Addon) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
	}
	return c, nil
}

// partWays are what can be done to a plugin or a theme.
var partWays = map[string]core.Text{
	"add": core.T("Install", "Kur"), "on": core.T("Turn on", "Aç"), "off": core.T("Turn off", "Kapat"), "update": core.T("Update", "Güncelle"), "all": core.T("Update all", "Hepsini güncelle"),
	"remove": core.T("Remove", "Kaldır"), "auto": core.T("Updates by themselves", "Kendiliğinden güncelleme"), "manual": core.T("Updates by hand", "Elle güncelleme"),
}

// ChangePart does something to a plugin or a theme.
func (p *Panel) ChangePart(ctx context.Context, u *User, id int64, kind, do, name string) (int64, error) {
	x, err := p.wordpress(ctx, u, id)
	if err != nil {
		return 0, err
	}
	title, ok := partWays[do]
	if !ok || kind != "plugin" && kind != "theme" || kind == "theme" && do == "off" {
		return 0, core.ErrNotFound
	}
	if name = strings.TrimSpace(name); do == "all" {
		name = "-"
	} else if do == "add" {
		// People paste the address of the page as well: https://wordpress.org/plugins/classic-editor/
		if at, err := url.Parse(name); err == nil && at.Host != "" {
			if at.Hostname() != "wordpress.org" && !strings.HasSuffix(at.Hostname(), ".wordpress.org") {
				return 0, core.Bad("name", core.T("Only plugins and themes of wordpress.org can be installed by name. Upload others in WordPress itself.", "Adıyla yalnızca wordpress.org'daki eklenti ve temalar kurulur. Diğerlerini WordPress'in kendisinden yükleyin."))
			}
			dir := strings.Split(strings.Trim(at.Path, "/"), "/")
			name = dir[len(dir)-1]
		}
		if name = strings.ToLower(name); !reSlug.MatchString(name) {
			return 0, core.Bad("name", core.T("Write the short name from the address of its page on wordpress.org, such as classic-editor.", "wordpress.org'daki sayfasının adresinde geçen kısa adı yazın, örneğin classic-editor."))
		}
	} else if !rePart.MatchString(name) {
		return 0, core.ErrNotFound
	}
	what := kind + " " + do + " " + name
	about := x.Shown()
	if name != "-" {
		about = name + " · " + about
	}
	return p.appTask(ctx, u, x, "app.part", core.Text{EN: title.EN + ": " + about, TR: title.TR + ": " + about}, func(ctx context.Context, log func(string)) error {
		work := func() error {
			_, err := x.script(ctx, "part", values{What: what}, true, log)
			return err
		}
		if (do == "update" || do == "all" || do == "add" || do == "on") && x.whole() == nil {
			return p.careful(ctx, x, work, x.Version, log)
		}
		if err := work(); err != nil {
			return err
		}
		return x.c.Call(ctx, "site.do", map[string]any{"id": x.Site, "do": "restart"}, nil, log)
	})
}

// Search looks for plugins or themes at wordpress.org.
func (p *Panel) Search(ctx context.Context, kind, words string) ([]Addon, error) {
	if words = strings.TrimSpace(words); words == "" || len(words) > 100 {
		return []Addon{}, nil
	}
	if kind != "theme" {
		kind = "plugin"
	}
	type found struct {
		Name    string `json:"name"`
		Slug    string `json:"slug"`
		Version string `json:"version"`
		Note    string `json:"short_description"`
	}
	var a struct {
		Plugins []found `json:"plugins"`
		Themes  []found `json:"themes"`
	}
	q := url.Values{"action": {"query_" + kind + "s"}, "request[search]": {words}, "request[per_page]": {"12"}}
	if err := askJSON(ctx, p.Makers, "https://api.wordpress.org/"+kind+"s/info/1.2/?"+q.Encode(), &a); err != nil {
		return nil, errRelease.With(err)
	}
	out := []Addon{}
	for _, f := range append(a.Plugins, a.Themes...) {
		if reSlug.MatchString(f.Slug) {
			out = append(out, Addon{Name: f.Slug, Title: plainText(f.Name), Note: plainText(f.Note), Version: f.Version})
		}
	}
	return out, nil
}

var reTag = regexp.MustCompile(`<[^>]*>`)

func plainText(s string) string {
	return strings.TrimSpace(strings.NewReplacer("&amp;", "&", "&#8211;", "–", "&#8217;", "’", "&quot;", `"`, "&#039;", "'", "&lt;", "<", "&gt;", ">").Replace(reTag.ReplaceAllString(s, "")))
}

// Safety

func (x *place) guard() string { return x.mark() + ": safety" }

// guards are the rules that keep visitors away from what nobody but attackers opens.
func (x *place) guards(which string) string {
	base := strings.TrimSuffix(regexp.QuoteMeta(x.Path), "/")
	if which == "xmlrpc" {
		return "^" + base + `/xmlrpc\.php`
	}
	return "^" + base + `/wp-content/uploads/.*\.(php|phtml|phar|php[0-9])`
}

func (x *place) guarded(which string) bool {
	want := x.guards(which)
	return slices.ContainsFunc(x.s.Rules.Moves, func(m core.Move) bool { return m.Code == 403 && !m.Off && m.Match == want })
}

// Safety looks at the usual weak places of a WordPress.
func (p *Panel) Safety(ctx context.Context, u *User, id int64) ([]Check, error) {
	x, err := p.wordpress(ctx, u, id)
	if err != nil {
		return nil, err
	}
	c, err := p.care(ctx, x, false)
	if err != nil {
		return nil, err
	}
	sums, err := x.script(ctx, "files", values{}, false, nil)
	if err != nil {
		return nil, err
	}
	return p.checks(ctx, x, c, sums), nil
}

func (p *Panel) checks(ctx context.Context, x *place, c *Care, sums string) (out []Check) {
	say := func(name, bad string, wrong bool, good, title, note core.Text, fix bool) *Check {
		k := Check{Name: name, State: "good", Title: good}
		if wrong {
			k = Check{Name: name, State: bad, Title: title, Note: note, Fix: fix}
		}
		out = append(out, k)
		return &out[len(out)-1]
	}
	newest := p.knownReleases(ctx)[x.App]
	say("version", "bad", newest != "" && newer(newest, x.Version), core.T("WordPress is up to date", "WordPress güncel"), core.Tf("WordPress %s is out, this is %s", "WordPress %s çıktı, buradaki %s", newest, x.Version),
		core.T("Most sites are broken into through old versions.", "Sitelerin çoğuna eski sürümler yüzünden girilir."), false).Link = appLink(x.ID)
	n := c.Waiting()
	say("parts", "bad", n > 0, core.T("Plugins and themes are up to date", "Eklentiler ve temalar güncel"), core.Tf("%d plugins or themes are old", "%d eklenti ya da tema eski", n), core.T("Update them, or remove what you do not use.", "Güncelleyin ya da kullanmadıklarınızı kaldırın."), false).Link = appLink(x.ID) + "/plugins"
	idle := []string{}
	for _, q := range c.Plugins {
		if !q.On {
			idle = append(idle, q.Title)
		}
	}
	say("idle", "warn", len(idle) > 0, core.T("No plugin lies around unused", "Kullanılmadan duran eklenti yok"), core.Tf("%d plugins are turned off but still there", "%d eklenti kapalı ama hâlâ duruyor", len(idle)), core.T("Their files can be attacked all the same.", "Dosyaları yine de saldırıya açıktır."), false).More = nil
	if k := &out[len(out)-1]; k.State != "good" {
		k.More, k.Link = idle[:min(len(idle), 10)], appLink(x.ID)+"/plugins"
	}
	changed, extra := readSums(sums)
	k := say("files", "bad", len(changed) > 0, core.T("The files of WordPress are the ones its makers published", "WordPress dosyaları yapımcılarının yayımladığı dosyalar"), core.Tf("%d files of WordPress were changed", "%d WordPress dosyası değiştirilmiş", len(changed)),
		core.T("Somebody may have been in. The panel can put the original files back; look for a virus as well.", "Siteye biri girmiş olabilir. Panel özgün dosyaları geri koyabilir; ayrıca virüs taraması yapın."), true)
	k.More = changed[:min(len(changed), 10)]
	if len(extra) > 0 {
		say("extra", "warn", true, core.Text{}, core.Tf("%d files lie among those of WordPress that do not belong there", "WordPress dosyalarının arasında oraya ait olmayan %d dosya var", len(extra)), core.T("Look at them, and delete what you do not know.", "Bakın ve tanımadıklarınızı silin."), false).More = extra[:min(len(extra), 10)]
	}
	say("left", "bad", len(c.Left) > 0, core.T("No backups or test files lie open", "Açıkta duran yedek ya da deneme dosyası yok"), core.T("Files lie open that visitors should not get", "Ziyaretçinin almaması gereken dosyalar açıkta duruyor"), core.T("Anybody can download them. Move or delete them in the file manager.", "Herkes indirebilir. Dosya yöneticisinden taşıyın ya da silin."), false).More = c.Left
	say("shows", "bad", c.Shows, core.T("Visitors do not see errors", "Ziyaretçiler hataları görmüyor"), core.T("Visitors see the errors of the site", "Ziyaretçiler sitenin hatalarını görüyor"), core.T("They tell attackers where to look.", "Saldırgana nereye bakacağını söyler."), true)
	say("log", "bad", c.Log, core.T("No list of errors lies open", "Açıkta duran hata günlüğü yok"), core.T("The list of errors can be read by anybody", "Hata günlüğünü herkes okuyabilir"), core.T("The file is wp-content/debug.log. The panel deletes it.", "Dosya: wp-content/debug.log. Panel onu siler."), true)
	say("editor", "warn", c.Editor, core.T("Programs cannot be changed in the browser", "Program dosyaları tarayıcıdan değiştirilemiyor"), core.T("Whoever gets into WordPress can change its programs", "WordPress'e giren biri program dosyalarını değiştirebilir"), core.T("The panel can turn the file editor of WordPress off.", "Panel, WordPress'in dosya düzenleyicisini kapatabilir."), true)
	say("open", "warn", c.Open, core.T("The settings with the database password are private", "Veritabanı parolasının durduğu ayar dosyası gizli"), core.T("Everybody on the server may read wp-config.php", "wp-config.php dosyasını sunucudaki herkes okuyabilir"), core.Text{}, true)
	say("keys", "bad", c.Keys, core.T("Sign-ins are protected with own keys", "Oturumlar kendi anahtarlarıyla korunuyor"), core.T("The keys that protect sign-ins are missing", "Oturumları koruyan anahtarlar eksik"), core.T("After this everybody signs in again.", "Bundan sonra herkes yeniden giriş yapar."), true)
	say("signup", "bad", c.Signup && c.Role != "subscriber" && c.Role != "customer", core.T("Strangers cannot make themselves editors", "Yabancılar kendilerini yazar yapamaz"), core.Tf("Anybody can sign up and becomes “%s”", "Kaydolan herkes “%s” oluyor", c.Role), core.T("The panel can close signing up.", "Panel kaydolmayı kapatabilir."), true)
	say("admin", "warn", c.Admin, core.T("Nobody is called “admin”", "“admin” adlı kullanıcı yok"), core.T("There is a user called “admin”", "“admin” adlı bir kullanıcı var"), core.T("Robots try this name first. Make another administrator in WordPress and delete this one.", "Robotlar önce bu adı dener. WordPress'te başka bir yönetici oluşturup bunu silin."), false)
	say("https", "warn", !c.HTTPS, core.T("The site uses https", "Site https kullanıyor"), core.T("The addresses in WordPress begin with http", "WordPress'teki adresler http ile başlıyor"), core.T("Change both addresses in WordPress under Settings → General.", "WordPress'te Ayarlar → Genel altındaki iki adresi değiştirin."), false)
	say("uploads", "warn", !x.guarded("uploads"), core.T("Uploaded files cannot run as programs", "Yüklenen dosyalar program olarak çalışamıyor"), core.T("An uploaded file could run as a program", "Yüklenen bir dosya program olarak çalışabilir"), core.T("The panel can close the folder of pictures for programs.", "Panel, resim klasörünü programlara kapatabilir."), true)
	say("xmlrpc", "warn", !x.guarded("xmlrpc"), core.T("The old door for other programs is shut", "Başka programlar için eski kapı kapalı"), core.T("The old door for other programs is open (xmlrpc.php)", "Başka programlar için eski kapı açık (xmlrpc.php)"), core.T("Robots try passwords there. Only the phone app of WordPress and Jetpack need it.", "Robotlar parola denemek için kullanır. Yalnızca WordPress'in telefon uygulaması ve Jetpack için gerekir."), true)
	say("php", "warn", compare(c.PHP, "8.2") < 0, core.Tf("PHP %s is still looked after", "PHP %s hâlâ destekleniyor", c.PHP), core.Tf("PHP %s gets no repairs any more", "PHP %s artık onarım almıyor", c.PHP), core.T("Choose a newer version in the settings of the site.", "Sitenin ayarlarından daha yeni bir sürüm seçin."), false).Link = siteLink(x.Site) + "/settings"
	for i := range out {
		if out[i].State == "good" {
			out[i].Link, out[i].More, out[i].Note = "", nil, core.Text{}
		}
	}
	order := []string{"bad", "warn", "good"}
	slices.SortStableFunc(out, func(a, b Check) int { return slices.Index(order, a.State) - slices.Index(order, b.State) })
	return out
}

// readSums reads what WP-CLI says about files that do not have the sum they should.
func readSums(said string) (changed, extra []string) {
	for l := range strings.Lines(said) {
		_, name, ok := strings.Cut(strings.TrimSpace(l), ": ")
		if !ok {
			continue
		}
		kind, file, ok := strings.Cut(name, ": ")
		if !ok || file == "" || len(file) > 200 {
			continue
		}
		switch {
		case strings.Contains(kind, "verify against checksum"), strings.Contains(kind, "doesn't exist"):
			changed = append(changed, file)
		case strings.Contains(kind, "should not exist"):
			extra = append(extra, file)
		}
	}
	return changed, extra
}

// fixes are the checks the panel can put right, and how WordPress is told.
var fixes = map[string]string{"files": "files off", "shows": "debug off", "log": "log off", "editor": "editor off", "open": "open off", "keys": "keys off", "signup": "signup off", "uploads": "", "xmlrpc": ""}

// Fix puts one weak place right, or all of them.
func (p *Panel) Fix(ctx context.Context, u *User, id int64, which string) error {
	x, err := p.wordpress(ctx, u, id)
	if err != nil {
		return err
	}
	list := []string{which}
	if which == "all" {
		all, err := p.Safety(ctx, u, id)
		if err != nil {
			return err
		}
		list = nil
		for _, k := range all {
			if k.Fix && k.Name != "keys" { // that one signs everybody out
				list = append(list, k.Name)
			}
		}
	}
	free, err := p.workOn(ctx, x.User, x.Site)
	if err != nil {
		return err
	}
	defer free()
	for _, name := range list {
		what, ok := fixes[name]
		if !ok {
			return core.ErrNotFound
		}
		p.Audit(ctx, u, "app.fix", x.Domain+x.Path+" "+name)
		if what != "" {
			if _, err := x.script(ctx, "mode", values{What: what}, false, nil); err != nil {
				return err
			}
			continue
		}
		if x.guarded(name) {
			continue
		}
		if err := p.reshape(ctx, &x.s, func(c *core.Site) {
			c.Rules.Moves = append([]core.Move{{Match: x.guards(name), Code: 403, Note: x.guard()}}, c.Rules.Moves...)
		}, func(string) {}); err != nil {
			return err
		}
	}
	return nil
}

// Mode turns maintenance or debug on or off, and takes away a rule of the safety page.
func (p *Panel) Mode(ctx context.Context, u *User, id int64, name string, on bool) error {
	x, err := p.wordpress(ctx, u, id)
	if err != nil {
		return err
	}
	free, err := p.workOn(ctx, x.User, x.Site)
	if err != nil {
		return err
	}
	defer free()
	p.Audit(ctx, u, "app.mode", fmt.Sprintf("%s%s %s %t", x.Domain, x.Path, name, on))
	switch name {
	case "maintenance", "debug":
		way := "off"
		if on {
			way = "on"
		}
		_, err := x.script(ctx, "mode", values{What: name + " " + way}, false, nil)
		return err
	case "uploads", "xmlrpc":
		if on {
			return core.ErrNotFound
		}
		want := x.guards(name)
		return p.reshape(ctx, &x.s, func(c *core.Site) {
			c.Rules.Moves = slices.DeleteFunc(c.Rules.Moves, func(m core.Move) bool { return m.Match == want && m.Code == 403 })
		}, func(string) {})
	}
	return core.ErrNotFound
}

// DebugLog is what WordPress wrote down while debug was on.
func (p *Panel) DebugLog(ctx context.Context, u *User, id int64) ([]string, error) {
	x, err := p.wordpress(ctx, u, id)
	if err != nil {
		return nil, err
	}
	out, err := x.script(ctx, "debuglog", values{}, false, nil)
	if err != nil || out == "" {
		return []string{}, err
	}
	all := strings.Split(out, "\n")
	return all[max(0, len(all)-200):], nil
}

// waitingParts lists the plugins and themes an update of the night would change.
func (p *Panel) waitingParts(ctx context.Context, x *place) []string {
	out, err := x.script(ctx, "pending", values{Auto: x.Auto}, false, nil)
	if err != nil || out == "" {
		return nil
	}
	all := strings.Fields(out)
	return all[:min(len(all), 100)]
}
