#!/bin/bash
# http3.sh [WEB SERVER…]: HTTP/3 and the smaller copies of pictures behind each web server, for instance nginx nginx+apache
# apache openlitespeed; behind the + stands the one that runs the PHP site. HTTP/3 may be no way around a password, the
# countries or "only through Cloudflare", and a copy no way around the rules for its original.
. "$(dirname "$0")/lib.sh"; L=/tmp/http3.log; A=quic@lab.test; P=foto.quic.test; S=dosya.quic.test; H=/home/quic/sites
[ $# = 0 ] && set -- nginx
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
ready
g accounts | grep -q $A && one "old account" g accounts remove $A --yes
one account g accounts add $A --role customer --name Quic --account quic
one "PHP site" g sites add $P --php 8.3 --user $A; one "site of files" g sites add $S --static --user $A
for w in $(tr '+' '\n' <<<"$*" | tr ' ' '\n' | sort -u); do [ $w = nginx ] || g software | grep -q "$w .*ready" || one "$w" g software install $w; done
site() { g sites --json | tr -d ' \n' | grep -o "\"id\":[0-9]*,[^{]*\"domain\":\"$1\"" | grep -o '^"id":[0-9]*' | cut -d: -f2; }

# The world outside, see gate.sh
TR=78.160.0.1; CN=1.0.1.1; CF=104.16.0.9; TR6=2a00:1d34::7; CN6=2001:250::7; HERE=192.0.2.1; HERE6=2001:db8:99::1
made=; sysctl -qw net.ipv6.conf.all.disable_ipv6=0 net.ipv6.conf.default.disable_ipv6=0 net.ipv6.conf.lo.disable_ipv6=0
if ! ip netns list 2>/dev/null | grep -q world; then
	made=1; ip netns add world; ip link add w0 type veth peer name w1 netns world; ip addr add $HERE/24 dev w0; ip -6 addr add $HERE6/64 dev w0 nodad; ip link set w0 up
	ip -n world addr add 192.0.2.2/24 dev w1; ip -n world -6 addr add 2001:db8:99::2/64 dev w1 nodad; ip -n world link set w1 up; ip -n world link set lo up
fi
for a in $TR $CN $CF; do ip -n world addr add $a/32 dev w1 2>/dev/null; ip route replace $a via 192.0.2.2; done
for a in $TR6 $CN6; do ip -n world -6 addr add $a/128 dev w1 nodad 2>/dev/null; ip -6 route replace $a via 2001:db8:99::2; done
sleep 1
V=$(dirname "$0")/http3-visitor
three() { $V "$@" 2>&1 | tr -d '\0\r'; }                    # over HTTP/3 from the server itself
from() { local a=$1 to=$HERE; shift; case $a in *:*) to=$HERE6;; esac; ip netns exec world $V -to $to -from $a "$@" 2>&1 | tr -d '\0\r' | head -1; }
two() { local h=$1 p=$2; shift 2; curl -sk --path-as-is -m 20 -D - -o /tmp/http3.body --resolve "$h:443:127.0.0.1" "$@" "https://$h$p" | tr -d '\r'; }
# soon NAME SECONDS TEXT COMMAND…: like late, for what takes a minute
soon() { local n=$1 s=$2 w=$3 o i; shift 3; for i in $(seq $((s / 2))); do o=$("$@" 2>&1); grep -qiF -- "$w" <<<"$o" && { echo "ok   $n"; return; }; sleep 2; done; no "$n: want '$w', got: $(tail -c 400 <<<"$o")"; }
kind() { head -c 12 "$1" | tr -d '\0'; }
knows() { case $1 in nginx) nginx -V 2>&1 | grep -q http_v3_module;; openlitespeed) true;; *) false;; esac; }

