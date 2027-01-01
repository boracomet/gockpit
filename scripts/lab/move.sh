#!/bin/bash
# move.sh FIRST SECOND: takes an account from one lab server to another one, while somebody uses its site. FIRST gets the
# panel, SECOND joins it. This runs on your computer, not in a container.
#   scripts/lab/up.sh gklab1 debian:12; scripts/lab/up.sh gklab2 debian:13 --hostname iki.lab
#   scripts/lab/move.sh gklab1 gklab2
one=$1; two=$2; FAILS=$(mktemp); . "$(dirname "$0")/lib.sh"; T=$(date +%s)
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
A() { docker exec -i "$one" "$@"; }
B() { docker exec -i "$two" "$@"; }
g() { A gockpit "$@" --en; }
a() { g "$@" --as ali@lab.test; }
ip() { docker exec "$1" hostname -I | awk '{ print $1 }'; }
IP1=$(ip "$one"); IP2=$(ip "$two")
at() { A curl -sk -m 25 -L --resolve "$2:443:$1" --resolve "$2:80:$1" "https://$2$3"; } # AT ADDRESS NAME PATH
mails() { docker exec "$1" doveadm fetch -u info@evim.test hdr mailbox INBOX 2>/dev/null | grep -c "^Subject: $2"; }
cert() { A sh -c "echo | openssl s_client -connect $1:443 -servername evim.test 2>/dev/null | openssl x509 -noout -fingerprint"; }

part "two servers"
A bash -c '. /root/lab/lib.sh; ready'; for p in mariadb mail dns postgresql ftp; do ok "install $p" Done. g software install $p; done
J=$(g servers add iki | grep -o 'gockpit join .*' | head -1); [ -n "$J" ] || no "there is no command that joins a server"
B sh -c "echo $IP1 panel.lab >> /etc/hosts"; ok join "Done." B sh -c "$J --en"; late joined iki g servers

part "an account with everything"
ok customer Password g accounts add ali@lab.test --role customer --name Ali --account ali
ok dns "" a dns add evim.test; ok mail "Mail is on" a mail add evim.test; ok box "" a mail box info@evim.test --password Kutu-Parola-2026x; ok forward "" a mail forward satis@evim.test info@evim.test
ok site Done. a sites add evim.test --php 8.3; ok node Done. a sites add node.evim.test --node 24; ok cron "" a cron add evim.test "0 5 * * *" "php -v"
ok ftp "" a api POST /access/ftp '{"name":"dosya","password":"Dosya-Parola-2026x","path":"sites"}'
ok db "" a databases add eski --site evim.test --password Veri-Parola-2026x; ok table "" a databases query ali_eski "create table t(n int auto_increment primary key, who varchar(60))"
ok pg "" a databases add peski --engine postgresql; ok pg-row "" a databases query ali_peski "create table t(b text); insert into t values ('armut')"
# A second user that only reads
pgread() { "$1" env PGPASSWORD="$RO" psql -h 127.0.0.1 -U "${3:-ali_rapor}" ali_peski -Atc "$2"; }
RO=$(a databases users add ali_peski rapor --read | sed -n 's/^ *Password:* *//p' | tr -d ' '); ok reader armut pgread A "select b from t"; bad reader-writes pgread A "insert into t values ('x')"
A sh -c 'cat > /home/ali/sites/evim.test/public/tick.php; chown ali: /home/ali/sites/evim.test/public/tick.php' <<'PHP'
<?php $d = new mysqli("localhost", "ali_eski", "Veri-Parola-2026x", "ali_eski");
if (isset($_GET["add"])) { $s = $d->prepare("insert into t(who) values (?)"); $s->execute([$_SERVER["REMOTE_ADDR"]]); file_put_contents("ticks.txt", "x", FILE_APPEND); }
echo "ticks=", $d->query("select count(*) from t")->fetch_row()[0], " files=", strlen(@file_get_contents("ticks.txt")), " me=", $_SERVER["REMOTE_ADDR"], " on=", gethostname();
PHP
late tick ticks=1 at $IP1 evim.test "/tick.php?add=1"
late mail-in "Subject: once" sh -c "docker exec $one sh -c \"printf 'Subject: once\n\nmerhaba\n' | gockpit sendmail -f info@lab.test satis@evim.test; sleep 2; doveadm fetch -u info@evim.test hdr mailbox INBOX\""
A bash /root/lab/notes.sh fill
K=$(A dig +short @127.0.0.1 TXT panel._domainkey.evim.test); C=$(cert $IP1)

