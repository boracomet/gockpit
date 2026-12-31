package panel

import (
	"context"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// App is a program the panel can put into a new site.
type App struct {
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	Note   core.Text `json:"note"`
	Kind   core.Kind `json:"kind"`
	Public string    `json:"public,omitempty"`
	DB     string    `json:"db,omitempty"`    // the database it needs
	From   string    `json:"from,omitempty"`  // the oldest version it runs on
	Login  bool      `json:"login,omitempty"` // it asks for a first user
	start  string
	env    map[string]string
	script string
}

// Every script runs as the customer inside the sandbox of the site. The first lines of its input are the secrets.
const head = `set -e
read -r DBNAME; read -r DBPASS; read -r ADMIN; read -r PASS; read -r EMAIL; read -r TITLE; read -r URL; read -r KEY
get() { curl -fsSL --proto '=https' --retry 3 -o "$2" "$1"; }
same() { echo "$2  $1" | sha256sum -c --quiet -; }
unpack() { mkdir .new && tar xf "$1" -C .new --strip-components=1 && rm "$1"; }
into() { mkdir -p "$1" && cp -a .new/. "$1/" && rm -rf .new; }
rm -rf .new
`

var Catalog = []App{
	{Name: "wordpress", Title: "WordPress", Note: core.T("Blogs, company sites and shops. The most used program for websites.", "Blog, kurumsal site ve mağaza. En çok kullanılan site programı."), Kind: core.KindPHP, DB: "mariadb", From: "7.4", Login: true},
	{Name: "woocommerce", Title: "WooCommerce", Note: core.T("An online shop based on WordPress.", "WordPress üzerine kurulu bir internet mağazası."), Kind: core.KindPHP, DB: "mariadb", From: "7.4", Login: true},
	{Name: "joomla", Title: "Joomla", Note: core.T("A site with many pages and editors.", "Çok sayfalı, çok yazarlı siteler için."), Kind: core.KindPHP, DB: "mariadb", From: "8.1", Login: true, script: `
VERSION=$(curl -fsSL https://api.github.com/repos/joomla/joomla-cms/releases/latest | sed -n 's/.*"tag_name": *"\([0-9.]*\)".*/\1/p')
get "https://github.com/joomla/joomla-cms/releases/download/$VERSION/Joomla_$VERSION-Stable-Full_Package.zip" .app.zip
mkdir .new && unzip -q .app.zip -d .new && rm .app.zip && into public
cd public
printf '%s\n' "$TITLE" "$ADMIN" "$ADMIN" "$PASS" "$EMAIL" mysqli localhost "$DBNAME" "$DBPASS" "$DBNAME" jm_ 0 '' | php installation/joomla.php install >/dev/null
rm -rf installation
echo "Joomla $VERSION"`},
	{Name: "drupal", Title: "Drupal", Note: core.T("For large sites with special needs.", "Özel ihtiyaçları olan büyük siteler için."), Kind: core.KindPHP, Public: "web", DB: "mariadb", From: "8.3", Login: true, script: `
composer create-project --no-interaction --no-progress drupal/recommended-project .new
into .
composer require --no-interaction --no-progress drush/drush
cp web/sites/default/default.settings.php web/sites/default/settings.php
HOST=$(echo "$URL" | sed 's|https://||; s|\.|\\.|g')
cat >> web/sites/default/settings.php <<END
\$databases['default']['default'] = ['driver' => 'mysql', 'host' => 'localhost', 'database' => '$DBNAME', 'username' => '$DBNAME', 'password' => '$DBPASS', 'prefix' => ''];
\$settings['hash_salt'] = '$KEY';
\$settings['trusted_host_patterns'] = ['^$HOST\$'];
END
vendor/bin/drush site:install standard -y --site-name="$TITLE" --account-name="$ADMIN" --account-mail="$EMAIL" >/dev/null
printf '%s\n' '$u = user_load_by_name(getenv("ADMIN")); $u->setPassword(getenv("PASS")); $u->save();' > .home/password.php
ADMIN="$ADMIN" PASS="$PASS" vendor/bin/drush php:script password --script-path="$PWD/.home"
rm .home/password.php
echo "Drupal is ready"`},
	{Name: "laravel", Title: "Laravel", Note: core.T("A framework for own PHP programs.", "Kendi PHP programlarınız için bir çatı."), Kind: core.KindPHP, Public: "public", DB: "mariadb", From: "8.3", script: `
composer create-project --no-interaction --no-progress --prefer-dist laravel/laravel .new
into .
sed -i -e '/^#* *DB_/d' -e "s|^APP_URL=.*|APP_URL=$URL|" -e 's/^APP_ENV=.*/APP_ENV=production/' -e 's/^APP_DEBUG=.*/APP_DEBUG=false/' .env
printf 'DB_CONNECTION=mysql\nDB_HOST=localhost\nDB_PORT=3306\nDB_DATABASE=%s\nDB_USERNAME=%s\nDB_PASSWORD=%s\n' "$DBNAME" "$DBNAME" "$DBPASS" >> .env
php artisan migrate --force`},
	{Name: "nextcloud", Title: "Nextcloud", Note: core.T("Your own cloud for files, calendars and contacts.", "Dosya, takvim ve kişiler için kendi bulutunuz."), Kind: core.KindPHP, DB: "mariadb", From: "8.2", Login: true, script: `
get https://download.nextcloud.com/server/releases/latest.tar.bz2 latest.tar.bz2
get https://download.nextcloud.com/server/releases/latest.tar.bz2.sha256 .sum
grep 'latest.tar.bz2$' .sum | sha256sum -c --quiet -
rm .sum
mkdir .new && bzip2 -dc latest.tar.bz2 | tar xf - -C .new --strip-components=1 && rm latest.tar.bz2
into public
mkdir -p data
HOST=${URL#https://}
cat > public/config/autoconfig.php <<END
<?php \$AUTOCONFIG = ['directory' => '$PWD/data', 'dbtype' => 'mysql', 'dbname' => '$DBNAME', 'dbuser' => '$DBNAME', 'dbpass' => '$DBPASS', 'dbhost' => 'localhost', 'dbtableprefix' => 'oc_', 'adminlogin' => '$ADMIN', 'adminpass' => '$PASS'];
END
cd public
php -r '$_SERVER["REQUEST_METHOD"]="GET"; $_SERVER["HTTP_HOST"]=getenv("HOST"); $_SERVER["SERVER_NAME"]=getenv("HOST"); $_SERVER["REQUEST_URI"]="/index.php"; $_SERVER["SCRIPT_NAME"]="/index.php"; $_SERVER["REMOTE_ADDR"]="127.0.0.1"; require "index.php";' >/dev/null 2>&1 || true
php occ config:system:set trusted_domains 0 --value="$HOST" >/dev/null
php occ config:system:set overwrite.cli.url --value="$URL" >/dev/null
php occ status | sed -n 's/.*versionstring: /Nextcloud /p'`},
	{Name: "roundcube", Title: "Webmail (Roundcube)", Note: core.T("Read and write mail in the browser, with the mailboxes of this server.", "Bu sunucudaki posta kutularını tarayıcıdan okuyup yazın."), Kind: core.KindPHP, Public: "public_html", DB: "mariadb", From: "7.4", script: `
VERSION=$(curl -fsSL https://api.github.com/repos/roundcube/roundcubemail/releases/latest | sed -n 's/.*"tag_name": *"\([0-9.]*\)".*/\1/p')
get "https://github.com/roundcube/roundcubemail/releases/download/$VERSION/roundcubemail-$VERSION-complete.tar.gz" .app.tgz
unpack .app.tgz
into .
rm -rf installer
cat > config/config.inc.php <<END
<?php
\$config['db_dsnw'] = 'mysql://$DBNAME:$DBPASS@localhost/$DBNAME';
\$config['imap_host'] = 'tls://localhost:143';
\$config['smtp_host'] = 'tls://localhost:587';
\$config['imap_conn_options'] = \$config['smtp_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
\$config['des_key'] = '$(echo "$KEY" | cut -c1-24)';
\$config['product_name'] = 'Webmail';
\$config['plugins'] = ['archive', 'zipdownload', 'managesieve'];
END
bin/initdb.sh --dir=SQL
echo "Roundcube $VERSION"`},
	{Name: "phpmyadmin", Title: "phpMyAdmin", Note: core.T("The well-known page for MariaDB and MySQL databases.", "MariaDB ve MySQL veritabanları için bilinen sayfa."), Kind: core.KindPHP, From: "7.4", script: `
VERSION=$(curl -fsSL https://www.phpmyadmin.net/home_page/version.txt | head -n 1 | tr -cd '0-9.')
get "https://files.phpmyadmin.net/phpMyAdmin/$VERSION/phpMyAdmin-$VERSION-all-languages.tar.gz" .app.tgz
same .app.tgz "$(curl -fsSL "https://files.phpmyadmin.net/phpMyAdmin/$VERSION/phpMyAdmin-$VERSION-all-languages.tar.gz.sha256" | cut -d' ' -f1)"
unpack .app.tgz
rm -rf .new/setup
into public
mkdir -p tmp
cat > public/config.inc.php <<END
<?php
\$cfg['blowfish_secret'] = '$(echo "$KEY" | cut -c1-32)';
\$cfg['Servers'][1] = ['auth_type' => 'cookie', 'host' => 'localhost', 'AllowNoPassword' => false, 'AllowRoot' => false];
\$cfg['TempDir'] = '$PWD/tmp';
END
echo "phpMyAdmin $VERSION"`},
	{Name: "adminer", Title: "Adminer", Note: core.T("A single small page for MariaDB and PostgreSQL.", "MariaDB ve PostgreSQL için tek, küçük bir sayfa."), Kind: core.KindPHP, From: "7.4", script: `
get https://github.com/vrana/adminer/releases/download/v6.3.4/adminer-6.3.4.php .app.php
same .app.php 97c850d110c9b3207ccdea5f83c6314f2e4faacff2607e9d9d143ac89a826b70
mv .app.php public/index.php
echo "Adminer 6.3.4"`},
	{Name: "nextjs", Title: "Next.js", Note: core.T("A React app that also runs on the server.", "Sunucuda da çalışan bir React uygulaması."), Kind: core.KindNode, From: "20", start: "npx next start -H 127.0.0.1 -p $PORT", script: `
npx --yes create-next-app@latest .new/app --yes --js --no-git --use-npm
mv .new/app .app && rm -rf .new && mv .app .new && into .
npm run build`},
	{Name: "n8n", Title: "n8n", Note: core.T("Connects services with each other without programming.", "Servisleri programlama bilmeden birbirine bağlar."), Kind: core.KindNode, From: "20", start: "N8N_PORT=$PORT N8N_LISTEN_ADDRESS=127.0.0.1 npx n8n start", env: map[string]string{"N8N_DIAGNOSTICS_ENABLED": "false", "N8N_PROXY_HOPS": "1", "WEBHOOK_URL": "$URL/"}, script: `
[ -f package.json ] || npm init -y >/dev/null
npm install --no-audit --no-fund n8n`},
	{Name: "django", Title: "Django", Note: core.T("A framework for own Python programs.", "Kendi Python programlarınız için bir çatı."), Kind: core.KindPython, From: "3.11", Login: true, start: "gunicorn --bind 127.0.0.1:$PORT --workers 2 website.wsgi", script: `
pip install --disable-pip-version-check -q django gunicorn whitenoise
django-admin startproject website .
HOST=$(echo "$URL" | sed 's|https://||')
sed -i -e "s/^DEBUG = .*/DEBUG = False/" -e "s/^ALLOWED_HOSTS = .*/ALLOWED_HOSTS = ['$HOST', 'www.$HOST', '127.0.0.1']/" -e "s/^SECRET_KEY = .*/SECRET_KEY = '$KEY'/" -e "s/^    'django.middleware.security.SecurityMiddleware',/&\n    'whitenoise.middleware.WhiteNoiseMiddleware',/" website/settings.py
printf "\nSTATIC_ROOT = BASE_DIR / 'static'\nCSRF_TRUSTED_ORIGINS = ['%s']\nSECURE_PROXY_SSL_HEADER = ('HTTP_X_FORWARDED_PROTO', 'https')\n" "$URL" >> website/settings.py
pip freeze > requirements.txt
python manage.py migrate --no-input >/dev/null
python manage.py collectstatic --no-input >/dev/null
DJANGO_SUPERUSER_PASSWORD="$PASS" python manage.py createsuperuser --no-input --username "$ADMIN" --email "$EMAIL"`},
	{Name: "fastapi", Title: "FastAPI", Note: core.T("Interfaces for programs, written in Python.", "Python ile yazılan program arayüzleri (API)."), Kind: core.KindPython, From: "3.9", start: "uvicorn main:app --host 127.0.0.1 --port $PORT --proxy-headers", script: `
pip install --disable-pip-version-check -q fastapi uvicorn
printf 'from fastapi import FastAPI\n\napp = FastAPI()\n\n\n@app.get("/")\ndef home():\n    return {"hello": "world"}\n' > main.py
pip freeze > requirements.txt`},
}

func AppByName(name string) (App, bool) {
	for _, a := range Catalog {
		if a.Name == name {
			return a, true
		}
	}
	return App{}, false
}

// installApp puts a program into a fresh site.
func (p *Panel) installApp(ctx context.Context, u, t *User, s *Site, in NewSite, log func(string)) error {
	a, _ := AppByName(in.App)
	log("› " + a.Title)
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	var db Access
	if a.DB != "" {
		var list []engine.Software
		if err := c.Call(ctx, "software.list", struct{}{}, &list, nil); err != nil {
			return err
		}
		for _, x := range list {
			if x.Name == a.DB && !x.Installed {
				log("› " + x.Title)
				if err := c.Call(ctx, "software.install", engine.Named{Name: a.DB}, nil, log); err != nil {
					return err
				}
			}
		}
		if db, err = p.AddDatabase(ctx, t, NewDatabase{User: t.ID, Site: s.ID, Engine: a.DB, Name: "s" + itoa(s.ID)}); err != nil {
			return err
		}
	}
	if a.Name == "wordpress" || a.Name == "woocommerce" {
		locale := "en_US"
		if u.Locale == "tr" {
			locale = "tr_TR"
		}
		if err := c.Call(ctx, "site.wordpress", engine.WordPress{ID: s.ID, Title: in.Title, Admin: in.Admin, Password: in.Pass, Email: in.Email, Locale: locale, DB: db.Name, DBUser: db.Login, DBPass: db.Password}, nil, log); err != nil {
			return err
		}
		if a.Name == "woocommerce" {
			return c.Call(ctx, "site.run", map[string]any{"id": s.ID, "command": "cd " + s.Public + " && wp plugin install woocommerce --activate"}, nil, log)
		}
		return nil
	}
	url := "https://" + s.Domain
	input := strings.Join([]string{db.Name, db.Password, in.Admin, in.Pass, in.Email, strings.NewReplacer("'", "", `"`, "", "$", "", "`", "", `\`, "").Replace(in.Title), url, core.Secret(40)}, "\n") + "\n"
	if err := c.Call(ctx, "site.run", map[string]any{"id": s.ID, "script": head + strings.TrimSpace(a.script) + "\n", "input": input, "fresh": true}, nil, log); err != nil {
		return err
	}
	if a.start == "" {
		return nil
	}
	s.App.Start, s.App.Env = a.start, map[string]string{}
	for k, v := range a.env {
		s.App.Env[k] = strings.ReplaceAll(v, "$URL", url)
	}
	_, err = p.EditSite(ctx, t, s.ID, func(x *Site) error { x.App.Start, x.App.Env = s.App.Start, s.App.Env; return nil })
	return err
}
