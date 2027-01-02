#!/bin/bash
# check.sh: sets the panel up on this empty server and uses it like people do, through its command line.
# Everything is real: packages, web servers, sites, databases, mail, DNS. Ends with 1 when something was not as it should be.
rm -f /tmp/fails; . "$(dirname "$0")/lib.sh"; H=/home/ali/sites; T=$(date +%s)
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }

part setup
gockpit setup --en --email admin@lab.test --name Bora > /root/setup.txt 2>&1 || { cat /root/setup.txt; exit 1; }
ok status Nginx g status
ok panel-answers "Sign in" curl -sk https://127.0.0.1:8443/login
ok ssh-runs "" sh -c 'gockpit status --en | grep -q "SSH  *active"'

part accounts
ok reseller Password g accounts add bayi@lab.test --role reseller --name Bayi
ok customer Password g accounts add ali@lab.test --role customer --name Ali --parent bayi@lab.test --account ali
bad stranger-site g sites add x.lab.test --static --user nobody@lab.test

part programs
for p in mail dns postgresql; do ok "install $p" Done. g software install $p; done
apt-cache policy libnginx-mod-http-modsecurity | grep -q 'Candidate: [0-9]' && WAF=yes || WAF=
if [ $WAF ]; then ok "install waf" Done. g software install waf; else bad "waf on a system without it" g software install waf --en; fi

part sites
(ok php Done. g sites add php.lab.test --php 8.3 --ioncube --user ali@lab.test; late php-page php.lab.test page php.lab.test) &
(ok wordpress Done. g sites add wp.lab.test --app wordpress --user ali@lab.test --title Kahve; late wp-page Kahve page wp.lab.test; ok wp-login wp-submit page wp.lab.test /wp-login.php) &
(ok node Done. g sites add node.lab.test --node 24 --user ali@lab.test; late node-page node page node.lab.test) &
(ok python Done. g sites add py.lab.test --python 3.13 --user ali@lab.test; late py-page py page py.lab.test) &
(ok static Done. g sites add st.lab.test --static --user ali@lab.test; late st-page st.lab.test page st.lab.test) &
wait
g sites

part "php versions"
echo '<?php echo "v=", PHP_VERSION, " ", function_exists("ioncube_loader_version") ? "ioncube" : "-";' > $H/php.lab.test/public/v.php; chown ali: $H/php.lab.test/public/v.php
ok ioncube-8.3 "ioncube" page php.lab.test /v.php
for v in 5.6 8.5; do ok "php-$v" Done. g sites set php.lab.test --php $v; late "php-$v-page" "v=$v" page php.lab.test /v.php; done

