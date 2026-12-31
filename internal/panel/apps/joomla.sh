install() {
	program
	put "$AT"
	cd "$AT"
	db=mysqli
	[ "$DBTYPE" = mariadb ] || db=pgsql
	php installation/joomla.php install --site-name="$TITLE" --admin-user="$ADMIN" --admin-username="$ADMIN" --admin-password="$PASS" --admin-email="$EMAIL" --db-type=$db --db-host="$DBHOST" --db-user="$DBNAME" --db-pass="$DBPASS" --db-name="$DBNAME" --db-prefix=jm_ --db-encryption=0 --public-folder='' -n >/dev/null
	rm -rf installation
	cp htaccess.txt .htaccess
	[ -z "$SUB" ] || change .htaccess "s|^# *RewriteBase /.*|RewriteBase $SUB/|"
	php cli/joomla.php config:set sef_rewrite=true force_ssl=2 -n >/dev/null
	chmod 640 configuration.php
}
version() { sed -n -e 's/.*MAJOR_VERSION *= *\([0-9]*\).*/\1/p' -e 's/.*MINOR_VERSION *= *\([0-9]*\).*/\1/p' -e 's/.*PATCH_VERSION *= *\([0-9]*\).*/\1/p' "$AT/libraries/src/Version.php" | paste -sd.; }
update() {
	program
	rm -rf "$NEW/installation" "$NEW/images"
	put "$AT"
	cd "$AT"
	php cli/joomla.php maintenance:database --fix -n
	php cli/joomla.php update:extensions:check -n >/dev/null || true
	php cli/joomla.php cache:clean -n >/dev/null || true
}
password() { cd "$AT" && php cli/joomla.php user:reset-password --username="$ADMIN" --password="$PASS" -n >/dev/null; }
moved() {
	cd "$AT"
	chmod 640 configuration.php
	for kv in "user=$DBNAME" "password=$DBPASS" "db=$DBNAME" "log_path=$AT/administrator/logs" "tmp_path=$AT/tmp"; do
		KV=$kv php -r '[$k, $v] = explode("=", getenv("KV"), 2); $f = "configuration.php"; $t = file_get_contents($f); file_put_contents($f, preg_replace_callback("/(public \\\$$k = ).*;/", fn($m) => $m[1] . var_export($v, true) . ";", $t));'
	done
	[ ! -f .htaccess ] || change .htaccess "s|^#* *RewriteBase /.*|RewriteBase $SUB/|"
}
