package engine

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// The archives here are made after the public documentation and source of those panels. None of them came from a real one.

type entry struct {
	name, body string
	kind       byte
	to         string
}

func packed(t *testing.T, all []entry) string {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, e := range all {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: e.kind, Linkname: e.to, ModTime: time.Unix(1700000000, 0)}
		if e.kind == 0 {
			h.Typeflag = tar.TypeReg
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// stageWith makes an import with an archive in it.
func stageWith(t *testing.T, files map[string]string) string {
	t.Helper()
	stageDir = t.TempDir()
	const word = "abcdefghijklmnop"
	if err := os.Mkdir(stageDir+"/"+word, 0o700); err != nil {
		t.Fatal(err)
	}
	for n, s := range files {
		if err := os.WriteFile(stageDir+"/"+word+"/"+n, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return word
}

func unpackAndLook(t *testing.T, domain string, files map[string]string) (string, Found) {
	t.Helper()
	word := stageWith(t, files)
	out, err := lookImport(t.Context(), word, domain, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"raw", "raw-site", "raw-plesk", "sql", "archive", "dump"} {
		if exists(stageDir + "/" + word + "/" + d) {
			t.Errorf("%s is still there", d)
		}
	}
	return word, out.(Found)
}

// tree lists the files of an import, links with their goal.
func tree(t *testing.T, word string) map[string]string {
	t.Helper()
	out := map[string]string{}
	at := stageDir + "/" + word + "/files"
	err := fs.WalkDir(os.DirFS(at), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			to, err := os.Readlink(at + "/" + p)
			out[p] = "→ " + to
			return err
		}
		raw, err := os.ReadFile(at + "/" + p)
		out[p] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func english(notes []core.Text) string {
	var b strings.Builder
	for _, n := range notes {
		b.WriteString(n.EN + "\n")
	}
	return b.String()
}

func TestUnpackHostile(t *testing.T) {
	open := func(t *testing.T) (*unpacker, string) {
		dir := t.TempDir()
		if err := os.Mkdir(dir+"/in", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/secret", []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(dir + "/in")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		return &unpacker{root: root, left: 1 << 20, files: 1000, links: map[string]string{}}, dir
	}
	bad := []entry{
		{name: "../out", body: "x"}, {name: "a/../../out", body: "x"}, {name: "/abs", body: "absolute"},
		{name: "link", kind: tar.TypeSymlink, to: ".."}, {name: "link/out", body: "through"},
		{name: "hard", kind: tar.TypeLink, to: "../secret"}, {name: "hard2", kind: tar.TypeLink, to: "/abs"},
		{name: "dev", kind: tar.TypeBlock}, {name: "pipe", kind: tar.TypeFifo},
		{name: "file", body: "1"}, {name: "file/below", body: "2"}, {name: "dir/x", body: "3"}, {name: "dir", body: "4"},
		{name: strings.Repeat("d/", 100) + "deep", body: "x"}, {name: strings.Repeat("n", 300), body: "x"},
		{name: "good", body: "good"},
	}
	u, dir := open(t)
	if err := u.root.WriteFile("a.tgz", []byte(packed(t, bad)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := u.archive("a.tgz", "raw", nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	_ = fs.WalkDir(u.root.FS(), "raw", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			got = append(got, p)
			if !d.Type().IsRegular() {
				t.Errorf("%s is not a file", p)
			}
		}
		return err
	})
	if want := []string{"raw/abs", "raw/dir/x", "raw/file", "raw/good", "raw/hard2", "raw/link/out"}; !slices.Equal(got, want) {
		t.Errorf("unpacked %v", got)
	}
	if exists(dir + "/out") {
		t.Error("a file landed outside")
	}
	if u.links["raw/link"] != ".." || u.odd < 8 {
		t.Errorf("links %v, left out %d", u.links, u.odd)
	}

	// An end to sizes and numbers, whatever the archive says about itself.
	u, _ = open(t)
	if err := u.root.WriteFile("a.tgz", []byte(packed(t, []entry{{name: "zeros", body: strings.Repeat("\x00", 2<<20)}})), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := u.archive("a.tgz", "raw", nil); !errors.Is(err, errTooMuch) {
		t.Errorf("too big: %v", err)
	}
	u, _ = open(t)
	u.files = 3
	if err := u.root.WriteFile("a.tgz", []byte(packed(t, []entry{{name: "1"}, {name: "2"}, {name: "3"}, {name: "4"}})), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := u.archive("a.tgz", "raw", nil); !errors.Is(err, errTooMany) {
		t.Errorf("too many: %v", err)
	}
	for _, junk := range []string{"", "x", "\x1f\x8b", "\x28\xb5\x2f\xfd" + strings.Repeat("\xff", 40), "PK\x03\x04" + strings.Repeat("x", 100), strings.Repeat("no archive ", 100)} {
		u, _ = open(t)
		_ = u.root.WriteFile("a", []byte(junk), 0o600)
		if err := u.archive("a", "raw", nil); err == nil {
			t.Errorf("%.10q opens", junk)
		}
	}

	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range map[string]string{`..\out`: "x", `win\file.txt`: "windows", "../up": "x", "plain": "plain"} {
		w, _ := z.Create(n)
		_, _ = w.Write([]byte(s))
	}
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(fs.ModeSymlink | 0o777)
	w, _ := z.CreateHeader(h)
	_, _ = w.Write([]byte("/etc/passwd"))
	_ = z.Close()
	u, dir = open(t)
	_ = u.root.WriteFile("a.zip", b.Bytes(), 0o600)
	if err := u.archive("a.zip", "raw", nil); err != nil {
		t.Fatal(err)
	}
	if !exists(dir+"/in/raw/win/file.txt") || !exists(dir+"/in/raw/plain") || exists(dir+"/out") || exists(dir+"/up") || exists(dir+"/in/raw/link") || u.links["raw/link"] != "/etc/passwd" {
		t.Errorf("zip: %v", u.links)
	}
}

const hash6 = "$6$saltsalt$" + "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefgh"

func TestCPanel(t *testing.T) {
	cert, key, err := wire.SelfSigned([]string{"kahve.example", "www.kahve.example"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	const wp = "<?php\r\ndefine( 'DB_NAME', 'eski_wp' );\r\ndefine('DB_USER', 'eski_u');\ndefine('DB_PASSWORD', 'gizli\\'pw');\n$dir = '/home/eski/public_html/wp-content'; $x = '/home/eski/public_html2';\n$other = 'eski_wp_backup';\n"
	top := "cpmove-eski/"
	word, f := unpackAndLook(t, "", map[string]string{"archive": packed(t, []entry{
		{name: top + "version", body: "pkgacct version: 10\n"},
		{name: top + "cp/eski", body: "CONTACTEMAIL=ali@posta.example\nDNS=kahve.example\nIP=192.0.2.7\nPLAN=gold\n"},
		{name: top + "homedir_paths", body: "/home/eski\n"},
		{name: top + "userdata/main", body: "--- \naddon_domains: \n  cay.example: cay.kahve.example\nmain_domain: kahve.example\nparked_domains: \n  - kahve2.example\nsub_domains: \n  - blog.kahve.example\n  - cay.kahve.example\n"},
		{name: top + "userdata/kahve.example", body: "documentroot: /home/eski/public_html\nphpversion: ea-php81\n"},
		{name: top + "userdata/cay.kahve.example", body: "documentroot: /home/eski/public_html/cay.example\nphpversion: ea-php74\ncustomlog: \n  - \n    format: combined\n"},
		{name: top + "userdata/blog.kahve.example", body: "documentroot: /home/eski/laravel/public\n"},
		{name: top + "homedir/public_html/wp-config.php", body: wp},
		{name: top + "homedir/public_html/.htaccess", body: "# php -- BEGIN cPanel-generated handler, do not edit\n<IfModule mime_module>\n  AddHandler application/x-httpd-ea-php81 .php\n</IfModule>\n# php -- END cPanel-generated handler, do not edit\nphp_value memory_limit 256M\nAuthUserFile \"/home/eski/.htpasswds/public_html/passwd\"\nRequire valid-user\n"},
		{name: top + "homedir/.htpasswds/public_html/passwd", body: "ali:x"},
		{name: top + "homedir/public_html/uploads", kind: tar.TypeSymlink, to: "/home/eski/public_html/files"},
		{name: top + "homedir/public_html/files/a.txt", body: "a"},
		{name: top + "homedir/public_html/evil", kind: tar.TypeSymlink, to: "/etc/passwd"},
		{name: top + "homedir/public_html/up", kind: tar.TypeSymlink, to: "../../../../etc"},
		{name: top + "homedir/public_html/cay.example/index.html", body: "çay"},
		{name: top + "homedir/laravel/public/index.php", body: "<?php"},
		{name: top + "homedir/laravel/.env", body: "DB_DATABASE=eski_blog\nDB_USERNAME=eski_u\nDB_PASSWORD=\"x y\"\n"},
		{name: top + "homedir/belge/notlar.txt", body: "not"},
		{name: top + "homedir/tmp/session", body: "no"},
		{name: top + "homedir/backup-1.1.2026_eski.tar.gz", body: "no"},
		{name: top + "homedir/etc/kahve.example/shadow", body: "info:" + hash6 + ":19000::::::\nzayif:$1$abc$def:1::::::\n../../x:" + hash6 + ":\n"},
		{name: top + "homedir/etc/kahve.example/quota", body: "info:262144000\n"},
		{name: top + "homedir/mail/kahve.example/info/cur/1700.a,S=5:2,S", body: "mail1"},
		{name: top + "homedir/mail/kahve.example/info/.Sent/cur/1701.a:2,S", body: "sent"},
		{name: top + "homedir/mail/kahve.example/info/.Sent/dovecot.index", body: "no"},
		{name: top + "homedir/mail/kahve.example/info/dovecot-uidlist", body: "no"},
		{name: top + "va/kahve.example", body: "satis@kahve.example: info@kahve.example,ali@posta.example\nrobot@kahve.example: \"|/usr/bin/x, y\"\n*: :fail: No such person\n"},
		{name: top + "mysql/eski_wp.sql", body: "-- dump\nCREATE DATABASE /*!32312 IF NOT EXISTS*/ `eski_wp` /*!40100 DEFAULT CHARACTER SET utf8mb4 */;\nUSE `eski_wp`;\nCREATE TABLE `a` (b int) COLLATE=utf8mb4_0900_ai_ci;\nINSERT INTO `a` VALUES ('utf8mb4_0900_ai_ci');\n"},
		{name: top + "mysql/eski_blog.sql", body: "CREATE TABLE b (c int);\n"},
		{name: top + "mysql/eski_two.sql", body: "USE `eski_two`;\nCREATE TABLE b (c int);\nUSE `mysql`;\nINSERT INTO user VALUES (1);\n"},
		{name: top + "mysql.sql", body: "-- cPanel mysql backup\nGRANT USAGE ON *.* TO 'eski_u'@'localhost' IDENTIFIED BY PASSWORD '*AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA';\nGRANT ALL PRIVILEGES ON `eski\\_wp`.* TO 'eski_u'@'localhost';\nGRANT ALL PRIVILEGES ON `eski\\_blog`.* TO 'eski_u'@'localhost';\n"},
		{name: top + "psql/eski_pg.tar", body: "x"},
		{name: top + "dnszones/kahve.example.db", body: "; cPanel\n$TTL 14400\nkahve.example.\t86400\tIN\tSOA\tns1.host.example.\troot.host.example.\t(\n\t2026 ;Serial\n\t3600 7200 1209600 86400 )\nkahve.example.\t86400\tIN\tNS\tns1.host.example.\nkahve.example.\tIN\tA\t192.0.2.7\nkahve.example.\tIN\tMX\t0\tkahve.example.\nwww\t14400\tIN\tCNAME\tkahve.example.\nkahve.example.\tIN\tTXT\t\"v=spf1 +a +mx +ip4:192.0.2.7 ~all\"\ncpanel IN A 192.0.2.7\nlong IN TXT ( \"aa;\"\n \"bb\" )\n\tIN\tTXT\tsecond\nsrv IN SRV 1 2 443 www\nweird IN HINFO a b\n"},
		{name: top + "cron/eski", body: "MAILTO=\"x\"\nSHELL=/bin/bash\n*/5 * * * * /usr/local/bin/php /home/eski/public_html/cay.example/cron.php >/dev/null 2>&1\n@daily  echo  hi\nrubbish\n"},
		{name: top + "proftpdpasswd", body: "eski:" + hash6 + ":1:1:eski:/home/eski:/bin/ftpsh\ndosya@kahve.example:" + hash6 + ":1:1:eski:/home/eski/public_html/files:/bin/ftpsh\nroot@kahve.example:" + hash6 + ":1:1:eski:/etc:/bin/ftpsh\n"},
		{name: top + "apache_tls/kahve.example", body: string(key) + string(cert)},
		{name: top + "mm/list/config.pck", body: "x"},
		{name: top + "logs/access", body: "no"},
	})})
	if f.Kind != "cpanel" || f.Account != "eski" || f.Email != "ali@posta.example" {
		t.Errorf("%s %s %s", f.Kind, f.Account, f.Email)
	}
	p := f.Parcel
	if len(p.Sites) != 3 {
		t.Fatalf("%d sites", len(p.Sites))
	}
	main, cay, blog := p.Sites[0], p.Sites[1], p.Sites[2]
	if main.Domain != "kahve.example" || !slices.Equal(main.Aliases, []string{"www.kahve.example", "kahve2.example", "www.kahve2.example"}) || main.PHP.Version != "8.1" || main.Kind != core.KindPHP || main.Web != "apache" {
		t.Errorf("main %+v", main.Site)
	}
	if cay.Domain != "cay.example" || cay.Kind != core.KindStatic || cay.Public != "public" || cay.PHP.Version != "7.4" {
		t.Errorf("addon %+v", cay.Site)
	}
	if blog.Domain != "blog.kahve.example" || blog.Public != "public" || blog.Dir != "blog.kahve.example" {
		t.Errorf("sub %+v", blog.Site)
	}
	for n := range p.Sites {
		s := p.Sites[n].Site
		s.PHP.Version = "8.4"
		if err := s.Clean(); err != nil {
			t.Errorf("%s: %v", s.Domain, err)
		}
	}
	got := tree(t, word)
	for at, want := range map[string]string{
		"home/sites/kahve.example/public/files/a.txt":                     "a",
		"home/sites/kahve.example/public/uploads":                         "→ files",
		"home/sites/kahve.example/old-home/belge/notlar.txt":              "not",
		"home/sites/cay.example/public/index.html":                        "çay",
		"home/sites/blog.kahve.example/public/index.php":                  "<?php",
		"mail/kahve.example/info/Maildir/cur/1700.a,S=5:2,S":              "mail1",
		"mail/kahve.example/info/Maildir/.Sent/cur/1701.a:2,S":            "sent",
		"mail/kahve.example/info/Maildir/subscriptions":                   "Sent\n",
		"home/sites/kahve.example/old-home/.htpasswds/public_html/passwd": "ali:x",
	} {
		if got[at] != want {
			t.Errorf("%s is %q", at, got[at])
		}
	}
	for at := range got {
		for _, no := range []string{"evil", "public/up~", "dovecot", "session", "backup-", "config.pck"} {
			if strings.Contains(at+"~", no) {
				t.Errorf("%s came along", at)
			}
		}
	}
	if got["meta/sites/1/key.pem"] == "" || got["meta/sites/1/full.pem"] == "" {
		t.Error("the certificate is missing")
	}
	if len(p.Mail) != 1 || len(p.Mail[0].Boxes) != 2 || p.Mail[0].Boxes[0].Hash != hash6 || p.Mail[0].Boxes[0].Quota != 250 || !reCrypt.MatchString(p.Mail[0].Boxes[1].Hash) {
		t.Errorf("mail %+v", p.Mail)
	} else if a := p.Mail[0].Aliases; len(a) != 1 || a[0].From != "satis@kahve.example" || len(a[0].To) != 2 {
		t.Errorf("forwards %+v", a)
	}
	if len(p.Databases) != 2 || p.Databases[0].Name != "eski_blog" || p.Databases[0].Site != 3 || p.Databases[1].User != "eski_u" || p.Databases[1].Site != 1 {
		t.Errorf("databases %+v", p.Databases)
	}
	if len(p.Zones) != 1 {
		t.Fatalf("zones %+v", p.Zones)
	}
	if _, err := ZoneFile(p.Zones[0]); err != nil {
		t.Error(err)
	}
	recs := []string{}
	for _, r := range p.Zones[0].Records {
		recs = append(recs, r.Name+" "+r.Type+" "+r.Value)
	}
	if want := []string{"@ A 192.0.2.7", "@ MX kahve.example", "www CNAME kahve.example", "@ TXT v=spf1 +a +mx ip4:192.0.2.7 ~all", "long TXT aa;bb", "long TXT second", "srv SRV 2 443 www.kahve.example"}; !slices.Equal(recs, want) {
		t.Errorf("records %q", recs)
	}
	if len(p.Jobs) != 2 || !p.Jobs[0].Off || p.Jobs[0].Site != 2 || p.Jobs[0].When != "*/5 * * * *" || p.Jobs[1].Command != "echo  hi" {
		t.Errorf("jobs %+v", p.Jobs)
	}
	if len(p.FTP) != 1 || p.FTP[0].Name != "dosya" || p.FTP[0].Path != "sites/kahve.example/public/files" {
		t.Errorf("ftp %+v", p.FTP)
	}
	notes := english(f.Notes)
	for _, want := range []string{"eski_two", "eski_pg", "zayif@kahve.example", "robot@kahve.example", "root@kahve.example", "HINFO", "rubbish", "2 links", "Mailing lists"} {
		if !strings.Contains(notes, want) {
			t.Errorf("nothing about %s in\n%s", want, notes)
		}
	}

	// Ready for an account. Twice, because the first time may have stopped halfway.
	var ready core.Parcel
	for _, account := range []string{"baska", "yeni"} {
		out, err := readyImport(t.Context(), readyArgs{Stage: word, Account: account, Taken: []string{"yeni_wp"}, PHP: "8.4", Have: []string{"8.1", "8.4"}}, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		ready = out.(core.Parcel)
	}
	if d := ready.Databases; d[0].Name != "yeni_blog" || d[0].User != "yeni_u" || d[1].Name != "yeni_wp2" || d[1].User != "yeni_wp2_u" {
		t.Errorf("databases %+v", d)
	}
	if ready.Sites[0].PHP.Version != "8.1" || ready.Sites[1].PHP.Version != "8.1" || ready.FTP[0].Name != "yeni-dosya" {
		t.Errorf("%+v", ready)
	}
	if want := "php /home/yeni/sites/cay.example/public/cron.php >/dev/null 2>&1"; ready.Jobs[0].Command != want {
		t.Errorf("job %q", ready.Jobs[0].Command)
	}
	got = tree(t, word)
	if want := "<?php\r\ndefine( 'DB_NAME', 'yeni_wp2' );\r\ndefine('DB_USER', 'yeni_wp2_u');\ndefine('DB_PASSWORD', 'gizli\\'pw');\n$dir = '/home/yeni/sites/kahve.example/public/wp-content'; $x = '/home/eski/public_html2';\n$other = 'eski_wp_backup';\n"; got["home/sites/kahve.example/public/wp-config.php"] != want {
		t.Errorf("wp-config.php\n%s", got["home/sites/kahve.example/public/wp-config.php"])
	}
	if want := "DB_DATABASE=yeni_blog\nDB_USERNAME=yeni_u\nDB_PASSWORD=\"x y\"\n"; got["home/sites/blog.kahve.example/.env"] != want {
		t.Errorf(".env\n%s", got["home/sites/blog.kahve.example/.env"])
	}
	if want := "# php_value memory_limit 256M\nAuthUserFile \"/home/yeni/sites/kahve.example/old-home/.htpasswds/public_html/passwd\"\nRequire valid-user\n"; got["home/sites/kahve.example/public/.htaccess"] != want {
		t.Errorf(".htaccess\n%s", got["home/sites/kahve.example/public/.htaccess"])
	}
	if want := "-- dump\nCREATE TABLE `a` (b int) COLLATE=utf8mb4_unicode_ci;\nINSERT INTO `a` VALUES ('utf8mb4_0900_ai_ci');\n"; got["meta/databases/mariadb-yeni_wp2.sql"] != want {
		t.Errorf("dump\n%s", got["meta/databases/mariadb-yeni_wp2.sql"])
	}
	var s secrets
	if err := json.Unmarshal([]byte(got["meta/secrets.json"]), &s); err != nil || s.DB["mariadb yeni_u"] != "*"+strings.Repeat("A", 40) || s.DB["mariadb yeni_wp2_u"] != s.DB["mariadb yeni_u"] {
		t.Errorf("secrets %+v %v", s, err)
	}
	src := Source{Stage: word}
	if back, err := src.parcel(t.Context()); err != nil || len(back.Sites) != 3 {
		t.Errorf("the parcel cannot be read: %v", err)
	}
}

func TestCyberPanel(t *testing.T) {
	const meta = `<?xml version="1.0" ?><metaFile><VERSION>2.4</VERSION><BUILD>1</BUILD><BackupWholeDir>1</BackupWholeDir><masterDomain>kahve.example</masterDomain><phpSelection>PHP 8.2</phpSelection><externalApp>kahve1234</externalApp><email>ali@posta.example</email>
<ChildDomains><domain><domain>cay.example</domain><phpSelection>PHP 7.4</phpSelection><path>/home/kahve.example/cay.example</path></domain><domain><domain>uzak.example</domain><path>/etc</path></domain></ChildDomains>
<Databases><database><dbName>kahve_db</dbName><databaseUsers><dbUser>kahve_usr</dbUser><dbHost>localhost</dbHost><password>*BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB</password></databaseUsers></database><database><dbName>yok</dbName></database></Databases>
<Aliases><alias>kahve2.example</alias></Aliases>
<dnsrecords><dnsrecord><type>SOA</type><name>kahve.example</name><content>x</content></dnsrecord><dnsrecord><type>A</type><name>kahve.example</name><content>192.0.2.9</content><priority>0</priority></dnsrecord><dnsrecord><type>MX</type><name>kahve.example</name><content>mail.kahve.example</content><priority>10</priority></dnsrecord><dnsrecord><type>TXT</type><name>_dmarc.kahve.example</name><content>"v=DMARC1; p=none"</content></dnsrecord></dnsrecords>
<emails><emailAccount><email>info@kahve.example</email><password>{CRYPT}$2b$12$abc</password></emailAccount><emailAccount><email>../../../etc@kahve.example</email><password>x</password></emailAccount></emails></metaFile>`
	word, f := unpackAndLook(t, "", map[string]string{"archive": packed(t, []entry{
		{name: "meta.xml", body: meta},
		{name: "public_html/public_html/index.php", body: "<?php"},
		{name: "public_html/cay.example/index.html", body: "çay"},
		{name: "public_html/logs/kahve.example.access_log", body: "no"},
		{name: "kahve_db.sql", body: "CREATE TABLE a (b int);\n"},
		{name: "vmail/info/Maildir/new/1700.a", body: "mail"},
	})})
	p := f.Parcel
	if f.Kind != "cyberpanel" || f.Email != "ali@posta.example" || len(p.Sites) != 3 || p.Sites[0].PHP.Version != "8.2" || p.Sites[1].Domain != "cay.example" || !slices.Contains(p.Sites[0].Aliases, "kahve2.example") {
		t.Errorf("%+v", f)
	}
	got := tree(t, word)
	if got["home/sites/kahve.example/public/index.php"] != "<?php" || got["home/sites/cay.example/public/index.html"] != "çay" || got["mail/kahve.example/info/Maildir/new/1700.a"] != "mail" {
		t.Errorf("%v", got)
	}
	if len(p.Databases) != 1 || p.Databases[0].User != "kahve_usr" || len(p.Zones) != 1 || len(p.Zones[0].Records) != 3 || !slices.Equal(p.IPs, []string{"192.0.2.9"}) || len(p.Mail) != 1 || len(p.Mail[0].Boxes) != 1 {
		t.Errorf("%+v", p)
	}
	for _, want := range []string{"info@kahve.example", "yok", "uzak.example"} {
		if !strings.Contains(english(f.Notes), want) {
			t.Errorf("nothing about %s", want)
		}
	}
}

func TestPlesk(t *testing.T) {
	const info = `<?xml version="1.0" encoding="UTF-8"?><migration-dump content-included="true" dump-version="18.0"><client name="ali"><pinfo name="email">ali@posta.example</pinfo><domains><domain name="kahve.example" www="true">
<properties><ip><ip-type>shared</ip-type><ip-address>192.0.2.5</ip-address></ip><dns-zone><dnsrec type="A" src="kahve.example." dst="192.0.2.5"/><dnsrec type="MX" src="kahve.example." dst="mail.kahve.example." opt="10"/><dnsrec type="NS" src="kahve.example." dst="ns.kahve.example."/></dns-zone></properties>
<mailsystem><mailusers><mailuser name="info"><properties><password type="sym">$AES-128-CBC$x</password></properties><preferences><mailbox enabled="true" type="mdir"><content><cid type="mailbox"><content-file size="1">backup_mail_info_2601010000.tgz</content-file></cid></content></mailbox><alias>bilgi</alias></preferences></mailuser><mailuser name="satis"><preferences><mailbox enabled="false"/><forwarding enabled="true">ali@posta.example</forwarding></preferences></mailuser></mailusers></mailsystem>
<databases><database name="wp_1" type="mysql"><content><cid type="sqldump"><content-file>backup_wp_1_2601010000.tgz</content-file></cid></content><dbuser name="wp_u"><password type="sym">x</password></dbuser></database><database name="ms" type="mssql"/></databases>
<phosting www-root="httpdocs"><content><cid type="user-data"><content-file>backup_user-data_2601010000.tgz</content-file></cid></content><limits-and-permissions><scripting php="true" php_handler_id="plesk-php83-fpm"/></limits-and-permissions><sites><site name="cay.example"><phosting www-root="cay.example"/></site></sites></phosting></domain></domains></client></migration-dump>`
	word, f := unpackAndLook(t, "", map[string]string{"archive": packed(t, []entry{
		{name: "backup_info_2601010000.xml", body: info},
		{name: "domains/kahve.example/backup_user-data_2601010000.tgz", body: packed(t, []entry{
			{name: "httpdocs/wp-config.php", body: "<?php define('DB_NAME','wp_1'); \ndefine('DB_USER','wp_u');\ndefine('DB_PASSWORD','abc123');"},
			{name: "cay.example/index.html", body: "çay"},
			{name: "logs/access_log", body: "no"},
			{name: "../../../etc/cron.d/x", body: "no"},
		})},
		{name: "domains/kahve.example/databases/backup_wp_1_2601010000.tgz", body: packed(t, []entry{{name: "backup_wp_1", body: "CREATE TABLE a (b int);\n"}})},
		{name: "domains/kahve.example/backup_mail_info_2601010000.tgz", body: packed(t, []entry{{name: "Maildir/cur/1.a:2,S", body: "mail"}})},
	})})
	p := f.Parcel
	if f.Kind != "plesk" || len(p.Sites) != 2 || p.Sites[0].PHP.Version != "8.3" || p.Sites[1].Domain != "cay.example" {
		t.Errorf("%+v", f)
	}
	got := tree(t, word)
	if got["home/sites/cay.example/public/index.html"] != "çay" || got["mail/kahve.example/info/Maildir/cur/1.a:2,S"] != "mail" || got["home/sites/kahve.example/public/wp-config.php"] == "" {
		t.Errorf("%v", got)
	}
	if len(p.Databases) != 1 || p.Databases[0].User != "wp_u" || len(p.Zones) != 1 || len(p.Zones[0].Records) != 2 || !slices.Equal(p.IPs, []string{"192.0.2.5"}) {
		t.Errorf("%+v", p)
	}
	if len(p.Mail) != 1 || len(p.Mail[0].Boxes) != 1 || len(p.Mail[0].Aliases) != 2 {
		t.Errorf("mail %+v", p.Mail)
	}
	raw, _ := os.ReadFile(stageDir + "/" + word + "/import.json")
	if !strings.Contains(string(raw), nativeHash("abc123")) {
		t.Error("the password in the settings was not used")
	}
}

func TestPlainFiles(t *testing.T) {
	const conf = "<?php\n$db_name = 'dukkan';\n$db_user = 'dukkan_u';\n$db_pass = 'x1';\n"
	check := func(name string, files map[string]string, want map[string]string, public string, dbs int) {
		t.Run(name, func(t *testing.T) {
			word, f := unpackAndLook(t, "Dükkan.example", files)
			got := tree(t, word)
			for at, s := range want {
				if got["home/sites/xn--dkkan-kva.example/"+at] != s {
					t.Errorf("%s is missing in %v", at, got)
				}
			}
			for at := range got {
				if strings.HasSuffix(at, ".sql") {
					t.Errorf("visitors could read %s", at)
				}
			}
			if s := f.Parcel.Sites; len(s) != 1 || s[0].Public != public || len(f.Parcel.Databases) != dbs {
				t.Errorf("%+v", f.Parcel)
			}
			if dbs == 1 && f.Parcel.Databases[0].Name != "dukkan" {
				t.Errorf("the database is called %s", f.Parcel.Databases[0].Name)
			}
		})
	}
	check("flat", map[string]string{"archive": packed(t, []entry{{name: "index.php", body: "i"}, {name: "config.php", body: conf}, {name: "yedek.sql", body: "SELECT 1;\n"}})}, map[string]string{"public/index.php": "i"}, "public", 1)
	check("one folder", map[string]string{"archive": packed(t, []entry{{name: "site/index.html", body: "i"}})}, map[string]string{"public/index.html": "i"}, "public", 0)
	check("home", map[string]string{"archive": packed(t, []entry{{name: "home/public_html/index.html", body: "i"}, {name: "home/private/a", body: "a"}})}, map[string]string{"public/index.html": "i", "old-home/private/a": "a"}, "public", 0)
	check("program", map[string]string{"archive": packed(t, []entry{{name: "app/public/index.php", body: "i"}, {name: "app/config.php", body: conf}, {name: "app/public/l", kind: tar.TypeSymlink, to: "../config.php"}})}, map[string]string{"public/index.php": "i", "config.php": conf, "public/l": "→ ../config.php"}, "public", 0)
	check("program at the top", map[string]string{"archive": packed(t, []entry{{name: "web/index.php", body: "i"}, {name: "config.php", body: conf}, {name: "d.sql", body: "SELECT 1;\n"}})}, map[string]string{"web/index.php": "i", "config.php": conf}, "web", 1)

	word := stageWith(t, map[string]string{"archive": packed(t, []entry{{name: "index.html", body: "i"}})})
	if _, err := lookImport(t.Context(), word, "", func(string) {}); err == nil || core.AsError(err).Field != "domain" {
		t.Errorf("no domain: %v", err)
	}
	// Programs written by hand keep what they need for the database in any file.
	word, f := unpackAndLook(t, "el.example", map[string]string{"archive": packed(t, []entry{{name: "index.php", body: "<?php include 'baglan.php';"}, {name: "inc/baglan.php", body: "<?php\n$db = new mysqli('localhost', 'el_u', 'par\"ola', 'el_db');\n$user = 'el_db';\n"}, {name: "d.sql", body: "SELECT 1;\n"}})})
	if d := f.Parcel.Databases; len(d) != 1 || d[0].Name != "el_db" || d[0].User != "el_u" || d[0].Site != 1 || len(f.Notes) != 0 {
		t.Errorf("%+v %v", d, english(f.Notes))
	}
	if _, err := readyImport(t.Context(), readyArgs{Stage: word, Account: "yeni", PHP: "8.4", Have: []string{"8.4"}}, func(string) {}); err != nil {
		t.Error(err)
	} else if s := tree(t, word)["home/sites/el.example/public/inc/baglan.php"]; !strings.Contains(s, "'yeni_el_u', 'par\"ola', 'yeni_el_db'") {
		t.Error(s)
	}
	// A database may come later.
	word, _ = unpackAndLook(t, "dukkan.example", map[string]string{"archive": packed(t, []entry{{name: "index.php", body: "i"}, {name: "config.php", body: conf}})})
	for n := range 2 {
		if err := os.WriteFile(stageDir+"/"+word+"/dump", []byte("USE `dukkan`;\nSELECT 1;\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if f, err := addDump(t.Context(), word, func(string) {}); (err == nil) != (n == 0) {
			t.Errorf("dump %d: %+v %v", n, f, err)
		} else if n == 0 && (f.(Found).Parcel.Databases[0].Name != "dukkan" || f.(Found).Parcel.Databases[0].Site != 1) {
			t.Errorf("%+v", f.(Found).Parcel.Databases)
		}
	}
}

// What comes from an archive and stays in memory has an end, and so has what lands on the disk without any content.
func TestImportLimits(t *testing.T) {
	open := func() *unpacker {
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		return &unpacker{root: root, left: 1 << 30, files: 1_000_000, links: map[string]string{}}
	}
	u := open()
	for n, to := 0, strings.Repeat("x", 4000); ; n++ {
		if err := u.link(strconv.Itoa(n), to); errors.Is(err, errTooMany) {
			break
		} else if err != nil || n > mostHeld/4000 {
			t.Fatalf("%d links: %v", n, err)
		}
	}

	// The folders above a file count as well.
	u = open()
	u.files = 10
	if err := u.file(strings.Repeat("d/", 20)+"x", strings.NewReader(""), farInfo{}); !errors.Is(err, errTooMany) {
		t.Errorf("deep folders: %v", err)
	}
	u = open()
	u.left = 10 * block
	for n := 0; ; n++ {
		if err := u.file(strconv.Itoa(n), strings.NewReader(""), farInfo{}); errors.Is(err, errTooMuch) {
			break
		} else if err != nil || n > 10 {
			t.Fatalf("%d empty files: %v", n, err)
		}
	}

	nodes := 0
	if parseXML("<a>"+strings.Repeat("<b/>", mostNodes)+"</a>", &nodes) != nil {
		t.Error("XML with too many elements is read")
	}
	nodes = 0
	if parseXML("<a"+strings.Repeat(` b=""`, mostNodes)+"/>", &nodes) != nil {
		t.Error("XML with too many attributes is read")
	}
	nodes = 0
	if x := parseXML(`<a><b c="d">e</b></a>`, &nodes); x == nil || x.kids[0].attr["c"] != "d" || nodes != 3 {
		t.Errorf("%+v, %d nodes", x, nodes)
	}

	// The list of a zip file is read at once.
	list := &index{bytes.NewReader(make([]byte, 100)), 60}
	b := make([]byte, 40)
	if _, err := list.ReadAt(b, 0); err != nil {
		t.Error(err)
	}
	if _, err := list.ReadAt(b, 40); !errors.Is(err, errTooMany) {
		t.Errorf("a list without an end: %v", err)
	}
}

// An archive nobody can read leaves nothing behind but itself.
func TestFailedLook(t *testing.T) {
	whole := packed(t, []entry{{name: "a", body: "a"}, {name: "b", body: strings.Repeat("0123456789abcdef", 100_000)}})
	word := stageWith(t, map[string]string{"archive": whole[:len(whole)/2]})
	if _, err := lookImport(t.Context(), word, "", func(string) {}); err == nil {
		t.Fatal("it was read")
	}
	all, _ := os.ReadDir(stageDir + "/" + word)
	if len(all) != 1 || all[0].Name() != "archive" {
		t.Errorf("left over: %v", all)
	}
}
