#!/usr/bin/env python3
"""foreign.py FOLDER HASH: makes backups the way other panels write them, after their public documentation.
None of them comes from a real panel. HASH is the scrambled password of the mailboxes."""
import gzip, io, struct, sys, tarfile

out, word = sys.argv[1], sys.argv[2]
DB = "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19"  # "password"


def tar(files, links=()):
    b = io.BytesIO()
    with tarfile.open(fileobj=b, mode="w:gz") as t:
        for name, text in files.items():
            data = text if isinstance(text, bytes) else text.encode()
            i = tarfile.TarInfo(name)
            i.size, i.mode, i.mtime = len(data), 0o644, 1700000000
            t.addfile(i, io.BytesIO(data))
        for name, to in links:
            i = tarfile.TarInfo(name)
            i.type, i.linkname = tarfile.SYMTYPE, to
            t.addfile(i)
    return b.getvalue()


def page(db, user, host="localhost"):
    return f"""<?php
define('DB_NAME', '{db}');
define('DB_USER', '{user}');
define('DB_PASSWORD', 'password');
define('DB_HOST', '{host}');
"""


INDEX = """<?php require 'wp-config.php'; mysqli_report(MYSQLI_REPORT_OFF);
$d = new mysqli(DB_HOST, DB_USER, DB_PASSWORD, DB_NAME); echo $d->connect_error ?: 'db=' . $d->query('select b from t')->fetch_row()[0], ' in ', DB_NAME;
"""


def dump(word):
    return f"""-- MySQL dump 10.13
/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
DROP TABLE IF EXISTS `t`;
CREATE TABLE `t` (`b` varchar(50)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
INSERT INTO `t` VALUES ('{word}');
/*!50001 CREATE ALGORITHM=UNDEFINED */
/*!50013 DEFINER=`eski`@`localhost` SQL SECURITY DEFINER */
/*!50001 VIEW `v` AS select `t`.`b` AS `b` from `t` */;
"""


ZONE = """; cPanel first:110.0.0
$TTL 14400
eski.test. 86400 IN SOA ns1.host.test. root.host.test. (
        2024010100 ; serial
        3600 1800 1209600 86400 )
eski.test. 86400 IN NS ns1.host.test.
eski.test. 14400 IN A 192.0.2.10
eski.test. 14400 IN MX 0 eski.test.
www 14400 IN CNAME eski.test.
eski.test. 14400 IN TXT "v=spf1 +a +mx +ip4:192.0.2.10 ~all"
cpanel 14400 IN A 192.0.2.10
uzak 14400 IN A 192.0.2.99
"""
top = "cpmove-eski/"
cp = {
    "cp/eski": "CONTACTEMAIL=eski@mail.test\nDNS=eski.test\nIP=192.0.2.10\nPLAN=gold\nUSER=eski\n",
    "homedir_paths": "/home/eski\n",
    "userdata/main": "---\naddon_domains: \n  dukkan.test: dukkan.eski.test\nmain_domain: eski.test\nparked_domains: \n  - eski2.test\nsub_domains: \n  - dukkan.eski.test\n",
    "userdata/eski.test": "---\ndocumentroot: /home/eski/public_html\nphpversion: ea-php83\n",
    "userdata/dukkan.eski.test": "---\ndocumentroot: /home/eski/public_html/dukkan\nphpversion: ea-php83\n",
    "homedir/public_html/index.php": INDEX,
    "homedir/public_html/wp-config.php": page("eski_wp", "eski_wpu", "localhost:3306"),
    "homedir/public_html/dukkan/index.html": "dukkan-sayfasi",
    "homedir/ozel/not.txt": "beside the pages",
    "homedir/etc/eski.test/shadow": f"info:{word}:19000::::::\nzayif:$1$abc$0123456789012345678901:19000::::::\n",
    "homedir/etc/eski.test/quota": "info:524288000\n",
    "homedir/mail/eski.test/info/cur/1700000000.M1P1.host:2,S": "Subject: tasindi\n\nmerhaba\n",
    "homedir/mail/eski.test/info/.Sent/cur/1700000001.M1P1.host:2,S": gzip.compress(b"Subject: gonderildi\n\nselam\n"),
    "va/eski.test": 'satis@eski.test: info@eski.test\n*: ":fail: No Such User Here"\n',
    "mysql/eski_wp.sql": dump("elma"),
    "mysql.sql": f"GRANT USAGE ON *.* TO 'eski_wpu'@'localhost' IDENTIFIED BY PASSWORD '{DB}';\nGRANT ALL PRIVILEGES ON `eski\\_wp`.* TO 'eski_wpu'@'localhost';\n",
    "dnszones/eski.test.db": ZONE,
    "cron/eski": "MAILTO=\"\"\n15 4 * * * /usr/local/bin/php /home/eski/public_html/index.php\n",
    "proftpdpasswd": f"dosya@eski.test:{word}:1001:1001:eski:/home/eski/public_html:/bin/ftpsh\n",
}
open(out + "/cpmove-eski.tar.gz", "wb").write(tar({top + k: v for k, v in cp.items()}, [(top + "homedir/www", "public_html"), (top + "homedir/public_html/golge", "/etc/shadow")]))

