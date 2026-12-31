install() {
	program
	put "$AT"
	cd "$AT"
	language=en_GB
	case $LANGUAGE in en) ;; pt) language=pt_PT ;; *) language=${LANGUAGE}_$(echo "$LANGUAGE" | tr a-z A-Z) ;; esac
	[ -f "locales/$language.mo" ] || [ -f "locales/$language.po" ] || language=en_GB
	quiet php bin/console database:install --no-interaction --force --reconfigure --no-telemetry --default-language=$language --db-host=localhost --db-name="$DBNAME" --db-user="$DBNAME" --db-password="$DBPASS"
	# It comes with four users whose passwords everybody knows.
	quiet php bin/console user:create "$ADMIN" --password="$PASS" --no-interaction
	quiet php bin/console user:grant "$ADMIN" --profile=4 --entity=0 --recursive --no-interaction
	echo "UPDATE glpi_users SET is_active = 0 WHERE name IN ('glpi', 'tech', 'normal', 'post-only') AND name <> $(quoted "$ADMIN"); UPDATE glpi_configs SET value = $(quoted "$URL") WHERE name = 'url_base';" >"$T/q"
	sql "$T/q"
	rm -f install/install.php
}
version() { ls "$AT/version" | head -n 1; }
update() {
	program
	for d in plugins marketplace; do
		for x in "$AT/$d"/*; do [ -e "$NEW/$d/$(basename "$x")" ] || cp -a "$x" "$NEW/$d/"; done
	done
	renew "$AT" config files
	cd "$AT"
	php bin/console database:update --no-interaction --no-telemetry
	rm -f install/install.php
}
password() { cd "$AT" && quiet php bin/console user:reset_password "$ADMIN" --password="$PASS" --no-interaction; }
