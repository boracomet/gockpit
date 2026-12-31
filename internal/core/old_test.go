package core

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// packed makes a .tar.gz the way tar does. A value that begins with -> is a link.
func packed(files map[string]string) []byte {
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	w := tar.NewWriter(g)
	for _, n := range slices.Sorted(maps.Keys(files)) {
		if to, ok := strings.CutPrefix(files[n], "->"); ok {
			_ = w.WriteHeader(&tar.Header{Name: n, Linkname: to, Typeflag: tar.TypeSymlink, Mode: 0o777})
			continue
		}
		_ = w.WriteHeader(&tar.Header{Name: n, Size: int64(len(files[n])), Typeflag: tar.TypeReg, Mode: 0o644})
		_, _ = io.WriteString(w, files[n])
	}
	_ = w.Close()
	_ = g.Close()
	return b.Bytes()
}

func readOld(t *testing.T, files map[string]string) *Old {
	t.Helper()
	b, err := OpenBundle(packed(files))
	if err != nil {
		t.Fatal(err)
	}
	return b.ReadOld()
}

// tell writes a site short.
func tell(s OldSite) string {
	x := s.Site
	out := []string{string(x.Kind), x.Domain}
	add := func(k string, v any) {
		if t := fmt.Sprint(v); t != "" && t != "[]" && t != "map[]" && t != "0" && t != "false" {
			out = append(out, k+"="+t)
		}
	}
	add("names", strings.Join(x.Aliases, ","))
	add("main", x.Main)
	add("php", x.PHP.Version)
	add("folder", s.Folder)
	if x.Public != "public" {
		add("public", x.Public)
	}
	add("proxy", x.Proxy)
	add("targets", strings.Join(x.Targets, ","))
	add("stick", x.Stick)
	add("https", x.ForceHTTPS)
	for _, r := range x.Redirects {
		out = append(out, fmt.Sprintf("send=%s%s>%s:%d", r.Name, r.From, r.To, r.Code))
	}
	for _, l := range x.Lock {
		out = append(out, "lock="+l.Name)
	}
	for _, f := range x.Folders {
		out = append(out, "door="+f.Path+":"+f.Logins[0].Name)
	}
	for _, g := range x.Gate.Rules {
		out = append(out, "gate="+g.Do+g.Path+":"+strings.Join(g.From, ","))
	}
	add("rate", x.Rate)
	add("upload", x.PHP.Upload)
	add("follow", x.Rules.Follow)
	for _, h := range x.Rules.Headers {
		out = append(out, "head="+h.Name+":"+h.Value)
	}
	for c, p := range x.Pages {
		out = append(out, "page="+c+p)
	}
	for _, k := range x.Rules.Keep {
		out = append(out, fmt.Sprintf("keep=%s%d", k.Type, k.Time))
	}
	if m := strings.TrimSpace(x.Rules.Apache(true)); m != "" {
		out = append(out, "rules="+strings.ReplaceAll(strings.NewReplacer("PT,", "", brake, "", "%{DOCUMENT_ROOT}%{REQUEST_URI}", "%F", "RewriteCond", "?", "RewriteRule", "!").Replace(m), "\n", " "))
	}
	add("own", strings.Count(x.Nginx, "location"))
	add("why", s.Why.EN)
	return strings.Join(out, " ")
}

const wordpressNginx = `
# WordPress, as in a hundred guides
server {
    listen 80;
    listen [::]:80;
    server_name blog.example www.blog.example;
    return 301 https://blog.example$request_uri;
}
server {
    listen 443 ssl http2;
    server_name www.blog.example;
    ssl_certificate /etc/letsencrypt/live/blog.example/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/blog.example/privkey.pem;
    return 301 https://blog.example$request_uri;
}
server {
    listen 443 ssl http2;
    server_name blog.example;
    root /var/www/blog;
    index index.php index.html;
    ssl_certificate /etc/letsencrypt/live/blog.example/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/blog.example/privkey.pem;
    include /etc/letsencrypt/options-ssl-nginx.conf;
    client_max_body_size 64M;
    add_header Strict-Transport-Security "max-age=31536000" always;
    location / { try_files $uri $uri/ /index.php?$args; }
    location ~ \.php$ {
        include snippets/fastcgi-php.conf;
        fastcgi_pass unix:/run/php/php8.2-fpm.sock;
        fastcgi_read_timeout 300;
    }
    location = /favicon.ico { log_not_found off; access_log off; }
    location = /xmlrpc.php { deny all; }
    location ~* \.(js|css|png|jpg|gif|ico)$ { expires 30d; log_not_found off; }
    location ~ /\.ht { deny all; }
    location ~ ^/wp-login\.php$ {
        allow 203.0.113.7;
        allow 198.51.100.0/24;
        deny all;
        fastcgi_pass unix:/run/php/php8.2-fpm.sock;
    }
    rewrite ^/eski/(.*)$ /yeni/$1 permanent;
}
`

