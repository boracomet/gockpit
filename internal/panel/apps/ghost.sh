install() {
	add
	settings
	up "env NODE_ENV=production node node_modules/ghost/index.js"
	n=0
	until post /ghost/api/admin/authentication/setup/ <<-END 2>"$T/why"
		{"setup": [{"name": $(js "$ADMIN"), "email": $(js "$EMAIL"), "password": $(js "$PASS"), "blogTitle": $(js "$TITLE")}]}
	END
	do
		n=$((n + 1))
		[ $n -lt 40 ] || { cat "$T/why" >&2; exit 1; }
		sleep 3
	done
	down
}
settings() {
	cd "$S"
	mkdir -p content/data content/images content/files content/media content/logs content/settings content/themes content/adapters content/public
	private config.production.json <<-END
		{
			"url": "$URL",
			"server": {"host": "127.0.0.1", "port": $SPORT},
			"database": {"client": "mysql", "connection": {"host": "127.0.0.1", "port": 3306, "user": "$DBNAME", "password": $(js "$DBPASS"), "database": "$DBNAME", "charset": "utf8mb4"}},
			"mail": {"transport": "SMTP", "from": "news@$HOST", "options": {"host": "127.0.0.1", "port": 25, "ignoreTLS": true}},
			"paths": {"contentPath": "$S/content"},
			"security": {"staffDeviceVerification": false},
			"logging": {"transports": ["stdout"], "level": "error"},
			"process": "local"
		}
	END
}
add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "ghost@$VERSION"
	mkdir -p content/themes
	for x in node_modules/ghost/content/themes/*; do
		to=content/themes/$(basename "$x")
		rm -rf "$to"
		cp -a "$x" "$to"
	done
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/ghost/package.json" | head -n 1; }
update() { add; }
password() {
	P=$PASS node -e 'console.log(require("bcryptjs").hashSync(process.env.P, 10))' >"$T/h"
	echo "UPDATE users SET password = $(sqlq "$(cat "$T/h")"), status = 'active' WHERE email = $(sqlq "$EMAIL");" >"$T/q"
	sql "$T/q"
}
moved() { settings; }
