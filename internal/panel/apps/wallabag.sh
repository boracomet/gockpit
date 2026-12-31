install() {
	program
	put "$AT"
	cd "$AT"
	cp app/config/parameters.yml.dist app/config/parameters.yml
	settings
	quiet php -d memory_limit=512M bin/console wallabag:install --env=prod --no-interaction
	# The installer makes a user whose name and password everybody knows.
	quiet php bin/console fos:user:create "$ADMIN" "$EMAIL" "$PASS" --super-admin --env=prod --no-interaction
	if [ "$ADMIN" != wallabag ]; then quiet php bin/console fos:user:deactivate wallabag --env=prod --no-interaction; fi
}
settings() {
	D=$DBNAME P=$DBPASS U=$URL N=$TITLE K=$KEY H=$HOST M=$MAILER php -r '
		$f = "app/config/parameters.yml"; $t = file_get_contents($f);
		foreach (["database_driver" => "pdo_mysql", "database_host" => "127.0.0.1", "database_port" => "3306", "database_name" => getenv("D"), "database_user" => getenv("D"), "database_password" => getenv("P"), "domain_name" => getenv("U"), "secret" => getenv("K"), "server_name" => getenv("N"), "fosuser_registration" => false, "from_email" => "reading@" . getenv("H"), "twofactor_sender" => "reading@" . getenv("H"), "mailer_dsn" => "sendmail://default?command=" . str_replace(" ", "%%20", getenv("M")) . "%%20-t%%20-i"] as $k => $v)
			if ($k !== "server_name" || getenv("N") !== "") $t = preg_replace_callback("/^(    " . $k . ": ).*/m", fn($m) => $m[1] . json_encode($v, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE), $t);
		file_put_contents($f, $t);'
	chmod 640 app/config/parameters.yml
}
version() { sed -n 's/^ *version: *\([0-9.]*\).*/\1/p' "$AT/app/config/wallabag.yml" | head -n 1; }
update() {
	program
	renew "$AT" app/config/parameters.yml data web/assets/images
	cd "$AT"
	rm -rf var/cache
	php bin/console doctrine:migrations:migrate --env=prod --no-interaction
	quiet php bin/console cache:clear --env=prod
}
password() { cd "$AT" && quiet php bin/console fos:user:change-password "$ADMIN" "$PASS" --env=prod; }
moved() { cd "$AT" && settings && rm -rf var/cache; }
