#!/bin/bash
# visitors.sh [WEB SERVER…]: redirects, folder passwords, borrowed pictures, error pages and PHP settings behind each web server.
# It makes the sites it needs when check.sh did not, and leaves nginx in front.
. "$(dirname "$0")/lib.sh"; H=/home/ali/sites; L=/tmp/visitors.log
at() { local h=$1 p=$2; shift 2; curl -sk --path-as-is -m 25 -D- -o /dev/null --resolve "$h:443:127.0.0.1" "$@" "https://$h$p" | tr -d '\r'; }
goes() { at "$@" | sed -n '1s/.* \([0-9][0-9][0-9]\).*/\1/p; s/^[Ll]ocation: //p' | tr '\n' ' '; }
# shut HOST PATH: nobody gets in without the password, also when the server first adds the slash
shut() { case "$(goes "$@")" in "401 "*|"301 https://$1/admin/ "*) echo shut;; *) goes "$@";; esac; }
see() { curl -sk -m 25 --resolve "$1:443:127.0.0.1" "https://$1$2"; }
[ $# = 0 ] && set -- nginx
ready
if ! g sites | grep -q node.lab.test; then
	g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null
	for s in "php.lab.test --php 8.3" "st.lab.test --static" "node.lab.test --node 24"; do g sites | grep -q "^${s%% *} " || g sites add $s --user ali@lab.test >$L 2>&1 || no "$s: $(tail -c 300 $L)"; done
	for w in "$@"; do [ $w = nginx ] || g software install $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"; done
fi
S=$H/st.lab.test/public; P=$H/php.lab.test/public
mkdir -p $S/admin $S/administrator $P/admin; echo gizli > $S/admin/index.html; echo acik > $S/administrator/index.html; echo '<?php echo "gizli-php";' > $P/admin/x.php; echo '<h1>kayip sayfa</h1>' > $S/404.html
printf 'GIF89a' > $S/a.gif; echo '<?php echo "life=", ini_get("session.gc_maxlifetime"), " gd=", extension_loaded("gd") ? "on" : "off", " curl=", extension_loaded("curl") ? "on" : "off";' > $P/ini.php
mkdir -p $P/zu/tief; for f in zu zu/tief; do echo '<?php echo "drinnen";' > $P/$f/index.php; done
id -u fremd >/dev/null 2>&1 || useradd -r fremd; mkdir -p /srv/fremd; echo fremd > /srv/fremd/index.html; echo '<?php echo "fremd";' > /srv/fremd/index.php; chown -R fremd:www-data /srv/fremd; chmod 750 /srv/fremd; chmod 640 /srv/fremd/*
ln -sfn /srv/fremd $P/weg; ln -sfn /srv/fremd/index.php $P/zu/fort.php
chown -Rh ali: $S $P; chmod 600 $P/zu/index.php $P/zu/tief/index.php
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
for s in st node; do
	one "$s alias" g sites set $s.lab.test --alias www.$s.lab.test,old-$s.lab.test
	one "$s redirect" g sites redirect $s.lab.test /eski /yeni; one "$s below" g sites redirect $s.lab.test '/blog/*' '/yazi/*'; one "$s one" g sites redirect $s.lab.test '/hepsi/*' /tek --temporary
	one "$s whole" g sites redirect $s.lab.test '/*' 'https://yeni.example/*' --name old-$s.lab.test; one "$s asks" g sites redirect $s.lab.test '/i.php?id=5' /bes
	one "$s main" g sites set $s.lab.test --main bare --robots off --hotlink on --friends '*.dost.example'
	one "$s folder" g sites folder $s.lab.test /admin nil --password Klasor-Parola-2026
done
one page g sites set st.lab.test --page 404=/404.html; one php-folder g sites folder php.lab.test /admin nil --password Klasor-Parola-2026
one ini g sites set php.lab.test --ini session.gc_maxlifetime=7200 --without gd
bad ini-extension g sites set php.lab.test --ini extension=/home/ali/x.so
for w in "$@"; do
	g web $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"
	late "$w ready" 200 code st.lab.test /administrator/
	for s in st node; do
		n="$w $s"
		ok "$n exact" "301 https://$s.lab.test/yeni" goes $s.lab.test /eski; ok "$n exact with question" "yeni?a=b" goes $s.lab.test '/eski?a=b'
		ok "$n below" "301 https://$s.lab.test/yazi/2026/x?p=1" goes $s.lab.test '/blog/2026/x?p=1'; ok "$n one page" "302 https://$s.lab.test/tek " goes $s.lab.test '/hepsi/a/b?c=d'
		ok "$n whole name" "301 https://yeni.example/a%20b?c=d" goes old-$s.lab.test '/a%20b?c=d'; ok "$n asks" "301 https://$s.lab.test/bes " goes $s.lab.test '/i.php?id=5'
		ok "$n main" "301 https://$s.lab.test/x?y=z" goes www.$s.lab.test '/x?y=z'
		at $s.lab.test '/blog/x%0d%0aSet-Cookie:%20kotu=1' | grep -qi '^set-cookie: kotu' && no "$n: a header from outside" || echo "ok   $n no header from outside"
		ok "$n certificates stay" "404" code old-$s.lab.test /.well-known/acme-challenge/yok
		ok "$n robots" noindex at $s.lab.test /administrator/
		ok "$n folder" 401 code $s.lab.test /admin/; ok "$n folder without slash" shut shut $s.lab.test /admin; ok "$n folder, other writing" 401 code $s.lab.test /%61dmin/; ok "$n folder, two slashes" 401 code $s.lab.test //admin/
		ok "$n folder opens" 200 goes $s.lab.test /admin/ -u nil:Klasor-Parola-2026; ok "$n next folder is open" 200 code $s.lab.test /administrator/
	done
	ok "$w borrowed picture" 403 goes st.lab.test /a.gif -e https://kotu.example/; ok "$w own picture" 200 goes st.lab.test /a.gif -e https://st.lab.test/x; ok "$w friend" 200 goes st.lab.test /a.gif -e https://www.dost.example/; ok "$w direct" 200 goes st.lab.test /a.gif
	ok "$w own 404" "kayip sayfa" see st.lab.test /yok-boyle-sayfa; ok "$w still 404" 404 code st.lab.test /yok-boyle-sayfa
	ok "$w php folder" 401 code php.lab.test /admin/x.php; ok "$w php folder opens" 200 goes php.lab.test /admin/x.php -u nil:Klasor-Parola-2026
	ok "$w php folder itself" 401 code php.lab.test /admin/
	# Programs only their owner can read are run all the same, and a link leads nobody into the files of others.
	ok "$w closed program" drinnen see php.lab.test /zu/index.php; ok "$w start page of a folder" drinnen see php.lab.test /zu/; ok "$w closed start page" drinnen see php.lab.test /zu/tief/?a=b
	for p in /weg/ /weg/index.html /weg/index.php /zu/fort.php; do see php.lab.test $p | grep -q fremd && no "$w: $p leads to somebody else" || echo "ok   $w $p leads to nobody else"; done
	late "$w php settings" "life=7200 gd=off curl=on" see php.lab.test /ini.php
done
one back g web nginx; one with-gd g sites set php.lab.test --without ""; late "gd is back" "gd=on" see php.lab.test /ini.php
one free g sites folder st.lab.test /admin nil --remove; late "folder is open again" 200 code st.lab.test /admin/
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
