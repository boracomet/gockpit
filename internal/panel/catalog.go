package panel

import (
	"embed"
	"github.com/boracomet/gockpit/internal/brand"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// The shop: programs the panel can install, and what it has to know about them. How it is done stands in apps/NAME.sh.

//go:embed apps/*.sh
var scripts embed.FS

// App is a program of the shop.
type App struct {
	Name    string    `json:"name"`
	Title   string    `json:"title"`
	Note    core.Text `json:"note"`
	Group   string    `json:"group"`
	Kind    core.Kind `json:"kind"`
	Home    string    `json:"home"`                // the page of its makers
	Public  string    `json:"public,omitempty"`    // the folder visitors see, when it is not the one everything lies in
	DB      string    `json:"db,omitempty"`        // the databases it can use, the usual one first
	From    string    `json:"from,omitempty"`      // the oldest version of PHP, Node.js or Python it runs on
	To      string    `json:"to,omitempty"`        // and the newest
	Memory  int       `json:"memory,omitempty"`    // MB it needs to be installed and to run
	Login   bool      `json:"login,omitempty"`     // it asks for a first user
	Mail    bool      `json:"mail,omitempty"`      // …who signs in with the e-mail address
	Folder  bool      `json:"folder,omitempty"`    // it can live in a folder of a site
	Langs   []string  `json:"languages,omitempty"` // languages it can be set up in
	Enter   bool      `json:"enter,omitempty"`     // one click signs in
	Reset   bool      `json:"reset,omitempty"`     // the panel can set a new password
	Copies  bool      `json:"copies,omitempty"`    // it can live at another address
	Later   core.Text `json:"later,omitzero"`      // what is left to do after the installation
	Door    string    `json:"door,omitempty"`      // where its people sign in: /wp-admin
	Fixed   bool      `json:"fixed,omitempty"`     // it is a beginning for own work, so new versions are the work of its owner
	Itself  bool      `json:"itself,omitempty"`    // it brings its own page for updates, which the panel cannot press
	Through string    `json:"through,omitempty"`   // Composer, npm or pip fetch its parts, and check them in their own way

	php     core.PHP // what it asks of PHP
	web     string   // the web server that has to run it
	from    source
	arch    bool // its file is made for one kind of processor
	perPHP  bool
	perBase bool   // which version comes depends on the database of the server
	more    string // a plugin that makes it what it is
	script  string // the file it shares with another program
	start   string
	env     map[string]string
}

// What the panel can do for a program stands in its script, so the shop cannot promise more.
func init() {
	for n := range Catalog {
		a := &Catalog[n]
		text := "\n" + a.own()
		able := func(name string) bool { return strings.Contains(text, "\n"+name+"() {") }
		a.Reset, a.Copies, a.Enter, a.Itself = able("password"), able("moved"), able("login"), !a.Fixed && !able("update")
		for _, x := range [][2]string{{"composer create-project", "Composer"}, {"npm install", "npm"}, {"npx ", "npm"}, {"npm ci", "npm"}, {"pip install", "pip"}} {
			if strings.Contains(text, x[0]) {
				a.Through = x[1]
			}
		}
	}
}

// Updates tells whether the panel can bring a new version.
func (a App) Updates() bool { return !a.Fixed && !a.Itself }

func (a App) noUpdate() error {
	if a.Itself {
		return core.Conflict(core.Tf("%s has its own page for updates. Sign in there and update it.", "%s kendi güncelleme sayfasını kullanır. Oradan giriş yapıp güncelleyin.", a.Title))
	}
	return core.Conflict(core.T("This was the beginning of your own program. You update it yourself.", "Bu, kendi programınızın başlangıcıydı. Onu siz güncellersiniz."))
}

// Databases are the ones it can use.
func (a App) Databases() []string { return strings.Fields(a.DB) }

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
	{Name: "wordpress", Title: "WordPress", Group: "site", Kind: core.KindPHP, Home: "https://wordpress.org", DB: "mariadb", From: "7.4", Login: true, Folder: true, Door: "/wp-admin/", Langs: tongues, from: wordpressRelease,
		Note: core.T("Blogs, company sites and shops. The most used program for websites.", "Blog, kurumsal site ve mağaza. En çok kullanılan site programı.")},
	{Name: "joomla", Title: "Joomla", Group: "site", Kind: core.KindPHP, Home: "https://www.joomla.org", DB: "mariadb postgresql", From: "8.3", Login: true, Folder: true, Door: "/administrator/", from: github("joomla/joomla-cms", `Joomla_{v}-Stable-Full_Package\.tar\.gz`),
		Note: core.T("Sites with many pages and several editors.", "Çok sayfalı, birkaç yazarlı siteler için.")},
	{Name: "drupal", Title: "Drupal", Group: "site", Kind: core.KindPHP, Home: "https://www.drupal.org", Public: "web", DB: "mariadb postgresql", From: "8.4", Login: true, Door: "/user/login", from: packagist("drupal/recommended-project"),
		Note: core.T("Large sites with special needs.", "Özel ihtiyaçları olan büyük siteler için.")},
	{Name: "typo3", Title: "TYPO3", Group: "site", Kind: core.KindPHP, Home: "https://typo3.org", Public: "public", DB: "mariadb postgresql", From: "8.2", Login: true, Door: "/typo3/", from: typo3Release, php: core.PHP{Vars: 2000, Memory: 256, Time: 240},
		Note: core.T("Company sites in several languages, with roles for editors.", "Birkaç dilde kurumsal siteler; yazarlara ayrı yetkiler.")},
	{Name: "grav", Title: "Grav", Group: "site", Kind: core.KindPHP, Home: "https://getgrav.org", From: "8.3", Login: true, Folder: true, Door: "/admin", from: github("getgrav/grav", `grav-admin-v{v}\.zip`),
		Note: core.T("A quick site without a database. Pages are simple text files.", "Veritabanı istemeyen hızlı bir site. Sayfalar düz metin dosyalarıdır.")},
	{Name: "concrete", Title: "Concrete CMS", Group: "site", Kind: core.KindPHP, Home: "https://www.concretecms.org", DB: "mariadb", From: "8.1", Login: true, Folder: true, Door: "/login", from: github("concretecms/concretecms", `concrete-cms-{v}\.zip`), php: core.PHP{Memory: 256},
		Note: core.T("Change the page right where you see it.", "Sayfayı gördüğünüz yerde değiştirirsiniz."), Later: core.T("The first user is called admin.", "İlk kullanıcının adı admin.")},
	{Name: "backdrop", Title: "Backdrop CMS", Group: "site", Kind: core.KindPHP, Home: "https://backdropcms.org", DB: "mariadb", From: "8.0", Login: true, Folder: true, Door: "/user/login", from: github("backdrop/backdrop", `backdrop\.zip`),
		Note: core.T("Small, light sites in the manner of Drupal 7.", "Drupal 7 tarzında küçük ve hafif siteler.")},
	{Name: "textpattern", Title: "Textpattern", Group: "site", Kind: core.KindPHP, Home: "https://textpattern.com", DB: "mariadb", From: "8.0", Login: true, Folder: true, Door: "/textpattern/", from: github("textpattern/textpattern", `textpattern-{v}\.tar\.gz`),
		Note: core.T("A light writing program for articles and journals.", "Yazı ve dergiler için hafif bir yazı programı.")},
	{Name: "serendipity", Title: "Serendipity", Group: "site", Kind: core.KindPHP, Home: "https://docs.s9y.org", DB: "mariadb", From: "8.2", Login: true, Folder: true, Door: "/serendipity_admin.php", from: github("s9y/Serendipity", `serendipity-{v}\.zip`),
		Note: core.T("A blog with many plugins that installs itself quickly.", "Çok eklentili, hızlı kurulan bir blog.")},
	{Name: "ghost", Title: "Ghost", Group: "site", Kind: core.KindNode, Home: "https://ghost.org", DB: "mariadb", From: "22", To: "24", Memory: 512, Login: true, Mail: true, Door: "/ghost/", from: npm("ghost"), start: "NODE_ENV=production node node_modules/ghost/index.js",
		Note: core.T("Writing with newsletters and paying readers.", "Bülten ve ücretli okuyucu özellikli yazı sitesi.")},
	{Name: "writefreely", Title: "WriteFreely", Group: "site", Kind: core.KindOther, Home: "https://writefreely.org", Login: true, Door: "/login", from: github("writefreely/writefreely", `writefreely_{v}_linux_{arch}\.tar\.gz`), arch: true, start: "./app/writefreely -c config.ini serve",
		Note: core.T("A quiet place to write, without anything around the text.", "Metnin çevresinde hiçbir şey olmayan, sakin bir yazı yeri.")},

	{Name: "woocommerce", Title: "WooCommerce", Group: "shop", Kind: core.KindPHP, Home: "https://woocommerce.com", DB: "mariadb", From: "7.4", Login: true, Folder: true, Door: "/wp-admin/", Langs: tongues, from: wordpressRelease, script: "wordpress", more: "woocommerce", php: core.PHP{Memory: 256},
		Note: core.T("WordPress with a shop in it.", "İçinde mağaza olan WordPress.")},
	{Name: "prestashop", Title: "PrestaShop", Group: "shop", Kind: core.KindPHP, Home: "https://prestashop.com", DB: "mariadb", From: "8.1", Login: true, Mail: true, Folder: true, Langs: tongues, from: prestashopRelease, php: core.PHP{Memory: 512, Vars: 5000, Time: 300, Upload: 128},
		Note: core.T("A complete shop with stock, taxes and shipping.", "Stok, vergi ve kargo yönetimi olan eksiksiz bir mağaza.")},
	{Name: "opencart", Title: "OpenCart", Group: "shop", Kind: core.KindPHP, Home: "https://www.opencart.com", DB: "mariadb", From: "8.0", Login: true, Folder: true, from: github("opencart/opencart", `opencart-{v}\.zip`),
		Note: core.T("A light shop that is quick to learn.", "Öğrenmesi kolay, hafif bir mağaza.")},

	{Name: "phpbb", Title: "phpBB", Group: "talk", Kind: core.KindPHP, Home: "https://www.phpbb.com", DB: "mariadb postgresql", From: "8.1", Login: true, Folder: true, Door: "/ucp.php?mode=login", from: phpbbRelease, web: "apache",
		Note: core.T("The classic forum.", "Klasik forum.")},
	{Name: "mybb", Title: "MyBB", Group: "talk", Kind: core.KindPHP, Home: "https://mybb.com", DB: "mariadb", From: "8.0", Login: true, Folder: true, Door: "/admin/", from: github("mybb/mybb", `mybb_{v}\.zip`),
		Note: core.T("A forum with many themes and plugins.", "Çok sayıda teması ve eklentisi olan forum.")},
	{Name: "flarum", Title: "Flarum", Group: "talk", Kind: core.KindPHP, Home: "https://flarum.org", DB: "mariadb", From: "8.3", Login: true, Folder: true, from: github("flarum/installation-packages", `flarum-v{v}-no-public-dir-php{php}\.tar\.gz`), perPHP: true,
		Note: core.T("A modern, quick forum.", "Modern ve hızlı bir forum.")},
	{Name: "answer", Title: "Apache Answer", Group: "talk", Kind: core.KindOther, Home: "https://answer.apache.org", DB: "file mariadb postgresql", Login: true, Mail: true, Door: "/users/login", from: github("apache/answer", `apache-answer-{v}-bin-linux-{arch}\.tar\.gz`), arch: true, start: "./app/answer run -C ./data",
		Note: core.T("Questions and answers, where the best answer rises to the top.", "En iyi yanıtın üste çıktığı soru-cevap sitesi.")},

	{Name: "mediawiki", Title: "MediaWiki", Group: "wiki", Kind: core.KindPHP, Home: "https://www.mediawiki.org", DB: "mariadb", From: "8.2", Login: true, Folder: true, Door: "/index.php?title=Special:UserLogin", Langs: tongues, from: mediawikiRelease,
		Note: core.T("The program behind Wikipedia.", "Vikipedi'nin arkasındaki program.")},
	{Name: "dokuwiki", Title: "DokuWiki", Group: "wiki", Kind: core.KindPHP, Home: "https://www.dokuwiki.org", From: "8.2", Login: true, Folder: true, Door: "/doku.php?do=login", Langs: tongues, from: github("dokuwiki/dokuwiki", `dokuwiki-{v}\.tgz`),
		Note: core.T("A simple wiki without a database.", "Veritabanı istemeyen basit bir wiki.")},
	{Name: "wikijs", Title: "Wiki.js", Group: "wiki", Kind: core.KindNode, Home: "https://js.wiki", DB: "postgresql mariadb", From: "18", To: "22", Memory: 512, Login: true, Mail: true, Door: "/login", from: github("requarks/wiki", `wiki-js\.tar\.gz`, "2."), start: "cd app && exec node server",
		Note: core.T("A handsome wiki with several editors and fine rights.", "Birkaç düzenleyicisi ve ince yetkileri olan şık bir wiki.")},
	{Name: "hedgedoc", Title: "HedgeDoc", Group: "wiki", Kind: core.KindNode, Home: "https://hedgedoc.org", DB: "mariadb postgresql", From: "20", Memory: 1024, from: github("hedgedoc/hedgedoc", `hedgedoc-{v}\.tar\.gz`), Login: true, Mail: true, start: "cd app && NODE_ENV=production CMD_CONFIG_FILE=../config.json CMD_PORT=$PORT exec node app.js",
		Note: core.T("Write notes together at the same time.", "Aynı anda birlikte not yazmak için.")},
	{Name: "memos", Title: "Memos", Group: "wiki", Kind: core.KindOther, Home: "https://usememos.com", Login: true, from: github("usememos/memos", `memos_{v}_linux_{arch}\.tar\.gz`), arch: true, start: "./app/memos --addr 127.0.0.1 --port $PORT --data ./data",
		Note: core.T("Short notes, quickly written down.", "Çabucak yazılan kısa notlar.")},

	{Name: "nextcloud", Title: "Nextcloud", Group: "files", Kind: core.KindPHP, Home: "https://nextcloud.com", DB: "mariadb postgresql", From: "8.3", Memory: 512, Login: true, Door: "/index.php/login", from: nextcloudRelease, web: "apache", php: core.PHP{Memory: 512, Upload: 1024, Time: 3600},
		Note: core.T("Your own cloud for files, calendars and contacts.", "Dosya, takvim ve kişiler için kendi bulutunuz.")},
	{Name: "filebrowser", Title: "File Browser", Group: "files", Kind: core.KindOther, Home: "https://filebrowser.org", Login: true, from: github("filebrowser/filebrowser", `linux-{arch}-filebrowser\.tar\.gz`), arch: true, start: "./app/filebrowser --address 127.0.0.1 --port $PORT --database ./filebrowser.db",
		Note: core.T("Share a folder with others in the browser.", "Bir klasörü tarayıcıdan başkalarıyla paylaşın.")},
	{Name: "lychee", Title: "Lychee", Group: "files", Kind: core.KindPHP, Home: "https://lycheeorg.dev", Public: "public", DB: "mariadb postgresql", From: "8.4", Login: true, from: github("LycheeOrg/Lychee", `Lychee\.zip`), php: core.PHP{Memory: 256, Upload: 100},
		Note: core.T("Albums for your photos.", "Fotoğraflarınız için albümler.")},
	{Name: "navidrome", Title: "Navidrome", Group: "files", Kind: core.KindOther, Home: "https://www.navidrome.org", Login: true, from: github("navidrome/navidrome", `navidrome_{v}_linux_{arch}\.tar\.gz`), arch: true, start: "./app/navidrome --address 127.0.0.1 --port $PORT --datafolder ./data --musicfolder ./music",
		Note: core.T("Hear your own music everywhere.", "Kendi müziğinizi her yerde dinleyin."), Later: core.T("Put your music into the folder music.", "Müziklerinizi music klasörüne koyun.")},
	{Name: "gokapi", Title: "Gokapi", Group: "files", Kind: core.KindOther, Home: "https://github.com/Forceu/Gokapi", Login: true, Door: "/admin", from: github("Forceu/Gokapi", `gokapi-{v}_linux-{arch}\.zip`), arch: true, start: "GOKAPI_CONFIG_DIR=./config GOKAPI_DATA_DIR=./data ./app/gokapi",
		Note: core.T("Send large files with a link that ends by itself.", "Büyük dosyaları, süresi kendiliğinden dolan bir bağlantıyla gönderin.")},
	{Name: "cloudreve", Title: "Cloudreve", Group: "files", Kind: core.KindOther, Home: "https://cloudreve.org", Login: true, Mail: true, from: github("cloudreve/cloudreve", `cloudreve_{v}_linux_{arch}\.tar\.gz`), arch: true, start: "./app/cloudreve server -c data/conf.ini",
		Note: core.T("A file cloud for several people.", "Birkaç kişilik dosya bulutu.")},

	{Name: "moodle", Title: "Moodle", Group: "learn", Kind: core.KindPHP, Home: "https://moodle.org", Public: "public", DB: "mariadb postgresql", From: "8.3", Memory: 512, Login: true, Door: "/login/index.php", Langs: []string{"en"}, from: moodleRelease, perPHP: true, perBase: true, web: "apache", php: core.PHP{Vars: 5000, Memory: 256, Upload: 256, Time: 300},
		Note: core.T("Courses, exercises and marks for schools.", "Okullar için ders, ödev ve not sistemi.")},
	{Name: "chamilo", Title: "Chamilo", Group: "learn", Kind: core.KindPHP, Home: "https://chamilo.org", Public: "public", DB: "mariadb", From: "8.3", Memory: 512, Login: true, from: github("chamilo/chamilo-lms", `chamilo-{v}\.zip`), php: core.PHP{Vars: 5000, Memory: 256, Upload: 256, Time: 300},
		Note: core.T("Online lessons that are easy to set up.", "Kurması kolay çevrim içi dersler.")},
	{Name: "omeka", Title: "Omeka S", Group: "learn", Kind: core.KindPHP, Home: "https://omeka.org/s/", DB: "mariadb", From: "8.1", Login: true, Mail: true, Folder: true, Door: "/admin", from: github("omeka/omeka-s", `omeka-s-{v}\.zip`),
		Note: core.T("Exhibitions for museums, archives and libraries.", "Müze, arşiv ve kütüphaneler için sergiler.")},

	{Name: "osticket", Title: "osTicket", Group: "work", Kind: core.KindPHP, Home: "https://osticket.com", DB: "mariadb", From: "8.2", To: "8.4", Login: true, Folder: true, Door: "/scp/", from: github("osTicket/osTicket", `osTicket-v{v}\.zip`), web: "apache",
		Note: core.T("Questions of customers become tickets nobody forgets.", "Müşteri soruları, unutulmayan destek kayıtlarına dönüşür.")},
	{Name: "espocrm", Title: "EspoCRM", Group: "work", Kind: core.KindPHP, Home: "https://www.espocrm.com", Public: "public", DB: "mariadb postgresql", From: "8.3", Login: true, from: github("espocrm/espocrm", `EspoCRM-{v}\.zip`), web: "apache", php: core.PHP{Memory: 256, Upload: 50, Time: 180},
		Note: core.T("Customers, offers and appointments in one place.", "Müşteriler, teklifler ve randevular tek yerde.")},
	{Name: "suitecrm", Title: "SuiteCRM", Group: "work", Kind: core.KindPHP, Home: "https://suitecrm.com", Public: "public", DB: "mariadb", From: "8.2", Memory: 512, Login: true, from: github("salesagility/SuiteCRM-Core", `SuiteCRM-{v}\.zip`), web: "apache", php: core.PHP{Memory: 512, Upload: 50, Time: 300},
		Note: core.T("A large customer system for sales and service.", "Satış ve servis için büyük bir müşteri sistemi.")},
	{Name: "glpi", Title: "GLPI", Group: "work", Kind: core.KindPHP, Home: "https://glpi-project.org", Public: "public", DB: "mariadb", From: "8.2", Login: true, from: github("glpi-project/glpi", `glpi-{v}\.tgz`), php: core.PHP{Memory: 256},
		Note: core.T("Which computer is where, and who needs help with it.", "Hangi bilgisayar nerede, kim yardım istiyor.")},
	{Name: "leantime", Title: "Leantime", Group: "work", Kind: core.KindPHP, Home: "https://leantime.io", Public: "public", DB: "mariadb", From: "8.2", Login: true, Mail: true, from: github("Leantime/leantime", `Leantime-v{v}\.tar\.gz`), php: core.PHP{Memory: 256},
		Note: core.T("Projects and tasks, made for people who are not project managers.", "Proje yöneticisi olmayanlar için proje ve görevler.")},
	{Name: "vikunja", Title: "Vikunja", Group: "work", Kind: core.KindOther, Home: "https://vikunja.io", Login: true, from: github("go-vikunja/vikunja", `vikunja-v{v}-linux-{arch}-full\.zip`), arch: true, start: "./app/vikunja web",
		Note: core.T("Lists and tasks, alone or with others.", "Tek başına ya da birlikte listeler ve görevler.")},

	{Name: "matomo", Title: "Matomo", Group: "numbers", Kind: core.KindPHP, Home: "https://matomo.org", DB: "mariadb", From: "8.1", Memory: 256, Login: true, Folder: true, from: github("matomo-org/matomo", `matomo-{v}\.tar\.gz`), php: core.PHP{Memory: 256},
		Note: core.T("Who visits your sites, without giving it to others.", "Sitelerinizi kimler ziyaret ediyor; bilgi başkasına gitmeden.")},
	{Name: "goatcounter", Title: "GoatCounter", Group: "numbers", Kind: core.KindOther, Home: "https://www.goatcounter.com", Login: true, Mail: true, from: github("arp242/goatcounter", `goatcounter-v{v}-linux-{arch}\.gz`), arch: true, start: "./app/program serve -listen 127.0.0.1:$PORT -tls http -db sqlite+./data/goatcounter.sqlite3",
		Note: core.T("Simple counts of visits, without cookies.", "Çerezsiz, sade ziyaret sayacı.")},
	{Name: "wakapi", Title: "Wakapi", Group: "numbers", Kind: core.KindOther, Home: "https://wakapi.dev", Login: true, from: github("muety/wakapi", `wakapi_linux_{arch}\.zip`), arch: true, start: "./app/wakapi -config config.yml",
		Note: core.T("How long you wrote programs, and in which language.", "Ne kadar süre, hangi dilde kod yazdığınız.")},
	{Name: "firefly", Title: "Firefly III", Group: "numbers", Kind: core.KindPHP, Home: "https://www.firefly-iii.org", Public: "public", DB: "mariadb postgresql", From: "8.4", Login: true, Mail: true, from: github("firefly-iii/firefly-iii", `FireflyIII-v{v}\.tar\.gz`), php: core.PHP{Memory: 256},
		Note: core.T("Where your money comes from and where it goes.", "Paranız nereden geliyor, nereye gidiyor.")},
	{Name: "invoiceshelf", Title: "InvoiceShelf", Group: "numbers", Kind: core.KindPHP, Home: "https://invoiceshelf.com", Public: "public", DB: "mariadb", From: "8.4", from: github("InvoiceShelf/InvoiceShelf", `InvoiceShelf\.zip`), php: core.PHP{Memory: 256},
		Note: core.T("Write invoices and offers, and keep an eye on payments.", "Fatura ve teklif yazın, ödemeleri izleyin.")},
	{Name: "invoiceninja", Title: "Invoice Ninja", Group: "numbers", Kind: core.KindPHP, Home: "https://invoiceninja.com", Public: "public", DB: "mariadb", From: "8.2", Memory: 512, Login: true, Mail: true, from: github("invoiceninja/invoiceninja", `invoiceninja\.tar\.gz`), php: core.PHP{Memory: 512, Time: 300},
		Note: core.T("Invoices, offers and working hours for small companies.", "Küçük işletmeler için fatura, teklif ve çalışma saatleri.")},
	{Name: "actual", Title: "Actual Budget", Group: "numbers", Kind: core.KindNode, Home: "https://actualbudget.org", From: "22", Login: true, from: npm("@actual-app/sync-server"), start: "ACTUAL_HOSTNAME=127.0.0.1 ACTUAL_PORT=$PORT ACTUAL_DATA_DIR=./data npx actual-server",
		Note: core.T("A household budget by the envelope method.", "Zarf yöntemiyle ev bütçesi.")},

	{Name: "n8n", Title: "n8n", Group: "auto", Kind: core.KindNode, Home: "https://n8n.io", From: "24", Memory: 1024, Login: true, Mail: true, from: npm("n8n"), start: "N8N_PORT=$PORT N8N_LISTEN_ADDRESS=127.0.0.1 npx n8n start", env: map[string]string{"N8N_DIAGNOSTICS_ENABLED": "false", "N8N_PROXY_HOPS": "1", "WEBHOOK_URL": "$URL/", "N8N_EDITOR_BASE_URL": "$URL/", "N8N_USER_FOLDER": "./data"},
		Note: core.T("Connects services with each other without programming.", "Servisleri programlama bilmeden birbirine bağlar.")},
	{Name: "nodered", Title: "Node-RED", Group: "auto", Kind: core.KindNode, Home: "https://nodered.org", From: "22", Login: true, Door: "/", from: npm("node-red"), start: "npx node-red --userDir ./data --port $PORT",
		Note: core.T("Connect devices and services by drawing lines.", "Cihazları ve servisleri çizgi çekerek bağlayın.")},
	{Name: "ntfy", Title: "ntfy", Group: "auto", Kind: core.KindOther, Home: "https://ntfy.sh", Login: true, Door: "/login", from: github("binwiederhier/ntfy", `ntfy_{v}_linux_{arch}\.tar\.gz`), arch: true, start: "./app/ntfy serve --config server.yml --listen-http 127.0.0.1:$PORT",
		Note: core.T("Your programs send messages to your phone.", "Programlarınız telefonunuza bildirim gönderir.")},
	{Name: "gotify", Title: "Gotify", Group: "auto", Kind: core.KindOther, Home: "https://gotify.net", Login: true, from: github("gotify/server", `gotify-linux-{arch}\.zip`), arch: true, start: "./app/gotify serve",
		Note: core.T("A small server for messages of your own programs.", "Kendi programlarınızın bildirimleri için küçük bir sunucu.")},
	{Name: "semaphore", Title: "Semaphore UI", Group: "auto", Kind: core.KindOther, Home: "https://semaphoreui.com", Login: true, from: github("semaphoreui/semaphore", `semaphore_{v}_linux_{arch}\.tar\.gz`), arch: true, start: "./app/semaphore server --config config.json",
		Note: core.T("Run Ansible and scripts for servers with a press.", "Sunucular için Ansible ve betikleri tek dokunuşla çalıştırın.")},
	{Name: "miniflux", Title: "Miniflux", Group: "auto", Kind: core.KindOther, Home: "https://miniflux.app", DB: "postgresql", Login: true, from: github("miniflux/v2", `miniflux-linux-{arch}`), arch: true, start: "./app/program -config-file miniflux.conf",
		Note: core.T("Read the news of all your sites in one place.", "Bütün sitelerin haberlerini tek yerde okuyun.")},
	{Name: "wallabag", Title: "wallabag", Group: "auto", Kind: core.KindPHP, Home: "https://wallabag.org", Public: "web", DB: "mariadb", From: "8.1", To: "8.4", Login: true, from: github("wallabag/wallabag", `wallabag-{v}\.tar\.gz`),
		Note: core.T("Keep articles from the web to read them later.", "Web'deki yazıları sonra okumak için saklayın.")},
	{Name: "shiori", Title: "Shiori", Group: "auto", Kind: core.KindOther, Home: "https://github.com/go-shiori/shiori", from: github("go-shiori/shiori", `shiori_Linux_{arch}_{v}\.tar\.gz`), arch: true, Login: true, start: "SHIORI_DIR=./data ./app/shiori server --address 127.0.0.1 --port $PORT",
		Note: core.T("Your bookmarks, with a copy of every page.", "Her sayfanın kopyasıyla yer imleriniz.")},
	{Name: "changedetection", Title: "changedetection.io", Group: "auto", Kind: core.KindPython, Home: "https://changedetection.io", From: "3.11", Login: true, Door: "/login", from: pypi("changedetection.io"), start: "set -a; . ./app.env; exec changedetection.io -C -d ./data -h 127.0.0.1 -p $PORT",
		Note: core.T("Tells you when a page on the web changes.", "Web'deki bir sayfa değişince haber verir.")},

	{Name: "roundcube", Title: "Webmail (Roundcube)", Group: "tool", Kind: core.KindPHP, Home: "https://roundcube.net", Public: "public_html", DB: "mariadb postgresql", From: "8.1", from: github("roundcube/roundcubemail", `roundcubemail-{v}-complete\.tar\.gz`),
		Note: core.T("Read and write mail in the browser, with the mailboxes of this server.", "Bu sunucudaki posta kutularını tarayıcıdan okuyup yazın.")},
	{Name: "phpmyadmin", Title: "phpMyAdmin", Group: "tool", Kind: core.KindPHP, Home: "https://www.phpmyadmin.net", From: "7.4", Folder: true, from: phpmyadminRelease, php: core.PHP{Upload: 256},
		Note: core.T("The well-known page for MariaDB and MySQL databases.", "MariaDB ve MySQL veritabanları için bilinen sayfa.")},
	{Name: "adminer", Title: "Adminer", Group: "tool", Kind: core.KindPHP, Home: "https://www.adminer.org", From: "7.4", Folder: true, from: github("vrana/adminer", `adminer-{v}\.php`), php: core.PHP{Upload: 256},
		Note: core.T("A single small page for MariaDB and PostgreSQL.", "MariaDB ve PostgreSQL için tek, küçük bir sayfa.")},
	{Name: "gitea", Title: "Gitea", Group: "tool", Kind: core.KindOther, Home: "https://about.gitea.com", DB: "file mariadb postgresql", Memory: 256, Login: true, Door: "/user/login", from: github("go-gitea/gitea", `gitea-{v}-linux-{arch}\.xz`), arch: true, start: "./app/program web --config app.ini",
		Note: core.T("Your own GitHub for the code of your team.", "Ekibinizin kodu için kendi GitHub'ınız.")},
	{Name: "radicale", Title: "Radicale", Group: "tool", Kind: core.KindPython, Home: "https://radicale.org", From: "3.10", Login: true, from: pypi("radicale"), start: "python -m radicale --config radicale.conf --server-hosts 127.0.0.1:$PORT",
		Note: core.T("Calendars and address books for phone and computer.", "Telefon ve bilgisayar için takvim ve adres defteri.")},
	{Name: "jupyterlab", Title: "JupyterLab", Group: "tool", Kind: core.KindPython, Home: "https://jupyter.org", From: "3.10", Memory: 512, Login: true, from: pypi("jupyterlab"), start: "jupyter lab --config jupyter.py --port $PORT",
		Note: core.T("Python in the browser, for data and lessons.", "Veri ve dersler için tarayıcıda Python.")},

	{Name: "laravel", Title: "Laravel", Group: "code", Kind: core.KindPHP, Home: "https://laravel.com", Public: "public", DB: "mariadb postgresql", From: "8.3", Fixed: true, from: packagist("laravel/laravel"),
		Note: core.T("A framework for own PHP programs.", "Kendi PHP programlarınız için bir çatı.")},
	{Name: "nextjs", Title: "Next.js", Group: "code", Kind: core.KindNode, Home: "https://nextjs.org", From: "20", Memory: 1024, Fixed: true, from: npm("create-next-app"), start: "npx next start -H 127.0.0.1 -p $PORT",
		Note: core.T("A React app that also runs on the server.", "Sunucuda da çalışan bir React uygulaması.")},
	{Name: "django", Title: "Django", Group: "code", Kind: core.KindPython, Home: "https://www.djangoproject.com", From: "3.12", Login: true, Fixed: true, Door: "/admin/", from: pypi("django"), start: "gunicorn --bind 127.0.0.1:$PORT --workers 2 website.wsgi",
		Note: core.T("A framework for own Python programs.", "Kendi Python programlarınız için bir çatı.")},
	{Name: "wagtail", Title: "Wagtail", Group: "code", Kind: core.KindPython, Home: "https://wagtail.org", From: "3.12", Login: true, Fixed: true, Door: "/admin/", from: pypi("wagtail"), start: "gunicorn --bind 127.0.0.1:$PORT --workers 2 website.wsgi", script: "django",
		Note: core.T("A site with pages to edit, written in Python.", "Python ile yazılmış, sayfaları düzenlenebilen bir site.")},
	{Name: "fastapi", Title: "FastAPI", Group: "code", Kind: core.KindPython, Home: "https://fastapi.tiangolo.com", From: "3.10", Fixed: true, from: pypi("fastapi"), start: "uvicorn main:app --host 127.0.0.1 --port $PORT --proxy-headers",
		Note: core.T("Interfaces for programs, written in Python.", "Python ile yazılan program arayüzleri (API).")},
	{Name: "flask", Title: "Flask", Group: "code", Kind: core.KindPython, Home: "https://flask.palletsprojects.com", From: "3.9", Fixed: true, from: pypi("flask"), start: "gunicorn --bind 127.0.0.1:$PORT --workers 2 main:app", script: "fastapi",
		Note: core.T("A small beginning for own Python sites.", "Kendi Python siteleriniz için küçük bir başlangıç.")},
	{Name: "pocketbase", Title: "PocketBase", Group: "code", Kind: core.KindOther, Home: "https://pocketbase.io", Login: true, Mail: true, Door: "/_/", from: github("pocketbase/pocketbase", `pocketbase_{v}_linux_{arch}\.zip`), arch: true, start: "./app/pocketbase serve --http 127.0.0.1:$PORT --dir ./data --publicDir ./public --hooksDir ./hooks --migrationsDir ./migrations",
		Note: core.T("Database, users and files for your own app, in one program.", "Kendi uygulamanız için veritabanı, kullanıcı ve dosyalar tek programda.")},
	{Name: "directus", Title: "Directus", Group: "code", Kind: core.KindNode, Home: "https://directus.io", DB: "mariadb postgresql", From: "22", Memory: 512, Login: true, Mail: true, Door: "/admin", from: npm("directus"), start: "npx directus start",
		Note: core.T("A comfortable desk for the content in a database.", "Veritabanındaki içerik için rahat bir masa.")},
	{Name: "nocodb", Title: "NocoDB", Group: "code", Kind: core.KindNode, Home: "https://nocodb.com", From: "22", Memory: 512, Login: true, Mail: true, Door: "/dashboard", from: npm("nocodb"), start: "set -a; . ./app/.env; NC_TOOL_DIR=./data exec node app/index.js",
		Note: core.T("Tables like in a spreadsheet, for several people at once.", "Birkaç kişinin aynı anda çalıştığı, tablo benzeri veritabanı.")},
	{Name: "datasette", Title: "Datasette", Group: "code", Kind: core.KindPython, Home: "https://datasette.io", From: "3.10", from: pypi("datasette"), start: "datasette serve ./data/*.db --host 127.0.0.1 --port $PORT --setting force_https_urls 1",
		Note: core.T("Show tables on the web and let people search them.", "Tabloları web'de gösterin, herkes arasın.")},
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

// own is the script of a program without the part all of them share.
func (a *App) own() string {
	name := a.script
	if name == "" {
		name = a.Name
	}
	body, _ := scripts.ReadFile("apps/" + name + ".sh")
	return string(body)
}

func (a *App) source() string {
	head, _ := scripts.ReadFile("apps/_head.sh")
	return string(head) + "MAILER='/usr/local/bin/" + brand.Bin + " sendmail'\nPACKAGE=" + a.Name + "\nSTART=" + map[bool]string{true: "wagtail", false: "django-admin"}[a.Name == "wagtail"] + "\n" + a.own()
}
