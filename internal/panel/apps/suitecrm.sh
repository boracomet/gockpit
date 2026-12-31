install() {
	program
	put "$AT"
	cd "$AT"
	chmod +x bin/console
	quiet php bin/console suitecrm:app:install -u "$ADMIN" -p "$PASS" -U "$DBNAME" -P "$DBPASS" -H 127.0.0.1 -N "$DBNAME" -S "$URL" -d no -W true --no-interaction
	[ -f public/legacy/config.php ] || { cat "$T/said" >&2; exit 1; }
}
version() { cat "$AT/VERSION"; }
password() {
	P=$PASS php -r 'echo password_hash(md5(getenv("P")), PASSWORD_BCRYPT);' >"$T/h"
	echo "UPDATE users SET user_hash = $(quoted "$(cat "$T/h")") WHERE user_name = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
