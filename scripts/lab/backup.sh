# backup.sh: a part of check.sh. Fills the account "ali", deletes it, brings it back, and does the same with the panel.
a() { g "$@" --as ali@lab.test; }
short() { g backups "$1" | awk -v p="${2:-}" 'NR > 1 && index($0, p) { print $1; exit }'; } # the newest backup, of a place when one is named
mails() { doveadm fetch -u info@evim.test hdr mailbox INBOX | grep -c '^Subject: selam'; }
dkim() { dig +short @127.0.0.1 TXT panel._domainkey.evim.test | md5sum; }

part "backup of one site"
ok backup Done. g backup wp.lab.test
rm $H/wp.lab.test/public/wp-config.php; ok restore Done. g restore wp.lab.test latest --yes; ok wp-back Kahve page wp.lab.test
rm $H/wp.lab.test/public/index.php; ok restore-one-file Done. g restore ali latest --yes --path sites/wp.lab.test/public/index.php; ok wp-back-again Kahve page wp.lab.test

part "an account comes back whole"
ok ftp-install Done. g software install ftp; ok more-room "" g plans set Starter --domains 10
ok own-dns "" a dns add evim.test; ok own-mail "Mail is on" a mail add evim.test; ok own-box "" a mail box info@evim.test --password Kutu-Parola-2026x; ok own-forward "" a mail forward satis@evim.test info@evim.test
ok own-site Done. a sites add evim.test --php 8.3; ok own-cron "" a cron add evim.test "0 5 * * *" "php -v"; ok own-record "" a dns set evim.test deneme A 192.0.2.77; ok own-dnssec "" a api POST "/dns/$(gockpit api GET /dns --as ali@lab.test | grep -o '"zones":\[{"id":[0-9]*' | tr -dc 0-9)/dnssec" '{"on":true}'
ok own-ftp "" a api POST /access/ftp '{"name":"dosya","password":"Dosya-Parola-2026x","path":"sites"}'
echo '<?php $d = new mysqli("localhost", "ali_eski", "Veri-Parola-2026x", "ali_eski"); echo "db=", $d->query("select b from t")->fetch_row()[0];' > $H/evim.test/public/db.php; chown ali: $H/evim.test/public/db.php
ok own-db "" a databases add eski --site evim.test --password Veri-Parola-2026x; ok own-row "" a databases query ali_eski "create table t(a int, b text); insert into t values (1,'elma')"; ok own-more "" a databases query ali_eski "create table n(a int); create view v as select b from t; create trigger k after insert on t for each row insert into n values (new.a)"; ok own-db-page db=elma page evim.test /db.php
ok own-pg "" a databases add peski --engine postgresql; ok own-pg-row "" a databases query ali_peski "create table t(a int, b text); insert into t values (1,'armut')"
late own-mail-in selam sh -c "printf 'Subject: selam\n\nmerhaba\n' | gockpit sendmail -f info@lab.test satis@evim.test; sleep 2; doveadm fetch -u info@evim.test hdr mailbox INBOX"
mkdir -p /home/ali/belge; echo gizli > /home/ali/belge/not.txt; echo liste > /home/ali/liste.txt; chown -R ali: /home/ali/belge /home/ali/liste.txt # beside "sites"
bash /root/lab/notes.sh fill
# The databases of the others, and the passwords as a program knows them. secret NAME [OPTION...] prints only the password.
ok own-mysql Done. g software install mysql; ok own-mongo Done. g software install mongodb
secret() { a databases add "$@" | sed -n 's/^ *Password:* *//p' | tr -d ' '; }
a databases remove ali_sepet --yes >/dev/null 2>&1 # of databases.sh
MY=$(secret kiraz --engine mysql --site evim.test); MO=$(secret sepet --engine mongodb --site evim.test); PG=$(secret stok --engine postgresql --site evim.test); MA=$(secret depo --engine mariadb --site evim.test)
cat > $H/evim.test/ask.php <<'P'
<?php [, $kind, $user, $pass] = $argv;
if ($kind == 'mongodb') {
	$m = new MongoDB\Driver\Manager('mongodb://127.0.0.1:27017', ['username' => $user, 'password' => $pass, 'authSource' => $user]);
	foreach ($m->executeQuery("$user.t", new MongoDB\Driver\Query([])) as $d) echo 'found ', $d->b;
} else echo 'found ', (new PDO(['mysql' => "mysql:host=127.0.0.1;port=3307", 'mariadb' => 'mysql:host=localhost', 'pgsql' => 'pgsql:host=127.0.0.1'][$kind] . ";dbname=$user", $user, $pass))->query('select b from t')->fetchColumn();
P
chown ali: $H/evim.test/ask.php
for d in kiraz stok depo; do a databases query ali_$d "create table t(b varchar(20)); insert into t values ('visne')" >/dev/null; done; a databases query ali_sepet "db.t.insertOne({b: 'visne'})" >/dev/null
passwords() { local w; for w in "mysql ali_kiraz $MY" "mongodb ali_sepet $MO" "pgsql ali_stok $PG" "mariadb ali_depo $MA"; do ok "$1-${w%% *}" "found visne" g run evim.test php ask.php $w; bad "$1-${w%% *}-wrong" g run evim.test php ask.php ${w}x; done; }
passwords before
# One more user for each, who only reads; its password comes back too
declare -A RW; for d in kiraz sepet stok depo; do RW[$d]=$(a databases users add ali_$d oku$d --read | sed -n 's/^ *Password:* *//p' | tr -d ' '); done
# One MySQL password in a thousand has only plain letters inside, and MySQL shows that one in another way. This is such a one.
RW[kiraz]=Lab-1020-Xy7; for h in localhost 127.0.0.1; do echo "ALTER USER ali_okukiraz@'$h' IDENTIFIED WITH caching_sha2_password AS '"'$A$005$R4UYHojqPx_7uM8Ll%J;PP7C8YtpApkMovIJ9s4bZvFtNra8pAQLThetvIBJ7ZA'"';"; done | /opt/gockpit/mysql/current/bin/mysql --defaults-file=/etc/gockpit/mysql/root.cnf
sed "s/\$user = /&/; s/, \$user, \$pass\] = \$argv;/, \$db, \$user, \$pass] = \$argv;/; s/'authSource' => \$user/'authSource' => \$db/; s/\"\$user\.t\"/\"\$db.t\"/; s/;dbname=\$user/;dbname=\$db/" $H/evim.test/ask.php > $H/evim.test/ask2.php; chown ali: $H/evim.test/ask2.php
readers() { local w; for w in "mysql kiraz" "mongodb sepet" "pgsql stok" "mariadb depo"; do set -- "$1" $w; ok "$1-reader-$2" "found visne" g run evim.test php ask2.php $2 ali_$3 ali_oku$3 "${RW[$3]}"; done; }
readers before
M=$(mails); K=$(dkim); DS=$(dig +short @127.0.0.1 evim.test DNSKEY | sort | md5sum); C=$(echo | openssl s_client -connect 127.0.0.1:443 -servername evim.test 2>/dev/null | openssl x509 -noout -fingerprint)
ok whole-backup Done. g backup ali
bad stranger-restores g restore ali latest --yes --as bayi2@lab.test
ok wipe "" g accounts remove ali@lab.test --yes
bad gone-user id ali; bad gone-home test -e /home/ali; bad gone-mail test -e /var/vmail/evim.test; [ -z "$(dig +short @127.0.0.1 deneme.evim.test)" ] || no "the DNS of a deleted account answers"; [ -z "$(mariadb -Ne "show databases like 'ali%'")" ] || no "databases of a deleted account are left"
ok gone-account "deleted account" g backups; bash /root/lab/notes.sh gone
ok back Done. g restore ali latest --yes
late back-page evim.test page evim.test; late back-db-page db=elma page evim.test /db.php; ok back-view elma g databases query ali_eski "select b from v"; ok back-trigger 7 g databases query ali_eski "insert into t values (7,'ayva'); select a from n"; ok back-pg armut g databases query ali_peski "select * from t"
ok back-beside gizli cat /home/ali/belge/not.txt; ok back-list liste cat /home/ali/liste.txt; [ "$(stat -c %U /home/ali/belge/not.txt)" = ali ] || no "a file beside the sites belongs to somebody else"; [ -z "$(mariadb -Ne "select user from mysql.global_priv where user like 'visit%' and coalesce(json_value(priv, '\$.account_locked'), 0) <> 1")" ] && ! mariadb -Ne "show create user ali_eski@localhost" | grep -q " OR " || no "a way into the database stayed open"
ok back-login "auth succeeded" doveadm auth test info@evim.test Kutu-Parola-2026x; [ "$(mails)" = "$M" ] && echo "ok   back-mail ($M)" || no "mail: $M before, $(mails) now"
late back-record 192.0.2.77 dig +short @127.0.0.1 deneme.evim.test; [ "$(dkim)" = "$K" ] && echo "ok   back-dkim" || no "the key that signs mail is another one"
[ "$(dig +short @127.0.0.1 evim.test DNSKEY | sort | md5sum)" = "$DS" ] && echo "ok   back-dnssec" || no "the keys that sign the DNS are others"
[ "$(echo | openssl s_client -connect 127.0.0.1:443 -servername evim.test 2>/dev/null | openssl x509 -noout -fingerprint)" = "$C" ] && echo "ok   back-certificate" || no "the certificate is another one"
ok back-forward satis@evim.test a mail; ok back-cron "php -v" a cron; ok back-ftp dosya a api GET /access; late back-ftp-login evim.test curl -sk --ssl-reqd -u ali-dosya:Dosya-Parola-2026x "ftp://127.0.0.1/"
ok back-wp Kahve page wp.lab.test; late back-node node page node.lab.test; late back-py py page py.lab.test; ok back-owner ali@lab.test sh -c "gockpit api GET /customers | grep -o '\"parent\":2,\"email\":\"ali@lab.test\"'"
passwords back; readers back; bash /root/lab/notes.sh look back
bash /root/lab/notes.sh spoil; ok one-box Done. g restore ali latest --yes --mailbox info@evim.test; ok one-box-list-stays "one-list" sh -c 'grep -q iki@else.test /var/lib/gockpit-lists/evim.test/haber/members.json || echo one-list'
g mail people haber@evim.test --add iki@else.test >/dev/null; bash /root/lab/notes.sh look one
ok one-mysql "" a databases remove ali_kiraz --yes; ok one-mysql-back Done. g restore ali latest --yes --database ali_kiraz; ok one-mongo "" a databases remove ali_sepet --yes; ok one-mongo-back Done. g restore ali latest --yes --database ali_sepet; passwords again; readers again
ok mail-twice Done. g restore ali latest --yes --mailbox info@evim.test; [ "$(mails)" = "$M" ] || no "a second restore doubles the mail"
ok one-db "" a databases query ali_eski "delete from t"; ok one-db-back Done. g restore ali latest --yes --database ali_eski; ok one-db-row elma g databases query ali_eski "select * from t"

