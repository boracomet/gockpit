#!/bin/bash
# team.sh: other people work in an account, one customer gets more than the package, a package leaves parts out, and a
# reseller has a name, a logo and a colour. All of it on a real server: what is closed on the page has to be closed below it too.
. "$(dirname "$0")/lib.sh"; L=/tmp/team.log; W=Uzun-Parola-2026x; O=/tmp/team.out; B=https://127.0.0.1:8443
ready
is() { [ "$2" = "$3" ] && echo "ok   $1" || no "$1: want '$2', got '$(head -c 300 <<<"$3")'"; }
has() { grep -qF -- "$2" $O && echo "ok   $1" || no "$1: want '$2', got: $(sed 's/<[^>]*>//g' $O | tr -s ' \n' ' ' | head -c 400)"; }
hasnt() { ! grep -qF -- "$2" $O && echo "ok   $1" || no "$1: '$2' is there"; }
# enter NAME E-MAIL: signs in with a browser of its own. q NAME METHOD ADDRESS [JSON]: what the panel answers
enter() { rm -f /tmp/team.$1; curl -sk -m 25 -c /tmp/team.$1 -o $O -w '%{http_code}' -H 'Accept: application/json' -H 'Content-Type: application/json' -d "{\"email\":\"$2\",\"password\":\"$W\"}" $B/login; }
q() { local n=$1 m=$2 p=$3; shift 3; curl -sk -m 60 -b /tmp/team.$n -c /tmp/team.$n -o $O -w '%{http_code}' -X "$m" -H 'Accept: application/json' -H 'Content-Type: application/json' ${1:+-d "$1"} "$B$p"; }
html() { curl -sk -m 25 -b /tmp/team.$1 -H 'Accept: text/html' -o $O -w '%{http_code}' "$B$2"; }
# work NAME ADDRESS JSON: starts something in the background and waits for its log
work() { local s n; s=$(q "$1" POST "$2" "$3"); n=$(grep -o '"task":[0-9]*' $O | grep -o '[0-9]*'); [ -n "$n" ] || { echo "$s $(cat $O)"; return; }; for _ in $(seq 40); do q "$1" GET /tasks/$n >/dev/null; grep -q '"state":"running"' $O || break; sleep 0.5; done; cat $O; }
site() { g sites --json | tr -d ' \n' | grep -o "\"id\":[0-9]*,\"account\":\"[a-z]*\",\"domain\":\"$1\"" | grep -o '[0-9]*' | head -1; }

# A clean start: the script can run twice
g accounts remove ekip@lab.test --yes >/dev/null 2>&1; g accounts remove takimbayi@lab.test --yes >/dev/null 2>&1
for p in Takim Baska; do g plans remove $p --yes >/dev/null 2>&1; done
g plans add Takim --domains 3 --disk 1G --databases 3 --ftp 2 --shell on >$L 2>&1 || no "a package: $(cat $L)"
g accounts add ekip@lab.test --role customer --name Ekip --account ekip --plan Takim >$L 2>&1 || no "an account: $(cat $L)"
g password ekip@lab.test --password $W >/dev/null
for s in "bir.lab.test --php 8.3" "iki.lab.test --php 8.3"; do g sites add $s --user ekip@lab.test >$L 2>&1 || no "$s: $(tail -c 300 $L)"; done
ONE=$(site bir.lab.test); TWO=$(site iki.lab.test); H=/home/ekip/sites
echo gizli-iki > $H/iki.lab.test/public/gizli.txt; chown ekip: $H/iki.lab.test/public/gizli.txt
g software | grep -q 'mariadb .*ready' || g software install mariadb >$L 2>&1 || no "mariadb: $(tail -c 300 $L)"

