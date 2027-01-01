install() {
	binary
	mkdir -p public hooks migrations
	[ -e public/index.html ] || echo '<!doctype html><meta charset="utf-8"><title>PocketBase</title><p>PocketBase runs. Put your page into the folder “public”. <a href="/_/">Sign in</a>' >public/index.html
	password
}
version() { cd "$S" && app/pocketbase --version | sed 's/[^0-9.]//g' | head -n 1; }
update() { binary; }
password() {
	cd "$S"
	quiet app/pocketbase superuser upsert "$EMAIL" "$(dice)" --dir ./data # ends the visits of whoever had the old one
	other data/data.db _superusers password email "$EMAIL"
}
moved() { :; }
