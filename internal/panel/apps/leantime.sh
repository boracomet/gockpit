install() {
	program
	put "$AT"
	cd "$AT"
	cp config/sample.env config/.env
	settings
	quiet php bin/leantime db:migrate --email="$EMAIL" --password="$PASS" --company-name="$TITLE" --first-name="$ADMIN" --last-name=Admin
}
settings() {
	envs config/.env <<-END
		LEAN_APP_URL=$URL
		LEAN_DB_HOST=localhost
		LEAN_DB_USER=$DBNAME
		LEAN_DB_PASSWORD=$DBPASS
		LEAN_DB_DATABASE=$DBNAME
		LEAN_SESSION_PASSWORD=$KEY
		LEAN_DEFAULT_TIMEZONE=UTC
		LEAN_ALLOW_TELEMETRY=false
		LEAN_EMAIL_RETURN=projects@$HOST
	END
	chmod 640 config/.env
}
version() { sed -n "s/.*appVersion = '\([^']*\)'.*/\1/p" "$AT/app/Core/Configuration/AppSettings.php"; }
update() {
	program
	added app/Plugins
	renew "$AT" config/.env userfiles public/userfiles storage/logs
	cd "$AT"
	php bin/leantime db:migrate --no-interaction
	quiet php bin/leantime cache:clearAll || true
}
password() {
	echo "UPDATE zp_user SET password = $(quoted "$(crypt)") WHERE username = $(quoted "$EMAIL");" >"$T/q"
	sql "$T/q"
}
# It writes down where its files lie, and "cache:clearAll" leaves that as it is.
moved() {
	cd "$AT"
	settings
	rm -rf storage/framework/cache/installation storage/framework/composerPaths.php storage/framework/viewPaths.php
	quiet php bin/leantime cache:clearAll || true
}
