package engine

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// One program holds the ports 80 and 443: the front. With Nginx in front every site chooses who runs its PHP: Nginx
// itself, Apache, OpenLiteSpeed or LiteSpeed behind it. With one of the others in front that one does everything alone.

const (
	lsRoot  = "/usr/local/lsws"
	lsLocal = 8088 // where LiteSpeed listens when Nginx stands in front of it
)

// Web is what a server offers.
type Web struct {
	Front   string      `json:"front"`
	Choices []WebChoice `json:"choices"`
	HTTP3   HTTP3       `json:"http3"`
}

type WebChoice struct {
	Name      string    `json:"name"`
	Title     string    `json:"title"`
	Note      core.Text `json:"note"`
	Installed bool      `json:"installed"`
	Paid      bool      `json:"paid,omitempty"`
}

type frontState struct {
	Front string `json:"front"`
}

func front() string {
	if f, err := load[frontState]("web", "front"); err == nil && slices.Contains(core.WebServers, f.Front) {
		return f.Front
	}
	return "nginx"
}

func hasWeb(name string) bool {
	switch name {
	case "nginx":
		return exists("/usr/sbin/nginx")
	case "apache":
		return exists("/usr/sbin/apache2")
	case "openlitespeed":
		return exists(lsRoot + "/bin/openlitespeed")
	case "litespeed":
		return exists(lsRoot+"/bin/lshttpd") && !exists(lsRoot+"/bin/openlitespeed")
	}
	return false
}

func (e *Engine) web() {
	add(e, "web.get", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		w := Web{Front: front(), HTTP3: http3Now()}
		for _, c := range []WebChoice{
			{Name: "nginx", Title: "Nginx", Note: core.T("Fast and light. Right for almost everybody.", "Hızlı ve hafif. Neredeyse herkes için doğru seçim.")},
			{Name: "apache", Title: "Apache", Note: core.T("Understands .htaccess files completely.", ".htaccess dosyalarını eksiksiz anlar.")},
			{Name: "openlitespeed", Title: "OpenLiteSpeed", Note: core.T("Free. Fast with WordPress and the LiteSpeed cache; reads the rewrite rules in .htaccess files.", "Ücretsiz. WordPress ve LiteSpeed önbelleğiyle hızlıdır; .htaccess içindeki yönlendirme kurallarını okur.")},
			{Name: "litespeed", Title: "LiteSpeed Enterprise", Note: core.T("Needs a paid licence key from LiteSpeed.", "LiteSpeed'den alınan ücretli bir lisans anahtarı ister."), Paid: true},
		} {
			c.Installed = hasWeb(c.Name)
			w.Choices = append(w.Choices, c)
		}
		return w, nil
	})
	add(e, "web.front", func(ctx context.Context, in struct{ Front, Key string }, log func(string)) (any, error) {
		if !slices.Contains(core.WebServers, in.Front) {
			return nil, core.ErrNotFound
		}
		return nil, e.setFront(ctx, in.Front, in.Key, log)
	})
	add(e, "web.http3", func(ctx context.Context, in struct{ On bool }, _ func(string)) (any, error) {
		return nil, e.setHTTP3(ctx, in.On)
	})
}

// seen is a site with the web server that really runs it.
func seen(s core.Site) *core.Site {
	if f := front(); s.Kind == core.KindPHP && f != "nginx" {
		s.Web = f
	}
	return &s
}

func webUnit(name string) string {
	switch name {
	case "apache":
		return brand.Bin + "-apache.service"
	case "openlitespeed", "litespeed":
		return "lsws.service"
	}
	return "nginx.service"
}

// frontFiles writes what the program in front has to know about a site.
func frontFiles(st *steps, s *core.Site) error {
	s = followed(s)
	if err := errors.Join(visitorFiles(st), landFiles(st, s)); err != nil {
		return err
	}
	switch front() {
	case "apache":
		return apacheVhost(st, s)
	case "nginx":
		if err := errors.Join(nginxMain(st), nginxFile(st, s)); err != nil {
			return err
		}
	default:
		if s.Stick && len(backsOf(s)) > 0 {
			return core.Conflict(core.Tf("LiteSpeed cannot keep a visitor of %s at the same address. Turn that off, or put Nginx in front.", "LiteSpeed, %s ziyaretçisini aynı adreste tutamaz. Bunu kapatın ya da öne Nginx koyun.", core.ShowDomain(s.Domain)))
		}
	}
	return liteSpeedFiles(st, s)
}

// testWeb looks whether the running web servers would take the new files.
func testWeb(ctx context.Context) error {
	f := front()
	switch f {
	case "nginx":
		if err := run(ctx, "nginx", "-t"); err != nil {
			return err
		}
	case "apache":
		return run(ctx, "/usr/sbin/apache2", "-t", "-f", brand.Etc+"/apache/apache.conf")
	}
	if hasWeb("openlitespeed") {
		out, _ := output(ctx, lsRoot+"/bin/openlitespeed", "-t")
		for l := range strings.Lines(out) {
			// A folder a customer has deleted is no reason to refuse the changes of all others.
			if strings.Contains(l, "[ERROR]") && !strings.Contains(l, "not accessible") {
				return errors.New(l)
			}
		}
	}
	return nil
}

// reloadWeb lets the web servers read their settings again.
func (e *Engine) reloadWeb(ctx context.Context) error {
	f := front()
	if isStopped(strings.TrimSuffix(webUnit(f), ".service")) { // somebody wanted it off, and it reads its settings when it starts
		return nil
	}
	if err := systemctl(ctx, "reload-or-restart", webUnit(f)); err != nil {
		return err
	}
	if f == "nginx" && (hasWeb("openlitespeed") || hasWeb("litespeed")) {
		if used, err := liteSpeedUsed(nil); err != nil || !used {
			return err
		}
		return errors.Join(systemctl(ctx, "enable", "lsws.service"), systemctl(ctx, "reload-or-restart", "lsws.service"))
	}
	return nil
}

func liteSpeedUsed(also *core.Site) (bool, error) {
	all, err := loadAll[core.Site]("sites")
	if also != nil {
		all = append(all, *also)
	}
	return slices.ContainsFunc(all, func(s core.Site) bool { return s.LiteSpeed() }), err
}

