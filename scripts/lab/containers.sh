#!/bin/bash
# containers.sh: sites that run a ready image. The images come from a stand-in of a registry in this server, and one from
# Docker Hub (REAL= leaves it out). /home has to be on a real disk, because the layers of images cannot lie on Docker's own:
#   scripts/lab/up.sh gkcon13 debian:13 -v gkcon13-home:/home && docker exec gkcon13 bash /root/lab/containers.sh
. "$(dirname "$0")/lib.sh"; T=$(date +%s); REAL=${REAL-yes}; D=$(dirname "$0")
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
R=imaj.lab.test:5443/site/app; C=imaj.lab.test:5444/site/app; H=/home/kutu/sites; K=kap.lab.test; U=kutu@lab.test; G=/sys/fs/cgroup/gockpit.slice
lead() { curl -s --cacert /tmp/imaj/imaj.crt "https://imaj.lab.test:5443/lab?name=site/app:$1&to=$2"; } # a name leads to another image
number() { g sites show $1 --json | sed -n 's/^  "id": \([0-9]*\).*/\1/p' | head -1; }
port() { echo $((20000 + $(number $1))); }
main() { systemctl show -p MainPID --value gockpit-site-$(number $1).service; }
ask() { curl -skG -m 25 --resolve "$1:443:127.0.0.1" "https://$1$2" "${@:3}"; }
dial() { ask $1 /dial --data-urlencode "n=${4:-tcp}" --data-urlencode "a=$2" --data-urlencode "say=$3"; } # what the program in the container reaches

part setup
ready
grep -q imaj.lab.test /etc/hosts || echo "127.0.0.1 imaj.lab.test" >> /etc/hosts
mkdir -p /tmp/imaj; pkill -x crate-registry; cp "$D/crate-program" /tmp/imaj/crate-registry; (cd /tmp/imaj && exec setsid ./crate-registry registry /tmp/imaj >/tmp/imaj/log 2>&1 &)
for _ in $(seq 20); do lead 1 v1 | grep -q sha256 && break; sleep 0.5; done
cp /tmp/imaj/imaj.crt /usr/local/share/ca-certificates/imaj.crt; update-ca-certificates >/dev/null 2>&1
ONE=$(lead 1 v1); lead user v3 >/dev/null; lead bare bare >/dev/null
case $ONE in sha256:*) ;; *) no "the registry does not run: $(cat /tmp/imaj/log)"; exit 1;; esac
for a in kutu komsu; do g accounts | grep -q $a@lab.test && g accounts remove $a@lab.test --yes >/dev/null 2>&1; done
g plans | grep -q Kutu || ok package Saved g plans add Kutu --ram 1G --procs 300 --apps on
g plans set Kutu --ram 1G --procs 300 --cpu 200 >/dev/null
ok "account kutu" Password g accounts add $U --plan Kutu --name Kutu --account kutu; ok "account komsu" Password g accounts add komsu@lab.test --role customer --name Komsu --account komsu
ok "install podman" Done. g software install podman
ok "nothing of podman runs by itself" 0 eval "systemctl list-units --all --state=active 'podman*' --no-legend | wc -l"

part "a site from an image"
ok make Done. g sites add $K --image $R:1 --user $U
late answers "version 1 for $K" page $K
ok "says what does not stay" "/data" g sites show $K; ok "the exact version" "$(cut -c8-19 <<<"$ONE")" g sites show $K
P=$(port $K); N=$(number $K); I=$G/gockpit-kutu.slice/gockpit-site-$N.service
ok "only this server reaches the port" "127.0.0.1:$P" eval "ss -ltnH 'sport = :$P' | tr -s ' ' | cut -d' ' -f4"; ok "nothing else listens" 1 eval "ss -ltnH 'sport = :$P' | wc -l"
bad "a name with capitals" g sites add b.lab.test --image imaj.lab.test:5443/Site/App --user $U
bad "an image nobody has" g sites add b.lab.test --image $R:yok --user $U; ok "and nothing stays of it" 0 eval "ls -d $H/b.lab.test 2>/dev/null | wc -l"
bad "an image without a port" g sites add b.lab.test --image $R:bare --user $U
bad "a folder outside" g sites add b.lab.test --image $R:1 --mount ../../komsu:/x --user $U
ok "with its port" Done. g sites add b.lab.test --image $R:bare --inside 7000 --start 'bir "iki uc" $HOME' --user $U; late "port by hand" "version bare" page b.lab.test
ok "the start command goes in word by word" 'bir|iki uc|$HOME' ask b.lab.test /args

