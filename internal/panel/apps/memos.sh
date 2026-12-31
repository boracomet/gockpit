install() {
	binary
	up "app/memos --addr 127.0.0.1 --port $SPORT --data ./data"
	# The first account is the one in charge; afterwards nobody else may make one.
	at=/api
	post $at/users 2>"$T/why" <<-END || { at=/api/v1; post $at/users <"$T/post"; }
		{"username": $(js "$ADMIN"), "password": $(js "$PASS"), "role": "ADMIN", "state": "NORMAL"}
	END
	post $at/auth/signin <<-END
		{"passwordCredentials": {"username": $(js "$ADMIN"), "password": $(js "$PASS")}}
	END
	token=$(sed -n 's/.*"accessToken": *"\([^"]*\)".*/\1/p' "$T/answer")
	curl -fsS -o "$T/answer" -X PATCH -H "Authorization: Bearer $token" -H 'Content-Type: application/json' --data '{"name": "instance/settings/GENERAL", "generalSetting": {"disallowUserRegistration": true}}' "$HERE$at/instance/settings/GENERAL"
	down
}
version() { sed -n 's/^version=//p' "$S/.version"; }
update() { binary; }
moved() { :; }
