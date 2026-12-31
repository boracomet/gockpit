install() {
	unpacked
	settings
	up "node server"
	post /finalize <<-END
		{"adminEmail": $(js "$EMAIL"), "adminPassword": $(js "$PASS"), "adminPasswordConfirm": $(js "$PASS"), "siteUrl": $(js "$URL"), "telemetry": false}
	END
	grep -q '"ok":true' "$T/answer" || { cat "$T/answer" >&2; exit 1; }
	down
}
unpacked() {
	program
	rm -rf "$S/app"
	mv "$NEW" "$S/app"
	cd "$S/app"
}
settings() {
	kind=postgres port=5432
	[ "$DBTYPE" = postgresql ] || kind=mariadb port=3306
	private "$S/app/config.yml" <<-END
		port: $SPORT
		bindIP: 127.0.0.1
		db:
		  type: $kind
		  host: 127.0.0.1
		  port: $port
		  user: $DBNAME
		  pass: $(js "$DBPASS")
		  db: $DBNAME
		  ssl: false
		logLevel: warn
		dataPath: $S/data
	END
	mkdir -p "$S/data"
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/app/package.json" | head -n 1; }
update() {
	cp -p "$S/app/config.yml" "$T/"
	unpacked
	mv "$T/config.yml" "$S/app/"
}
password() {
	cd "$S/app"
	P=$PASS node -e 'console.log(require("bcryptjs").hashSync(process.env.P, 12))' >"$T/h"
	t='"users"'
	[ "$DBTYPE" = postgresql ] || t=users
	echo "UPDATE $t SET password = $(sqlq "$(cat "$T/h")") WHERE email = $(sqlq "$EMAIL");" >"$T/q"
	sql "$T/q"
}
moved() {
	settings
	k='"key"'
	[ "$DBTYPE" = postgresql ] || k='`key`'
	echo "UPDATE settings SET value = $(sqlq "{\"v\": $(js "$URL")}") WHERE $k = 'host';" >"$T/q"
	sql "$T/q"
}