func (e *Engine) setFront(ctx context.Context, name, key string, log func(string)) error {
	was := front()
	defer e.albums.again()
	if name == "litespeed" && !hasWeb(name) {
		if err := installLiteSpeed(ctx, key, log); err != nil {
			return err
		}
	}
	if !hasWeb(name) {
		if name == "nginx" {
			return core.ErrNotFound
		}
		if err := e.install(ctx, name, log); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	sites, err := loadAll[core.Site]("sites")
	if err != nil {
		return err
	}
	if err := errors.Join(save("web", "front", frontState{name}), setStopped(strings.TrimSuffix(webUnit(name), ".service"), false)); err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	var again []*core.Site
	move := func() error {
		if name == "nginx" {
			// While it was away nobody noticed what happened to its file.
			if err := nginxMain(st); err != nil {
				return err
			}
		}
		if err := visitorFiles(st); err != nil {
			return err
		}
		if name == "nginx" {
			if err := nginxMain(st); err != nil {
				return err
			}
		}
		for _, s := range sites {
			v := seen(s)
			before := st.programs()
			if err := siteFiles(st, v); err != nil {
				return err
			}
			if st.programs() > before && v.Kind == core.KindPHP && !v.Suspended {
				again = append(again, v)
			}
		}
		if len(sites) == 0 {
			if err := liteSpeedFiles(st, nil); err != nil {
				return err
			}
		}
		if err := doorVhosts(st); err != nil {
			return err
		}
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
		if err := testWeb(ctx); err != nil {
			return err
		}
		for _, s := range again {
			if err := e.startUnit(ctx, s, true, log); err != nil {
				return err
			}
		}
		log("› " + webUnit(was) + " → " + webUnit(name))
		if was != name {
			if err := putAway(ctx, webUnit(was)); err != nil {
				return err
			}
		}
		if name != "nginx" && name != "apache" || name == "nginx" && was == "openlitespeed" {
			_ = systemctl(ctx, "stop", "lsws.service") // it has to let go of its old ports
			_ = systemctl(ctx, "reset-failed", "lsws.service")
		}
		if err := systemctl(ctx, "enable", webUnit(name)); err != nil {
			return err
		}
		if err := systemctl(ctx, "restart", webUnit(name)); err != nil {
			return err
		}
		if name == "nginx" {
			if err := e.reloadWeb(ctx); err != nil {
				return err
			}
		}
		return answers(ctx, sites)
	}
	if err := move(); err != nil {
		log(err.Error())
		log("› " + webUnit(name) + " → " + webUnit(was))
		ctx := context.WithoutCancel(ctx)
		st.back()
		_ = save("web", "front", frontState{was})
		_ = systemctl(ctx, "daemon-reload")
		if was != name {
			_ = putAway(ctx, webUnit(name))
		}
		_ = systemctl(ctx, "enable", webUnit(was))
		_ = systemctl(ctx, "restart", webUnit(was))
		for _, s := range again {
			_ = e.startUnit(ctx, s, true, quiet)
		}
		return core.Conflict(core.T("The new web server did not take over, so the old one is back. The log shows why.", "Yeni web sunucusu görevi devralamadı, bu yüzden eskisi geri geldi. Nedeni günlükte yazıyor.")).With(err)
	}
	return nil
}

// answers looks whether somebody serves the web on this machine.
func answers(ctx context.Context, sites []core.Site) error {
	host := "localhost"
	if len(sites) > 0 {
		host = sites[0].Domain
	}
	c := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var last error
	for range 20 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/", nil)
		if err != nil {
			return err
		}
		req.Host = host
		res, err := c.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
			_ = res.Body.Close()
			return nil
		}
		last = err
		time.Sleep(500 * time.Millisecond)
	}
	return last
}

// Apache in front. It keeps the certificates and passes PHP on to the Apache of each site, which runs as the customer:
// a .htaccess file of one site can never reach the programs of another one.

var apacheMain = tmpl("apache-main", `# Written by the panel. Changes in this file are lost.
ServerRoot /etc/apache2
ServerName localhost
ServerTokens Prod
ServerSignature Off
TraceEnable Off
User www-data
Group www-data
Listen 80
Listen 443
PidFile {{.Run}}/apache.pid
DefaultRuntimeDir {{.Run}}
Mutex file:{{.Run}} default
ErrorLog {{.Log}}/apache.log
LogLevel warn
{{- range .Modules}}
LoadModule {{.}}_module /usr/lib/apache2/modules/mod_{{.}}.so
{{- end}}
LogFormat "%a - %u [%{%Y-%m-%dT%H:%M:%S%z}t] \"%r\" %>s %B \"%{Referer}i\" \"%{User-Agent}i\" %{ms}T" panel
Protocols h2 http/1.1
Timeout 300
KeepAlive On
KeepAliveTimeout 5
TypesConfig /etc/mime.types
AddDefaultCharset off
SSLProtocol -all +TLSv1.2 +TLSv1.3
SSLSessionTickets off
SSLSessionCache "shmcb:{{.Run}}/ssl(512000)"
SSLCipherSuite ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305
AddOutputFilterByType DEFLATE text/plain text/css text/html text/xml application/json application/javascript text/javascript application/xml image/svg+xml
ProxyRequests Off
ProxyPreserveHost On
<Directory />
	AllowOverride None
	Options None
	Require all denied
</Directory>
<Directory {{.Acme}}>
	Require all granted
</Directory>
<Directory {{.Etc}}/pages>
	Require all granted
</Directory>
Alias /.well-known/acme-challenge/ {{.Acme}}/.well-known/acme-challenge/
Alias /.panel/ {{.Etc}}/pages/
<VirtualHost *:80>
	ServerName nothing.invalid
	ErrorDocument 404 /.panel/nothing.html
	RedirectMatch 404 "^/(?!\.panel/|\.well-known/acme-challenge/)"
</VirtualHost>
<VirtualHost *:443>
	ServerName nothing.invalid
	SSLEngine on
	SSLCertificateFile {{.Certs}}/full.pem
	SSLCertificateKeyFile {{.Certs}}/key.pem
	ErrorDocument 404 /.panel/nothing.html
	RedirectMatch 404 "^/(?!\.panel/|\.well-known/acme-challenge/)"
</VirtualHost>
Include {{.Etc}}/apache/visitor.conf
IncludeOptional {{.Etc}}/apache/sites/*.conf
`)

