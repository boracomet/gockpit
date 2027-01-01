package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
)

// Software is one program the panel can install.
type Software struct {
	Name      string    `json:"name"`  // php-8.3
	Group     string    `json:"group"` // php, node, python, database …
	Title     string    `json:"title"`
	Note      core.Text `json:"note"`
	Installed bool      `json:"installed"`
	IonCube   bool      `json:"ioncube,omitempty"`
	Old       bool      `json:"old,omitempty"` // gets no security updates from its makers
	Version   string    `json:"version,omitempty"`
	Why       core.Text `json:"why"`                 // why it cannot be installed on this server, empty when it can
	Removable bool      `json:"removable,omitempty"` // the panel can take it away again
}

// notEverywhere are programs that some versions of the supported systems do not have.
var notEverywhere = map[string]string{"waf": "libnginx-mod-http-modsecurity"}

// asked are answers of apt-cache. Each takes half a second, so they are kept until the lists or the programs change.
var asked struct {
	sync.Mutex
	when string
	said map[string]string
}

func aptCache(ctx context.Context, args ...string) (string, error) {
	when := ""
	for _, f := range []string{"/var/lib/apt/lists", "/var/lib/dpkg/status", "/etc/apt/sources.list.d", "/etc/apt/preferences.d"} {
		if st, err := os.Stat(f); err == nil {
			when += st.ModTime().String()
		}
	}
	asked.Lock()
	defer asked.Unlock()
	if asked.when != when {
		asked.when, asked.said = when, map[string]string{}
	}
	key := strings.Join(args, " ")
	if s, ok := asked.said[key]; ok {
		return s, nil
	}
	s, err := output(ctx, "env", append([]string{"LC_ALL=C", "apt-cache"}, args...)...)
	if err == nil {
		asked.said[key] = s
	}
	return s, err
}

func missing(ctx context.Context, name string) bool {
	p, ok := notEverywhere[name]
	if !ok {
		return false
	}
	s, err := aptCache(ctx, "policy", p)
	return err == nil && (!strings.Contains(s, "Candidate: ") || strings.Contains(s, "Candidate: (none)"))
}

type packet struct {
	name, group, title string
	note               core.Text
	packages           []string
	program            string // it is installed when this file exists
	after              func(e *Engine, ctx context.Context, log func(string)) error
}

