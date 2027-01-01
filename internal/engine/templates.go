package engine

import (
	"crypto/tls"
	"strings"
	"text/template"
)

func pair(cert, key string) error {
	_, err := tls.X509KeyPair([]byte(cert), []byte(key))
	return err
}

func tmpl(name, text string) *template.Template {
	return template.Must(template.New(name).Funcs(template.FuncMap{"lines": func(s string) []string { return strings.Split(strings.TrimSpace(s), "\n") }}).Parse(text))
}

var nginxBase = tmpl("base", `# Written by the panel. Changes in this file are lost.
log_format panel '$remote_addr - $remote_user [$time_iso8601] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time';
map $http_upgrade $panel_upgrade { default upgrade; '' ''; }
map $https $panel_https { default off; on on; }
# Which copy of a picture a browser wants. Cloudflare keeps one for everybody, so it gets the original.
map "$http_cf_ray|$http_accept" $panel_picture { default plain; "~^\|.*image/avif" avif; "~^\|.*image/webp" webp; }
map "$http_cf_ray|$http_accept" $panel_picture2 { default plain; "~^\|.*image/webp" webp; }
map $http_cookie$arg_nocache $panel_skip { default 0; ~*(wordpress_logged_in|wp-postpass|comment_author|woocommerce_items_in_cart|PHPSESSID|session) 1; }

server {
	listen 80 default_server;
	listen 443 ssl default_server;
{{- if .V6}}
	listen [::]:80 default_server;
	listen [::]:443 ssl default_server;
{{- end}}
{{- if .Quic}}
	# The only listeners with reuseport. Nginx refuses a second one for the same address.
	listen 443 quic reuseport default_server;
	{{- if .V6}}
	listen [::]:443 quic reuseport default_server;
	{{- end}}
	ssl_protocols TLSv1.2 TLSv1.3;
	ssl_early_data off;
	ssl_session_tickets off;
{{- end}}
	server_name _;
	server_tokens off;
	ssl_certificate {{.Certs}}/full.pem;
	ssl_certificate_key {{.Certs}}/key.pem;
	location ^~ /.well-known/acme-challenge/ { root {{.Acme}}; default_type text/plain; }
	location / { return 404; }
	error_page 404 /nothing.html;
	location = /nothing.html { internal; root {{.Etc}}/pages; }
}
include {{.Etc}}/nginx/*.conf;
`)

