install() {
	quiet composer create-project --no-interaction --no-progress "drupal/recommended-project:$VERSION" "$T/new"
	NEW=$T/new
	put "$AT"
	cd "$AT"
	# drush is what the panel talks to Drupal with. A new Drupal is sometimes ahead of a helper of it.
	composer require --no-interaction --no-progress --with-all-dependencies drush/drush >"$T/said" 2>&1 || quiet composer require --no-interaction --no-progress --with-all-dependencies drush/drush 'chi-teck/drupal-code-generator:^4@dev'
	cp web/sites/default/default.settings.php web/sites/default/settings.php
	settings
	quiet vendor/bin/drush site:install standard -y --site-name="$TITLE" --account-name="$ADMIN" --account-mail="$EMAIL"
	password
}
settings() {
	driver=mysql
	[ "$DBTYPE" = mariadb ] || driver=pgsql
	cat >>web/sites/default/settings.php <<END
\$databases['default']['default'] = ['driver' => '$driver', 'host' => '$DBHOST', 'database' => '$DBNAME', 'username' => '$DBNAME', 'password' => '$DBPASS', 'prefix' => ''];
\$settings['hash_salt'] = '$KEY';
\$settings['trusted_host_patterns'] = ['^$(echo "$HOST" | sed 's|\.|\\.|g')\$', '^www\.$(echo "$HOST" | sed 's|\.|\\.|g')\$'];
\$settings['config_sync_directory'] = '../config/sync';
END
	mkdir -p config/sync
}
version() { sed -n "s/.*const VERSION = '\([^']*\)'.*/\1/p" "$AT/web/core/lib/Drupal.php"; }
update() {
	cd "$AT"
	chmod u+w web/sites/default web/sites/default/*.php
	composer update --no-interaction --no-progress --with-all-dependencies 'drupal/core-*' drush/drush
	vendor/bin/drush updatedb -y
	vendor/bin/drush cache:rebuild
}
password() {
	printf '%s\n' '$u = user_load_by_name(getenv("ADMIN")); $u->setPassword(getenv("PASS")); $u->save();' >"$T/password.php"
	cd "$AT"
	ADMIN=$ADMIN PASS=$PASS vendor/bin/drush php:script password --script-path="$T"
}
login() { cd "$AT" && vendor/bin/drush user:login --name="$ADMIN" --uri="$URL" --no-browser; }
moved() {
	cd "$AT"
	chmod u+w web/sites/default web/sites/default/settings.php
	change web/sites/default/settings.php -e "/^\\\$databases\['default'\]/d" -e "/^\\\$settings\['hash_salt'\] = '/d" -e "/^\\\$settings\['trusted_host_patterns'\]/d" -e "/^\\\$settings\['config_sync_directory'\]/d"
	settings
	vendor/bin/drush cache:rebuild
}