part "folders and variables"
ok set Done. g sites set $K --mount data:/data --env 'GIZLI=çok gizli = "x" $HOME' --env BOS=1
late "with a folder" "version 1" page $K; ok "nothing is lost now" 0 eval "g sites show $K | grep -c 'gone after'"
ok variable 'çok gizli = "x" $HOME' ask $K '/env?k=GIZLI'; ok "variables are not in the list of programs" 0 eval "ps axww | grep -v grep | grep -c 'çok gizli'"
ok write written ask $K '/write?p=/data/a&v=kalir'; ok write written ask $K '/write?p=/tmp/a&v=gider'
ok "the customer has the file" kutu stat -c %U $H/$K/data/a
ok restart "" g sites restart $K; late "after a restart" "version 1" page $K
ok "a folder of the site stays" kalir ask $K '/read?p=/data/a'; ok "the rest is new" "no such file" ask $K '/read?p=/tmp/a'
ln -sfn /etc $H/$K/disari; ln -sfn ../../../komsu $H/$K/komsu; ln -sfn data $H/$K/ic; chown -h kutu: $H/$K/disari $H/$K/komsu $H/$K/ic
for l in disari komsu; do
	g sites set $K --mount $l:/x >/tmp/set 2>&1; echo "     $(tail -1 /tmp/set | cut -c1-200)"; sleep 2; ok "a link that leads out ($l) shows nothing" 0 eval "ask $K '/list?p=/x' | grep -c 'passwd\|sites'"
done
ok "a link inside of the site" Done. g sites set $K --mount ic:/data --mount data/a:/tek:ro; late "is fine" kalir ask $K '/read?p=/data/a'; ok "a single file" kalir ask $K '/read?p=/tek'; ok "only to read" "error" ask $K '/write?p=/tek&v=x'
ok back Done. g sites set $K --mount data:/data; late back "version 1" page $K

