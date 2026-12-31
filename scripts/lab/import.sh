# import.sh: a part of check.sh. Builds small backups after the documentation of other panels, looks into them and brings
# them over. None of them comes from a real panel. Runs alone too, on a server that has the panel.
part "from cPanel"
ok import-programs Done. sh -c 'for p in mail dns ftp; do gockpit software install $p --en || exit 1; done'
D=$(mktemp -d); C=$D/cpmove-eski; P=$C/homedir; W=Eski-Parola-2026x; L6=$(openssl passwd -6 "$W"); LDB="*$(printf %s "$W" | openssl sha1 -binary | openssl sha1 | awk '{ print toupper($NF) }')"
mkdir -p $C/{cp,userdata,mysql,dnszones,cron,va,apache_tls} $P/public_html/{resim,cay.test} $P/etc/gezi.test $P/mail/gezi.test/info/{cur,new,tmp,.Sent/cur} $P/belge
echo "pkgacct version: 10" > $C/version; echo /home/eski > $C/homedir_paths
printf 'CONTACTEMAIL=deniz@gezi.test\nDNS=gezi.test\nIP=192.0.2.44\nPLAN=gold\n' > $C/cp/eski
printf -- '---\naddon_domains:\n  cay.test: cay.gezi.test\nmain_domain: gezi.test\nparked_domains: []\nsub_domains:\n  - cay.gezi.test\n' > $C/userdata/main
printf 'documentroot: /home/eski/public_html\nphpversion: ea-php56\n' > $C/userdata/gezi.test
printf 'documentroot: /home/eski/public_html/cay.test\n' > $C/userdata/cay.gezi.test
cat > $P/public_html/wp-config.php <<X
<?php
define('DB_NAME', 'eski_wp');
define('DB_USER', 'eski_u');
define('DB_PASSWORD', '$W');
define('WP_CONTENT_DIR', '/home/eski/public_html/wp-content');
X
echo '<?php require "wp-config.php"; $d = new mysqli("localhost", DB_USER, DB_PASSWORD, DB_NAME); echo "db=", $d->query("select b from t")->fetch_row()[0], " php=", PHP_VERSION, " dir=", WP_CONTENT_DIR;' > $P/public_html/index.php
printf '# php -- BEGIN cPanel-generated handler, do not edit\nAddHandler application/x-httpd-ea-php56 .php\n# php -- END cPanel-generated handler, do not edit\nRedirect 302 /eski.html /yeni.html\n' > $P/public_html/.htaccess
echo elma > $P/public_html/resim/a.txt; ln -s /home/eski/public_html/resim $P/public_html/resimler; ln -s /etc/passwd $P/public_html/sir.txt; echo cay-sayfasi > $P/public_html/cay.test/index.html; echo not > $P/belge/not.txt
echo "info:$L6:19000::::::" > $P/etc/gezi.test/shadow; echo "info:262144000" > $P/etc/gezi.test/quota
printf 'From: a@b.test\r\nTo: info@gezi.test\r\nSubject: eski-mektup\r\n\r\nmerhaba\r\n' > "$P/mail/gezi.test/info/cur/1700000000.M1P1.eski,S=70:2,S"; printf 'Subject: giden-mektup\r\n\r\nx\r\n' > "$P/mail/gezi.test/info/.Sent/cur/1700000001.M1P1.eski:2,S"
printf 'satis@gezi.test: info@gezi.test\n*: :fail: No such person\n' > $C/va/gezi.test
printf 'USE `eski_wp`;\nCREATE TABLE `t` (`a` int, `b` text) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;\nINSERT INTO `t` VALUES (1,'"'kiraz'"');\n' > $C/mysql/eski_wp.sql
printf "GRANT USAGE ON *.* TO 'eski_u'@'localhost' IDENTIFIED BY PASSWORD '$LDB';\nGRANT ALL PRIVILEGES ON \`eski\\\\\\_wp\`.* TO 'eski_u'@'localhost';\n" > $C/mysql.sql
printf '$TTL 14400\ngezi.test.\t86400\tIN\tSOA\tns1.eski.test.\troot.eski.test.\t(1 3600 7200 1209600 86400)\ngezi.test.\tIN\tNS\tns1.eski.test.\ngezi.test.\tIN\tA\t192.0.2.44\nuzak\tIN\tA\t198.51.100.7\nwww\tIN\tCNAME\tgezi.test.\ngezi.test.\tIN\tMX\t0\tgezi.test.\n' > $C/dnszones/gezi.test.db
printf 'MAILTO="x"\n*/5 * * * * php /home/eski/public_html/cron.php\n' > $C/cron/eski
echo "resim@gezi.test:$L6:1001:1001:eski:/home/eski/public_html/resim:/bin/ftpsh" > $C/proftpdpasswd
openssl req -x509 -newkey rsa:2048 -nodes -days 90 -subj /CN=gezi.test -addext subjectAltName=DNS:gezi.test,DNS:www.gezi.test -keyout $D/k -out $D/c 2>/dev/null; cat $D/k $D/c > $C/apache_tls/gezi.test
tar -C $D -czf $D/cpmove-eski.tar.gz cpmove-eski
ok cpanel-look cPanel g imports add $D/cpmove-eski.tar.gz; N=$(g imports | awk 'NR == 2 { print $1 }')
for w in gezi.test cay.test eski_wp info@gezi.test satis@gezi.test cron.php; do ok "cpanel-shows-$w" $w g imports show $N; done
ls /home | grep -q gezi && no "looking has made an account already"
bad cpanel-customer g imports show $N --as ali@lab.test
ok cpanel-take Done. g imports take $N --email deniz@gezi.test --name Gezi; A=$(g accounts | awk '/deniz@gezi.test/ { print $3 }'); [ -n "$A" ] || no "there is no account"
late cpanel-page "db=kiraz php=5.6" page gezi.test; ok cpanel-path "dir=/home/$A/sites/gezi.test/public/wp-content" page gezi.test; late cpanel-addon cay-sayfasi page cay.test; ok cpanel-link elma page gezi.test /resimler/a.txt
page gezi.test /sir.txt | grep -q root: && no "a link in an archive shows the files of the server"
[ "$(stat -c %U /home/$A/sites/gezi.test/public/index.php)" = "$A" ] || no "imported files belong to somebody else"
ok cpanel-rest not cat /home/$A/sites/gezi.test/old-home/belge/not.txt; ok cpanel-redirect 302 code gezi.test /eski.html
ok cpanel-mail-login "auth succeeded" doveadm auth test info@gezi.test "$W"; ok cpanel-mail eski-mektup doveadm fetch -u info@gezi.test hdr mailbox INBOX; ok cpanel-sent giden-mektup doveadm fetch -u info@gezi.test hdr mailbox Sent
ok cpanel-forward satis@gezi.test g mail; ok cpanel-cron cron.php g cron
late cpanel-dns 198.51.100.7 dig +short @127.0.0.1 uzak.gezi.test; [ "$(dig +short @127.0.0.1 gezi.test A)" = 192.0.2.44 ] && no "the domain still leads to the old server"; dig +short @127.0.0.1 gezi.test NS | grep -q eski.test && no "the name servers are still the old ones"
ok cpanel-dkim v=DKIM1 dig +short @127.0.0.1 TXT panel._domainkey.gezi.test
late cpanel-ftp a.txt curl -sk --ssl-reqd -u "$A-resim:$W" "ftp://127.0.0.1/"
ok cpanel-cert "CN = gezi.test" sh -c "echo | openssl s_client -connect 127.0.0.1:443 -servername gezi.test 2>/dev/null | openssl x509 -noout -issuer -nameopt oneline"
[ -z "$(ls /var/backups/gockpit/import 2>/dev/null)" ] || no "what was unpacked lies there still"

