#!/bin/bash
# traffic.sh [WEB SERVER…]: the traffic of a month is counted from the logs of the web server, pauses the websites of a small package, and opens them again.
. "$(dirname "$0")/lib.sh"; L=/tmp/traffic.log; [ $# = 0 ] && set -- nginx
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
ready
A=trafik@lab.test; H=trafik.lab.test
g accounts | grep -q $A && one "old account" g accounts remove $A --yes
g plans | grep -q '^az ' && one "old package" g plans remove az --yes
one package g plans add az --traffic 6M --domains 3 --disk 500M --ram 256M --databases 1; one account g accounts add $A --role customer --plan az --name Trafik --account trafik
one "PHP site" g sites add $H --php 8.3 --user $A
D=/home/trafik/sites/$H/public; head -c 1000000 /dev/urandom > $D/resim.jpg; echo '<?php echo str_repeat("a", 500000);' > $D/yaz.php; rm -f $D/index.html; echo '<?php echo "acik";' > $D/index.php; chown trafik: $D/*
# seen: the panel counts when it starts, and every five minutes
seen() { systemctl restart gockpit; late "panel is back" $A g accounts; }
bytes() { g traffic $A --json | tr -d ' \n' | grep -o '"months":\[{[^}]*' | grep -o '"bytes":[0-9]*' | cut -d: -f2; }
near() { local b=$(bytes); [ "${b:-0}" -ge $2 ] && [ "${b:-0}" -le $(($2 + 20000)) ] && echo "ok   $1" || no "$1: ${b:-0} bytes, want about $2"; }
sum=0
for w in "$@"; do
	[ $w = nginx ] || g software install $w >$L 2>&1 || no "$w: $(tail -c 300 $L)"
	one "$w" g web $w; late "$w open" acik page $H /
	ok "$w picture" 200 code $H /resim.jpg; ok "$w text" 200 code $H /yaz.php; sum=$((sum + 1500000)); sleep 8; seen; near "$w counts pictures and pages" $sum
done
ok "$1 picture before the log is turned" 200 code $H /resim.jpg; sum=$((sum + 1000000)); sleep 8
one "turn the log" logrotate -f /etc/logrotate.d/gockpit; ok "picture after it" 200 code $H /resim.jpg; sum=$((sum + 1000000)); sleep 8; seen; near "nothing is lost when the log is turned" $sum
seen; near "nothing counts twice" $sum
for i in 1 2 3 4 5; do code $H /resim.jpg >/dev/null; done; sleep 8; seen
for w in "$@"; do one "$w" g web $w; late "$w: paused" 503 code $H /; ok "$w: says why" "more visitors this month" page $H /; done
ok "the list says why" "traffic used up" g accounts --en; ok "the folder is still there" yaz.php ls $D
one open g traffic open $A; late "open until the end of the month" acik page $H /
one "larger package" g plans set az --traffic 1G; late "open with a larger package" acik page $H /; ok "it says so" "●" sh -c "gockpit accounts --en | grep $A"
one remove g accounts remove $A --yes; one "remove package" g plans remove az --yes
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
