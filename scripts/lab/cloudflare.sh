#!/bin/bash
# cloudflare.sh [--outside] [WEB SERVER…]: who a visitor is behind Cloudflare, "only through Cloudflare", sites with several targets, an account at a
# stand-in for Cloudflare and the tunnel. --outside opens a real test address of an empty page for a moment; that needs the internet.
# The visitors live in a network of their own, with an address of Cloudflare and one of a stranger: OpenLiteSpeed believes whatever comes from the machine itself.
. "$(dirname "$0")/lib.sh"; L=/tmp/cloudflare.log; CF=104.16.0.9; OTHER=203.0.113.9
outside=; [ "$1" = --outside ] && { outside=1; shift; }; [ $# = 0 ] && set -- nginx
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
op() { curl -sN --unix-socket /run/gockpit/engine.sock -H 'Content-Type: application/json' -d "$2" "http://e/v1/$1"; }
ready
g sites | grep -q '@lab.test' && g accounts | grep -q ali@lab.test || one ali g accounts add ali@lab.test --role customer --name Ali --account ali
has() { g sites | grep -q "^$1 "; }
has st.lab.test || one st g sites add st.lab.test --static --user ali@lab.test
has php.lab.test || one php g sites add php.lab.test --php 8.3 --user ali@lab.test
has lb.lab.test || one lb g sites add lb.lab.test --proxy http://127.0.0.1:9101
for w in "$@"; do [ $w = nginx ] || g software install $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"; done
me=198.18.0.1; ip netns del out 2>/dev/null; ip link del outside 2>/dev/null
ip netns add out; ip link add outside type veth peer name eth0 netns out; ip addr add $me/24 dev outside; ip link set outside up; ip -n out addr add 198.18.0.2/24 dev eth0; ip -n out link set eth0 up; ip -n out route add default via $me
for a in $CF $OTHER; do ip -n out addr add $a/32 dev eth0; ip route add $a/32 dev outside; done
echo '<?php echo "visitor=", $_SERVER["REMOTE_ADDR"];' > /home/ali/sites/php.lab.test/public/who.php; echo merhaba > /home/ali/sites/st.lab.test/public/a.txt; chown ali: /home/ali/sites/php.lab.test/public/who.php /home/ali/sites/st.lab.test/public/a.txt

# from ADDRESS HOST PATH [CURL OPTIONS]: a visitor from there; only_code gives the number
from() { local a=$1 h=$2 p=$3; shift 3; ip netns exec out curl -sk -m 20 --interface $a --resolve "$h:443:$me" "https://$h$p" "$@"; }
number() { from "$@" -o /dev/null -w '%{http_code}'; }
site() { g sites show $1 --json | sed -n 's/^  "id": \([0-9]*\).*/\1/p' | head -1; }
# logged HOST ADDRESS: the visit just now stands in the log under that address. LiteSpeed writes it a moment later, and an old process of it may still add lines
logged() { local f=/var/log/gockpit/$(site $1)/access.log; for _ in $(seq 40); do tail -20 $f | grep -q "^$2 .*mark=$mark" && { echo yes; return; }; sleep .3; done; tail -1 $f; }

# back N: a program that says who it is and whom it sees
back() {
	systemctl is-active -q lab-back$1 || systemd-run -q --collect -u lab-back$1 python3 -c "
import http.server, time
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        if s.path == '/slow': time.sleep(.5)
        s.send_response(200); s.end_headers(); s.wfile.write(b'back$1 ' + (s.headers.get('X-Forwarded-For') or '').encode() + b'\n')
    def log_message(s, *a): pass
http.server.ThreadingHTTPServer(('127.0.0.1', 910$1), H).serve_forever()"
}
for n in 1 2 3; do back $n; done
# seen N: which of them answered N visits
seen() { for _ in $(seq $1); do from $OTHER lb.lab.test / | cut -d' ' -f1; done | sort | uniq -c | awk '{printf "%s=%s ", $2, $1}'; }
# crowd N: the same with N visitors at once. LiteSpeed looks who has most room left, so one after the other always gets the first.
crowd() { ip netns exec out curl -sk -m 20 --no-progress-meter -Z --parallel-immediate --parallel-max $1 --interface $OTHER --resolve "lb.lab.test:443:$me" $(for i in $(seq $1); do echo "https://lb.lab.test/slow"; done) | cut -d' ' -f1 | sort | uniq -c | awk '{printf "%s=%s ", $2, $1}'; }

proof=/var/lib/gockpit-acme/.well-known/acme-challenge/lab-proof; echo lab-proof > $proof; chmod 644 $proof
for w in "$@"; do
	one "$w" g web $w; late "$w ready" 200 number $OTHER st.lab.test /a.txt
	for s in "st.lab.test /a.txt" "php.lab.test /who.php"; do
		set -- $s; h=$1; p=$2; n="$w $h"
		mark=a$RANDOM; ok "$n through Cloudflare" 200 number $CF $h "$p?mark=$mark" -H 'CF-Connecting-IP: 198.51.100.7'; ok "$n log knows the visitor" yes logged $h 198.51.100.7
		ok "$n claim of a stranger" 200 number $OTHER $h "$p?mark=$mark" -H 'CF-Connecting-IP: 198.51.100.8' -H 'X-Forwarded-For: 198.51.100.8'; ok "$n log knows the stranger" yes logged $h $OTHER
	done
	ok "$w PHP sees the visitor" visitor=198.51.100.9 from $CF php.lab.test /who.php -H 'CF-Connecting-IP: 198.51.100.9'; ok "$w PHP sees the stranger" visitor=$OTHER from $OTHER php.lab.test /who.php -H 'CF-Connecting-IP: 198.51.100.8'
	ok "$w PHP is not fooled by a list" visitor=198.51.100.9 from $CF php.lab.test /who.php -H 'X-Forwarded-For: 1.2.3.4, 198.51.100.9' -H 'CF-Connecting-IP: 198.51.100.9'
	ok "$w PHP sees a visitor with v6" visitor=2001:db8::7 from $CF php.lab.test /who.php -H 'CF-Connecting-IP: 2001:db8::7'

	# The country lock and the rules judge the visitor too, not Cloudflare.
	one "$w rule" g sites rule st.lab.test block --from 198.51.100.7; late "$w rule stops the visitor" 403 number $CF st.lab.test /a.txt -H 'CF-Connecting-IP: 198.51.100.7'
	ok "$w rule lets the next one in" 200 number $CF st.lab.test /a.txt -H 'CF-Connecting-IP: 198.51.100.8'; ok "$w rule and a stranger" 200 number $OTHER st.lab.test /a.txt -H 'CF-Connecting-IP: 198.51.100.7'
	one "$w rule away" g sites rule st.lab.test remove 1

	one "$w targets" g sites set lb.lab.test --targets "http://127.0.0.1:9102 3,http://127.0.0.1:9103 0"
	late "$w several targets" back2 crowd 24; r=$(crowd 40 2>/dev/null); b1=$(sed -n 's/.*back1=\([0-9]*\).*/\1/p' <<<"$r"); b2=$(sed -n 's/.*back2=\([0-9]*\).*/\1/p' <<<"$r")
	# 3 to 1 is 30 of 40. nginx and Apache count exactly, LiteSpeed goes by the room that is left.
	case "$r" in *back3*) no "$w: a target with weight 0 is used: $r";; *) [ "${b2:-0}" -ge 26 ] && [ "${b1:-0}" -ge 6 ] && echo "ok   $w shares by weight: $r" || no "$w shares: $r";; esac
	if [ $w = openlitespeed ]; then bad "$w visitors that stay" g sites set lb.lab.test --stick on
	else
		one "$w stick" g sites set lb.lab.test --targets "http://127.0.0.1:9101,http://127.0.0.1:9102" --stick on; rm -f /tmp/jar; sleep 1
		r=$(for _ in $(seq 12); do from $OTHER lb.lab.test / -c /tmp/jar -b /tmp/jar | cut -d' ' -f1; done | sort | uniq -c | wc -l); [ "$r" = 1 ] && echo "ok   $w visitors stay" || no "$w: a visitor moves between $r targets"
		one "$w no stick" g sites set lb.lab.test --stick off
	fi
	one "$w weights again" g sites set lb.lab.test --targets "http://127.0.0.1:9102 3,http://127.0.0.1:9103 0"; sleep 1
	ok "$w target sees the visitor" 198.51.100.7 from $CF lb.lab.test / -H 'CF-Connecting-IP: 198.51.100.7'
	systemctl stop lab-back2; r=$(seen 12); [ "$r" = "back1=12 " ] && echo "ok   $w leaves a silent target out" || no "$w with a silent target: $r"
	back 2
	one "$w one target" g sites set lb.lab.test --targets ""; late "$w one target again" back1 from $OTHER lb.lab.test /

	for h in st.lab.test php.lab.test lb.lab.test; do
		p=/; [ $h = st.lab.test ] && p=/a.txt; [ $h = php.lab.test ] && p=/who.php
		one "$w $h only" g api POST /sites/$(site $h) '{"only_cloud":true}'; n="$w $h only through Cloudflare"
		late "$n: stranger" 403 number $OTHER $h $p; sleep 1 # until the last process with the old settings is gone
		ok "$n: with a claim" 403 number $OTHER $h $p -H 'CF-Connecting-IP: 198.51.100.8' -H "X-Forwarded-For: $CF"
		ok "$n: visitor" 200 number $CF $h $p -H 'CF-Connecting-IP: 198.51.100.7'; ok "$n: certificates" lab-proof from $OTHER $h /.well-known/acme-challenge/lab-proof
		one "$w $h open" g api POST /sites/$(site $h) '{"only_cloud":false}'; late "$w $h is open again" 200 number $OTHER $h $p
	done
