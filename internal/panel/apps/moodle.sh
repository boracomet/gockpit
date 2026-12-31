install() {
	program
	put "$AT"
	cd "$AT"
	mkdir -p "$S/moodledata"
	kind=mariadb
	[ "$DBTYPE" = mariadb ] || kind=pgsql
	quiet php admin/cli/install.php --non-interactive --agree-license --chmod=0750 --lang=en --wwwroot="$URL" --dataroot="$S/moodledata" --dbtype=$kind --dbhost="$DBHOST" --dbname="$DBNAME" --dbuser="$DBNAME" --dbpass="$DBPASS" --prefix=mdl_ --fullname="$TITLE" --shortname="$HOST" --adminuser="$(echo "$ADMIN" | tr A-Z a-z)" --adminpass="$PASS" --adminemail="$EMAIL"
	chmod 640 config.php
}
version() { sed -n "s/^\$release *= *'\([0-9.]*\).*/\1/p" "$AT/public/version.php" "$AT/version.php" 2>/dev/null | head -n 1; }
update() {
	program
	renew "$AT" config.php moodledata
	cd "$AT"
	php admin/cli/upgrade.php --non-interactive
}
password() { cd "$AT" && quiet php admin/cli/reset_password.php --username="$(echo "$ADMIN" | tr A-Z a-z)" --password="$PASS" --ignore-password-policy; }
