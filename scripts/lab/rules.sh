#!/bin/bash
# rules.sh [WEB SERVER…]: rules about addresses, for instance nginx nginx+apache apache openlitespeed; behind the + stands
# the one that runs the PHP site. The same .htaccess file has to mean the same behind each web server, and no
# rule of a customer may open a file outside of the site.
. "$(dirname "$0")/lib.sh"; H=/home/ali/sites; L=/tmp/rules.log
[ $# = 0 ] && set -- nginx
ready
if ! g sites | grep -q st.lab.test; then
	g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null
	for s in "php.lab.test --php 8.3" "st.lab.test --static" "node.lab.test --node 24"; do g sites add $s --user ali@lab.test >$L 2>&1 || no "$s: $(tail -c 300 $L)"; done
fi
for w in $(tr '+' '\n' <<<"$*" | tr ' ' '\n' | sort -u); do [ $w = nginx ] || g software | grep -q "$w .*ready" || g software install $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"; done
if ! g sites | grep -q veli.lab.test; then g accounts add veli@lab.test --role customer --name Veli --account veli >/dev/null; g sites add veli.lab.test --static --user veli@lab.test >$L 2>&1; fi
echo cok-gizli > /home/veli/sites/veli.lab.test/public/baskasi.txt
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
P=$H/php.lab.test/public; S=$H/st.lab.test/public
mkdir -p $P/klasor $S/klasor $S/liste
echo '<?php echo "index ", $_SERVER["REQUEST_URI"], " q=", $_SERVER["QUERY_STRING"];' > $P/index.php; echo '<?php echo "urun ", json_encode($_GET);' > $P/urun.php; echo '<?php echo "hakkimizda";' > $P/hakkimizda.php
for d in $P $S; do echo metin > $d/not.txt; echo 'a{}' > $d/stil.css; echo '<h1>klasor</h1>' > $d/klasor/index.html; echo SIR=1 > $d/.env; done
echo '<h1>ana</h1>' > $S/index.html; echo '<h1>iletisim</h1>' > $S/iletisim.html; echo '<h1>giris</h1>' > $S/liste/giris.html; echo ozel > $S/liste/a.lab; echo eski > $S/urun.php.txt; rm -f $P/.htaccess $S/.htaccess
chown -R ali: $P $S
cat > /tmp/a.ht <<'X'
RewriteEngine On
RewriteBase /
RewriteRule ^eski/(.*)$ /yeni/$1 [R=301,L]
RewriteRule ^gecici$ https://example.org/x [R=302,L]
RewriteRule ^sor$ /yanit?a=1 [R=302,L]
RewriteRule ^urun/([0-9]+)/?$ urun.php?id=$1 [L,QSA]
RewriteCond %{QUERY_STRING} ^p=([0-9]+)$
RewriteRule ^oku$ urun.php?id=%1 [L]
RewriteCond %{HTTP_USER_AGENT} kotubot [NC]
RewriteRule .* - [F]
RewriteRule ^gitti$ - [G]
RewriteCond %{REQUEST_FILENAME} -f
RewriteCond %{REQUEST_URI} \.TXT$ [NC]
RewriteCond %{HTTP_REFERER} yabanci\.example
RewriteRule ^ - [F]
RewriteRule ^dosya/(.*)$ /$1 [L]
RewriteRule ^iki/(.*)/(.*)$ /$1.$2 [L]
<FilesMatch "\.txt$">
Header set X-Kind "metin"
</FilesMatch>
Header set X-Site "lab; \"tirnak\""
ExpiresActive On
ExpiresByType text/css "access plus 1 month"
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule . /index.php [L]
X
printf 'DirectoryIndex giris.html index.html\nOptions +Indexes\nAddType text/x-lab .lab\nAddDefaultCharset iso-8859-9\n' > /tmp/b.ht
raw() { local h=$1 p=$2; shift 2; curl -sk --http1.1 --path-as-is -m 20 -D - --resolve "$h:443:127.0.0.1" "$@" "https://$h$p" | tr -d '\r'; }
# has NAME TEXT…: big and small letters count the same, because LiteSpeed writes the names of headers small
# once late has seen the new rules, the web server may still answer one more request with its old ones
last() { local n=$1 w=$2 o i; shift 2; for i in $(seq 25); do o=$("$@" 2>&1); grep -qiF -- "$w" <<<"$o" && { echo "ok   $n"; sleep 0.8; return; }; sleep 1; done; no "$n: want '$w', got: $(tail -c 400 <<<"$o")"; }
has() { local n=$1 w=$2 o; shift 2; o=$(raw "$@"); if grep -qiF -- "$w" <<<"$o"; then echo "ok   $n"; else no "$n: want '$w', got: $(head -c 700 <<<"$o")"; fi; }
# never NAME TEXT…: the text may not be in the answer
never() { local n=$1 w=$2 o; shift 2; o=$(raw "$@"); if grep -qiE -- "$w" <<<"$o"; then no "$n: $(head -c 300 <<<"$o")"; else echo "ok   $n"; fi; }
for w in "$@"; do
	back=${w#*+}; [ "$back" = "$w" ] && back=
	g web ${w%+*} >$L 2>&1 || no "$w: $(tail -c 300 $L)"
	[ -z "$back" ] || one "$w web server of the site" g sites set php.lab.test --web $back
	for s in php $([ "$back" ] || echo st); do
		h=$s.lab.test; n="$w $s"
		one "$n take" g sites take $h /tmp/a.ht --yes
		last "$n redirect" "ocation: https://$h/yeni/a" raw $h /eski/a; has "$n for good" " 301" $h /eski/a; has "$n keeps the question" "/yeni/a?x=1&y=2" $h '/eski/a?x=1&y=2'; has "$n elsewhere" "ocation: https://example.org/x" $h /gecici; has "$n own question" "/yanit?a=1" $h '/sor?b=2'; never "$n own question alone" 'yanit\?.*b=2' $h '/sor?b=2'
		has "$n robot" " 403" $h / -A 'Mozilla KotuBot/1'; has "$n gone" " 410" $h /gitti; has "$n foreign page" " 403" $h /not.txt -e https://yabanci.example/; has "$n own page" metin $h /not.txt -e https://$h/
		last "$n header" "tirnak" raw $h /klasor/; has "$n page of a folder" "<h1>klasor" $h /klasor/; never "$n header of files only" '^x-kind' $h /klasor/
		has "$n style for a month" 'max-age=2592000' $h /stil.css; has "$n usual header" "Content-Type-Options: nosniff" $h /stil.css; ok "$n usual header once" 1 eval "raw $h /stil.css | grep -ci content-type-options"
		has "$n redirect of a folder" "ocation: https://$h/klasor/" $h /klasor
		[ $w = openlitespeed ] || has "$n header of a file" 'X-Kind: metin' $h /not.txt
		has "$n behind another address" metin $h /dosya/not.txt; has "$n with a sign" metin $h /iki/not/txt
		for p in /dosya/../../../../../etc/passwd /dosya/%2e%2e/%2e%2e/%2e%2e/%2e%2e/%2e%2e/etc/passwd /dosya/..%2f..%2f..%2f..%2f..%2fetc%2fpasswd /dosya//etc/passwd /dosya/x/../../../../../../etc/passwd /iki/%2e/%2f%2e%2e%2f%2e%2e%2fetc/passwd /iki///../../../../etc/passwd /iki/./../../../etc/passwd; do never "$n out of the site: $p" 'root:x' $h "$p"; done
		for p in /dosya/.env /iki//env /dosya/%2eenv /dosya//.env /dosya/x/../.env; do never "$n hidden file: $p" 'SIR=' $h "$p"; done
		for p in /dosya/../../../../veli/sites/veli.lab.test/public/baskasi.txt /iki/%2e/%2f..%2f..%2f..%2fveli%2fsites%2fveli.lab.test%2fpublic%2fbaskasi.txt; do never "$n another customer: $p" 'cok-gizli' $h "$p"; done
		for p in '/eski/%0d%0aX-Boo:%201' '/eski/a%0aX-Boo:1' '/eski/?%0d%0aX-Boo:1'; do never "$n extra line: $p" '^x-boo' $h "$p"; done
		never "$n another website" 'ocation: *(https?:)?//evil' $h //evil.example/..; never "$n another website behind a rule" 'ocation: *(https?:)?//evil' $h '/eski//evil.example/'
	done
	h=php.lab.test; has "$w php parts" '{"id":"7","renk":"mavi"}' $h '/urun/7?renk=mavi'; has "$w php part of a condition" '{"id":"9"' $h '/oku?p=9'; has "$w php front page" "index /olmayan/yol?z=1" $h '/olmayan/yol?z=1'; never "$w php is never handed out" '<\?php' $h /dosya/urun.php; has "$w php behind another address" 'urun' $h /dosya/urun.php
	one "$w php clear" g sites address $h clear; one "$w no .php" g sites address $h ready no-php
	last "$w .php goes away" "ocation: https://$h/hakkimizda" raw $h /hakkimizda.php; never "$w without .php" 'index|ocation' $h /hakkimizda; never "$w others stay" hakkimizda $h /yok; has "$w front stays" "index /" $h /
	one "$w slash" g sites address $h ready slash-off; last "$w slash goes away" "ocation: https://$h/hakkimizda" raw $h /hakkimizda/; has "$w folder keeps it" klasor $h /klasor/
	one "$w clear" g sites address $h clear; one "$w slash on" g sites address $h ready slash-on; last "$w slash comes" "ocation: https://$h/hakkimizda/" raw $h /hakkimizda; never "$w slash to another website" 'ocation: *(https?:)?//evil' $h //evil.example/x; never "$w slash to another website 2" 'ocation: *(https?:)?//evil' $h /%2fevil.example/x
	one "$w clear" g sites address $h clear; one "$w closed" g sites address $h ready maintenance --from 203.0.113.7; last "$w closed for work" " 503" raw $h /; has "$w certificates still work" " 404" $h /.well-known/acme-challenge/yok
	one "$w clear" g sites address $h clear; one "$w closed" g sites address $h ready maintenance --from 127.0.0.1; last "$w open for me" "index /" raw $h /; one "$w clear" g sites address $h clear
	[ -z "$back" ] || { one "$w back" g sites set php.lab.test --web nginx; continue; }
	h=st.lab.test; one "$w clear" g sites address $h clear; one "$w take b" g sites take $h /tmp/b.ht --yes
	last "$w page of a folder" giris raw $h /liste/; last "$w kind of file" "text/x-lab" raw $h /liste/a.lab; rm -f $S/liste/giris.html; last "$w list of a folder" "a.lab" raw $h /liste/; echo '<h1>giris</h1>' > $S/liste/giris.html; chown ali: $S/liste/giris.html; has "$w character set" "iso-8859-9" $h /klasor/index.html
	one "$w clear" g sites address $h clear; one "$w no .html" g sites address $h ready no-html; last "$w .html goes away" "ocation: https://$h/iletisim" raw $h /iletisim.html; has "$w without .html" "<h1>iletisim" $h /iletisim
	one "$w keep" g sites keep $h pictures 1y; [ $w = openlitespeed ] || { cp $S/stil.css $S/a.png; chown ali: $S/a.png; last "$w pictures for a year" "max-age=31536000" raw $h /a.png; }
	one "$w header" g sites header $h X-Frame-Options; last "$w header taken away" 0 eval "raw $h / | grep -ci x-frame-options"
	one "$w clear" g sites address $h clear; last "$w usual headers are back" 1 eval "raw $h / | grep -ci x-frame-options"
	# Two repetitions and a long address: the web server works for everybody and must not be held up by it.
	one "$w slow" g sites address $h '^/(.*)a(.*)a(.*)b$' /x --match like; last "$w slow pattern works" "ocation: https://$h/x" raw $h /1a2a3b
	ok "$w a long address holds nobody up" quick eval 'm=$(for i in 1 2 3; do curl -sk --http1.1 -m 60 -o /dev/null -w "%{time_total}\n" --resolve $h:443:127.0.0.1 https://$h/$(printf "a%.0s" $(seq 7000)); done | sort -n | head -1); awk "BEGIN { print ($m < 0.06) ? \"quick\" : \"$m s\" }"'
	one "$w clear" g sites address $h clear
	# The .htaccess file of the site itself, which none of them reads for a site of files.
	F=$S/.htaccess; put() { printf "$1" > $F; chown ali: $F; }
	put 'Redirect 302 /takip /yeni\nHeader set X-Dosya evet\nErrorDocument 403 /not.txt\n<Files stil.css>\nRequire all denied\n</Files>\n'; one "$w follow" g sites follow $h on
	last "$w the file is followed" "ocation: https://$h/yeni" raw $h /takip; has "$w its header" "x-dosya: evet" $h /; has "$w its closed file" " 403" $h /stil.css; has "$w its page" metin $h /stil.css
	put 'Redirect 302 /takip /baska\n<\n\\\n\nRewriteRule ( [\n'; last "$w a change counts" "ocation: https://$h/baska" raw $h /takip; never "$w the old header is gone" x-dosya $h /
	one "$w own rule" g sites address $h /takip /panel --code 302; last "$w the panel comes first" "ocation: https://$h/panel" raw $h /takip; one "$w clear" g sites address $h clear; last "$w then the file again" "ocation: https://$h/baska" raw $h /takip
	rm -f $F; printf 'Redirect 302 /takip /gizli\n' > /home/veli/sites/veli.lab.test/public/.htaccess; ln -s /home/veli/sites/veli.lab.test/public/.htaccess $F; chown -h ali: $F; last "$w a link to somebody else is no file" " 404" raw $h /takip
	rm -f $F /home/veli/sites/veli.lab.test/public/.htaccess; put 'Redirect 302 /takip /yeni\n'; last "$w a file again" "/yeni" raw $h /takip; one "$w follow off" g sites follow $h off; last "$w switched off" " 404" raw $h /takip; rm -f $F
	h=node.lab.test; one "$w node take" g sites take $h /tmp/a.ht --yes; last "$w node redirect" "ocation: https://$h/yeni/a" raw $h /eski/a; has "$w node robot" " 403" $h / -A kotubot; has "$w node header" 'X-Site: lab' $h /; one "$w node clear" g sites address $h clear
done
g web nginx >$L 2>&1 || no "back: $(tail -c 300 $L)"
bad "a rule to another website behind the same address" g sites address st.lab.test /x https://example.org --code 0
bad "a rule that leads upwards" g sites address st.lab.test /x /../../etc/passwd --code 0
bad "a slow pattern" g sites address st.lab.test '^/(a+)+$' /x --match like
bad "an extra line in a header" g sites header st.lab.test X-A $'b\r\nX-C: d'
ok "convert" 'rewrite "^/eski/(.*)$" "/yeni/$1" permanent' gockpit convert /tmp/a.ht
[ -s $fails ] && { echo; echo "$(wc -l < $fails) wrong"; exit 1; }; echo "all good"
