install() {
	binary
	settings
	quiet app/program -config-file miniflux.conf -migrate
	ADMIN_USERNAME=$ADMIN ADMIN_PASSWORD=$PASS quiet app/program -config-file miniflux.conf -create-admin
}
settings() {
	cd "$S"
	private miniflux.conf <<-END
		DATABASE_URL=user=$DBNAME password='$DBPASS' dbname=$DBNAME host=127.0.0.1 sslmode=disable
		BASE_URL=$URL/
		LISTEN_ADDR=127.0.0.1:$SPORT
		HTTPS=1
	END
}
version() { cd "$S" && app/program -version | sed 's/[^0-9.]//g' | head -n 1; }
update() {
	binary
	app/program -config-file miniflux.conf -migrate
}
moved() { settings; }