var apacheSite = tmpl("apache-site", `# {{.S.Domain}} — written by the panel. Changes in this file are lost.
{{- define "head"}}
	ServerName {{.S.Domain}}
	{{- range .S.Aliases}}
	ServerAlias {{.}}
	{{- end}}
	CustomLog {{.Log}}/access.log panel
	ErrorLog {{.Log}}/error.log
{{- end}}
{{- define "body"}}
	{{- if .S.Behind}}
	RemoteIPHeader X-Forwarded-For
	RemoteIPInternalProxy{{range .S.Behind}} {{.}}{{end}}{{range .Known}} {{.}}{{end}}
	{{- end}}
	RewriteEngine On
{{.W.ApacheHeads}}
	{{- if .S.Suspended}}
	ErrorDocument 503 /.panel/{{if .S.Over}}traffic{{else}}suspended{{end}}.html
	RewriteRule ^/(?!\.panel/|\.well-known/acme-challenge/) - [R=503,L]
	{{- else}}
	{{- if .S.OnlyCloud}}
	RewriteCond %{ENV:panel_through} !=1
	{{- range .Old}}
	RewriteCond %{CONN_REMOTE_ADDR} !={{.}}
	{{- end}}
	RewriteRule ^/(?!\.panel/|\.well-known/acme-challenge/) - [F,L]
	{{- end}}
	{{- range .X.Moves}}
	{{- if .Host}}
	RewriteCond %{HTTP_HOST} "^{{.Host}}(:[0-9]+)?$" [NC]
	{{- end}}
	RewriteCond %{THE_REQUEST} "^\S+ (?:https?://[^/ ]+)?{{.Path}}{{.End}} "
	RewriteRule ^ "{{.ToRule}}{{if .Part}}%1{{end}}" [R={{.Code}},L,NE{{if .Drop}},QSD{{end}}]
	{{- end}}
	{{- if .S.Hotlink}}
	RewriteCond %{HTTP_REFERER} !^$
	RewriteCond %{HTTP_REFERER} "!^https?://({{.X.Own}})(:[0-9]+)?(/|$)" [NC]
	RewriteCond %{REQUEST_URI} "\.({{.X.Media}})$" [NC]
	RewriteRule ^ - [F,L]
	{{- end}}
	{{- if .W.Apache}}
	DocumentRoot {{.Root}}
	RewriteRule ^/(\.well-known/acme-challenge|\.panel)/ - [L]
{{.W.Apache}}
	{{- end}}
	{{- if not .To}}
	{{- with .Small}}
{{.Apache}}
	{{- end}}
	{{- end}}
	{{- range $code, $page := .S.Pages}}
	ErrorDocument {{$code}} {{$page}}
	{{- end}}
	{{- if .G.On}}
	{{- if not .G.Own}}
	ErrorDocument 403 {{.G.Page}}
	{{- end}}
	{{- end}}
	{{- if or .S.Block .S.Lock .G.On}}
	<Location "/">
		{{- if .S.Lock}}
		AuthType Basic
		AuthName "{{.S.Domain}}"
		AuthUserFile {{.Etc}}/logins
		{{- end}}
		<RequireAll>
			{{- range .S.Block}}
			Require not ip {{.}}
			{{- end}}
{{.G.Apache}}
			{{- if .S.Lock}}
			Require valid-user
			{{- end}}
		</RequireAll>
	</Location>
	{{- end}}
	{{- range .X.Folders}}
	<LocationMatch "^{{.Match}}">
		AuthType Basic
		AuthName "{{.Path}}"
		AuthUserFile {{.File}}
		<RequireAll>
			{{- range $.S.Block}}
			Require not ip {{.}}
			{{- end}}
{{$.G.Apache}}
			Require valid-user
		</RequireAll>
	</LocationMatch>
	{{- end}}
	{{- if or .S.Block .S.Lock .G.On}}
	<Location "/.well-known/acme-challenge/">
		Require all granted
	</Location>
	<Location "/.panel/">
		Require all granted
	</Location>
	{{- if .G.Own}}
	<Location "{{.G.Own}}">
		Require all granted
	</Location>
	{{- end}}
	{{- end}}
	{{- if .To}}
	RequestHeader unset X-Forwarded-For{{if not .S.Behind}} early{{end}}
	RequestHeader set X-Real-IP "%{REMOTE_ADDR}s"
	RequestHeader set X-Forwarded-Proto "%{REQUEST_SCHEME}s"
	{{- if .S.Sign}}
	RequestHeader unset CF-Connecting-IP
	{{- end}}
	{{- if .TLS}}
	SSLProxyEngine on
	SSLProxyVerify none
	SSLProxyCheckPeerName off
	SSLProxyCheckPeerCN off
	SSLProxyCheckPeerExpire off
	{{- end}}
	ProxyPass "/.well-known/acme-challenge/" "!"
	ProxyPass "/.panel/" "!"
	{{- if .Backs}}
	<Proxy "balancer://app{{.S.ID}}">
		{{- range .Backs}}
		{{- if .Weight}}
		BalancerMember "{{.URL}}" route={{.Name}} loadfactor={{.Weight}} upgrade=websocket timeout={{$.Time}} connectiontimeout=5 retry=15
		{{- end}}
		{{- end}}
		ProxySet lbmethod=byrequests failonstatus=502,504{{if .S.Stick}} stickysession=panel_target{{end}}
	</Proxy>
	{{- if .S.Stick}}
	Header add Set-Cookie "panel_target=.%{BALANCER_WORKER_ROUTE}e; Path=/; HttpOnly; SameSite=Lax" env=BALANCER_ROUTE_CHANGED
	{{- end}}
	ProxyPass "/" "balancer://app{{.S.ID}}/"
	{{- else}}
	ProxyPass "/" "{{.To}}/" upgrade=websocket timeout={{.Time}} connectiontimeout=5 retry=0
	{{- if .S.PHP.Version}}
	<If "%{HTTPS} == 'on'">
		Header edit Location "^http://({{.X.Own}})(/|$)" "https://$1$2"
	</If>
	{{- end}}
	{{- end}}
	{{- if not .S.PHP.Version}}
	{{- range $code := .X.Down}}
	ErrorDocument {{$code}} /.panel/down.html
	{{- end}}
	{{- end}}
	{{- else}}
	DocumentRoot {{.Root}}
{{.W.ApacheFiles}}
	<Directory {{.Root}}>
		Options SymLinksIfOwnerMatch{{if .S.Rules.List}} Indexes{{end}}
		AllowOverride None
		Require all granted
	</Directory>
	{{- end}}
	{{- end}}
	# After everything else, because the last word counts.
	<LocationMatch "/\.(?!well-known/|panel/)">
		Require all denied
	</LocationMatch>
{{- end}}
<VirtualHost *:80>
	{{- template "head" .}}
	{{- if .S.ForceHTTPS}}
	RewriteEngine On
	RewriteRule ^/(?!\.well-known/acme-challenge/) https://%{HTTP_HOST}%{REQUEST_URI} [R=301,L]
	{{- else}}
	{{- template "body" .}}
	{{- end}}
</VirtualHost>
<VirtualHost *:443>
	{{- template "head" .}}
	SSLEngine on
	SSLCertificateFile {{.Certs}}/full.pem
	SSLCertificateKeyFile {{.Certs}}/key.pem
	{{- template "body" .}}
</VirtualHost>
`)

func apacheBase(st *steps) error {
	text, err := render(apacheMain, map[string]any{"Run": brand.Run, "Log": brand.Log, "Acme": acmeDir, "Etc": brand.Etc, "Certs": certDir(0),
		"Modules": []string{"mpm_event", "authz_core", "authz_host", "authn_core", "authn_file", "authz_user", "auth_basic", "dir", "mime", "alias", "rewrite", "headers", "expires", "autoindex", "setenvif", "filter", "deflate", "socache_shmcb", "ssl", "http2", "proxy", "proxy_http", "proxy_balancer", "lbmethod_byrequests", "slotmem_shm", "remoteip"}})
	if err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(brand.Etc+"/apache/sites", 0o700), shutBase()); err != nil {
		return err
	}
	if err := st.put(brand.Etc+"/apache/apache.conf", text, 0o644); err != nil {
		return err
	}
	return st.put("/etc/systemd/system/"+webUnit("apache"), `# Written by the panel. Changes in this file are lost.
[Unit]
Description=`+brand.Name+` Apache
After=network.target

[Service]
Type=exec
ExecStart=/usr/sbin/apache2 -f `+brand.Etc+`/apache/apache.conf -DFOREGROUND
ExecReload=/usr/sbin/apache2 -f `+brand.Etc+`/apache/apache.conf -k graceful
Restart=on-failure
PrivateTmp=yes
ProtectSystem=full

[Install]
WantedBy=multi-user.target
`, 0o644)
}

