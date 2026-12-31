install() {
	binary
	mkdir -p data/work
	settings
	quiet app/semaphore migrate --config config.json
	quiet app/semaphore user add --admin --login "$ADMIN" --name "$ADMIN" --email "$EMAIL" --password "$PASS" --config config.json
}
settings() {
	key() { head -c 32 /dev/urandom | base64; }
	private config.json <<-END
		{
			"dialect": "sqlite",
			"sqlite": {"host": "$S/data/semaphore.db"},
			"interface": "127.0.0.1",
			"port": "$SPORT",
			"web_host": "$URL",
			"tmp_path": "$S/data/work",
			"cookie_hash": "$(key)",
			"cookie_encryption": "$(key)",
			"access_key_encryption": "$(key)"
		}
	END
}
version() { cd "$S" && app/semaphore version | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() {
	binary
	app/semaphore migrate --config config.json
}
password() { cd "$S" && quiet app/semaphore user change-by-login --login "$ADMIN" --password "$PASS" --config config.json; }
moved() { sed -i -e "s|\"web_host\": .*|\"web_host\": \"$URL\",|" -e "s|\"port\": .*|\"port\": \"$SPORT\",|" -e "s|{\"host\": .*|{\"host\": \"$S/data/semaphore.db\"},|" -e "s|\"tmp_path\": .*|\"tmp_path\": \"$S/data/work\",|" "$S/config.json"; }
