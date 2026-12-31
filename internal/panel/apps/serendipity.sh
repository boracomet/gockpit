install() {
	program
	put "$AT"
	cd "$AT"
	web serendipity_admin.php "serendipity[step]=3" <<-END
		serendipity[step]=2a
		serendipity[getstep]=3
		dbType=mysqli
		dbHost=localhost
		dbUser=$DBNAME
		dbPass=$DBPASS
		dbName=$DBNAME
		dbPrefix=s9y_
		dbNames=true
		serendipityPath=$AT/
		serendipityHTTPPath=$SUB/
		uploadPath=uploads/
		templatePath=templates/
		uploadHTTPPath=uploads/
		defaultBaseURL=$URL/
		indexFile=index.php
		user=$ADMIN
		pass=$PASS
		pass2=$PASS
		realname=$ADMIN
		email=$EMAIL
		blogTitle=$TITLE
		blogDescription=
		want_mail=false
		magick=false
		rewrite=rewrite
	END
	[ -f serendipity_config_local.inc.php ] || { sed 's/<[^>]*>//g' "$T/page" | grep -v '^\s*$' | tail -n 40 >&2; exit 1; }
	chmod 640 serendipity_config_local.inc.php
}
version() { sed -n "s/^\$serendipity\['version'\] *= *'\([^']*\)'.*/\1/p" "$AT/serendipity_config.inc.php"; }
password() {
	echo "UPDATE s9y_authors SET password = $(quoted "$(crypt)"), hashtype = 2 WHERE username = $(quoted "$ADMIN");" >"$T/q"
	sql "$T/q"
}