func TestOldNginx(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"WordPress", wordpressNginx,
			`php blog.example names=www.blog.example main=bare php=8.2 folder=/var/www/blog https=true upload=64 head=Strict-Transport-Security:max-age=31536000 keep=2592000 rules=! ^/eski/(.*)$ /yeni/$1 [R=301,L] ? %F !-f ? %F !-d ! ^/favicon\.ico$ - [R=404,L] ! ^/xmlrpc\.php$ - [F,L] ? %F !-f ? %F !-d ! \.(js|css|png|jpg|gif|ico)$ - [R=404,NC,L] ? %{REMOTE_ADDR} !=203.0.113.7 ? %{REMOTE_ADDR} !^198\.51\.100\. ! ^/wp-login\.php$ - [F,L] ? %F !-f ? %F !-d ! ^/ /index.php [L]`},
		{"Laravel", `server {
    listen 80 default_server;
    server_name app.example;
    set $base /srv/app/current;
    root $base/public;
    add_header X-Frame-Options "SAMEORIGIN";
    index index.php;
    charset utf-8;
    location / { try_files $uri $uri/ /index.php?$query_string; }
    location = /robots.txt { access_log off; log_not_found off; }
    error_page 404 /index.php;
    location ~ ^/index\.php(/|$) {
        fastcgi_pass unix:/var/run/php/php8.3-fpm.sock;
        fastcgi_param SCRIPT_FILENAME $realpath_root$fastcgi_script_name;
        fastcgi_param PHP_VALUE "upload_max_filesize=20M \n post_max_size=25M";
        include fastcgi_params;
        fastcgi_hide_header X-Powered-By;
    }
    location ~ /\.(?!well-known).* { deny all; }
}`, `php app.example php=8.3 folder=/srv/app/current/public upload=25 head=X-Frame-Options:SAMEORIGIN head=X-Powered-By: page=404/index.php rules=? %F !-f ? %F !-d ! ^/robots\.txt$ - [R=404,L] ? %F !-f ? %F !-d ! ^/ /index.php [L]`},
		{"program behind it, elsewhere", `
map $http_upgrade $connection_upgrade { default upgrade; '' close; }
limit_req_zone $binary_remote_addr zone=api:10m rate=20r/s;
upstream chat { ip_hash; server 10.0.0.2:3000 weight=3; server 10.0.0.3:3000; server 10.0.0.4:3000 down; }
server {
    listen 443 ssl;
    server_name chat.example;
    limit_req zone=api burst=40 nodelay;
    location / {
        proxy_pass http://chat;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_set_header Host $host;
    }
    location /api/ { proxy_pass http://10.0.0.9:4000/; }
}`, `proxy chat.example proxy=http://10.0.0.2:3000 targets=http://10.0.0.2:3000 3,http://10.0.0.3:3000 1,http://10.0.0.4:3000 0 stick=true rate=20 own=1`},
		{"program on the old server", `server { server_name shop.example; location / { proxy_pass http://localhost:3000; proxy_set_header Host $host; } }`, `node shop.example`},
		{"Django behind a socket", `upstream django { server unix:/run/gunicorn.sock fail_timeout=0; }
server { listen 80; server_name py.example; location /static/ { alias /srv/py/static/; } location / { try_files $uri @app; } location @app { proxy_pass http://django; } }`, `python py.example`},
		{"certbot", `server {
    root /var/www/karl; index index.html; server_name karl.example www.karl.example;
    location / { try_files $uri $uri/ =404; }
    listen 443 ssl; # managed by Certbot
    ssl_certificate /etc/letsencrypt/live/karl.example/fullchain.pem; # managed by Certbot
}
server {
    if ($host = www.karl.example) { return 301 https://$host$request_uri; } # managed by Certbot
    if ($host = karl.example) { return 301 https://$host$request_uri; } # managed by Certbot
    listen 80; server_name karl.example www.karl.example;
    return 404; # managed by Certbot
}`, `static karl.example names=www.karl.example folder=/var/www/karl https=true`},
		{"old domains", `server { listen 80; server_name yeni.example; root /srv/yeni; }
server { listen 80; server_name eski.example www.eski.example; return 301 http://yeni.example$request_uri; }
server { listen 80; server_name baska.example; return 302 https://dis.example/hosgeldin; }`,
			"static yeni.example names=eski.example,www.eski.example folder=/srv/yeni send=eski.example/*>http://yeni.example/*:301 send=www.eski.example/*>http://yeni.example/*:301\nstatic baska.example send=/*>https://dis.example/hosgeldin/:302"},
		{"single page", `server { server_name spa.example; root /srv/spa/dist; location / { try_files $uri $uri/ /index.html; } location /assets/ { expires 1y; add_header Cache-Control "public, immutable"; } }`,
			`static spa.example folder=/srv/spa/dist head=Cache-Control:public, immutable keep=31536000 rules=? %F !-f ? %F !-d ! ^/ /index.html [L]`},
		{"maps", `map $uri $target { /a /b; ~^/c/(.*)$ /d/$1; default ""; }
map $http_user_agent $bad { default 0; ~*semrush 1; }
geo $enemy { default 0; 192.0.2.0/24 1; }
server { server_name map.example; root /srv/m; if ($bad) { return 403; } if ($enemy) { return 403; } if ($target) { return 301 $target; } }`,
			`static map.example folder=/srv/m gate=block:192.0.2.0/24 rules=? %{HTTP_USER_AGENT} semrush [NC] ! ^/ - [F,L] ? %{REQUEST_URI} =/a ! ^/ /b? [R=301,L] ? %{REQUEST_URI} ^/c/(.*)$ ! ^/ /d/%1? [R=301,L]`},
		{"order of places", `server { server_name o.example; root /srv/o; location / { return 301 https://neu.example$request_uri; } location /bleibt/ { autoindex off; } location = /eins { return 410; } }`,
			`static o.example folder=/srv/o rules=! ^/eins$ - [G,L] ! ^/bleibt/ - [L] ! ^/ https://neu.example%{REQUEST_URI} [R=301,L]`},
		{"PHP without a front page, www over http", `server { listen 80; server_name www.p.example; return 301 http://p.example$request_uri; }
server { listen 80; server_name p.example; root /srv/p; location / { try_files $uri $uri/ =404; } location /neu { return 301 /alt; }
	location ~ \.php$ { include fastcgi.conf; fastcgi_param REQUEST_URI $request_uri; fastcgi_param SERVER_PROTOCOL $server_protocol; fastcgi_pass unix:/run/php/php8.4-fpm.sock; } }`,
			`php p.example names=www.p.example main=bare php=8.4 folder=/srv/p rules=! \.php$ - [L] ! ^/neu /alt? [R=301,L] ? %F !-f ? %F !-d ! ^/ - [R=404,L]`},
		{"names", `server { listen 8080; server_name .stern.example ~^www\d+\.x$ 10.0.0.1 _; root /srv/s; }
server { listen 80 default_server; server_name _; root /var/www/html; }`,
			"static stern.example names=*.stern.example folder=/srv/s\nstatic  folder=/var/www/html why=This block has no name. It answers whoever asks for a name nobody else has."},
	} {
		b, _ := OpenBundle([]byte(c.in))
		o := b.ReadOld()
		var got []string
		for _, s := range o.Sites {
			got = append(got, tell(s))
		}
		if g := strings.Join(got, "\n"); g != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, g, c.want)
			for _, s := range o.Sites {
				for _, l := range s.Lines {
					t.Logf("%d %-8s %s — %s", l.At, l.State, l.Text, l.Note.EN)
				}
			}
		}
	}
}

