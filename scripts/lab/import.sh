# import.sh: a part of check.sh. Accounts and websites come in from archives of other panels (built after their
# documentation by foreign.py, none is from a real panel) and from another server over SFTP and FTP.
part "imports from other panels"
F=/root/foreign; mkdir -p $F; python3 -I "$(dirname "$0")/foreign.py" $F "$(openssl passwd -6 Eski-Parola-2026x)" || no "the archives cannot be made"
ok guest-plan "" g plans add Genis --domains 20; ok guest Password g accounts add goc@lab.test --plan Genis --role customer --name Goc --account goc
c() { g "$@" --as goc@lab.test; }
ok cpanel-read "info@eski.test" c import file $F/cpmove-eski.tar.gz; ok cpanel-weak "zayif@eski.test: needs a new password" c import show; ok cpanel-links "left out" c import show
bad import-neighbour g import show --user goc@lab.test --as ali@lab.test; bad import-server-file g api POST /import/fetch '{"kind":"file","path":"/etc/shadow"}' --as goc@lab.test
ok cpanel Done. c import start
late cpanel-page "db=elma in goc_wp" page eski.test; ok cpanel-view elma g databases query goc_wp "select b from v"; ok cpanel-addon dukkan-sayfasi page dukkan.test; [ -e /home/goc/sites/eski.test/ozel/not.txt ] || no "what lay beside the pages is missing"
[ -e /home/goc/sites/eski.test/public/golge ] && no "a link to /etc/shadow came along"; [ "$(stat -c %U /home/goc/sites/eski.test/public/index.php)" = goc ] || no "the files do not belong to the account"
ok cpanel-login "auth succeeded" doveadm auth test info@eski.test Eski-Parola-2026x; ok cpanel-mail "tasindi" doveadm fetch -u info@eski.test hdr mailbox INBOX; ok cpanel-mail-gz "selam" doveadm fetch -u info@eski.test text mailbox Sent
late cpanel-dns 192.0.2.99 dig +short @127.0.0.1 uzak.eski.test; ok cpanel-dns-here "$(hostname -I | awk '{ print $1 }')" dig +short @127.0.0.1 eski.test; ok cpanel-dkim "v=DKIM1" dig +short @127.0.0.1 TXT panel._domainkey.eski.test
dig +short @127.0.0.1 cpanel.eski.test | grep -q . && no "a name of the old panel is still there"
ok cpanel-forward satis@eski.test c mail; ok cpanel-cron "15 4" sh -c "cat /etc/gockpit/state/cron/*"; ok cpanel-cron-path "/home/goc/sites/eski.test/public" sh -c "cat /etc/gockpit/state/cron/*"
late cpanel-ftp wp-config.php curl -sk --ssl-reqd -u goc-dosya:Eski-Parola-2026x "ftp://127.0.0.1/"
ls -A /var/backups/gockpit/import | grep -q . && no "what was unpacked stays on the disk"
ok cyberpanel-read "siber.test" c import file $F/backup-siber.test.tar.gz; ok cyberpanel Done. c import start; late cyberpanel-page "db=armut in goc_" page siber.test
ok cyberpanel-login "auth succeeded" doveadm auth test info@siber.test Eski-Parola-2026x; ok cyberpanel-mail "Subject: siber" doveadm fetch -u info@siber.test hdr mailbox INBOX
ok plesk-read "info@plesk.test: needs a new password" c import file $F/plesk.tar.gz; ok plesk Done. c import start; late plesk-page "db=kiraz in goc_" page plesk.test; ok plesk-mail "Subject: plesk" doveadm fetch -u info@plesk.test hdr mailbox INBOX
c import file $F/evil.tar.gz > /tmp/evil 2>&1; grep -q "left out" /tmp/evil || no "nobody is told what was left out: $(tail -c 300 /tmp/evil)"; c import start > /tmp/evil 2>&1
ok evil-files "left out" c import file $F/evil-files.tar.gz --domain kotu2.test; ok evil-files-taken Done. c import start
for w in /tmp/import-was-here /home/goc/sites/kotu.test/public/out /home/goc/sites/kotu2.test/public/out; do [ -e $w ] && [ "$(stat -c %U $w)" != goc ] && no "an archive reached $w"; done
[ -z "$(mariadb -Ne "select table_name from information_schema.tables where table_schema='mysql' and table_name='evil'")" ] || no "a dump wrote into another database"
dig +short @127.0.0.1 x.test ANY | grep -q root && no "a file of the server is in the DNS"
bad half c import file $F/half.tar.gz; bad nonsense c import file /etc/hostname --domain a.test; c import drop > /dev/null 2>&1

part "imports from another server"
rm -f /run/nologin; getent passwd uzak > /dev/null || useradd -m -s /bin/bash uzak; echo "uzak:Uzak-Parola-2026x" | chpasswd; mkdir -p /home/uzak/htdocs/bulut.test; cp /home/goc/sites/plesk.test/public/index.php /home/uzak/htdocs/bulut.test/
sed "s/goc_[a-z0-9_]*/bulutdb/" /home/goc/sites/plesk.test/public/wp-config.php > /home/uzak/htdocs/bulut.test/wp-config.php; chown -R uzak: /home/uzak
S="--domain bulut.test --login uzak --password Uzak-Parola-2026x"
ok guest-inside "server on the internet" c import from sftp 127.0.0.1 htdocs/bulut.test $S
bad wrong-word-there g import from sftp 127.0.0.1 htdocs/bulut.test --domain bulut.test --login uzak --password yanlis --user goc@lab.test
ok sftp-read bulut.test g import from sftp 127.0.0.1 htdocs/bulut.test $S --user goc@lab.test
printf "CREATE TABLE t (b text);\nINSERT INTO t VALUES ('visne');\n" > /root/bulut.sql; ok add-dump "" c import database /root/bulut.sql; ok dump-named bulutdb c import show
ok sftp Done. c import start; late sftp-page "db=visne in goc_bulutdb" page bulut.test
journalctl -u gockpit -u gockpit-engine --no-pager | grep -q "Uzak-Parola" && no "a password is in the log"; g api GET "/import" | grep -q "Uzak-Parola" && no "a password came back"
ok ftp-read "ftp.test" g import from ftp 127.0.0.1 / --domain ftp.test --login goc-dosya --password Eski-Parola-2026x --user goc@lab.test; ok ftp-found index.php sh -c 'find /var/backups/gockpit/import -name index.php'
ok ftp-drop "" c import drop; userdel -r uzak 2>/dev/null; ok guest-out "" g accounts remove goc@lab.test --yes; ok guest-plan-out "" g plans remove Genis --yes