var packets = []packet{
	{"mariadb", "database", "MariaDB", core.T("The database WordPress and most PHP programs use. Works like MySQL.", "WordPress ve çoğu PHP programının kullandığı veritabanı. MySQL ile uyumludur."), []string{"mariadb-server"}, "/usr/sbin/mariadbd", (*Engine).afterMariaDB},
	{"postgresql", "database", "PostgreSQL", core.T("A strong database, often used with Node.js and Python.", "Node.js ve Python ile sık kullanılan güçlü bir veritabanı."), []string{"postgresql"}, "/usr/bin/psql", starts("postgresql")},
	{"mysql", "database", "MySQL", mysqlNote(), nil, ownBin("mysql", "mysqld"), installMaker("mysql")},
	{"mongodb", "database", "MongoDB", mongoNote(), nil, ownBin("mongodb", "mongod"), installMaker("mongodb")},
	{"redis", "database", "Redis", core.T("Keeps often used data in memory, so sites answer faster.", "Sık kullanılan verileri bellekte tutar, siteler daha hızlı yanıt verir."), []string{"redis-server"}, "/usr/bin/redis-server", starts("redis-server")},
	{"memcached", "database", "Memcached", core.T("A simple memory cache for PHP programs.", "PHP programları için basit bir bellek önbelleği."), []string{"memcached"}, "/usr/bin/memcached", starts("memcached")},
	{"phpmyadmin", "tools", "phpMyAdmin", core.T("Known from most hosting providers, for MariaDB and MySQL.", "Çoğu hosting firmasından tanıdık, MariaDB ve MySQL için."), nil, ownDir("phpmyadmin") + "/current/index.php", installMaker("phpmyadmin")},
	{"adminer", "tools", "Adminer", core.T("Small and quick. Opens every kind of database; for MongoDB its maker still calls it a trial.", "Küçük ve hızlı. Her tür veritabanını açar; MongoDB desteğine yayıncısı hâlâ deneme diyor."), nil, ownDir("adminer") + "/current/index.php", installMaker("adminer")},
	{"apache", "web", "Apache", core.T("For sites that need .htaccess files. Each site gets its own Apache behind Nginx.", ".htaccess dosyası gereken siteler için. Her site, Nginx'in arkasında kendi Apache'sini alır."), []string{"apache2"}, "/usr/sbin/apache2", func(_ *Engine, ctx context.Context, _ func(string)) error {
		return systemctl(ctx, "disable", "--now", "apache2.service")
	}},
	{"openlitespeed", "web", "OpenLiteSpeed", core.T("A fast web server with a cache for WordPress. Works behind Nginx or alone.", "WordPress için önbelleği olan hızlı bir web sunucusu. Nginx'in arkasında ya da tek başına çalışır."), []string{"openlitespeed"}, lsRoot + "/bin/openlitespeed", (*Engine).afterOpenLiteSpeed},
	{"waf", "web", "ModSecurity", core.T("Stops known attacks on sites before they reach the program (OWASP rules).", "Sitelere yönelik bilinen saldırıları programa ulaşmadan durdurur (OWASP kuralları)."), []string{"libnginx-mod-http-modsecurity", "modsecurity-crs"}, "/usr/share/modsecurity-crs", (*Engine).afterWAF},
	{"pictures", "web", "WebP, AVIF", core.T("Makes WebP and AVIF copies of the pictures of a site, for the switch on its Speed page. Needs about 250 MB of disk.", "Bir sitenin resimlerinden WebP ve AVIF kopyalar hazırlar; Hız sayfasındaki seçenek için. Yaklaşık 250 MB disk kaplar."), []string{"webp", "libavif-bin"}, pictures.Encoders["webp"], nil},
	{"mail", "mail", "E-mail", core.T("Mailboxes for your domains, with a spam filter (Postfix, Dovecot, Rspamd).", "Alan adlarınız için posta kutuları ve spam filtresi (Postfix, Dovecot, Rspamd)."), []string{"postfix", "dovecot-imapd", "dovecot-pop3d", "dovecot-lmtpd", "dovecot-sieve", "dovecot-managesieved", "rspamd", "redis-server", "libsasl2-modules"}, "/usr/bin/rspamd", (*Engine).afterMail},
	{"webmail", "mail", "Webmail", core.T("Mail in the browser for every mailbox, and settings that phones and mail programs find by themselves.", "Her posta kutusu için tarayıcıda posta; telefon ve posta programlarının kendiliğinden bulduğu ayarlar."), nil, "/etc/systemd/system/" + doorWeb, (*Engine).openDoor},
	{"dns", "dns", "DNS", core.T("Lets this server answer for your domains itself (BIND).", "Bu sunucunun alan adlarınız için kendisinin yanıt vermesini sağlar (BIND)."), []string{"bind9", "bind9-dnsutils"}, "/usr/sbin/named", (*Engine).afterDNS},
	{"ftp", "access", "FTP", core.T("For old programs that cannot do SFTP. Encrypted when the program can.", "SFTP bilmeyen eski programlar için. Program destekliyorsa şifreli çalışır."), []string{"pure-ftpd"}, "/usr/sbin/pure-ftpd", (*Engine).afterFTP},
	{"cloudflared", "access", "Cloudflare Tunnel", core.T("Gives sites a test address, and leads visitors to a server without open ports.", "Sitelere test adresi verir, açık portu olmayan sunucuya ziyaretçi getirir."), []string{"cloudflared"}, cloudflared, (*Engine).afterCloudflared},
	{"clamav", "other", "ClamAV", core.T("Looks for viruses in the files of the websites. Needs about 1.3 GB of free memory while it runs, and nothing in between.", "Web sitelerinin dosyalarında virüs arar. Çalışırken yaklaşık 1,3 GB boş bellek ister, arada hiçbir şey."), []string{"clamav", "clamav-freshclam"}, clamscan, afterClamAV},
	{"golang", "other", "Go", core.T("To build and run Go programs.", "Go programlarını derlemek ve çalıştırmak için."), []string{"golang-go"}, "/usr/bin/go", nil},
	{"ruby", "other", "Ruby", core.T("For Ruby on Rails and other Ruby programs.", "Ruby on Rails ve diğer Ruby programları için."), []string{"ruby-full", "bundler", "build-essential", "libyaml-dev"}, "/usr/bin/ruby", nil},
	{"java", "other", "Java", core.T("For Java programs such as Spring Boot.", "Spring Boot gibi Java programları için."), []string{"default-jre-headless"}, "/usr/bin/java", nil},
}