func TestOldApache(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"WordPress", `
<VirtualHost *:80>
    ServerName blog.example
    ServerAlias www.blog.example
    DocumentRoot /var/www/blog
    RewriteEngine on
    RewriteCond %{SERVER_NAME} =blog.example [OR]
    RewriteCond %{SERVER_NAME} =www.blog.example
    RewriteRule ^ https://%{SERVER_NAME}%{REQUEST_URI} [END,NE,R=permanent]
</VirtualHost>
<IfModule mod_ssl.c>
<VirtualHost *:443>
    ServerName blog.example
    ServerAlias www.blog.example
    ServerAdmin webmaster@blog.example
    DocumentRoot /var/www/blog
    <Directory /var/www/blog>
        Options FollowSymLinks
        AllowOverride All
        Require all granted
    </Directory>
    <FilesMatch \.php$>
        SetHandler "proxy:unix:/run/php/php8.1-fpm.sock|fcgi://localhost"
    </FilesMatch>
    RewriteEngine On
    RewriteCond %{HTTP_HOST} ^www\.(.+)$ [NC]
    RewriteRule ^ https://%1%{REQUEST_URI} [R=301,L]
    Redirect 301 /eski https://blog.example/yeni
    <Location /wp-admin>
        Require ip 203.0.113.7
    </Location>
    Header always set X-Frame-Options "SAMEORIGIN"
    ErrorLog ${APACHE_LOG_DIR}/error.log
    SSLEngine on
    SSLCertificateFile /etc/letsencrypt/live/blog.example/fullchain.pem
</VirtualHost>
</IfModule>`, `php blog.example names=www.blog.example php=8.1 folder=/var/www/blog https=true gate=allow/wp-admin:203.0.113.7 gate=block/wp-admin: follow=true head=X-Frame-Options:SAMEORIGIN rules=? %{HTTP_HOST} ^www\.(.+)$ [NC] ! ^/ https://%1%{REQUEST_URI} [R=301,L] ! ^/eski(/.*|)$ https://blog.example/yeni$1 [R=301,L]`},
		{"Laravel", `Define ROOT /srv/app
<VirtualHost *:80>
 ServerName app.example
 DocumentRoot ${ROOT}/public
 <Directory "${ROOT}/public">
  AllowOverride None
  FallbackResource /index.php
  php_value upload_max_filesize 32M
 </Directory>
</VirtualHost>`, `php app.example folder=/srv/app/public upload=32 rules=? %F !-f ? %F !-d ! ^/ /index.php [L]`},
		{"a program", `<VirtualHost *:80>
 ServerName node.example
 ProxyPreserveHost On
 ProxyRequests Off
 RewriteEngine On
 RewriteCond %{HTTP:Upgrade} websocket [NC]
 RewriteRule ^/?(.*) "ws://10.0.0.5:3000/$1" [P,L]
 ProxyPass /api http://10.0.0.6:4000/api
 ProxyPass / http://10.0.0.5:3000/
 ProxyPassReverse / http://10.0.0.5:3000/
</VirtualHost>`, `proxy node.example proxy=http://10.0.0.5:3000 own=1`},
		{"several targets", `<Proxy "balancer://hot">
 BalancerMember "http://10.0.0.1:80" loadfactor=2
 BalancerMember "http://10.0.0.2:80"
</Proxy>
<VirtualHost *:80>
 ServerName many.example
 ProxyPass "/" "balancer://hot/"
</VirtualHost>`, `proxy many.example proxy=http://10.0.0.1:80 targets=http://10.0.0.1:80 2,http://10.0.0.2:80 1`},
		{"Django", `<VirtualHost *:80>
 ServerName py.example
 WSGIDaemonProcess py python-home=/srv/py/venv
 WSGIScriptAlias / /srv/py/py/wsgi.py
</VirtualHost>`, `python py.example`},
		{"several names, one of them sent on", `<VirtualHost *:80>
	ServerName dukkan.example
	ServerAlias www.dukkan.example magaza.example
	DocumentRoot /srv/d
	RewriteEngine On
	RewriteCond %{HTTP_HOST} ^www\.dukkan\.example$ [NC]
	RewriteRule ^(.*)$ http://dukkan.example$1 [R=301,L]
</VirtualHost>`, `php dukkan.example names=www.dukkan.example,magaza.example folder=/srv/d follow=true rules=? %{HTTP_HOST} ^www\.dukkan\.example$ [NC] ! ^(.*)$ http://dukkan.example%{REQUEST_URI} [R=301,L]`},
		{"www only", `<VirtualHost *:80>
 ServerName www.x.example
 DocumentRoot /srv/x
 AddHandler application/x-httpd-php74 .php
</VirtualHost>
<VirtualHost *:80>
 ServerName x.example
 Redirect permanent / http://www.x.example/
</VirtualHost>
<VirtualHost *:80>
 ServerName weg.example
 RedirectMatch 302 ^/(.*)$ https://dort.example/$1
</VirtualHost>`, "php x.example names=www.x.example main=www php=7.4 folder=/srv/x follow=true\nstatic weg.example send=/*>https://dort.example/*:302"},
	} {
		b, _ := OpenBundle([]byte(c.in))
		o := b.ReadOld()
		var got []string
		for _, s := range o.Sites {
			got = append(got, tell(s))
		}
		if g := strings.Join(got, "\n"); g != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, g, c.want)
			for _, s := range o.Sites {
				for _, l := range s.Lines {
					t.Logf("%d %-8s %s — %s", l.At, l.State, l.Text, l.Note.EN)
				}
			}
		}
	}
}

