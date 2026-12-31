# newest puts the program beside the public folder. The sandbox knows no folders that hand on their group.
newest() {
	program
	rm -rf "$AT/typo3_src"
	mkdir -p "$AT/public"
	mv "$NEW" "$AT/typo3_src"
	change "$AT/typo3_src/typo3/sysext/core/Configuration/DefaultConfiguration.php" "s/'folderCreateMask' => '2775'/'folderCreateMask' => '0755'/;s/'fileCreateMask' => '0664'/'fileCreateMask' => '0644'/"
}
install() {
	newest
	cd "$AT/public"
	ln -s ../typo3_src typo3_src
	ln -s typo3_src/index.php index.php
	ln -s typo3_src/typo3 typo3
	cd "$AT"
	driver=mysqli
	[ "$DBTYPE" = mariadb ] || driver=postgres
	cd public
	TYPO3_DB_DRIVER=$driver TYPO3_DB_USERNAME=$DBNAME TYPO3_DB_PASSWORD=$DBPASS TYPO3_DB_PORT=$([ $driver = mysqli ] && echo 3306 || echo 5432) TYPO3_DB_HOST=$([ $driver = mysqli ] && echo 127.0.0.1 || echo "$DBHOST") TYPO3_DB_DBNAME=$DBNAME \
		TYPO3_SETUP_ADMIN_EMAIL=$EMAIL TYPO3_SETUP_ADMIN_USERNAME=$ADMIN TYPO3_SETUP_ADMIN_PASSWORD="$PASS" TYPO3_PROJECT_NAME="$TITLE" TYPO3_SERVER_TYPE=other TYPO3_SETUP_CREATE_SITE="$URL/" \
		php typo3/sysext/core/bin/typo3 setup --no-interaction --force
}
version() { sed -n "s/.*VERSION = '\([0-9.]*\)'.*/\1/p" "$AT/typo3_src/typo3/sysext/core/Classes/Information/Typo3Version.php"; }
update() {
	newest
	cd "$AT/public"
	php typo3/sysext/core/bin/typo3 cache:flush
	php typo3/sysext/core/bin/typo3 upgrade:run --no-interaction || true
	php typo3/sysext/core/bin/typo3 extension:setup --no-interaction || true
}