func apacheVhost(st *steps, s *core.Site) error {
	d := map[string]any{"S": s, "Log": siteLog(s.ID), "Etc": siteEtc(s.ID), "Certs": certDir(s.ID), "Root": filepath.Join(siteDir(s), s.Public), "To": backTo(s), "Time": max(s.PHP.Time, 290) + 10}
	d["X"], d["G"], d["W"] = extrasOf(s), gateOf(s), rulesOf(s)
	d["Backs"], d["Small"] = backsOf(s), copiesOf(s)
	d["TLS"] = strings.HasPrefix(backTo(s), "https://")
	d["Old"], d["Known"] = oldOnes(s), believed()
	text, err := render(apacheSite, d)
	if err != nil {
		return err
	}
	return st.put(fmt.Sprintf("%s/apache/sites/%d.conf", brand.Etc, s.ID), text, 0o644)
}

// noRefs keeps a rewrite rule from filling something in where an address has a $ or %.
var noRefs = strings.NewReplacer("$", `\$`, "%", `\%`)

// backTo is the address behind the front, "" when the front reads the files itself.
func backTo(s *core.Site) string {
	switch {
	case s.Kind == core.KindProxy:
		return strings.TrimSuffix(s.Proxy, "/")
	case s.Kind.App() || s.Apache():
		return fmt.Sprintf("http://127.0.0.1:%d", s.App.Port)
	case s.LiteSpeed() && front() == "nginx":
		return fmt.Sprintf("http://127.0.0.1:%d", lsLocal)
	}
	return ""
}

// back is one of several targets of a proxy.
type back struct {
	URL, Scheme, Host, Name string
	Weight                  int
}

// Room is the weight in the words of LiteSpeed: how many visitors a target takes at once.
func (b back) Room() int { return 100 * b.Weight }

// backsOf are the targets when there is more than one.
func backsOf(s *core.Site) (out []back) {
	if s.Kind != core.KindProxy {
		return nil
	}
	for i, b := range s.Backs() {
		scheme, host, _ := strings.Cut(b.URL, "://")
		if u, err := url.Parse(b.URL); err == nil && u.Port() == "" {
			host += map[string]string{"http": ":80", "https": ":443"}[scheme]
		}
		out = append(out, back{b.URL, scheme, host, fmt.Sprintf("t%d", i+1), b.Weight})
	}
	return out
}

// LiteSpeed. The free and the paid one know the same settings; the free one reads them as text, the paid one as XML.

var lsMain = tmpl("ls-main", `# Written by the panel. Changes in this file are lost.
serverName {{.Host}}
user www-data
group www-data
priority 0
autoRestart 1
inMemBufSize 60M
swappingDir /tmp/lshttpd/swap
autoFix503 1
gracefulRestartTimeout 300
mime conf/mime.properties
showVersionNumber 0
useIpInProxyHeader 2
disableWebAdmin 1
indexFiles index.php, index.html, index.htm
{{- if .Lands}}
enableIpGeo 1
geoipDB {{.Lands}} {
  geoipDBName LAND_DB
  maxMindDBEnv {{.Visitor}} LAND_DB/visitor
}
{{- end}}

errorlog {{.Log}}/litespeed.log {
  logLevel WARN
  debugLevel 0
  rollingSize 10M
  enableStderrLog 1
}
accesslog /dev/null {
  rollingSize 0
}
expires {
  enableExpires 1
  expiresByType image/*=A604800,text/css=A604800,application/javascript=A604800,text/javascript=A604800,font/*=A604800
}
tuning {
  maxConnections 10000
  maxSSLConnections 10000
  connTimeout 300
  maxKeepAliveReq 10000
  keepAliveTimeout 5
  maxReqURLLen 32768
  maxReqHeaderSize 65536
  maxReqBodySize 2047M
  maxDynRespHeaderSize 32768
  maxDynRespSize 2047M
  totalInMemCacheSize 20M
  useSendfile 1
  enableGzipCompress 1
  enableDynGzipCompress 1
  gzipCompressLevel 6
  sslSessionCache 1
  quicEnable {{if .Quic}}1{{else}}0{{end}}
}
fileAccessControl {
  followSymbolLink 2
  checkSymbolLink 1
  requiredPermissionMask 000
  restrictedPermissionMask 000
}
accessDenyDir {
  dir /
  dir /dev/*
  dir {{.Etc}}/state/*
  dir {{.Etc}}/certs/*
}
accessControl {
  allow {{if .Alone}}ALL{{range .Trust}}, {{.}}T{{end}}{{else}}127.0.0.1T{{end}}
}
module cache {
  ls_enabled 1
  checkPrivateCache 1
  checkPublicCache 1
  maxCacheObjSize 10000000
  maxStaleAge 200
  qsCache 1
  reqCookieCache 1
  respCookieCache 1
  ignoreReqCacheCtrl 1
  ignoreRespCacheCtrl 0
  enableCache 0
  expireInSeconds 3600
  enablePrivateCache 0
  privateExpireInSeconds 3600
}
virtualhost nothing {
  vhRoot {{.Etc}}/pages
  configFile {{.Etc}}/litespeed/nothing.conf
  allowSymbolLink 0
  enableScript 0
  restrained 1
}
{{- range .Sites}}
virtualhost site{{.S.ID}} {
  vhRoot {{.Dir}}
  configFile {{.Etc}}/litespeed.conf
  allowSymbolLink 1
  enableScript 1
  restrained 1
  setUIDMode 0
}
{{- end}}
{{- define "maps"}}
{{- range .Sites}}
  map site{{.S.ID}} {{.Names}}
{{- end}}
  map nothing *
{{- end}}
{{- if .Alone}}
listener http {
  address *:80
  secure 0
  {{- template "maps" .}}
}
{{- if .V6}}
listener http6 {
  address [ANY]:80
  secure 0
  {{- template "maps" .}}
}
{{- end}}
{{- range .TLS}}
listener {{.Name}} {
  address {{.At}}:443
  secure 1
  keyFile {{$.Certs}}/key.pem
  certFile {{$.Certs}}/full.pem
  certChain 1
  sslProtocol 24
  enableQuic {{if $.Quic}}1{{else}}0{{end}}
  {{- template "maps" $}}
}
{{- end}}
{{- else}}
listener local {
  address 127.0.0.1:{{.Port}}
  secure 0
  {{- template "maps" .}}
}
{{- end}}
`)

type lsListener struct{ Name, At string }