func TestOldArchive(t *testing.T) {
	hash := "$apr1$abcdefgh$1234567890123456789012"
	files := map[string]string{
		"etc/nginx/nginx.conf":                 "user www-data;\nevents { worker_connections 768; }\nhttp {\n include mime.types;\n add_header X-All yes;\n include /etc/nginx/conf.d/*.conf;\n include /etc/nginx/sites-enabled/*;\n include /etc/shadow;\n}\n",
		"etc/nginx/sites-available/shop":       "server {\n listen 80;\n server_name shop.example;\n root /var/www/shop;\n include snippets/door.conf;\n location /intern/ { auth_basic x; auth_basic_user_file /etc/nginx/ohne; }\n}",
		"etc/nginx/sites-available/aus":        "server { server_name aus.example; root /srv/aus; }",
		"etc/nginx/sites-enabled/shop":         "->/etc/nginx/sites-available/shop",
		"etc/nginx/sites-enabled/ring":         "->ring",
		"etc/nginx/snippets/door.conf":         "auth_basic \"Test\";\nauth_basic_user_file leute;\ninclude snippets/door.conf;\ninclude ../../../../../../etc/passwd;\n",
		"etc/nginx/leute":                      "# people\nali:" + hash + "\nveli:{SHA}xxx\n",
		"etc/apache2/apache2.conf":             "Include ports.conf\nIncludeOptional sites-enabled/*.conf\n<Directory /var/www/>\n AllowOverride None\n</Directory>\nLoadModule php_module /usr/lib/apache2/modules/libphp8.2.so\nAuthUserFile x",
		"etc/apache2/sites-enabled/a.conf":     "->../sites-available/a.conf",
		"etc/apache2/sites-available/a.conf":   "<VirtualHost *:80>\nServerName a.example\nDocumentRoot /var/www/a\n<Directory /var/www/a/gizli>\nAuthType Basic\nAuthUserFile /etc/apache2/leute\nRequire user ali\n</Directory>\n<Files \"kapali.php\">\nRequire all denied\n</Files>\n</VirtualHost>",
		"etc/apache2/leute":                    "ali:" + hash + "\nveli:" + hash + "\n",
		"../../../../outside/nginx-extra.conf": "server { server_name x.example; }",
	}
	o := readOld(t, files)
	var got []string
	for _, s := range o.Sites {
		got = append(got, s.At+" "+tell(s))
	}
	want := []string{
		"/etc/nginx/sites-enabled/shop:1 static shop.example folder=/var/www/shop lock=ali gate=block/intern: head=X-All:yes",
		"/etc/apache2/sites-enabled/a.conf:1 php a.example php=8.2 folder=/var/www/a door=/gizli:ali rules=! /kapali\\.php$ - [F,L] ? %F !-f ? %F !-d ? %{REQUEST_URI} !\\.php/ ! ^/ - [R=404,L]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		for _, s := range o.Sites {
			for _, l := range s.Lines {
				t.Logf("%s:%d %-8s %s — %s", l.File, l.At, l.State, l.Text, l.Note.EN)
			}
		}
	}
	if !slices.ContainsFunc(o.Lines, func(l OldLine) bool { return strings.Contains(l.Text, "/etc/shadow") }) {
		t.Errorf("nobody says that a file is missing: %+v", o.Lines)
	}
	o.Quiet()
	if h := o.Sites[0].Site.Lock[0].Hash + o.Sites[1].Site.Folders[0].Logins[0].Hash; h != "" {
		t.Errorf("the passwords are still there: %s", h)
	}

	// Only one folder was packed.
	o = readOld(t, map[string]string{"sites-available/a": "server { server_name a.example; root /srv/a; }", "sites-available/b.conf": "server { server_name b.example; root /srv/b; }"})
	if len(o.Sites) != 2 {
		t.Errorf("%d sites in a part of the folder", len(o.Sites))
	}
}

