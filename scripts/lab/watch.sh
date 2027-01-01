#!/bin/bash
# watch.sh: things break on a real server. Does the panel see it, say it, and repair it? Messages go to a small receiver
# on an address of this container that looks like one on the internet.
. "$(dirname "$0")/lib.sh"; H=/home/ali/sites; L=/tmp/watch.log; R=/root/received
ready
if ! g sites | grep -q node.lab.test; then
	g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null
	for s in "php.lab.test --php 8.3" "st.lab.test --static" "node.lab.test --node 24"; do g sites | grep -q "^${s%% *} " || g sites add $s --user ali@lab.test >$L 2>&1 || no "$s: $(tail -c 300 $L)"; done
fi
g accounts | grep -q veli@ || g accounts add veli@lab.test --role customer --name Veli --account veli >/dev/null
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 300 $L)"; }
one "nginx in front" g web nginx # the checks before this one may have left another
now() { local o; o=$(g watch now "$1" 2>&1); case $o in *minute*|*seconds*) no "too many looks: $o";; esac; g watch "$1"; }
unit() { echo "gockpit-site-$(g sites --json | tr -d ' \n' | grep -o "\"id\":[0-9]*,\"account\":\"[a-z]*\",\"domain\":\"$1\"" | grep -o '[0-9]*' | head -1).service"; }
# long NAME TEXT SECONDS COMMAND...: like late, with more patience
long() { local n=$1 w=$2 most=$3 o begin=$SECONDS; shift 3; while [ $((SECONDS - begin)) -le "$most" ]; do o=$("$@" 2>&1); grep -qF -- "$w" <<<"$o" && { echo "ok   $n (after $((SECONDS - begin)) s)"; return; }; sleep 1; done; no "$n: want '$w', got: $(tail -c 400 <<<"$o")"; }
P=$(unit php.lab.test); [ "$P" != gockpit-site-.service ] || no "the unit of the site is not found"

# The receiver, with a certificate this server trusts
NODE=/opt/gockpit/node/24/bin/node
ip addr add 198.51.100.7/32 dev lo 2>/dev/null
grep -q hook.lab.test /etc/hosts || printf '198.51.100.7 hook.lab.test\n127.0.0.1 inner.lab.test\n10.9.8.7 far.lab.test\n' >> /etc/hosts
mkdir -p $R; cd $R || exit 1; : > got
[ -f ca.crt ] || { openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.crt -days 30 -subj /CN=lab-ca 2>/dev/null; openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout k.pem -out r.csr -subj /CN=hook.lab.test 2>/dev/null; openssl x509 -req -in r.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 30 -extfile <(echo subjectAltName=DNS:hook.lab.test,DNS:inner.lab.test,DNS:far.lab.test) -out c.pem 2>/dev/null; cp ca.crt /usr/local/share/ca-certificates/lab.crt; update-ca-certificates >/dev/null 2>&1; }
cat > r.js <<'JS'
const fs = require("fs"), c = require("crypto")
let fail = 0
require("https").createServer({ key: fs.readFileSync("k.pem"), cert: fs.readFileSync("c.pem") }, (q, s) => {
	let b = ""
	q.on("data", d => b += d).on("end", () => {
		const m = /^t=(\d+),v1=([0-9a-f]{64})$/.exec(q.headers["x-gockpit-signature"] ?? "")
		const good = m && fs.existsSync("secret") && c.createHmac("sha256", fs.readFileSync("secret", "utf8").trim()).update(m[1] + "." + b).digest("hex") === m[2] && Math.abs(Date.now() / 1000 - m[1]) < 60
		fs.appendFileSync("got", `${q.url} ${good ? "signed" : "UNSIGNED"} ${b}\n`)
		if (q.url === "/on") { s.writeHead(302, { Location: "/arrived" }); return s.end() }
		if (q.url === "/later" && fail++ < 1) { s.writeHead(503); return s.end() }
		s.end("ok")
	})
}).listen(8099, "0.0.0.0")
JS
pkill -f "$R/r.js"; (setsid "$NODE" $R/r.js >$R/log 2>&1 &)
systemctl restart gockpit; for i in $(seq 30); do g status >/dev/null 2>&1 && break; sleep 1; done # it reads the trusted certificates once
heard() { grep -c -- "$1" $R/got; }

