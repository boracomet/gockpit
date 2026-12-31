install() {
	program
	put "$AT"
	cd "$AT"
	private "$T/config.yml" <<-END
		installer:
		    admin:
		        name: $(js "$ADMIN")
		        password: $(js "$PASS")
		        email: $(js "$EMAIL")
		    board:
		        lang: en
		        name: $(js "$TITLE")
		        description: $(js "$TITLE")
		    database:
		        dbms: $([ "$DBTYPE" = mariadb ] && echo mysqli || echo postgres)
		        dbhost: 127.0.0.1
		        dbport: ~
		        dbuser: $DBNAME
		        dbpasswd: $(js "$DBPASS")
		        dbname: $DBNAME
		        table_prefix: phpbb_
		    email:
		        enabled: true
		        smtp_delivery: false
		        smtp_host: ~
		        smtp_port: ~
		        smtp_auth: ~
		        smtp_user: ~
		        smtp_pass: ~
		    server:
		        cookie_secure: true
		        server_protocol: https://
		        force_server_vars: false
		        server_name: $HOST
		        server_port: 443
		        script_path: ${SUB:-/}
		    extensions: []
	END
	quiet php install/phpbbcli.php install "$T/config.yml"
	grep -q PHPBB_INSTALLED config.php || { cat "$T/said" >&2; exit 1; }
	rm -rf install
	chmod 640 config.php
}
version() { sed -n "s/.*define('PHPBB_VERSION', '\([^']*\)').*/\1/p" "$AT/includes/constants.php" | head -n 1; }
update() {
	program
	rm -rf "$NEW/install"
	for d in ext styles language; do
		for x in "$AT/$d"/*; do [ ! -e "$x" ] || [ -e "$NEW/$d/$(basename "$x")" ] || cp -a "$x" "$NEW/$d/"; done
	done
	renew "$AT" config.php files images/avatars/upload store
	cd "$AT"
	rm -rf cache/production
	php bin/phpbbcli.php db:migrate --safe-mode
	quiet php bin/phpbbcli.php cache:purge || true
}
password() {
	echo "UPDATE phpbb_users SET user_password = $(quoted "$(crypt)") WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
moved() {
	cd "$AT"
	D=$DBNAME P=$DBPASS php -r '$f = "config.php"; $t = file_get_contents($f); foreach (["dbname" => "D", "dbuser" => "D", "dbpasswd" => "P"] as $k => $e) $t = preg_replace_callback("/^\\\$$k = .*;/m", fn() => "\$$k = " . var_export(getenv($e), true) . ";", $t); file_put_contents($f, $t);'
	for kv in "server_name=$HOST" "cookie_domain=" "script_path=${SUB:-/}"; do quiet php bin/phpbbcli.php config:set "${kv%%=*}" "${kv#*=}" || true; done
	rm -rf cache/production
}
