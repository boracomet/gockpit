install() {
	program
	mkdir -p "$AT"
	cp -a "$NEW/upload/." "$AT/"
	cd "$AT"
	cp include/ost-sampleconfig.php include/ost-config.php
	# Its installer refuses the name admin, so the wished name follows afterwards.
	web setup/install.php <<-END || true
		s=install
		name=$TITLE
		email=support@$HOST
		helpdesk_url=$URL/
		lang_id=en_US
		fname=$ADMIN
		lname=$ADMIN
		admin_email=$EMAIL
		username=panel_setup
		passwd=$PASS
		passwd2=$PASS
		prefix=ost_
		dbhost=localhost
		dbname=$DBNAME
		dbuser=$DBNAME
		dbpass=$DBPASS
		timezone=UTC
	END
	grep -q "OSTINSTALLED',TRUE" include/ost-config.php || { sed 's/<[^>]*>//g' "$T/page" | grep -v '^\s*$' | tail -n 40 >&2; exit 1; }
	echo "UPDATE ost_staff SET username = $(quoted "$ADMIN") WHERE username = 'panel_setup';" >"$T/q"
	sql "$T/q"
	rm -rf setup
	chmod 640 include/ost-config.php
}
version() { sed -n "s/.*define('THIS_VERSION', 'v\([^']*\)').*/\1/p" "$AT/bootstrap.php"; }
update() {
	program
	NEW=$NEW/upload
	mv "$NEW/setup" "$T/setup"
	keep=$T/keep
	mkdir "$keep"
	cp -a "$AT/include/ost-config.php" "$keep/"
	for d in plugins i18n; do [ ! -d "$AT/include/$d" ] || cp -a "$AT/include/$d" "$keep/"; done
	cp -an "$keep/." "$NEW/include/"
	cp -a "$keep/ost-config.php" "$NEW/include/"
	renew "$AT" .htaccess
	mv "$T/setup" "$AT/setup"
	cd "$AT"
	php manage.php upgrade -v || { rm -rf setup; exit 1; }
	rm -rf setup
}
password() {
	echo "UPDATE ost_staff SET passwd = $(quoted "$(crypt)"), change_passwd = 0 WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