echo "== a team"
ok "one person for one website" yazar@lab.test g team add yazar@lab.test --parts sites,files,terminal,cron,databases,stats --sites bir.lab.test --password $W --as ekip@lab.test
ok "one that only looks" "" g team add bakan@lab.test --may look --password $W --as ekip@lab.test
ok "one for everything" "" g team add ortak@lab.test --may all --password $W --as ekip@lab.test
for u in yazar bakan ortak; do is "$u signs in" 200 "$(enter $u $u@lab.test)"; done
is "sees the website" 200 "$(q yazar GET /sites)"; has "its name" bir.lab.test; hasnt "and not the other one" iki.lab.test
for p in /sites/$TWO /sites/$TWO/settings "/files?path=sites/iki.lab.test" "/files/get?path=sites/iki.lab.test/public/gizli.txt" "/files/get?path=sites/bir.lab.test/../iki.lab.test/public/gizli.txt"; do q yazar GET "$p" >/dev/null; hasnt "$p shows nothing" gizli; done
ln -sfn $H/iki.lab.test $H/bir.lab.test/public/yan; chown -h ekip: $H/bir.lab.test/public/yan
q yazar GET "/files/get?path=sites/bir.lab.test/public/yan/public/gizli.txt" >/dev/null; hasnt "not over a link either" gizli-iki; rm $H/bir.lab.test/public/yan
work yazar /sites/$ONE/run '{"command":"id -un; pwd"}' > $O; has "runs a command" ekip
work yazar /sites/$ONE/run "{\"command\":\"cat $H/iki.lab.test/public/gizli.txt ../iki.lab.test/public/gizli.txt; ls $H\"}" > $O; hasnt "which does not read the other website" gizli-iki
# A program of the other website runs as the same Linux user. What it sees must not be a way in.
IKI=$(systemctl show -p MainPID --value gockpit-site-$TWO); [ "${IKI:-0}" -gt 0 ] && grep -q gizli-iki /proc/$IKI/root$H/iki.lab.test/public/gizli.txt && echo "ok   a program of the other website runs" || no "no program of the other website to try it with"
cat > $H/bir.lab.test/ara.sh <<E
echo tried; for p in $IKI \$(ls /proc | grep '^[0-9]'); do cat /proc/\$p/root$H/iki.lab.test/public/gizli.txt; done 2>/dev/null
E
chown ekip: $H/bir.lab.test/ara.sh; work yazar /sites/$ONE/run '{"command":"sh ../bir.lab.test/ara.sh || sh ara.sh"}' > $O; has "it is looked for" tried; hasnt "and not found over the other program" gizli-iki
is "makes a job" 200 "$(q yazar POST /cron "{\"site\":$ONE,\"when\":\"* * * * *\",\"command\":\"cat $H/iki.lab.test/public/gizli.txt > $H/bir.lab.test/public/alinan.txt; echo is-calisti >> $H/bir.lab.test/public/alinan.txt\"}")"
is "but not for the other website" 422 "$(q yazar POST /cron "{\"site\":$TWO,\"when\":\"* * * * *\",\"command\":\"true\"}")"
for p in /team /access /cloudflare /customers /servers /settings /plans /signin; do is "$p is closed" 403 "$(q yazar GET $p)"; done
is "makes no website" 403 "$(q yazar POST /sites '{"domain":"uc.lab.test","kind":"static"}')"
is "and deletes none" 403 "$(q yazar POST /sites/$ONE/remove '{"confirm":"bir.lab.test"}')"; [ -d $H/bir.lab.test ] || no "the website is gone"
is "looking: sees a website" 200 "$(q bakan GET /sites/$TWO)"; is "looking: changes nothing" 403 "$(q bakan POST /sites/$TWO/do/restart)"; is "looking: writes no file" 403 "$(q bakan POST /files/mkdir '{"path":"sites/iki.lab.test/public/neu"}')"
is "everything: makes a database" 200 "$(q ortak POST /databases '{"name":"ortak"}')"; ok "it is there" ekip_ortak g databases --as ekip@lab.test
is "everything: not the team" 403 "$(q ortak POST /team '{"email":"x@lab.test","role":"all"}')"
ok "the activity names them" "" sh -c 'gockpit api GET /activity --as ekip@lab.test | grep -q ortak'
q yazar GET /activity >/dev/null; hasnt "the activity of others stays out of sight" ekip_ortak
g accounts pause ekip@lab.test >/dev/null; for u in yazar ortak; do is "the account is paused, $u is out" 401 "$(q $u GET /sites)"; [ "$(enter $u $u@lab.test)" = 200 ] && no "$u signs in to a paused account" || echo "ok   $u cannot sign in"; done
g accounts resume ekip@lab.test >/dev/null; for u in yazar bakan ortak; do is "$u is in again" 200 "$(enter $u $u@lab.test)"; done
g team set bakan@lab.test --may mail --look off --as ekip@lab.test >/dev/null; is "a new role counts at once" 403 "$(q bakan GET /databases)"
g team remove ortak@lab.test --yes --as ekip@lab.test >/dev/null; is "who is taken off is out at once" 401 "$(q ortak GET /sites)"; [ "$(enter ortak ortak@lab.test)" = 200 ] && no "still signs in" || echo "ok   and stays out"
for _ in $(seq 90); do grep -qs is-calisti $H/bir.lab.test/public/alinan.txt && break; sleep 1; done; cat $H/bir.lab.test/public/alinan.txt > $O 2>/dev/null; has "the job ran" is-calisti; hasnt "and did not read the other website either" gizli-iki

echo "== more than the package"
quota() { repquota -a 2>/dev/null | awk '$1=="ekip"{print $5}'; }
max() { cat /sys/fs/cgroup/gockpit.slice/*ekip*/memory.max 2>/dev/null | head -1; }
RAM=$(max); Q=$(quota)
ok "gives more" "" g accounts more ekip@lab.test --ram 512M --disk 5G --domains 1
ok "it is marked" "Takim (Websites +1" g accounts
[ -n "$RAM" ] && is "the server gives more memory" $((RAM + 536870912)) "$(max)" || echo "ok   (no memory limit to read here)"
[ -n "$Q" ] && [ "$Q" != 0 ] && is "and more disk space" $((Q + 5242880)) "$(quota)" || echo "ok   (no disk limit in this container)"
g plans set Takim --ram 2G >/dev/null; [ -n "$RAM" ] && late "a larger package keeps it on top" $((2147483648 + 536870912)) max
g accounts more ekip@lab.test --ram 0 --disk 0 --domains 0 >/dev/null; [ -n "$RAM" ] && late "taken back" 2147483648 max