part "places for backups"
. "$(dirname "$0")/places.sh"
ok place-s3 "there and back" g backups places add s3 --name Kova --endpoint http://127.0.0.1:9000 --bucket kova --path yedek --user $PLACE_USER --password $PLACE_WORD
ok place-dav "there and back" g backups places add webdav --name Dav --endpoint http://127.0.0.1:9001 --path yedek --user $PLACE_USER --password $PLACE_WORD
ok place-sftp "SHA256:" g backups places add sftp --name Depo --host 127.0.0.1 --path yedek --user depo --password $PLACE_WORD
bad wrong-key g backups places add s3 --name Yanlis --endpoint http://127.0.0.1:9000 --bucket kova --user $PLACE_USER --password yanlis-parola
bad wrong-word g backups places add sftp --name Yanlis --host 127.0.0.1 --user depo --password yanlis-parola
ok everywhere Done. g backup ali
grep -rqa "merhaba\|Kahve\|evim.test" /srv/places /home/depo/yedek && no "a place can read what is in the backups"
for w in Kova Dav Depo; do
	rm -f $H/evim.test/public/db.php; ok "from-$w" Done. g restore ali "$(short ali $w)" --yes --path sites/evim.test/public; ok "from-$w-back" db=elma page evim.test /db.php
done
systemctl stop lab-s3; g backup ali > /tmp/half 2>&1 && no "a missing place was not noticed"; ok failed-copy-shown "▲ Kova" g backups ali
. "$(dirname "$0")/places.sh"; ok place-back Done. g backup ali; g backups ali | grep -q "▲" && no "the failed copy is still shown"
ok keep "" g backups when "0 3 * * *" --keep 3 --user ali; ok places-out "" g backups places remove Dav --yes

