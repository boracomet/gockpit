install() {
	binary
	settings
}
settings() {
	cd "$S"
	private config.yml <<-END
		env: production
		server:
		  listen_ipv4: 127.0.0.1
		  listen_ipv6: "-"
		  port: $SPORT
		  base_path: /
		  public_url: $URL
		app:
		  leaderboard_enabled: false
		db:
		  dialect: sqlite3
		  name: $S/data/wakapi.db
		security:
		  password_salt: "$KEY"
		  insecure_cookies: false
		  allow_signup: true
		mail:
		  enabled: false
	END
}
version() { cd "$S" && app/wakapi -version 2>/dev/null | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { binary; }
moved() { sed -i "s|^  public_url: .*|  public_url: $URL|" "$S/config.yml"; }