part "what a container reaches"
ok neighbour Done. g sites add komsu.lab.test --image $R:1 --user komsu@lab.test; late neighbour "version 1" page komsu.lab.test
O=$(port komsu.lab.test); HERE=$(hostname -I | tr ' ' '\n' | grep -m1 '\.')
python3 -m http.server --bind 127.0.0.1 7999 >/dev/null 2>&1 & W=$!; sleep 1
for a in 127.0.0.1 10.0.2.2 10.0.2.3; do for p in 6379 3306 5432 11332 7999 $O 8443 5443; do ok "$a:$p is closed" "error" dial $K $a:$p "GET / HTTP/1.0"; done; done
# Whoever gets one of the numbers inside outside of the network of the container is held back like the customer.
FROM=$(awk -F: '$2 >= 1879048192 {print $2; exit}' /etc/subuid)
knock() { setpriv --reuid "$1" --regid "$1" --clear-groups curl -s -m 3 -o /dev/null -w '%{http_code}' http://127.0.0.1:11211/; }
python3 -m http.server --bind 127.0.0.1 11211 >/dev/null 2>&1 & W2=$!; sleep 1 # the port of Memcached, which is closed to customers
ok "the server itself gets to a closed port" 200 knock 0
bad "a user from inside a container, outside of its network" knock "$FROM"
kill $W2
ok "the port of the neighbour, by the address of the server" error dial $K $HERE:$O x; ok "a door of this server only" error dial $K $HERE:7999 x
ok "the address where clouds keep their secrets" error dial $K 169.254.169.254:80 "GET / HTTP/1.0"
kill $W
ok "names of the internet" "." ask $K '/name?h=example.com'; ok "the internet" "open" dial $K example.com:80 "GET / HTTP/1.0"
for f in /run/gockpit /etc/gockpit /var/log/gockpit /home /run/systemd /var/run/docker.sock /run/dbus /run/redis /run/mysqld /run/postgresql; do ok "no $f" "no such file" ask $K "/list?p=$f"; done
ask $K /id > /tmp/id; ok "rights" "CapEff:	00000000000004fb" cat /tmp/id; ok "no new rights" "NoNewPrivs:	1" cat /tmp/id; ok "a filter for the kernel" "Seccomp:	2" cat /tmp/id; ok "a name of its own" "host site" cat /tmp/id
ok "it sees only itself" "few" eval "[ \$(ask $K '/list?p=/proc' | tr -d '[]' | tr ' ' '\n' | grep -c '^[0-9]*\$') -le 3 ] && echo few"
ok "the kernel cannot be changed" error ask $K '/write?p=/proc/sys/kernel/domainname&v=x'; ok "nor a group" error ask $K '/write?p=/sys/fs/cgroup/memory.max&v=max'
M=$(main $K); ok "it is the customer" kutu stat -c %U /proc/$M; ok "in the group of the account" gockpit-kutu.slice cat /proc/$M/cgroup
for q in $(cat $I/cgroup.procs); do u=$(awk '/^Uid/{print $2}' /proc/$q/status); [ "$u" = 0 ] && no "a process of root: $(tr '\0' ' ' < /proc/$q/cmdline)"; done
for f in $H/$K/data/a $H; do bad "the neighbour looks at $f" g run komsu.lab.test "test -e $f"; done

part "users inside"
ok "an image that is not root" Done. g sites set b.lab.test --image $R:user --inside 0 --start= --mount veri:/veri; late "answers" "version 3" page b.lab.test; ok "it is not root" "uid 1000" ask b.lab.test /id
ok "it may write into a new folder" written ask b.lab.test '/write?p=/veri/a&v=binli'
F=$(awk -F: '$1=="kutu" && $2>=1879048192{print $2}' /etc/subuid); ok "with a number of its own" $((F + 999)) stat -c %u $H/b.lab.test/veri/a
ok "root of the container cannot be root" written ask $K '/write?p=/data/yetmis&v=yetmis&uid=70'; ok "a file of another user" $((F + 69)) stat -c %u $H/$K/data/yetmis
bad "the command line cannot read it" runuser -u kutu -- cat $H/$K/data/yetmis
ok "every account has numbers of its own" 2 eval "awk -F: '\$2>=1879048192{print \$2}' /etc/subuid | sort -u | wc -l"

part "a private registry"
lead 1 v1 >/dev/null
bad "without a password" g sites add gizli.lab.test --image $C:1 --user $U
bad "with a wrong one" g sites add gizli.lab.test --image $C:1 --user $U --registry-user ayse --registry-password yanlis
: > /tmp/seen; : > /tmp/seeing; (while [ -e /tmp/seeing ]; do ps axeww >> /tmp/seen; sleep 0.1; done) & W=$!
ok "with the right one" Done. bash -c "echo Kayit-Parola-2026 | gockpit sites add gizli.lab.test --image $C:1 --mount data:/data --user $U --registry-user ayse --registry-password - --en"
rm -f /tmp/seeing; wait $W; grep -q "crate -" /tmp/seen || no "the look at the list of programs saw no fetching"; ok "the password is in no list of programs" 0 eval "grep -v 'bash -c' /tmp/seen | grep -c Kayit-Parola"
late "it answers" "version 1" page gizli.lab.test; ok "nor on the disk" 0 eval "grep -rl Kayit-Parola /etc/gockpit /var/lib/gockpit $H/gizli.lab.test /var/log/gockpit /run/gockpit 2>/dev/null | wc -l"
ok "nor in an answer" 0 eval "g sites show gizli.lab.test --json | grep -c Kayit-Parola"
lead 1 v2 >/dev/null; ok "the next version with the kept password" Done. g sites update gizli.lab.test; late "is there" "version 2" page gizli.lab.test

part "newer versions"
lead 1 v2 >/dev/null; ok update Done. g sites update $K; ok "answers at once" "version 2" page $K; ok "files stay" kalir ask $K '/read?p=/data/a'
ok "nothing newer" "newest version already" g sites update $K
ok "go back" Done. g sites update $K --back; ok "the old one" "version 1" page $K
for v in ends mute; do
	lead 1 $v >/dev/null; S=$(date +%s); bad "a version that does not answer ($v)" g sites update $K; echo "     after $(( $(date +%s) - S )) s"
	late "the old one is back ($v)" "version 1" page $K
done
lead 1 v2 >/dev/null; ok update Done. g sites update $K; late "and now the good one" "version 2" page $K

part "off, on, and when it falls"
ok off "" g sites set $K --stopped on; bad "it is off" systemctl is-active -q gockpit-site-$N.service; ok "nobody is left" 0 eval "cat $I/cgroup.procs 2>/dev/null | wc -l"
ok on "" g sites set $K --stopped off; late "it is on" "version 2" page $K
M=$(main $K); ask $K /end >/dev/null; late "it comes back by itself" "version 2" page $K; [ "$(main $K)" != "$M" ] || no "it did not fall at all"
kill -9 $(main $K); sleep 1; late "also without its keeper" "version 2" page $K
ok pause "" g accounts pause $U; bad "paused" systemctl is-active -q gockpit-site-$N.service; ok resume "" g accounts resume $U; late resumed "version 2" page $K
M=$(main $K); systemctl restart gockpit-engine; sleep 8; ok "a new start of the panel leaves it alone" "$M" main $K; ok "it still answers" "version 2" page $K
ok "its words" "version 2 starts" g logs $K --which app; ok "also from stderr" "this comes from stderr" g logs $K --which app
g logs $K --which app | tail -2 | sed 's/^/     /'

part limits
ok "a smaller package" "" g plans set Kutu --ram 256M --procs 60 --cpu 50; late "memory of the account" 268435456 cat $G/gockpit-kutu.slice/memory.max
ask $K '/eat?mb=600' >/dev/null; X=$(cat $G/gockpit-kutu.slice/memory.current); [ "$X" -le 268435456 ] && echo "ok   it gets $((X >> 20)) MB and not 600" || no "it got $X bytes"
g sites restart $K >/dev/null; late "after a restart it has room again" "version 2" page $K
ok "too many processes" started ask $K '/more?n=200'; X=$(cat $G/gockpit-kutu.slice/pids.current); [ "$X" -le 60 ] && echo "ok   $X processes of 60" || no "$X processes"
ok "the neighbour notices nothing" "version 1" page komsu.lab.test
g plans set Kutu --ram 1G --procs 300 --cpu 200 >/dev/null; g sites restart $K >/dev/null; late "again" "version 2" page $K

part backups
ok "a backup of one site" Done. g backup $K; sleep 1; ok "of the account" Done. g backup kutu
rm -f "${H:?}/${K:?}/data/yetmis" "${H:?}/${K:?}/data/a"; g sites update $K --back >/dev/null; late "another version" "version 1" page $K
ok "restore of the site" Done. g restore $K latest --yes; late "the version of then" "version 2" page $K; ok "its files" kalir ask $K '/read?p=/data/a'
ok "also those of other users in it" $((F + 69)) stat -c %u $H/$K/data/yetmis; ok "with what stands in them" yetmis cat $H/$K/data/yetmis; ok "the program in it can read them" yetmis ask $K '/read?p=/data/yetmis'
rm -f "${H:?}/${K:?}/data/yetmis"; ok "one file of another user" Done. g restore kutu latest --yes --path sites/$K/data/yetmis; ok "it is his again" "$((F + 69)) kutu" eval "echo \$(stat -c %u $H/$K/data/yetmis; stat -c %U $H/$K/data/a)"
ok "the account goes" "" g accounts remove $U --yes; ok "all of it" 0 eval "ls -d /home/kutu 2>/dev/null | wc -l"
ok "and comes back whole" Done. g restore kutu latest --yes; N=$(number $K); I=$G/gockpit-kutu.slice/gockpit-site-$N.service; F=$(awk -F: '$1=="kutu" && $2>=1879048192{print $2}' /etc/subuid)
late "its container runs" "version 2" page $K; ok "a file of the customer" kalir ask $K '/read?p=/data/a'; ok "a file of another user, by its number here" $((F + 69)) stat -c %u $H/$K/data/yetmis; ok "and in the other site" $((F + 999)) stat -c %u $H/b.lab.test/veri/a
late "the one with a private registry too" "version 2" page gizli.lab.test

part doctor
systemctl stop gockpit-site-$N.service; mv $H/$K/.home/.cache/crate /home/kutu/eski-imaj
ok "it sees that the site is off" "does not run" g doctor $K; ok repair "" g doctor $K --repair; late "the image is back" "version 2" page $K

part "another name, another kind"
ok rename "" g sites set $K --domain yeni.lab.test; K=yeni.lab.test; late "with the new name" "version 2 for $K" page $K; ok "and its files" kalir ask $K '/read?p=/data/a'
ok "to plain files" "" g api POST /sites/$N '{"kind":"static"}'; late "plain files" 0 eval "page $K | grep -c version"; late "its images are gone" 0 eval "find $H -maxdepth 5 -path '*kap.lab.test/.home/.cache/crate' | wc -l"; bad "no unit" systemctl is-active -q gockpit-site-$N.service
ok "and to a container again" Done. g sites set $K --image $R:1 --mount data:/data; late "is there" "version 2" page $K

if [ -n "$REAL" ]; then
	part "an image of others"
	ok nginx Done. g sites add ornek.lab.test --image nginx:1.29-alpine --mount sayfa:/usr/share/nginx/html --user $U
	echo "<h1>merhaba kutu</h1>" > $H/ornek.lab.test/sayfa/index.html; chown kutu: $H/ornek.lab.test/sayfa/index.html; late "nginx answers" "merhaba kutu" page ornek.lab.test; ok "a long name" docker.io/library/nginx:1.29-alpine g sites show ornek.lab.test
fi

part memory
sleep 3
for q in $(cat $G/gockpit-kutu.slice/gockpit-site-$(number $K).service/cgroup.procs $G/gockpit-komsu.slice/gockpit-site-$(number komsu.lab.test).service/cgroup.procs); do echo "     $(cat /proc/$q/comm) $(awk '/^Rss/{r=$2}/^Pss:/{p=$2}END{printf "rss %.1f MB, pss %.1f MB", r/1024, p/1024}' /proc/$q/smaps_rollup)"; done

part "gone for good"
for s in b.lab.test gizli.lab.test $K; do ok "remove $s" "" g sites remove $s --yes --files; done; [ -n "$REAL" ] && ok "remove nginx" "" g sites remove ornek.lab.test --yes --files
ok "nothing is left" 0 eval "find $H -mindepth 1 -maxdepth 1 | wc -l"; ok "no program runs" 0 eval "pgrep -u kutu -c"
for a in kutu komsu; do ok "remove $a" "" g accounts remove $a@lab.test --yes; done
ok "the numbers are free again" 0 eval "cat /etc/subuid /etc/subgid | awk -F: '\$2>=1879048192' | wc -l"; ok "no files" 0 eval "ls -d /home/kutu /home/komsu 2>/dev/null | wc -l"
pkill -x crate-registry
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; cut -c1-300 $fails; exit 1; }; echo "all good, $(( $(date +%s) - T )) s"
