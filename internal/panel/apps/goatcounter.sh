DB=sqlite+./data/goatcounter.sqlite3
install() {
	binary
	quiet app/program db create site -createdb -db "$DB" -vhost "$HOST" -user.email "$EMAIL" -user.password "$PASS"
}
version() { cd "$S" && app/program version | sed -n 's/.*version=v\{0,1\}\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() {
	binary
	app/program db migrate all -db "$DB"
}
password() { cd "$S" && quiet app/program db update user -db "$DB" -find "$EMAIL" -password "$PASS"; }
moved() { cd "$S" && quiet app/program db update site -db "$DB" -find 1 -vhost "$HOST"; }