echo "== places"
g notices remove kapi --as ali@lab.test >/dev/null 2>&1; g notices remove sunucu >/dev/null 2>&1
for a in https://127.0.0.1:8099/x https://10.1.2.3/x 'https://[::1]/x' https://169.254.169.254/latest http://hook.lab.test/x https://hook.lab.test:22/x https://localhost:8099/x; do bad "the address $a" g notices add address --url "$a" --as ali@lab.test; done
one "a place of the customer" g notices add address --url https://hook.lab.test:8099/ali --name kapi --for site,service --as ali@lab.test
grep -o 'Secret.*: .*' $L | sed 's/.*: //' > secret; [ "$(wc -c < secret)" -gt 20 ] || no "no secret was shown: $(cat $L)"
ok "a try arrives" "Sent" g notices try kapi --as ali@lab.test; ok "it is signed" "/ali signed" cat got
ok "the secret is not shown again" 0 grep -c "$(cat secret)" <(g notices --as ali@lab.test --json)
bad "another customer uses it" g notices try kapi --as veli@lab.test
for n in inner far; do one "$n" g notices add address --url https://$n.lab.test:8099/$n --name $n --as ali@lab.test; ok "a name that leads inside: $n" "private network" g notices try $n --as ali@lab.test; one "$n" g notices remove $n --as ali@lab.test; done
ok "nothing came there" 0 heard '^/inner\|^/far'
one "on" g notices add address --url https://hook.lab.test:8099/on --name on --as ali@lab.test; bad "a redirect" g notices try on --as ali@lab.test; ok "it was not followed" 0 heard '^/arrived'; one "on" g notices remove on --as ali@lab.test
S=$(cat secret); one "a place of the administrator" g notices add address --url https://hook.lab.test:8099/boss --name sunucu --for service,disk --others on