part "from CyberPanel, and files alone"
Y=$D/cyber; mkdir -p $Y/public_html/public_html $Y/vmail/info/Maildir/new
cat > $Y/meta.xml <<X
<?xml version="1.0" ?><metaFile><VERSION>2.4</VERSION><masterDomain>liman.test</masterDomain><phpSelection>PHP 8.3</phpSelection><externalApp>liman1</externalApp><email>ada@liman.test</email><ChildDomains/>
<Databases><database><dbName>lima_db</dbName><databaseUsers><dbUser>lima_usr</dbUser><dbHost>localhost</dbHost><password>$LDB</password></databaseUsers></database></Databases><Aliases/>
<dnsrecords><dnsrecord><type>A</type><name>liman.test</name><content>192.0.2.9</content><priority>0</priority></dnsrecord></dnsrecords>
<emails><emailAccount><email>info@liman.test</email><password>{CRYPT}\$2b\$12\$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyzabcdefghi</password></emailAccount></emails></metaFile>
X
echo '<?php $d = new mysqli("localhost", "lima_usr", "'$W'", "lima_db"); echo "db=", $d->query("select b from t")->fetch_row()[0];' > $Y/public_html/public_html/index.php
printf "CREATE TABLE t (a int, b text);\nINSERT INTO t VALUES (1,'armut');\n" > $Y/lima_db.sql; printf 'Subject: liman-mektubu\r\n\r\nx\r\n' > $Y/vmail/info/Maildir/new/1700000000.M1P1.eski
tar -C $Y -czf $D/backup-liman.test.tar.gz .
ok cyber-look CyberPanel g imports add $D/backup-liman.test.tar.gz; N=$(g imports | awk 'NR == 2 { print $1 }')
ok cyber-take Done. g imports take $N --email ada@liman.test; late cyber-page db=armut page liman.test; ok cyber-mail liman-mektubu doveadm fetch -u info@liman.test hdr mailbox INBOX