// starts turns a service on. Some systems install one without starting it.
func starts(unit string) func(*Engine, context.Context, func(string)) error {
	return func(_ *Engine, ctx context.Context, _ func(string)) error {
		return systemctl(ctx, "enable", "--now", unit+".service")
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

var rePHP = regexp.MustCompile(`^php([0-9]+\.[0-9]+)-fpm`)

func software(ctx context.Context) []Software {
	out := []Software{}
	seen := []string{}
	list, _ := aptCache(ctx, "search", "--names-only", `^php[0-9]+\.[0-9]+-fpm$`)
	for l := range strings.Lines(list) {
		if m := rePHP.FindStringSubmatch(l); m != nil && !slices.Contains(seen, m[1]) {
			seen = append(seen, m[1])
		}
	}
	files, _ := filepath.Glob("/usr/sbin/php-fpm*")
	for _, f := range files {
		if v := strings.TrimPrefix(filepath.Base(f), "php-fpm"); core.VersionNumber(v) == nil && !slices.Contains(seen, v) {
			seen = append(seen, v)
		}
	}
	slices.SortFunc(seen, func(a, b string) int { return newer(b, a) })
	for _, v := range seen {
		out = append(out, Software{Name: "php-" + v, Group: "php", Title: "PHP " + v, Installed: exists("/usr/sbin/php-fpm" + v), IonCube: core.IonCube(v), Old: core.PHPOld(v, time.Now())})
	}
	for _, v := range nodeVersions(ctx) {
		out = append(out, Software{Name: "node-" + v.major, Group: "node", Title: "Node.js " + v.major, Installed: exists(nodeDir(v.major)), Old: v.old})
	}
	for _, v := range pythonVersions(ctx) {
		out = append(out, Software{Name: "python-" + v, Group: "python", Title: "Python " + v, Installed: pythonBin(v) != "", Old: newer(v, "3.11") < 0})
	}
	for _, p := range packets {
		one := Software{Name: p.name, Group: p.group, Title: p.title, Note: p.note, Installed: exists(p.program)}
		if p.name == "webmail" && cubeVersion() == "" {
			one.Installed = false // its door is there, but the program itself did not come; installing again brings it
		}
		if m, ok := makers[p.name]; ok {
			if one.Version, one.Removable = ownVersion(p.name), one.Installed; !one.Installed {
				one.Why = m.why()
			}
		} else if !one.Installed && missing(ctx, p.name) {
			one.Why = core.T("This version of the system does not have it.", "Sistemin bu sürümünde yok.")
		}
		out = append(out, one)
	}
	return out
}

func newer(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		m, n := 0, 0
		if i < len(x) {
			m, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			return m - n
		}
	}
	return 0
}

func (e *Engine) aptGet(ctx context.Context, log func(string), args ...string) error {
	e.apt.Lock()
	defer e.apt.Unlock()
	base := []string{"-y", "-q", "-o", "DPkg::Lock::Timeout=300", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}
	err := cmd{name: "apt-get", args: append(base, args...), log: log}.run(ctx)
	if err != nil {
		return &core.Error{Status: 502, Code: "apt", Msg: core.T("The programs could not be installed. The log shows why.", "Programlar kurulamadı. Nedeni günlükte yazıyor.")}
	}
	return nil
}

// setup turns a fresh Debian or Ubuntu into a web server.
func (e *Engine) setup(ctx context.Context, log func(string)) error {
	os := osRelease()
	if os["ID"] != "debian" && os["ID"] != "ubuntu" {
		return core.Conflict(core.Tf("%s is not supported yet. Use Debian 12 or newer, or Ubuntu 22.04 or newer.", "%s henüz desteklenmiyor. Debian 12 ve üstü ya da Ubuntu 22.04 ve üstü kullanın.", os["PRETTY_NAME"]))
	}
	log("› package lists")
	if err := e.aptGet(ctx, nil, "update"); err != nil {
		return err
	}
	pkgs := []string{"nginx", "nftables", "ca-certificates", "curl", "gnupg", "git", "zip", "unzip", "rsync", "tar", "xz-utils", "zstd", "openssl", "logrotate", "quota", "openssh-server", "openssh-client"}
	if os["ID"] == "ubuntu" {
		pkgs = append(pkgs, "software-properties-common")
	}
	if err := e.aptGet(ctx, log, append([]string{"install", "--no-install-recommends"}, pkgs...)...); err != nil {
		return err
	}
	if err := phpSource(ctx, os, log); err != nil {
		return err
	}
	if err := e.aptGet(ctx, nil, "update"); err != nil {
		return err
	}
	if err := baseFiles(ctx); err != nil {
		return err
	}
	// The guard looked for the firewall when the engine started, and on an empty server it was not there yet.
	if err := e.raiseWall(ctx); err != nil {
		return err
	}
	// A server that nobody looks after stays safe this way. The page of the updates turns it off.
	if !exists(autoFile) {
		log("› security updates")
		if err := e.autoUpdates(ctx, true, log); err != nil {
			return err
		}
	}
	log("› ready")
	return nil
}

// phpSource adds the well-known repository of Ondřej Surý, who also makes the PHP packages of Debian itself.
func phpSource(ctx context.Context, os map[string]string, log func(string)) error {
	if os["ID"] == "ubuntu" {
		return cmd{name: "add-apt-repository", args: []string{"-y", "ppa:ondrej/php"}, log: log}.run(ctx)
	}
	key, err := fetch(ctx, "https://packages.sury.org/php/apt.gpg", 1<<20)
	if err != nil {
		return err
	}
	ring := "/usr/share/keyrings/" + brand.Bin + "-php.gpg"
	if _, err := write(ring, string(key), 0o644); err != nil {
		return err
	}
	_, err = write("/etc/apt/sources.list.d/"+brand.Bin+"-php.list", "deb [signed-by="+ring+"] https://packages.sury.org/php/ "+os["VERSION_CODENAME"]+" main\n", 0o644)
	return err
}

// writePages puts the pages of the panel itself (paused, nothing here, not open to you) where the web servers find them.
func writePages() error {
	for name, page := range pages {
		if _, err := write(filepath.Join(brand.Etc, "pages", name), page, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func baseFiles(ctx context.Context) error {
	for dir, mode := range map[string]os.FileMode{brand.Etc: 0o755, brand.Etc + "/nginx": 0o700, brand.Etc + "/sites": 0o755, brand.Etc + "/certs": 0o700, brand.Etc + "/keys": 0o755, brand.Etc + "/pages": 0o755, brand.Log: 0o755, acmeDir: 0o755, brand.Opt: 0o755, brand.Backups: 0o700, "/var/cache/" + brand.Bin: 0o755} {
		if err := os.MkdirAll(dir, mode); err != nil {
			return err
		}
		if err := os.Chmod(dir, mode); err != nil {
			return err
		}
	}
	// It answers for all names nobody has, and so does the panel. A site somebody wrote into it stays when both can stand beside each other.
	text, _ := oldText("/etc/nginx/sites-available/default")
	if to, err := os.Readlink("/etc/nginx/sites-enabled/default"); err == nil && strings.HasSuffix(to, "sites-available/default") && (strings.Contains(text, "default_server") || !core.OldNamed(text)) {
		if err := drop("/etc/nginx/sites-enabled/default"); err != nil {
			return err
		}
	}
	if err := certFor(0, []string{"localhost"}); err != nil {
		return err
	}
	if err := writePages(); err != nil {
		return err
	}
	if err := nginxMain(&steps{changed: map[string]bool{}}); err != nil {
		return err
	}
	if _, err := write("/etc/logrotate.d/"+brand.Bin, brand.Log+"/*/*.log {\n\tdaily\n\trotate 30\n\tcompress\n\tdelaycompress\n\tmissingok\n\tnotifempty\n\tcopytruncate\n\tsu root root\n}\n", 0o644); err != nil {
		return err
	}
	changed, err := write("/etc/ssh/sshd_config.d/"+brand.Bin+".conf", strings.ReplaceAll(sshdConf, "gockpit", brand.Bin), 0o644)
	if err != nil {
		return err
	}
	if changed {
		err := sshdReady()
		if err == nil {
			err = run(ctx, "sshd", "-t")
		}
		if err != nil {
			_ = drop("/etc/ssh/sshd_config.d/" + brand.Bin + ".conf")
			return err
		}
		_ = systemctl(ctx, "reload", "ssh.service")
	}
	if err := run(ctx, "nginx", "-t"); err != nil {
		return err
	}
	if front() != "nginx" {
		return nil
	}
	if err := systemctl(ctx, "enable", "nginx.service"); err != nil {
		return err
	}
	return systemctl(ctx, "restart", "nginx.service")
}

// sshdReady makes the empty folder sshd wants even for looking at its own settings. Where systemd starts it only when
// somebody knocks, as on Ubuntu 24.04, the folder is missing until the first visit.
func sshdReady() error { return os.MkdirAll("/run/sshd", 0o755) }

const sshdConf = `# Customers without a command line see only their own files.
Match Group gockpit-sftp
	ChrootDirectory %h
	ForceCommand internal-sftp -u 0022
	AuthorizedKeysFile /etc/gockpit/keys/%u
	PasswordAuthentication yes
	AllowTcpForwarding no
	AllowAgentForwarding no
	X11Forwarding no
	PermitTunnel no
Match Group gockpit-shell
	AuthorizedKeysFile /etc/gockpit/keys/%u
	PasswordAuthentication yes
	AllowTcpForwarding no
	X11Forwarding no
	PermitTunnel no
Match all
`

func (e *Engine) install(ctx context.Context, name string, log func(string)) error {
	kind, version, versioned := strings.Cut(name, "-")
	if versioned {
		if err := core.VersionNumber(version); err != nil {
			return err
		}
		switch kind {
		case "php":
			return e.installPHP(ctx, version, log)
		case "node":
			return installNode(ctx, version, log)
		case "python":
			return installPython(ctx, version, log)
		}
		return core.ErrNotFound
	}
	i := slices.IndexFunc(packets, func(p packet) bool { return p.name == name })
	if i < 0 {
		return core.ErrNotFound
	}
	p := packets[i]
	if missing(ctx, name) {
		return core.Conflict(core.Tf("%s has no package for this. A newer version of the system has it.", "%s bunun için paket sunmuyor. Sistemin daha yeni bir sürümünde var.", osRelease()["PRETTY_NAME"]))
	}
	if source := map[string]func(context.Context) error{"openlitespeed": liteSpeedSource, "cloudflared": cloudflaredSource}[name]; source != nil {
		if err := source(ctx); err != nil {
			return err
		}
		if err := e.aptGet(ctx, nil, "update"); err != nil {
			return err
		}
	}
	if len(p.packages) > 0 {
		if err := e.aptGet(ctx, log, append([]string{"install", "--no-install-recommends"}, p.packages...)...); err != nil {
			return err
		}
	}
	if p.after != nil {
		return p.after(e, ctx, log)
	}
	return nil
}

var phpParts = []string{"cli", "fpm", "common", "mysql", "pgsql", "sqlite3", "curl", "gd", "mbstring", "xml", "zip", "intl", "bcmath", "soap", "opcache", "readline", "json", "redis", "memcached", "imagick", "mongodb", "gmp", "ldap", "imap", "xsl", "bz2", "apcu", "igbinary"}

func (e *Engine) installPHP(ctx context.Context, v string, log func(string)) error {
	if err := e.installBarePHP(ctx, v, log); err != nil {
		return err
	}
	if core.IonCube(v) {
		log("› ionCube")
		if err := installIonCube(ctx, v); err != nil {
			log("ionCube: " + err.Error())
		}
	}
	return installTools(ctx, log)
}

// installBarePHP is PHP without what only some sites need. ionCube comes from a server that can be very slow.
func (e *Engine) installBarePHP(ctx context.Context, v string, log func(string)) error {
	all, _ := output(ctx, "apt-cache", "pkgnames", "php"+v+"-")
	there := strings.Fields(all)
	var pkgs []string
	for _, p := range phpParts {
		if name := "php" + v + "-" + p; slices.Contains(there, name) {
			pkgs = append(pkgs, name)
		}
	}
	if !slices.Contains(pkgs, "php"+v+"-fpm") {
		return core.ErrNotFound
	}
	if err := e.aptGet(ctx, log, append([]string{"install", "--no-install-recommends"}, pkgs...)...); err != nil {
		return err
	}
	// Every site has a PHP of its own, so the shared one stays off.
	return systemctl(ctx, "disable", "--now", "php"+v+"-fpm.service")
}

func ionCubeFile(v string) string { return brand.Opt + "/ioncube/ioncube_loader_lin_" + v + ".so" }

// lacksIonCube tells whether a site wants the loader and the server does not have it.
func lacksIonCube(s *core.Site) bool {
	return s.Kind == core.KindPHP && s.PHP.IonCube && !exists(ionCubeFile(s.PHP.Version))
}

// installIonCube takes the loader of one PHP version out of the archive ionCube publishes.
func installIonCube(ctx context.Context, v string) error {
	arch := map[string]string{"amd64": "x86-64", "arm64": "aarch64"}[runtime.GOARCH]
	raw, err := fetch(ctx, "https://downloads.ioncube.com/loader_downloads/ioncube_loaders_lin_"+arch+".tar.gz", 200<<20)
	if err != nil {
		return err
	}
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if err == io.EOF {
			return core.ErrNotFound
		}
		if err != nil {
			return err
		}
		if filepath.Base(h.Name) == filepath.Base(ionCubeFile(v)) {
			b, err := io.ReadAll(io.LimitReader(r, 50<<20))
			if err != nil {
				return err
			}
			_, err = write(ionCubeFile(v), string(b), 0o644)
			return err
		}
	}
}

// installTools fetches Composer and WP-CLI and checks them against the sums their makers publish.
func installTools(ctx context.Context, log func(string)) error {
	composer, wp := brand.Opt+"/bin/composer.phar", brand.Opt+"/bin/wp.phar"
	if !exists(composer) {
		log("› Composer")
		if err := fetchChecked(ctx, "https://getcomposer.org/download/latest-stable/composer.phar", "https://getcomposer.org/download/latest-stable/composer.phar.sha256sum", "", composer, 0o755); err != nil {
			return err
		}
	}
	if !exists(wp) {
		log("› WP-CLI")
		const base = "https://github.com/wp-cli/wp-cli/releases/download/v3.0.1/wp-cli-3.0.1.phar"
		if err := fetchChecked(ctx, base, base+".sha256", "", wp, 0o755); err != nil {
			return err
		}
	}
	return nil
}

var web = &http.Client{Timeout: 10 * time.Minute}

func fetch(ctx context.Context, url string, most int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "hosting-panel")
	core.AskAs(req)
	res, err := web.Do(req)
	if err != nil {
		return nil, away(url, err)
	}
	defer res.Body.Close()
	if err := core.TooOften(res, time.Now()); err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, away(url, fmt.Errorf("status %d", res.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err != nil {
		return nil, away(url, err)
	}
	if int64(len(b)) > most {
		return nil, away(url, fmt.Errorf("larger than %d bytes", most))
	}
	return b, nil
}

func away(url string, err error) error {
	return (&core.Error{Status: 502, Code: "download", Msg: core.Tf("%s could not be downloaded.", "%s indirilemedi.", url)}).With(err)
}

// fetchChecked downloads a file only when its SHA-256 is the one in the list next to it.
func fetchChecked(ctx context.Context, url, sums, name, to string, mode os.FileMode) error {
	list, err := fetch(ctx, sums, 1<<20)
	if err != nil {
		return err
	}
	want := ""
	for l := range strings.Lines(string(list)) {
		if f := strings.Fields(l); len(f) > 0 && len(f[0]) == 64 && (name == "" || strings.TrimPrefix(f[len(f)-1], "*") == name) {
			want = strings.ToLower(f[0])
			break
		}
	}
	raw, err := fetch(ctx, url, 300<<20)
	if err != nil {
		return err
	}
	if err := sameSum(url, raw, want); err != nil {
		return err
	}
	_, err = write(to, string(raw), mode)
	return err
}

func sameSum(url string, raw []byte, want string) error {
	sum := sha256.Sum256(raw)
	if want == "" || hex.EncodeToString(sum[:]) != strings.ToLower(want) {
		return &core.Error{Status: 502, Code: "checksum", Msg: core.Tf("%s is not the file its maker published. Nothing was installed.", "%s, yayıncısının yayımladığı dosya değil. Hiçbir şey kurulmadı.", url)}
	}
	return nil
}

// Node.js

type nodeVersion struct {
	major, full string
	old         bool
}

func nodeDir(major string) string { return brand.Opt + "/node/" + major }

var nodeList struct {
	at  time.Time
	all []nodeVersion
}

func nodeVersions(ctx context.Context) []nodeVersion {
	meter.mu.Lock()
	defer meter.mu.Unlock()
	if len(nodeList.all) > 0 && time.Since(nodeList.at) < 6*time.Hour {
		return nodeList.all
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := fetch(ctx, "https://nodejs.org/dist/index.json", 10<<20)
	var in []struct{ Version string }
	if err != nil || json.Unmarshal(raw, &in) != nil {
		dirs, _ := filepath.Glob(brand.Opt + "/node/*")
		var here []nodeVersion
		for _, d := range dirs {
			here = append(here, nodeVersion{major: filepath.Base(d)})
		}
		return here
	}
	var out []nodeVersion
	for _, v := range in {
		full := strings.TrimPrefix(v.Version, "v")
		major, _, _ := strings.Cut(full, ".")
		n, _ := strconv.Atoi(major)
		if n >= 14 && !strings.Contains(full, "-") && !slices.ContainsFunc(out, func(o nodeVersion) bool { return o.major == major }) {
			out = append(out, nodeVersion{major: major, full: full, old: n < 22 || n%2 == 1 && n < 27})
		}
	}
	nodeList.at, nodeList.all = time.Now(), out
	return out
}

func installNode(ctx context.Context, major string, log func(string)) error {
	i := slices.IndexFunc(nodeVersions(ctx), func(v nodeVersion) bool { return v.major == major && v.full != "" })
	if i < 0 {
		return core.ErrNotFound
	}
	full := nodeVersions(ctx)[i].full
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	name := "node-v" + full + "-linux-" + arch + ".tar.gz"
	base := "https://nodejs.org/dist/v" + full + "/"
	log("› " + base + name)
	return unpackProgram(ctx, base+name, base+"SHASUMS256.txt", name, nodeDir(major))
}

// unpackProgram downloads an archive, checks it and puts its content in place at once.
func unpackProgram(ctx context.Context, url, sums, name, dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	archive := tmp + "/archive.tar.gz"
	if err := fetchChecked(ctx, url, sums, name, archive, 0o600); err != nil {
		return err
	}
	if err := os.Mkdir(tmp+"/files", 0o755); err != nil {
		return err
	}
	if err := run(ctx, "tar", "-xzf", archive, "-C", tmp+"/files", "--strip-components=1", "--no-same-owner"); err != nil {
		return err
	}
	old := dir + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(dir, old); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(tmp+"/files", dir); err != nil {
		return err
	}
	return os.RemoveAll(old)
}

// Python

var pyDir = brand.Opt + "/python"

func uv() string { return brand.Opt + "/uv/uv" }

func pythonVersions(ctx context.Context) []string {
	out := []string{}
	if exists(uv()) {
		list, _ := output(ctx, uv(), "python", "list", "--only-downloads", "--no-config")
		re := regexp.MustCompile(`^cpython-(3\.[0-9]+)\.[0-9]+-`)
		for l := range strings.Lines(list) {
			if m := re.FindStringSubmatch(l); m != nil && !slices.Contains(out, m[1]) {
				out = append(out, m[1])
			}
		}
	}
	if len(out) == 0 {
		return []string{"3.14", "3.13", "3.12", "3.11", "3.10", "3.9", "3.8"}
	}
	slices.SortFunc(out, func(a, b string) int { return newer(b, a) })
	return out
}

func pythonBin(v string) string {
	all, _ := filepath.Glob(pyDir + "/cpython-" + v + ".*/bin/python" + v)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

func installPython(ctx context.Context, v string, log func(string)) error {
	if !exists(uv()) {
		arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
		url := "https://github.com/astral-sh/uv/releases/latest/download/uv-" + arch + "-unknown-linux-gnu.tar.gz"
		log("› uv")
		if err := unpackProgram(ctx, url, url+".sha256", "", filepath.Dir(uv())); err != nil {
			return err
		}
	}
	err := cmd{name: uv(), args: []string{"python", "install", "--no-config", "--no-bin", v}, env: []string{"UV_PYTHON_INSTALL_DIR=" + pyDir}, log: log}.run(ctx)
	if err != nil {
		return err
	}
	if pythonBin(v) == "" {
		return core.ErrNotFound
	}
	return nil
}
