install() {
	program
	rm -rf "$NEW/setup"
	put "$AT"
	cd "$AT"
	mkdir -p tmp
	printf 'Require all denied\n' >tmp/.htaccess
	cat >config.inc.php <<END
<?php
\$cfg['blowfish_secret'] = '$(printf %s "$KEY" | cut -c1-32)';
\$cfg['Servers'][1] = ['auth_type' => 'cookie', 'host' => 'localhost', 'AllowNoPassword' => false, 'AllowRoot' => false];
\$cfg['TempDir'] = __DIR__ . '/tmp';
\$cfg['VersionCheck'] = false;
END
	chmod 640 config.inc.php
}
version() { sed -n "s/.*'\([0-9][0-9.]*\)' *\. *VERSION_SUFFIX.*/\1/p" "$AT/libraries/classes/Version.php" "$AT/src/Version.php" "$AT/app/Version.php" 2>/dev/null | head -n 1; }
update() {
	program
	rm -rf "$NEW/setup"
	renew "$AT" config.inc.php tmp .htaccess
	rm -rf "$AT"/tmp/twig
}
moved() { rm -rf "$AT"/tmp/twig; }
