install() {
	program
	rm -f "$NEW/How to install Matomo.html"
	[ ! -d "$NEW/matomo" ] || { mv "$NEW/matomo" "$T/m" && rm -rf "$NEW" && mv "$T/m" "$NEW"; }
	put "$AT"
	cd "$AT"
	private config/config.ini.php <<-END
		; <?php exit; ?> DO NOT REMOVE THIS LINE
		[database]
		host = "localhost"
		username = "$DBNAME"
		password = $(js "$DBPASS")
		dbname = "$DBNAME"
		tables_prefix = "matomo_"
		adapter = "PDO\MYSQL"
		charset = "utf8mb4"

		[General]
		salt = "$(printf %s "$KEY" | cut -c1-32)"
		trusted_hosts[] = "$HOST"
		force_ssl = 1
		installation_in_progress = 1
	END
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
DbHelper::createTables();
DbHelper::createAnonymousUser();
DbHelper::recordInstallVersion();
Access::doAsSuperUser(function () {
	$m = Piwik\Plugin\Manager::getInstance();
	$m->loadActivatedPlugins();
	$m->installLoadedPlugins();
	$u = new Piwik\Updater();
	$todo = $u->getComponentUpdates();
	if ($todo) {
		$done = $u->updateComponents($todo);
		if (!empty($done['errors'])) throw new Exception(implode("\n", $done['errors']));
	}
	Piwik\Updater::recordComponentSuccessfullyUpdated('core', Piwik\Version::VERSION);
	Piwik\Plugins\UsersManager\API::getInstance()->addUser(getenv('ADMIN'), getenv('PASS'), getenv('EMAIL'));
	Piwik\Plugins\UsersManager\API::getInstance()->setSuperUserAccess(getenv('ADMIN'), true);
	Piwik\Plugins\SitesManager\API::getInstance()->addSite(getenv('TITLE'), 'https://' . getenv('HOST'));
});
Piwik\Plugins\Installation\ServerFilesGenerator::createFilesForSecurity();
$g = $c->General;
unset($g['installation_in_progress']);
$c->General = $g;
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
