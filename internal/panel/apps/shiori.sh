serve() { SHIORI_DIR=$S/data up "app/shiori server --address 127.0.0.1 --port $SPORT"; }
pass_in() {
	post /api/v1/auth/login <<-END
		{"username": $(js "$1"), "password": $(js "$2"), "remember_me": false}
	END
	TOKEN=$(sed -n 's/.*"token":"\([^"]*\)".*/\1/p' "$T/answer")
	[ -n "$TOKEN" ]
}
ask() { # METHOD PATH, JSON from the input
	cat >"$T/post"
	curl -fsS --max-time 60 -o "$T/answer" -X "$1" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' --data-binary @"$T/post" "$HERE$2"
}
install() {
	binary
	serve
	# The account it brings along has a name and a password everybody knows: make our own, then take that one away.
	pass_in shiori gopher
	old=$(curl -fsS -H "Authorization: Bearer $TOKEN" "$HERE/api/v1/auth/me" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
	ask POST /api/v1/accounts <<-END
		{"username": $(js "$ADMIN"), "password": $(js "$PASS"), "owner": true}
	END
	pass_in "$ADMIN" "$PASS"
	ask DELETE "/api/v1/accounts/$old" </dev/null
	down
}
version() { cd "$S" && app/shiori version 2>/dev/null | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() { binary; }
moved() { :; }
