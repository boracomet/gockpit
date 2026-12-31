package engine

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// The door is a small web server of its own for everything mail shows in a browser: mail itself, and the settings that
// mail programs fetch by themselves. It listens on this machine only, so it works behind every web server in front, and
// it runs as a user that owns nothing else.

const (
	doorPort = 8087
	doorUser = brand.Bin + "-webmail"
	doorHome = "/var/lib/" + doorUser
	doorEtc  = brand.Etc + "/door"
	doorDir  = brand.Opt + "/door"
	doorWeb  = brand.Bin + "-door.service"    // Nginx
	doorPHP  = brand.Bin + "-webmail.service" // PHP
	doorRun  = "/run/" + brand.Bin + "-door"
	phpRun   = "/run/" + doorUser
)

//go:embed door
var doorFiles embed.FS

func hasDoor() bool { return exists("/etc/systemd/system/" + doorWeb) }

func (e *Engine) doorOps() {
	add(e, "mail.places", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		m, err := mailState()
		if errors.Is(err, core.ErrNotFound) {
			return map[string]core.MailPlace{}, nil
		}
		return places(m), err
	})
	add(e, "mail.cert", func(ctx context.Context, in struct{ Domain, Cert, Key string }, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, e.mailCert(ctx, in.Domain, in.Cert, in.Key)
	})
}

// A door is written like a site with a number below zero: the one of its mail domain. Number 0 is the server itself.

func doorSite(id int64, names []string) core.Site {
	return core.Site{ID: id, Account: doorUser, Domain: names[0], Aliases: names[1:], Kind: core.KindProxy, Dir: "none", Public: ".", Web: "nginx", Cert: "acme", Proxy: "http://127.0.0.1:" + strconv.Itoa(doorPort)}
}

// doors are the names under which mail is on the web. A name that a customer uses for a website is left alone.
func doors() []core.Site {
	m, err := mailState()
	if err != nil || !hasDoor() {
		return nil
	}
	all, err := loadAll[core.Site]("sites")
	if err != nil {
		return nil
	}
	taken := map[string]bool{}
	for _, s := range all {
		for _, n := range s.Names() {
			taken[n] = true
		}
	}
	free := func(names []string) (out []string) {
		for _, n := range names {
			if n != "" && !taken[n] {
				taken[n] = true
				out = append(out, n)
			}
		}
		return out
	}
	var out []core.Site
	for _, d := range m.Domains {
		if names := free(core.MailNames(d.Name)); d.ID > 0 && len(names) > 0 {
			s := doorSite(-d.ID, names)
			switch s.Behind = d.Behind; d.Door {
			case "":
			case core.DoorShut:
				s.Suspended = true
			default:
				s.Proxy, s.Sign = d.Door, true
			}
			out = append(out, s)
		}
	}
	// The server itself, for the time before the name of a domain leads here.
	host := m.Hostname
	if host == "" {
		host, _ = os.Hostname()
	}
	own := []string{}
	if h, err := core.Domain("hostname", host); err == nil {
		own = append(own, h)
	}
	for _, ip := range addresses() {
		if !strings.Contains(ip, ":") {
			own = append(own, ip)
		}
	}
	if own = free(own); len(own) > 0 {
		out = append(out, doorSite(0, own))
	}
	return out
}

// doorAway checks what a move says about the door of a domain: another server is named by its address and by nothing else.
func doorAway(d core.MailDomain) error {
	if ip, ok := strings.CutPrefix(d.Door, "https://"); ok || d.Door != "" && d.Door != core.DoorShut {
		if a, err := netip.ParseAddr(strings.Trim(ip, "[]")); err != nil || a.Zone() != "" {
			return core.ErrDenied
		}
	}
	for _, ip := range d.Behind {
		if n, err := core.Net("behind", ip); err != nil || n != ip {
			return core.ErrDenied
		}
	}
	return nil
}

