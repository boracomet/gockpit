#!/bin/bash
# takeover.sh [WEB SERVER…]: an nginx and an Apache as people write them, both without a panel. Their sites are taken over, and the old
# and the new one have to give the same answer at every address. The old settings and files stay as they are.
. "$(dirname "$0")/lib.sh"; L=/tmp/takeover.log
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
A=eski@lab.test; W=/var/www/eski; D=/mnt/eski; N=/etc/nginx/sites-available
# what was there before the panel
mkdir -p $N /etc/nginx/sites-enabled $W/wp/wp-content/uploads $W/lar/public $W/lar/app $W/stat/gizli $W/stat/liste $W/stat/ofis $W/ortak
echo '<?php echo "wp ", $_SERVER["REQUEST_URI"], " q=", $_SERVER["QUERY_STRING"], " post=", json_encode($_POST);' > $W/wp/index.php; echo '<?php // wp-config gizli' > $W/wp/wp-config.php; echo '<?php echo "calisti";' > $W/wp/wp-content/uploads/kotu.php; echo '<?php echo "urun ", json_encode($_GET);' > $W/wp/urun.php
echo 'a{}' > $W/wp/stil.css; head -c 2000 /dev/urandom > $W/wp/resim.png; echo SIR=1 > $W/wp/.env; echo '# SIR=1' > $W/wp/.htaccess
echo '<?php echo "laravel ", $_SERVER["REQUEST_URI"], " ", file_get_contents("../app/sir.txt");' > $W/lar/public/index.php; echo ic-dosya > $W/lar/app/sir.txt; echo '<?php' > $W/lar/artisan; echo '{}' > $W/lar/composer.json; echo robot > $W/lar/public/robots.txt
echo '<h1>ana</h1>' > $W/stat/index.html; echo '<h1>hakkinda</h1>' > $W/stat/hakkinda.html; echo '<h1>yok boyle bir sayfa</h1>' > $W/stat/404.html; echo gizli-metin > $W/stat/gizli/a.txt; echo bir > $W/stat/liste/bir.txt; echo ofis > $W/stat/ofis/a.txt; echo ortak > $W/ortak/logo.txt; echo '{"a":1}' > $W/stat/veri.json
ln -sfn ../stat/index.html $W/stat/kisayol.html; ln -sfn /etc/passwd $W/stat/disari.txt
printf 'ali:%s\n' "$(openssl passwd -apr1 gizli)" > /etc/nginx/eski.sifre
[ -f /etc/nginx/eski.pem ] || openssl req -x509 -newkey rsa:2048 -nodes -keyout /etc/nginx/eski.key -out /etc/nginx/eski.pem -days 30 -subj /CN=wp.eski.test >/dev/null 2>&1
cat > $N/wp.eski.test <<'X'
# WordPress, the way most guides have it
map $http_user_agent $kotu { default 0; ~*(semrush|kotubot) 1; }
limit_req_zone $binary_remote_addr zone=giris:10m rate=20r/s;
server {
	listen 80;
	listen [::]:80;
	server_name wp.eski.test www.wp.eski.test;
	return 301 https://wp.eski.test$request_uri;
}
server {
	listen 443 ssl;
	server_name www.wp.eski.test;
	ssl_certificate /etc/nginx/eski.pem;
	ssl_certificate_key /etc/nginx/eski.key;
	return 301 https://wp.eski.test$request_uri;
}
server {
	listen 443 ssl;
	listen [::]:443 ssl;
	server_name wp.eski.test;
	root /var/www/eski/wp;
	index index.php index.html;
	ssl_certificate /etc/nginx/eski.pem;
	ssl_certificate_key /etc/nginx/eski.key;
	client_max_body_size 64m;
	add_header X-Site "wp eski" always;
	if ($kotu) { return 403; }
	rewrite ^/urun/([0-9]+)/?$ /urun.php?id=$1 last;
	location = /favicon.ico { log_not_found off; access_log off; }
	location = /xmlrpc.php { deny all; }
	location = /eski-yazi { return 301 /yeni-yazi; }
	location /blog/ { rewrite ^/blog/(.*)$ /yazi/$1 permanent; }
	location / { try_files $uri $uri/ /index.php?$args; }
	location ~* /(?:uploads|files)/.*\.php$ { deny all; }
	location ~ \.php$ {
		include snippets/fastcgi-php.conf;
		fastcgi_pass unix:/run/php/php8.3-fpm-eski.sock;
	}
	location ~* \.(css|js|png|jpg)$ { expires 30d; log_not_found off; }
	location ~ /\. { deny all; }
}
X
cat > $N/lar.eski.test <<'X'
server {
	listen 80;
	server_name lar.eski.test;
	root /var/www/eski/lar/public;
	add_header X-Frame-Options "SAMEORIGIN";
	add_header X-Content-Type-Options "nosniff";
	index index.php;
	charset utf-8;
	location / { try_files $uri $uri/ /index.php?$query_string; }
	location = /robots.txt { access_log off; log_not_found off; }
	error_page 404 /index.php;
	location ~ \.php$ {
		fastcgi_pass unix:/run/php/php8.3-fpm-eski.sock;
		fastcgi_param SCRIPT_FILENAME $realpath_root$fastcgi_script_name;
		include fastcgi_params;
	}
	location ~ /\.(?!well-known).* { deny all; }
}
X
cat > $N/api.eski.test <<'X'
upstream eski_api {
	server 127.0.0.1:3917 weight=3;
	keepalive 16;
}
server {
	listen 80;
	server_name api.eski.test;
	location / {
		proxy_pass http://eski_api;
		proxy_http_version 1.1;
		proxy_set_header Host $host;
		proxy_set_header Upgrade $http_upgrade;
		proxy_set_header Connection "upgrade";
		proxy_set_header X-Real-IP $remote_addr;
	}
	location = /kapali { return 404; }
}
X
cat > $N/stat.eski.test <<'X'
server {
	listen 80;
	server_name www.stat.eski.test;
	return 301 http://stat.eski.test$request_uri;
}
server {
	listen 80;
	server_name stat.eski.test bir.eski.test iki.eski.test;
	root /var/www/eski/stat;
	index index.html;
	error_page 404 /404.html;
	location = /tasindi { return 302 https://example.org/yeni?a=1; }
	location ^~ /eski/ { return 410; }
	location ~ ^/kisi/([a-z]+)$ { return 301 /insan/$1; }
	location /gizli/ { auth_basic "Kapali"; auth_basic_user_file /etc/nginx/eski.sifre; }
	location /ofis/ { allow 203.0.113.0/24; deny all; }
	location /liste/ { autoindex on; }
	location /ortak/ { alias /var/www/eski/ortak/; }
	location ~* \.json$ { add_header Access-Control-Allow-Origin "*"; expires 1h; }
	rewrite ^/hakkimizda$ /hakkinda.html last;
	location / { try_files $uri $uri.html $uri/ =404; }
	sub_filter eski yeni;
}
X
for s in wp lar api stat; do ln -sfn $N/$s.eski.test /etc/nginx/sites-enabled/$s.eski.test; done
# the disk of an old server with Apache
E=$D/etc/apache2; mkdir -p $E/sites-available $E/sites-enabled $E/mods-enabled $E/conf-enabled $D/var/www/dukkan/gizli $D/var/www/dukkan/yonetim $D/var/www/ortak $D/var/www/duz/eskiler
cat > $E/apache2.conf <<'X'
DefaultRuntimeDir ${APACHE_RUN_DIR}
User www-data
Group www-data
ServerRoot "/etc/apache2"
ServerName eski-sunucu
IncludeOptional mods-enabled/*.load
Include ports.conf
<Directory />
	Options FollowSymLinks
	AllowOverride None
	Require all denied
</Directory>
<Directory /var/www/>
	Options Indexes FollowSymLinks
	AllowOverride None
	Require all granted
</Directory>
AccessFileName .htaccess
<FilesMatch "^\.ht">
	Require all denied
</FilesMatch>
TypesConfig /etc/mime.types
DirectoryIndex index.html index.cgi index.pl index.php index.xhtml index.htm
ErrorLog ${APACHE_LOG_DIR}/error.log
IncludeOptional conf-enabled/*.conf
IncludeOptional sites-enabled/*.conf
X
echo 'Listen 80' > $E/ports.conf
for m in mpm_event authn_core authn_file authz_core authz_host authz_user auth_basic alias dir mime autoindex rewrite headers expires proxy proxy_http proxy_fcgi setenvif; do echo "LoadModule ${m}_module /usr/lib/apache2/modules/mod_$m.so"; done > $E/mods-enabled/hepsi.load
printf 'ayse:%s\n' "$(openssl passwd -apr1 gizli)" > $E/sifreler
cat > $E/sites-available/dukkan.conf <<'X'
Define KOK /var/www
<VirtualHost *:80>
	ServerName dukkan.eski.test
	ServerAlias www.dukkan.eski.test magaza.eski.test
	DocumentRoot ${KOK}/dukkan
	<Directory ${KOK}/dukkan>
		AllowOverride All
		Options -Indexes +FollowSymLinks
	</Directory>
	<FilesMatch \.php$>
		SetHandler "proxy:unix:/run/php/php8.3-fpm-eski.sock|fcgi://localhost"
	</FilesMatch>
	RewriteEngine On
	RewriteCond %{HTTP_HOST} ^www\.dukkan\.eski\.test$ [NC]
	RewriteRule ^(.*)$ http://dukkan.eski.test$1 [R=301,L]
	Redirect permanent /eski-katalog /katalog
	RedirectMatch 302 ^/kampanya/(.*)$ /indirim/$1
	Redirect gone /kapandi
	Alias /ortak ${KOK}/ortak
	<Directory ${KOK}/dukkan/gizli>
		AuthType Basic
		AuthName "Kapali"
		AuthUserFile /etc/apache2/sifreler
		Require valid-user
	</Directory>
	<Location /yonetim>
		Require ip 203.0.113.7
	</Location>
	<Files wp-config.php>
		Require all denied
	</Files>
	<IfModule mod_headers.c>
		Header always set X-Dukkan "eski dukkan"
	</IfModule>
	<IfModule mod_expires.c>
		ExpiresActive On
		ExpiresByType text/css "access plus 1 month"
	</IfModule>
	ErrorLog ${APACHE_LOG_DIR}/dukkan.log
</VirtualHost>
X
cat > $E/sites-available/duz.conf <<'X'
<VirtualHost *:80>
	ServerName duz.eski.test
	DocumentRoot /var/www/duz
	DirectoryIndex giris.html index.html
	ErrorDocument 404 /yok.html
	Redirect /eskiler https://example.org/arsiv
	<Location /durum>
		SetHandler server-status
	</Location>
</VirtualHost>
<VirtualHost *:80>
	ServerName uygulama.eski.test
	ProxyPreserveHost On
	ProxyPass / http://127.0.0.1:3917/
	ProxyPassReverse / http://127.0.0.1:3917/
</VirtualHost>
X
for s in dukkan duz; do ln -sfn ../sites-available/$s.conf $E/sites-enabled/$s.conf; done
V=$D/var/www; echo '<?php echo "dukkan ", $_SERVER["REQUEST_URI"], " ", json_encode($_GET);' > $V/dukkan/index.php; echo '<?php // gizli' > $V/dukkan/wp-config.php; echo '<?php echo "yonetim";' > $V/dukkan/yonetim/index.php; echo gizli-metin > $V/dukkan/gizli/a.txt; echo 'b{}' > $V/dukkan/stil.css; echo ortak-dosya > $V/ortak/logo.txt; echo '<h1>giris</h1>' > $V/duz/giris.html; echo '<h1>boyle bir sayfa yok</h1>' > $V/duz/yok.html; echo metin > $V/duz/not.txt
cat > $V/dukkan/.htaccess <<'X'
RewriteEngine On
RewriteRule ^urun-([0-9]+)\.html$ index.php?urun=$1 [L,QSA]
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule . /index.php [L]
X
# (the link to the sample of the distribution goes away when the panel is set up, so this is looked at afterwards)
state() { { find $N /etc/nginx/sites-enabled /etc/nginx/nginx.conf $W $D -type f -print0 | sort -z | xargs -0 sha1sum; find $N /etc/nginx/sites-enabled $W $D -printf '%p %U %m %T@ %l\n' | sort; } | sha1sum; }

ready; was=$(state)
one "PHP" g software install php-8.3
g software --en | grep -q '^apache .*ready' || one "Apache" g software install apache
# Both old servers run beside the panel, on ports of their own.
stop() { local p; for p in fpm nginx apache app; do [ -s /tmp/eski-$p.pid ] && kill "$(cat /tmp/eski-$p.pid)" 2>/dev/null; done; sleep 1; }
stop
printf '[global]\npid=/tmp/eski-fpm.pid\nerror_log=/tmp/eski-fpm.log\n[www]\nuser=www-data\ngroup=www-data\nlisten=/run/php/php8.3-fpm-eski.sock\nlisten.owner=www-data\npm=ondemand\npm.max_children=5\n' > /tmp/eski-fpm.conf; mkdir -p /run/php; one "old PHP" php-fpm8.3 -y /tmp/eski-fpm.conf -D
echo '<?php header("X-Uygulama: 1"); if ($_SERVER["REQUEST_URI"] == "/git") { header("Location: /geldi", true, 302); exit; } echo "uygulama ", $_SERVER["REQUEST_METHOD"], " ", $_SERVER["REQUEST_URI"], " ", $_SERVER["HTTP_HOST"], " ", $_SERVER["HTTP_X_REAL_IP"] ?? "";' > /tmp/eski-app.php; php8.3 -S 127.0.0.1:3917 /tmp/eski-app.php >/tmp/eski-app.log 2>&1 & echo $! > /tmp/eski-app.pid
mkdir -p /tmp/eski-nginx /tmp/eski-log; cp -rL /etc/nginx/. /tmp/eski-nginx/; rm -f /tmp/eski-nginx/conf.d/*.conf; for f in /tmp/eski-nginx/sites-enabled/*; do case $f in *.eski.test) ;; *) rm -f "$f";; esac; done
sed -i 's/listen \[::\].*//; s/listen 80;/listen 127.0.0.1:18088;/; s/listen 443 ssl;/listen 127.0.0.1:18448 ssl;/' /tmp/eski-nginx/sites-enabled/*
sed -i 's|/etc/nginx/|/tmp/eski-nginx/|g; s|^pid .*|pid /tmp/eski-nginx.pid;|; s|/var/log/nginx/|/tmp/eski-log/|g' /tmp/eski-nginx/nginx.conf; sed -i 's/^http {/http { port_in_redirect off;/' /tmp/eski-nginx/nginx.conf; one "old nginx" nginx -c /tmp/eski-nginx/nginx.conf
mkdir -p /tmp/eski-apache; cp -r $E/. /tmp/eski-apache/; sed -i "s|/etc/apache2|/tmp/eski-apache|g; s|/var/www|$D/var/www|g; s|\*:80>|*:18082>|; s|^Listen 80|Listen 127.0.0.1:18082|; s|SetHandler server-status|Require all denied|" /tmp/eski-apache/apache2.conf /tmp/eski-apache/ports.conf /tmp/eski-apache/sites-available/*
echo 'PidFile /tmp/eski-apache.pid' >> /tmp/eski-apache/apache2.conf; one "old Apache" env APACHE_RUN_DIR=/tmp/eski-log APACHE_LOG_DIR=/tmp/eski-log apache2 -f /tmp/eski-apache/apache2.conf -k start

g accounts | grep -q $A && one "old account" g accounts remove $A --yes
g plans | grep -q '^eski ' || one package g plans add eski --domains 20 --apps on
one account g accounts add $A --role customer --plan eski --account eski --name Eski
# only a look
ok "nginx is read" "/var/www/eski/wp" g takeover here; ok "it says what is left out" sub_filter g takeover here; ok "with the line" "stat.eski.test:22" g takeover here; ok "the list of one folder too" "autoindex on" g takeover here; ok "www leads to the encrypted address" "leads to the encrypted address" g takeover here
ok "the old disk is read" "$D/var/www/dukkan" g takeover $D/etc/apache2; ok "and what is left out there" server-status g takeover $D/etc/apache2
ok "looking makes no site" 0 sh -c "gockpit sites | grep -c eski.test"
one "take over nginx" g takeover here --sites wp.eski.test,lar.eski.test,api.eski.test,stat.eski.test --user $A --yes
one "take over the old disk" g takeover $D/etc/apache2 --user $A --yes
[ "$(state)" = "$was" ] && echo "ok   the old settings and files are as they were" || no "something of the old server has changed"
ok "a second time is refused" "already" g takeover here

# both NAME NGINX|APACHE ADDRESS [curl options]: the old and the new server say the same
get() { local a=$1 b=$2; shift 2; curl -sk --http1.1 --path-as-is -m 20 -D /tmp/h -o /tmp/b --connect-to "::127.0.0.1:$a" "$@"; tr -d '\r' < /tmp/h | grep -iE '^(HTTP|location:|content-type:|x-|access-control|www-authenticate:|cache-control:.*max-age)' | sed -E 's/^(HTTP[^ ]* [0-9]+).*/\1/; s/^cache-control:.*(max-age=[0-9]+).*/\1/I; s/; ?charset=.*//I; s/ realm=.*//I; s/^([A-Za-z-]+:)/\L\1/' | sort -u > "$b"; }
both() { local n=$1 k=$2 u=$3 o p; shift 3; p=443; case $u in http:*) p=80;; esac; case $k-$p in nginx-80) o=18088;; nginx-443) o=18448;; *) o=18082;; esac
	get $o /tmp/old "$u" "$@"; cp /tmp/b /tmp/b1; get $p /tmp/new "$u" "$@"
	local miss; miss=$(grep -vixFf /tmp/new /tmp/old)
	if [ -n "$miss" ]; then no "$n $u: only the old one says $miss, the new one: $(tr '\n' ' ' < /tmp/new)"; elif grep -q ' 200$' /tmp/old && ! cmp -s /tmp/b1 /tmp/b; then no "$n $u: another page: $(head -c 150 /tmp/b1 | tr -d '\0') / $(head -c 150 /tmp/b | tr -d '\0')"; else echo "ok   $n $u: $(head -1 /tmp/old)"; fi; }
