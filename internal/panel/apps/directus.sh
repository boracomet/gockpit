install() {
	add
	kind=mysql port=3306
	[ "$DBTYPE" = mariadb ] || kind=pg port=5432
	mailer sendmail
	private .env <<-END
		HOST=127.0.0.1
		PUBLIC_URL=$URL
		DB_CLIENT=$kind
		DB_HOST=127.0.0.1
		DB_PORT=$port
		DB_DATABASE=$DBNAME
		DB_USER=$DBNAME
		DB_PASSWORD=$DBPASS
		SECRET=$KEY
		TELEMETRY=false
		IP_TRUST_PROXY=true
		REFRESH_TOKEN_COOKIE_SECURE=true
		SESSION_COOKIE_SECURE=true
		STORAGE_LOCATIONS=local
		STORAGE_LOCAL_ROOT=./uploads
		EXTENSIONS_PATH=./extensions
		EMAIL_TRANSPORT=sendmail
		EMAIL_FROM=content@$HOST
		EMAIL_SENDMAIL_PATH=$S/sendmail
	END
	ADMIN_EMAIL=$EMAIL ADMIN_PASSWORD=$PASS PROJECT_NAME=$TITLE quiet npx directus bootstrap
}
add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "directus@$VERSION"
	mkdir -p uploads extensions
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/directus/package.json" | head -n 1; }
update() {
	add
	npx directus database migrate:latest
}
password() { cd "$S" && quiet node node_modules/.bin/directus users passwd --email "$EMAIL" --password "$PASS"; }
