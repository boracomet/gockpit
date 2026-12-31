install() {
	unpacked
	kind=mariadb port=3306
	[ "$DBTYPE" = mariadb ] || kind=postgres port=5432
	private "$S/config.json" <<-END
		{"production": {
			"domain": "$HOST", "protocolUseSSL": true, "urlAddPort": false, "host": "127.0.0.1", "hsts": {"enable": false},
			"sessionSecret": "$KEY", "email": true, "allowEmailRegister": false, "allowAnonymous": false, "allowAnonymousEdits": true, "allowFreeURL": false,
			"uploadsPath": "$S/uploads", "imageUploadType": "filesystem",
			"db": {"username": "$DBNAME", "password": $(js "$DBPASS"), "database": "$DBNAME", "host": "127.0.0.1", "port": $port, "dialect": "$kind"}
		}}
	END
	cd "$S/app"
	up "env NODE_ENV=production CMD_CONFIG_FILE=$S/config.json CMD_PORT=$SPORT node app.js"
	down
	NODE_ENV=production CMD_CONFIG_FILE=$S/config.json quiet node bin/manage_users --add "$EMAIL" --pass "$PASS"
}
unpacked() {
	program
	rm -rf "$S/app"
	mv "$NEW" "$S/app"
	cd "$S/app"
	corepack enable --install-directory "$T" 2>/dev/null || true
	PATH=$T:$PATH
	export COREPACK_ENABLE_DOWNLOAD_PROMPT=0
	command -v yarn >/dev/null || { quiet npm install --prefix "$T/y" @yarnpkg/cli-dist && PATH=$T/y/node_modules/.bin:$PATH; }
	quiet yarn workspaces focus --production || quiet yarn install --immutable
	mkdir -p "$S/uploads"
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/app/package.json" | head -n 1; }
update() { unpacked; }
password() { cd "$S/app" && NODE_ENV=production CMD_CONFIG_FILE=$S/config.json quiet node bin/manage_users --reset "$EMAIL" --pass "$PASS"; }
