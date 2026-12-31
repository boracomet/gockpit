install() {
	inner
	put "$AT"
	cd "$AT"
	quiet php install/index_cli.php --step=all --language="$LANGUAGE" --timezone=UTC --base_uri="$SUB/" --domain="$HOST" --db_server=localhost --db_user="$DBNAME" --db_password="$DBPASS" --db_name="$DBNAME" --db_clear=0 --db_create=0 --prefix=ps_ --name="$TITLE" --country="$([ "$LANGUAGE" = en ] && echo gb || echo "$LANGUAGE")" --firstname=Shop --lastname=Admin --password="$PASS" --email="$EMAIL" --ssl=1 --rewrite=1 --fixtures=0
	[ -f app/config/parameters.php ] || { cat "$T/said" >&2; exit 1; }
	rm -rf install
	# It refuses to open its administration while the folder has its usual name.
	[ ! -d admin ] || mv admin "admin$(echo "$KEY" | tr -dc a-z0-9 | cut -c1-9)"
	echo "$URL/$(desk)/"
	chmod 640 app/config/parameters.php
}
# inner unpacks the archive that lies in the archive.
inner() {
	program
	mkdir "$T/inner"
	unzip -q "$NEW/prestashop.zip" -d "$T/inner"
	rm -rf "$NEW"
	NEW=$T/inner
}
version() { sed -n "s/.*const VERSION = '\([^']*\)'.*/\1/p" "$AT/src/Core/Version.php" "$AT/app/AppKernel.php" 2>/dev/null | head -n 1; }
desk() { for d in "$AT"/admin*/; do if [ -d "$d/themes" ] && [ -f "$d/index.php" ]; then basename "$d"; fi; done | head -n 1; }
password() {
	echo "UPDATE ps_employee SET passwd = $(quoted "$(crypt)") WHERE email = $(quoted "$EMAIL");" >"$T/q"
	sql "$T/q"
}
