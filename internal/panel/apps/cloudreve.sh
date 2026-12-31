install() {
	binary
	private data/conf.ini <<-END
		[System]
		Mode = master
		Listen = 127.0.0.1:$SPORT
		SessionSecret = $KEY
		HashIDSalt = $(printf %s "$KEY$KEY" | tail -c 48)

		[Database]
		Type = sqlite
		DBFile = $S/data/cloudreve.db
	END
}
version() { sed -n 's/^version=//p' "$S/.version" 2>/dev/null; }
update() { binary; }