mkdir -p $H/$P/public/gizli $H/$P/public/kapali $H/$S/public/gizli $H/$S/public/alt
echo '<?php echo "sayfa ", $_SERVER["HTTP_HOST"], " ", $_SERVER["REQUEST_METHOD"], " ", $_SERVER["REQUEST_URI"], " ", file_get_contents("php://input");' > $H/$P/public/index.php; rm -f "${H:?}/${P:?}/public/index.html"
echo '<h1>dosyalar</h1>' > $H/$S/public/index.html; echo gizli > $H/$S/public/gizli/index.html; echo gizli > $H/$P/public/gizli/index.html
cat > /tmp/resim.php <<'X'
<?php // Pictures as a camera makes them: soft areas with a little noise, one PNG with the same, one drawing with few colours.
mt_srand(7);
$m = imagecreatetruecolor(900, 600);
for ($y = 0; $y < 600; $y++) for ($x = 0; $x < 900; $x++) { $n = mt_rand(0, 18); imagesetpixel($m, $x, $y, imagecolorallocate($m, min(255, (int)(120 + 90 * sin($x / 90)) + $n), min(255, (int)(110 + 80 * cos($y / 70)) + $n), min(255, (int)(($x + $y) / 7) + $n))); }
imagejpeg($m, "$argv[1]/foto.jpg", 92); imagepng(imagescale($m, 300, 200), "$argv[1]/foto.png"); imagejpeg(imagerotate($m, 90, 0), "$argv[1]/baska.jpg", 92);
X
php8.3 /tmp/resim.php /tmp || no "no pictures"
for d in $H/$P/public $H/$S/public; do cp /tmp/foto.jpg /tmp/foto.png $d/; cp /tmp/foto.jpg $d/gizli/ic.jpg; cp /tmp/foto.jpg "$d/bir iki.jpg"; done
cp /tmp/foto.jpg $H/$P/public/kapali/a.jpg; cp /tmp/foto.jpg $H/$S/public/alt/degisen.jpg; cp /tmp/foto.jpg $H/$S/public/alt/giden.jpg
# What somebody may put there to hurt: a size no memory holds, a cut-off file, a link to a file of root, a name with a question mark
printf '\211PNG\r\n\032\n\0\0\0\015IHDR\177\377\377\377\177\377\377\377\010\002\0\0\0' > $H/$S/public/bomba.png; head -c 9000 /dev/zero >> $H/$S/public/bomba.png
head -c 20000 /tmp/foto.jpg > $H/$S/public/yarim.jpg; ln -sf /etc/shadow $H/$S/public/golge.jpg; cp /tmp/foto.jpg "$H/$S/public/soru?.jpg"
chown -hR quic: $H/$P/public $H/$S/public
one "password" g sites folder $S /gizli nil --password Klasor-Parola-2026; one "password" g sites folder $P /gizli nil --password Klasor-Parola-2026