var lsSite = tmpl("ls-site", `# {{.S.Domain}} — written by the panel. Changes in this file are lost.
docRoot {{.Root}}
enableGzip 1
index {
  useServer 0
  indexFiles {{.W.Index}}
  autoIndex {{if .S.Rules.List}}1{{else}}0{{end}}
}
{{- if and .Alone .W.Expires}}
expires {
  enableExpires 1
  expiresByType {{.W.Expires}}
}
{{- end}}
errorlog {{.Log}}/error.log {
  useServer 0
  logLevel WARN
  rollingSize 0
}
{{- if .Alone}}
accesslog {{.Log}}/access.log {
  useServer 0
  logFormat %a - %u [%{%Y-%m-%dT%H:%M:%S%z}t] "%r" %>s %B "%{Referer}i" "%{User-Agent}i" %T
  rollingSize 0
}
{{- end}}
{{- if .S.PHP.Version}}
extprocessor php{{.S.ID}} {
  type fcgi
  address uds:/{{.Run}}/php.sock
  maxConns {{.S.PHP.Children}}
  initTimeout {{.Time}}
  retryTimeout 0
  persistConn 0
  respBuffer 0
  autoStart 0
}
scripthandler {
  add fcgi:php{{.S.ID}} php
}
{{- else if .Backs}}
{{- $s := .S}}
{{- range .Backs}}
{{- if .Weight}}
extprocessor app{{$s.ID}}{{.Name}} {
  type proxy
  address {{if eq .Scheme "https"}}https://{{end}}{{.Host}}
  maxConns {{.Room}}
  initTimeout 5
  retryTimeout 0
  respBuffer 0
}
{{- end}}
{{- end}}
extprocessor app{{.S.ID}} {
  type loadbalancer
  workers {{.Workers}}
}
{{- else if .Back}}
extprocessor app{{.S.ID}} {
  type proxy
  address {{.Back}}
  maxConns 200
  initTimeout 300
  retryTimeout 0
  respBuffer 0
}
{{- end}}
{{- if .S.Lock}}
realm door {
  userDB {
    location {{.Etc}}/logins
  }
}
{{- end}}
{{- range .X.Folders}}
realm {{.Name}} {
  userDB {
    location {{.File}}
  }
}
{{- end}}
{{- if .S.Block}}
accessControl {
  allow ALL
  deny {{range $i, $n := .S.Block}}{{if $i}}, {{end}}{{$n}}{{end}}
}
{{- end}}
{{- if .Alone}}
vhssl {
  keyFile {{.Certs}}/key.pem
  certFile {{.Certs}}/full.pem
  certChain 1
  sslProtocol 24
  enableQuic {{if .Quic}}1{{else}}0{{end}}
}
{{- end}}
context /.well-known/acme-challenge/ {
  location {{.Acme}}/.well-known/acme-challenge/
  allowBrowse 1
}
{{- range .Small.LsFolders}}
context {{$.Small.At}}{{index . 0}}/ {
  location {{index . 1}}
  allowBrowse 1
  {{- with index . 2}}
  addMIMEType {{.}}
  {{- end}}
  {{- with $.Small.Realm}}
  realm {{.}}
  {{- end}}
  extraHeaders <<<END_headers
{{- if $.Alone}}
{{- range $.W.Heads}}
{{.Name}} {{.Value}}
{{- end}}
{{- end}}
Vary Accept
  END_headers
  rewrite {
    enable 0
  }
}
{{- end}}
context /.panel/ {
  location {{.Pages}}/
  allowBrowse 1
}
{{- $d := .}}
{{- define "lsheaders"}}
  {{- if .Alone}}
  extraHeaders <<<END_headers
{{- range .W.Heads}}
{{.Name}} {{.Value}}
{{- end}}
{{- if .S.Sign}}
RequestHeader unset CF-Connecting-IP
RequestHeader unset X-Forwarded-For
{{- end}}
  END_headers
  {{- end}}
{{- end}}
{{- if .Alone}}
{{- range .X.Folders}}
context {{.Path}}/ {
  {{- if and $d.Back (not $d.S.PHP.Version)}}
  type {{$d.Handler}}
  handler app{{$d.S.ID}}
  addDefaultCharset off
  {{- else}}
  location $DOC_ROOT{{.Path}}/
  allowBrowse 1
  {{- end}}
  realm {{.Name}}
  {{- template "lsheaders" $d}}
}
{{- end}}
{{- end}}
context / {
  {{- if and .Back (not .S.PHP.Version)}}
  type {{.Handler}}
  handler app{{.S.ID}}
  addDefaultCharset off
  {{- else}}
  location $DOC_ROOT/
  allowBrowse 1
  {{- with .S.Rules.Charset}}
  addDefaultCharset on
  defaultCharsetCustomized {{.}}
  {{- end}}
  {{- with .W.Kinds}}
  addMIMEType {{.}}
  {{- end}}
  {{- end}}
  {{- if .S.Lock}}
  realm door
  {{- end}}
  {{- template "lsheaders" .}}
}
{{- if and .Back (not .S.PHP.Version)}}
websocket / {
  address {{.Back}}
}
{{- if not .S.Suspended}}
{{- range .X.Down}}
errorpage {{.}} {
  url /.panel/down.html
}
{{- end}}
{{- end}}
{{- end}}
{{- if .S.Suspended}}
errorpage 503 {
  url /.panel/{{if .S.Over}}traffic{{else}}suspended{{end}}.html
}
{{- else}}
{{- range $code, $page := .S.Pages}}
errorpage {{$code}} {
  url {{$page}}
}
{{- end}}
{{- if and .Alone .G.On (not .G.Own)}}
errorpage 403 {
  url {{.G.Page}}
}
{{- end}}
{{- end}}
rewrite {
  enable 1
  autoLoadHtaccess {{if .S.PHP.Version}}1{{else}}0{{end}}
  rules <<<END_rules
{{.Dots}}
{{- with .Small.LsGuard}}
{{.}}
{{- end}}
{{- if not .Alone}}
RewriteCond %{HTTP:X-Forwarded-Proto} =https
RewriteRule .* - [E=HTTPS:on]
{{- end}}
RewriteRule ^/?\.(?!well-known/|panel/) - [F,L]
RewriteRule /\.(?!well-known/|panel/) - [F,L]
{{- if .Alone}}
{{- if .S.ForceHTTPS}}
RewriteCond %{HTTPS} !=on
RewriteCond %{REQUEST_URI} !^/\.well-known/acme-challenge/
RewriteRule .* https://%{HTTP_HOST}%{REQUEST_URI} [R=301,L]
{{- end}}
{{- if .S.Suspended}}
RewriteCond %{REQUEST_URI} !^/\.(panel|well-known)/
RewriteRule .* - [R=503,L]
{{- end}}
{{.G.LiteSpeed}}{{.X.LiteSpeed}}
{{- end}}
{{- if .W.Rewrite}}
RewriteRule ^/?\.(well-known/acme-challenge|panel)/ - [L]
{{.W.Rewrite}}
{{- end}}
{{- with .Small.LsRules}}
{{.}}
{{- end}}
  END_rules
}
`)

type lsData struct {
	S                                                   *core.Site
	Names, Dir, Root, Log, Run, Etc, Certs, Acme, Pages string
	Back                                                string
	Backs                                               []back
	Time                                                int
	Alone, Quic                                         bool
	Small                                               *copies
	X                                                   extras
	G                                                   gate
	W                                                   rules
}

// OpenLiteSpeed shows rules the address as it was written, but opens the file it means: /.panel/../page would pass a rule
// that leaves out /.panel/. No browser asks like that, so nobody gets anything that way.
const lsDots = "RewriteCond %{REQUEST_URI} \"/\\.\\.?(/|$)\"\nRewriteRule .* - [F,L]\n"

func (d lsData) Dots() string { return lsDots }

// Handler is the kind of program behind a proxy site.
func (d lsData) Handler() string {
	if len(d.Backs) > 0 {
		return "loadbalancer"
	}
	return "proxy"
}

// Workers names the targets for LiteSpeed. It gives the next visitor to the one with the most room left.
func (d lsData) Workers() string {
	var w []string
	for _, b := range d.Backs {
		if b.Weight > 0 {
			w = append(w, "proxy::app"+siteName(d.S.ID)+b.Name)
		}
	}
	return strings.Join(w, ", ")
}