part "the move"
B useradd ali; bad name-taken g accounts move ali@lab.test iki; B userdel ali
bad customer-moves a accounts move ali@lab.test iki; bad same-server g accounts move ali@lab.test panel.lab
# Somebody uses the site all the time. What the site said yes to must be there afterwards.
W=$(mktemp -d); (n=0; while [ ! -e "$W/stop" ]; do n=$((n + 1)); s=$(date +%s); o=$(at $IP1 evim.test "/tick.php?add=$n"); grep -q ticks= <<<"$o" && echo "$s yes $o" || echo "$s no $(head -c 80 <<<"$o" | tr '\n' ' ')"; sleep 0.3; done > "$W/seen") & U=$!
# And a phone writes into the calendar.
A test -e /opt/gockpit/dav/now && { (n=0; while [ ! -e "$W/stop" ]; do n=$((n + 1)); A bash /root/lab/notes.sh event "p$n" | grep -q '^20[14]' && echo "p$n"; sleep 1; done > "$W/phone") & V=$!; }
ok move Done. g accounts move ali@lab.test iki; g tasks | head -3
sleep 3; touch "$W/stop"; wait $U $V
yes=$(grep -c " yes " "$W/seen"); gone=$(grep " no " "$W/seen" | awk 'NR == 1 { a = $1 } { b = $1 } END { print b - a + 0 }')
now=$(at $IP2 evim.test /tick.php); echo "     $yes visits went through, the site was away for about $gone s, now: $now"
[ "$(grep -o 'ticks=[0-9]*' <<<"$now")" = "ticks=$((yes + 1))" ] && echo "ok   nothing-lost" || no "visits: $((yes + 1)), $now"
[ "$gone" -le 60 ] || no "the site was away for $gone s"
grep -q "on=iki" "$W/seen" && echo "ok   passed-on" || no "the old server does not pass visitors on"
[ -s "$W/phone" ] && { lost=; for n in $(cat "$W/phone"); do B bash /root/lab/notes.sh has $n | grep -q "SUMMARY:$n" || lost="$lost $n"; done; [ -z "$lost" ] && echo "ok   calendar-whole ($(wc -l < "$W/phone" | tr -d ' ') events)" || no "events that were written are lost:$lost"; }
rm -r "$W"

part "on the new server"
ok direct on=iki at $IP2 evim.test /tick.php; ok through on=iki at $IP1 evim.test /tick.php; ok visitor "me=$IP1" at $IP1 evim.test /tick.php; late node node at $IP2 node.evim.test /
ok reader-there armut pgread B "select b from t"; bad reader-there-writes pgread B "insert into t values ('x')"; ok reader-listed "only read" g databases users ali_peski
ok pg-there armut g databases query ali_peski "select * from t"; [ "$(cert $IP2)" = "$C" ] && echo "ok   same-certificate" || no "another certificate"
ok login "auth succeeded" B doveadm auth test info@evim.test Kutu-Parola-2026x; [ "$(mails "$two" once)" = 1 ] && echo "ok   mail-there" || no "$(mails "$two" once) mails instead of 1"
B bash /root/lab/notes.sh look there; [ -z "$V" ] || { ok old-door 20 A bash /root/lab/notes.sh event gec; ok old-door-leads SUMMARY:gec B bash /root/lab/notes.sh has gec; }
ok old-list "gec@else.test" A sh -c "echo '{\"address\":\"haber@evim.test\",\"add\":[\"gec@else.test\"],\"remove\":[\"bir@else.test\"]}' | runuser -u gockpit-lists -- gockpit list-people"
for s in $IP1 $IP2; do ok "dns at $s" $IP2 A dig +short @$s evim.test A; [ "$(A dig +short @$s TXT panel._domainkey.evim.test)" = "$K" ] || no "another key signs mail at $s"; done
ok cron-there "php -v" B sh -c "cat /etc/gockpit/state/cron/*"; bad cron-gone A sh -c 'grep "php -v" /etc/gockpit/state/cron/*'; late ftp-there evim.test A curl -sk --ssl-reqd -u ali-dosya:Dosya-Parola-2026x "ftp://$IP2/"
A sh -c "printf 'Subject: late\n\nmerhaba\n' | gockpit sendmail -f info@lab.test info@evim.test"
for _ in $(seq 40); do [ "$(mails "$two" late)" = 1 ] && break; sleep 10; done; [ "$(mails "$two" late)" = 1 ] && echo "ok   late-mail" || no "mail that reached the old server did not follow"
L=$(B cat /var/lib/gockpit-lists/evim.test/haber/members.json); grep -q gec@else.test <<<"$L" && ! grep -q bir@else.test <<<"$L" && echo "ok   late-people" || no "who joined or left at the old server did not follow: $L"
ok backups-there "" g backups ali; ok backup-there Done. g backup ali; bad twice g accounts move ali@lab.test panel.lab; ok old-listed ali@lab.test g accounts old

