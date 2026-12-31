install() {
	add
	cat >data/settings.js <<'END'
module.exports = {
	flowFile: "flows.json",
	credentialSecret: require("fs").readFileSync(__dirname + "/secret", "utf8").trim(),
	adminAuth: { type: "credentials", users: require("./users.json") },
	uiHost: "127.0.0.1",
	uiPort: process.env.PORT || 1880,
	externalModules: {},
	editorTheme: { tours: false },
	functionExternalModules: true,
};
END
	echo "$KEY" | private data/secret
	password
}
add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "node-red@$VERSION"
	mkdir -p data
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/node-red/package.json"; }
update() { add; }
password() {
	cd "$S"
	A=$ADMIN P=$PASS node -e 'console.log(JSON.stringify([{username: process.env.A, password: require("bcryptjs").hashSync(process.env.P, 8), permissions: "*"}]))' >"$T/users"
	private data/users.json <"$T/users"
}
moved() { :; }
