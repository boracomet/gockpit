package panel

import (
	"embed"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// The shop: programs the panel can install, and what it has to know about them. How it is done stands in apps/NAME.sh.

//go:embed apps/*.sh
var scripts embed.FS

// App is a program of the shop.
type App struct {
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	Note   core.Text `json:"note"`
	Group  string    `json:"group"`
	Kind   core.Kind `json:"kind"`
	Home   string    `json:"home"`                // the page of its makers
	Public string    `json:"public,omitempty"`    // the folder visitors see, when it is not the one everything lies in
	DB     string    `json:"db,omitempty"`        // the databases it can use, the usual one first
	From   string    `json:"from,omitempty"`      // the oldest version of PHP, Node.js or Python it runs on
	To     string    `json:"to,omitempty"`        // and the newest
	Memory int       `json:"memory,omitempty"`    // MB it needs to be installed and to run
	Login  bool      `json:"login,omitempty"`     // it asks for a first user
	Mail   bool      `json:"mail,omitempty"`      // …who signs in with the e-mail address
	Folder bool      `json:"folder,omitempty"`    // it can live in a folder of a site
	Langs  []string  `json:"languages,omitempty"` // languages it can be set up in
	Enter  bool      `json:"enter,omitempty"`     // one click signs in
	Reset  bool      `json:"reset,omitempty"`     // the panel can set a new password
	Copies bool      `json:"copies,omitempty"`    // it can live at another address
	Later  core.Text `json:"later,omitzero"`      // what is left to do after the installation
	Door   string    `json:"door,omitempty"`      // where its people sign in: /wp-admin
	Fixed  bool      `json:"fixed,omitempty"`     // it is a beginning for own work, so new versions are the work of its owner

	php    core.PHP // what it asks of PHP
	web    string   // the web server that has to run it
	from   source
	arch   bool // its file is made for one kind of processor
	perPHP bool
	more   string // a plugin that makes it what it is
	script string // the file it shares with another program
	start  string
	env    map[string]string
}

// Databases are the ones it can use.
func (a *App) Databases() []string { return strings.Fields(a.DB) }

// AppGroups are the shelves of the shop.
var AppGroups = []struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
}{
	{"site", core.T("Websites and blogs", "Web sitesi ve blog")},
	{"shop", core.T("Shops", "Mağaza")},
	{"talk", core.T("Forums and questions", "Forum ve soru-cevap")},
	{"wiki", core.T("Knowledge and wikis", "Bilgi ve wiki")},
	{"files", core.T("Files and pictures", "Dosya ve fotoğraf")},
	{"learn", core.T("Learning", "Eğitim")},
	{"work", core.T("Customers and work", "Müşteri ve iş")},
	{"numbers", core.T("Statistics and money", "İstatistik ve para")},
	{"auto", core.T("Automation and messages", "Otomasyon ve bildirim")},
	{"tool", core.T("Tools", "Araçlar")},
	{"code", core.T("For your own programs", "Kendi programınız için")},
}

var tongues = []string{"en", "tr", "de", "fr", "es", "it", "nl", "pt", "pl", "ru", "ar"}

// Tongues are the names of the languages, each in its own.
var Tongues = map[string]string{"en": "English", "tr": "Türkçe", "de": "Deutsch", "fr": "Français", "es": "Español", "it": "Italiano", "nl": "Nederlands", "pt": "Português", "pl": "Polski", "ru": "Русский", "ar": "العربية"}

