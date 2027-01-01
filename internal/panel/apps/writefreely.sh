install() {
	binary
	settings
	quiet app/writefreely -c config.ini keys generate
	quiet app/writefreely -c config.ini db init
	quiet app/writefreely -c config.ini user create --admin "$ADMIN:$(dice)"
	password
}
settings() {
	private config.ini <<-END
		[server]
		hidden_host =
		port = $SPORT
		bind = 127.0.0.1
		autocert = false
		templates_parent_dir = $S/app
		static_parent_dir = $S/app
		pages_parent_dir = $S/app
		keys_parent_dir = $S

		[database]
		type = sqlite3
		filename = $S/data/writefreely.db

		[app]
		site_name = $TITLE
		site_description =
		host = $URL
		theme = write
		disable_js = false
		webfonts = true
		single_user = false
		open_registration = false
		min_username_len = 3
		max_blogs = 5
		federation = true
		public_stats = false
		private = false
		local_timeline = true
		user_invites = admin
	END
}
version() { cd "$S" && app/writefreely --version | sed 's/[^0-9.]*\([0-9][0-9.]*\).*/\1/' | head -n 1; }
update() {
	binary
	app/writefreely -c config.ini db migrate
}
password() { cd "$S" && printf '%s\n%s\n' "$PASS" "$PASS" | quiet app/writefreely -c config.ini user reset-pass "$ADMIN"; }
