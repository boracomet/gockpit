occ() { php -d memory_limit=512M occ --no-interaction "$@"; }
install() {
	program
	put "$AT"
	cd "$AT"
	mkdir -p "$S/data"
	kind=mysql
	[ "$DBTYPE" = mariadb ] || kind=pgsql
	quiet occ maintenance:install --database="$kind" --database-host="$DBHOST" --database-name="$DBNAME" --database-user="$DBNAME" --database-pass="$DBPASS" --admin-user="$ADMIN" --admin-pass="$PASS" --admin-email="$EMAIL" --data-dir="$S/data"
	address
	quiet occ config:system:set default_language --value="$LANGUAGE"
	quiet occ config:system:set mail_smtpmode --value=sendmail
	quiet occ config:system:set mail_from_address --value=cloud
	quiet occ config:system:set mail_domain --value="$HOST"
	quiet occ theming:config name "$TITLE" || true
	quiet occ background:cron
}
address() {
	quiet occ config:system:set trusted_domains 0 --value="$HOST"
	quiet occ config:system:set overwrite.cli.url --value="$URL"
	quiet occ config:system:set overwriteprotocol --value=https
	quiet occ config:system:set htaccess.RewriteBase --value="$SUB/"
	quiet occ maintenance:update:htaccess
}
version() { sed -n "s/.*OC_VersionString = '\([^']*\)'.*/\1/p" "$AT/version.php"; }
update() {
	program
	cd "$AT"
	quiet occ maintenance:mode --on || true
	for x in apps/*; do [ -e "$NEW/$x" ] || cp -a "$x" "$NEW/apps/"; done
	mkdir "$T/config"
	cd "$S"
	renew "$AT" config/config.php data themes
	cd "$AT"
	occ upgrade
	quiet occ maintenance:mode --off
	quiet occ maintenance:update:htaccess
	quiet occ db:add-missing-indices || true
}
password() { cd "$AT" && OC_PASS=$PASS quiet occ user:resetpassword --password-from-env "$ADMIN"; }
moved() {
	cd "$AT"
	D=$DBNAME P=$DBPASS X=$S/data H=$HOST php -r 'require "config/config.php"; $CONFIG["dbname"] = $CONFIG["dbuser"] = getenv("D"); $CONFIG["dbpassword"] = getenv("P"); $CONFIG["datadirectory"] = getenv("X"); $CONFIG["trusted_domains"] = [getenv("H")]; $CONFIG["instanceid"] = "oc" . bin2hex(random_bytes(5)); file_put_contents("config/config.php", "<?php\n\$CONFIG = " . var_export($CONFIG, true) . ";\n");'
	address
	quiet occ maintenance:data-fingerprint
}
