install() {
	add
	settings
	up "env NODE_ENV=production node -r ./addresses.js current/index.js"
	n=0
	until post /ghost/api/admin/authentication/setup/ <<-END 2>"$T/why"
		{"setup": [{"name": $(js "$(nick)"), "email": $(js "$EMAIL"), "password": $(js "$PASS"), "blogTitle": $(js "$TITLE")}]}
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
	# Ghost wants to know the network cards of the server, and a site does not get to see them.
	echo 'require("os").networkInterfaces = () => ({}); require("module").syncBuiltinESMExports();' >addresses.js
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
	cd "$T"
	quiet npm pack --silent "ghost@$VERSION" # npm checks the sum of what it fetches
	tar xf ghost-*.tgz --no-same-owner
	cd package
	if [ -f pnpm-lock.yaml ]; then
		pnpm=$(sed -n 's/.*"packageManager": "\(pnpm@[0-9.]*\).*/\1/p' package.json)
		quiet npx --yes "${pnpm:-pnpm}" install --prod --frozen-lockfile --store-dir "$T/store"
	else
		quiet npm install --omit=dev --no-audit --no-fund
	fi
	rm -rf "$S/current" # Ghost looks for itself in a folder of this name
	mv "$T/package" "$S/current"
	cd "$S"
	mkdir -p content/themes
	for x in current/content/themes/*; do
		to=content/themes/$(basename "$x")
		rm -rf "$to"
		cp -a "$x" "$to"
	done
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/current/package.json" | head -n 1; }
update() { add; }
password() {
	cd "$S/current"
	P=$PASS node -e 'require("@tryghost/security").password.hash(process.env.P).then(h => console.log(h))' >"$T/h"
	echo "UPDATE users SET password = $(sqlq "$(cat "$T/h")"), status = 'active' WHERE email = $(sqlq "$EMAIL");" >"$T/q"
	sql "$T/q"
}
moved() { settings; }
