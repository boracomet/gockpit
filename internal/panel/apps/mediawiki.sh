KEYS=https://www.mediawiki.org/keys/keys.txt
install() {
	program "$KEYS"
	put "$AT"
	cd "$AT"
	printf %s "$PASS" >"$T/pass"
	printf %s "$DBPASS" >"$T/dbpass"
	quiet php maintenance/run.php install --server "https://$HOST" --scriptpath "$SUB" --dbtype mysql --dbserver localhost --dbname "$DBNAME" --dbuser "$DBNAME" --dbpassfile "$T/dbpass" --installdbuser "$DBNAME" --installdbpass "$DBPASS" --lang "$LANGUAGE" --passfile "$T/pass" --with-extensions "$TITLE" "$ADMIN"
	# These run other programs, which a site may not do.
	change LocalSettings.php -E "/^wfLoadExtension\( '(SyntaxHighlight_GeSHi|Scribunto|PdfHandler)' \);/d"
	{
		echo "\$wgEmergencyContact = $(phpq "$EMAIL");"
		echo "\$wgPasswordSender = $(phpq "$EMAIL");"
		echo '$wgEnableUploads = true;'
	} >>LocalSettings.php
	chmod 640 LocalSettings.php
}
version() { sed -n "s/.*define( 'MW_VERSION', '\([^']*\)' ).*/\1/p" "$AT/includes/Defines.php"; }
update() {
	program "$KEYS"
	for d in extensions skins; do
		for x in "$AT/$d"/*; do [ -e "$NEW/$d/$(basename "$x")" ] || cp -a "$x" "$NEW/$d/"; done
	done
	renew "$AT" LocalSettings.php images .htaccess
	cd "$AT"
	php maintenance/run.php update --quick
}
password() { cd "$AT" && quiet php maintenance/run.php changePassword --user="$ADMIN" --password="$PASS"; }
moved() {
	cd "$AT"
	for kv in "wgServer=https://$HOST" "wgScriptPath=$SUB" "wgDBname=$DBNAME" "wgDBuser=$DBNAME" "wgDBpassword=$DBPASS"; do
		KV=$kv php -r '[$k, $v] = explode("=", getenv("KV"), 2); $f = "LocalSettings.php"; file_put_contents($f, preg_replace_callback("/^\\\$$k\s*=.*;/m", fn() => "\$$k = " . var_export($v, true) . ";", file_get_contents($f)));'
	done
	quiet php maintenance/run.php rebuildLocalisationCache --force || true
}