var nginxSite = tmpl("site", `# {{.S.Domain}} — written by the panel. Changes in this file are lost.
{{- $s := .S}}
{{- if .S.Rate}}
limit_req_zone $binary_remote_addr zone=rate{{.S.ID}}:5m rate={{.S.Rate}}r/s;
{{- end}}
{{- if .Backs}}
upstream panel_app{{.S.ID}} {
	zone panel_app{{.S.ID}} 64k;
	{{- if .S.Stick}}
	ip_hash;
	{{- end}}
	{{- range .Backs}}
	server {{.Host}} {{if .Weight}}weight={{.Weight}} max_fails=2 fail_timeout=15s{{else}}down{{end}};
	{{- end}}
}
{{- end}}
{{- if and .S.Cache .S.PHP.Version (eq .S.Web "nginx")}}
fastcgi_cache_path {{.Cache}}/{{.S.ID}} levels=1:2 keys_zone=cache{{.S.ID}}:10m max_size=512m inactive=60m use_temp_path=off;
{{- end}}
{{- if and .G.On (not .S.Suspended)}}
{{- range .G.Nets}}
geo $remote_addr $panel_net{{.Name}} { default 0;{{range .Nets}} {{.}} 1;{{end}} }
{{- end}}
map "$panel_land {{range .G.Nets}}$panel_net{{.Name}}{{end}} $request_method\n$http_user_agent\n$uri" $panel_gate{{.S.ID}} {
	volatile;
	default {{if .G.Stop}}1{{else}}0{{end}};
	{{- range .G.Lines}}
	"~{{.Match}}" {{if .Stop}}1{{else}}0{{end}};
	{{- end}}
}
{{- end}}
{{- with .W.N.Beside}}
{{.}}
{{- end}}
{{- if .S.Folders}}
map $uri $panel_door{{.S.ID}} {
	default {{if .S.Lock}}"{{.S.Domain}}"{{else}}off{{end}};
	{{- range .X.Folders}}
	"~^{{.Match}}" "{{.Path}}";
	{{- end}}
}
map $uri $panel_list{{.S.ID}} {
	default {{.Etc}}/logins;
	{{- range .X.Folders}}
	"~^{{.Match}}" {{.File}};
	{{- end}}
}
{{- end}}
{{- define "headers"}}
	{{- range lines .W.N.Heads}}
	{{.}}
	{{- end}}
{{- end}}
{{- define "copy"}}
		add_header Vary Accept always;
		{{- template "headers" .}}
		{{- if .S.PHP.Version}}
		expires {{or .W.N.Keep "7d"}};
		{{- end}}
{{- end}}
{{- define "gone"}}{{if .S.PHP.Version}}rewrite ^ /index.php last;{{else}}return 404;{{end}}{{end}}
{{- define "copies"}}
	{{- if .Small}}

	# Smaller copies of the pictures lie beside the site under the same names. One is given out only while its original is there.
	location ~* \.(?:jpe?g|png)$ { try_files /.panel/none @panel_$panel_picture; }
	location @panel_avif {
		root {{.Small.To}}/avif;
		disable_symlinks if_not_owner from={{.Small.Dir}};
		types { }
		default_type image/avif;
		{{- template "copy" .}}
		if (!-f "{{.Root}}$uri") { {{template "gone" .}} }
		try_files $uri @panel_$panel_picture2;
	}
	location @panel_webp {
		root {{.Small.To}}/webp;
		disable_symlinks if_not_owner from={{.Small.Dir}};
		types { }
		default_type image/webp;
		{{- template "copy" .}}
		if (!-f "{{.Root}}$uri") { {{template "gone" .}} }
		try_files $uri @panel_plain;
	}
	location @panel_plain {
		{{- template "copy" .}}
		try_files $uri {{if .S.PHP.Version}}/index.php?$args{{else}}=404{{end}};
	}
	{{- end}}
{{- end}}
{{- define "acme"}}
	location ^~ /.well-known/acme-challenge/ { root {{.Acme}}; default_type text/plain; auth_basic off; }
{{- end}}
{{- if .S.ForceHTTPS}}
server {
	listen 80;
	{{- if .V6}}
	listen [::]:80;
	{{- end}}
	server_name {{.Names}};
	server_tokens off;
	access_log {{.Log}}/access.log panel;
	{{- template "acme" .}}
	location / { return 301 https://$host$request_uri; }
}
{{- end}}
server {
	{{- if not .S.ForceHTTPS}}
	listen 80;
	{{- if .V6}}
	listen [::]:80;
	{{- end}}
	{{- end}}
	{{- if .H2}}
	listen 443 ssl;
	{{- if .V6}}
	listen [::]:443 ssl;
	{{- end}}
	http2 on;
	{{- else}}
	listen 443 ssl http2;
	{{- if .V6}}
	listen [::]:443 ssl http2;
	{{- end}}
	{{- end}}
	{{- if .Quic}}
	listen 443 quic;
	{{- if .V6}}
	listen [::]:443 quic;
	{{- end}}
	# What comes along with the first packet could be sent a second time by somebody else.
	ssl_early_data off;
	{{- end}}
	server_name {{.Names}};
	server_tokens off;
	root {{.Root}};
	access_log {{.Log}}/access.log panel;
	error_log {{.Log}}/error.log warn;
	client_max_body_size {{.Body}}m;

	ssl_certificate {{.Certs}}/full.pem;
	ssl_certificate_key {{.Certs}}/key.pem;
	ssl_protocols TLSv1.2 TLSv1.3;
	ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305;
	ssl_prefer_server_ciphers off;
	ssl_session_cache shared:panel:10m;
	ssl_session_tickets off;

	{{- template "headers" .}}
	{{- if .S.Behind}}
	{{- range .S.Behind}}
	set_real_ip_from {{.}};
	{{- end}}
	{{- range .Known}}
	set_real_ip_from {{.}};
	{{- end}}
	real_ip_header X-Forwarded-For;
	{{- end}}

	# A link of one customer never leads to the files of another one.
	disable_symlinks if_not_owner from={{.Root}};
	{{- template "acme" .}}
	location ^~ /.panel/ { internal; alias {{.Pages}}/; auth_basic off; }
	location ~ /\.(?!well-known/) { deny all; }
	{{- if .S.Suspended}}
	error_page 503 /.panel/{{if .S.Over}}traffic{{else}}suspended{{end}}.html;
	location / { return 503; }
}
	{{- else}}
	{{- if .S.OnlyCloud}}
	set $panel_direct $panel_through$uri;
	{{- range .Old}}
	if ($realip_remote_addr = "{{.}}") { set $panel_direct 1; }
	{{- end}}
	if ($panel_direct ~ "^0(?!/\.well-known/acme-challenge/)") { return 403; }
	{{- end}}
	{{- if or .G.On .W.N.Inside}}
	# Only what the visitor asked for is judged, not where the site leads it afterwards (index.php, error pages).
	uninitialized_variable_warn off;
	set $panel_first "$panel_in";
	set $panel_in 1;
	{{- end}}
	{{- if .G.On}}
	error_page 418 =403 {{.G.Page}};
	set $panel_stop "$panel_first$panel_gate{{.S.ID}}";
	if ($panel_stop = 1) { return 418; }
	{{- end}}
	{{- range .S.Block}}
	deny {{.}};
	{{- end}}
	{{- if .S.Folders}}
	auth_basic $panel_door{{.S.ID}};
	auth_basic_user_file $panel_list{{.S.ID}};
	{{- else if .S.Lock}}
	auth_basic "{{.S.Domain}}";
	auth_basic_user_file {{.Etc}}/logins;
	{{- end}}
	{{- if .S.Rate}}
	limit_req zone=rate{{.S.ID}} burst={{.S.Rate}}0 nodelay;
	limit_req_status 429;
	{{- end}}
	{{- if .Waf}}
	modsecurity on;
	modsecurity_rules_file {{.WafRules}};
	{{- end}}
	gzip on;
	gzip_vary on;
	gzip_proxied any;
	gzip_min_length 1024;
	gzip_types text/plain text/css text/xml application/json application/javascript application/xml application/rss+xml image/svg+xml;
	{{- if .X.Moves}}
	set $panel_at $host$request_uri;
	{{- range .X.Moves}}
	if ($panel_at ~ "^{{or .Host "[^/]*"}}{{.Path}}{{.Tail}}$") { return {{.Code}} "{{.To}}{{if .Rest}}$1{{end}}"; }
	{{- end}}
	{{- end}}
	{{- if .S.Hotlink}}
	valid_referers none blocked server_names{{range .S.Friends}} {{.}}{{end}};
	set $panel_foreign $invalid_referer$uri;
	if ($panel_foreign ~* "^1.*\.({{.X.Media}})$") { return 403; }
	{{- end}}
	{{- range $code, $page := .S.Pages}}
	error_page {{$code}} {{$page}};
	{{- end}}
	{{- if .S.Nginx}}

	# Written by an administrator
	{{- range lines .S.Nginx}}
	{{.}}
	{{- end}}
	{{- end}}
	{{- if .W.N.Inside}}

	# Rules of the site
	{{- range lines .W.N.Inside}}
	{{.}}
	{{- end}}
	{{- end}}
	{{- if .To}}

	location / {
		proxy_pass {{.To}};
		{{- if .S.PHP.Version}}
		proxy_redirect http://$host/ $scheme://$host/;
		{{- end}}
		{{- if .Backs}}
		proxy_connect_timeout 5s;
		proxy_next_upstream error timeout http_502 http_504;
		proxy_next_upstream_tries 3;
		{{- end}}
		proxy_http_version 1.1;
		proxy_set_header Host $host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header X-Forwarded-Host $host;
		{{- if .S.Sign}}
		proxy_set_header CF-Connecting-IP "";
		{{- end}}
		proxy_set_header Upgrade $http_upgrade;
		proxy_set_header Connection $panel_upgrade;
		proxy_read_timeout {{if .S.PHP.Version}}{{.Time}}{{else}}300{{end}}s;
		proxy_buffer_size 16k;
		proxy_buffers 8 16k;
	}
	{{- if not .S.PHP.Version}}
	{{- range $code := .X.Down}}
	error_page {{$code}} /.panel/down.html;
	{{- end}}
	{{- end}}
	{{- else if .S.PHP.Version}}
	index {{.W.Index}};

	location / { try_files $uri $uri/ /index.php?$args; }
	# With disable_symlinks Nginx has to open a file to see that it is there, and programs of careful people can only be
	# read by themselves. Here nothing is sent by Nginx: PHP runs as the customer, and the start page of a folder is looked
	# up once more at its own address.
	location ~ /$ {
		disable_symlinks off;
		try_files $uri $uri/ /index.php?$args;
	}
	location ~ \.php$ {
		disable_symlinks off;
		try_files $uri =404;
		include fastcgi_params;
		fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
		fastcgi_param HTTP_PROXY "";
		{{- if .Quic}}
		fastcgi_param HTTP_HOST $host; # HTTP/3 has no line of this name
		{{- end}}
		fastcgi_pass unix:{{.Run}}/php.sock;
		fastcgi_index index.php;
		fastcgi_read_timeout {{.Time}}s;
		fastcgi_buffer_size 32k;
		fastcgi_buffers 16 16k;
		{{- if .S.Cache}}
		set $skip $panel_skip;
		if ($request_method !~ ^(GET|HEAD)$) { set $skip 1; }
		if ($request_uri ~* "/wp-admin/|/wp-login|/xmlrpc|/cart|/checkout|/my-account|/admin") { set $skip 1; }
		fastcgi_cache cache{{.S.ID}};
		fastcgi_cache_key $scheme$request_method$host$request_uri;
		fastcgi_cache_valid 200 301 10m;
		fastcgi_cache_bypass $skip;
		fastcgi_no_cache $skip;
		fastcgi_cache_use_stale error timeout updating http_500;
		fastcgi_cache_lock on;
		{{- template "headers" .}}
		add_header X-Cache $upstream_cache_status always;
		{{- end}}
	}
	{{- template "copies" .}}
	location ~* \.(css|js|jpg|jpeg|png|gif|ico|svg|webp|avif|woff2?|ttf|mp4|webm)$ { expires {{or .W.N.Keep "7d"}}; try_files $uri /index.php?$args; }
	{{- else}}
	index {{.W.Index}};

	location / { try_files $uri $uri/ $uri.html =404; }
	{{- template "copies" .}}
	{{- end}}
}
{{- end}}
`)