cyber = f"""<?xml version="1.0" ?>
<metaFile><VERSION>2.4</VERSION><BUILD>0</BUILD><BackupWholeDir>1</BackupWholeDir><masterDomain>siber.test</masterDomain><phpSelection>PHP 8.3</phpSelection><externalApp>siber1234</externalApp><email>s@mail.test</email>
<ChildDomains/><Databases><database><dbName>sibe_wp</dbName><databaseUsers><dbUser>sibe_wp</dbUser><dbHost>localhost</dbHost><password>{DB}</password></databaseUsers></database></Databases><Aliases/>
<dnsrecords><dnsrecord><type>A</type><name>siber.test</name><content>192.0.2.20</content><priority>0</priority></dnsrecord></dnsrecords>
<emails><emailAccount><email>info@siber.test</email><password>{{CRYPT}}{word}</password></emailAccount></emails></metaFile>"""
open(out + "/backup-siber.test.tar.gz", "wb").write(tar({"./meta.xml": cyber, "./public_html/public_html/index.php": INDEX, "./public_html/public_html/wp-config.php": page("sibe_wp", "sibe_wp"), "./sibe_wp.sql": dump("armut"), "./vmail/info/Maildir/new/1700000000.M1.host": "Subject: siber\n\nx\n"}))

at = "domains/plesk.test/"
plesk = """<?xml version="1.0" encoding="UTF-8"?>
<migration-dump content-included="false" dump-version="18.0"><domain name="plesk.test" www="true"><properties><ip><ip-address>192.0.2.30</ip-address></ip><dns-zone type="master"><dnsrec src="plesk.test." type="A" dst="192.0.2.30"/></dns-zone></properties>
<mailsystem><mailusers><mailuser name="info" mailbox-enabled="true"><properties><password type="sym">$AES-128-CBC$x</password></properties><preferences><mailbox type="mdir" enabled="true"/></preferences></mailuser></mailusers></mailsystem>
<databases><database name="wordpress_1" type="mysql" version="10.6"><dbuser name="wp_u"><password type="sym">$AES$y</password></dbuser></database></databases>
<phosting www-root="httpdocs"><limits-and-permissions><scripting php_handler_id="plesk-php83-fpm"/></limits-and-permissions></phosting></domain></migration-dump>"""
open(out + "/plesk.tar.gz", "wb").write(tar({at + "backup_info_2412311200.xml": plesk, at + "backup_user-data_2412311200.tgz": tar({"httpdocs/index.php": INDEX, "httpdocs/wp-config.php": page("wordpress_1", "wp_u")}),
    at + "backup_domainmail_2412311200.tgz": tar({"info/Maildir/cur/1700000000.M1.host:2,": "Subject: plesk\n\nx\n"}), at + "databases/wordpress_1_7/backup_sqldump_2412311200.tgz": tar({"wordpress_1": dump("kiraz")})}))

# An archive that wants more than it may.
evil = dump("x") + "\\! id > /tmp/import-was-here\nsystem id > /tmp/import-was-here\nCREATE TABLE mysql.evil (a int);\n"
open(out + "/evil.tar.gz", "wb").write(tar({"cpmove-kotu/cp/kotu": "DNS=kotu.test\nUSER=kotu\n", "cpmove-kotu/userdata/main": "main_domain: kotu.test\n", "cpmove-kotu/homedir/public_html/index.html": "kotu", "../../../../tmp/import-was-here": "x", "cpmove-kotu/mysql/kotu_a.sql": evil,
    "cpmove-kotu/dnszones/kotu.test.db": "@ IN A 192.0.2.1\n$INCLUDE /etc/shadow\n"}, [("cpmove-kotu/homedir/public_html/out", "/etc"), ("cpmove-kotu/homedir/public_html/out/passwd", "x"), ("cpmove-kotu/dnszones/x.test.db", "/etc/passwd")]))
open(out + "/evil-files.tar.gz", "wb").write(tar({"index.html": "kotu", "/tmp/import-was-here": "x", "../../../../../tmp/import-was-here": "x"}, [("out", "/etc"), ("out/passwd", "x")]))
open(out + "/half.tar.gz", "wb").write(open(out + "/cpmove-eski.tar.gz", "rb").read()[:900])

# Small files that need a lot of memory: a list of a million names, and a description with millions of parts.
names = (struct.pack("<I24xH16x", 0x02014B50, 1) + b"a") * 1_000_000
open(out + "/names.zip", "wb").write(b"PK\x03\x04" + bytes(300) + names + struct.pack("<IHHHHIIH", 0x06054B50, 0, 0, 1_000_000 & 0xFFFF, 1_000_000 & 0xFFFF, len(names), 304, 0))
open(out + "/parts.tar.gz", "wb").write(tar({at + "backup_info_2412311200.xml": '<migration-dump><domain name="kotu.test">' + "<a/>" * 15_000_000 + "</domain></migration-dump>"}))