for w in "$@"; do
	f=${w%+*}; back=${w#*+}
	one "$w" g web $f; [ $f = nginx ] && one "$w" g sites set $P --web $back
	late "$w ready" "sayfa $P" page $P /
	if knows $f; then
		one "$w on" g web http3 on; for h in $P $S; do one "$w $h" g sites set $h --http3 on; done
		sleep 3 # a web server that reads its settings anew lets go of the connections it has just taken
		late "$w HTTP/3" "200 HTTP/3.0" three $P /index.php; ok "$w HTTP/3, IPv6" "200 HTTP/3.0" three -to ::1 $P /index.php; ok "$w files over HTTP/3" dosyalar three $S /
		ok "$w PHP knows the name" "sayfa $P GET /index.php?b=c" three $P '/index.php?b=c'; ok "$w a form" "POST / x=1" three -d x=1 $P /
		ok "$w browsers hear of it" 'h3=":443"' two $P /
		ok "$w 200 visits in a row" "200 answers, 0 missing" three -n 200 $S /
		ok "$w nothing is taken with the first packet" "early: false" three -early $S /
		ok "$w a name nobody has" 1 eval "three yok.lab.test / | head -1 | grep -c '404\|none'"
		ok "$w password" "401 HTTP/3.0" three $S /gizli/; ok "$w with the password" "200 HTTP/3.0" three -u nil:Klasor-Parola-2026 $S /gizli/
		ok "$w a file nobody gets" 1 eval "three $S /.env | head -1 | grep -c '403\|404'"
		if [ $f = nginx ] && apt-cache show libnginx-mod-http-modsecurity >/dev/null 2>&1; then # the filter against attacks lets people in and attacks out
			one "$w filter" g software install waf; one "$w filter" g sites set $P --waf on; late "$w an attack" "403 HTTP/3.0" three $P "/?id=1%27%20UNION%20SELECT%20password%20FROM%20users--"
			ok "$w people pass the filter" "sayfa $P" three $P / 'User-Agent: Mozilla/5.0 (X11; Linux x86_64) Chrome/143.0.0.0 Safari/537.36' 'Accept: text/html,*/*;q=0.8'; ok "$w a form passes it" "x=1" three -d x=1 $P / 'User-Agent: Mozilla/5.0' 'Accept: text/html' 'Content-Type: application/x-www-form-urlencoded'
			one "$w filter off" g sites set $P --waf off; late "$w filter off" "sayfa $P" three $P /
		fi
		one "$w countries" g sites gate $S --only TR; late "$w China stays out" "403 HTTP/3.0" from $CN $S /; ok "$w Turkey" "200 HTTP/3.0" from $TR $S /; ok "$w China, IPv6" "403 HTTP/3.0" from $CN6 $S /; ok "$w Turkey, IPv6" "200 HTTP/3.0" from $TR6 $S /
		one "$w rule" g sites rule $S block --from $TR/32 --path /alt; late "$w a rule for an address" "403 HTTP/3.0" from $TR $S /alt/degisen.jpg; ok "$w the rest is open" "200 HTTP/3.0" from $TR $S /
		one "$w rule" g sites rule $S remove 1; one "$w open" g sites gate $S --open; late "$w China again" "200 HTTP/3.0" from $CN $S /
		one "$w only Cloudflare" g api POST /sites/$(site $S) '{"only_cloud":true}'
		late "$w only Cloudflare: not over HTTP/3" 0 eval "from $CN $S / | grep -c '200 '"; ok "$w only Cloudflare: not even from there" 0 eval "from $CF $S / | grep -c '200 '"
		for x in /index.html /.panel/../index.html /.panel/%2e%2e/index.html /.well-known/../index.html; do ok "$w only Cloudflare: $x" 0 eval "curl -sk --path-as-is -o /dev/null -w '%{http_code}' --interface $HERE --resolve $S:443:$HERE 'https://$S$x' | grep -c 200"; done
		one "$w open" g api POST /sites/$(site $S) '{"only_cloud":false}'; late "$w open again" "200 HTTP/3.0" from $CN $S /
		one "$w one site without" g sites set $S --http3 off; late "$w browsers forget that the site has it" "alt-svc: clear" eval "two $S / | tr A-Z a-z"; ok "$w browsers are not sent there" 0 eval "two $S / | grep -ic 'h3='"
		# LiteSpeed has one switch for the whole port: whoever insists gets an answer, by the same rules.
		[ $f = nginx ] && ok "$w one site without" 0 eval "three $S / | grep -c '200 '"; ok "$w the other one stays" "200 HTTP/3.0" three $P /index.php
		one "$w firewall" g firewall on; one "$w firewall" g firewall confirm; ok "$w through the firewall" "200 HTTP/3.0" from $TR $P /index.php; ok "$w through the firewall, IPv6" "200 HTTP/3.0" from $TR6 $P /index.php
		one "$w ban" g firewall ban $CN; one "$w ban" g firewall ban $CN6; ok "$w a banned address" none from $CN $P /index.php; ok "$w a banned address, IPv6" none from $CN6 $P /index.php
		one "$w unban" g firewall unban $CN; one "$w unban" g firewall unban $CN6; one "$w firewall off" g firewall off
		one "$w off" g web http3 off; late "$w off" none three $P /index.php; ok "$w off, the site is there" "200" two $P /; ok "$w off, no word of it" 0 eval "two $P / | grep -ic 'h3='"
		# Old visits may end in peace, so the port is free only after a while.
		soon "$w off, nobody listens" 120 nobody eval 'ss -Huln sport = :443 | grep -q . || echo nobody'
		systemd-run -q --collect -u lab-udp python3 -c 'import socket,time; s=socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("0.0.0.0", 443)); time.sleep(600)'; sleep 11
		bad "$w while somebody else has the port" g web http3 on; ok "$w says who" python3 g web; systemctl stop lab-udp; sleep 11
		one "$w on" g web http3 on; one "$w $S" g sites set $S --http3 on; late "$w on again" "200 HTTP/3.0" three $S /
	else
		ok "$w says that it has none" "HTTP/3" g web; bad "$w switching it on" g web http3 on; soon "$w nobody listens" 120 nobody eval 'ss -Huln sport = :443 | grep -q . || echo nobody'; ok "$w browsers are not sent there" 0 eval "two $P / | grep -ic 'h3='"
	fi

	# Smaller pictures
	[ $back = apache ] && printf 'Require all denied\n' > $H/$P/public/kapali/.htaccess
	[ $back = openlitespeed ] && printf 'RewriteEngine On\nRewriteCond %%{HTTP_REFERER} !^$\nRewriteCond %%{HTTP_REFERER} !foto.quic.test\nRewriteRule \\.jpg$ - [F]\n' > $H/$P/public/kapali/.htaccess
	printf 'RewriteEngine On\nRewriteCond %%{REQUEST_FILENAME} !-f\nRewriteCond %%{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n' > $H/$P/public/.htaccess; chown -R quic: $H/$P/public
	for h in $P $S; do one "$w $h pictures" g sites set $h --pictures on; done
	CHROME='Accept: image/avif,image/webp,image/apng,*/*;q=0.8'
	for h in $P $S; do n="$w ${h%%.*}"
		soon "$n copies are made" 90 ready eval "g sites show $h > $L; grep -q '[1-9][0-9] % less' $L && ! grep -q 'are waiting' $L && echo ready"
		late "$n AVIF" "image/avif" two $h /foto.jpg -H "$CHROME"; ok "$n AVIF is small" yes eval "[ \$(stat -c %s /tmp/http3.body) -lt \$((\$(stat -c %s /tmp/foto.jpg) / 3)) ] && echo yes"; ok "$n it is one" avif kind /tmp/http3.body
		ok "$n says that it depends" "accept" eval "two $h /foto.jpg -H '$CHROME' | grep -i '^vary' | tr A-Z a-z"
		ok "$n WebP" "image/webp" two $h /foto.jpg -H 'Accept: image/webp,*/*'; ok "$n PNG" "image/avif" two $h /foto.png -H "$CHROME"; ok "$n a name with a space" "image/avif" two $h /bir%20iki.jpg -H "$CHROME"
		ok "$n an old browser" "image/jpeg" two $h /foto.jpg -H 'Accept: */*'; ok "$n it gets the original" same eval 'cmp /tmp/http3.body /tmp/foto.jpg && echo same'; ok "$n it depends there too" "accept" eval "two $h /foto.jpg | grep -i '^vary' | tr A-Z a-z"
		ok "$n Cloudflare gets the original" "image/jpeg" two $h /foto.jpg -H "$CHROME" -H 'CF-Ray: 8f0-IST'
		ok "$n only the head" "image/avif" two $h /foto.jpg -I -H "$CHROME"; ok "$n a part" "206" two $h /foto.jpg -r 0-9 -H "$CHROME"
		knows $f && ok "$n over HTTP/3" "Content-Type: image/avif" three $h /foto.jpg "$CHROME"
		ok "$n password" 401 two $h /gizli/ic.jpg -H "$CHROME"; ok "$n with the password" "image/" two $h /gizli/ic.jpg -H "$CHROME" -u nil:Klasor-Parola-2026
		N=$(sed -n "s#^context \(/.panel/pictures[^/]*\)/avif/.*#\1#p" $(grep -l "sites/$h/" /etc/gockpit/sites/*/litespeed.conf 2>/dev/null) /dev/null | head -1); N=${N:-/.panel/pictures}; n6=${N#/.panel/}
		for x in $N/avif/gizli/ic.jpg /x/..$N/webp/gizli/ic.jpg /.$N/plain/gizli/ic.jpg /.panel/./$n6/avif/gizli/ic.jpg /.panel/x/../$n6/avif/gizli/ic.jpg /x/%2e%2e$N/webp/gizli/ic.jpg /%2Epanel/$n6/webp/gizli/ic.jpg /.pane%6C/$n6/webp/gizli/ic.jpg /.panel//$n6/webp/gizli/ic.jpg /.panel%2F$n6/webp/gizli/ic.jpg /.pictures/avif/gizli/ic.jpg /.panel/pictures/avif/gizli/ic.jpg /%2Epanel/pictures/avif/gizli/ic.jpg /.panel//pictures/avif/gizli/ic.jpg /x/../.panel/pictures/webp/gizli/ic.jpg /.panel/pictures/plain/gizli/ic.jpg //.panel/pictures/avif/gizli/ic.jpg /.panel/./pictures/avif/gizli/ic.jpg /.PANEL/pictures/avif/gizli/ic.jpg; do
			ok "$n no other way to it: $x" closed eval "two $h '$x' -H '$CHROME' | head -1 | grep -q ' 40[134]\| 301' || grep -q 'sayfa' /tmp/http3.body && echo closed"
		done
		one "$n hotlink" g sites set $h --hotlink on; late "$n borrowed" " 403" two $h /foto.jpg -H "$CHROME" -e https://baska.example/; ok "$n own page" "image/avif" two $h /foto.jpg -H "$CHROME" -e https://$h/; one "$n hotlink off" g sites set $h --hotlink off
	done
	ok "$w a picture that is not there goes to the program" "/yok.jpg" eval "two $P /yok.jpg -H '$CHROME' >/dev/null; cat /tmp/http3.body"; ok "$w the same for files" " 404" two $S /yok.jpg -H "$CHROME"
	case $back in apache) ok "$w a closed folder" " 403" two $P /kapali/a.jpg -H "$CHROME";; openlitespeed) ok "$w a rule of the .htaccess file" " 403" two $P /kapali/a.jpg -H "$CHROME" -e https://baska.example/; ok "$w the list says so" "because of .htaccess" g sites show $P;; esac
	D=$H/$S; ok "$w bombs and broken files have no copy" "" eval "! ls $D/.pictures/*/bomba.png $D/.pictures/*/golge.jpg $D/.pictures/*/soru* 2>/dev/null"; ok "$w the site still gives them out" 200 two $S /bomba.png -H "$CHROME"
	ok "$w the copies belong to the customer" quic stat -c %U $D/.pictures/avif/foto.jpg
	for k in avif webp; do ln -sfn /etc/shadow $D/.pictures/$k/foto.jpg; done
	ok "$w a link instead of a copy" 0 eval "two $S /foto.jpg -H '$CHROME' >/dev/null; grep -c root: /tmp/http3.body"
	touch $D/public/foto.png # something new, so that somebody looks
	cp /tmp/baska.jpg $D/public/alt/degisen.jpg; rm -f "${D:?}/public/alt/giden.jpg"; ok "$w gone at once" " 404" two $S /alt/giden.jpg -H "$CHROME"
	soon "$w its copies go too" 120 0 eval "ls $D/.pictures/*/alt/giden.jpg 2>/dev/null | wc -l"
	soon "$w the link is a copy again" 60 avif eval "two $S /foto.jpg -H '$CHROME' >/dev/null; kind /tmp/http3.body"
	soon "$w a changed picture has a new copy" 60 same eval "[ \$(stat -c %Y $D/.pictures/avif/alt/degisen.jpg) = \$(stat -c %Y $D/public/alt/degisen.jpg) ] && echo same"
	cp /tmp/foto.jpg $D/public/alt/giden.jpg; cp /tmp/foto.jpg $D/public/alt/degisen.jpg; chown quic: $D/public/alt/*
	one "$w backup" g backup $S; ok "$w copies stay out of the backup" 0 eval "tar -tzf \$(find /var/backups/gockpit -name files.tar.gz -printf '%T@ %p\n' | sort -n | tail -1 | cut -d' ' -f2) | grep -c pictures"
	last=$(g backups $S | grep -o '[0-9]\{8\}-[0-9]\{6\}' | sort | tail -1); cp /tmp/baska.jpg $D/public/foto.jpg; chown quic: $D/public/foto.jpg
	soon "$w a copy of the new picture" 240 same eval "[ \$(stat -c %Y $D/.pictures/avif/foto.jpg) = \$(stat -c %Y $D/public/foto.jpg) ] && echo same"; cp $D/.pictures/avif/foto.jpg /tmp/eski.avif
	one "$w restore" g restore $S $last --yes; ok "$w nothing old after a restore" "" eval "two $S /foto.jpg -H '$CHROME' >/dev/null; ! cmp -s /tmp/http3.body /tmp/eski.avif"
	soon "$w copies again after a restore" 60 avif eval "two $S /foto.jpg -H '$CHROME' >/dev/null; kind /tmp/http3.body"; ok "$w not the old one" "" eval "! cmp -s /tmp/http3.body /tmp/eski.avif"
	for h in $P $S; do one "$w off" g sites set $h --pictures off; ok "$w ${h%%.*} off" "image/jpeg" two $h /foto.jpg -H "$CHROME"; ok "$w ${h%%.*} the copies are gone" "" test ! -e $H/$h/.pictures; done
	mkdir $D/.pictures; echo benim > $D/.pictures/not.txt; bad "$w a folder of that name that is somebody's" g sites set $S --pictures on; ok "$w it is left alone" benim cat $D/.pictures/not.txt; rm -f "${D:?}/.pictures/not.txt"; rmdir $D/.pictures
	ok "$w nothing goes on" 0 eval 'systemctl list-units --all --no-legend "gockpit-pictures*" | grep -c .'
	rm -f "${H:?}/${P:?}/public/.htaccess" "${H:?}/${P:?}/public/kapali/.htaccess"
done
[ -n "$made" ] && ip netns del world # gate.sh makes one with more addresses
one "nginx again" g web nginx; one remove g accounts remove $A --yes
[ -s $fails ] && { echo; echo "$(wc -l < $fails) wrong"; exit 1; }; echo "all good"
