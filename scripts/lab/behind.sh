#!/bin/bash
# behind.sh [WEB SERVER…]: after a move the old server passes visitors on. Both have to agree on who the visitor is, also when
# Cloudflare stands in front of the old or already of the new one, and nobody may claim to be somebody else.
. "$(dirname "$0")/lib.sh"; L=/tmp/behind.log; CF=104.16.0.9; OTHER=203.0.113.9; OLD=203.0.113.20
[ $# = 0 ] && set -- nginx
ready
g accounts | grep -q ali@lab.test || g accounts add ali@lab.test --role customer --name Ali --account ali >$L 2>&1 || no "ali: $(tail -c 300 $L)"
g sites | grep -q ali@lab.test || g sites add st.eskiden.test --static --user ali@lab.test >$L 2>&1 || no "st: $(tail -c 300 $L)" # makes the account on the server
for w in "$@"; do [ $w = nginx ] || g software | grep -q "$w .*ready" || g software install $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"; done
me=198.18.0.1; ip netns del out 2>/dev/null; ip link del outside 2>/dev/null
ip netns add out; ip link add outside type veth peer name eth0 netns out; ip addr add $me/24 dev outside; ip link set outside up; ip -n out addr add 198.18.0.2/24 dev eth0; ip -n out link set eth0 up; ip -n out route add default via $me
for a in $CF $OTHER $OLD; do ip -n out addr add $a/32 dev eth0; ip route add $a/32 dev outside; done
systemctl is-active -q lab-echo || systemd-run -q --collect -u lab-echo python3 -c "
import http.server
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        s.send_response(200); s.end_headers(); s.wfile.write(('cf=%s for=%s.' % (s.headers.get('CF-Connecting-IP'), s.headers.get('X-Forwarded-For'))).encode())
    def log_message(s, *a): pass
http.server.ThreadingHTTPServer(('127.0.0.1', 9109), H).serve_forever()"
op() { curl -sN --unix-socket /run/gockpit/engine.sock -H 'Content-Type: application/json' -d "$2" "http://e/v1/$1" >$L 2>&1; grep -q '"done":true' $L && ! grep -q '"err"' $L || no "$1: $(tail -c 300 $L)"; }
# site NUMBER NAME KIND [MORE]: straight to the engine, as the panel does it during a move
site() { op site.apply '{"id":'$1',"account":"ali","domain":"'$2'","dir":"'$2'","public":"public","cert":"self","php":{},"app":{},"git":{},"kind":"'$3'"'"$4"'}'; }
from() { local a=$1 h=$2; shift 2; ip netns exec out curl -sk -m 20 --interface $a --resolve "$h:443:$me" "https://$h/a.txt" "$@"; }
number() { from "$@" -o /dev/null -w '%{http_code}'; }
# LiteSpeed writes its log a few seconds later
logged() { local f=/var/log/gockpit/$1/access.log; for _ in $(seq 40); do tail -20 $f | grep -q "^$2 .*mark-$mark" && { echo yes; return; }; sleep .3; done; tail -1 $f; }
P=',"proxy":"http://127.0.0.1:9109"'; B=',"behind":["'$OLD'"]'; V=198.51.100.7
for w in "$@"; do
	g web $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"
	for only in "" ',"only_cloud":true'; do
		n="$w${only:+ only Cloudflare}"
		site 901 schild.test proxy "$P,\"sign\":true$only"; site 902 neu.test static "$B$only"; site 903 neu-app.test proxy "$P$B$only"
		echo merhaba > /home/ali/sites/neu.test/public/a.txt; chown ali: /home/ali/sites/neu.test/public/a.txt
		sleep 1 # Nginx answers with the old settings for a moment
		late "$n ready" "$V." from $OLD neu-app.test -H "X-Forwarded-For: $V"
		# The old server
		ok "$n old: through Cloudflare" "cf=None for=$V." from $CF schild.test -H "CF-Connecting-IP: $V" -H "X-Forwarded-For: 9.9.9.9, $V"
		if [ -z "$only" ]; then ok "$n old: a stranger" "cf=None for=$OTHER." from $OTHER schild.test; ok "$n old: a stranger who lies" "cf=None for=$OTHER." from $OTHER schild.test -H 'CF-Connecting-IP: 1.1.1.1' -H 'X-Forwarded-For: 2.2.2.2'
		else ok "$n old: a stranger" 403 number $OTHER schild.test -H 'CF-Connecting-IP: 1.1.1.1'; fi
		# The new one
		for x in "902 neu.test" "903 neu-app.test"; do
			set -- $x "$@"; id=$1; h=$2; shift 2
			mark=$RANDOM; ok "$n $h: over the old one" 200 number $OLD $h -A mark-$mark -H "X-Forwarded-For: $V"; ok "$n $h: log" yes logged $id $V
			mark=$RANDOM; ok "$n $h: through Cloudflare" 200 number $CF $h -A mark-$mark -H "CF-Connecting-IP: $V" -H "X-Forwarded-For: 9.9.9.9, $V"; ok "$n $h: log" yes logged $id $V
			if [ -z "$only" ]; then mark=$RANDOM; ok "$n $h: a stranger who lies" 200 number $OTHER $h -A mark-$mark -H 'CF-Connecting-IP: 1.1.1.1' -H 'X-Forwarded-For: 2.2.2.2'; ok "$n $h: log" yes logged $id $OTHER
			else ok "$n $h: a stranger" 403 number $OTHER $h -H "CF-Connecting-IP: $V" -H "X-Forwarded-For: $OLD"; fi
		done
		[ -n "$only" ] || ok "$n app: a stranger who lies" "$OTHER." from $OTHER neu-app.test -H 'CF-Connecting-IP: 1.1.1.1' -H 'X-Forwarded-For: 2.2.2.2'
	done
done
for i in 901 902 903; do op site.remove '{"id":'$i',"files":true}'; done
[ "$w" = nginx ] || g web nginx >$L 2>&1 || no "back: $(tail -c 300 $L)"
systemctl stop lab-echo; ip netns del out
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