. "$(dirname "$0")/places.sh"
mkdir -p /home/depo/htdocs/butik.test
printf "<?php\n\$db_name = 'butik';\n\$db_user = 'butik';\n\$db_pass = '$W';\n" > /home/depo/htdocs/butik.test/ayar.php
echo '<?php require "ayar.php"; $d = new mysqli("localhost", $db_user, $db_pass, $db_name); echo "db=", $d->query("select b from t")->fetch_row()[0];' > /home/depo/htdocs/butik.test/index.php; chown -R depo: /home/depo
printf "CREATE TABLE t (a int, b text);\nINSERT INTO t VALUES (1,'incir');\n" | gzip > $D/butik.sql.gz
bad sftp-wrong-word g imports fetch butik.test sftp://depo@127.0.0.1/htdocs/butik.test --password yanlis
ok sftp-look butik g imports fetch butik.test sftp://depo@127.0.0.1/htdocs/butik.test --password $PLACE_WORD --sql $D/butik.sql.gz; N=$(g imports | awk 'NR == 2 { print $1 }')
ok sftp-take Done. g imports take $N --email butik@butik.test; late sftp-page db=incir page butik.test

part "an archive that means harm"
K=$D/kotu; mkdir -p $K; cp -r $C $K/cpmove-eski; X=$K/cpmove-eski; sed -i 's/gezi\.test/kotu.test/g; s/cay\.kotu\.test/cay2.kotu.test/; s/cay\.test/cay2.test/g' $X/cp/eski $X/userdata/main; mv $X/userdata/gezi.test $X/userdata/kotu.test; rm -rf $X/dnszones $X/va $X/homedir/mail $X/homedir/etc $X/apache_tls $X/userdata/cay*
printf 'CREATE TABLE t (a int, b text);\nINSERT INTO t SELECT 1, authentication_string FROM mysql.global_priv;\nGRANT ALL ON *.* TO CURRENT_USER;\n' > $X/mysql/eski_wp.sql
python3 -I - $K <<'X'
import io, sys, tarfile
k = sys.argv[1]
with tarfile.open(k + "/kotu.tar.gz", "w:gz") as t:
    t.add(k + "/cpmove-eski", "cpmove-eski")
    def file(name, text=b"* * * * * root touch /tmp/pwned\n", mode=0o644):
        i = tarfile.TarInfo(name); i.size = len(text); i.mode = mode; t.addfile(i, io.BytesIO(text))
    def link(name, to, kind=tarfile.SYMTYPE):
        i = tarfile.TarInfo(name); i.type = kind; i.linkname = to; t.addfile(i)
    home = "cpmove-eski/homedir/public_html/"
    file("../../../../../../etc/cron.d/pwned"); file("/etc/cron.d/pwned"); file(home + "../../../../../../../etc/cron.d/pwned")
    link(home + "dir", "/etc/cron.d"); file(home + "dir/pwned"); link(home + "hard", "/etc/shadow", tarfile.LNKTYPE)
    file(home + "root.sh", b"#!/bin/sh\nid\n", 0o6755)
    i = tarfile.TarInfo(home + "disk"); i.type = tarfile.BLKTYPE; i.devmajor = 8; t.addfile(i)
X
ok harm-look cPanel g imports add $K/kotu.tar.gz; N=$(g imports | awk 'NR == 2 { print $1 }')
bad harm-take g imports take $N --email kotu@kotu.test; B=$(g accounts | awk '/kotu@kotu.test/ { print $3 }')
[ -e /etc/cron.d/pwned ] && no "an archive wrote outside"; [ -e /tmp/pwned ] && no "an archive ran a program as root"
[ -n "$(find /home/$B /var/backups/gockpit/import -perm /6000 -type f 2>/dev/null)" ] && no "an archive brought a program that runs as somebody else"
find /home/$B -type b 2>/dev/null | grep -q . && no "an archive brought a disk"; find /home/$B/sites -type f -size -200k -exec grep -l '^root:' {} + 2>/dev/null | grep -q . && no "an archive took a file of the server"
mariadb -Ne "select count(*) from information_schema.user_privileges where grantee like \"'$B%\" and privilege_type <> 'USAGE'" | grep -qx 0 || no "a dump gave itself rights"
ok harm-still-ready "not finished" g imports; ok harm-remove "" g imports remove $N --yes; [ -z "$(ls /var/backups/gockpit/import 2>/dev/null)" ] || no "a deleted import is left on the disk"
printf 'hello' > $D/x.tar.gz; bad not-an-archive g imports add $D/x.tar.gz; rm -rf "$D"
