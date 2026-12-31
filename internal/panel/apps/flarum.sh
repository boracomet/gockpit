install() {
	program
	put "$AT"
	cd "$AT"
	U=$URL N=$ADMIN P=$PASS E=$EMAIL D=$DBNAME DP=$DBPASS TT=$TITLE php -r 'echo json_encode(["debug" => false, "baseUrl" => getenv("U"), "databaseConfiguration" => ["driver" => "mysql", "host" => "localhost", "port" => 3306, "database" => getenv("D"), "username" => getenv("D"), "password" => getenv("DP"), "prefix" => ""], "adminUser" => ["username" => getenv("N"), "password" => getenv("P"), "email" => getenv("E")], "settings" => ["forum_title" => getenv("TT"), "mail_driver" => "sendmail", "mail_from" => "forum@" . parse_url(getenv("U"), PHP_URL_HOST)]]);' >"$T/setup.json"
	php flarum install --file="$T/setup.json" >"$T/said" 2>&1 || { tail -n 20 "$T/said" >&2; exit 1; }
	[ -f config.php ] || { cat "$T/said" >&2; exit 1; }
	cp composer.lock storage/.composer.lock
	[ -z "$SUB" ] || change .htaccess "s|^\( *\)# *RewriteBase /.*|\1RewriteBase $SUB/|"
	chmod 640 config.php
}
version() { cd "$AT" && php -r '$i = require "vendor/composer/installed.php"; echo ltrim($i["versions"]["flarum/core"]["pretty_version"], "v");'; }
update() {
	cd "$AT"
	cmp -s composer.lock storage/.composer.lock || { echo "extensions were added with Composer, so update it with: composer update" >&2; exit 1; }
	program
	renew "$AT" config.php storage assets extend.php .htaccess
	cp composer.lock storage/.composer.lock
	php flarum migrate
	php flarum assets:publish
	php flarum cache:clear
}
password() {
	echo "DELETE FROM access_tokens WHERE user_id = (SELECT id FROM users WHERE username = $(quoted "$ADMIN")); UPDATE users SET password = $(quoted "$(crypt)") WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
moved() {
	cd "$AT"
	D=$DBNAME P=$DBPASS U=$URL php -r '$c = require "config.php"; $c["url"] = getenv("U"); $c["database"]["database"] = $c["database"]["username"] = getenv("D"); $c["database"]["password"] = getenv("P"); file_put_contents("config.php", "<?php return " . var_export($c, true) . ";\n");'
	[ ! -f .htaccess ] || change .htaccess "s|^\( *\)#* *RewriteBase /.*|\1RewriteBase $SUB/|"
	quiet php flarum cache:clear
}
