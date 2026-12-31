install() {
	program
	rm -f "$NEW/How to install Matomo.html"
	[ ! -d "$NEW/matomo" ] || { mv "$NEW/matomo" "$T/m" && rm -rf "$NEW" && mv "$T/m" "$NEW"; }
	put "$AT"
	cd "$AT"
	cat >"$T/setup.php" <<'END'
<?php
use Piwik\Access;
use Piwik\Config;
use Piwik\DbHelper;
define('PIWIK_DOCUMENT_ROOT', getcwd());
define('PIWIK_INCLUDE_PATH', getcwd());
define('PIWIK_USER_PATH', getcwd());
define('PIWIK_ENABLE_DISPATCH', false);
define('PIWIK_ENABLE_ERROR_HANDLER', false);
define('PIWIK_ENABLE_SESSION_START', false);
$_SERVER['HTTP_HOST'] = getenv('HOST');
require 'core/bootstrap.php';
$env = new Piwik\Application\Environment('cli');
$env->init();
$c = Config::getInstance();
$c->General = array_merge((array) $c->General, ['salt' => bin2hex(random_bytes(16)), 'trusted_hosts' => [getenv('HOST')], 'force_ssl' => 1, 'installation_in_progress' => 1]);
$c->database = array_merge((array) $c->database, ['host' => 'localhost', 'username' => getenv('DBNAME'), 'password' => getenv('DBPASS'), 'dbname' => getenv('DBNAME'), 'tables_prefix' => 'matomo_', 'adapter' => 'PDO\MYSQL', 'charset' => 'utf8mb4']);
$c->forceSave();
DbHelper::createTables();
DbHelper::createAnonymousUser();
DbHelper::recordInstallVersion();
Access::doAsSuperUser(function () {
	Access::getInstance();
	$u = new Piwik\Updater();
	$todo = $u->getComponentUpdates();
	if ($todo) {
		$done = $u->updateComponents($todo);
		if (!empty($done['errors'])) throw new Exception(implode("\n", $done['errors']));
	}
	Piwik\Updater::recordComponentSuccessfullyUpdated('core', Piwik\Version::VERSION);
	Piwik\Plugins\UsersManager\API::getInstance()->addUser(getenv('ADMIN'), getenv('PASS'), getenv('EMAIL'));
	(new Piwik\Plugins\UsersManager\UserUpdater())->setSuperUserAccessWithoutCurrentPassword(getenv('ADMIN'), true);
	Piwik\Plugins\SitesManager\API::getInstance()->addSite(getenv('TITLE'), 'https://' . getenv('HOST'));
});
Piwik\Plugins\Installation\ServerFilesGenerator::createFilesForSecurity();
unset($c->General['installation_in_progress']);
$c->forceSave();
echo "ready\n";
END
	HOST=$HOST DBNAME=$DBNAME DBPASS=$DBPASS ADMIN=$ADMIN PASS=$PASS EMAIL=$EMAIL TITLE=$TITLE quiet php "$T/setup.php"
	grep -q ready "$T/said" || { tail -n 25 "$T/said" >&2; exit 1; }
	chmod 640 config/config.ini.php
}
version() { sed -n "s/.*const VERSION = '\([^']*\)'.*/\1/p" "$AT/core/Version.php"; }
update() {
	program
	rm -f "$NEW/How to install Matomo.html"
	[ ! -d "$NEW/matomo" ] || { mv "$NEW/matomo" "$T/m" && rm -rf "$NEW" && mv "$T/m" "$NEW"; }
	for x in "$AT"/plugins/*; do [ -e "$NEW/plugins/$(basename "$x")" ] || cp -a "$x" "$NEW/plugins/"; done
	cp -a "$AT/config/config.ini.php" "$NEW/config/"
	renew "$AT" misc/user .htaccess
	cd "$AT"
	php console core:update --yes --no-interaction
	quiet php console core:clear-caches || true
}
password() {
	P=$PASS php -r 'echo password_hash(md5(getenv("P")), PASSWORD_DEFAULT);' >"$T/h"
	echo "UPDATE matomo_user SET password = $(quoted "$(cat "$T/h")") WHERE login = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
moved() {
	cd "$AT"
	D=$DBNAME P=$DBPASS H=$HOST php -r '$f = "config/config.ini.php"; $t = file_get_contents($f); foreach (["username" => "D", "dbname" => "D", "password" => "P"] as $k => $e) $t = preg_replace_callback("/^$k = .*/m", fn() => "$k = \"" . addcslashes(getenv($e), "\"\\") . "\"", $t, 1); $t = preg_replace("/^trusted_hosts\[\] = .*\n/m", "", $t); $t = preg_replace("/^\[General\]\n/m", "[General]\ntrusted_hosts[] = \"" . getenv("H") . "\"\n", $t, 1); file_put_contents($f, $t);'
	rm -rf tmp/cache tmp/templates_c
}
