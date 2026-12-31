install() {
	binary
	mkdir -p public hooks migrations
	password
}
version() { cd "$S" && app/pocketbase --version | sed 's/[^0-9.]//g' | head -n 1; }
update() { binary; }
password() { cd "$S" && quiet app/pocketbase superuser upsert "$EMAIL" "$PASS" --dir ./data; }
moved() { :; }
