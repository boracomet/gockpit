install() {
	add
	mkdir -p app data
	cat >app/index.js <<'END'
const express = require("express");
const { Noco } = require("nocodb");
(async () => {
	const app = express();
	const server = app.listen(process.env.PORT, "127.0.0.1");
	app.use(await Noco.init({}, server, app));
})();
END
	{
		echo "NC_PUBLIC_URL=$URL"
		echo "NC_AUTH_JWT_SECRET=$KEY"
		echo "NC_DISABLE_TELE=true"
		echo "NC_INVITE_ONLY_SIGNUP=true"
		echo "NC_ADMIN_EMAIL=$EMAIL"
		echo "NC_ADMIN_PASSWORD='$PASS'"
	} | private app/.env
}
add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "nocodb@$VERSION" express
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/nocodb/package.json" | head -n 1; }
update() { add; }