// doorVhosts tells the web server in front about the doors and takes away those that are no longer there.
func doorVhosts(st *steps) error {
	keep, f := []int64{}, front()
	for _, d := range doors() {
		keep = append(keep, d.ID)
		if d.ID != 0 {
			if err := doorCert(&d); err != nil {
				return err
			}
		}
		web, err := webGroup()
		if err != nil {
			return err
		}
		if err := errors.Join(os.MkdirAll(siteEtc(d.ID), 0o751), shutLogs(&d, web), st.putFor(siteEtc(d.ID)+"/logins", "", 0o640, web)); err != nil {
			return err
		}
		switch f {
		case "nginx":
			err = nginxFile(st, &d)
		case "apache":
			err = apacheVhost(st, &d)
		}
		if err != nil {
			return err
		}
	}
	if f != "nginx" && f != "apache" {
		if err := liteSpeedFiles(st, nil); err != nil { // it writes all sites and doors at once
			return err
		}
	}
	for _, dir := range []string{"/nginx", "/apache/sites"} {
		files, _ := filepath.Glob(brand.Etc + dir + "/*.conf")
		for _, f := range files {
			id, err := strconv.ParseInt(strings.TrimSuffix(filepath.Base(f), ".conf"), 10, 64)
			if err != nil || id > 0 || slices.Contains(keep, id) {
				continue
			}
			if err := st.take(f); err != nil {
				return err
			}
			if id < 0 {
				st.after = append(st.after, siteEtc(id), siteLog(id), certDir(id))
			}
		}
	}
	return nil
}

// take removes a file like put writes one: it comes back when the change does not work.
func (s *steps) take(path string) error {
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	s.changed[path] = true
	s.undo = append(s.undo, func() { _, _ = write(path, string(old), 0o644) })
	return nil
}

