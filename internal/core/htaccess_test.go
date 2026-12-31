package core

import (
	"slices"
	"strings"
	"testing"
)

// moves writes rules short: match → to code flags.
func short(r Rules) string {
	return strings.NewReplacer("PT,", "", brake, "").Replace(strings.TrimSpace(r.Apache(true)))
}

func TestHtaccess(t *testing.T) {
	front := "RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-f\nRewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-d\n"
	for _, c := range []struct {
		name, folder, in, want string
		left                   int
	}{
		{"WordPress", "", "# BEGIN WordPress\n<IfModule mod_rewrite.c>\nRewriteEngine On\nRewriteRule .* - [E=HTTP_AUTHORIZATION:%{HTTP:Authorization}]\nRewriteBase /\nRewriteRule ^index\\.php$ - [L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n</IfModule>\n# END WordPress", "RewriteRule ^/index\\.php$ - [L]\n" + front + "RewriteRule ^/. /index.php [L]", 0},
		{"Laravel", "", "<IfModule mod_rewrite.c>\n<IfModule mod_negotiation.c>\nOptions -MultiViews -Indexes\n</IfModule>\nRewriteEngine On\nRewriteCond %{HTTP:Authorization} .\nRewriteRule .* - [E=HTTP_AUTHORIZATION:%{HTTP:Authorization}]\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteCond %{REQUEST_URI} (.+)/$\nRewriteRule ^ %1 [L,R=301]\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteRule ^ index.php [L]\n</IfModule>",
			"RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-d\nRewriteCond %{REQUEST_URI} ^/(.+)/$\nRewriteRule ^/ /%1 [R=301,L]\nRewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-d\nRewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-f\nRewriteRule ^/ /index.php [L]", 0},
		{"old addresses", "", "Redirect 301 /eski /yeni\nRedirect /a/ https://b.example/c/\nRedirectMatch permanent ^/blog/(\\d+)$ /yazi/$1\nRedirect gone /yok",
			"RewriteRule ^/eski(/.*|)$ /yeni$1 [R=301,L]\nRewriteRule ^/a/(.*)$ https://b.example/c/$1 [R=302,L]\nRewriteRule ^/blog/(\\d+)$ /yazi/$1 [R=301,L]\nRewriteRule ^/yok(?:/|$) - [G,L]", 0},
		{"no .php", "", "RewriteEngine on\nRewriteCond %{REQUEST_FILENAME}\\.php -f\nRewriteRule ^([^/]+)/?$ $1.php [L,QSA]", "RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI}.php -f\nRewriteRule ^/([^/]+)/?$ /$1.php [L]", 0},
		{"no .php, whole address", "", "RewriteEngine on\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteCond %{REQUEST_URI} !/$\nRewriteRule .* %{REQUEST_URI}/ [L,R=301]", "RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-d\nRewriteCond %{REQUEST_URI} !/$\nRewriteRule ^/.* %{REQUEST_URI}/ [R=301,L]", 0},
		{"question", "", "RewriteEngine on\nRewriteRule ^urun/([0-9]+)/?$ urun.php?id=$1 [L,QSA,NC]", "RewriteRule ^/urun/([0-9]+)/?$ /urun.php?id=$1 [NC,QSA,L]", 0},
		{"below a folder", "/blog", "RewriteEngine on\nRewriteBase /blog/\nRewriteRule ^yazi/(.*)$ oku.php?y=$1 [L]", "RewriteRule ^/blog/yazi/(.*)$ /blog/oku.php?y=$1 [L]", 0},
		{"files whatever their letters", "/blog", "<FilesMatch \"(?i)^.*\\.(sql|log)$\">\nRequire all denied\n</FilesMatch>", "RewriteRule (?i)^/blog/(?:.*/)?.*\\.(sql|log)$ - [F,L]", 0},
		{"the folder with a slash", "/shop", "RewriteRule . - [E=REWRITEBASE:/shop/]\nRewriteRule ^api$ %{ENV:REWRITEBASE}web.php [L]", "RewriteRule ^/shop/api$ /shop/web.php [L]", 0},
		{"a file, a link or a folder", "/shop", "RewriteCond %{REQUEST_FILENAME} -s [OR]\nRewriteCond %{REQUEST_FILENAME} -l [OR]\nRewriteCond %{REQUEST_FILENAME} -d\nRewriteRule ^.*$ - [NC,L]\nRewriteRule ^.*$ index.php [NC,L]", "RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} -f [OR]\nRewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} -d\nRewriteRule ^/shop/.*$ - [NC,L]\nRewriteRule ^/shop/.*$ /shop/index.php [NC,L]", 0},
		{"RedirectMatch below a folder", "/blog", "RedirectMatch 403 \\.yaml$\nRedirectMatch 404 .*\nRedirectMatch 301 ^/blog/a$ /b", "RewriteCond %{REQUEST_URI} ^/blog/\nRewriteRule \\.yaml$ - [F,L]\nRewriteRule ^/blog/ - [R=404,L]\nRewriteRule ^/blog/a$ /b [R=301,L]", 0},
		{"CodeIgniter", "", "RewriteEngine on\nRewriteCond $1 !^(index\\.php|images|robots\\.txt)\nRewriteRule ^(.*)$ /index.php/$1 [L]", "RewriteCond %{REQUEST_URI} !^/(index\\.php|images|robots\\.txt)\nRewriteRule ^/(.*)$ /index.php/$1 [L]", 0},
		{"www", "", "RewriteEngine on\nRewriteCond %{HTTP_HOST} ^www\\.(.+)$ [NC]\nRewriteRule ^(.*)$ https://%1/$1 [R=301,L]", "RewriteCond %{HTTP_HOST} ^www\\.(.+)$ [NC]\nRewriteRule ^/(.*)$ https://%1/$1 [R=301,L]", 0},
		{"bots", "", "RewriteEngine on\nRewriteCond %{HTTP_USER_AGENT} semrush [NC,OR]\nRewriteCond %{HTTP_USER_AGENT} \"ahrefs bot\" [NC]\nRewriteRule .* - [F,L]", "RewriteCond %{HTTP_USER_AGENT} semrush [NC,OR]\nRewriteCond %{HTTP_USER_AGENT} \"ahrefs bot\" [NC]\nRewriteRule ^/.* - [F,L]", 0},
		{"jumping", "", "RewriteEngine on\nRewriteRule ^a - [S=1]\nRewriteRule ^b /c [L]\nRewriteRule ^d /e [L]", "RewriteRule ^/d /e [L]", 2},
		{"proxy", "", "RewriteEngine on\nRewriteRule ^api/(.*) http://127.0.0.1:3000/$1 [P]", "", 1},
		{"switched off", "", "RewriteEngine off\nRewriteRule ^a /b [L]", "", 0},
	} {
		g := ReadHtaccess(c.in, c.folder)
		if err := g.Clean(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if got := short(g.Rules); got != c.want || g.Left() != c.left {
			t.Errorf("%s: %d left, got\n%s\nwant\n%s\n%+v", c.name, g.Left(), got, c.want, g.Lines)
		}
		if c.name == "WordPress" && g.More() || c.name == "Laravel" && !g.More() {
			t.Errorf("%s: more than the usual? %v", c.name, g.More())
		}
	}
}

func TestHtaccessRest(t *testing.T) {
	g := ReadHtaccess(`
RewriteEngine On
RewriteCond %{HTTPS} off [OR]
RewriteCond %{HTTP:X-Forwarded-Proto} =http
RewriteRule ^(.*)$ https://%{HTTP_HOST}%{REQUEST_URI} [L,R=301]
ErrorDocument 404 /yok.html
ErrorDocument 500 "Hata"
<FilesMatch "\.(env|sql|bak)$">
  Order allow,deny
  Deny from all
</FilesMatch>
<Files wp-login.php>
  Order deny,allow
  Deny from all
  Allow from 203.0.113.7 198.51.100.
</Files>
<Files "xmlrpc.php">
  Require all denied
</Files>
Order allow,deny
Allow from all
Deny from 192.0.2.0/255.255.255.0
<IfModule mod_expires.c>
  ExpiresActive On
  ExpiresByType image/png "access plus 1 year"
  ExpiresByType text/css A604800
  ExpiresDefault "access plus 2 days"
</IfModule>
<IfModule mod_headers.c>
  Header always set X-Frame-Options "DENY"
  Header set Content-Security-Policy "default-src 'self'; img-src *"
  Header unset X-Powered-By
  Header set X-Bad "%{REQUEST_URI}e"
  <FilesMatch "\.(woff2?|ttf)$">
    Header set Access-Control-Allow-Origin "*"
  </FilesMatch>
</IfModule>
AddType image/webp .webp
AddDefaultCharset UTF-8
DirectoryIndex ana.php index.html
Options -Indexes +FollowSymLinks
php_value upload_max_filesize 64M
php_flag display_errors off
AddHandler application/x-httpd-ea-php81___lsphp .php .php8
AuthType Basic
AuthUserFile /home/x/.htpasswd
Require valid-user
<Directory /x>
  Deny from all
</Directory>
`, "")
	if err := g.Clean(); err != nil {
		t.Fatal(err)
	}
	if !g.HTTPS || g.Pages["404"] != "/yok.html" || len(g.Pages) != 1 || g.PHP != "8.1" || g.Size.Upload != 64 || g.Size.Errors {
		t.Errorf("%+v", g)
	}
	r := g.Rules
	if r.Charset != "utf-8" || !slices.Equal(r.Index, []string{"ana.php", "index.html"}) || r.List || r.Types["webp"] != "image/webp" || len(r.Keep) != 3 || len(r.Headers) != 4 {
		t.Errorf("%+v", r)
	}
	if want := "RewriteRule \\.(env|sql|bak)$ - [F,L]\nRewriteRule /xmlrpc\\.php$ - [F,L]"; short(r) != want {
		t.Errorf("got %s", short(r))
	}
	if len(g.Gate) != 3 || g.Gate[0].Do != "allow" || g.Gate[0].Path != "/wp-login.php" || !slices.Equal(g.Gate[0].From, []string{"203.0.113.7", "198.51.100.0/24"}) || g.Gate[1].Do != "block" || g.Gate[2].From[0] != "192.0.2.0/24" {
		t.Errorf("%+v", g.Gate)
	}
	var not []string
	for _, l := range g.Lines {
		if l.State == "left" {
			not = append(not, strings.Fields(l.Text)[0])
		}
	}
	if want := []string{"ErrorDocument", "Header", "AuthType", "AuthUserFile", "Require", "<Directory", "Deny"}; !slices.Equal(not, want) {
		t.Errorf("left: %v", not)
	}
	again := ReadHtaccess(r.Htaccess(), "")
	if again.Left() > 0 || again.Rules.Htaccess() != r.Htaccess() {
		t.Errorf("reading what was written gives something else:\n%s\n---\n%s\n%+v", r.Htaccess(), again.Rules.Htaccess(), again.Lines)
	}
}

func TestRulesRefused(t *testing.T) {
	for _, m := range []Move{
		{Match: "^/(a+)+$", To: "/b"}, {Match: "^/(.*)*x", To: "/b"}, {Match: "(", To: "/b"}, {Match: "^/a\nb", To: "/b"},
		{Match: "^/a", To: "b"}, {Match: "^/a", To: "//b.example"}, {Match: "^/a", To: "https://b.example/"}, {Match: "^/a", To: "/../../etc/passwd"}, {Match: "^/a", To: "/b\";return 200"},
		{Match: "^/a", To: "/$1"}, {Match: "^/(a)", To: "/%{1}"}, {Match: "^/a", To: "/$document_root"}, {Match: "^/a", To: "/%{agent}"}, {Match: "^/a", To: "/%{query}"}, {Match: "^/(.*)", To: "https://$1/", Code: 301},
		{Match: "^/a", To: "/x/%{1}", If: []Cond{{What: "query", Is: "like", Text: "f=(.*)"}}},
		{Match: "^/a", To: "/b", If: []Cond{{What: "/../../etc/passwd", Is: "file"}}}, {Match: "^/a", To: "/b", If: []Cond{{What: "/%{agent}", Is: "file"}}}, {Match: "^/a", To: "/b", If: []Cond{{What: "nothing", Is: "same"}}},
		{Match: "^/a", To: "/b", Code: 200},
	} {
		if (&Rules{Moves: []Move{m}}).Clean() == nil {
			t.Errorf("%+v is taken", m)
		}
	}
	for _, r := range []Rules{
		{Headers: []Header{{Name: "X-A", Value: "a\r\nB: c"}}}, {Headers: []Header{{Name: "X-A", Value: "$remote_addr"}}}, {Headers: []Header{{Name: "X A", Value: "a"}}}, {Headers: []Header{{Name: "Content-Length", Value: "1"}}},
		{Keep: []Keep{{Type: "image", Time: 1}}}, {Types: map[string]string{"php": "text/plain"}}, {Index: []string{"../x"}}, {Index: []string{"a b"}}, {Charset: "utf-8;"},
	} {
		if r.Clean() == nil {
			t.Errorf("%+v is taken", r)
		}
	}
}

func TestReadNginx(t *testing.T) {
	kind, g := ReadRules(`
server {
    listen 80;
    server_name example.com www.example.com;
    root /var/www/html;
    index index.php index.html index.htm;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl;
    if ($host ~* ^www\.(.*)$) { return 301 https://$1$request_uri; }
    if (!-e $request_filename) { rewrite ^/(.+)$ /index.php?q=$1 last; }
    rewrite ^/eski/(.*)$ /yeni/$1 permanent;
    rewrite ^/urun/([0-9]{1,6})$ /urun.php?id=$1;
    location / { try_files $uri $uri/ /index.php?$args; }
    location /gizli/ { allow 203.0.113.7; deny all; }
    location ~* \.(jpg|css|js)$ { expires 30d; access_log off; add_header X-Kind "static"; }
    location ~ \.php$ { include fastcgi_params; fastcgi_pass unix:/run/php.sock; }
    location ~ /\.ht { deny all; }
    location ~* \.(sql|bak)$ { deny all; }
    location = /favicon.ico { log_not_found off; access_log off; }
    location /api/ { proxy_pass http://127.0.0.1:3000; }
    add_header Content-Security-Policy "default-src 'self'; img-src *" always;
    error_page 404 /404.html;
    lua_code_cache off;
}
`, "")
	if err := g.Clean(); err != nil {
		t.Fatal(err)
	}
	if kind != "nginx" || !g.HTTPS || g.Pages["404"] != "/404.html" || len(g.Gate) != 2 || g.Gate[0].Path != "/gizli" {
		t.Errorf("%s %+v", kind, g)
	}
	want := `RewriteCond %{HTTP_HOST} ^www\.(.*)$ [NC]
RewriteRule ^/ https://%1%{REQUEST_URI} [R=301,L]
RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-f
RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-d
RewriteRule ^/(.+)$ /index.php?q=$1 [QSA,L]
RewriteRule ^/eski/(.*)$ /yeni/$1 [R=301,L]
RewriteRule ^/urun/([0-9]{1,6})$ /urun.php?id=$1 [QSA]
RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-f
RewriteCond %{DOCUMENT_ROOT}%{REQUEST_URI} !-d
RewriteRule ^/ /index.php [L]
RewriteRule \.(sql|bak)$ - [NC,F,L]`
	want = strings.Replace(want, "[NC,F,L]", "[F,NC,L]", 1)
	if got := short(g.Rules); got != want {
		t.Errorf("got\n%s", got)
	}
	if len(g.Rules.Keep) != 1 || g.Rules.Keep[0].Time != 30*86400 || len(g.Rules.Headers) != 2 || g.Left() != 2 {
		t.Errorf("%d left %+v\n%+v", g.Left(), g.Rules, g.Lines)
	}
}

func TestRulesInPlainWords(t *testing.T) {
	for _, c := range []struct {
		m    Move
		want string
	}{
		{Move{Match: `^/kampanya$`, Code: 301, To: "/indirim"}, "/kampanya: /indirim adresine gider (301)"},
		{Move{Match: `^/index\.php$`, Code: Stay}, "/index.php: olduğu gibi bırak ve okumayı bitir"},
		{Move{Match: `^/.*`, Code: 403}, "Her adres: reddet"},
		{Move{Match: `^/blog`, Code: 410}, "/blog…: kalıcı olarak kaldırıldı"},
		{Move{Match: `\.sql$`, Code: 403}, "….sql: reddet"},
		{Move{Match: `^/a$`, Not: true, Code: 503}, "/a dışındaki her adres: şimdilik kapalı"},
		{Move{Match: `^/(.*)$`, Code: 302, To: "/x/$1"}, "^/(.*)$: /x/$1 adresine gider (302)"},
		{Move{Match: `^/menu/(.*)$`, Code: 0, To: "/m.php"}, "^/menu/(.*)$: /m.php açılır"},
	} {
		if got := c.m.Says().In("tr"); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// A pattern with repetitions works on a web server everybody shares, so it has to end after so many steps.
func TestBrake(t *testing.T) {
	r := Rules{Moves: []Move{{Match: "^/(.*)a(.*)b$", Code: 301, To: "/x/$1", If: []Cond{{What: "agent", Is: "like", Text: "(a.*b)"}}}, {Match: "^/x$", Code: 403}}, Headers: []Header{{Name: "X-A", Value: "b", Files: `\.(.*)x$`}}}
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	n := r.Nginx(1, nil)
	for what, text := range map[string]string{"nginx": n.Beside + n.Inside, "apache": r.Apache(true) + r.ApacheHeaders(true)} {
		for l := range strings.Lines(text) {
			if i := strings.Index(l, ".*"); i >= 0 && !strings.Contains(l[:i], brake) {
				t.Errorf("%s: no brake in %s", what, l)
			}
		}
	}
	if s := r.Htaccess() + r.Server("a.example") + r.LiteSpeed(); strings.Contains(s, brake) {
		t.Error("the brake is only for the servers of the panel:", s)
	}
	r.Moves[0].If[0].Text = ""
	if r.Clean() == nil {
		t.Error("a condition without a text fits everything and has to be refused")
	}
}

// Behind "what is no file goes to index.php" a new rule would never have its turn.
func TestNewRuleBeforeTheLast(t *testing.T) {
	r := ReadHtaccess("RewriteEngine On\nRewriteRule ^a$ /b [R=301,L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n", "").Rules
	r.Append(Move{Match: "^/c$", Code: 301, To: "/d"})
	r.Add(Rules{Moves: []Move{{Match: "^/e$", Code: 301, To: "/f"}, {Match: "^/g$", Code: 301, To: "/h"}}})
	var to []string
	for _, m := range r.Moves {
		to = append(to, m.To)
	}
	if got := strings.Join(to, " "); got != "/b /d /f /h /index.php" {
		t.Error(got)
	}
}

func TestSiteWith(t *testing.T) {
	s := Site{ID: 1, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: KindPHP, PHP: PHP{Version: "8.4"}, Pages: map[string]string{"404": "/benim.html"},
		Rules: Rules{Follow: true, Moves: []Move{{Match: "^/a$", Code: 301, To: "/panel"}, {Match: "^/b$", Code: 301, To: "/c", Off: true}}, Headers: []Header{{Name: "X-A", Value: "panel"}}}}
	if err := s.Clean(); err != nil {
		t.Fatal(err)
	}
	v, err := s.With(ReadHtaccess("ErrorDocument 404 /onun.html\nErrorDocument 403 /kapali.html\nHeader set X-A dosya\nHeader set X-B dosya\nphp_value memory_limit 999M\nRewriteEngine On\nRewriteRule ^b$ /c [R=301,L]\nRewriteRule ^d$ /e [R=301,L]\nRewriteRule ^index\\.php$ - [L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := v.Rules.Head("X-A"); h != "panel" {
		t.Error("the panel has the last word about headers, got", h)
	}
	if h, _ := v.Rules.Head("X-B"); h != "dosya" {
		t.Error("the header of the file is missing")
	}
	var to []string
	for _, m := range v.Rules.Active() {
		to = append(to, m.To)
	}
	if got := strings.Join(to, " "); got != "/panel /e " {
		t.Errorf("rules: %q", got)
	}
	if v.Pages["404"] != "/benim.html" || v.Pages["403"] != "/kapali.html" || v.PHP.Memory == 999 {
		t.Errorf("%+v %+v", v.Pages, v.PHP)
	}
	if len(s.Rules.Moves) != 2 || len(s.Pages) != 1 || len(s.Rules.Headers) != 1 {
		t.Error("the site itself has changed")
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{"RewriteEngine On\nRewriteCond %{HTTP_HOST} ^www\\.(.+)$ [NC]\nRewriteRule ^(.*)$ https://%1/$1 [R=301,L]", "location ~* \\.(sql|bak)$ { deny all; }\nif ($host ~ ^www) { return 301 https://$host$request_uri; }", "<IfModule mod_expires.c>\nExpiresByType image/* \"access plus 1 month 3 days\"\n</IfModule>\n<FilesMatch \"\\.(js|css)$\">\nHeader set X-A \"b\"\n</FilesMatch>\nAuthType Basic\nDeny from all", "RewriteRule ^a - [S=1]\nRedirectMatch 301 ^/x(.*) /y$1\nphp_value memory_limit 1G\nErrorDocument 404 \"a\""} {
		f.Add(s, "/blog/")
	}
	s := Site{ID: 1, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: KindStatic}
	f.Fuzz(func(t *testing.T, text, folder string) {
		if folder != "" {
			folder = "/blog/"
		}
		_, g := ReadRules(text, folder)
		if v, err := s.With(g); err == nil {
			n := v.Rules.Nginx(1, nil)
			for _, out := range []string{n.Beside + n.Inside, v.Rules.Apache(true)} {
				if strings.ContainsAny(out, "\x00\r") {
					t.Errorf("signs that do not belong into a configuration: %q", out)
				}
			}
			_, _, _ = v.Rules.Htaccess(), v.Rules.Server("a.example"), v.Rules.LiteSpeed()
		}
	})
}

func TestTouches(t *testing.T) {
	wp := "# BEGIN LSCACHE\n<IfModule LiteSpeed>\nRewriteEngine on\nCacheLookup on\nRewriteRule .* - [E=Cache-Control:no-autoflush]\nRewriteRule litespeed/debug/.*\\.log$ - [F,L]\n</IfModule>\n# END LSCACHE\n" +
		"# BEGIN WordPress\n<IfModule mod_rewrite.c>\nRewriteEngine On\nRewriteRule .* - [E=HTTP_AUTHORIZATION:%{HTTP:Authorization}]\nRewriteBase /\nRewriteRule ^index\\.php$ - [L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n</IfModule>\n# END WordPress\n"
	for _, x := range []struct {
		name, text, folder, path string
		want                     bool
	}{
		{"nothing", "", "", "/a.jpg", false},
		{"WordPress", wp, "", "/wp-content/uploads/a.jpg", false},
		{"headers and times", "ExpiresActive On\nExpiresByType image/jpeg \"access plus 1 year\"\nHeader set X-A b\nOptions -Indexes\n", "", "/a.jpg", false},
		{"no PHP in uploads", "<Files *.php>\nDeny from all\n</Files>\n", "/uploads", "/uploads/a.jpg", false},
		{"hotlink lock", "RewriteEngine On\nRewriteCond %{HTTP_REFERER} !^$\nRewriteCond %{HTTP_REFERER} !example\\.com [NC]\nRewriteRule \\.(jpe?g|png)$ - [F]\n", "", "/x/a.JPG", false},
		{"hotlink lock", "RewriteEngine On\nRewriteCond %{HTTP_REFERER} !^$\nRewriteCond %{HTTP_REFERER} !example\\.com [NC]\nRewriteRule \\.(jpe?g|png)$ - [F,NC]\n", "", "/x/a.JPG", true},
		{"closed folder", "Require all denied\n", "/x", "/x/a.jpg", true},
		{"closed folder, old words", "Order deny,allow\nDeny from all\n", "/x", "/x/a.jpg", true},
		{"both ways to say it", "<IfModule !mod_authz_core.c>\nOrder deny,allow\nDeny from all\n</IfModule>\n<IfModule mod_authz_core.c>\nRequire all denied\n</IfModule>\n", "/x", "/x/a.jpg", true},
		{"password", "AuthType Basic\nAuthName x\nAuthUserFile /x\nRequire valid-user\n", "/x", "/x/a.jpg", true},
		{"script", "RewriteEngine On\nRewriteRule ^(.*)\\.jpg$ /show.php?f=$1 [L]\n", "/x", "/x/a.jpg", true},
		{"script for others", "RewriteEngine On\nRewriteRule ^(.*)\\.jpg$ /show.php?f=$1 [L]\n", "/x", "/x/a.png", false},
		{"moved", "Redirect 301 /x/a.jpg /b.jpg\n", "", "/x/a.jpg", true},
		{"a pattern Go does not know", "RewriteEngine On\nRewriteRule ^(?!free/).*\\.jpg$ - [F]\n", "", "/x/a.jpg", true},
		{"a question nobody knows", "RewriteEngine On\nRewriteCond %{TIME_HOUR} >20\nRewriteRule \\.jpg$ - [F]\n", "", "/x/a.jpg", true},
		{"one of two", "RewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f [OR]\nRewriteCond %{HTTP_REFERER} evil\nRewriteRule \\.jpg$ - [F]\n", "", "/x/a.jpg", true},
	} {
		if got := ReadHtaccess(x.text, x.folder).Touches()(x.path); got != x.want {
			t.Errorf("%s: %v", x.name, got)
		}
	}
}

func TestKeepOfCopies(t *testing.T) {
	r := &Rules{Keep: []Keep{{Type: "image/jpeg", Time: 31536000}, {Type: "image/png", Time: 60}}}
	if got := r.Nginx(3, nil).Beside; !strings.Contains(got, "default off;\n\t\"~*\\\\.png$\" 60s;\n\t\"~*\\\\.jpe?g$\" 31536000s;\n\t\"~*\\\\.(?:css") {
		t.Error(got)
	}
	r.Keep = append(r.Keep, Keep{Time: 5})
	if got := r.Nginx(3, nil).Beside; !strings.Contains(got, "default 5s;\n\t\"~*\\\\.png$\" 60s;") || !strings.Contains(got, "default $panel_keep3_rest;") {
		t.Error(got)
	}
	if got := (&Rules{Keep: []Keep{{Time: 5}}}).Nginx(3, nil).Beside; strings.Contains(got, "_rest") {
		t.Error(got)
	}
}