done
rm $proof; [ "$w" = nginx ] || one back g web nginx

# An account at the stand-in. Only the panel is told where that is; the server itself knows the real Cloudflare.
systemctl is-active -q lab-cloudflare || systemd-run -q --collect -u lab-cloudflare /root/lab/cloudflare-stand-in lab.test
mkdir -p /etc/systemd/system/gockpit.service.d; printf '[Service]\nEnvironment=GOCKPIT_CLOUDFLARE_API=http://127.0.0.1:8090/client/v4\n' > /etc/systemd/system/gockpit.service.d/lab.conf; systemctl daemon-reload; systemctl restart gockpit
A="--as ali@lab.test"; see() { curl -s "http://127.0.0.1:8090/see/$1"; }
late "panel is back" lab.test g sites
bad "a wrong token" g cloudflare link --token this-is-not-the-right-token-at-all $A
one link g cloudflare link --token stand-in-token-0123456789abcdefghij $A; ok "the account is there" lab.test g cloudflare $A
one record g cloudflare record lab.test elle A 192.0.2.5 --straight $A; ok "record by hand" "A 192.0.2.5 grey" see elle.lab.test
one orange g cloudflare orange lab.test elle on $A; ok "orange" "A 192.0.2.5 orange" see elle.lab.test
one ssl g cloudflare set lab.test --ssl strict --attack on $A; ok "encryption" "ssl strict" g cloudflare show lab.test $A
one files g cloudflare site st.lab.test --static on --browser 7 $A; ok "files at Cloudflare" "files on" g cloudflare site st.lab.test $A
strings=$(grep -ac stand-in-token- /var/lib/gockpit/*.db* | grep -v ':0' ); [ -z "$strings" ] && echo "ok   the token is not in the open" || no "the token stands in $strings"

# A tunnel. The key opens nothing, so cloudflared starts, is refused by the real Cloudflare and stays locked in.
if [ -n "$outside" ]; then
	g cloudflare site st.lab.test --tunnel on $A >$L 2>&1; ok "names lead into the tunnel" ".cfargotunnel.com orange" see st.lab.test
	U=gockpit-tunnel-ali.service; ok "slice of the customer" gockpit-ali.slice systemctl show -p Slice $U; ok "own user" gockpit-tunnel systemctl show -p User $U
	ok "its key is closed" 600 stat -c '%a %U' /etc/gockpit/tunnels/ali
	bad "the customer reads the key" runuser -u ali -- cat /etc/gockpit/tunnels/ali
	ps -eo args | grep -q '[c]loudflared.*eyJ' && no "the key stands in the list of programs" || echo "ok   the key is not in the list of programs"
	g cloudflare site st.lab.test --tunnel off $A >$L 2>&1; ok "the unit is gone" inactive systemctl is-active $U; ok "the key is gone" "No such file" stat /etc/gockpit/tunnels/ali

	# A real test address, for a moment, of a page that says nothing
	t=$(g sites test st.lab.test --for 5 $A 2>&1); a=$(grep -o 'https://[a-z0-9-]*\.trycloudflare\.com' <<<"$t" | head -1)
	[ -n "$a" ] && echo "ok   test address" || no "no test address: $(tail -c 300 <<<"$t")"
	late "test address answers" "HTTP/2 200" curl -sI -m 10 "$a/a.txt"; ok "search engines stay away" noindex curl -sI -m 10 "$a/a.txt"
	tail -1 /var/log/gockpit/$(site st.lab.test)/access.log | grep -qE '^(127\.|::1)' && no "the log does not know the visitor of the test address" || echo "ok   log knows the visitor of the test address"
	n=gockpit-tunnel; r=; for p in 6379 8443 3306 22; do runuser -u $n -- timeout 3 bash -c "echo > /dev/tcp/127.0.0.1/$p" 2>/dev/null && r="$r $p"; done; [ -z "$r" ] && echo "ok   the tunnel reaches nothing else" || no "the tunnel reaches port$r"
	one end g sites test st.lab.test --end $A; sleep 2; case "$(curl -s -o /dev/null -m 10 -w '%{http_code}' "$a/a.txt")" in 200) no "the test address is still there";; *) echo "ok   the test address is gone";; esac
fi
one unlink g cloudflare unlink --yes $A
rm /etc/systemd/system/gockpit.service.d/lab.conf; systemctl daemon-reload; systemctl restart gockpit; systemctl stop lab-cloudflare lab-back1 lab-back2 lab-back3; ip netns del out
late "panel is there again" lab.test g sites # so that the next script does not find it starting
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