// moveDoors writes the doors and lets the web server know when something changed.
func (e *Engine) moveDoors(ctx context.Context) error {
	st := &steps{changed: map[string]bool{}}
	if err := doorVhosts(st); err != nil {
		st.back()
		return err
	}
	if m, err := mailState(); err == nil && hasDoor() {
		if err := doorFacts(m); err != nil {
			return err
		}
	}
	if len(st.changed) == 0 {
		return nil
	}
	if err := testWeb(ctx); err != nil {
		st.back()
		return err
	}
	for _, d := range st.after {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	return e.reloadWeb(ctx)
}

// doorCert makes sure that a door has some certificate. One that belonged to another domain is thrown away.
func doorCert(d *core.Site) error {
	i := certInfo(d.ID)
	if i != nil && time.Until(i.Until) > 0 && slices.ContainsFunc(d.Names(), func(n string) bool { return slices.Contains(i.Names, n) }) && (!i.Self || covers(i.Names, d.Names()) && time.Until(i.Until) > 30*24*time.Hour) {
		return nil
	}
	cert, key, err := wire.SelfSigned(d.Names(), 2)
	if err != nil {
		return err
	}
	if _, err := write(certDir(d.ID)+"/key.pem", string(key), 0o600); err != nil {
		return err
	}
	_, err = write(certDir(d.ID)+"/full.pem", string(cert), 0o644)
	return err
}

// mailCert puts in the certificate of a mail domain.
func (e *Engine) mailCert(ctx context.Context, domain, cert, key string) error {
	m, err := mailState()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(m.Domains, func(d core.MailDomain) bool { return d.Name == domain && d.ID > 0 })
	if i < 0 {
		return core.ErrNotFound
	}
	bad := core.Bad("cert", core.T("The certificate and the key do not belong together, or one of them is incomplete.", "Sertifika ile anahtar birbirine ait değil ya da biri eksik."))
	if _, err := firstCert([]byte(cert)); err != nil {
		return bad.With(err)
	}
	if err := pair(cert, key); err != nil {
		return bad.With(err)
	}
	dir := certDir(-m.Domains[i].ID)
	st := &steps{changed: map[string]bool{}}
	if err := errors.Join(st.put(dir+"/key.pem", key, 0o600), st.put(dir+"/full.pem", cert, 0o644)); err != nil {
		st.back()
		return err
	}
	if err := testWeb(ctx); err != nil {
		st.back()
		return err
	}
	if err := e.freshNames(ctx); err != nil {
		return err
	}
	if err := e.moveDoors(ctx); err != nil {
		return err
	}
	return e.reloadWeb(ctx)
}

// certNames says which certificate the mail programs show for which name: the one of the mail domain, or the one of a
// website with this name.
func certNames(m core.MailState) map[string]int64 {
	out := map[string]int64{}
	sites, _ := loadAll[core.Site]("sites")
	for _, d := range m.Domains {
		for _, n := range []string{"mail." + d.Name, "webmail." + d.Name, "imap." + d.Name, "smtp." + d.Name, "pop." + d.Name, d.Name} {
			if d.ID > 0 && trusted(-d.ID, n) {
				out[n] = -d.ID
				continue
			}
			for _, s := range sites {
				if slices.Contains(s.Names(), n) && trusted(s.ID, n) {
					out[n] = s.ID
				}
			}
		}
	}
	return out
}

// trusted tells whether a certificate somebody else signed is there for a name.
func trusted(id int64, name string) bool {
	raw, err := os.ReadFile(certDir(id) + "/full.pem")
	if err != nil {
		return false
	}
	c, err := firstCert(raw)
	return err == nil && c.Issuer.String() != c.Subject.String() && time.Now().Before(c.NotAfter) && c.VerifyHostname(name) == nil
}

// mailNames writes them down for Postfix and Dovecot.
func mailNames(m core.MailState) (changed bool, err error) {
	names := certNames(m)
	version, _ := output(context.Background(), "dovecot", "--version")
	cert, key := "ssl_cert = <", "ssl_key = <"
	if newer(strings.Split(version+" ", " ")[0], "2.4") >= 0 {
		cert, key = "ssl_server_cert_file = ", "ssl_server_key_file = "
	}
	var post, dove strings.Builder
	dove.WriteString("# Written by the panel. Changes in this file are lost.\n")
	keys := []string{}
	for n := range names {
		keys = append(keys, n)
	}
	slices.Sort(keys)
	for _, n := range keys {
		dir := certDir(names[n])
		fmt.Fprintf(&post, "%s %s/key.pem, %s/full.pem\n", n, dir, dir)
		fmt.Fprintf(&dove, "local_name %s {\n  %s%s/full.pem\n  %s%s/key.pem\n}\n", n, cert, dir, key, dir)
	}
	a, err := writeFor(postfixDir+"/names", post.String(), 0o640, groupOf("postfix"))
	if err != nil {
		return false, err
	}
	b, err := writeFor(mailCerts, dove.String(), 0o640, groupOf("dovecot"))
	return a || b, err
}

// freshNames lets the mail programs read their certificates again.
func (e *Engine) freshNames(ctx context.Context) error {
	m, err := mailState()
	if err != nil || !hasMail() {
		return nil
	}
	if _, err := mailNames(m); err != nil {
		return err
	}
	return errors.Join(systemctl(ctx, "reload-or-restart", "dovecot.service"), systemctl(ctx, "reload-or-restart", "postfix.service"))
}

// siteCert is called when a website got a new certificate: mail may use the same one.
func (e *Engine) siteCert(ctx context.Context, id int64) error {
	m, err := mailState()
	if err != nil {
		return nil
	}
	for _, at := range certNames(m) {
		if at == id {
			return e.freshNames(ctx)
		}
	}
	return nil
}

func places(m core.MailState) map[string]core.MailPlace {
	names, out := certNames(m), map[string]core.MailPlace{}
	host := m.Hostname
	if host == "" {
		host, _ = os.Hostname()
	}
	open, web := map[string]bool{}, map[int64][]string{}
	for _, d := range doors() {
		web[d.ID] = d.Names()
		for _, n := range d.Names() {
			open[n] = true
		}
	}
	for _, d := range m.Domains {
		p := core.MailPlace{Host: host, Open: web[-d.ID]}
		if _, ok := names["mail."+d.Name]; ok {
			p.Host = "mail." + d.Name
		}
		for _, n := range []string{"webmail." + d.Name, "mail." + d.Name} {
			if p.Web == "" && open[n] && trusted(-d.ID, n) {
				p.Web = "https://" + n
			}
		}
		if p.Web == "" && open[host] && trusted(0, host) {
			p.Web = "https://" + host
		}
		if p.Web != "" && hasDav() {
			p.Dav = p.Web + "/dav/"
		}
		p.Lang, p.Away = d.Lang, d.Door != ""
		if i := certInfo(-d.ID); i != nil && !i.Self {
			p.Names, p.Until = i.Names, i.Until.Unix()
		}
		out[d.Name] = p
	}
	return out
}

// doorFacts tells the pages of the door what they may show.
func doorFacts(m core.MailState) error {
	raw, err := json.MarshalIndent(map[string]any{"domains": places(m), "panel": m.Panel, "server": m.Server}, "", "  ")
	if err != nil {
		return err
	}
	if _, err := write(doorEtc+"/mail.json", string(raw), 0o640); err != nil {
		return err
	}
	return ownedBy(doorEtc+"/mail.json", 0, doorGroup())
}

func doorGroup() int { return groupOf(doorUser) }

func ownedBy(path string, uid, gid int) error { return os.Lchown(path, uid, gid) }

// addresses are those under which others may reach this server.
func addresses() (out []string) {
	all, _ := net.InterfaceAddrs()
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsGlobalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

// Setting it up

// doorParts are the PHP extensions the door needs. Loading only these keeps it small.
var doorParts = []string{"opcache", "pdo", "ctype", "dom", "fileinfo", "gd", "exif", "iconv", "intl", "mbstring", "simplexml", "sqlite3", "pdo_sqlite", "xml", "xmlreader", "xmlwriter", "zip"}

// doorVersion chooses the PHP of the door: one that is here already, best of all one that still gets updates.
func doorVersion() string {
	for _, v := range []string{"8.4", "8.5", "8.3", "8.2", "8.1"} {
		if exists("/usr/sbin/php-fpm"+v) && exists("/etc/php/"+v+"/mods-available/pdo_sqlite.ini") {
			return v
		}
	}
	return ""
}

var doorNginx = tmpl("door", `# Written by the panel. Changes in this file are lost.
daemon off;
worker_processes 1;
pid {{.Run}}/nginx.pid;
error_log stderr warn;
events { worker_connections 512; }
http {
	include /etc/nginx/mime.types;
	error_page 404 /nothing.html;
	default_type application/octet-stream;
	access_log off;
	server_tokens off;
	sendfile on;
	client_body_temp_path {{.Run}}/body;
	proxy_temp_path {{.Run}}/proxy;
	fastcgi_temp_path {{.Run}}/fastcgi;
	uwsgi_temp_path {{.Run}}/uwsgi;
	scgi_temp_path {{.Run}}/scgi;
	client_max_body_size 60m;
	set_real_ip_from 127.0.0.1;
	real_ip_header X-Forwarded-For;
	map $http_x_forwarded_proto $door_https { https on; default ''; }
	# Under the name of the server itself mail opens only for those who come with a ticket or are signed in.
	map "$host|$arg__ticket$arg__task$cookie_webmail" $door_open { "~^(webmail|mail)\\." 1; "~\\|." 1; default 0; }
	server {
		listen 127.0.0.1:{{.Port}};
		server_name _;
		root {{.Dir}};
		location ~* ^/(mail/config-v1\.1\.xml|\.well-known/autoconfig/mail/config-v1\.1\.xml|autodiscover/autodiscover\.(xml|json)|apple\.mobileconfig|setup)$ {
			include /etc/nginx/fastcgi_params;
			fastcgi_param HTTPS $door_https if_not_empty;
			fastcgi_param HTTP_HOST $host;
			fastcgi_param SCRIPT_FILENAME {{.Dir}}/setup.php;
			fastcgi_pass unix:{{.PHP}}/php.sock;
		}
		location ~ ^/\.well-known/(caldav|carddav)/?$ { return 301 https://$host/dav/; }
		location ~ ^/dav(/.*)?$ {
			if ($host ~ ^auto(config|discover)\.) { return 404; }
			include /etc/nginx/fastcgi_params;
			fastcgi_param HTTPS $door_https if_not_empty;
			fastcgi_param HTTP_HOST $host;
			fastcgi_param SCRIPT_NAME /dav.php;
			fastcgi_param SCRIPT_FILENAME {{.Dir}}/dav.php;
			fastcgi_param HTTP_PROXY "";
			fastcgi_pass unix:{{.PHP}}/php.sock;
		}
		location = /setup.css { expires 1h; }
		location = /nothing.html { internal; root {{.Pages}}; }
		location = /webmail { return 302 /?_task=login; }
		location ~ ^/(index\.php)?$ {
			if ($host ~ ^auto(config|discover)\.) { return 302 /setup; }
			if ($door_open = 0) { return 404; }
			if ($http_x_forwarded_proto = http) { return 301 https://$host$request_uri; }
			include /etc/nginx/fastcgi_params;
			fastcgi_param HTTPS $door_https if_not_empty;
			fastcgi_param HTTP_HOST $host;
			fastcgi_param SCRIPT_NAME /index.php;
			fastcgi_param SCRIPT_FILENAME {{.Cube}}/public_html/index.php;
			fastcgi_param HTTP_PROXY "";
			fastcgi_read_timeout 180s;
			fastcgi_buffer_size 32k;
			fastcgi_buffers 16 16k;
			fastcgi_pass unix:{{.PHP}}/php.sock;
		}
		location ~ "^/static\.php/((?:plugins|program|skins)/.+\.(?:css|js|gif|jpe?g|png|svg|ico|webp|woff2?|ttf|mp3|wav))$" {
			alias {{.Cube}}/$1;
			expires 7d;
			add_header X-Content-Type-Options nosniff;
		}
		location = /favicon.ico { alias {{.Cube}}/skins/elastic/images/favicon.ico; expires 7d; }
		location / {
			if ($host ~ ^auto(config|discover)\.) { return 302 /setup; }
			return 404;
		}
	}
}
`)

const doorFPM = `; Written by the panel. Changes in this file are lost.
[global]
error_log = syslog
syslog.ident = {{.User}}
daemonize = no

[door]
listen = {{.PHP}}/php.sock
listen.mode = 0600
pm = ondemand
pm.max_children = 12
pm.process_idle_timeout = 20s
pm.max_requests = 500
request_terminate_timeout = 120s
catch_workers_output = yes
clear_env = no
security.limit_extensions = .php
`

var doorUnits = map[string]*template.Template{
	doorPHP: tmpl("door-php", `# Written by the panel. Changes in this file are lost.
[Unit]
Description={{.Name}} webmail
After=network.target dovecot.service

[Service]
Type=notify
User={{.User}}
Environment=PHP_INI_SCAN_DIR={{.Etc}}/php.d ROUNDCUBE_CONFIG_DIR={{.Etc}}/webmail
ExecStart=/usr/sbin/php-fpm{{.Version}} --nodaemonize --fpm-config {{.Etc}}/fpm.conf
ExecReload=/bin/kill -USR2 $MAINPID
RuntimeDirectory={{.User}}
RuntimeDirectoryMode=0750
ReadWritePaths={{.Home}}
{{- range .Sandbox}}
{{.}}
{{- end}}

[Install]
WantedBy=multi-user.target
`),
	doorWeb: tmpl("door-web", `# Written by the panel. Changes in this file are lost.
[Unit]
Description={{.Name}} door for mail in the browser
After=network.target

[Service]
Type=exec
User={{.User}}
ExecStart=/usr/sbin/nginx -c {{.Etc}}/nginx.conf
ExecReload=/bin/kill -HUP $MAINPID
RuntimeDirectory={{.Door}}
{{- range .Sandbox}}
{{.}}
{{- end}}

[Install]
WantedBy=multi-user.target
`),
}

// doorSandbox: nobody inside reaches anything but this machine, and nothing on it but its own files.
var doorSandbox = []string{
	"Restart=on-failure", "RestartSec=3", "UMask=0027", "ProtectHome=yes", "ProtectSystem=strict", "PrivateTmp=yes", "PrivateDevices=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=", "ProtectProc=invisible",
	"InaccessiblePaths=-" + brand.Etc + "/state -" + brand.Etc + "/certs -" + brand.Backups + " -" + brand.Lib + " -/var/lib/mysql -/var/lib/postgresql -/var/vmail",
	"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes",
	"RestrictNamespaces=yes", "RestrictSUIDSGID=yes", "RestrictRealtime=yes", "LockPersonality=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
	"SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM", "IPAddressDeny=any", "IPAddressAllow=localhost",
}

// openDoor installs what the door needs and starts it.
func (e *Engine) openDoor(ctx context.Context, log func(string)) error {
	if !hasMail() {
		return core.Conflict(core.T("Install e-mail first.", "Önce e-postayı kurun."))
	}
	if doorVersion() == "" {
		log("› PHP 8.4")
		if err := errors.Join(e.installBarePHP(ctx, "8.4", log), installTools(ctx, log)); err != nil {
			return err
		}
		if core.IonCube("8.4") { // for sites that take this PHP later; mail does not wait for it
			go func() {
				if err := installIonCube(context.WithoutCancel(ctx), "8.4"); err != nil {
					slog.Warn("ionCube not fetched", "err", err)
				}
			}()
		}
		if doorVersion() == "" {
			return core.ErrNotFound
		}
	}
	e.mu.Lock()
	err := e.startDoor(ctx)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if err := e.freshCube(ctx, log); err != nil {
		return err
	}
	if err := e.freshDav(ctx, log); err != nil { // mail works without; it is tried again every day
		log("▲ sabre/dav: " + err.Error())
		slog.Warn("calendars not fetched", "err", err)
	}
	return nil
}

// startDoor writes the settings of the door and starts it, again when something changed.
func (e *Engine) startDoor(ctx context.Context) error {
	if _, err := user.Lookup(doorUser); err != nil {
		if err := run(ctx, "useradd", "--system", "--user-group", "--home-dir", doorHome, "--shell", "/usr/sbin/nologin", doorUser); err != nil {
			return err
		}
	}
	if err := run(ctx, "install", "-d", "-o", doorUser, "-g", doorUser, "-m", "0700", doorHome, doorHome+"/temp", doorHome+"/sessions", doorHome+"/used", doorHome+"/back", davHome, davHome+"/tries"); err != nil {
		return err
	}
	changed, err := doorBase()
	if err != nil {
		return err
	}
	do := "start"
	if changed {
		do = "restart"
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	for _, u := range []string{doorPHP, doorWeb} {
		if err := errors.Join(systemctl(ctx, "enable", u), systemctl(ctx, do, u)); err != nil {
			return err
		}
	}
	return e.moveDoors(ctx)
}

// doorBase writes the settings of the door and reports whether anything is new.
func doorBase() (changed bool, err error) {
	version := doorVersion()
	put := func(path, text string, mode os.FileMode) {
		if err == nil {
			var c bool
			c, err = write(path, text, mode)
			changed = changed || c
		}
	}
	d := map[string]any{"Name": brand.Name, "User": doorUser, "Home": doorHome, "Etc": doorEtc, "Dir": doorDir, "Run": doorRun, "Door": filepath.Base(doorRun), "PHP": phpRun, "Port": doorPort, "Pages": brand.Etc + "/pages", "Cube": cubeNow, "Version": version, "Sandbox": doorSandbox}
	files, e := doorFiles.ReadDir("door")
	if e != nil {
		return false, e
	}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		if raw, e := doorFiles.ReadFile("door/" + f.Name()); e == nil {
			put(doorDir+"/"+f.Name(), strings.NewReplacer("{{etc}}", doorEtc, "{{home}}", doorHome, "{{dav}}", davDir).Replace(string(raw)), 0o644)
		}
	}
	for path, t := range map[string]*template.Template{doorEtc + "/nginx.conf": doorNginx, doorEtc + "/fpm.conf": tmpl("door-fpm", doorFPM), "/etc/systemd/system/" + doorPHP: doorUnits[doorPHP], "/etc/systemd/system/" + doorWeb: doorUnits[doorWeb]} {
		text, e := render(t, d)
		if e != nil {
			return false, e
		}
		put(path, text, 0o644)
	}
	ini := "; Written by the panel. Changes in this file are lost.\n"
	for _, p := range doorParts {
		if raw, e := os.ReadFile("/etc/php/" + version + "/mods-available/" + p + ".ini"); e == nil {
			for l := range strings.Lines(string(raw)) {
				if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, ";") {
					ini += l + "\n"
				}
			}
		}
	}
	ini += "opcache.memory_consumption = 48\nopcache.interned_strings_buffer = 8\nmemory_limit = 192M\nupload_max_filesize = 40M\npost_max_size = 45M\nmax_execution_time = 120\nexpose_php = Off\ndisplay_errors = Off\nlog_errors = On\ndate.timezone = " + zone() + "\n" +
		"session.save_path = " + doorHome + "/sessions\nsession.gc_probability = 1\nsession.gc_divisor = 200\nsession.gc_maxlifetime = 7200\nopen_basedir = " + strings.Join([]string{doorDir, doorEtc, doorHome, "/tmp", "/etc/mime.types", brand.Opt + "/webmail", davDir}, ":") + "\n" +
		"disable_functions = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec,dl\n"
	put(doorEtc+"/php.d/door.ini", ini, 0o644)
	if err != nil {
		return changed, err
	}
	dir, _ := filepath.EvalSymlinks(cubeNow)
	more, err := cubeFiles(dir)
	return changed || more, err
}
