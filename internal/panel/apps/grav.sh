install() {
	program
	put "$AT"
	cd "$AT"
	php bin/plugin login newuser --user="$ADMIN" --password="$PASS" --email="$EMAIL" --permissions=b --fullname="$ADMIN" --title=Administrator -n >/dev/null
	mkdir -p user/config
	TITLE=$TITLE php -r '$t = file_get_contents("user/config/site.yaml"); $t = preg_replace("/^title: .*/m", "title: " . json_encode(getenv("TITLE"), JSON_UNESCAPED_UNICODE), $t); file_put_contents("user/config/site.yaml", $t);'
}
version() { sed -n "s/.*GRAV_VERSION', *'\([^']*\)'.*/\1/p" "$AT/system/defines.php"; }
update() {
	program
	rm -rf "$NEW/user" "$NEW/.htaccess" "$NEW/robots.txt"
	put "$AT"
	cd "$AT"
	php bin/grav clear -n
	php bin/gpm update -y -n || true
}
password() { cd "$AT" && php bin/plugin login change-password --user="$ADMIN" --password="$PASS" -n >/dev/null; }
moved() { cd "$AT" && php bin/grav clear -n >/dev/null; }
