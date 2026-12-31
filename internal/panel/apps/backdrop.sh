install() {
	program
	put "$AT"
	cd "$AT"
	quiet php core/scripts/install.sh --root="$AT" --db-url="mysql://$DBNAME:$DBPASS@localhost/$DBNAME" --account-name="$ADMIN" --account-pass="$PASS" --account-mail="$EMAIL" --site-name="$TITLE" --site-mail="$EMAIL" --langcode=en --clean-url=1
	chmod 640 settings.php
	printf '\n$base_url = %s;\n' "'$URL'" >>settings.php
}
version() { sed -n "s/.*'BACKDROP_VERSION', *'\([^']*\)'.*/\1/p" "$AT/core/includes/bootstrap.inc"; }
update() {
	program
	rm -rf "$AT/core"
	mv "$NEW/core" "$AT/core"
	cd "$AT"
	printf '%s\n' '<?php' 'define("BACKDROP_ROOT", getcwd()); define("MAINTENANCE_MODE", "update"); $_SERVER += ["HTTP_HOST" => getenv("HOST"), "REMOTE_ADDR" => "127.0.0.1", "REQUEST_METHOD" => "GET", "SCRIPT_NAME" => "/index.php", "REQUEST_URI" => "/", "SERVER_SOFTWARE" => "cli"];' \
		'require "core/includes/bootstrap.inc"; require "core/includes/update.inc"; require "core/includes/install.inc"; backdrop_bootstrap(BACKDROP_BOOTSTRAP_FULL); backdrop_load_updates(); update_fix_compatibility();' \
		'$start = []; foreach (update_get_update_list() as $m => $u) if (isset($u["start"])) $start[$m] = $u["start"];' \
		'foreach (update_resolve_dependencies($start) as $f => $u) { if (empty($u["allowed"])) continue; $c = ["results" => [], "sandbox" => []]; do { update_do_one($u["module"], $u["number"], $u["dependency_map"] ?? [], $c); } while (($c["finished"] ?? 1) < 1); echo $f, "\n"; }' 'backdrop_flush_all_caches();' >"$T/up.php"
	HOST=$HOST php "$T/up.php"
}
password() {
	cd "$AT/core"
	php scripts/password-hash.sh "$PASS" | sed -n 's/.*hash: //p' >"$T/hash"
	printf "UPDATE users SET pass = '%s' WHERE name = '%s';\n" "$(cat "$T/hash")" "$ADMIN" >"$T/q"
	sql "$T/q"
}
moved() {
	cd "$AT"
	D="mysql://$DBNAME:$DBPASS@localhost/$DBNAME" U=$URL php -r '$f = "settings.php"; $t = preg_replace_callback("#mysql://[^@]*@localhost/[A-Za-z0-9_]*#", fn() => getenv("D"), file_get_contents($f));
		file_put_contents($f, preg_replace_callback("/^\\\$base_url = .*/m", fn() => "\$base_url = " . var_export(getenv("U"), true) . ";", $t));'
	printf 'TRUNCATE cache; TRUNCATE cache_bootstrap; TRUNCATE cache_page; TRUNCATE cache_menu;\n' >"$T/q"
	sql "$T/q" || true
}
