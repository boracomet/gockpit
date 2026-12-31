install() {
	binary
	mv app/gotify-linux-* app/gotify
	settings "$ADMIN" "$PASS"
	up "app/gotify"
	down
	settings admin "$KEY"
}
# The first user is made at the first start; afterwards nobody needs to find the password in the file.
settings() {
	private config.yml <<-END
		server:
		  listenaddr: "127.0.0.1"
		  port: $SPORT
		  trustedproxies: ["127.0.0.1"]
		database:
		  dialect: sqlite3
		  connection: data/gotify.db
		defaultuser:
		  name: $(js "$1")
		  pass: $(js "$2")
		passstrength: 10
		uploadedimagesdir: data/images
		pluginsdir: data/plugins
		registration: false
	END
}
version() { sed -n 's/^version=//p' "$S/.version" 2>/dev/null; }
update() {
	binary
	mv app/gotify-linux-* app/gotify
}
moved() { sed -i "s|^  port: .*|  port: $SPORT|" "$S/config.yml"; }
