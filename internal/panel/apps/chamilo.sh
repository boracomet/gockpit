install() {
	program
	put "$AT"
	cd "$AT"
	web public/main/install/index.php "running=1&installType=new" <<-END || true
		step6=1
		installType=new
		dbHostForm=localhost
		dbPortForm=3306
		dbUsernameForm=$DBNAME
		dbPassForm=$DBPASS
		dbNameForm=$DBNAME
		loginForm=$ADMIN
		passForm=$PASS
		emailForm=$EMAIL
		adminFirstName=$ADMIN
		adminLastName=Admin
		adminPhoneForm=
		languageForm=en_US
		campusForm=$TITLE
		institutionForm=$TITLE
		institutionUrlForm=$URL
		urlForm=$URL/
		allowSelfReg=false
		allowSelfRegProf=0
		encryptPassForm=bcrypt
		session_lifetime=360000
	END
	grep -q "^APP_INSTALLED='*1" .env || { sed 's/<[^>]*>//g' "$T/page" | grep -v '^\s*$' | tail -n 30 >&2; exit 1; }
	rm -rf public/main/install
	chmod 640 .env
}
version() { sed -n "s/.*'new_version' => '\([^']*\)'.*/\1/p;s/.*new_version *= *'\([^']*\)'.*/\1/p" "$AT/version.php" "$AT/public/main/install/version.php" 2>/dev/null | head -n 1; }
password() {
	echo "UPDATE user SET password = $(quoted "$(crypt)"), salt = '' WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