// Catalog is everything the shop has. Only programs whose makers publish sums or signatures get in, and only those whose
// installation was tried on a real server.
var Catalog = []App{
	{Name: "wordpress", Title: "WordPress", Group: "site", Kind: core.KindPHP, Home: "https://wordpress.org", DB: "mariadb", From: "7.4", Login: true, Folder: true, Enter: true, Reset: true, Copies: true, Door: "/wp-admin/", Langs: tongues, from: wordpressRelease,
		Note: core.T("Blogs, company sites and shops. The most used program for websites.", "Blog, kurumsal site ve mağaza. En çok kullanılan site programı.")},
	{Name: "joomla", Title: "Joomla", Group: "site", Kind: core.KindPHP, Home: "https://www.joomla.org", DB: "mariadb postgresql", From: "8.3", Login: true, Folder: true, Reset: true, Copies: true, Door: "/administrator/", from: github("joomla/joomla-cms", `Joomla_{v}-Stable-Full_Package\.tar\.gz`),
		Note: core.T("Sites with many pages and several editors.", "Çok sayfalı, birkaç yazarlı siteler için.")},
	{Name: "drupal", Title: "Drupal", Group: "site", Kind: core.KindPHP, Home: "https://www.drupal.org", Public: "web", DB: "mariadb postgresql", From: "8.4", Login: true, Enter: true, Reset: true, Copies: true, Door: "/user/login", from: packagist("drupal/recommended-project"),
		Note: core.T("Large sites with special needs.", "Özel ihtiyaçları olan büyük siteler için.")},
	{Name: "typo3", Title: "TYPO3", Group: "site", Kind: core.KindPHP, Home: "https://typo3.org", Public: "public", DB: "mariadb postgresql", From: "8.2", Login: true, Door: "/typo3/", from: typo3Release, php: core.PHP{Vars: 2000, Memory: 256, Time: 240},
		Note: core.T("Company sites in several languages, with roles for editors.", "Birkaç dilde kurumsal siteler; yazarlara ayrı yetkiler.")},
	{Name: "grav", Title: "Grav", Group: "site", Kind: core.KindPHP, Home: "https://getgrav.org", From: "8.3", Login: true, Folder: true, Reset: true, Copies: true, Door: "/admin", from: github("getgrav/grav", `grav-admin-v{v}\.zip`),
		Note: core.T("A quick site without a database. Pages are simple text files.", "Veritabanı istemeyen hızlı bir site. Sayfalar düz metin dosyalarıdır.")},
	{Name: "concrete", Title: "Concrete CMS", Group: "site", Kind: core.KindPHP, Home: "https://www.concretecms.org", DB: "mariadb", From: "8.1", Login: true, Folder: true, Reset: true, Copies: true, Door: "/login", from: github("concretecms/concretecms", `concrete-cms-{v}\.zip`), php: core.PHP{Memory: 256},
		Note: core.T("Change the page right where you see it.", "Sayfayı gördüğünüz yerde değiştirirsiniz."), Later: core.T("The first user is called admin.", "İlk kullanıcının adı admin.")},
	{Name: "backdrop", Title: "Backdrop CMS", Group: "site", Kind: core.KindPHP, Home: "https://backdropcms.org", DB: "mariadb", From: "8.0", Login: true, Folder: true, Reset: true, Copies: true, Door: "/user/login", from: github("backdrop/backdrop", `backdrop\.zip`),
		Note: core.T("Small, light sites in the manner of Drupal 7.", "Drupal 7 tarzında küçük ve hafif siteler.")},
	{Name: "textpattern", Title: "Textpattern", Group: "site", Kind: core.KindPHP, Home: "https://textpattern.com", DB: "mariadb", From: "8.0", Login: true, Folder: true, Door: "/textpattern/", from: github("textpattern/textpattern", `textpattern-{v}\.tar\.gz`),
		Note: core.T("A light writing program for articles and journals.", "Yazı ve dergiler için hafif bir yazı programı.")},
	{Name: "woocommerce", Title: "WooCommerce", Group: "shop", Kind: core.KindPHP, Home: "https://woocommerce.com", DB: "mariadb", From: "7.4", Login: true, Folder: true, Enter: true, Reset: true, Copies: true, Door: "/wp-admin/", Langs: tongues, from: wordpressRelease, script: "wordpress", more: "woocommerce", php: core.PHP{Memory: 256},
		Note: core.T("WordPress with a shop in it.", "İçinde mağaza olan WordPress.")},
}

// AppByName finds a program of the shop.
func AppByName(name string) (App, bool) {
	for _, a := range Catalog {
		if a.Name == name {
			return a, true
		}
	}
	return App{}, false
}

// WordPress tells whether it is WordPress, whatever it is sold as.
func (a App) WordPress() bool { return a.Name == "wordpress" || a.script == "wordpress" }

func (a *App) source() string {
	name := a.script
	if name == "" {
		name = a.Name
	}
	head, _ := scripts.ReadFile("apps/_head.sh")
	body, _ := scripts.ReadFile("apps/" + name + ".sh")
	return string(head) + string(body)
}
