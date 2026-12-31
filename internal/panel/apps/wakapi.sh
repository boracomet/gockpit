install() {
	binary
	settings
	up "app/wakapi -config config.yml"
	printf %s "$PASS" >"$T/pass"
	curl -fsS -o "$T/answer" --data-urlencode "username=$ADMIN" --data-urlencode "email=$EMAIL" --data-urlencode "password@$T/pass" --data-urlencode "password_repeat@$T/pass" --data-urlencode "location=UTC" "$HERE/signup"
	down
	change config.yml 's/^  allow_signup: .*/  allow_signup: false/'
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
moved() { sed -i -e "s|^  public_url: .*|  public_url: $URL|" -e "s|^  port: .*|  port: $SPORT|" -e "s|^  name: .*|  name: $S/data/wakapi.db|" "$S/config.yml"; }
