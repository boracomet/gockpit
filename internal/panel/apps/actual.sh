install() {
	add
	export ACTUAL_DATA_DIR=$S/data
	up "env ACTUAL_HOSTNAME=127.0.0.1 ACTUAL_PORT=$SPORT node node_modules/@actual-app/sync-server/build/bin/actual-server.js"
	post /account/bootstrap <<-END
		{"loginMethod": "password", "password": $(js "$PASS")}
	END
	down
}
add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "@actual-app/sync-server@$VERSION"
	mkdir -p data
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/@actual-app/sync-server/package.json" | head -n 1; }
update() { add; }
moved() { :; }
