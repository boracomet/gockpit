install() {
	quiet composer create-project --no-interaction --no-progress --prefer-dist "laravel/laravel" "$T/new"
	NEW=$T/new
	put "$AT"
	cd "$AT"
	kind=mysql port=3306
	[ "$DBTYPE" = mariadb ] || kind=pgsql port=5432
	envs .env <<-END
		APP_NAME=$TITLE
		APP_ENV=production
		APP_DEBUG=false
		APP_URL=$URL
		DB_CONNECTION=$kind
		DB_HOST=$DBHOST
		DB_PORT=$port
		DB_DATABASE=$DBNAME
		DB_USERNAME=$DBNAME
		DB_PASSWORD=$DBPASS
	END
	chmod 640 .env
	quiet php artisan migrate --force
}
version() { cd "$AT" && php artisan --version | sed 's/[^0-9.]//g'; }
