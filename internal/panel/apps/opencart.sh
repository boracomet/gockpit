install() {
	program
	NEW=$NEW/upload
	mkdir -p "$AT"
	cp -a "$NEW/." "$AT/"
	cd "$AT"
	cp config-dist.php config.php
	cp admin/config-dist.php admin/config.php
	# Its installer takes no password of more than 20 characters. The real one follows.
	php install/cli_install.php install --username "$ADMIN" --email "$EMAIL" --password "$(head -c 9 /dev/urandom | base64 | tr -dc a-z0-9A-Z)x9" --http_server "$URL/" --db_driver mysqli --db_hostname localhost --db_username "$DBNAME" --db_password "$DBPASS" --db_database "$DBNAME" --db_port 3306 --db_prefix oc_ >"$T/said" 2>&1 || true
	grep -q SUCCESS "$T/said" || { cat "$T/said" >&2; exit 1; }
	password
	{
		echo "UPDATE oc_setting SET value = $(quoted "$TITLE") WHERE \`key\` = 'config_name';"
		echo "UPDATE oc_setting SET value = REPLACE(value, '\"meta_title\":\"Your Store\"', $(quoted "\"meta_title\":$(js "$TITLE")")) WHERE \`key\` = 'config_description';"
	} >"$T/q"
	sql "$T/q"
	rm -rf install config-dist.php admin/config-dist.php
	away
	cp .htaccess.txt .htaccess
	[ -z "$SUB" ] || change .htaccess "s|^RewriteBase /.*|RewriteBase $SUB/|"
	chmod 640 config.php admin/config.php
}
# away keeps the storage, with its logs and sessions, where no visitor gets.
away() { # it lies beside the site, so OpenCart gets a site of its own
	mkdir -p "$S/.storage"
	to=$S/.storage/$(echo "opencart$SUB" | tr / -)
	[ -d "$to" ] || mv "$AT/system/storage" "$to"
	STORE="define('DIR_STORAGE', '$to/');"
	change config.php "s|^define('DIR_STORAGE'.*|$STORE|"
	change admin/config.php "s|^define('DIR_STORAGE'.*|$STORE|"
}
version() { sed -n "s/^define('VERSION', '\([^']*\)').*/\1/p" "$AT/index.php"; }
password() {
	echo "UPDATE oc_user SET password = $(quoted "$(crypt)") WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
