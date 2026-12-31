install() {
	program
	put "$AT"
	cd "$AT"
	rm -f install.php
	name=$(echo "$ADMIN" | tr A-Z a-z)
	{
		echo '<?php'
		echo "\$conf['title'] = $(phpq "$TITLE");"
		echo "\$conf['lang'] = '$LANGUAGE';"
		echo "\$conf['license'] = '';"
		echo "\$conf['useacl'] = 1;"
		echo "\$conf['superuser'] = '@admin';"
		echo "\$conf['disableactions'] = 'register';"
		echo "\$conf['userewrite'] = '1';"
	} >conf/local.php
	{
		echo '# users.auth.php'
		echo '# <?php exit()?>'
		echo "$name:$(crypt):$name:$EMAIL:admin,user"
	} >conf/users.auth.php
	{
		echo '# acl.auth.php'
		echo '# <?php exit()?>'
		echo '*               @ALL          1'
		echo '*               @user         8'
	} >conf/acl.auth.php
	chmod 640 conf/local.php conf/users.auth.php conf/acl.auth.php
	rules
}
rules() {
	cat >"$AT/.htaccess" <<END
RewriteEngine on
RewriteBase $SUB/
RewriteRule ^(data|conf|bin|inc|vendor)/ - [F,L]
RewriteRule ^_media/(.*) lib/exe/fetch.php?media=\$1 [QSA,L]
RewriteRule ^_detail/(.*) lib/exe/detail.php?media=\$1 [QSA,L]
RewriteRule ^_export/([^/]+)/(.*) doku.php?do=export_\$1&id=\$2 [QSA,L]
RewriteRule ^\$ doku.php [L]
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule (.*) doku.php?id=\$1 [QSA,L]
RewriteRule ^index.php\$ doku.php
END
}
version() { sed 's/ .*//' "$AT/VERSION"; }
update() {
	program
	rm -f "$NEW/install.php"
	mkdir -p "$T/keep"
	for d in plugins tpl; do
		for x in "$AT/lib/$d"/*; do
			[ -e "$NEW/lib/$d/$(basename "$x")" ] || cp -a "$x" "$NEW/lib/$d/"
		done
	done
	for x in "$NEW"/conf/*; do [ ! -f "$x" ] || cp -a "$x" "$T/keep/"; done
	renew "$AT" data conf .htaccess
	cp -a "$T/keep/." "$AT/conf/"
	cd "$AT" && php bin/indexer.php -q || true
}
password() {
	name=$(echo "$ADMIN" | tr A-Z a-z)
	H=$(crypt) N=$name F=$AT/conf/users.auth.php php -r '$f = getenv("F"); $done = 0; $t = preg_replace_callback("/^" . preg_quote(getenv("N"), "/") . ":[^:]*:/m", fn() => getenv("N") . ":" . getenv("H") . ":", file_get_contents($f), 1, $done); $done or exit(1); file_put_contents($f, $t);'
}
moved() { [ ! -f "$AT/.htaccess" ] || change "$AT/.htaccess" "s|^RewriteBase .*|RewriteBase $SUB/|"; rm -rf "$AT"/data/cache/?; }
