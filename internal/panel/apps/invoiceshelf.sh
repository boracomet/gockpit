install() {
	program
	put "$AT"
	cd "$AT"
	cp .env.example .env
	settings
	quiet php artisan key:generate --force --no-interaction
	quiet php artisan storage:link --no-interaction || true
}
settings() {
	envs .env <<-END
		APP_URL=$URL
		DB_CONNECTION=mysql
		DB_HOST=127.0.0.1
		DB_PORT=3306
		DB_DATABASE=$DBNAME
		DB_USERNAME=$DBNAME
		DB_PASSWORD=$DBPASS
		SESSION_DOMAIN=$HOST
		SANCTUM_STATEFUL_DOMAIN=$HOST
	END
	chmod 640 .env
}
version() { head -n 1 "$AT/version.md"; }
update() {
	program
	renew "$AT" .env storage Modules
	cd "$AT"
	php artisan migrate --force --no-interaction
	quiet php artisan storage:link --no-interaction || true
	quiet php artisan optimize:clear
}
moved() { cd "$AT" && settings && quiet php artisan optimize:clear; }
