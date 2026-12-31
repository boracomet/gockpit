install() {
	binary
	rm -f app/*.sha256
	mv app/vikunja-* app/vikunja
	settings
	quiet app/vikunja migrate
	quiet app/vikunja user create -u "$ADMIN" -e "$EMAIL" -p "$PASS"
}
settings() {
	cd "$S"
	private config.yml <<-END
		service:
		  interface: "127.0.0.1:$SPORT"
		  publicurl: "$URL/"
		  secret: "$KEY"
		  enableregistration: false
		  timezone: UTC
		  rootpath: "$S"
		database:
		  type: sqlite
		  path: "$S/data/vikunja.db"
		files:
		  basepath: "$S/data/files"
		log:
		  level: WARNING
		  path: "$S/data/logs"
	END
	mkdir -p data/files data/logs
}
version() { cd "$S" && app/vikunja version 2>/dev/null | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() {
	binary
	rm -f app/*.sha256
	mv app/vikunja-* app/vikunja
	app/vikunja migrate
}
password() { cd "$S" && id=$(app/vikunja user list 2>/dev/null | grep -F " $ADMIN " | sed 's/[^0-9]*\([0-9]*\).*/\1/' | head -n 1) && quiet app/vikunja user reset-password "${id:-1}" --direct --password "$PASS"; }
moved() { settings; }
