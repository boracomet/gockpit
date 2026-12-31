install() {
	binary
	mkdir -p music
	settings
	up "app/navidrome --configfile navidrome.toml --address 127.0.0.1 --port $SPORT --datafolder ./data --musicfolder ./music"
	post /auth/createAdmin <<-END
		{"username": $(js "$ADMIN"), "password": $(js "$PASS")}
	END
	down
}
settings() {
	private navidrome.toml <<-END
		BaseUrl = "$URL"
		EnableInsightsCollector = false
		PasswordEncryptionKey = "$KEY"
		LogLevel = "warn"
	END
}
version() { cd "$S" && app/navidrome --version | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { binary; }
moved() { sed -i "s|^BaseUrl = .*|BaseUrl = \"$URL\"|" "$S/navidrome.toml"; }
