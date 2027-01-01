fb() { quiet app/filebrowser --database ./filebrowser.db "$@"; }
install() {
	binary
	mkdir -p files
	fb config init --root "$S/files" --branding.name "$TITLE"
	fb users add "$ADMIN" "$(dice)" --perm.admin
	password
	chmod 600 filebrowser.db
}
version() { cd "$S" && app/filebrowser version | sed -n 's/.*v\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { binary; }
password() {
	cd "$S"
	fb users export "$T/users.json"
	H=$(bcrypt) N=$ADMIN /usr/bin/python3 -I -c 'import json, os, sys
all = json.load(open(sys.argv[1]))
one = [u for u in all if u["username"] == os.environ["N"]]
if len(one) != 1: sys.exit("nobody is called " + os.environ["N"])
one[0]["password"] = os.environ["H"]
json.dump(one, open(sys.argv[1], "w"))' "$T/users.json"
	fb users import --overwrite "$T/users.json"
}
moved() { cd "$S" && fb config set --root "$S/files"; }
