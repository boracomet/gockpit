#!/bin/bash
# containers-move.sh FIRST SECOND: a site with a container moves to another lab server and back. Runs on your computer.
#   both servers from scripts/lab/up.sh with -v NAME-home:/home, the second one with --hostname iki.lab, after containers.sh or new
one=$1; two=$2; FAILS=$(mktemp); . "$(dirname "$0")/lib.sh"
A() { docker exec -i "$one" "$@"; }
B() { docker exec -i "$two" "$@"; }
g() { A gockpit "$@" --en; }
IP1=$(A hostname -I | awk '{ print $1 }'); IP2=$(B hostname -I | awk '{ print $1 }'); R=imaj.lab.test:5443/site/app; K=tasi.lab.test; H=/home/tasi/sites/$K
at() { A curl -skG -m 25 --resolve "$K:443:$1" "https://$K$2"; }
from() { "$1" awk -F: -v a="$2" '$1==a && $2>=1879048192{print $2}' /etc/subuid; }
for s in "$one" "$two"; do docker exec "$s" bash -c 'grep -q imaj.lab.test /etc/hosts || echo "127.0.0.1 imaj.lab.test" >> /etc/hosts; mkdir -p /tmp/imaj; pkill -x crate-registry; cp /root/lab/crate-program /tmp/imaj/crate-registry; cd /tmp/imaj; setsid ./crate-registry registry /tmp/imaj >log 2>&1 & sleep 3
cp /tmp/imaj/imaj.crt /usr/local/share/ca-certificates/; update-ca-certificates >/dev/null 2>&1; for v in "1 v1" "2 v2"; do set -- $v; curl -s --cacert /tmp/imaj/imaj.crt "https://imaj.lab.test:5443/lab?name=site/app:$1&to=$2"; echo; done'; done
A bash -c '. /root/lab/lib.sh; ready'
J=$(g servers add iki | grep -o 'gockpit join .*' | head -1); B sh -c "echo $IP1 panel.lab >> /etc/hosts"; ok join Done. B sh -c "$J --en"; late joined iki g servers
ok package Saved g plans add Tasi --ram 1G --procs 300 --apps on
# Somebody with a container is there already, so the numbers of the users are others over there.
ok first Password g accounts add once@lab.test --plan Tasi --name Once --account once --server iki; ok first-site Done. g sites add once.lab.test --image $R:1 --user once@lab.test
ok account Password g accounts add tasi@lab.test --plan Tasi --name Tasi --account tasi; ok site Done. g sites add $K --image $R:1 --mount data:/data --user tasi@lab.test; late answers "version 1" at "$IP1" /
at "$IP1" '/write?p=/data/a&v=kalir' >/dev/null; at "$IP1" '/write?p=/data/yetmis&v=yetmis&uid=70' >/dev/null; F1=$(from A tasi); ok other-user $((F1 + 69)) A stat -c %u $H/data/yetmis
ok move Done. g accounts move tasi@lab.test iki; F2=$(from B tasi); echo "     numbers from $F1 there, $F2 here"; [ "$F1" != "$F2" ] || no "the numbers are the same, so this proves little"
late runs "version 1" at "$IP2" /; ok file kalir at "$IP2" '/read?p=/data/a'; ok users $((F2 + 69)) B stat -c %u $H/data/yetmis; ok read yetmis at "$IP2" '/read?p=/data/yetmis'; ok same-version "" g sites show $K; late passed-on "version 1" at "$IP1" /
at "$IP2" '/write?p=/data/yetmis&v=yeni&uid=70' >/dev/null; ok old-out "" g accounts old remove tasi@lab.test --yes; ok nothing-left 0 A sh -c 'grep -c tasi /etc/subuid; ls -d /home/tasi 2>/dev/null'
ok back Done. g accounts move tasi@lab.test panel.lab; late back-runs "version 1" at "$IP1" /; ok back-new yeni at "$IP1" '/read?p=/data/yetmis'
if [ -s "$fails" ]; then cat "$fails"; A journalctl -u gockpit-engine -n 25 --no-pager; B journalctl -u gockpit-engine -n 25 --no-pager; exit 1; fi; rm "$fails"; echo "all good"
