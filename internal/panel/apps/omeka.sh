settings() {
	{
		echo "user = \"$DBNAME\""
		echo "password = \"$DBPASS\""
		echo "dbname = \"$DBNAME\""
		echo 'host = "localhost"'
	} >"$AT/config/database.ini"
	chmod 640 "$AT/config/database.ini"
}
install() {
	program
	put "$AT"
	settings
	cd "$AT"
	U=${URL%"$SUB"} N=$ADMIN P=$PASS E=$EMAIL TT=$TITLE php -d display_errors=stderr -r '
		require "bootstrap.php";
		$app = Omeka\Mvc\Application::init(require "application/config/application.config.php");
		$i = $app->getServiceManager()->get("Omeka\Installer");
		$i->registerVars("Omeka\Installation\Task\CreateFirstUserTask", ["email" => getenv("E"), "name" => getenv("N"), "password-confirm" => ["password" => getenv("P"), "password-confirm" => getenv("P")]]);
		$i->registerVars("Omeka\Installation\Task\AddDefaultSettingsTask", ["administrator_email" => getenv("E"), "installation_title" => getenv("TT"), "time_zone" => "UTC", "locale" => "", "server_url" => getenv("U")]);
		if (!$i->install()) { fwrite(STDERR, implode("\n", array_map("strval", $i->getErrors()))); exit(1); }'
}
version() { sed -n "s/.*const VERSION = '\([^']*\)'.*/\1/p" "$AT/application/Module.php"; }
update() {
	program
	for d in modules themes; do
		for x in "$AT/$d"/*; do [ -e "$NEW/$d/$(basename "$x")" ] || cp -a "$x" "$NEW/$d/"; done
	done
	renew "$AT" config files .htaccess
	cd "$AT"
	php -d display_errors=stderr -r '
		require "bootstrap.php";
		$app = Omeka\Mvc\Application::init(require "application/config/application.config.php");
		$s = $app->getServiceManager();
		$s->get("Omeka\MigrationManager")->upgrade();
		$s->get("Omeka\Settings")->set("version", $s->get("Omeka\Status")->getVersion());'
}
password() {
	echo "UPDATE user SET password_hash = $(quoted "$(crypt)") WHERE email = $(quoted "$EMAIL");" >"$T/q"
	sql "$T/q"
}
moved() { settings; }