var unitFile = tmpl("unit", `# {{.S.Domain}} — written by the panel. Changes in this file are lost.
[Unit]
Description={{.Name}} {{.S.Domain}}
After=network.target
StartLimitIntervalSec=120
StartLimitBurst=10

[Service]
Type={{.Type}}
{{- if .Sessions}}
ExecStartPre=-/bin/mkdir -p -m 0700 {{.Sessions}}
{{- end}}
ExecStart={{.Start}}
{{- if .S.Apache}}
ExecStartPost=/usr/sbin/apache2 -f {{.Etc}}/apache.conf -k start
{{- end}}
{{- if .Reload}}
ExecReload=/bin/kill -USR2 $MAINPID
OOMPolicy=continue
{{- end}}
WorkingDirectory={{.Dir}}
EnvironmentFile={{.Etc}}/env
# Also when it ended in order: another program of the same customer can tell it to.
Restart=always
RestartSec=3
TimeoutStopSec=20
StandardOutput=append:{{.Log}}/app.log
StandardError=append:{{.Log}}/app.log
{{- if .Bind}}
SocketBindAllow=tcp:{{.Bind}}
SocketBindDeny=any
{{- end}}
{{- range .Sandbox}}
{{.}}
{{- end}}

[Install]
WantedBy=multi-user.target
`)

