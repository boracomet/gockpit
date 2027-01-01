#!/bin/bash
# fleet.sh: a site of several containers from a compose file, with a real MariaDB and Redis of its own. Needs the internet
# and /home on a real disk:
#   scripts/lab/up.sh gkfl13 debian:13 -v gkfl13-home:/home && docker exec gkfl13 bash /root/lab/fleet.sh
. "$(dirname "$0")/lib.sh"; T=$(date +%s)
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
K=filo.lab.test; A=filo$(date +%H%M%S); U=$A@lab.test; H=/home/$A/sites/$K # a new name each time: backups of the last one keep its name
number() { g sites show $K --json | sed -n 's/^  "id": \([0-9]*\).*/\1/p' | head -1; }
unit() { echo gockpit-site-$(number).service; }
ask() { curl -sk -m 25 --resolve "$K:443:127.0.0.1" "https://$K$1"; }
conmon() { for q in $(cat /sys/fs/cgroup/gockpit.slice/gockpit-$A.slice/$(unit)/cgroup.procs); do [ "$(cat /proc/$q/comm)" = conmon ] && tr '\0' ' ' < /proc/$q/cmdline | grep -q -- "-n $1 " && echo $q; done; }

part setup
ready
g plans | grep -q Filo || ok package Saved g plans add Filo --ram 1500M --procs 400 --apps on
ok account Password g accounts add $U --plan Filo --name Filo --account $A
cat > /tmp/filo.yml <<'Y'
services:
  web:
    image: php:8.4-apache-nope
    depends_on: [db, cache]
    ports: ["8080:80"]
  db:
    image: mariadb:11
    environment: {MARIADB_ROOT_PASSWORD: "${PW}", MARIADB_DATABASE: dukkan, MARIADB_USER: dukkan, MARIADB_PASSWORD: "${PW}"}
    volumes: ["db:/var/lib/mysql"]
  cache:
    image: redis:7-alpine
    ports: ["6379:6379"]
    command: ["redis-server", "--save", ""]
    volumes: ["cache:/data"]
Y
bad "a file that leaves it open" g sites add $K --compose /tmp/filo.yml --user $U
bad "a value is missing" g sites add $K --compose /tmp/filo.yml --main web --user $U
bad "an image nobody has" g sites add $K --compose /tmp/filo.yml --main web --var PW=x --user $U
ok "and nothing stays of it" 0 eval "ls -d $H 2>/dev/null | wc -l"

part "a shop with its own database"
sed -i 's/php:8.4-apache-nope/adminer:5/; s/"8080:80"/"8080:8080"/' /tmp/filo.yml
ok make Done. g sites add $K --compose /tmp/filo.yml --main web --var PW=Filo-Parola-26 --user $U
g sites show $K >/dev/null 2>&1 || { echo "without a site there is nothing to look at"; exit 1; }
late "the site answers" Adminer ask /
ok "what stands beside it" mariadb:11 g sites show $K; ok "as a file" "./data/db:/var/lib/mysql" g sites compose $K
ok "its files lie in the site" ibdata1 ls $H/data/db
P=$(( 20000 + $(number) )); ok "one port, for this server alone" "127.0.0.1:$P" eval "ss -ltnH 'sport = :$P' | tr -s ' ' | cut -d' ' -f4"
ok "the database is not open" 0 eval "ss -ltnH | grep -c ':6379 '"
# Adminer signs in to the database under its name.
sign() { rm -f /tmp/filo.jar; curl -sk -m 25 -L -c /tmp/filo.jar -b /tmp/filo.jar --resolve "$K:443:127.0.0.1" -d "auth[driver]=server&auth[server]=db&auth[username]=dukkan&auth[password]=Filo-Parola-26&auth[db]=dukkan" "https://$K/"; }
late "the program finds the database by name" "Create table" sign
token() { sign | grep -o "name='token' value='[^']*'" | head -1 | cut -d"'" -f4; }
sql() { local t; t=$(token); curl -sk -m 25 -b /tmp/filo.jar -c /tmp/filo.jar --resolve "$K:443:127.0.0.1" --data-urlencode "query=$1" --data-urlencode "token=$t" "https://$K/?server=db&username=dukkan&db=dukkan&sql=" | grep -o "<td>[a-z]*\|class=.error.>[^<]*" | head -3; }
sql "create table meyve(ad varchar(20)); insert into meyve values ('visne')" >/dev/null; ok "a row" visne sql "select ad from meyve"

part "when one falls"
M=$(systemctl show -p MainPID --value $(unit)); awk '/^(Rss|Pss|Private_Dirty):/{printf "     %s %d kB\n", $1, $2}' /proc/$M/smaps_rollup
W=$(conmon site); D=$(conmon db); C=$(conmon cache); [ -n "$W" ] && [ -n "$D" ] && [ -n "$C" ] && echo "ok   three containers" || no "web $W, db $D, cache $C"
kill -9 "$W"; late "the site comes back alone" Adminer ask /; late "with a new one" 1 eval "[ -n \"\$(conmon site)\" ] && [ \"\$(conmon site)\" != $W ] && echo 1"
ok "the service did not start anew" "$M" systemctl show -p MainPID --value $(unit)
F=$(conmon cache); [ "$F" = "$C" ] || echo "     the first one is another: $F"
ok restart "" g sites restart $K; late "it answers" "Create table" sign; late "the row is still there" visne sql "select ad from meyve"
ok "the database ended in order" 0 eval "g logs $K --which app | grep -c 'Starting crash recovery'"

part "backup and back"
ok backup Done. g backup $A; ok "it goes on" running systemctl show -p FreezerState --value $(unit); late "the site answers" Adminer ask /
sql "drop table meyve" >/dev/null
ok restore Done. g restore $A latest --yes; late "the row is back" visne sql "select ad from meyve"
ok "the account goes" "" g accounts remove $U --yes; ok "and comes back" Done. g restore $A latest --yes; late "with its database" visne sql "select ad from meyve"

part "fewer, and off"
g sites compose $K > /tmp/filo2.yml; python3 - <<'Y' 2>/dev/null || sed -i '/^  cache:/,/^  [a-z]/{/^  cache:/d;/^    /d}' /tmp/filo2.yml
import re; s=open('/tmp/filo2.yml').read(); s=re.sub(r'(?m)^  cache:\n(    .*\n|  - .*\n)*','',s); open('/tmp/filo2.yml','w').write(s)
Y
ok "without the cache" Done. g sites compose $K /tmp/filo2.yml; late "still there" visne sql "select ad from meyve"; ok "two are left" 2 eval "{ conmon site; conmon db; conmon cache; } | wc -l"
ok newer "" g sites update $K; late "after that" visne sql "select ad from meyve"
ok off "" g sites set $K --stopped on; ok "nobody is left" 0 eval "cat /sys/fs/cgroup/gockpit.slice/gockpit-$A.slice/$(unit)/cgroup.procs 2>/dev/null | wc -l"
ok on "" g sites set $K --stopped off; late "on again" visne sql "select ad from meyve"
ok gone "" g sites remove $K --yes --files; ok "all of it" 0 eval "ls -d $H 2>/dev/null | wc -l"
ok "the account goes" "" g accounts remove $U --yes
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; cut -c1-300 $fails; exit 1; }; echo "all good, $(( $(date +%s) - T )) s"
