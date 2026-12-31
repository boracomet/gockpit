install() {
	program
	mkdir -p "$AT"
	cp -a "$NEW/Upload/." "$AT/"
	cd "$AT"
	mv inc/config.default.php inc/config.php
	: >inc/settings.php
	step create_tables dbengine=mysqli "config[mysqli][dbhost]=localhost" "config[mysqli][dbuser]=$DBNAME" "config[mysqli][dbpass]=$DBPASS" "config[mysqli][dbname]=$DBNAME" "config[mysqli][tableprefix]=mybb_" "config[mysqli][encoding]=utf8mb4"
	step populate_tables
	step templates
	step configuration
	step adminuser "bbname=$TITLE" "bburl=$URL" "websitename=$TITLE" "websiteurl=$URL" "cookiedomain=" "cookiepath=$SUB/" "contactemail=$EMAIL" "pin="
	step final "adminuser=$ADMIN" "adminpass=$PASS" "adminpass2=$PASS" "adminemail=$EMAIL"
	[ -f install/lock ] || { sed 's/<[^>]*>//g' "$T/page" | grep -v '^\s*$' | tail -n 40 >&2; exit 1; }
	rm -rf install
	chmod 640 inc/config.php
}
step() {
	a=$1
	shift
	{
		echo "action=$a"
		for l; do echo "$l"; done
	} | web install/index.php
}
version() { sed -n 's/.*public \$version = "\([^"]*\)".*/\1/p' "$AT/inc/class_core.php" | tr -d .; }
password() {
	P=$PASS php -r '$s = substr(bin2hex(random_bytes(8)), 0, 8); echo $s, " ", md5(md5($s) . md5(getenv("P")));' >"$T/h"
	read -r salt hash <"$T/h" || true
	echo "UPDATE mybb_users SET salt = '$salt', password = '$hash', loginkey = '$(head -c 25 /dev/urandom | od -An -tx1 | tr -d ' \n')' WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