var fpmFile = tmpl("fpm", `; {{.S.Domain}} — written by the panel. Changes in this file are lost.
[global]
pid = {{.Run}}/fpm.pid
error_log = {{.Log}}/app.log
log_level = warning
daemonize = no

[site]
listen = {{.Run}}/php.sock
listen.mode = 0666
pm = ondemand
pm.max_children = {{.S.PHP.Children}}
pm.process_idle_timeout = 30s
pm.max_requests = 1000
request_terminate_timeout = {{.S.PHP.Time}}s
catch_workers_output = yes
clear_env = no
security.limit_extensions = .php
php_admin_value[error_log] = {{.Log}}/app.log
{{- if not .S.PHP.Exec}}
php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec,dl
{{- end}}
`)

var apacheFile = tmpl("apache", `# {{.S.Domain}} — written by the panel. Changes in this file are lost.
# This Apache runs as the customer, so .htaccess files can do everything without reaching anybody else.
ServerRoot /etc/apache2
ServerName {{.S.Domain}}
ServerTokens Prod
ServerSignature Off
Listen 127.0.0.1:{{.Port}}
PidFile {{.Run}}/apache.pid
DefaultRuntimeDir {{.Run}}
Mutex file:{{.Run}} default
ErrorLog {{.Log}}/app.log
LogLevel warn
{{- range $m := .S.ApacheModules}}
LoadModule {{$m}}_module /usr/lib/apache2/modules/mod_{{$m}}.so
{{- end}}
StartServers 1
ServerLimit 6
ThreadsPerChild 8
MinSpareThreads 4
MaxSpareThreads 16
MaxRequestWorkers 48
Timeout {{.S.PHP.Time}}
TypesConfig /etc/mime.types
AccessFileName .htaccess
{{.W.ApacheFiles}}DocumentRoot {{.Root}}
RemoteIPHeader X-Real-IP
RemoteIPInternalProxy 127.0.0.1
SetEnvIf X-Forwarded-Proto https HTTPS=on
{{- with .W.Behind}}
RewriteEngine On
{{.}}
{{- end}}
<LocationMatch "/\.(?!well-known/)">
	Require all denied
</LocationMatch>
<Directory />
	AllowOverride None
	Require all denied
</Directory>
<Directory {{.Root}}>
	Options SymLinksIfOwnerMatch{{if .S.Rules.List}} Indexes{{end}}
	AllowOverride All
	Require all granted
</Directory>
{{- range $code, $page := .S.Pages}}
ErrorDocument {{$code}} {{$page}}
{{- end}}
{{- with .Small}}
{{.Apache}}
{{- end}}
<FilesMatch "^\.ht">
	Require all denied
</FilesMatch>
<FilesMatch "\.php$">
	<If "-f %{REQUEST_FILENAME}">
		SetHandler "proxy:unix:{{.Run}}/php.sock|fcgi://localhost"
	</If>
</FilesMatch>
`)

