install() { add; }
add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "@actual-app/sync-server@$VERSION"
	mkdir -p data
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/@actual-app/sync-server/package.json" | head -n 1; }
update() { add; }
moved() { :; }
