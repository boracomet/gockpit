fb() { quiet app/filebrowser --database ./filebrowser.db "$@"; }
install() {
	binary
	mkdir -p files
	fb config init --root "$S/files" --branding.name "$TITLE"
	fb users add "$ADMIN" "$PASS" --perm.admin
	chmod 600 filebrowser.db
}
version() { cd "$S" && app/filebrowser version | sed -n 's/.*v\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { binary; }
password() { cd "$S" && fb users update "$ADMIN" --password "$PASS"; }
moved() { cd "$S" && fb config set --root "$S/files"; }
