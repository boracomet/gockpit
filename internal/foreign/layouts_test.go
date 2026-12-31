package foreign

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/boracomet/gockpit/internal/core"
)

func gz(t *testing.T, text string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write([]byte(text)); err != nil || z.Close() != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Links with the full path of the old server get their goal here; the others of that kind go.
func TestFarLinks(t *testing.T) {
	c := cpanelArchive()
	delete(c, "cpmove-eski/homedir/public_html/blog/.htaccess")
	c["cpmove-eski/homedir/depo/a.txt"] = "stored"
	all := append(files2(c),
		entry{name: "cpmove-eski/homedir/public_html/storage", kind: tar.TypeSymlink, link: "/home/eski/depo"},
		entry{name: "cpmove-eski/homedir/public_html/blog/magaza", kind: tar.TypeSymlink, link: "/home/eski/magaza.example/public/index.php"},
		entry{name: "cpmove-eski/homedir/public_html/etc", kind: tar.TypeSymlink, link: "/etc"},
		entry{name: "cpmove-eski/homedir/public_html/up", kind: tar.TypeSymlink, link: "/home/eski/../../etc/passwd"},
	)
	dir, f, err := open(t, pack(t, all), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if b := read(t, dir, "home/sites/eski.example/public/storage/a.txt"); b != "stored" {
		t.Error(b)
	}
	if b := read(t, dir, "home/sites/blog.eski.example/public/magaza"); b != "<?php" {
		t.Error(b)
	}
	if there(dir, "home/sites/eski.example/public/etc") || there(dir, "home/sites/eski.example/public/up") {
		t.Error("a link that leads out came along")
	}
	if !slices.ContainsFunc(f.Notes, func(n core.Text) bool { return strings.HasPrefix(n.EN, "2 entries of the archive were left out") }) {
		t.Errorf("%+v", f.Notes)
	}
}

// Some archives of cPanel have the folders of mailboxes, but no list of them.
func TestMailWithoutList(t *testing.T) {
	c := cpanelArchive()
	delete(c, "cpmove-eski/homedir/etc/eski.example/shadow")
	c["cpmove-eski/homedir/mail/magaza.example/destek/new/3.M3"] = "Subject: soru\n\nx"
	c["cpmove-eski/homedir/mail/magaza.example/destek/cur/4.M4:2,S"] = "Subject: yanit\n\nx"
	c["cpmove-eski/homedir/mail/cur/5.M5:2,S"] = "Subject: sistem\n\nx"
	c["cpmove-eski/psql/eski_pg.tar"] = "x"
	dir, f, err := open(t, pack(t, files2(c)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.Boxes, []string{"info@eski.example", "destek@magaza.example"}) || !there(dir, "mail/magaza.example/destek/Maildir/new/3.M3") {
		t.Errorf("%v", f.Boxes)
	}
	if !slices.ContainsFunc(f.Notes, func(n core.Text) bool { return strings.Contains(n.EN, "not taken over: eski_pg.") }) {
		t.Errorf("%+v", f.Notes)
	}
}

func TestOldCyberPanel(t *testing.T) {
	dir, f, err := open(t, pack(t, []entry{
		{name: "meta.xml", text: `<metaFile><masterDomain>siber.example</masterDomain><phpSelection>PHP 7.4</phpSelection><Databases><database><dbName>eski</dbName><dbUser>eski</dbUser><password>*CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC</password></database></Databases><emails><emailAccount><email>info@siber.example</email><password>x</password></emailAccount></emails></metaFile>`},
		{name: "public_html.tar.gz", text: string(pack(t, files2(map[string]string{"index.php": "<?php"})))},
		{name: "siber.example.tar.gz", text: string(pack(t, files2(map[string]string{"info/Maildir/cur/1:2,S": "Subject: x\n\ny"})))},
		{name: "eski.sql.gz", text: string(gz(t, "CREATE TABLE a (b int);\n"))},
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !there(dir, "home/sites/siber.example/public/index.php") || !there(dir, "mail/siber.example/info/Maildir/cur/1:2,S") || len(f.Parcel.Databases) != 1 || f.Parcel.Databases[0].User != "eski" || len(f.Lost) != 0 {
		t.Errorf("%+v", f)
	}
}

// Older versions of Plesk, and backups whose files lie elsewhere: the description names them.
func TestOldPlesk(t *testing.T) {
	info := `<?xml version="1.0"?><migration-dump dump-version="9.5"><domain name="plesk.example"><mailsystem><mailusers>
<mailuser name="info"><properties><password type="plain">Eski-Parola-1</password></properties><preferences><mailbox type="mdir" enabled="true"><content><cid type="mailbox"><content-file>plesk.example_mb_info.tgz</content-file></cid></content></mailbox><mailbox-quota>52428800</mailbox-quota></preferences></mailuser>
<mailuser name="grup"><preferences><mailgroup-member>a@else.example</mailgroup-member><mailgroup-member>info@plesk.example</mailgroup-member><redirect enabled="false">no@else.example</redirect></preferences></mailuser>
</mailusers></mailsystem>
<databases><database name="shop" type="mysql"><content><cid type="sqldump"><content-file>plesk.example_db_shop.tgz</content-file></cid></content><dbuser name="shop"><password type="plain">gizli</password></dbuser></database></databases>
<phosting www-root="httpdocs"><content><cid type="docroot"><content-file>plesk.example_docroot.tgz</content-file></cid></content>
<subdomains><subdomain name="alt"/></subdomains></phosting></domain></migration-dump>`
	dir, f, err := open(t, pack(t, []entry{
		{name: "yedek/plesk.example.xml", text: info},
		{name: "yedek/plesk.example_docroot.tgz", text: string(pack(t, files2(map[string]string{"httpdocs/index.php": "<?php", "subdomains/alt/httpdocs/index.html": "alt"})))},
		{name: "yedek/plesk.example_mb_info.tgz", text: string(pack(t, files2(map[string]string{"Maildir/cur/1:2,S": "Subject: a\n\nb"})))},
		{name: "yedek/plesk.example_db_shop.tgz", text: string(pack(t, files2(map[string]string{"dump.sql": "CREATE TABLE a (b int);\n"})))},
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !there(dir, "home/sites/plesk.example/public/index.php") || !there(dir, "home/sites/alt.plesk.example/public/index.html") || !there(dir, "mail/plesk.example/info/Maildir/cur/1:2,S") {
		t.Errorf("%+v", f.Parcel.Sites)
	}
	m := f.Parcel.Mail
	if len(m) != 1 || len(m[0].Boxes) != 1 || m[0].Boxes[0].Quota != 50 || len(f.Boxes) != 0 || len(m[0].Aliases) != 1 || len(m[0].Aliases[0].To) != 2 {
		t.Fatalf("%+v %v", m, f.Boxes)
	}
	if hash, ok := strings.CutPrefix(m[0].Boxes[0].Hash, "{BLF-CRYPT}"); !ok || bcrypt.CompareHashAndPassword([]byte(hash), []byte("Eski-Parola-1")) != nil {
		t.Error("the password does not fit any more")
	}
	if len(f.Parcel.Databases) != 1 || len(f.Lost) != 0 {
		t.Errorf("%+v %v", f.Parcel.Databases, f.Lost)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "files/meta/account.json")); err != nil || strings.Contains(string(b), "Eski-Parola") {
		t.Error("a readable password was written down", err)
	}
}

// A folder with dumps beside it, the way people pack a website by hand on a Mac.
func TestSeveralDumps(t *testing.T) {
	dir, f, err := open(t, pack(t, files2(map[string]string{
		"sitem/index.php": "<?php", "sitem/wp-config.php": "define('DB_NAME', 'wp1');\ndefine('DB_USER', 'u1');\ndefine('DB_PASSWORD', 'p');",
		"wp1.sql": "CREATE TABLE a (b int);\n", "eski-Forum.sql": "CREATE TABLE c (d int);\n", "__MACOSX/._sitem": "x", ".DS_Store": "x",
	})), Options{Domain: "site.example"})
	if err != nil {
		t.Fatal(err)
	}
	if !there(dir, "home/sites/site.example/public/index.php") || there(dir, "home/sites/site.example/public/__MACOSX") {
		t.Errorf("%+v", f.Notes)
	}
	by := map[string]int64{}
	for _, d := range f.Parcel.Databases {
		by[d.Name+" "+d.User] = d.Site
	}
	if len(by) != 2 || by["wp1 u1"] != f.Parcel.Sites[0].ID {
		t.Errorf("%+v", f.Parcel.Databases)
	}
	if f, err = Fit(dir, "ali", nil); err != nil || f.Parcel.Databases[0].Name != "ali_eski_forum" || f.Parcel.Databases[1].Name != "ali_wp1" {
		t.Errorf("%+v %v", f.Parcel.Databases, err)
	}
}
