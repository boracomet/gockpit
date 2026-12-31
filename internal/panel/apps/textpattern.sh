install() {
	program
	put "$AT"
	cd "$AT"
	U=$URL N=$ADMIN P=$PASS E=$EMAIL D=$DBNAME DP=$DBPASS T2=$TITLE L=$LANGUAGE php -r 'echo json_encode(["database" => ["user" => getenv("D"), "password" => getenv("DP"), "host" => "localhost", "db_name" => getenv("D"), "table_prefix" => "", "charset" => "utf8mb4"], "user" => ["full_name" => getenv("N"), "email" => getenv("E"), "login_name" => getenv("N"), "password" => getenv("P")], "site" => ["public_url" => getenv("U"), "admin_url" => getenv("U") . "/textpattern", "content_directory" => "", "language_code" => getenv("L"), "public_theme" => "four-point-nine", "admin_theme" => "hive"]]);' >"$T/setup.json"
	(cd textpattern/setup && php setup.php --config="$T/setup.json") || true
	[ -f textpattern/config.php ] || { echo "no config.php" >&2; exit 1; }
	rm -rf textpattern/setup
	chmod 640 textpattern/config.php
	N2=$TITLE php -r '$t = str_replace("\x27", "\x27\x27", getenv("N2")); echo "UPDATE txp_prefs SET val = \x27$t\x27 WHERE name = \x27sitename\x27;";' >"$T/q"
	sql "$T/q"
}
version() { sed -n "s/.*thisversion = '\([^']*\)'.*/\1/p" "$AT/textpattern/index.php"; }
