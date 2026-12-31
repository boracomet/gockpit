step() { quiet php install/cli.php -a "$@" && ! grep -q '^Error' "$T/said" || { cat "$T/said" >&2; exit 1; }; }
install() {
	program
	put "$AT"
	cd "$AT"
	kind=Mysql
	[ "$DBTYPE" = mariadb ] || kind=Postgresql
	form=$(U=$URL N=$ADMIN P=$PASS D=$DBNAME DP=$DBPASS H=$DBHOST K=$kind php -r 'echo http_build_query(["user-lang" => "en_US", "db-platform" => getenv("K"), "host-name" => getenv("H"), "db-name" => getenv("D"), "db-user-name" => getenv("D"), "db-user-password" => getenv("DP"), "site-url" => getenv("U"), "user-name" => getenv("N"), "user-pass" => getenv("P")]);')
	step step1 -d "user-lang=en_US"
	step setupConfirmation -d "$form"
	step checkPermission
	step saveSettings -d "$form"
	step buildDatabase
	step createUser -d "$form"
	step finish
	rm -rf install
}
version() { sed -n "s/.*'version' => '\([^']*\)'.*/\1/p" "$AT/application/Espo/Resources/defaults/systemConfig.php" "$AT/data/config.php" "$AT/data/state.php" 2>/dev/null | head -n 1; }
update() { cd "$AT" && php command.php upgrade -y; }
password() { cd "$AT" && printf '%s\n' "$PASS" | quiet php command.php set-password "$ADMIN"; }