part "the old copy goes"
ok old-out "" g accounts old remove ali@lab.test --yes; bad old-user A id ali; bad old-home A test -e /home/ali; bad old-mail A test -e /var/vmail/evim.test
[ -z "$(A mariadb -Ne "show databases like 'ali%'")" ] || no "databases are left on the old server"; [ -z "$(A dig +short @127.0.0.1 evim.test A)" ] || no "the old server still answers for the name"
ok still-there on=iki at $IP2 evim.test /tick.php; [ "$(mails "$two" once)" = 1 ] || no "mail is gone"

part "and back"
ok back Done. g accounts move ali@lab.test panel.lab; ok back-page on=panel at $IP1 evim.test /tick.php; ok back-through on=panel at $IP2 evim.test /tick.php; [ "$(mails "$one" once)" = 1 ] || no "mail did not come back"
A bash /root/lab/notes.sh look home

part "the administrator moves, the way to the panel of a reseller does not"
S='{"id":1099511627780,"account":"NAME","domain":"giris.bayi.test","kind":"static","redirects":[{"from":"/*","to":"https://panel.lab:8443/*","code":302}]}'
N=$(g accounts --json | tr -d ' \n' | grep -o '"email":"admin@lab.test".*' | grep -o '"account":"[^"]*"' | head -1 | cut -d'"' -f4)
post() { A curl -sk -m 25 -o /dev/null -w '%{redirect_url}' --resolve "giris.bayi.test:443:$IP1" https://giris.bayi.test/login; }
ok boss-site Done. g sites add patron.test --static; A sh -c "echo patron > /home/$N/sites/patron.test/public/index.html"
A curl -sN --unix-socket /run/gockpit/engine.sock -H 'Content-Type: application/json' -d "${S/NAME/$N}" http://e/v1/site.apply >/dev/null; late post https://panel.lab:8443/login post
ok boss-moves Done. g accounts move admin@lab.test iki; ok boss-there patron at $IP2 patron.test /; ok post-stays https://panel.lab:8443/login post; bad post-moved B test -e "/home/$N/sites/giris.bayi.test"
ok boss-out "" g accounts old remove admin@lab.test --yes; ok post-still https://panel.lab:8443/login post; ok only-post giris.bayi.test A sh -c "ls -x /home/$N/sites"; bad boss-left A test -e "/home/$N/sites/patron.test"
[ "$(A sh -c "ls /home/$N/sites | wc -l; chage -l $N | grep -c 'Account expires.*1970'" | tr -d ' \n')" = 11 ] && echo "ok   nobody-signs-in" || no "the rest of the account is open or not empty"
ok boss-back Done. g accounts move admin@lab.test panel.lab; ok boss-page patron at $IP1 patron.test /; ok post-again https://panel.lab:8443/login post; ok boss-old "" g accounts old remove admin@lab.test --yes; bad boss-gone B id "$N"
part done
if [ -s "$fails" ]; then echo; echo "$(wc -l < "$fails") not as it should be:"; cat "$fails"; A journalctl -u gockpit -u gockpit-engine -n 40 --no-pager; B journalctl -u gockpit-engine -n 40 --no-pager; rm "$fails"; exit 1; fi; rm "$fails"