// passing lists the old servers that still pass visitors on to some of the sites. What they say about a visitor is true.
func passing(sites []lsData) (out []string) {
	for _, d := range sites {
		for _, ip := range d.S.Behind {
			if ip, _, _ = strings.Cut(ip, "/"); !strings.Contains(ip, ":") && !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	slices.Sort(out)
	return out
}

// oldOnes are the bare addresses of the old servers that stand in front of a site after a move.
func oldOnes(s *core.Site) (out []string) {
	for _, ip := range s.Behind {
		ip, _, _ = strings.Cut(ip, "/")
		out = append(out, ip)
	}
	return out
}

// liteSpeedFiles writes the settings of LiteSpeed for all its sites. s is the one that changes just now.
func liteSpeedFiles(st *steps, s *core.Site) error {
	paid := hasWeb("litespeed")
	if !paid && !hasWeb("openlitespeed") {
		return nil
	}
	alone := front() == "openlitespeed" || front() == "litespeed"
	all, err := loadAll[core.Site]("sites")
	if err != nil {
		return err
	}
	all = append(all, doors()...)
	if s != nil {
		all = append(slices.DeleteFunc(all, func(o core.Site) bool { return o.ID == s.ID }), *s)
	}
	slices.SortFunc(all, func(a, b core.Site) int { return int(a.ID - b.ID) })
	var sites []lsData
	for _, o := range all {
		v := seen(o)
		if !alone && !v.LiteSpeed() || !exists(siteEtc(v.ID)) {
			continue
		}
		d := lsData{S: v, Names: strings.Join(v.Names(), ", "), Dir: siteDir(v), Root: filepath.Join(siteDir(v), v.Public), Log: siteLog(v.ID), Run: siteRun(v.ID), Etc: siteEtc(v.ID), Certs: certDir(v.ID),
			Acme: acmeDir, Pages: brand.Etc + "/pages", Time: v.PHP.Time + 5, Alone: alone, Quic: alone && http3For(v), X: extrasOf(v), G: gateOf(v), W: rulesOf(v), Small: copiesOf(v)}
		if d.Small != nil && alone { // with Nginx in front it asks for the passwords
			for _, f := range d.X.Folders {
				d.Small.Skip = append(d.Small.Skip, f.Match)
			}
			if len(v.Lock) > 0 {
				d.Small.Realm = "door"
			}
		}
		if !v.LiteSpeed() {
			d.Back = strings.TrimPrefix(backTo(v), "http://")
			if d.Backs = backsOf(v); len(d.Backs) > 0 {
				i := slices.IndexFunc(d.Backs, func(b back) bool { return b.Weight > 0 })
				d.Back = strings.TrimPrefix(d.Backs[i].URL, "http://") // for connections that stay open
			}
		}
		sites = append(sites, d)
	}
	host, _ := os.Hostname()
	main := map[string]any{"Host": host, "Log": brand.Log, "Etc": brand.Etc, "Certs": certDir(0), "Alone": alone, "Port": lsLocal, "Sites": sites, "V6": v6(), "Quic": alone && http3On(), "Trust": slices.Concat(believed(), passing(sites))}
	if tls := []lsListener{{"https", "*"}, {"https6", "[ANY]"}}; v6() {
		main["TLS"] = tls
	} else {
		main["TLS"] = tls[:1]
	}
	if alone && slices.ContainsFunc(sites, func(d lsData) bool { return d.G.On }) {
		main["Lands"], main["Visitor"] = landsPath(), lsVisitor
	}
	web := groupOf("www-data")
	put := func(name string, plain, paidText string) error {
		if paid {
			plain = paidText
		}
		return st.putFor(name, plain, 0o640, web)
	}
	nothing := lsData{S: &core.Site{Domain: "nothing"}, Alone: alone, Root: brand.Etc + "/pages", Acme: acmeDir, Pages: brand.Etc + "/pages"}
	text := `docRoot ` + brand.Etc + `/pages
enableGzip 1
context /.well-known/acme-challenge/ {
  location ` + acmeDir + `/.well-known/acme-challenge/
  allowBrowse 1
}
errorpage 404 {
  url /nothing.html
}
rewrite {
  enable 1
  rules <<<END_rules
RewriteCond %{REQUEST_URI} !^/(nothing\.html|\.well-known/)
RewriteRule .* - [R=404,L]
  END_rules
}
`
	for _, d := range []string{brand.Etc + "/litespeed", acmeDir + "/.well-known/acme-challenge"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := put(brand.Etc+"/litespeed/nothing.conf", text, lsXMLSite(nothing)); err != nil {
		return err
	}
	for _, d := range sites {
		text, err := render(lsSite, d)
		if err != nil {
			return err
		}
		if err := put(d.Etc+"/litespeed.conf", text, lsXMLSite(d)); err != nil {
			return err
		}
	}
	if text, err = render(lsMain, main); err != nil {
		return err
	}
	if paid {
		return st.put(lsRoot+"/conf/httpd_config.xml", lsXMLMain(host, alone, slices.Concat(believed(), passing(sites)), sites), 0o644)
	}
	return st.put(lsRoot+"/conf/httpd_config.conf", text, 0o640)
}

// node is one element of the settings of the paid LiteSpeed.
type node struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Kids    []node
}

func n(name, text string) node          { return node{XMLName: xml.Name{Local: name}, Text: text} }
func in(name string, kids ...node) node { return node{XMLName: xml.Name{Local: name}, Kids: kids} }

func asXML(v node) string {
	b, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return xml.Header + string(b) + "\n"
}

func lsXMLMain(host string, alone bool, trust []string, sites []lsData) string {
	hosts, maps := in("virtualHostList"), in("vhostMapList")
	add := func(name, root, conf, domains, script string) {
		hosts.Kids = append(hosts.Kids, in("virtualHost", n("name", name), n("vhRoot", root), n("configFile", conf), n("allowSymbolLink", "2"), n("enableScript", script), n("restrained", "1"), n("setUIDMode", "0")))
		maps.Kids = append(maps.Kids, in("vhostMap", n("vhost", name), n("domain", domains)))
	}
	for _, s := range sites {
		add("site"+siteName(s.S.ID), s.Dir, s.Etc+"/litespeed.conf", s.Names, "1")
	}
	add("nothing", brand.Etc+"/pages", brand.Etc+"/litespeed/nothing.conf", "*", "0")
	listeners := in("listenerList", in("listener", n("name", "local"), n("address", fmt.Sprintf("127.0.0.1:%d", lsLocal)), n("secure", "0"), maps))
	who, quic := "127.0.0.1T", "0"
	if alone && http3On() {
		quic = "1"
	}
	if alone {
		who = "ALL"
		for _, t := range trust {
			who += ", " + t + "T"
		}
		listeners = in("listenerList")
		for _, l := range []lsListener{{"", "*"}, {"6", "[ANY]"}} {
			if l.At == "*" || v6() {
				listeners.Kids = append(listeners.Kids, in("listener", n("name", "http"+l.Name), n("address", l.At+":80"), n("secure", "0"), maps),
					in("listener", n("name", "https"+l.Name), n("address", l.At+":443"), n("secure", "1"), maps, n("keyFile", certDir(0)+"/key.pem"), n("certFile", certDir(0)+"/full.pem"), n("certChain", "1"), n("sslProtocol", "24"), n("enableQuic", quic)))
			}
		}
	}
	return asXML(in("httpServerConfig", n("serverName", host), n("user", "www-data"), n("group", "www-data"), n("mime", "$SERVER_ROOT/conf/mime.properties"), n("showVersionNumber", "0"), n("useIpInProxyHeader", "2"), n("indexFiles", "index.php, index.html, index.htm"),
		in("logging", in("log", n("fileName", brand.Log+"/litespeed.log"), n("logLevel", "WARN"), n("debugLevel", "0"), n("rollingSize", "10M"))),
		in("tuning", n("maxConnections", "10000"), n("connTimeout", "300"), n("keepAliveTimeout", "5"), n("maxReqBodySize", "2047M"), n("maxDynRespSize", "2047M"), n("enableGzipCompress", "1"), n("enableDynGzipCompress", "1"), n("quicEnable", quic)),
		in("security", in("fileAccessControl", n("followSymbolLink", "2"), n("checkSymbolLink", "1")), in("accessControl", n("allow", who))),
		in("cache", in("storage", n("cacheStorePath", lsRoot+"/cachedata"))),
		in("htAccess", n("allowOverride", "0"), n("accessFileName", ".htaccess")), hosts, listeners))
}

func lsXMLSite(d lsData) string {
	v := in("virtualHostConfig", n("docRoot", d.Root), n("enableGzip", "1"), in("index", n("useServer", "0"), n("indexFiles", cmp.Or(d.W.Index, "index.html"))))
	rules := lsDots + d.Small.LsGuard() + "RewriteRule /?\\.(?!well-known/|panel/) - [F,L]\n"
	contexts := in("contextList", in("context", n("type", "NULL"), n("uri", "/.well-known/acme-challenge/"), n("location", d.Acme+"/.well-known/acme-challenge/"), n("allowBrowse", "1")), in("context", n("type", "NULL"), n("uri", "/.panel/"), n("location", d.Pages+"/"), n("allowBrowse", "1")))
	if d.S.ID == 0 {
		v.Kids = append(v.Kids, in("customErrorPages", in("errorPage", n("errCode", "404"), n("url", "/nothing.html"))), contexts,
			in("rewrite", n("enable", "1"), n("rules", "RewriteCond %{REQUEST_URI} !^/(nothing\\.html|\\.well-known/)\nRewriteRule .* - [R=404,L]")))
		return asXML(v)
	}
	logs := []node{in("log", n("useServer", "0"), n("fileName", d.Log+"/error.log"), n("logLevel", "WARN"), n("rollingSize", "0"))}
	if d.Alone {
		logs = append(logs, in("accessLog", n("useServer", "0"), n("fileName", d.Log+"/access.log"), n("rollingSize", "0")))
		quic := "0"
		if d.Quic {
			quic = "1"
		}
		v.Kids = append(v.Kids, in("vhssl", n("keyFile", d.Certs+"/key.pem"), n("certFile", d.Certs+"/full.pem"), n("certChain", "1"), n("sslProtocol", "24"), n("enableQuic", quic)))
	} else {
		rules += "RewriteCond %{HTTP:X-Forwarded-Proto} =https\nRewriteRule .* - [E=HTTPS:on]\n"
	}
	v.Kids = append(v.Kids, in("logging", logs...), in("htAccess", n("allowOverride", "31"), n("accessFileName", ".htaccess")))
	if d.S.PHP.Version != "" {
		v.Kids = append(v.Kids, in("extProcessorList", in("extProcessor", n("type", "fcgi"), n("name", "php"+siteName(d.S.ID)), n("address", "uds:/"+d.Run+"/php.sock"), n("maxConns", fmt.Sprint(d.S.PHP.Children)), n("initTimeout", fmt.Sprint(d.Time)), n("retryTimeout", "0"), n("respBuffer", "0"), n("autoStart", "0"))),
			in("scriptHandlerList", in("scriptHandler", n("suffix", "php"), n("type", "fcgi"), n("handler", "php"+siteName(d.S.ID)))))
	} else if d.Back != "" {
		list := in("extProcessorList")
		if len(d.Backs) > 0 {
			for _, b := range d.Backs {
				if b.Weight > 0 {
					list.Kids = append(list.Kids, in("extProcessor", n("type", "proxy"), n("name", "app"+siteName(d.S.ID)+b.Name), n("address", strings.TrimPrefix(b.URL, "http://")), n("maxConns", fmt.Sprint(b.Room())), n("initTimeout", "5"), n("retryTimeout", "0"), n("respBuffer", "0")))
				}
			}
			list.Kids = append(list.Kids, in("extProcessor", n("type", "loadbalancer"), n("name", "app"+siteName(d.S.ID)), n("workers", d.Workers())))
		} else {
			list.Kids = append(list.Kids, in("extProcessor", n("type", "proxy"), n("name", "app"+siteName(d.S.ID)), n("address", d.Back), n("maxConns", "200"), n("initTimeout", "300"), n("retryTimeout", "0"), n("respBuffer", "0")))
		}
		v.Kids = append(v.Kids, list,
			in("websocketList", in("websocket", n("uri", "/"), n("address", d.Back))))
		c := in("context", n("type", d.Handler()), n("uri", "/"), n("handler", "app"+siteName(d.S.ID)), n("addDefaultCharset", "off"))
		if d.S.Sign {
			c.Kids = append(c.Kids, n("extraHeaders", "RequestHeader unset CF-Connecting-IP\nRequestHeader unset X-Forwarded-For"))
		}
		contexts.Kids = append(contexts.Kids, c)
	}
	if d.Alone {
		if d.S.ForceHTTPS {
			rules += "RewriteCond %{HTTPS} !=on\nRewriteCond %{REQUEST_URI} !^/\\.well-known/acme-challenge/\nRewriteRule .* https://%{HTTP_HOST}%{REQUEST_URI} [R=301,L]\n"
		}
		if d.S.Suspended {
			rules += "RewriteCond %{REQUEST_URI} !^/\\.(panel|well-known)/\nRewriteRule .* - [R=503,L]\n"
		}
		rules += d.X.LiteSpeed()
		// With Nginx in front these are asked for there.
		var doors []node
		realm := func(name, file string) {
			doors = append(doors, in("realm", n("type", "file"), n("name", name), in("userDB", n("location", file))))
		}
		if len(d.S.Lock) > 0 {
			realm("door", d.Etc+"/logins")
		}
		for _, f := range d.X.Folders {
			realm(f.Name, f.File)
			c := in("context", n("type", "NULL"), n("uri", f.Path+"/"), n("location", "$DOC_ROOT"+f.Path+"/"), n("allowBrowse", "1"), n("realm", f.Name))
			if d.Back != "" && d.S.PHP.Version == "" {
				c = in("context", n("type", d.Handler()), n("uri", f.Path+"/"), n("handler", "app"+siteName(d.S.ID)), n("addDefaultCharset", "off"), n("realm", f.Name))
			}
			contexts.Kids = append(contexts.Kids, c)
		}
		if len(d.S.Lock) > 0 {
			if d.Back != "" && d.S.PHP.Version == "" {
				last := &contexts.Kids[slices.IndexFunc(contexts.Kids, func(c node) bool { return len(c.Kids) > 2 && c.Kids[1].Text == "/" })]
				last.Kids = append(last.Kids, n("realm", "door"))
			} else {
				contexts.Kids = append(contexts.Kids, in("context", n("type", "NULL"), n("uri", "/"), n("location", "$DOC_ROOT/"), n("allowBrowse", "1"), n("realm", "door")))
			}
		}
		deny := strings.Join(d.S.Block, ", ")
		v.Kids = append(v.Kids, in("security", in("accessControl", n("allow", "ALL"), n("deny", deny)), in("realmList", doors...)))
	}
	if d.W.Rewrite != "" {
		rules += "RewriteRule ^/?\\.(well-known/acme-challenge|panel)/ - [L]\n" + d.W.Rewrite
	}
	pages := in("customErrorPages")
	for _, code := range sortedKeys(d.S.Pages) {
		pages.Kids = append(pages.Kids, in("errorPage", n("errCode", code), n("url", d.S.Pages[code])))
	}
	if len(pages.Kids) > 0 && !d.S.Suspended {
		v.Kids = append(v.Kids, pages)
	}
	for i, f := range d.Small.LsFolders() {
		c := in("context", n("type", "NULL"), n("uri", d.Small.At+f[0]+"/"), n("location", f[1]), n("allowBrowse", "1"), n("extraHeaders", "Vary: Accept"), in("rewrite", n("enable", "0")))
		if f[2] != "" {
			c.Kids = append(c.Kids, n("addMIMEType", f[2]))
		}
		if d.Small.Realm != "" {
			c.Kids = append(c.Kids, n("realm", d.Small.Realm))
		}
		contexts.Kids = slices.Insert(contexts.Kids, i, c)
	}
	v.Kids = append(v.Kids, contexts, in("rewrite", n("enable", "1"), n("rules", rules+d.Small.LsRules())))
	return asXML(v)
}

// Installing

// putAway stops a web server that is not needed any more. LiteSpeed ends with an error when it is stopped soon after its
// start, and would stand in the list of broken services from then on.
func putAway(ctx context.Context, unit string) error {
	err := systemctl(ctx, "disable", "--now", unit)
	_ = systemctl(ctx, "reset-failed", unit)
	return err
}

func (e *Engine) afterOpenLiteSpeed(ctx context.Context, log func(string)) error {
	return liteSpeedUnit(ctx, "/run/openlitespeed.pid")
}

// liteSpeedUnit replaces the old kind of start script LiteSpeed brings along. The package starts a server with a page for
// administrators of its own, which would be a second way into this machine; the settings written here turn it off.
func liteSpeedUnit(ctx context.Context, pid string) error {
	_ = run(ctx, lsRoot+"/bin/lswsctrl", "stop")
	if _, err := write("/etc/systemd/system/lsws.service", `# Written by the panel. Changes in this file are lost.
[Unit]
Description=LiteSpeed web server
After=network.target

[Service]
Type=forking
PIDFile=`+pid+`
ExecStart=`+lsRoot+`/bin/lswsctrl start
ExecReload=`+lsRoot+`/bin/lswsctrl restart
ExecStop=`+lsRoot+`/bin/lswsctrl stop
Restart=on-failure
RestartSec=2
# It says 255 whenever it is stopped, which is no failure. By itself it is started again all the same.
SuccessExitStatus=255
RestartForceExitStatus=255

[Install]
WantedBy=multi-user.target
`, 0o644); err != nil {
		return err
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	_ = putAway(ctx, "lsws.service")
	return liteSpeedFiles(&steps{changed: map[string]bool{}}, nil)
}

func liteSpeedSource(ctx context.Context) error {
	ring := "/usr/share/keyrings/" + brand.Bin + "-litespeed.gpg"
	var keys []byte
	for _, f := range []string{"lst_debian_repo.gpg", "lst_repo.gpg"} {
		k, err := fetch(ctx, "https://rpms.litespeedtech.com/debian/"+f, 1<<20)
		if err != nil {
			return err
		}
		keys = append(keys, k...)
	}
	if _, err := write(ring, string(keys), 0o644); err != nil {
		return err
	}
	_, err := write("/etc/apt/sources.list.d/"+brand.Bin+"-litespeed.list", "deb [signed-by="+ring+"] https://rpms.litespeedtech.com/debian/ "+osRelease()["VERSION_CODENAME"]+" main\n", 0o644)
	return err
}

var reLicence = regexp.MustCompile(`^[A-Za-z0-9+/=-]{10,64}$`)

// installLiteSpeed fetches the paid LiteSpeed. The key belongs to the owner of the server.
func installLiteSpeed(ctx context.Context, key string, log func(string)) error {
	key = strings.TrimSpace(key)
	if !reLicence.MatchString(key) {
		return core.Bad("key", core.T("Enter the licence key (serial number) you got from LiteSpeed.", "LiteSpeed'den aldığınız lisans anahtarını (seri numarasını) yazın."))
	}
	if hasWeb("openlitespeed") {
		return core.Conflict(core.T("OpenLiteSpeed and LiteSpeed cannot be on the same server. Remove OpenLiteSpeed first.", "OpenLiteSpeed ile LiteSpeed aynı sunucuda bulunamaz. Önce OpenLiteSpeed'i kaldırın."))
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	page, err := fetch(ctx, "https://update.litespeedtech.com/ws/latest.php", 1<<16)
	if err != nil {
		return err
	}
	v := regexp.MustCompile(`LSWS_STABLE=([0-9]+)\.([0-9.]+)`).FindSubmatch(page)
	if v == nil {
		return errors.New("LiteSpeed did not name its newest version")
	}
	major, version := string(v[1]), string(v[1])+"."+string(v[2])
	dir, err := os.MkdirTemp("", "litespeed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	log("› LiteSpeed " + version)
	pack, err := fetch(ctx, "https://www.litespeedtech.com/packages/"+major+".0/lsws-"+version+"-ent-"+arch+"-linux.tar.gz", 200<<20)
	if err != nil {
		return err
	}
	if _, err := write(dir+"/lsws.tar.gz", string(pack), 0o600); err != nil {
		return err
	}
	if err := run(ctx, "tar", "xzf", dir+"/lsws.tar.gz", "-C", dir, "--strip-components=1"); err != nil {
		return err
	}
	if _, err := write(dir+"/serial.no", key+"\n", 0o600); err != nil {
		return err
	}
	// Answers for its installer: yes, folder, name, password, e-mail, user, group, ports …
	answers := strings.Join([]string{"yes", lsRoot, "admin", core.Password(), "", "root@localhost", "www-data", "www-data", "8088", "7080", "N", "", "N", "N", "N", "N"}, "\n") + "\n"
	if err := (cmd{name: "/bin/sh", args: []string{"./install.sh"}, dir: dir, in: strings.NewReader(answers), log: log, env: []string{"TERM=dumb"}}).run(ctx); err != nil {
		return core.Conflict(core.T("LiteSpeed was not installed. The log shows why; often the licence key is wrong or in use elsewhere.", "LiteSpeed kurulamadı. Nedeni günlükte; çoğu zaman lisans anahtarı yanlıştır ya da başka yerde kullanılıyordur.")).With(err)
	}
	if !hasWeb("litespeed") {
		return core.Conflict(core.T("LiteSpeed was not installed. The log shows why.", "LiteSpeed kurulamadı. Nedeni günlükte yazıyor."))
	}
	return liteSpeedUnit(ctx, "/tmp/lshttpd/lshttpd.pid")
}
