#!/bin/bash
# version.sh: signed versions of the panel: fetched, checked, installed, and taken back when they do not work. The install script too.
. "$(dirname "$0")/lib.sh"; HERE=$(cd "$(dirname "$0")" && pwd); W=$(mktemp -d); mkdir $W/out; T=http://127.0.0.1:18777; O=/etc/gockpit/release.json
F=gockpit-linux-$(dpkg --print-architecture); case $F in *armhf) exit 1 ;; esac
trap 'kill $OFFER; rm -r "$W"' EXIT
$HERE/release key $W/key >$W/pub; $HERE/release key $W/strange >/dev/null
$HERE/release offer $W/out 127.0.0.1:18777 & OFFER=$!
# offer VERSION [KEY] [safety]: signs the program that lies there
offer() { echo '{"en": "Faster and safer.", "tr": "Daha hızlı ve güvenli."}' | $HERE/release sign $W/${2:-key} $1 $W/out ${3:-}; }

# The script people start on an empty server. The program in its place only says what it was called with.
sed -e "/^KEY$/{" -e "r $W/pub" -e d -e "}" $HERE/install.sh >$W/install.sh
printf '#!/bin/sh\necho "called with: $*"\n' >$W/out/$F; offer 1.0.0
ok "install script" "called with: setup --email a@lab.test" env GOCKPIT_FROM=$T sh $W/install.sh --email a@lab.test
echo '# more' >>$W/out/$F; bad "install script: a program with another sum" env GOCKPIT_FROM=$T sh $W/install.sh
offer 1.0.0 strange; bad "install script: a strange signature" env GOCKPIT_FROM=$T sh $W/install.sh
bad "install script without a key" env GOCKPIT_FROM=$T sh $HERE/install.sh

NOW=$(gockpit version | cut -d' ' -f2); cp /usr/local/bin/gockpit $W/first; PAGE=/servers/1/updates
# On an empty server the panel comes with that script, as it does for people.
if [ ! -f /root/setup.txt ]; then
	cp $W/first $W/out/$F; offer $NOW; rm /usr/local/bin/gockpit
	GOCKPIT_FROM=$T sh $W/install.sh --en --email admin@lab.test --name Bora >/root/setup.txt 2>&1 || { cat /root/setup.txt; exit 1; }
	ok "an empty server got the panel" "Gockpit $NOW" g version; ok "it answers" "Sign in" curl -sk https://127.0.0.1:8443/login
fi
self() { gockpit api GET $PAGE | tr -d ' \n' | grep -o '"self":{.*'; }
[ -s /etc/gockpit/release.json ] || ok "nothing is published yet" "no published version" g updates panel
printf '{"address": "%s", "key": "%s"}' $T "$(sed ':a;N;$!ba;s/\n/\\n/g' $W/pub)" >$O
cp $HERE/next $W/out/$F
offer $NOW; g updates look >/dev/null; ok "the same version is not offered" "newest version" g updates panel
offer 0.0.1; ok "an older version is not offered" "newest version" g updates panel
offer 9.0.0 strange; ok "a strange signature" "signature" g updates panel
offer 9.0.0 key safety; echo x >>$W/out/$F; ok "a changed program" "not the one that was signed" gockpit update --en; ok "the old one still runs" "Gockpit $NOW" g version

# A version that starts and does not answer: the old one comes back with its database.
printf '#!/bin/sh\n[ "$1" = version ] && echo "Gockpit 8.0.0" && exit\nexit 1\n' >$W/out/$F; chmod +x $W/out/$F; offer 8.0.0
g accounts add vor@lab.test --role customer --name Vor >/dev/null
ok "the page has it" "8.0.0 is ready" g updates look; g updates panel >/dev/null
sleep 5; for i in $(seq 90); do self | grep -q '"busy"' || { self | grep -q '"ok"' && break; }; sleep 1; done
ok "a broken version is taken back" '"ok":false' self; ok "the old program is back" "Gockpit $NOW" g version; ok "with its data" vor@lab.test g accounts

cp $HERE/next $W/out/$F; offer 9.0.0 key safety
ok "a safe version is ready" "9.0.0 is ready" g updates look; ok "it is said to be for security" '"safety":true' self
S=$(systemctl show -p MainPID --value nginx); g updates panel >/dev/null; sleep 5
for i in $(seq 90); do g version | grep -q 9.0.0 && self | grep -q '"now":"9.0.0"' && break; sleep 1; done
ok "the new version runs" '"now":"9.0.0"' self; ok "it says how it went" '"ok":true' self; ok "with its data" vor@lab.test g accounts
[ "$S" = "$(systemctl show -p MainPID --value nginx)" ] && echo "ok   the web server did not notice" || no "the web server was restarted"
ok "at night by itself" Saved g updates nights on; ok "it is kept" '"auto":true' self; g updates nights off >/dev/null

# Back to the version this check came with, which knows the same database.
g accounts remove vor@lab.test --yes >/dev/null; rm -f $O; ok "back" "" gockpit update $W/first
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