part "the panel on a new server"
W=$(g backups password | awk 'END { print $NF }'); ok panel-backup Done. g backup panel; ok panel-file ● g backup panel --file /root/panel.backup
grep -qa "ali@lab.test" /root/panel.backup && no "the panel's backup can be read"
PASS=$(g ai add Kopyaci --change --json | grep -o 'gp_[A-Za-z0-9]*' | head -1); as() { curl -sk -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $PASS" -H 'Accept: application/json' "$@"; }
ok program-in 200 as https://127.0.0.1:8443/customers; ok program-no-file 403 as https://127.0.0.1:8443/backups/panel/file; ok program-no-word 403 as -X POST https://127.0.0.1:8443/backups/panel/password
bad panel-wrong-word env PANEL_PASSWORD=yanlis-yanlis-yanlis gockpit restore /root/panel.backup --yes --en
ok still-here ali@lab.test g accounts
g accounts add sonra@lab.test --role customer --name Sonra --account sonra > /dev/null
ok panel-file-back "with its old passwords" env PANEL_PASSWORD="$W" gockpit restore /root/panel.backup --yes --en; ok panel-knows ali@lab.test g accounts; g accounts | grep -q sonra@lab.test && no "the panel is not the one of the backup"
ok program-out 401 as https://127.0.0.1:8443/customers
# A panel whose data is in PostgreSQL is a panel too.
ok panel-moved PostgreSQL g database move postgres --replace; ok panel-moved-file ● g backup panel --file /root/panel2.backup; ok panel-asks "a panel on this server already" sh -c "PANEL_PASSWORD='$W' gockpit restore /root/panel2.backup --en 2>&1 || true"
ok panel-from-postgres "database move postgres --replace" env PANEL_PASSWORD="$W" gockpit restore /root/panel2.backup --yes --en; ok panel-in-file SQLite g database; ok panel-knows-them ali@lab.test g accounts
ok panel-postgres-again PostgreSQL g database move postgres --replace; ok panel-knows-still ali@lab.test g accounts; ok panel-file-again SQLite g database move sqlite --replace
PORT=$(ss -ltnH 'sport = :8443' | wc -l); [ "$PORT" -ge 1 ] || no "the panel does not listen"
ok panel-from-s3 "with its old passwords" env PANEL_PASSWORD="$W" BACKUP_PASSWORD=$PLACE_WORD gockpit restore --from s3 --endpoint http://127.0.0.1:9000 --bucket kova --path yedek --user $PLACE_USER --yes --en
ok panel-knows-again ali@lab.test g accounts; userdel sonra 2>/dev/null; rm -rf /home/sonra /var/lib/gockpit.old-*
ok all-back "" g restore ali "$(short ali Kova)" --yes; ok all-back-page db=elma page evim.test /db.php; ok all-back-wp Kahve page wp.lab.test
ok s3-out "" g backups places remove Kova --yes; ok sftp-out "" g backups places remove Depo --yes