echo '<?php echo session_start() ? "n=" : "-", $_SESSION["n"] = ($_SESSION["n"] ?? 0) + 1;' > $H/php.lab.test/public/s.php; chown ali: $H/php.lab.test/public/s.php
in_a_session() { curl -sk -m 25 -b /tmp/cook -c /tmp/cook --resolve php.lab.test:443:127.0.0.1 https://php.lab.test/s.php; }; rm -f /tmp/cook; in_a_session >/dev/null; ok php-session n=2 in_a_session

part "sites keep away from each other"
ok neighbour Password g accounts add veli@lab.test --role customer --name Veli --account veli; ok neighbour-site Done. g sites add veli.lab.test --static --user veli@lab.test
number() { g sites show $1 --json | sed -n 's/^  "id": \([0-9]*\).*/\1/p' | head -1; }
A=$(number php.lab.test); B=$(number node.lab.test); B1=$(systemctl show -p MainPID --value gockpit-site-$B.service)
ok own-files "" g run php.lab.test "test -r /etc/gockpit/sites/$A/fpm.conf && test -S /run/gockpit/site-$A/php.sock && test -w /var/log/gockpit/$A/app.log && test -w $H/php.lab.test/public"
for f in /var/log/gockpit/$A/access.log /var/log/gockpit/$A/app.log /etc/gockpit/sites/$A/php.d/99-site.ini /etc/gockpit/sites/$A/logins /etc/gockpit/sites/$B/start.sh /etc/gockpit/nginx/$A.conf /run/gockpit/site-$A/php.sock $H/php.lab.test/public/s.php /proc/$B1/root/etc/passwd; do
	[ -e $f ] || no "$f is not there at all"
	for w in veli.lab.test wp.lab.test; do bad "$w looks at $f" g run $w "test -e $f"; done
	case $f in /run/*|/proc/*) ;; *) bad "a command line looks at $f" runuser -u veli -- head -c 1 $f;; esac
done

# A customer who owns their home folder cannot make the engine work outside it by turning ~/sites into a link (K1).
ok escape-acc Password g accounts add kla@lab.test --role customer --name Kla --account kla
chown kla: /home/kla
runuser -u kla -- sh -c 'rm -rf /home/kla/sites && ln -s /etc/systemd/system /home/kla/sites'
bad sites-escape g sites add escape.lab.test --static --user kla@lab.test
[ -e /etc/systemd/system/escape.lab.test ] && no "a ~/sites link let the engine make a folder outside the home"
g accounts remove kla@lab.test --yes --files >/dev/null 2>&1 || true

part "git and hidden files"
ok git "" g sites set st.lab.test --git https://github.com/octocat/Spoon-Knife
ok deploy Done. g deploy st.lab.test; late git-page "Fork me" page st.lab.test
mkdir -p $H/php.lab.test/public/.git; echo gizli > $H/php.lab.test/public/.git/config; echo SIR=1 > $H/php.lab.test/public/.env; chown -R ali: $H/php.lab.test/public/.git $H/php.lab.test/public/.env
for w in apache openlitespeed nginx; do
	g web $w > /tmp/web 2>&1 || no "web server $w: $(tail -3 /tmp/web)"
	late $w-php php.lab.test page php.lab.test; ok $w-wp Kahve page wp.lab.test; late $w-node node page node.lab.test; ok $w-st "Fork me" page st.lab.test
	for f in "php.lab.test /.git/config" "php.lab.test /.env" "st.lab.test /.git/config" "st.lab.test /.home/"; do c=$(code $f); case $c in 40[34]) echo "ok   $w hides $f";; *) no "$w shows $f ($c)";; esac; done
done
for w in apache openlitespeed nginx; do ok "one site on $w" "" g sites set wp.lab.test --web $w; late "wp on $w" Kahve page wp.lab.test; done

part "mail and dns"
ok dns "" g dns add lab.test; ok mail "Mail is on" g mail add lab.test
ok box "" g mail box info@lab.test --password Kutu-Parola-2026x; late box-login "auth succeeded" doveadm auth test info@lab.test Kutu-Parola-2026x
ok forward "" g mail forward satis@lab.test info@lab.test; printf 'Subject: selam\n\nmerhaba\n' | gockpit sendmail -f info@lab.test satis@lab.test
late delivered selam doveadm fetch -u info@lab.test hdr mailbox INBOX
for f in /etc/postfix/panel/boxes /etc/postfix/panel/aliases /etc/postfix/panel/names /etc/postfix/panel/lists /etc/postfix/panel/copies /etc/dovecot/panel-names.conf /etc/rspamd/local.d/settings.conf /etc/bind/panel.conf /var/lib/bind/panel/lab.test.db /etc/gockpit/keys/ali; do [ -e $f ] || no "$f is not there at all"; bad "a command line looks at $f" runuser -u veli -- head -c 1 $f; done
g mail box admin@lab.test --password Kutu-Parola-2026x >/dev/null; ok post taken g post --from panel@lab.test; ok forgot "on its way" curl -sk -H "Accept: application/json" -H "Accept-Language: en" -H "Content-Type: application/json" -d '{"email":"info@lab.test"}' https://127.0.0.1:8443/forgot
g accounts add info@lab.test --role customer --name Info --account info --invite > /tmp/inv 2>&1; late invited "/reset/" doveadm fetch -u info@lab.test text mailbox INBOX
g mail box gone@lab.test --password Kutu-Parola-2026x >/dev/null; late gone-box selam sh -c "printf 'Subject: selam\n\neski\n' | gockpit sendmail -f info@lab.test gone@lab.test; sleep 2; doveadm fetch -u gone@lab.test hdr mailbox INBOX"
ok gone-remove "" g mail remove gone@lab.test --yes; bad gone-files test -e /var/vmail/lab.test/gone; ok others-stay "" test -d /var/vmail/lab.test/info
postconf -e defer_transports=smtp; postfix reload 2>/dev/null; sleep 1 # so that it waits, and does not come back at once
printf 'Subject: uzak\n\nx\n' | gockpit sendmail -f info@lab.test biri@uzak.invalid.lab; late queue biri@uzak g mail queue; bad queue-of-others runuser -u veli -- /usr/sbin/postqueue -p; ok queue-empty Deleted g mail queue empty; postconf -X defer_transports; postfix reload 2>/dev/null
# dav METHOD PATH [CURL...]: a calendar program of info@lab.test; the last line is the number of the answer
dav() { local m=$1 p=$2; shift 2; curl -sk -m 25 -w '\n%{http_code}\n' --resolve webmail.lab.test:443:127.0.0.1 -X "$m" -u "${WHO:-info}@lab.test:Kutu-Parola-2026x" "$@" "https://webmail.lab.test/dav/$p"; }
CAL=; [ -e /opt/gockpit/dav/now ] && CAL=calendars/info@lab.test/calendar || echo "     no calendars: they need PHP 8.2 or newer"
for w in apache openlitespeed nginx; do g web $w >/tmp/web 2>&1; late "$w-autoconfig" "<username>%EMAILADDRESS%" page autoconfig.lab.test /mail/config-v1.1.xml
	[ $CAL ] && { late $w-calendar 207 dav PROPFIND $CAL/ -H 'Depth: 1'; ok $w-calendar-sync "sync-token" dav REPORT $CAL/ -H 'Content-Type: text/xml' -d '<sync-collection xmlns="DAV:"><sync-token/><sync-level>1</sync-level><prop><getetag/></prop></sync-collection>'; }
done
if [ $CAL ]; then
	printf 'BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:u1\r\nDTSTAMP:20270101T100000Z\r\nDTSTART:20270105T100000Z\r\nSUMMARY:Toplanti\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n' > /tmp/e.ics; printf 'BEGIN:VCARD\r\nVERSION:3.0\r\nUID:k1\r\nFN:Can\r\nEND:VCARD\r\n' > /tmp/k.vcf
	ok calendar-write 201 dav PUT $CAL/u1.ics -T /tmp/e.ics; ok calendar-read Toplanti dav GET $CAL/u1.ics; ok contact-write 201 dav PUT addressbooks/info@lab.test/contacts/k1.vcf -T /tmp/k.vcf
	others() { WHO=admin dav GET $CAL/u1.ics | grep Toplanti; }; bad calendar-of-others others
	ok calendar-password 401 curl -sk -o /dev/null -w '%{http_code}' --resolve webmail.lab.test:443:127.0.0.1 -u info@lab.test:falsch https://webmail.lab.test/dav/; ok calendar-find /dav/ curl -sk -o /dev/null -w '%{redirect_url}' --resolve webmail.lab.test:443:127.0.0.1 https://webmail.lab.test/.well-known/caldav
	bad calendar-not-readable runuser -u ali -- ls /var/lib/gockpit-webmail/dav
fi
ok apple-profile "info@lab.test" page webmail.lab.test "/apple.mobileconfig?email=info@lab.test"; ok setup-page IMAP page webmail.lab.test /setup; bad door-stranger runuser -u ali -- curl -s -m 5 http://127.0.0.1:8087/setup
link=$(g mail open info@lab.test | grep -o 'https://.*'); ok webmail "signed in as info@lab.test" bash /root/lab/webmail.sh "$link"; bad webmail-twice bash /root/lab/webmail.sh "$link"
g mail box kural@lab.test --password Kutu-Parola-2026x >/dev/null; ok filter "" g mail filter kural@lab.test --in subject --has Fatura --folder Muhasebe; ok spam-block "" g mail spam kural@lab.test --block kotu.test
mailed() { printf "From: $2\nSubject: $3\n\nmerhaba\n" | runuser -u ali -- gockpit sendmail -t -f "$2" "$1"; }
ok filter-mail "" mailed kural@lab.test ali@else.test "Fatura 12"; ok block-mail "" mailed kural@lab.test x@kotu.test Selam
late filter-folder "Fatura 12" doveadm fetch -u kural@lab.test hdr mailbox Muhasebe; late block-folder Selam doveadm fetch -u kural@lab.test hdr mailbox Junk
bad address-of-others mailed info@lab.test info@lab.test Sahte; bad past-the-limit runuser -u ali -- sh -c "printf 'Subject: x\n\nx\n' | /usr/sbin/sendmail info@lab.test"
bad back-door g run php.lab.test "test -w /run/dovecot/lmtp"; ok sending ali g mail sending; ok trace "went into the spam folder" g mail trace x@kotu.test
ok record "" g dns set lab.test deneme A 192.0.2.77; late dig 192.0.2.77 dig +short @127.0.0.1 deneme.lab.test
g mail list haber@lab.test --title "Kahve haberleri" --owners info@lab.test --news >/dev/null; ok list-people "2 new" g mail people haber@lab.test --add kural@lab.test,admin@lab.test
# posted TO SUBJECT: info@lab.test writes, signed in
posted() { printf "From: info@lab.test\nTo: $1\nSubject: $2\n\nmerhaba\n" | curl -sk -m 30 --url smtps://127.0.0.1:465 --user info@lab.test:Kutu-Parola-2026x --mail-from info@lab.test --mail-rcpt "$1" -T -; }
ok list-write "" posted haber@lab.test Acilis; late list-got "List-Id: Kahve haberleri" doveadm fetch -u kural@lab.test hdr mailbox INBOX; late list-got-too "Subject: Acilis" doveadm fetch -u admin@lab.test hdr mailbox INBOX
bad list-hidden runuser -u ali -- ls /var/lib/gockpit-lists/lab.test; ok list-remove "" g mail unlist haber@lab.test --yes; bad list-files test -e /var/lib/gockpit-lists/lab.test/haber
late dig-mx "10 " dig +short @127.0.0.1 lab.test MX; ok dkim v=DKIM1 dig +short @127.0.0.1 TXT panel._domainkey.lab.test

part "file access"
rm -f /tmp/k /tmp/k.pub; ssh-keygen -q -t ed25519 -N "" -C lab -f /tmp/k; SFTP="-oStrictHostKeyChecking=no -oUserKnownHostsFile=/dev/null -oBatchMode=yes -oLogLevel=ERROR -i /tmp/k -b -"
bad key-half g access key /tmp/k --as veli@lab.test; ok key "works now" g access key /tmp/k.pub --as veli@lab.test; ok key-list lab g access --as veli@lab.test
ok sftp veli.lab.test sh -c "echo 'ls sites' | sftp $SFTP veli@127.0.0.1"; bad sftp-neighbour sh -c "echo 'ls $H' | sftp $SFTP veli@127.0.0.1"
ok key-remove "no longer" g access key remove "$(g access --as veli@lab.test | awk '$3 == "lab" { print $2 }')" --yes --as veli@lab.test; bad sftp-without-key sh -c "echo 'ls sites' | sftp $SFTP veli@127.0.0.1"
ok ftp-program Done. g software install ftp; ok ftp ready g access ftp grafik --path sites/veli.lab.test --password Ftp-Parola-2026x --as veli@lab.test
echo resim > /tmp/resim.txt; late ftp-up "" curl -sk --ssl-reqd -T /tmp/resim.txt ftp://127.0.0.1/public/resim.txt -u veli-grafik:Ftp-Parola-2026x; ok ftp-shown resim page veli.lab.test /resim.txt
bad ftp-outside curl -sk --ssl-reqd -m 10 "ftp://127.0.0.1/../../../../etc/passwd" -u veli-grafik:Ftp-Parola-2026x; ok ftp-remove gone g access ftp remove grafik --yes --as veli@lab.test; bad ftp-gone curl -sk --ssl-reqd -m 10 ftp://127.0.0.1/ -u veli-grafik:Ftp-Parola-2026x

part "cache, waf, commands, logs"
ok cache "" g sites set wp.lab.test --cache on; page wp.lab.test >/dev/null; page wp.lab.test >/dev/null
head_of() { curl -sk -D- -o /dev/null --resolve wp.lab.test:443:127.0.0.1 https://wp.lab.test/; }
late cache-hit HIT head_of; ok purge "" g sites purge wp.lab.test; ok cache-miss MISS head_of
[ $WAF ] && ok waf "" g sites set php.lab.test --waf on && late waf-blocks 403 code php.lab.test "/?id=1%27%20UNION%20SELECT%20password%20FROM%20users--"
ok run "(ali)" g run php.lab.test id
bad read-shadow g run php.lab.test cat /etc/shadow
bad read-panel g run php.lab.test cat /var/lib/gockpit/panel.db
ok spam-filter-runs 200 curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:11334/ping
for p in 6379 11334; do bad "local port $p" g run php.lab.test "bash -c 'exec 3<>/dev/tcp/127.0.0.1/$p'"; done
bad engine-socket g run php.lab.test curl -s --unix-socket /run/gockpit/engine.sock http://e/v1/sys.info
ok logs "GET /" g logs php.lab.test

ok php-letters "sendmail --site=" g run php.lab.test php -i # a line PHP cannot read hides all after it
part databases
ok db Password g databases add dene --site php.lab.test
ok sql "" g databases query ali_dene "create table t(a int, b text); insert into t values (1,'elma')"; ok select elma g databases query ali_dene "select * from t"
ok pg Password g databases add pdene --engine postgresql --site php.lab.test; ok pg-select armut g databases query ali_pdene "select 'armut' as x"
ok db-password Password g databases password ali_dene; ok db-remove "" g databases remove ali_pdene --yes

. "$(dirname "$0")/databases.sh"
. "$(dirname "$0")/backup.sh"
. "$(dirname "$0")/own.sh"
. "$(dirname "$0")/import.sh"

part "the site builder"
bash "$(dirname "$0")/builder.sh" | grep -v "^all good"

part "extensions"
bash "$(dirname "$0")/extensions.sh" | grep -v "^all good"

part "addresses of a reseller"
systemd-run -q --unit labca /usr/local/bin/labca /root/ca.pem; mkdir -p /etc/systemd/system/gockpit.service.d
printf '[Service]\nEnvironment=GOCKPIT_ACME_DIRECTORY=http://127.0.0.1:14000/directory\n' > /etc/systemd/system/gockpit.service.d/lab.conf; systemctl daemon-reload; systemctl restart gockpit; late panel-back ali@lab.test g accounts
P=panel.bayi.test; there() { curl -s -m 25 --cacert /root/ca.pem --resolve "$P:8443:127.0.0.1" --resolve "$P:443:127.0.0.1" -H "Accept-Language: en" "$@"; }
sign() { there -c /tmp/jar -o /tmp/answer -w '%{http_code} ' -H "Accept: application/json" -H "Content-Type: application/json" -d "{\"email\":\"$1\",\"password\":\"Uzun-Parola-2026x\"}" https://$P:8443/login; cat /tmp/answer; }
bad address-without-right g addresses add $P --as bayi@lab.test; bad address-of-a-site g addresses add php.lab.test --for bayi@lab.test
ok address-allow Saved g addresses allow bayi@lab.test on; ok address-add $P g addresses add $P --as bayi@lab.test; late address-record "no DNS record yet" g addresses show $P
echo "$(hostname -I | cut -d' ' -f1) $P" >> /etc/hosts; sleep 6 # programs remember this file for five seconds
ok address-check "" g addresses check $P; late address-ready '"ready": true' g addresses show $P --json
ok address-page Bayi there https://$P:8443/login; ok address-no-other-name "" sh -c "! openssl s_client -connect 127.0.0.1:8443 -servername other.test </dev/null 2>/dev/null | openssl x509 -noout -ext subjectAltName | grep $P"
for w in apache openlitespeed nginx; do g web $w >/dev/null 2>&1; late "address-signpost on $w" https://$P:8443/login there -o /dev/null -w '%{redirect_url}' https://$P/login; done
bad address-healthy sh -c "gockpit doctor --en | grep $P"; S=$(grep -l "\"$P\"" /etc/gockpit/state/sites/*.json); [ -n "$S" ] && rm "$S" /etc/gockpit/nginx/$(basename "$S" .json).conf; systemctl reload nginx
ok address-lost "$P does not lead to the panel" g doctor; ok address-repair Done g doctor --only "$(g doctor --json | grep -o '"address:[0-9]*"' | tr -d '"')"; late address-back https://$P:8443/login there -o /dev/null -w '%{redirect_url}' https://$P/login
for u in ali info; do g password $u@lab.test --password Uzun-Parola-2026x >/dev/null; done
ok address-customer "200" sign ali@lab.test; ok address-stranger "401" sign info@lab.test; ok address-secrets 600 stat -c %a /var/lib/gockpit/addresses/$P.key
ok duty Saved g second-step customers on --for bayi@lab.test; ok duty-sign 200 sign ali@lab.test; ok duty-holds second_step_needed there -b /tmp/jar -H "Accept: application/json" https://$P:8443/sites; ok duty-off Saved g second-step customers off --for bayi@lab.test; ok duty-gone php.lab.test there -b /tmp/jar -H "Accept: application/json" https://$P:8443/sites
bad address-as-site g sites add $P --static --user info@lab.test; ok address-remove gone g addresses remove $P --yes; late address-gone "" sh -c "! grep -rqs $P /etc/nginx"; bad address-key test -e /var/lib/gockpit/addresses/$P.key; ok address-again-free Done. g sites add $P --static; ok address-site-gone "" g sites remove $P --yes --files

part "updates"
ok updates-look "" g updates look; ok updates-auto Saved g updates auto on; ok updates-safety Done. g updates install --safety
cp /usr/local/bin/gockpit /root/new; ok update "kept running" gockpit update /root/new --en; ok update-panel "Sign in" curl -sk https://127.0.0.1:8443/login; ok update-data ali@lab.test g accounts
printf '#!/bin/sh\n[ "$1" = version ] && echo "Gockpit 9.9" && exit 0\nexit 1\n' > /root/broken; chmod +x /root/broken; bad broken-update gockpit update /root/broken --en; ok came-back ali@lab.test g accounts
echo nonsense > /root/nonsense; bad nonsense-update gockpit update /root/nonsense --en; ok still-there ali@lab.test g accounts

part "files"
echo eins > /tmp/eins.txt; ok files-put "" g files put /tmp/eins.txt php.lab.test/public; ok files-list eins.txt g files php.lab.test/public; ok files-show eins g files show php.lab.test/public/eins.txt; ok files-owner "ali 644" stat -c '%U %a' $H/php.lab.test/public/eins.txt
ok files-pack "" g files pack php.lab.test/public/eins.zip php.lab.test/public/eins.txt; ok files-look eins.txt g files look php.lab.test/public/eins.zip; ok files-remove "" g files remove php.lab.test/public/eins.txt php.lab.test/public/eins.zip; ok files-bin eins.txt g files bin --user ali@lab.test
ok files-empty "" g files bin empty --yes --user ali@lab.test; bad files-gone test -e $H/php.lab.test/public/eins.txt; bad files-other-home g files copy ../info php.lab.test/public --user ali@lab.test

part "watch and doctor"
g watch now php.lab.test >/dev/null; ok watch online g watch php.lab.test; ok watch-list EVERY g watch; ok places admin@lab.test g notices; bad inner-place g notices add address --url https://127.0.0.1/x
ok doctor "are in order" g doctor; g doctor | grep -A2 '^▲' && no "the doctor finds something on a new server"

part "pause and remove"
ok pause "" g accounts pause ali@lab.test; late paused 503 code st.lab.test /; ok resume "" g accounts resume ali@lab.test; late resumed "Fork me" page st.lab.test
ok remove-site "" g sites remove py.lab.test --yes --files; [ -e $H/py.lab.test ] && no "the files of a deleted site are still there"

part "sites of another server"
echo 'server { listen 80; server_name eski.test; root /srv/eski; location = /a { return 302 /b; } mirror /x; }' > /tmp/eski.conf
ok takeover-look "mirror /x" sh -c 'gockpit takeover - --en < /tmp/eski.conf'; ok takeover-only-looks 0 sh -c 'gockpit sites | grep -c eski.test'
ok takeover Done. sh -c 'gockpit takeover - --user ali@lab.test --yes --en < /tmp/eski.conf'; late takeover-rule "eski.test/b" curl -sk -o /dev/null -w '%{redirect_url}' --resolve eski.test:443:127.0.0.1 https://eski.test/a
systemctl --failed --no-legend | grep -E 'gockpit|nginx|apache|lsws|mariadb|postfix|dovecot|named|rspamd' && no "a service is broken"

part done
if [ -s /tmp/fails ]; then echo; echo "$(wc -l < /tmp/fails) not as it should be:"; cat /tmp/fails; journalctl -u gockpit -u gockpit-engine -n 60 --no-pager; exit 1; fi
