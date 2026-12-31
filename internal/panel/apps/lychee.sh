install() {
	program
	put "$AT"
	cd "$AT"
	cp .env.example .env
	settings
	quiet php artisan key:generate --force --no-interaction
	quiet php artisan migrate --force --no-interaction
	LYCHEE_CREATE_USER_PASSWORD=$PASS quiet php artisan lychee:create_user "$ADMIN" --may-administrate --may-edit-own-settings --may-upload
	echo "UPDATE configs SET value = $(quoted "$TITLE") WHERE \`key\` = 'site_title';" >"$T/q"
	[ "$DBTYPE" = mariadb ] || change "$T/q" 's/`//g'
	sql "$T/q"
}
settings() {
	kind=mysql port=3306
	[ "$DBTYPE" = mariadb ] || kind=pgsql port=5432
	envs .env <<-END
		APP_URL=$URL
		APP_FORCE_HTTPS=true
		DB_CONNECTION=$kind
		DB_HOST=127.0.0.1
		DB_PORT=$port
		DB_DATABASE=$DBNAME
		DB_USERNAME=$DBNAME
		DB_PASSWORD=$DBPASS
		SESSION_SECURE_COOKIE=true
		MAIL_DRIVER=sendmail
		MAIL_FROM_ADDRESS=photos@$HOST
	END
	chmod 640 .env
}
version() { head -n 1 "$AT/version.md"; }
update() {
	program
	cp -an "$AT/public/dist/." "$NEW/public/dist/" 2>/dev/null || true
	renew "$AT" .env storage public/uploads public/sym database/database.sqlite
	cd "$AT"
	php artisan migrate --force --no-interaction
	quiet php artisan optimize:clear
}
password() { cd "$AT" && quiet php artisan lychee:update_user "$ADMIN" "$PASS"; }
moved() { cd "$AT" && settings && quiet php artisan optimize:clear; }