echo "== a package without parts"
rm -f /run/nologin /etc/nologin # a container never says that it has started
if sshd -T 2>/dev/null | grep -qi persourcepenalties; then printf 'PerSourcePenalties no\n' > /etc/ssh/sshd_config.d/00-lab.conf; systemctl reload ssh; fi # the checks below knock often
[ -f /root/team-key ] || ssh-keygen -q -t ed25519 -N '' -f /root/team-key
is "the owner signs in" 200 "$(enter sahip ekip@lab.test)"
is "adds a key" 200 "$(q sahip POST /access/keys "{\"name\":\"lab\",\"key\":\"$(cat /root/team-key.pub)\"}")"
key() { echo ls | sftp -q -b - -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i /root/team-key ekip@127.0.0.1 2>&1; }
late "SFTP works" sites key
g software | grep -q 'ftp .*ready' || g software install ftp >$L 2>&1 || no "ftp: $(tail -c 300 $L)"
is "an FTP account" 200 "$(q sahip POST /access/ftp "{\"name\":\"tasiyici\",\"password\":\"$W\",\"path\":\"sites/bir.lab.test\"}")"
ftp() { curl -s -k -m 15 --ssl -u "ekip-tasiyici:$W" ftp://127.0.0.1/ 2>&1; echo "exit $?"; }
late "FTP works" public ftp
ok "the package loses parts" "" g plans set Takim --without ssh,ftp,databases,cron,mail
gone() { ! "$@" | grep -q "sites\|public" && echo closed; }
late "SFTP is closed" closed gone key; late "FTP is closed" closed gone ftp
for p in /access /databases /cron /mail; do is "$p is closed for the owner" 403 "$(q sahip GET $p)"; has "it says why" not_in_package; done
is "the page of the owner" 200 "$(html sahip /)"; for p in databases cron mail access; do hasnt "no $p in the menu" "href=\"/$p"; done
bad "the command line" g cron --as ekip@lab.test
is "the team loses it too" 403 "$(q yazar GET /databases)"
ok "databases stay" ekip_ortak mariadb -e 'SHOW DATABASES'
g plans set Takim --with ssh,ftp,databases,cron,mail >/dev/null; late "SFTP is back" sites key; late "FTP is back" public ftp
is "databases are back" 200 "$(q sahip GET /databases)"; has "with what was in them" ekip_ortak

echo "== name, logo and colour"
base64 -d > /root/team-logo.png <<<iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==
printf '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>' > /root/team-logo.svg
g accounts add takimbayi@lab.test --role reseller --name Takimbayi --account takimbayi >$L 2>&1 || no "a reseller: $(cat $L)"
ok "a name and a colour" "" g brand --as takimbayi@lab.test --name "Marka Bir" --colour ffcc00
ok "a logo" "" g brand --as takimbayi@lab.test --logo /root/team-logo.png; bad "an SVG as a logo" g brand --as takimbayi@lab.test --logo /root/team-logo.svg
g accounts add musteri@lab.test --role customer --name Musteri --account musteri --parent takimbayi@lab.test >$L 2>&1 || no "a customer: $(cat $L)"; g password musteri@lab.test --password $W >/dev/null
is "a customer of the reseller" 200 "$(enter musteri musteri@lab.test)"; html musteri / >/dev/null; has "sees the name" "Marka Bir"; has "and the colour" /brand/colour/ffcc00; hasnt "and nothing inside the page" 'style='
P=$(grep -o '/brand/logo?[^"]*' $O | head -1); curl -sk -D /tmp/team.head -o $O "$B$P"; is "the logo is a PNG" "89504e47" "$(head -c 4 $O | od -An -tx1 | tr -d ' ')"; cp /tmp/team.head $O; has "with a fixed type" "image/png"; has "that is not guessed" nosniff
html sahip / >/dev/null; hasnt "others do not see it" "Marka Bir"
curl -sk -o $O "$B/brand/colour/ffcc00"; has "the style sheet" "--fill: light-dark("
ok "a name for the whole panel" "" g brand --name "Bizim Panel"; html sahip / >/dev/null; has "others see that" "Bizim Panel"; curl -sk -o $O $B/login; has "and so does the sign-in page" "Bizim Panel"
g brand --name "" >/dev/null; curl -sk -o $O $B/login; hasnt "and it goes away again" "Bizim Panel"

g team remove yazar@lab.test --yes --as ekip@lab.test >/dev/null; for u in musteri takimbayi ekip; do g accounts remove $u@lab.test --yes >/dev/null 2>&1; done; g plans remove Takim --yes >/dev/null
[ -s $fails ] && { echo; echo "$(wc -l < $fails) wrong"; exit 1; }; echo "all good"
