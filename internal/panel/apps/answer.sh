install() {
	binary
	kind=sqlite3
	case $DBTYPE in mariadb) kind=mysql ;; postgresql) kind=postgres ;; esac
	# It opens a page for the setup on a port, sets itself up and ends after a second.
	INSTALL_PORT=$SPORT AUTO_INSTALL=true EXTERNAL_CONTENT_DISPLAY=always_display DB_TYPE=$kind DB_USERNAME=$DBNAME DB_PASSWORD=$DBPASS DB_HOST=127.0.0.1:$([ $kind = postgres ] && echo 5432 || echo 3306) DB_NAME=$DBNAME DB_FILE=$S/data/answer.db LANGUAGE=en-US SITE_NAME=$(printf %s "$TITLE" | LC_ALL=C.UTF-8 sed "s/^\(.\{30\}\).*/\1/") SITE_URL=$URL CONTACT_EMAIL=$EMAIL ADMIN_NAME=$(nick) ADMIN_PASSWORD=$PASS ADMIN_EMAIL=$EMAIL quiet app/answer init -C ./data
	[ -f data/conf/config.yaml ] || { cat "$T/said" >&2; exit 1; }
	address
}
address() { sed -i "/^ *http:/,/addr:/s|addr: .*|addr: 127.0.0.1:$SPORT|" data/conf/config.yaml; chmod 600 data/conf/config.yaml; }
version() { cd "$S" && app/answer --version | sed -n 's/.*version[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() {
	binary
	app/answer upgrade -C ./data
}
