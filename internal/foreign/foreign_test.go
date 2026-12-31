package foreign

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/boracomet/gockpit/internal/core"
)

// The archives here are built after what the makers of the panels write about them. None comes from a real panel.

type entry struct {
	name, text string
	kind       byte
	link       string
}

func pack(t *testing.T, all []entry) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, e := range all {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.text)), Typeflag: tar.TypeReg, Linkname: e.link}
		if e.kind != 0 {
			h.Typeflag = e.kind
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zst(t *testing.T, b []byte) []byte {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, _ := zstd.NewWriter(&out)
	if _, err := io.Copy(w, z); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func files2(m map[string]string) (out []entry) {
	for _, k := range sorted(m) {
		out = append(out, entry{name: k, text: m[k]})
	}
	return out
}

func open(t *testing.T, archive []byte, o Options) (string, core.Found, error) {
	t.Helper()
	dir := t.TempDir()
	if archive != nil {
		if err := os.WriteFile(filepath.Join(dir, Archive), archive, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.Most == 0 {
		o.Most = 1 << 30
	}
	f, err := Read(dir, o, func(string) {})
	return dir, f, err
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "files", name))
	if err != nil {
		t.Error(err)
	}
	return string(b)
}

func there(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, "files", name))
	return err == nil
}

const crypt6 = "$6$saltsalt$abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwx"

