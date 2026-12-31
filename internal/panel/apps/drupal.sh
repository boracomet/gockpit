install() {
	quiet composer create-project --no-interaction --no-progress "drupal/recommended-project:$VERSION" "$T/new"
	NEW=$T/new
	put "$AT"
	cd "$AT"
	# drush is what the panel talks to Drupal with. A new Drupal is sometimes ahead of a helper of it.
	composer require --no-interaction --no-progress --with-all-dependencies drush/drush >"$T/said" 2>&1 || quiet composer require --no-interaction --no-progress --with-all-dependencies drush/drush 'chi-teck/drupal-code-generator:^4@dev'
	cp web/sites/default/default.settings.php web/sites/default/settings.php
	settings
	# Drupal's own way to be installed by a program.
	cat >"$T/install.php" <<'END'
<?php
$loader = require getcwd() . '/autoload.php';
require_once 'core/includes/install.core.inc';
$pass = getenv('PASS');
install_drupal($loader, ['interactive' => FALSE, 'site_path' => 'sites/default', 'parameters' => ['profile' => 'standard', 'langcode' => 'en'], 'forms' => ['install_configure_form' => [
	'site_name' => getenv('TITLE'), 'site_mail' => getenv('EMAIL'), 'account' => ['name' => getenv('ADMIN'), 'mail' => getenv('EMAIL'), 'pass' => ['pass1' => $pass, 'pass2' => $pass]],
	'enable_update_status_module' => TRUE, 'enable_update_status_emails' => NULL]]]);
END
	cd web
	TITLE=$TITLE EMAIL=$EMAIL ADMIN=$ADMIN PASS=$PASS quiet php "$T/install.php"
	cd ..
	# A new Drupal has no page for visitors yet and answers them "Access denied". Until there is one, they see the sign-in.
	[ ! -f vendor/bin/dr ] || quiet tool config:set --no-interaction system.site page.front /user/login
	quiet tool cache:rebuild # who came in between was told that there is no page, and Drupal remembers that
}
# Since Drupal 12 the commands of drush belong to a program of Drupal itself.
tool() { if [ -f vendor/bin/dr ]; then php vendor/bin/dr "$@"; else php vendor/bin/drush "$@"; fi; }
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
	set -- update --no-interaction --no-progress --with-all-dependencies 'drupal/core-*' drush/drush
	# Composer takes no part with a known weakness, but Drupal may ask for just that part. The old Drupal would be worse.
	composer "$@" || COMPOSER_NO_SECURITY_BLOCKING=1 composer "$@"
	if [ -f vendor/bin/dr ]; then tool updatedb --no-interaction; else tool updatedb -y; fi
	tool cache:rebuild
}
password() {
	cat >"$T/password.php" <<'END'
<?php
$loader = require getcwd() . '/autoload.php';
$request = Symfony\Component\HttpFoundation\Request::create(getenv('URL') . '/');
$kernel = Drupal\Core\DrupalKernel::createFromRequest($request, $loader, 'prod');
$kernel->boot();
$kernel->preHandle($request);
$u = user_load_by_name(getenv('ADMIN'));
$u->setPassword(getenv('PASS'));
$u->save();
END
	cd "$AT/web"
	URL=$URL ADMIN=$ADMIN PASS=$PASS quiet php "$T/password.php"
}
login() {
	cd "$AT"
	if [ -f vendor/bin/dr ]; then set -- --url="$URL"; else set -- --uri="$URL" --no-browser; fi
	tool user:login --name="$ADMIN" "$@" | grep '^http'
}
moved() {
	cd "$AT"
	chmod u+w web/sites/default web/sites/default/settings.php
	change web/sites/default/settings.php -e "/^\\\$databases\['default'\]/d" -e "/^\\\$settings\['hash_salt'\] = '/d" -e "/^\\\$settings\['trusted_host_patterns'\]/d" -e "/^\\\$settings\['config_sync_directory'\]/d"
	settings
	tool cache:rebuild
}