echo "== a site stops"
echo '<?php echo "burada";' > $H/php.lab.test/public/index.php; chown ali: $H/php.lab.test/public/index.php
one "word" g watch php.lab.test --word burada --every 15
now php.lab.test >/dev/null; ok "it is up" online now php.lab.test
systemctl stop $P; now php.lab.test >/dev/null
ok "one bad look says nothing" online g watch php.lab.test
ok "two do" "down" now php.lab.test
long "the owner hears of it" '"state":"down"' 90 grep '^/ali signed' got
ok "the doctor finds it" "program does not run" g doctor php.lab.test
bad "another customer asks the doctor" g doctor php.lab.test --as veli@lab.test
bad "a customer asks about the server" g doctor --as ali@lab.test
ok "the customer repairs it" "Done" g doctor php.lab.test --repair --as ali@lab.test
late "the site answers" burada page php.lab.test
now php.lab.test >/dev/null; ok "it is up again" online now php.lab.test
long "the owner hears that too" '"state":"back"' 90 grep '^/ali signed' got
ok "the outage is written down" "away" g watch php.lab.test
[ "$(heard '"kind":"site"')" = 2 ] && echo "ok   two messages, not more" || no "$(heard '"kind":"site"') messages about the site"
echo '<?php echo "Fatal error";' > $H/php.lab.test/public/index.php; sleep 3 # PHP looks at its files every two seconds
now php.lab.test >/dev/null; ok "the word is missing" "wrong answer" now php.lab.test
echo '<?php echo "burada";' > $H/php.lab.test/public/index.php; sleep 3; now php.lab.test >/dev/null; now php.lab.test >/dev/null
one "countries" g sites gate php.lab.test --only TR; sleep 2; now php.lab.test >/dev/null; ok "a lock on countries does not keep the look out" online now php.lab.test
one "one address" g sites rule php.lab.test block; sleep 2; ok "the rule holds" 403 code php.lab.test /; now php.lab.test >/dev/null; ok "a site closed by its rules is not called broken" online now php.lab.test; ok "nor by the doctor" 0 grep -c "answers with error" <(g doctor php.lab.test)
one "open" g sites rule php.lab.test remove 1; one "open" g sites gate php.lab.test --open; late "open again" burada page php.lab.test
IP=$(hostname -I | cut -d' ' -f1); grep -q ' php.lab.test' /etc/hosts || echo "$IP php.lab.test" >> /etc/hosts; grep -q ' st.lab.test' /etc/hosts || echo "93.184.215.14 st.lab.test" >> /etc/hosts
sleep 6 # programs keep that file for a few seconds
now php.lab.test >/dev/null; ok "from outside by name" '"outside": "up"' g watch php.lab.test --json
now st.lab.test >/dev/null; ok "a name that leads elsewhere is not asked" '"outside": "elsewhere"' g watch st.lab.test --json
ID=$(g sites show php.lab.test --json | sed -n 's/^  "id": \([0-9]*\).*/\1/p' | head -1)
hits() { curl -s --unix-socket /run/gockpit/engine.sock http://engine/v1/site.traffic -d '{}' | tr '{' '\n' | grep "\"site\":$ID," | grep -o '"hits":[0-9]*' | tail -1; }
A=$(hits); now php.lab.test >/dev/null; ok "the looks are no traffic" "$A" hits; page php.lab.test >/dev/null; [ "$(hits)" != "$A" ] || no "a visit is no traffic either: $A"
bad "a page outside the site" g watch st.lab.test --path 'x@10.0.0.1/'
bad "every second minute" g watch st.lab.test --every 2
one "every minute" g watch st.lab.test --every 1; B=$(g watch st.lab.test --json | grep '"seen"'); long "it looks by itself" yes 100 eval "[ \"\$(gockpit watch st.lab.test --json | grep '\"seen\"')\" != '$B' ] && echo yes"; one "back" g watch st.lab.test --every 15

echo "== files"
D=$H/php.lab.test/public; mkdir -p $D/bilder; echo x > $D/bilder/a.css; ln -sf /etc/shadow $D/link; echo secret > $D/zwei; ln -f $D/zwei /root/zwei; chown -Rh root:root $D; chmod 600 $D/index.php $D/bilder/a.css; chmod 700 $D/bilder; W=$(stat -c %U%a /etc/shadow)
ok "a style is broken" "" test "$(page php.lab.test /bilder/a.css)" != x # the start page may go on for a while, PHP keeps programs in memory
ok "the doctor sees the owner" "belong to somebody else" g doctor php.lab.test
ok "also on the page for all" "belong to somebody else" g doctor
one "repair" g doctor php.lab.test --repair
late "the site is back" burada page php.lab.test; ok "a style can be read" "" test "$(page php.lab.test /bilder/a.css)" = x
ok "they are the customer's again" "ali ali ali" echo $(stat -c %U $D $D/index.php $D/bilder/a.css)
ok "a link was not followed" "$W" stat -c %U%a /etc/shadow
ok "a file with two names was left alone" root stat -c %U /root/zwei; rm -f $D/link $D/zwei /root/zwei
chmod 700 $D/bilder; ok "closed folders are only mentioned" "some files cannot be read" g doctor php.lab.test; one "repair" g doctor php.lab.test --repair; ok "and not opened without asking" 700 stat -c %a $D/bilder; N=$(g doctor php.lab.test | grep -o 'site:[0-9]*:rights'); one "chosen" g doctor php.lab.test --only $N; ok "only when chosen" 705 stat -c %a $D/bilder
mv $H/st.lab.test /root/st; ok "the folder is gone" "folder is gone" g doctor st.lab.test; one "repair" g doctor st.lab.test --repair; ok "it is there again" ali stat -c %U $H/st.lab.test/public; rm -rf $H/st.lab.test; mv /root/st $H/st.lab.test

echo "== the web server"
C=/etc/nginx/conf.d/gockpit.conf; one "in order before" g doctor --only web; cp $C /root/keep; echo 'kaputt {' >> $C
ok "broken settings" "settings of the web server are broken" g doctor; ok "the sites go on" 200 code php.lab.test /
one "repair" g doctor --only web; ok "they are in order" "in order" g doctor; ok "as they were" "" cmp $C /root/keep; one "nginx takes them" nginx -t
echo 'kaputt;' > /etc/nginx/conf.d/zz-other.conf; bad "a mistake of somebody else" g doctor --only web; ok "its file is named" "zz-other.conf" g doctor; ok "it stays" "kaputt" cat /etc/nginx/conf.d/zz-other.conf; ok "the sites still go on" 200 code php.lab.test /; rm /etc/nginx/conf.d/zz-other.conf
long "systemd knows what to do after a crash" "Restart=on-failure" 60 systemctl show -p Restart nginx
A=$(heard '^/boss signed'); systemctl kill -s KILL nginx; long "killed, it comes back" active 30 systemctl is-active nginx; late "and answers" burada page php.lab.test
long "the administrator hears of it" yes 150 eval "[ \$(grep -c '^/boss' got) -gt $A ] && grep '^/boss' got | tail -1 | grep -q '\"kind\":\"service\"' && echo yes"
ok "the customer does not" 0 heard '^/ali.*"kind":"service"'
sleep 125 # the watchdog wants to see it answer first
pkill -STOP nginx; echo "     nginx hangs"; long "hanging, it is started again" burada 420 page php.lab.test
ok "the doctor tells" "did not answer" g doctor

echo "== services"
one "redis" g software install redis; late "it runs" active systemctl is-active redis-server
one "stop" g api POST /servers/1/services/redis-server/stop; sleep 65; ok "what somebody stopped stays so" inactive systemctl is-active redis-server; ok "the doctor knows" "off, as you wanted" g doctor
one "all repairs" g doctor --repair; ok "also after a repair" inactive systemctl is-active redis-server
one "start" g api POST /servers/1/services/redis-server/start; systemctl stop redis-server; ok "stopped by somebody else" "Redis does not run" g doctor; one "repair" g doctor --only service:redis-server; ok "started" active systemctl is-active redis-server
systemctl stop nginx; printf '[Service]\nExecStart=%s -e "require(\\"http\\").createServer((q,s)=>s.end(\\"fremd\\")).listen(80)"\n[Install]\nWantedBy=multi-user.target\n' "$NODE" > /etc/systemd/system/fremd.service; systemctl daemon-reload; systemctl enable -q --now fremd; sleep 1
ok "somebody else has port 80" "Port 80 belongs to" g doctor; g doctor --repair >/dev/null 2>&1; ok "it is not stopped without asking" active systemctl is-active fremd
one "chosen" g doctor --only port:80; ok "stopped when chosen" inactive systemctl is-active fremd; late "the sites are back" burada page php.lab.test; rm /etc/systemd/system/fremd.service; systemctl daemon-reload

echo "== the rest"
nft delete table inet panel; ok "no firewall" "firewall is not loaded" g doctor; one "repair" g doctor --repair; one "it is loaded" nft list table inet panel
mkdir -p /etc/gockpit/sites/987654; echo x > /etc/gockpit/sites/987654/x; printf '[Service]\nExecStart=/bin/sleep 1000\n' > /etc/systemd/system/gockpit-site-987654.service
ok "leftovers" "1 deleted sites" g doctor; one "repair" g doctor --only leftovers; ok "they are gone" "" test ! -e /etc/gockpit/sites/987654 -a ! -e /etc/systemd/system/gockpit-site-987654.service; ok "the sites are not" burada page php.lab.test
mkdir -p /etc/gockpit/tunnels; echo x > /etc/gockpit/tunnels/ali; printf '[Service]\nExecStart=/bin/false\n' > /etc/systemd/system/gockpit-tunnel-ali.service
ok "a tunnel that is away" "tunnel of ali to Cloudflare is away" g doctor; rm /etc/gockpit/tunnels/ali /etc/systemd/system/gockpit-tunnel-ali.service; systemctl daemon-reload; ok "without a tunnel nothing is said" 0 grep -c "tunnel of" <(g doctor)
N=$(g sites --json | tr -d ' \n' | grep -o '"id":[0-9]*,"account":"[a-z]*","domain":"st.lab.test"' | grep -o '[0-9]*' | head -1); mv /etc/gockpit/state/sites/$N.json /root/; echo "     waiting until st.lab.test is no new site any more"
long "a site the server forgot" "st.lab.test is missing on the server" 660 g doctor; ok "also for its customer" "is missing" g doctor st.lab.test --as ali@lab.test
one "repair" g doctor st.lab.test --repair --as ali@lab.test; ok "it is known again" "" cmp /root/$N.json /etc/gockpit/state/sites/$N.json; ok "and there" 200 code st.lab.test /; ok "the doctor agrees" 0 grep -c "is missing" <(g doctor)
if [ -z "$QUICK" ]; then
	apt-get remove -y -q php8.3-fpm >$L 2>&1; ok "PHP is gone" "is not installed any more" g doctor php.lab.test
	one "repair" g doctor php.lab.test --repair; late "PHP is back" burada page php.lab.test
fi
g doctor | grep '^▲\|^◆' | sed 's/^/     left: /'
one tidy g notices remove kapi --as ali@lab.test; one tidy g notices remove sunucu; pkill -f "$R/r.js"
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
