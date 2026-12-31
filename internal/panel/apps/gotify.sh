install() {
	binary
	mv app/gotify-linux-* app/gotify
	settings
	export GOTIFY_DEFAULTUSER_NAME="$ADMIN" GOTIFY_DEFAULTUSER_PASS="$PASS" # counts at the first start only
	up "app/gotify serve"
	down
}
settings() {
	private gotify-server.env <<-END
		GOTIFY_SERVER_LISTENADDR=127.0.0.1
		GOTIFY_SERVER_PORT=$SPORT
		GOTIFY_SERVER_TRUSTEDPROXIES=127.0.0.1/32
		GOTIFY_SERVER_SECURECOOKIE=true
		GOTIFY_DATABASE_DIALECT=sqlite3
		GOTIFY_DATABASE_CONNECTION=data/gotify.db
		GOTIFY_UPLOADEDIMAGESDIR=data/images
		GOTIFY_PLUGINSDIR=data/plugins
		GOTIFY_REGISTRATION=false
	END
}
version() { sed -n 's/^version=//p' "$S/.version" 2>/dev/null; }
update() {
	binary
	mv app/gotify-linux-* app/gotify
}
moved() { cd "$S" && settings; }
password() { cd "$S" && quiet app/gotify user set-password "$ADMIN" "$PASS"; }