func TestOldHostileArchive(t *testing.T) {
	zeros := bytes.Repeat([]byte{0}, 1<<20)
	big := map[string]string{}
	for i := range 80 {
		big[fmt.Sprintf("f%d", i)] = string(zeros)
	}
	if _, err := OpenBundle(packed(big)); err == nil {
		t.Error("80 MB of nothing were unpacked")
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("../../nginx.conf")
	_, _ = io.WriteString(w, "http { include *; include /*; server { server_name z.example; root /srv/z; } }")
	h := &zip.FileHeader{Name: "a.conf"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ = z.CreateHeader(h)
	_, _ = io.WriteString(w, "/etc/passwd")
	_ = z.Close()
	a, err := OpenBundle(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if o := a.ReadOld(); len(o.Sites) != 1 || o.Sites[0].Site.Domain != "z.example" {
		t.Errorf("%+v", o)
	}
	for name, raw := range map[string][]byte{"cut": packed(map[string]string{"a": "b"})[:20], "zip": []byte("PK\x03\x04nothing"), "bytes": append([]byte("abc"), 0, 1, 2)} {
		if _, err := OpenBundle(raw); err == nil {
			t.Errorf("%s: opened", name)
		}
	}

	// Files that include each other a thousand times over
	files := map[string]string{"nginx.conf": "http { include a0; }"}
	for i := range 14 {
		files[fmt.Sprintf("a%d", i)] = strings.Repeat(fmt.Sprintf("include a%d;\n", i+1), 20)
	}
	if o := readOld(t, files); len(o.Lines) == 0 {
		t.Error("nobody says that it was too much")
	}
	// Deep blocks
	_ = readOld(t, map[string]string{"nginx.conf": "http { server { server_name d.example; " + strings.Repeat("location /a { ", 20_000) + "}"})
	_ = readOld(t, map[string]string{"apache2.conf": strings.Repeat("<Directory /a>\n", 20_000)})
}

// What was closed must never be open here.
func TestOldStaysClosed(t *testing.T) {
	for in, want := range map[string]string{
		"server { server_name a.example; root /srv/a; auth_basic x; auth_basic_user_file /weg; }":                                                                         "gate=block:",
		"server { server_name a.example; root /srv/a; location ~ ^/(a|b)/ { auth_basic x; auth_basic_user_file /weg; } }":                                                 "rules=! ^/(a|b)/ - [F,L]",
		"server { server_name a.example; root /srv/a; location ~ ^/(a|b)/ { allow 10.0.0.0/9; deny all; } }":                                                              "rules=! ^/(a|b)/ - [F,L]",
		"server { server_name a.example; root /srv/a; location /x/ { internal; } }":                                                                                       "rules=! ^/x/ - [R=404,L]",
		"server { server_name a.example; root /srv/a; location ~ ^/admin/ { auth_basic x; auth_basic_user_file /weg; } }":                                                 "gate=block/admin:",
		"<VirtualHost *:80>\nServerName a.example\nDocumentRoot /srv/a\n<LocationMatch ^/(a|b)>\nAuthUserFile /weg\nRequire valid-user\n</LocationMatch>\n</VirtualHost>": "rules=! ^/(a|b) - [F,L]",
		"<VirtualHost *:80>\nServerName a.example\nDocumentRoot /srv/a\n<Location />\nAuthUserFile /weg\nRequire valid-user\n</Location>\n</VirtualHost>":                 "gate=block:",
		"<VirtualHost *:80>\nServerName a.example\nDocumentRoot /srv/a\n<FilesMatch \"^(a|b)\">\nRequire ip 10.0.0.0/9\n</FilesMatch>\n</VirtualHost>":                    "rules=! /(a|b)[^/]*$ - [F,L]",
	} {
		b, _ := OpenBundle([]byte(in))
		o := b.ReadOld()
		if len(o.Sites) != 1 || !strings.Contains(tell(o.Sites[0]), want) {
			t.Errorf("%s\n got %+v\nwant %s", in, o.Sites, want)
		}
	}
}

func fuzzOld(f *testing.F, kind string) {
	f.Fuzz(func(t *testing.T, text string) {
		begin := time.Now()
		defer func() {
			if d := time.Since(begin); d > 10*time.Second {
				t.Errorf("took %s", d)
			}
		}()
		b := &Bundle{Files: map[string]string{"nginx.conf": text, "a": text}, Links: map[string]string{"b": "a", "c": "c"}}
		if kind == "apache" {
			b.Files = map[string]string{"apache2.conf": text, "a": text}
		}
		for _, x := range []*Bundle{b, {Files: map[string]string{"": text}}} {
			for _, s := range x.ReadOld().Sites {
				if s.Why == (Text{}) && s.Try() != nil {
					t.Errorf("a site the panel will refuse: %v", s.Try())
				}
				if strings.Count(s.Site.Nginx, "{") != strings.Count(s.Site.Nginx, "}") || strings.ContainsAny(s.Site.Nginx, "\"'\\") {
					t.Errorf("lines nobody wants in the web server: %s", s.Site.Nginx)
				}
			}
		}
	})
}

func FuzzOldNginx(f *testing.F) {
	f.Add(wordpressNginx)
	f.Add("map $uri $t { /a /b; ~^/c$ /d; include a; } server { server_name a.example; if ($t) { return 301 $t; } location /x { proxy_pass http://127.0.0.1:1/; } include b; types { {} } }")
	f.Add("upstream u { server 10.0.0.1:1 weight=99; server unix:/x; } server { listen 443 ssl; server_name a.example *.b.example; set $a b; root /srv/$a; location / { proxy_pass http://u; } location ^~ /f/ { alias /srv/f/; auth_basic x; } }")
	fuzzOld(f, "nginx")
}

func FuzzOldApache(f *testing.F) {
	f.Add("Define A b\n<VirtualHost *:80>\nServerName ${A}.example\nDocumentRoot /srv/a\nInclude a\n<Directory /srv/a/x>\nRequire ip 10.0.0.1\nRequire valid-user\n</Directory>\nRewriteEngine on\nRewriteCond %{HTTPS} off\nRewriteRule ^/(.*) http://10.0.0.1/$1 [P]\n</VirtualHost>")
	f.Add("<Proxy balancer://a>\nBalancerMember http://10.0.0.1:1 loadfactor=20\n</Proxy>\n<VirtualHost *:443>\nServerName a.example\nServerAlias *.a.example\nProxyPass /x http://10.0.0.2/y\nProxyPass / balancer://a/\n<IfVersion >= 2.4>\nRedirect 301 / https://b.example/\n</IfVersion>\n</VirtualHost>")
	f.Add("<VirtualHost *:80>\nServerName a.example\nDocumentRoot /srv/a\n<LocationMatch ^/(a|b)>\nRequire user x\n</LocationMatch>\n<Files x>\nRequire ip 10.0.0.0/9\n</Files>\nAlias /q /srv/q\nFallbackResource /index.php\nErrorDocument 404 /n.html\nphp_value memory_limit 64M\n</VirtualHost>")
	f.Add("<VirtualHost *:80>\nServerName a.example\nRewriteEngine On\nRewriteCond %{HTTP_HOST} ^www\\.a\\.example$ [OR]\nRewriteCond\nRewriteRule\nRewriteRule ^(.*)$\nRewriteRule ^(.*)$ http://a.example$1 [R=301]\n</VirtualHost>")
	fuzzOld(f, "apache")
}

func TestOldNamed(t *testing.T) {
	for text, want := range map[string]bool{
		"server { listen 80 default_server; server_name _; root /var/www/html; }\n# server { server_name example.com; }": false,
		"server { listen 80; server_name _ a.example; }":                                                                 true, "http { server { server_name b.example; } }": true, "": false, "}": false, "server_name": false,
	} {
		if OldNamed(text) != want {
			t.Errorf("%q", text)
		}
	}
}
