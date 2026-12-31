install() {
	npm_add "n8n@$VERSION"
	# The first visitor would become the owner. Give it its owner before anybody else can come.
	export N8N_USER_FOLDER=$S/data N8N_DIAGNOSTICS_ENABLED=false
	up "env N8N_PORT=$SPORT N8N_LISTEN_ADDRESS=127.0.0.1 node node_modules/n8n/bin/n8n start"
	n=0
	until post /rest/owner/setup 2>"$T/why" <<-END
		{"email": $(js "$EMAIL"), "firstName": $(js "$(nick)"), "lastName": "-", "password": $(js "$PASS")}
	END
	do
		n=$((n + 1))
		[ $n -lt 40 ] || { cat "$T/why" >&2; exit 1; }
		sleep 3
	done
	down
}
npm_add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "$@"
	mkdir -p data
}
version() { sed -n 's/^  "version": "\([^"]*\)".*/\1/p' "$S/node_modules/n8n/package.json"; }
update() { npm_add "n8n@$VERSION"; }
