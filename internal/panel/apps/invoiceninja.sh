install() {
	program
	put "$AT"
	cd "$AT"
	cp .env.example .env
	settings
	envs .env <<-END
		APP_KEY=
		UPDATE_SECRET=$(printf %s "$KEY" | cut -c1-24)
	END
	quiet php artisan key:generate --force --no-interaction
	quiet php artisan migrate:fresh --seed --force --no-interaction
	quiet php artisan ninja:create-account --email="$EMAIL" --password="$PASS" --no-interaction
	quiet php artisan optimize --no-interaction
}
settings() {
	envs .env <<-END
		APP_URL=$URL
		REACT_URL=$URL
		DB_HOST=localhost
		DB_DATABASE=$DBNAME
		DB_USERNAME=$DBNAME
		DB_PASSWORD=$DBPASS
		REQUIRE_HTTPS=true
		TRUSTED_PROXIES=127.0.0.1
		MAIL_MAILER=sendmail
		MAIL_FROM_ADDRESS=invoices@$HOST
		PDF_GENERATOR=snappdf
	END
	chmod 640 .env
}
version() { tr -d ' \n' <"$AT/VERSION.txt"; }
update() {
	program
	renew "$AT" .env storage public/storage
	cd "$AT"
	quiet php artisan optimize:clear
	php artisan migrate --force --no-interaction
	quiet php artisan ninja:post-update --no-interaction || true
	quiet php artisan optimize
}
password() {
	echo "UPDATE users SET password = $(quoted "$(crypt)") WHERE email = $(quoted "$EMAIL");" >"$T/q"
	sql "$T/q"
}
moved() { cd "$AT" && settings && quiet php artisan optimize; }
