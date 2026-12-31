install() {
	program
	put "$AT"
	cd "$AT"
	php concrete/bin/concrete c5:install --no-interaction --db-server=localhost --db-username="$DBNAME" --db-password="$DBPASS" --db-database="$DBNAME" --site="$TITLE" --canonical-url="$URL" --starting-point=atomik_full --admin-email="$EMAIL" --admin-password="$PASS" >/dev/null
	php concrete/bin/concrete c5:config set concrete.seo.url_rewriting true -g >/dev/null
	front .
}
version() { sed -n "s/.*'version' => '\([^']*\)'.*/\1/p" "$AT/concrete/config/concrete.php" | head -n 1; }
update() {
	program
	rm -rf "$AT/concrete"
	mv "$NEW/concrete" "$AT/concrete"
	cd "$AT"
	php concrete/bin/concrete c5:update --no-interaction --force
	php concrete/bin/concrete c5:clear-cache --no-interaction
}
password() { cd "$AT" && php concrete/bin/concrete c5:config get concrete.version >/dev/null && printf '%s\n' '<?php $u = \Concrete\Core\User\UserInfo::getByID(1); $u->changePassword(getenv("PASS"));' >"$T/p.php" && PASS=$PASS php concrete/bin/concrete c5:exec "$T/p.php"; }
moved() {
	cd "$AT"
	rm -rf application/files/cache
	printf "<?php\nreturn ['default-connection' => 'concrete', 'connections' => ['concrete' => ['driver' => 'concrete_pdo_mysql', 'server' => 'localhost', 'database' => %s, 'username' => %s, 'password' => %s, 'character_set' => 'utf8mb4', 'collation' => 'utf8mb4_unicode_ci']]];\n" "$(phpq "$DBNAME")" "$(phpq "$DBNAME")" "$(phpq "$DBPASS")" >application/config/database.php
	php concrete/bin/concrete c5:config set seo.canonical_url "$URL" -g >/dev/null
	URL=$URL php -r '1;'
	printf '%s\n' '<?php $s = \Concrete\Core\Support\Facade\Application::getFacadeApplication()->make("site")->getDefault(); $s->getConfigRepository()->save("seo.canonical_url", getenv("URL"));' >"$T/u.php"
	URL=$URL php concrete/bin/concrete c5:exec "$T/u.php"
	front .
}
