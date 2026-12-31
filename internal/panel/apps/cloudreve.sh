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
	up "app/cloudreve server -c data/conf.ini"
	# The first account is the one in charge.
	post /api/v4/user <<-END
		{"email": $(js "$EMAIL"), "password": $(js "$PASS"), "language": "en-US"}
	END
	grep -q '"code":0' "$T/answer" || { cat "$T/answer" >&2; exit 1; }
	down
	echo "UPDATE settings SET value = '0' WHERE name = 'register_enabled'; UPDATE settings SET value = '$URL' WHERE name = 'siteURL';" | sqlite data/cloudreve.db
}
version() { sed -n 's/^version=//p' "$S/.version" 2>/dev/null; }
update() { binary; }
