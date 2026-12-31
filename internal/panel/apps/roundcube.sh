install() {
	program
	rm -rf "$NEW/installer" "$NEW/public_html/installer.php"
	put "$AT"
	cd "$AT"
	cat >config/config.inc.php <<END
<?php
\$config['imap_host'] = 'tls://localhost:143';
\$config['smtp_host'] = 'tls://localhost:587';
\$config['imap_conn_options'] = \$config['smtp_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
\$config['des_key'] = '$(echo "$KEY" | cut -c1-24)';
\$config['product_name'] = $(phpq "$TITLE");
\$config['language'] = $([ "$LANGUAGE" = en ] && echo null || echo "'$LANGUAGE'");
\$config['plugins'] = ['archive', 'zipdownload', 'managesieve'];
END
	database
	quiet php bin/initdb.sh --dir=SQL
	chmod 640 config/config.inc.php
}
database() {
	kind=mysql
	[ "$DBTYPE" = mariadb ] || kind=pgsql
	change config/config.inc.php "/^\$config\['db_dsnw'\]/d"
	echo "\$config['db_dsnw'] = '$kind://$DBNAME:$DBPASS@$DBHOST/$DBNAME';" >>config/config.inc.php
}
version() { sed -n "s/.*define('RCMAIL_VERSION', '\([^']*\)').*/\1/p" "$AT/program/include/iniset.php"; }
update() {
	program
	rm -rf "$NEW/installer" "$NEW/public_html/installer.php"
	for d in plugins skins; do
		for x in "$AT/$d"/*; do [ -e "$NEW/$d/$(basename "$x")" ] || cp -a "$x" "$NEW/$d/"; done
	done
	cp -a "$AT/config/config.inc.php" "$NEW/config/"
	renew "$AT" logs
	cd "$AT"
	php bin/updatedb.sh --package=roundcube --dir=SQL
}
moved() { cd "$AT" && database; }