func cpanelArchive() map[string]string {
	return map[string]string{
		"cpmove-eski/cp/eski":                                            "CONTACTEMAIL=eski@mail.example\nDNS=eski.example\nIP=192.0.2.10\nPLAN=gold\nUSER=eski\n",
		"cpmove-eski/version":                                            "archive version: 4\n",
		"cpmove-eski/homedir_paths":                                      "/home/eski\n",
		"cpmove-eski/userdata/main":                                      "---\naddon_domains: \n  magaza.example: magaza.eski.example\nmain_domain: eski.example\nparked_domains: \n  - eski2.example\nsub_domains: \n  - blog.eski.example\n  - magaza.eski.example\n",
		"cpmove-eski/userdata/eski.example":                              "---\ndocumentroot: /home/eski/public_html\nphpversion: ea-php74\nserveralias: www.eski.example\n",
		"cpmove-eski/userdata/magaza.eski.example":                       "---\ndocumentroot: /home/eski/magaza.example/public\nphpversion: ea-php82\n",
		"cpmove-eski/userdata/blog.eski.example":                         "---\ndocumentroot: /home/eski/public_html/blog\n",
		"cpmove-eski/homedir/public_html/index.php":                      "<?php",
		"cpmove-eski/homedir/public_html/wp-config.php":                  "<?php\ndefine( 'DB_NAME', 'eski_wp' );\ndefine( 'DB_USER', 'eski_wpu' );\ndefine( 'DB_PASSWORD', 'q\\'x' );\ndefine( 'DB_HOST', 'localhost:3306' );\ndefine('WPCACHEHOME', '/home/eski/public_html/wp-content/plugins/');\n",
		"cpmove-eski/homedir/public_html/.htaccess":                      "# BEGIN WordPress\nRewriteEngine On\n# END WordPress\n",
		"cpmove-eski/homedir/public_html/blog/index.html":                "blog",
		"cpmove-eski/homedir/public_html/blog/.htaccess":                 "Deny from all\n",
		"cpmove-eski/homedir/magaza.example/public/index.php":            "<?php",
		"cpmove-eski/homedir/magaza.example/.env":                        "APP_NAME=magaza\nDB_DATABASE=eski_shop\nDB_USERNAME=eski_shop\nDB_PASSWORD=\"gizli\"\nLOG=/home/eski/magaza.example/storage/log\n",
		"cpmove-eski/homedir/gizli/ayar.txt":                             "beside the pages",
		"cpmove-eski/homedir/etc/eski.example/shadow":                    "info:" + crypt6 + ":19000::::::\neskiparola:$1$abc$defghijklmnopqrstuvwxy:19000::::::\n",
		"cpmove-eski/homedir/etc/eski.example/quota":                     "info:524288000\n",
		"cpmove-eski/homedir/mail/eski.example/info/cur/1.M1:2,S":        "Subject: selam\n\nmerhaba",
		"cpmove-eski/homedir/mail/eski.example/info/dovecot.index":       "x",
		"cpmove-eski/homedir/mail/eski.example/info/.Isler/cur/2.M2:2,S": "Subject: is\n\nis",
		"cpmove-eski/va/eski.example":                                    "satis@eski.example: a@else.example,b@else.example\n*: \":fail: No Such User Here\"\ninfo@eski.example: c@else.example\nbot@eski.example: \"|/home/eski/bot.php\"\n",
		"cpmove-eski/mysql/eski_wp.sql":                                  "-- dump\nCREATE DATABASE `eski_wp`;\nUSE `eski_wp`;\nCREATE TABLE a (b text) COLLATE=utf8mb4_0900_ai_ci;\nINSERT INTO a VALUES ('USE utf8mb4_0900_ai_ci');\n",
		"cpmove-eski/mysql/eski_shop.sql":                                "CREATE TABLE s (b int);\n",
		"cpmove-eski/mysql/eski_lost.sql":                                "CREATE TABLE l (b int);\n",
		"cpmove-eski/mysql.sql":                                          "GRANT USAGE ON *.* TO 'eski'@'localhost' IDENTIFIED BY PASSWORD '*AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA';\nGRANT USAGE ON *.* TO 'eski_wpu'@'localhost' IDENTIFIED BY PASSWORD '*BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB';\nGRANT ALL PRIVILEGES ON `eski\\_wp`.* TO 'eski'@'localhost';\nGRANT ALL PRIVILEGES ON `eski\\_wp`.* TO 'eski_wpu'@'localhost';\nGRANT ALL PRIVILEGES ON `eski\\_shop`.* TO 'eski_shop'@'localhost';\nGRANT ALL PRIVILEGES ON `eski\\_lost`.* TO 'eski_lost'@'localhost';\n",
		"cpmove-eski/dnszones/eski.example.db":                           "; cPanel\n$TTL 14400\n@ 86400 IN SOA ns1.host.example. root.host.example. (\n 2024010100 ; serial\n 3600 1800 1209600 86400 )\n@ 86400 IN NS ns1.host.example.\n@ IN A 192.0.2.10\nmail IN CNAME eski.example.\nwww 14400 IN CNAME eski.example.\n@ IN MX 0 eski.example.\n@ IN TXT \"v=spf1 +a +mx +ip4:192.0.2.10 ~all\"\ndefault._domainkey IN TXT \"v=DKIM1; k=rsa; p=AAA\" \"BBB\"\ncpanel IN A 192.0.2.10\nuzak IN A 198.51.100.9\n_sip._tcp IN SRV 1 2 5060 sip.else.example.\n",
		"cpmove-eski/cron/eski":                                          "MAILTO=\"x@y.example\"\nSHELL=/bin/bash\n*/5 * * * * /usr/local/bin/php /home/eski/magaza.example/artisan schedule:run\n@daily rm -f /home/eski/public_html/x\n",
		"cpmove-eski/proftpdpasswd":                                      "eski:" + crypt6 + ":1001:1001:eski:/home/eski:/bin/ftpsh\nkadir@eski.example:" + crypt6 + ":1001:1001:eski:/home/eski/public_html/blog:/bin/ftpsh\n",
	}
}

