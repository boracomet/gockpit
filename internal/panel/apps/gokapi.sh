# The name of the program in the archive changes now and then.
fetch() { binary; [ -e app/gokapi ] || mv app/gokapi* app/gokapi; }
gokapi() { env GOKAPI_CONFIG_DIR=./config GOKAPI_DATA_DIR=./data "$@"; }
install() {
	fetch
	export GOKAPI_CONFIG_DIR=./config GOKAPI_DATA_DIR=./data GOKAPI_PORT=$SPORT
	mkdir -p config
	# Its first steps are a page of questions that anybody could answer: answer them before the site shows it.
	up "app/gokapi"
	post /setup/setupResult <<-END
		[{"name": "dbtype_sel", "value": "0"}, {"name": "sqlite_location", "value": "./data/gokapi.sqlite"}, {"name": "redis_location", "value": ""}, {"name": "redis_prefix", "value": ""}, {"name": "redis_user", "value": ""}, {"name": "redis_password", "value": ""}, {"name": "redis_ssl_sel", "value": "0"},
		{"name": "auth_username", "value": $(js "$ADMIN")}, {"name": "auth_pw", "value": $(js "$PASS")}, {"name": "authentication_sel", "value": "0"},
		{"name": "oauth_provider", "value": ""}, {"name": "oauth_id", "value": ""}, {"name": "oauth_secret", "value": ""}, {"name": "oauth_admin_user", "value": ""}, {"name": "auth_header_admin", "value": ""}, {"name": "auth_headerkey", "value": ""}, {"name": "oauth_recheck_interval", "value": "12"}, {"name": "oauth_only_registered_users", "value": "0"}, {"name": "oauth_only_verified_users", "value": "0"}, {"name": "oauth_restrict_groups", "value": "0"}, {"name": "oauth_allowed_groups", "value": ""}, {"name": "oauth_scope_groups", "value": ""}, {"name": "auth_header_only_registered_users", "value": "0"}, {"name": "storage_sel_proxy", "value": "false"},
		{"name": "port", "value": "$SPORT"}, {"name": "localhost_sel", "value": "1"}, {"name": "public_name", "value": $(js "$TITLE")}, {"name": "url", "value": "$URL/"}, {"name": "url_redirection", "value": "$URL/"}, {"name": "ssl_sel", "value": "0"}, {"name": "logip_sel", "value": "0"}, {"name": "showfilename_sel", "value": "0"}, {"name": "storage_sel_image", "value": "local"}, {"name": "storage_sel", "value": "local"},
		{"name": "encrypt_sel", "value": "0"}, {"name": "enc_pw", "value": ""}]
	END
	sleep 2
	down
	[ -s config/config.json ] || { cat "$T/answer" "$T/ran" >&2; exit 1; }
}
version() { cd "$S" && gokapi app/gokapi --version | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { fetch; }
