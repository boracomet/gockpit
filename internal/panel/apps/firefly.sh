install() {
	program
	put "$AT"
	cd "$AT"
	cp .env.example .env
	settings
	envs .env <<-END
		SITE_OWNER=$EMAIL
		APP_KEY=$(printf %s "$KEY" | cut -c1-32)
		DEFAULT_LANGUAGE=$([ "$LANGUAGE" = en ] && echo en_US || echo "${LANGUAGE}_$(echo "$LANGUAGE" | tr a-z A-Z)")
		STATIC_CRON_TOKEN=$(printf %s "$KEY$KEY" | tail -c 32)
	END
	quiet php artisan firefly-iii:upgrade-database --no-interaction
	quiet php artisan firefly-iii:laravel-passport-keys --no-interaction
	inside <<-'END'
		$u = app(\FireflyIII\Repositories\User\UserRepositoryInterface::class)->store(["blocked" => false, "blocked_code" => null, "email" => getenv("EMAIL"), "role" => "owner"]);
		$u->password = \Illuminate\Support\Facades\Hash::make(getenv("PASS"));
		$u->save();
		// Whoever signs up gets a group of their own for the money; without one nothing can be written down.
		(new class { use \FireflyIII\Support\Authentication\HandlesUserRegistrationTrait; public function group($u) { $this->createGroupMembership($u, true); } })->group($u);
	END
}
settings() {
	kind=mysql port=3306
	[ "$DBTYPE" = mariadb ] || kind=pgsql port=5432
	envs .env <<-END
		APP_URL=$URL
		TZ=UTC
		DB_CONNECTION=$kind
		DB_HOST=127.0.0.1
		DB_PORT=$port
		DB_DATABASE=$DBNAME
		DB_USERNAME=$DBNAME
		DB_PASSWORD=$DBPASS
		COOKIE_SECURE=true
		MAIL_MAILER=sendmail
		MAIL_FROM=money@$HOST
		MAIL_SENDMAIL_COMMAND=$MAILER -t -i
	END
	chmod 640 .env
}
version() { sed -n "s/.*'version' *=> *'\([^']*\)'.*/\1/p" "$AT/config/firefly.php" | head -n 1; }
update() {
	program
	renew "$AT" .env storage
	cd "$AT"
	quiet php artisan cache:clear
	quiet php artisan view:clear
	php artisan firefly-iii:upgrade-database --no-interaction
	quiet php artisan firefly-iii:laravel-passport-keys --no-interaction
}
password() {
	echo "UPDATE users SET password = $(quoted "$(crypt)") WHERE email = $(quoted "$EMAIL");" >"$T/q"
	sql "$T/q"
}
moved() { cd "$AT" && settings && quiet php artisan cache:clear; }
