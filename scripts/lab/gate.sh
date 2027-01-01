#!/bin/bash
# gate.sh [WEB SERVER…]: who gets into a site. Visitors with real addresses of several countries knock from a network of
# their own, behind each web server.
. "$(dirname "$0")/lib.sh"; H=/home/ali/sites; L=/tmp/gate.log
[ $# = 0 ] && set -- nginx
ready
if ! g sites | grep -q node.lab.test; then
	g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null
	for s in "php.lab.test --php 8.3" "st.lab.test --static" "node.lab.test --node 24"; do g sites add $s --user ali@lab.test >$L 2>&1 || no "$s: $(tail -c 300 $L)"; done
	for w in "$@"; do [ $w = nginx ] || g software install $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"; done
fi
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
# The world outside
TR=78.160.0.1; CN=1.0.1.1; US=8.8.8.8; NO=203.0.113.7; TR6=2a00:1d34::7; CN6=2001:250::7
if ! ip netns list 2>/dev/null | grep -q world; then
	sysctl -qw net.ipv6.conf.all.disable_ipv6=0 net.ipv6.conf.default.disable_ipv6=0
	made=1; ip netns add world; ip link add w0 type veth peer name w1 netns world; ip addr add 192.0.2.1/24 dev w0; ip -6 addr add 2001:db8:99::1/64 dev w0 nodad; ip link set w0 up
	ip -n world addr add 192.0.2.2/24 dev w1; ip -n world -6 addr add 2001:db8:99::2/64 dev w1 nodad; ip -n world link set w1 up; ip -n world link set lo up
	for a in $TR $CN $US $NO; do ip -n world addr add $a/32 dev w1; ip route add $a via 192.0.2.2; done
	for a in $TR6 $CN6; do ip -n world -6 addr add $a/128 dev w1 nodad; ip -6 route add $a via 2001:db8:99::2; done
	sleep 1
fi
from() { local a=$1 h=$2 p=$3 to=192.0.2.1; shift 3; case $a in *:*) to='[2001:db8:99::1]';; esac; ip netns exec world curl -sk --path-as-is -m 20 -o "${BODY:-/dev/null}" -w '%{http_code}' --interface "$a" --resolve "$h:443:$to" "$@" "https://$h$p"; }
S=$H/st.lab.test/public; mkdir -p $S/yonetim $S/yonetici $S/gizli; echo acik > $S/yonetici/index.html; echo gizli > $S/yonetim/index.html; echo ic > $S/gizli/index.html; echo '<h1>kendi sayfam</h1>' > $S/403.html; echo x > $S/.env; echo dump > $S/eski.sql
echo '<?php echo "giris";' > $H/php.lab.test/public/wp-login.php; echo '<?php echo "hepsi";' > $H/php.lab.test/public/index.php; printf 'RewriteEngine On\nRewriteCond %%{REQUEST_FILENAME} !-f\nRewriteCond %%{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n' > $H/php.lab.test/public/.htaccess; chown -R ali: $S $H/php.lab.test/public
for w in "$@"; do
	g web $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"
	late "$w ready" 200 code st.lab.test /yonetici/
	for s in ${KINDS-st php node}; do
		h=$s.lab.test; p=/acik; [ $s = php ] && p=/wp-login.php; [ $s = st ] && p=/yonetici/; n="$w $s"
		one "$n only" g sites gate $h --only TR,DE
		late "$n only: China stays out" 403 from $CN $h $p; ok "$n only: Turkey" 200 from $TR $h $p; ok "$n only: nobody knows" 403 from $NO $h $p; ok "$n only: Turkey, IPv6" 200 from $TR6 $h $p; ok "$n only: China, IPv6" 403 from $CN6 $h $p
		ok "$n only: the server itself" 200 code $h $p
		ok "$n only: certificates" 404 from $CN $h /.well-known/acme-challenge/yok
		one "$n not" g sites gate $h --except CN
		late "$n not: nobody knows" 200 from $NO $h $p; ok "$n not: Turkey" 200 from $TR $h $p; ok "$n not: China" 403 from $CN $h $p
		one "$n rule" g sites rule $h allow --from $CN --path $p; late "$n a rule before the countries" 200 from $CN $h $p; ok "$n the rest stays closed" 403 from $CN $h /baska
		one "$n rule" g sites rule $h block --from TR,$NO/32 --method POST; late "$n POST from Turkey" 403 from $TR $h $p -d a=b; ok "$n POST from the address" 403 from $NO $h $p -d a=b; ok "$n GET from Turkey" 200 from $TR $h $p
		one "$n off" g sites rule $h off 2; late "$n rule switched off" 1 eval "[ \$(from $TR $h $p -d a=b) != 403 ] && echo 1"
		one "$n robots" g sites rule $h block --agent 'GPTBot,CCBot'; late "$n robot" 403 from $TR $h $p -A 'Mozilla/5.0 (compatible; gptbot/1.2)'; ok "$n browser" 200 from $TR $h $p -A 'Mozilla/5.0'
		one "$n away" g sites rule $h remove 3; one "$n away" g sites rule $h remove 2; one "$n away" g sites rule $h remove 1; one "$n open" g sites gate $h --open; late "$n open again" 200 from $CN $h $p
	done
	h=st.lab.test
	one "$w path" g sites rule $h allow --from $TR --path /yonetim; one "$w path" g sites rule $h block --path /yonetim; one "$w path" g sites rule $h block --path '*.sql'
	late "$w ending" 403 from $TR $h /eski.sql; ok "$w folder closed" 403 from $CN $h /yonetim/; ok "$w folder open for one" 200 from $TR $h /yonetim/; ok "$w neighbour open" 200 from $CN $h /yonetici/
	for p in /%79onetim/ //yonetim/ /yonetici/../yonetim/ /yonetici/%2e%2e/yonetim/ /yonetici/..%2fyonetim/ /.panel/../yonetim/ /.well-known/acme-challenge/../../yonetim/ /yonetim%2findex.html /yok/../eski.sql /./yonetim/index.html /yonetim//index.html '/yonetim/?x=/yonetici/' /yonetim '/yonetim/%2e/'; do case "$(from $CN $h "$p")" in 403|400|404) echo "ok   $w other writing $p";; *) no "$w other writing $p: $(from $CN $h "$p")";; esac; done
	ok "$w hidden files stay hidden" 403 from $TR $h /.env
	one "$w shop" g sites gate php.lab.test --only TR; one "$w shop" g sites rule php.lab.test allow --from $CN --path /dukkan
	late "$w a path that index.php answers" 200 from $CN php.lab.test /dukkan/urun; ok "$w index.php itself" 403 from $CN php.lab.test /index.php; ok "$w the rest of it" 403 from $CN php.lab.test /baska/urun
	one "$w shop" g sites rule php.lab.test remove 1; one "$w shop" g sites gate php.lab.test --open
	BODY=/tmp/gate.html from $CN $h /yonetim/ >/dev/null; ok "$w page for them" "size açık değil" cat /tmp/gate.html
	one "$w own page" g sites set $h --page 403=/403.html; late "$w own page" "kendi sayfam" eval "BODY=/tmp/gate.html from $CN $h /yonetim/ >/dev/null; cat /tmp/gate.html"; ok "$w own page, still 403" 403 from $CN $h /yonetim/
	one "$w folder password" g sites folder $h /gizli nil --password Klasor-Parola-2026; one "$w only" g sites gate $h --only TR
	late "$w password and country: China" 403 from $CN $h /gizli/ -u nil:Klasor-Parola-2026; ok "$w password and country: Turkey without" 401 from $TR $h /gizli/; ok "$w password and country: Turkey with" 200 from $TR $h /gizli/ -u nil:Klasor-Parola-2026
	ok "$w try: China" "kept out" g sites try $h $CN /; ok "$w try: Turkey" "gets in" g sites try $h $TR /; ok "$w try: rule" "rule 2" g sites try $h $NO /yonetim/
	one "$w tidy" g sites folder $h /gizli nil --remove; for i in 1 2 3; do one "$w tidy" g sites rule $h remove 1; done; one "$w tidy" g sites gate $h --open; one "$w tidy" g sites set $h --page 403=
done
g web nginx >$L 2>&1 || no "back: $(tail -c 300 $L)"
one "ready rule added" g sites rule php.lab.test ready xmlrpc; late "ready rule" 403 from $TR php.lab.test /xmlrpc.php; one tidy g sites rule php.lab.test remove 1
bad "a country that does not exist" g sites gate st.lab.test --only QQ
bad "a line in a path" g sites rule st.lab.test block --path $'/a"; return 200; #'
[ -n "$made" ] && ip netns del world # its addresses would be in the way of what comes next
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