const look = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{title}}</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;font:16px/1.6 system-ui,sans-serif;background:light-dark(#f4f6f8,#1a1d21);color:light-dark(#272b31,#edeff2)}main{max-width:30rem;padding:2rem;text-align:center}h1{font-size:1.6rem;letter-spacing:-.02em;margin:0 0 .5rem}p{margin:.3rem 0;color:light-dark(#59626d,#abb3be)}</style><main><h1>{{title}}</h1>{{text}}</main></html>
`

func page(title, text string) string {
	return strings.NewReplacer("{{title}}", title, "{{text}}", text).Replace(look)
}

var pages = map[string]string{
	"welcome.html":   page("{{domain}}", "<p>This site is ready. Upload your files and this page is gone.</p><p>Bu site hazır. Dosyalarınızı yükleyin, bu sayfa kaybolur.</p>"),
	"nothing.html":   page("Nothing here yet", "<p>This name leads to the server, but no site uses it.</p><p>Bu ad sunucuya ulaşıyor ama onu kullanan bir site yok.</p>"),
	"blocked.html":   page("This page is not open to you", "<p>The owner of the site decides from where it can be opened.</p><p>Bu sayfa size açık değil. Nereden açılabileceğine site sahibi karar verir.</p>"),
	"traffic.html":   page("This site is back soon", "<p>It had more visitors this month than its package allows. It opens again on the first of the next month.</p><p>Bu site, paketinin izin verdiğinden çok ziyaret aldı. Gelecek ayın ilk günü yeniden açılır.</p>"),
	"suspended.html": page("This site is paused", "<p>Please contact the owner of the site.</p><p>Bu site duraklatıldı. Lütfen site sahibine ulaşın.</p>"),
	"down.html":      page("The app is not answering", "<p>It is starting or has stopped. Please try again in a moment.</p><p>Uygulama başlıyor ya da durmuş. Lütfen biraz sonra yeniden deneyin.</p>"),
}
