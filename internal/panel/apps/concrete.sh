install() {
	program
	put "$AT"
	cd "$AT"
	quiet php concrete/bin/concrete c5:install --no-interaction --db-server=localhost --db-username="$DBNAME" --db-password="$DBPASS" --db-database="$DBNAME" --site="$TITLE" --canonical-url="$URL/" --starting-point=atomik_full --admin-email="$EMAIL" --admin-password="$PASS"
	quiet php concrete/bin/concrete c5:config set concrete.seo.url_rewriting true -g
	front .
}
version() { sed -n "s/.*'version' => '\([^']*\)'.*/\1/p" "$AT/concrete/config/concrete.php" | head -n 1; }
update() {
	program
	rm -rf "$AT/concrete"
	mv "$NEW/concrete" "$AT/concrete"
	cd "$AT"
	php concrete/bin/concrete c5:update --no-interaction
	php concrete/bin/concrete c5:clear-cache --no-interaction
}
# What a script returns is the exit code here, and one that returns nothing counts as 1.
password() {
	cd "$AT"
	printf '%s\n' '<?php \Concrete\Core\User\UserInfo::getByID(1)->changePassword(getenv("PASS")); return 0;' >"$T/p.php"
	PASS=$PASS php concrete/bin/concrete c5:exec "$T/p.php"
}
moved() {
	cd "$AT"
	rm -rf application/files/cache
	printf "<?php\nreturn ['default-connection' => 'concrete', 'connections' => ['concrete' => ['driver' => 'concrete_pdo_mysql', 'server' => 'localhost', 'database' => %s, 'username' => %s, 'password' => %s, 'character_set' => 'utf8mb4', 'collation' => 'utf8mb4_unicode_ci']]];\n" "$(phpq "$DBNAME")" "$(phpq "$DBNAME")" "$(phpq "$DBPASS")" >application/config/database.php
	printf '%s\n' '<?php $s = \Concrete\Core\Support\Facade\Application::getFacadeApplication()->make("site")->getDefault(); $s->getConfigRepository()->save("seo.canonical_url", getenv("URL")); return 0;' >"$T/u.php"
	URL=$URL php concrete/bin/concrete c5:exec "$T/u.php"
	front .
}
