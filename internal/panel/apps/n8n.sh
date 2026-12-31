install() { npm_add "n8n@$VERSION"; }
npm_add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "$@"
	mkdir -p data
}
version() { sed -n 's/^  "version": "\([^"]*\)".*/\1/p' "$S/node_modules/n8n/package.json"; }
update() { npm_add "n8n@$VERSION"; }
