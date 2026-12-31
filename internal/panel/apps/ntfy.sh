install() {
	binary
	private server.yml <<-END
		base-url: "$URL"
		cache-file: "$S/data/cache.db"
		attachment-cache-dir: "$S/data/files"
		auth-file: "$S/data/user.db"
		auth-default-access: "deny-all"
		enable-login: true
		behind-proxy: true
		upstream-base-url: "https://ntfy.sh"
	END
	up "app/ntfy serve --config server.yml --listen-http 127.0.0.1:$SPORT"
	down
	NTFY_PASSWORD=$PASS quiet app/ntfy user --config server.yml add --role=admin "$ADMIN"
}
version() { cd "$S" && app/ntfy --help 2>/dev/null | sed -n 's/^ntfy \([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { binary; }
password() { cd "$S" && NTFY_PASSWORD=$PASS quiet app/ntfy user --config server.yml change-pass "$ADMIN"; }
moved() { sed -i -e "s|^base-url: .*|base-url: \"$URL\"|" -e "s|: \"/.*/data/|: \"$S/data/|" "$S/server.yml"; }
