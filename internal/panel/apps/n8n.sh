install() {
	npm_add "n8n@$VERSION"
	# The first visitor would become the owner. Give it its owner before anybody else can come.
	export N8N_USER_FOLDER=$S/data N8N_DIAGNOSTICS_ENABLED=false
	up "env N8N_PORT=$SPORT N8N_LISTEN_ADDRESS=127.0.0.1 N8N_RUNNERS_BROKER_PORT=$SPORT N8N_RUNNERS_BROKER_LISTEN_ADDRESS=127.0.0.2 node -r ./runner.cjs node_modules/n8n/bin/n8n start"
	n=0
	# While it starts it says "please wait" to everything, and calls that a success.
	until post /rest/owner/setup 2>"$T/why" <<-END && grep -q '"data"' "$T/answer"
		{"email": $(js "$EMAIL"), "firstName": $(js "$(nick)"), "lastName": "-", "password": $(js "$PASS")}
	END
	do
		n=$((n + 1))
		[ $n -lt 40 ] || { cat "$T/why" "$T/answer" >&2; exit 1; }
		sleep 3
	done
	curl -sS --max-time 60 "$HERE/rest/settings" | grep -q '"showSetupOnFirstLoad":false' || { echo "n8n did not take its owner" >&2; exit 1; }
	down
}
npm_add() {
	cd "$S"
	[ -f package.json ] || echo '{"private": true}' >package.json
	quiet npm install --no-audit --no-fund --save-exact "$@"
	mkdir -p data
	# The steps with code run in a second program, and n8n waits for it on a port of its own. A site has one port, so that
	# one is used twice, on another address of this machine. n8n always sends the second program to 127.0.0.1.
	cat >runner.cjs <<-'END'
		const child = require('node:child_process'), { spawn } = child;
		child.spawn = (file, args, options) => {
			const env = options?.env, broker = 'N8N_RUNNERS_TASK_BROKER_URI';
			if (env?.[broker]) options = { ...options, env: { ...env, [broker]: env[broker].replace('127.0.0.1', '127.0.0.2') } };
			return spawn(file, args, options);
		};
	END
}
version() { sed -n 's/^  "version": "\([^"]*\)".*/\1/p' "$S/node_modules/n8n/package.json"; }
update() { npm_add "n8n@$VERSION"; }