same() { # WEB SERVER: every address once more, now that this one stands behind the sites
echo "## $1"; for s in wp lar api stat dukkan duz; do [ "$1" = nginx ] || one "$s with $1" g sites set $s.eski.test --web $1; done
h=https://wp.eski.test; late "the new site answers" "wp /" page wp.eski.test /
for u in / /merhaba '/merhaba?a=1&b=2' '/?s=ara' /urun/7 '/urun/7?renk=mavi' /urun.php?x=1 /eski-yazi /blog/2024/bir /xmlrpc.php /wp-content/uploads/kotu.php /.env /.htaccess /stil.css /resim.png /favicon.ico /index.php /yok.css; do both wordpress nginx "$h$u"; done
both robot nginx $h/ -A 'KotuBot/2'; both form nginx $h/form -d a=1; both "to https" nginx 'http://wp.eski.test/a?b=1'; both "without www" nginx 'https://www.wp.eski.test/a?b=1'
for u in / /giris '/giris?x=1' /robots.txt /index.php /.env /yok/yok; do both laravel nginx "http://lar.eski.test$u"; done
for u in / '/a/b?c=1' /git /kapali; do both program nginx "http://api.eski.test$u"; done; both "program, POST" nginx http://api.eski.test/x -d a=1
h=http://stat.eski.test
for u in / /hakkinda /hakkinda.html /hakkimizda /tasindi /eski/ /eski/a/b /kisi/ali /kisi/Ali /gizli/ /gizli/a.txt /ofis/a.txt /ortak/logo.txt /veri.json /kisayol.html /yok; do both static nginx "$h$u"; done
both "with the password" nginx $h/gizli/a.txt -u ali:gizli; both "with a wrong password" nginx $h/gizli/a.txt -u ali:yanlis; both "second name" nginx http://bir.eski.test/hakkinda; 
ok "www goes away, to the encrypted address" "https://stat.eski.test/a?b=1" curl -s -o /dev/null -w '%{redirect_url}' --connect-to ::127.0.0.1:80 'http://www.stat.eski.test/a?b=1'
h=http://dukkan.eski.test
for u in / /urun-7.html '/urun-7.html?a=b' /olmayan/yol /eski-katalog /eski-katalog/a.html /kampanya/yaz /kapandi /ortak/logo.txt /gizli/a.txt /yonetim/ /wp-config.php /.htaccess /stil.css; do both shop apache "$h$u"; done
both "shop with the password" apache $h/gizli/a.txt -u ayse:gizli; both "shop, second name" apache http://magaza.eski.test/x; both "shop without www" apache http://www.dukkan.eski.test/a
for u in / /not.txt /eskiler /eskiler/a /hic/yok; do both plain apache "http://duz.eski.test$u"; done
}
for w in ${@:-nginx}; do same $w; done
ok "the link out of the folder is not there" "" test ! -L /home/eski/sites/stat.eski.test/public/disari.txt; ok "files belong to the customer" "eski" stat -c %U /home/eski/sites/wp.eski.test/public/index.php
ok "the program has a place" uygulama.eski.test g sites
stop
one "remove" g accounts remove $A --yes; one "remove package" g plans remove eski --yes
rm -f /etc/nginx/sites-enabled/*.eski.test /etc/nginx/sites-available/*.eski.test /etc/nginx/eski.pem /etc/nginx/eski.key /etc/nginx/eski.sifre; one "nginx again" systemctl reload nginx
rm -rf /var/www/eski /mnt/eski /tmp/eski-nginx /tmp/eski-apache /tmp/eski-log
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