func TestCPanel(t *testing.T) {
	all := files2(cpanelArchive())
	all = append(all, entry{name: "cpmove-eski/homedir/www", kind: tar.TypeSymlink, link: "public_html"})
	dir, f, err := open(t, pack(t, all), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != "cpanel" || f.Name != "eski" || f.Parcel.Owner.Email != "eski@mail.example" || !slices.Equal(f.Parcel.IPs, []string{"192.0.2.10"}) {
		t.Errorf("%+v", f)
	}
	by := map[string]core.ParcelSite{}
	for _, s := range f.Parcel.Sites {
		by[s.Domain] = s
	}
	if len(by) != 3 || by["eski.example"].PHP.Version != "7.4" || by["magaza.example"].PHP.Version != "8.2" || by["magaza.example"].Public != "public" || !slices.Equal(by["eski.example"].Aliases, []string{"eski2.example"}) {
		t.Errorf("sites: %+v", f.Parcel.Sites)
	}
	if by["blog.eski.example"].Web != "apache" || by["eski.example"].Web != "" {
		t.Error("only the site with rules of its own needs Apache")
	}
	for _, n := range []string{"home/sites/eski.example/public/index.php", "home/sites/eski.example/gizli/ayar.txt", "home/sites/magaza.example/.env", "home/sites/magaza.example/public/index.php", "home/sites/blog.eski.example/public/index.html", "mail/eski.example/info/Maildir/cur/1.M1:2,S", "mail/eski.example/info/Maildir/subscriptions"} {
		if !there(dir, n) {
			t.Error("missing", n)
		}
	}
	for _, n := range []string{"home/sites/eski.example/public/blog", "home/sites/eski.example/etc", "home/sites/eski.example/mail", "home/sites/eski.example/www", "mail/eski.example/info/Maildir/dovecot.index"} {
		if there(dir, n) {
			t.Error("must not be there:", n)
		}
	}
	m := f.Parcel.Mail
	if len(m) != 1 || len(m[0].Boxes) != 2 || m[0].Boxes[0].Hash != crypt6 || m[0].Boxes[0].Quota != 500 || m[0].Boxes[1].Hash != "" || !slices.Equal(f.Boxes, []string{"eskiparola@eski.example"}) {
		t.Errorf("mail: %+v %v", m, f.Boxes)
	}
	if len(m[0].Aliases) != 1 || m[0].Aliases[0].From != "satis@eski.example" || len(m[0].Aliases[0].To) != 2 {
		t.Errorf("forwards: %+v", m[0].Aliases)
	}
	if !slices.Equal(f.Lost, []string{"eski_lost"}) {
		t.Error("lost:", f.Lost)
	}
	sql := read(t, dir, "meta/databases/mariadb-eski_wp.sql")
	if strings.Contains(sql, "CREATE DATABASE") || strings.Contains(sql, "\nUSE `") || strings.Contains(sql, "COLLATE=utf8mb4_0900") || !strings.Contains(sql, "('USE utf8mb4_0900_ai_ci')") {
		t.Error(sql)
	}
	z := f.Parcel.Zones
	if len(z) != 1 {
		t.Fatal("zones:", z)
	}
	has := func(r core.Record) {
		t.Helper()
		if !slices.ContainsFunc(z[0].Records, func(o core.Record) bool {
			return o.Name == r.Name && o.Type == r.Type && o.Value == r.Value && o.Prio == r.Prio
		}) {
			t.Errorf("no %+v in %+v", r, z[0].Records)
		}
	}
	has(core.Record{Name: "uzak", Type: "A", Value: "198.51.100.9"})
	has(core.Record{Name: "www", Type: "CNAME", Value: "eski.example"})
	has(core.Record{Name: "@", Type: "MX", Value: "eski.example"})
	has(core.Record{Name: "@", Type: "TXT", Value: "v=spf1 +a +mx +ip4:192.0.2.10 ~all"})
	has(core.Record{Name: "_sip._tcp", Type: "SRV", Value: "2 5060 sip.else.example", Prio: 1})
	for _, r := range z[0].Records {
		if r.Name == "cpanel" || r.Type == "NS" || strings.Contains(r.Name, "_domainkey") {
			t.Errorf("%+v belongs to the old server", r)
		}
	}
	if len(f.Parcel.Jobs) != 2 || f.Parcel.Jobs[0].Site != by["magaza.example"].ID || f.Parcel.Jobs[1].Site != by["eski.example"].ID {
		t.Errorf("jobs: %+v", f.Parcel.Jobs)
	}

	for _, account := range []string{"yeni", "baska"} { // the second time it goes to somebody else
		f, err = Fit(dir, account, []string{"x_wp"})
		if err != nil {
			t.Fatal(err)
		}
		wp := read(t, dir, "home/sites/eski.example/public/wp-config.php")
		for _, want := range []string{"'DB_NAME', '" + account + "_wp'", "'DB_USER', '" + account + "_wpu'", `'DB_PASSWORD', 'q\'x'`, "'DB_HOST', 'localhost' )", "'/home/" + account + "/sites/eski.example/public/wp-content/plugins/'"} {
			if !strings.Contains(wp, want) {
				t.Errorf("no %s in %s", want, wp)
			}
		}
		env := read(t, dir, "home/sites/magaza.example/.env")
		if want := "APP_NAME=magaza\nDB_DATABASE=" + account + "_shop\nDB_USERNAME=" + account + "_shop\nDB_PASSWORD=\"gizli\"\nLOG=/home/" + account + "/sites/magaza.example/storage/log\n"; env != want {
			t.Errorf("%s", env)
		}
		var s struct{ DB map[string]string }
		if err := json.Unmarshal([]byte(read(t, dir, "meta/secrets.json")), &s); err != nil {
			t.Fatal(err)
		}
		if s.DB["mariadb "+account+"_wpu"] != "*"+strings.Repeat("B", 40) || s.DB["mariadb "+account+"_shop"] != nativeHash("gizli") {
			t.Error(s.DB)
		}
		if j := f.Parcel.Jobs[0].Command; j != "php /home/"+account+"/sites/magaza.example/artisan schedule:run" {
			t.Error(j)
		}
		if x := f.Parcel.FTP; len(x) != 1 || x[0].Name != account+"-kadir" || x[0].Path != "sites/blog.eski.example/public" {
			t.Errorf("%+v", x)
		}
		for _, d := range f.Parcel.Databases {
			if !strings.HasPrefix(d.Name, account+"_") || !strings.HasPrefix(d.User, account+"_") || !there(dir, "meta/databases/"+d.File()) {
				t.Errorf("%+v", d)
			}
			if d.Name == account+"_shop" && d.Site != by["magaza.example"].ID {
				t.Errorf("%+v belongs to the shop", d)
			}
		}
	}
	if there(dir, "../archive") || there(dir, "../raw") {
		t.Error("the archive is still there")
	}
}

func TestCyberPanel(t *testing.T) {
	meta := `<?xml version="1.0" ?>
<metaFile><VERSION>2.4</VERSION><BackupWholeDir>1</BackupWholeDir><masterDomain>siber.example</masterDomain><phpSelection>PHP 8.1</phpSelection><externalApp>siber1234</externalApp>
<email>sahibi@siber.example</email>
<ChildDomains><domain><domain>alt.siber.example</domain><phpSelection>PHP 8.0</phpSelection><path>/home/siber.example/alt.siber.example</path></domain></ChildDomains>
<Databases><database><dbName>sibe_wp</dbName><databaseUsers><dbUser>sibe_wp</dbUser><dbHost>localhost</dbHost><password>*CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC</password></databaseUsers></database></Databases>
<Aliases><alias>siber2.example</alias></Aliases>
<dnsrecords><dnsrecord><type>A</type><name>siber.example</name><content>192.0.2.20</content><priority>0</priority></dnsrecord><dnsrecord><type>MX</type><name>siber.example</name><content>mail.siber.example</content><priority>10</priority></dnsrecord></dnsrecords>
<emails><emailAccount><email>info@siber.example</email><password>{CRYPT}$2y$05$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234</password></emailAccount></emails>
</metaFile>`
	_, f, err := open(t, pack(t, files2(map[string]string{
		"./meta.xml": meta, "./public_html/public_html/index.php": "<?php", "./public_html/alt.siber.example/index.html": "alt", "./public_html/logs/a.log": "x",
		"./sibe_wp.sql": "CREATE TABLE a (b int);\n", "./vmail/info/Maildir/new/1": "Subject: x\n\ny",
	})), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != "cyberpanel" || len(f.Parcel.Sites) != 2 || f.Parcel.Sites[0].PHP.Version != "8.1" || !slices.Equal(f.Parcel.Sites[0].Aliases, []string{"siber2.example"}) || len(f.Parcel.Databases) != 1 || len(f.Lost) != 0 {
		t.Errorf("%+v", f.Parcel)
	}
	if m := f.Parcel.Mail; len(m) != 1 || !strings.HasPrefix(m[0].Boxes[0].Hash, "{BLF-CRYPT}$2y$") {
		t.Errorf("%+v", m)
	}
	if len(f.Parcel.Zones) != 1 || len(f.Parcel.Zones[0].Records) != 2 {
		t.Errorf("%+v", f.Parcel.Zones)
	}
}

func TestPlesk(t *testing.T) {
	web := pack(t, files2(map[string]string{"httpdocs/index.php": "<?php", "httpdocs/wp-config.php": "define('DB_NAME', 'wordpress_1');\ndefine('DB_USER', 'wp_u');\ndefine('DB_PASSWORD', 'abc');\n", "dukkan.example/index.html": "d", "logs/x": "y"}))
	mail := pack(t, files2(map[string]string{"info/Maildir/cur/1:2,": "Subject: a\n\nb"}))
	dump := pack(t, files2(map[string]string{"wordpress_1": "CREATE TABLE a (b int);\n"}))
	info := `<?xml version="1.0" encoding="UTF-8"?>
<migration-dump content-included="false" dump-version="18.0"><admin><clients><client name="musteri"><pinfo name="email">m@plesk.example</pinfo></client></clients></admin>
<domain name="plesk.example" www="true"><properties><ip><ip-type>shared</ip-type><ip-address>192.0.2.30</ip-address></ip>
<dns-zone type="master"><dnsrec src="plesk.example." type="A" dst="192.0.2.30"/><dnsrec src="plesk.example." type="MX" dst="mail.plesk.example." opt="10"/><dnsrec src="www.plesk.example." type="CNAME" dst="plesk.example."/></dns-zone></properties>
<mailsystem><mailusers><mailuser name="info" mailbox-quota="104857600" mailbox-enabled="true"><properties><password type="sym">$AES-128-CBC$x</password></properties><preferences><mailbox type="mdir" enabled="true"/></preferences></mailuser>
<mailuser name="satis" mailbox-enabled="false" forwarding-enabled="true"><preferences><forwarding>a@else.example</forwarding></preferences></mailuser></mailusers></mailsystem>
<databases><database name="wordpress_1" type="mysql" version="10.6"><dbuser name="wp_u"><password type="sym">$AES$y</password></dbuser></database><database name="pg" type="postgresql"/></databases>
<phosting www-root="httpdocs"><preferences><sysuser name="musteri_ftp"/></preferences><limits-and-permissions><scripting php_handler_id="plesk-php82-fpm"/></limits-and-permissions>
<sites><site name="dukkan.example"><phosting www-root="dukkan.example"/></site></sites></phosting></domain></migration-dump>`
	at := "domains/plesk.example/"
	_, f, err := open(t, pack(t, []entry{
		{name: "backup_info_2412311200.xml", text: "<?xml version=\"1.0\"?><migration-dump><domain name=\"plesk.example\"/></migration-dump>"},
		{name: at + "backup_info_2412311200.xml", text: info},
		{name: at + "backup_user-data_2412311200.tzst", text: string(zst(t, web))},
		{name: at + "backup_domainmail_2412311200.tgz", text: string(mail)},
		{name: at + "databases/wordpress_1_7/backup_sqldump_2412311200.tgz", text: string(dump)},
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != "plesk" || len(f.Parcel.Sites) != 2 || f.Parcel.Sites[0].PHP.Version != "8.2" || f.Parcel.Owner.Email != "m@plesk.example" || !slices.Equal(f.Parcel.IPs, []string{"192.0.2.30"}) {
		t.Errorf("%+v", f)
	}
	if d := f.Parcel.Databases; len(d) != 1 || d[0].User != "wp_u" || d[0].Site != f.Parcel.Sites[0].ID || len(f.Lost) != 0 {
		t.Errorf("the password stands in wp-config.php: %+v %v", d, f.Lost)
	}
	if m := f.Parcel.Mail; len(m) != 1 || len(m[0].Boxes) != 1 || m[0].Boxes[0].Quota != 100 || len(m[0].Aliases) != 1 || len(f.Boxes) != 1 {
		t.Errorf("%+v", m)
	}
	if len(f.Parcel.Zones) != 1 || len(f.Parcel.Zones[0].Records) != 3 {
		t.Errorf("%+v", f.Parcel.Zones)
	}
}

func TestWebsite(t *testing.T) {
	a := pack(t, files2(map[string]string{"home/x/htdocs/site.example/index.php": "<?php", "home/x/htdocs/site.example/wp-config.php": "define('DB_NAME', 'wp1');\ndefine('DB_USER', 'u1');\ndefine('DB_PASSWORD', 'p');", "home/x/htdocs/site.example/yedek.sql": "CREATE TABLE a (b int);\n"}))
	first, _, err := open(t, a, Options{})
	if !errors.Is(err, ErrDomain) {
		t.Error("the domain has to be asked for:", err)
	}
	if f, err := Read(first, Options{Most: 1 << 20, Domain: "site.example"}, func(string) {}); err != nil || len(f.Parcel.Sites) != 1 {
		t.Errorf("the same archive again, now with the domain: %+v %v", f.Parcel.Sites, err)
	}
	dir, f, err := open(t, a, Options{Domain: "site.example"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Parcel.Databases) != 1 || f.Parcel.Databases[0].Name != "wp1" || len(f.Lost) != 0 || !there(dir, "home/sites/site.example/public/index.php") || there(dir, "home/sites/site.example/public/yedek.sql") {
		t.Errorf("%+v", f)
	}
	if err := os.WriteFile(filepath.Join(dir, Dump), []byte("CREATE TABLE late (b int);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err = Add(dir, Options{Most: 1 << 20}, func(string) {}); err != nil || len(f.Parcel.Databases) != 2 || f.Parcel.Databases[1].Name != "db" {
		t.Errorf("a second dump: %+v %v", f.Parcel.Databases, err)
	}
	if f, err = Fit(dir, "ali", []string{"ali_db"}); err != nil || f.Parcel.Databases[0].Name != "ali_wp1" || f.Parcel.Databases[0].User != "ali_u1" || f.Parcel.Databases[1].Name != "ali_db_2" {
		t.Errorf("%+v %v", f.Parcel.Databases, err)
	}
	dir, f, err = open(t, pack(t, files2(map[string]string{"app/artisan": "x", "app/public/index.php": "<?php", "app/bin/x": "y"})), Options{Domain: "app.example"})
	if err != nil || f.Parcel.Sites[0].Public != "public" || !there(dir, "home/sites/app.example/artisan") || !there(dir, "home/sites/app.example/bin/x") {
		t.Errorf("%+v %v", f, err)
	}
	if _, _, err := open(t, []byte("not an archive at all"), Options{Domain: "a.example"}); err == nil {
		t.Error("text is no archive")
	}
}

// TestHostile: nothing of an archive may reach a place outside its folder, or fill the disk.
func TestHostile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	evil := []entry{
		{name: "s/index.php", text: "<?php"},
		{name: "../../../escape", text: "x"},
		{name: "/etc/escape", text: "x"},
		{name: "s/abs", kind: tar.TypeSymlink, link: outside},
		{name: "s/up", kind: tar.TypeSymlink, link: "../../../../../../etc"},
		{name: "s/ok", kind: tar.TypeSymlink, link: "index.php"},
		{name: "s/dir", kind: tar.TypeSymlink, link: "."},
		{name: "s/up/passwd", text: "x"},
		{name: "s/hard", kind: tar.TypeLink, link: outside},
		{name: "s/dev", kind: tar.TypeChar},
		{name: "s/fifo", kind: tar.TypeFifo},
		{name: "s/index.php/below", text: "x"},
	}
	dir, f, err := open(t, pack(t, evil), Options{Domain: "e.example"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Notes) == 0 {
		t.Error("nobody is told that parts were left out")
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Error(err)
			return nil
		}
		if !d.IsDir() && !d.Type().IsRegular() && d.Type()&fs.ModeSymlink == 0 {
			t.Error("a device or pipe:", p)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if to, _ := os.Readlink(p); filepath.IsAbs(to) || strings.Contains(to, "..") {
				t.Error("a link that leads out:", p, to)
			}
		}
		if st, err := d.Info(); err == nil && st.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
			t.Error("setuid:", p)
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Error("a file left its folder")
	}
	if _, _, err := open(t, pack(t, []entry{{name: "a/index.php", text: strings.Repeat("0", 3<<20)}}), Options{Domain: "e.example", Most: 1 << 20}); !errors.Is(err, errTooBig) {
		t.Error("an archive that grows:", err)
	}
	b := pack(t, files2(cpanelArchive()))
	if _, _, err := open(t, b[:len(b)/2], Options{}); err == nil {
		t.Error("half an archive")
	}
	// Names from its lists are names of files too.
	c := cpanelArchive()
	c["cpmove-eski/userdata/main"] = "main_domain: ../../../etc/passwd\n"
	if _, _, err := open(t, pack(t, files2(c)), Options{}); err == nil {
		t.Error("a path is no domain")
	}
	c = cpanelArchive()
	c["cpmove-eski/userdata/eski.example"] = "documentroot: /home/eski/../../../../etc\n"
	c["cpmove-eski/homedir/etc/eski.example/shadow"] = "../../../x:" + crypt6 + ":1\ninfo:" + crypt6 + "\\n:evil:1\n"
	if _, f, err := open(t, pack(t, files2(c)), Options{}); err != nil {
		t.Error(err)
	} else {
		for _, m := range f.Parcel.Mail {
			for _, b := range m.Boxes {
				if strings.ContainsAny(b.Address, "/\\") {
					t.Error(b.Address)
				}
			}
		}
	}
}

func TestNewName(t *testing.T) {
	for in, want := range map[string]string{"old_wp": "ali_wp", "OLD_WP": "ali_wp", "wordpress": "ali_wordpress", "a-b.c": "ali_a_b_c", "ali_x": "ali_x", "___": "ali_db", "x;DROP": "ali_x_drop"} {
		if got := NewName("ali", "old", in); got != want || core.DBName("name", got) != nil {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestMailHash(t *testing.T) {
	for in, want := range map[string]string{
		crypt6: crypt6, "{SHA512-CRYPT}" + crypt6: crypt6, "$5$saltsalt$abcdefghijklmnopqrstuvwxyz": "{SHA256-CRYPT}$5$saltsalt$abcdefghijklmnopqrstuvwxyz",
		"$1$abc$defghijklmnopqrstuvwxyz": "", "{PLAIN}geheim": "", crypt6 + ":x": "", crypt6 + "\n": crypt6, "": "", "!!": "",
	} {
		if got := MailHash(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
