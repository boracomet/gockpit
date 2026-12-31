package engine

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/boracomet/gockpit/internal/core"
)

// The readers of other panels. They know where each panel puts its things; everything is moved and checked by the
// helpers in import.go.

// cPanel: cpmove-NAME.tar.gz and backup-DATE_NAME.tar.gz

func (i *importer) cPanel() error {
	f, b := &i.st.Found, i.base
	f.Kind = "cpanel"
	for _, d := range i.list(b + "/cp") {
		if !d.IsDir() && f.Account == "" {
			f.Account = d.Name()
		}
	}
	if f.Account == "" {
		_, f.Account, _ = strings.Cut(strings.TrimPrefix(path.Base(b), "backup-"), "_")
		f.Account = cmp.Or(f.Account, strings.TrimPrefix(path.Base(b), "cpmove-"))
	}
	if i.is(b + "/homedir.tar") {
		if err := i.archive(b+"/homedir.tar", b+"/homedir", i.wantedHome); err != nil {
			return err
		}
	}
	conf := map[string][]string{}
	for l := range strings.Lines(i.text(b+"/cp/"+f.Account, 1<<20)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			conf[k] = append(conf[k], v)
		}
	}
	first := func(k string) string { return append(conf[k], "")[0] }
	if a, err := core.Email("email", first("CONTACTEMAIL")); err == nil {
		f.Email = a
	}
	if ip := first("IP"); ip != "" {
		f.Parcel.IPs = []string{ip}
	}

	// Where the home folder was. It may have had several names.
	homes := []string{}
	for l := range strings.Lines(i.text(b+"/homedir_paths", 64<<10)) {
		if l = strings.TrimSpace(l); path.IsAbs(l) && strings.Count(path.Clean(l), "/") > 1 && len(homes) < 10 {
			homes = append(homes, path.Clean(l))
		}
	}
	if len(homes) == 0 {
		homes = []string{"/home/" + f.Account}
	}
	below := func(p string) string {
		for _, h := range homes {
			if rest, ok := strings.CutPrefix(path.Clean(p), h+"/"); ok {
				return rest
			}
		}
		return ""
	}

	// The sites: the main one, further domains (each hangs on a subdomain nobody uses) and subdomains.
	one, many := plainYAML(i.text(b+"/userdata/main", 4<<20))
	main := cmp.Or(one["main_domain"], first("DNS"))
	parked, addons, subs := []string{}, [][2]string{}, []string{}
	for _, x := range many["parked_domains"] {
		parked = append(parked, x[1])
	}
	addons = append(addons, many["addon_domains"]...)
	for _, x := range many["sub_domains"] {
		subs = append(subs, x[1])
	}
	roots := map[string]string{}
	if one["main_domain"] == "" { // an older archive
		for l := range strings.Lines(i.text(b+"/pds", 1<<20)) {
			parked = append(parked, strings.TrimSpace(l))
		}
		for l := range strings.Lines(i.text(b+"/addons", 1<<20)) {
			if d, sub, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
				addons = append(addons, [2]string{d, strings.Replace(sub, "_", ".", 1)})
			}
		}
		for l := range strings.Lines(i.text(b+"/sds2", 1<<20)) {
			if sub, dir, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
				sub = strings.Replace(sub, "_", ".", 1)
				subs = append(subs, sub)
				roots[sub] = dir
			}
		}
	}
	site := func(domain, conf string, names ...string) foundSite {
		s := foundSite{domain: domain, names: names}
		for _, n := range []string{conf + "_SSL", conf} {
			if strings.Contains(conf, "/") {
				break
			}
			one, _ := plainYAML(i.text(b+"/userdata/"+n, 1<<20))
			s.docroot = cmp.Or(below(one["documentroot"]), s.docroot)
			s.php = cmp.Or(phpVersion(one["phpversion"]), s.php)
		}
		s.docroot = cmp.Or(s.docroot, below(path.Join(homes[0], roots[conf])))
		for _, d := range []string{domain, conf} {
			if strings.Contains(d, "/") || s.cert != "" {
				continue
			}
			if s.cert, s.key = pems(i.text(b+"/apache_tls/"+d, 1<<20)); s.cert == "" {
				s.cert, s.key = pems(i.text(b+"/sslcerts/"+d+".crt", 1<<20) + "\n" + i.text(b+"/sslcerts/"+d+".cabundle", 1<<20) + "\n" + i.text(b+"/sslkeys/"+d+".key", 1<<20))
			}
		}
		return s
	}
	names := []string{"www." + main}
	for _, p := range parked {
		if p != "" {
			names = append(names, p, "www."+p)
		}
	}
	all := []foundSite{site(main, main, names...)}
	all[0].docroot = cmp.Or(all[0].docroot, "public_html")
	hidden := map[string]bool{}
	for _, a := range addons {
		hidden[a[1]] = true
		all = append(all, site(a[0], a[1], "www."+a[0]))
	}
	for _, s := range subs {
		if !hidden[s] {
			all = append(all, site(s, s))
		}
	}
	h := moved{homes[0], b + "/homedir"}
	mail, etc := h.To+"/mail", h.To+"/etc"
	dir, err := i.sites(h, all)
	if err != nil {
		return err
	}

	// Mail
	domains := map[string]bool{}
	for _, d := range slices.Concat(i.list(etc), i.list(mail), i.list(b+"/va")) {
		if n, err := core.Domain("domain", d.Name()); err == nil && n == d.Name() && strings.Contains(n, ".") {
			domains[n] = true
		}
	}
	for _, d := range slices.Sorted(maps.Keys(domains)) {
		m := core.ParcelMail{Domain: d, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}}
		quota := map[string]int{}
		for l := range strings.Lines(i.text(etc+"/"+d+"/quota", 4<<20)) {
			if n, v, ok := strings.Cut(strings.TrimSpace(l), ":"); ok {
				if bytes, err := strconv.ParseInt(v, 10, 64); err == nil {
					quota[n] = int(min(max(bytes>>20, 0), 1<<20))
				}
			}
		}
		seen := map[string]bool{}
		box := func(local, hash string) error {
			seen[local] = true
			a := i.mailbox(&m, local, hash, quota[local])
			if a == "" {
				return nil
			}
			return i.box(a, mail+"/"+d+"/"+local)
		}
		for l := range strings.Lines(i.text(etc+"/"+d+"/shadow", 16<<20)) {
			if p := strings.Split(strings.TrimSpace(l), ":"); len(p) > 1 && p[0] != "" && tame(p[0]) == p[0] && !strings.Contains(p[0], "/") {
				if err := box(p[0], p[1]); err != nil {
					return err
				}
			}
		}
		for _, x := range i.list(mail + "/" + d) {
			if n := x.Name(); x.IsDir() && !seen[n] && i.isDir(mail+"/"+d+"/"+n+"/cur") {
				if err := box(n, ""); err != nil {
					return err
				}
			}
		}
		for l := range strings.Lines(i.text(b+"/va/"+d, 16<<20)) {
			if from, to, ok := strings.Cut(strings.TrimSpace(l), ":"); ok && strings.TrimSpace(to) != f.Account {
				i.forward(&m, from, splitForwards(to))
			}
		}
		if len(m.Boxes)+len(m.Aliases) > 0 {
			f.Parcel.Mail = append(f.Parcel.Mail, m)
		}
	}
	if len(i.list(mail+"/cur"))+len(i.list(mail+"/new")) > 0 {
		i.note("The mail of the account itself (%s, without a mailbox) stays behind.", "Hesabın kendi postaları (%s, posta kutusu olmayan) gelmiyor.", f.Account)
	}

	if err := i.rest(h, dir, "mail", "etc", "ssl", "public_ftp", "www", "public_html", "cache", "perl5", "lscache"); err != nil {
		return err
	}

	// Databases, with the passwords from the list of rights
	logins := map[string]string{}
	rights := map[string][]string{} // the users of a database
	text := i.text(b+"/mysql.sql", 32<<20)
	for _, m := range reGrantHash.FindAllStringSubmatch(text, -1) {
		logins[m[1]] = strings.ToUpper(m[2])
	}
	for _, m := range reGrantOn.FindAllStringSubmatch(text, -1) {
		if db := strings.ReplaceAll(m[1], `\`, ""); !slices.Contains(rights[db], m[2]) && m[2] != f.Account {
			rights[db] = append(rights[db], m[2])
		}
	}
	var auth map[string]map[string]struct {
		Hash string `json:"pass_hash"`
	}
	if json.Unmarshal([]byte(i.text(b+"/mysql.sql-auth.json", 16<<20)), &auth) == nil {
		for u, hosts := range auth {
			for _, h := range hosts {
				if goodHash("mariadb", strings.ToUpper(h.Hash)) != "" {
					logins[u] = strings.ToUpper(h.Hash)
				}
			}
		}
	}
	var dbs []foundDB
	for _, d := range i.list(b + "/mysql") {
		name, ok := strings.CutSuffix(strings.TrimSuffix(d.Name(), ".gz"), ".sql")
		if !ok || d.IsDir() || name == "" {
			continue
		}
		x := foundDB{name: name, file: b + "/mysql/" + d.Name(), logins: map[string]string{}}
		for _, u := range rights[name] {
			x.logins[u] = logins[u]
		}
		dbs = append(dbs, x)
	}
	if err := i.databases(dbs); err != nil {
		return err
	}
	pg := []string{}
	for _, d := range i.list(b + "/psql") {
		if n, ok := strings.CutSuffix(d.Name(), ".tar"); ok {
			pg = append(pg, n)
		}
	}
	if len(pg) > 0 {
		i.note("PostgreSQL databases (%s) cannot come along. Export them as SQL and load them under Databases.", "PostgreSQL veritabanları (%s) gelemiyor. SQL olarak dışa aktarıp Veritabanları bölümünden yükleyin.", few(pg))
	}

	for _, d := range i.list(b + "/dnszones") {
		if n, ok := strings.CutSuffix(d.Name(), ".db"); ok {
			i.zone(n, i.text(b+"/dnszones/"+d.Name(), 8<<20))
		}
	}
	i.cron(i.text(b+"/cron/"+f.Account, 1<<20))

	for l := range strings.Lines(i.text(b+"/proftpdpasswd", 4<<20)) {
		p := strings.Split(strings.TrimSpace(l), ":")
		if len(p) < 6 || p[0] == f.Account || p[0] == f.Account+"_logs" || p[0] == "ftp" || p[0] == "anonymous" {
			continue
		}
		i.ftp(p[0], p[1], p[5])
	}
	if i.lists {
		i.note("Mailing lists cannot come along.", "Posta listeleri gelemiyor.")
	}
	return nil
}

var (
	reGrantHash = regexp.MustCompile(`'([^'\n]+)'@'[^'\n]*' IDENTIFIED (?:BY PASSWORD|WITH '?mysql_native_password'? (?:AS|USING)) '(\*[0-9A-Fa-f]{40})'`)
	reGrantOn   = regexp.MustCompile("ON `((?:[^`\\\\\n]|\\\\.)+)`\\.\\* TO '([^'\n]+)'@")
	reAnyPHP    = regexp.MustCompile(`php-?([5-9])\.?([0-9])`)
)

// phpVersion finds 8.1 in what panels write: ea-php81, alt-php81, plesk-php81-fpm, PHP 8.1.
func phpVersion(s string) string {
	if m := reAnyPHP.FindStringSubmatch(strings.ReplaceAll(strings.ToLower(s), " ", "")); m != nil {
		return m[1] + "." + m[2]
	}
	return ""
}

// splitForwards cuts a list of addresses at the commas outside quotes.
func splitForwards(s string) (out []string) {
	quoted, from := false, 0
	for n, c := range s {
		if c == '"' {
			quoted = !quoted
		} else if c == ',' && !quoted {
			out = append(out, s[from:n])
			from = n + 1
		}
	}
	return append(out, s[from:])
}

// plainYAML reads the simple files cPanel writes: words, lists of words and lists of pairs. It knows nothing else, so
// nothing in them can grow or refer to something.
func plainYAML(text string) (one map[string]string, many map[string][][2]string) {
	one, many = map[string]string{}, map[string][][2]string{}
	word := func(s string) string {
		s = strings.TrimSpace(s)
		if len(s) > 1 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
			s = s[1 : len(s)-1]
		}
		return s
	}
	now := ""
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, "\r\n \t")
		t := strings.TrimSpace(l)
		if t == "" || t == "---" || t[0] == '#' {
			continue
		}
		if item, ok := strings.CutPrefix(t, "- "); ok {
			many[now] = append(many[now], [2]string{"", word(item)})
			continue
		}
		k, v, ok := strings.Cut(t, ": ")
		if !ok {
			k = strings.TrimSuffix(t, ":")
		}
		if l[0] == ' ' || l[0] == '\t' {
			many[now] = append(many[now], [2]string{word(k), word(v)})
		} else if now = word(k); v != "" {
			one[now] = word(v)
		}
	}
	return one, many
}

// ftp keeps an FTP access whose folder came along.
func (i *importer) ftp(name, hash, dir string) {
	at, ok := i.st.place(path.Clean(dir))
	short, _, _ := strings.Cut(name, "@")
	short = strings.Trim(reNotFTP.ReplaceAllString(strings.ToLower(short), "-"), "-")
	if !ok || short == "" || !reCrypt.MatchString(hash) || len(i.st.Found.Parcel.FTP) >= 500 {
		i.note("The FTP access %q cannot come along. Make a new one under Files.", "%q FTP erişimi gelemiyor. Dosyalar bölümünden yenisini oluşturun.", brief(name))
		return
	}
	i.st.Found.Parcel.FTP = append(i.st.Found.Parcel.FTP, core.FTPUser{Name: short[:min(len(short), 20)], Hash: hash, Path: at})
}

var reNotFTP = regexp.MustCompile(`[^a-z0-9]+`)

// CyberPanel: backup-DOMAIN-DATE.tar.gz

func (i *importer) cyberPanel() error {
	f, b := &i.st.Found, i.base
	f.Kind = "cyberpanel"
	x := i.xml(b + "/meta.xml")
	if x == nil {
		return errArchive
	}
	domain, err := core.Domain("domain", x.get("masterDomain"))
	if err != nil {
		return errArchive.With(err)
	}
	f.Account = cmp.Or(x.get("externalApp"), "cyberpanel")
	if a, err := core.Email("email", x.get("email")); err == nil {
		f.Email = a
	}
	if i.is(b + "/public_html.tar.gz") { // an older archive
		if err := i.archive(b+"/public_html.tar.gz", b+"/public_html", nil); err != nil {
			return err
		}
	}
	if n := b + "/" + domain + ".tar.gz"; i.is(n) && !i.isDir(b+"/vmail") {
		if err := i.archive(n, b+"/vmail", nil); err != nil {
			return err
		}
	}
	// Newer archives hold the whole folder of the domain, others only what visitors see.
	h := moved{"/home/" + domain, b + "/public_html"}
	if !i.isDir(b + "/public_html/public_html") {
		h.To = b + "/home"
		if i.isDir(b + "/public_html") {
			if err := i.move(b+"/public_html", h.To+"/public_html"); err != nil {
				return err
			}
		}
		for at, to := range maps.Clone(i.links) {
			if rest, ok := strings.CutPrefix(at, b+"/public_html/"); ok {
				delete(i.links, at)
				i.links[h.To+"/public_html/"+rest] = to
			}
		}
	}
	main := foundSite{domain: domain, names: []string{"www." + domain}, docroot: "public_html", php: phpVersion(x.get("phpSelection"))}
	main.cert, main.key = pems(i.text(b+"/"+domain+".fullchain.pem", 1<<20) + "\n" + i.text(b+"/"+domain+".privkey.pem", 1<<20))
	for _, a := range x.all("alias") {
		if a.text != "" {
			main.names = append(main.names, a.text, "www."+a.text)
		}
	}
	all := []foundSite{main}
	if kids := x.kid("ChildDomains"); kids != nil {
		for _, c := range kids.kids {
			d := c.get("domain")
			if d == "" {
				continue
			}
			at, _ := strings.CutPrefix(path.Clean(c.get("path")), h.From+"/")
			s := foundSite{domain: d, names: []string{"www." + d}, docroot: at, php: phpVersion(c.get("phpSelection"))}
			if clean := tame(d); clean != "" && !strings.Contains(clean, "/") {
				s.cert, s.key = pems(i.text(b+"/"+clean+".fullchain.pem", 1<<20) + "\n" + i.text(b+"/"+clean+".privkey.pem", 1<<20))
			}
			all = append(all, s)
		}
	}
	dir, err := i.sites(h, all)
	if err != nil {
		return err
	}
	if err := i.rest(h, dir, "logs", "backup", "public_html"); err != nil {
		return err
	}

	m := core.ParcelMail{Domain: domain, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}}
	for _, e := range x.all("emailAccount") {
		local, d, _ := strings.Cut(strings.ToLower(e.get("email")), "@")
		if d != domain || tame(local) != local || strings.Contains(local, "/") {
			i.note("The mailbox %q has a name that cannot be used.", "%q posta kutusunun adı kullanılamıyor.", brief(e.get("email")))
			continue
		}
		if a := i.mailbox(&m, local, e.get("password"), 0); a != "" {
			if err := i.box(a, b+"/vmail/"+local+"/Maildir"); err != nil {
				return err
			}
		}
	}
	if len(m.Boxes) > 0 {
		f.Parcel.Mail = append(f.Parcel.Mail, m)
	}

	var dbs []foundDB
	if all := x.kid("Databases"); all != nil {
		for _, d := range all.kids {
			name := d.get("dbName")
			if !reOldDB.MatchString(name) {
				i.note("The database %q has a name that cannot be used.", "%q veritabanının adı kullanılamıyor.", brief(name))
				continue
			}
			one := foundDB{name: name, logins: map[string]string{}}
			for _, u := range append(d.all("databaseUsers"), d) {
				if n := u.get("dbUser"); n != "" {
					one.logins[n] = cmp.Or(strings.ToUpper(cmp.Or(u.get("password"), d.get("password"))), one.logins[n])
				}
			}
			for _, end := range []string{".sql", ".sql.gz"} {
				if i.is(b + "/" + name + end) {
					one.file = b + "/" + name + end
				}
			}
			if one.file == "" {
				i.note("The database %s is not in the archive.", "%s veritabanı arşivde yok.", name)
				continue
			}
			dbs = append(dbs, one)
		}
	}
	if err := i.databases(dbs); err != nil {
		return err
	}

	z := core.Zone{Name: domain, Records: []core.Record{}}
	for _, r := range x.all("dnsrecord") {
		v := []string{r.get("content")}
		switch kind := r.get("type"); kind {
		case "MX":
			v = append([]string{cmp.Or(r.get("priority"), "10")}, v...)
		case "SRV", "CAA":
			v = strings.Fields(strings.ReplaceAll(v[0], `"`, ""))
			if len(v) == 3 && kind == "SRV" {
				v = append([]string{cmp.Or(r.get("priority"), "0")}, v...)
			}
		case "TXT":
			v[0] = strings.Trim(v[0], `"`)
		case "A":
			if r.get("name") == domain && len(f.Parcel.IPs) == 0 {
				f.Parcel.IPs = append(f.Parcel.IPs, v[0])
			}
		}
		i.record(&z, shortName(r.get("name"), domain), r.get("type"), 0, v, func(n string) string { return strings.TrimSuffix(n, ".") })
	}
	if len(z.Records) > 0 {
		f.Parcel.Zones = append(f.Parcel.Zones, z)
	}
	return nil
}

// shortName makes "www" of "www.example.com." and "@" of the domain itself.
func shortName(name, zone string) string {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if name == zone {
		return "@"
	}
	s, _ := strings.CutSuffix(name, "."+zone)
	if s == name {
		return ""
	}
	return s
}

// Plesk: how the archives are laid out is documented, what the XML in them says is not. So the reader takes what it
// recognizes, and otherwise goes by the names of the files.

func (i *importer) pleskFiles() (out []string) {
	_ = fs.WalkDir(i.root.FS(), "raw", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipAll
		}
		if strings.Count(p, "/") > 7 && d.IsDir() {
			return fs.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".xml") && len(out) < 2000 {
			if f, err := i.root.Open(p); err == nil {
				head := make([]byte, 8<<10)
				n, _ := io.ReadFull(f, head)
				_ = f.Close()
				if bytes.Contains(head[:n], []byte("<migration-dump")) {
					out = append(out, p)
				}
			}
		}
		return nil
	})
	return out
}

func (i *importer) plesk(infos []string) error {
	f := &i.st.Found
	f.Kind = "plesk"
	files := map[string]string{} // the parts of the backup by their names
	_ = fs.WalkDir(i.root.FS(), "raw", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipAll
		}
		if !d.IsDir() && !strings.HasSuffix(p, ".xml") {
			files[path.Base(p)] = p
		}
		return nil
	})
	seen := map[string]*xmlNode{}
	order, odd := []string{}, 0
	for _, p := range infos {
		x := i.xml(p)
		if x == nil {
			odd++
			continue
		}
		for _, d := range x.all("domain") {
			name, err := core.Domain("domain", d.attr["name"])
			if err != nil {
				continue
			}
			// The file higher up may only name a domain that another file describes.
			if old := seen[name]; old == nil {
				order = append(order, name)
				seen[name] = d
			} else if d.size > old.size {
				seen[name] = d
			}
		}
		for _, k := range []string{"client", "reseller", "admin"} {
			for _, c := range x.all(k) {
				if a, err := core.Email("email", findText(c, "email")); err == nil && f.Email == "" {
					f.Email = a
				}
				f.Account = cmp.Or(f.Account, c.attr["name"])
			}
		}
	}
	if len(order) == 0 {
		return errArchive
	}
	if odd > 0 {
		i.note("%d descriptions in the backup are damaged or too large. What only they name is missing.", "Yedekteki %d açıklama dosyası bozuk ya da çok büyük. Yalnızca onların andığı şeyler eksik.", odd)
	}
	if len(order) > 1 {
		i.note("The backup holds %d subscriptions. All of them go to one customer.", "Yedekte %d abonelik var. Hepsi tek müşteriye gidiyor.", len(order))
	}
	var dbs []foundDB
	for n, name := range order {
		if err := i.pleskDomain("raw-plesk/"+strconv.Itoa(n), name, seen[name], files, &dbs); err != nil {
			return err
		}
	}
	if err := i.databases(dbs); err != nil {
		return err
	}
	return i.root.RemoveAll("raw-plesk")
}

func (i *importer) pleskDomain(tmp, domain string, d *xmlNode, files map[string]string, dbs *[]foundDB) error {
	f := &i.st.Found
	i.log("› " + domain)
	// part finds the file with something of this node.
	part := func(x *xmlNode, kinds ...string) (out []string) {
		for _, c := range x.all("cid") {
			if !slices.Contains(kinds, c.attr["type"]) {
				continue
			}
			for _, n := range c.all("content-file") {
				if p := files[path.Base(strings.TrimSpace(n.text))]; p != "" {
					out = append(out, p)
				}
			}
		}
		return out
	}
	hosting := d.kid("phosting")
	if hosting == nil {
		hosting = &xmlNode{}
	}
	h := moved{"/var/www/vhosts/" + domain, tmp + "/home"}
	root := cmp.Or(tame(hosting.attr["www-root"]), "httpdocs")
	content := part(hosting, "user-data", "docroot", "vhost", "domainuser")
	if len(content) == 0 {
		for _, n := range slices.Sorted(maps.Keys(files)) {
			if strings.Contains(files[n], "/"+domain+"/") && (strings.Contains(n, "user-data") || strings.Contains(n, "docroot")) {
				content = append(content, files[n])
			}
		}
	}
	for n, p := range content {
		at := tmp + "/part" + strconv.Itoa(n)
		if err := i.archive(p, at, nil); err != nil {
			return err
		}
		to := h.To
		if !i.isDir(at+"/httpdocs") && !i.isDir(at+"/"+root) { // only what visitors see
			to += "/" + root
		}
		if err := i.merge(at, to); err != nil {
			return err
		}
	}

	php := func(x *xmlNode) string {
		v := ""
		x.each(func(n *xmlNode) {
			for _, a := range slices.Sorted(maps.Keys(n.attr)) {
				if strings.Contains(a, "php") {
					v = cmp.Or(v, phpVersion(n.attr[a]))
				}
			}
			if strings.Contains(n.name, "php") {
				v = cmp.Or(v, phpVersion(n.text))
			}
		})
		return v
	}
	var certs [][2]string
	for _, c := range d.all("certificate") {
		if cert, key := pems(findText(c, "certificate-data") + "\n" + findText(c, "ca-certificate") + "\n" + findText(c, "private-key")); cert != "" && key != "" {
			certs = append(certs, [2]string{cert, key})
		}
	}
	site := func(name, dir string, x *xmlNode) foundSite {
		s := foundSite{domain: name, names: []string{"www." + name}, docroot: dir, php: cmp.Or(php(x), php(hosting))}
		for _, c := range certs {
			if certNames(c[0], name) {
				s.cert, s.key = c[0], c[1]
			}
		}
		return s
	}
	main := site(domain, root, hosting)
	for _, a := range d.all("domain-alias") {
		main.names = append(main.names, a.attr["name"], "www."+a.attr["name"])
	}
	all := []foundSite{main}
	for _, s := range d.all("site") {
		if n := s.attr["name"]; n != "" && n != domain {
			host := s
			if p := s.kid("phosting"); p != nil {
				host = p
			}
			all = append(all, site(n, cmp.Or(host.attr["www-root"], n), host))
		}
	}
	for _, s := range d.all("subdomain") {
		n := s.attr["name"]
		if n == "" {
			continue
		}
		if !strings.HasSuffix(n, "."+domain) {
			n += "." + domain
		}
		all = append(all, site(n, cmp.Or(s.attr["www-root"], "subdomains/"+s.attr["name"]+"/httpdocs"), s))
	}
	dir, err := i.sites(h, all)
	if err != nil {
		return err
	}
	if err := i.rest(h, dir, "logs", "statistics", "error_docs", "cgi-bin", "anon_ftp", "conf", "plesk-stat", root); err != nil {
		return err
	}

	// Mail
	m := core.ParcelMail{Domain: domain, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}}
	for n, u := range d.all("mailuser") {
		local := strings.ToLower(u.attr["name"])
		if core.MailLocal(local) != nil {
			i.note("The mailbox %q has a name that cannot be used.", "%q posta kutusunun adı kullanılamıyor.", brief(local+"@"+domain))
			continue
		}
		if x := first(u.all("mailbox")); x == nil || x.attr["enabled"] != "false" {
			quota := 0
			for _, l := range u.all("mailbox-quota") {
				if b, err := strconv.ParseInt(strings.TrimSpace(l.text), 10, 64); err == nil && b > 0 {
					quota = int(min(max(b>>20, 1), 1<<20))
				}
			}
			hash, err := i.pleskHash(first(u.all("password")))
			if err != nil {
				return err
			}
			a := i.mailbox(&m, local, hash, quota)
			for k, p := range part(u, "mailbox", "mailuser", "mail") {
				at := tmp + "/mail" + strconv.Itoa(n) + "-" + strconv.Itoa(k)
				if err := i.archive(p, at, nil); err != nil {
					return err
				}
				if a != "" && k == 0 {
					if err := i.box(a, i.maildir(at, local)); err != nil {
						return err
					}
				}
			}
		}
		to := []string{}
		for _, x := range slices.Concat(u.all("forwarding"), u.all("mailgroup-member"), u.all("redirect")) {
			if x.attr["enabled"] != "false" {
				to = append(to, splitForwards(x.text)...)
			}
		}
		if len(to) > 0 {
			i.forward(&m, local, to)
		}
		for _, x := range u.all("alias") {
			i.forward(&m, x.text, []string{local})
		}
	}
	if len(m.Boxes)+len(m.Aliases) > 0 {
		f.Parcel.Mail = append(f.Parcel.Mail, m)
	}

	// Databases
	for n, x := range d.all("database") {
		name := x.attr["name"]
		if t := x.attr["type"]; t != "" && t != "mysql" && t != "mariadb" {
			i.note("The database %s (%s) cannot come along. Export it as SQL and load it under Databases.", "%s veritabanı (%s) gelemiyor. SQL olarak dışa aktarıp Veritabanları bölümünden yükleyin.", brief(name), brief(t))
			continue
		}
		file := ""
		for _, p := range part(x, "sqldump", "database", "dbdump") {
			file = cmp.Or(file, i.sqlIn(p, tmp+"/db"+strconv.Itoa(n)))
		}
		if file == "" {
			i.note("The database %s is not in the archive.", "%s veritabanı arşivde yok.", brief(name))
			continue
		}
		one := foundDB{name: name, file: file, logins: map[string]string{}}
		for _, u := range x.all("dbuser") {
			if n := u.attr["name"]; n != "" {
				one.logins[n] = ""
				if p := first(u.all("password")); p != nil && p.attr["type"] == "plain" && p.text != "" {
					one.logins[n] = nativeHash(p.text)
				}
			}
		}
		*dbs = append(*dbs, one)
	}

	// DNS
	z := core.Zone{Name: domain, Records: []core.Record{}}
	for _, r := range d.all("dnsrec") {
		v := []string{r.attr["dst"]}
		switch r.attr["type"] {
		case "MX":
			v = append([]string{cmp.Or(r.attr["opt"], "10")}, v...)
		case "SRV":
			v = append(strings.Fields(r.attr["opt"]), v...)
		case "CAA":
			v = append([]string{"0"}, strings.Fields(r.attr["opt"]+" "+strings.ReplaceAll(v[0], `"`, ""))...)
		}
		i.record(&z, shortName(r.attr["src"], domain), r.attr["type"], 0, v, func(n string) string { return strings.TrimSuffix(n, ".") })
	}
	if len(z.Records) > 0 {
		f.Parcel.Zones = append(f.Parcel.Zones, z)
	}
	for _, ip := range d.all("ip-address") {
		if a := strings.TrimSpace(ip.text); a != "" && len(f.Parcel.IPs) < 20 && !slices.Contains(f.Parcel.IPs, a) {
			f.Parcel.IPs = append(f.Parcel.IPs, a)
		}
	}
	for _, c := range d.all("crontab") {
		i.cron(c.text)
	}
	if len(d.all("scheduled-task"))+len(d.all("scheduled-tasks")) > 0 {
		i.note("Scheduled jobs of %s cannot come along. Add them again under Scheduled jobs.", "%s zamanlanmış işleri gelemiyor. Zamanlanmış işler bölümünden yeniden ekleyin.", domain)
	}
	if len(d.all("ftpuser")) > 0 {
		i.note("Further FTP users of %s cannot come along. Make new ones under Files.", "%s ek FTP kullanıcıları gelemiyor. Dosyalar bölümünden yenilerini oluşturun.", domain)
	}
	return nil
}

// pleskHash makes a hash of a password Plesk kept readable. Most of them are locked with a key of the old server.
func (i *importer) pleskHash(p *xmlNode) (string, error) {
	if p == nil {
		return "", nil
	}
	word := strings.TrimSpace(p.text)
	if p.attr["type"] != "plain" || len(word) < 5 || strings.ContainsAny(word, "\r\n\x00") {
		return word, nil // perhaps it is a hash already
	}
	var b strings.Builder
	err := cmd{name: "openssl", args: []string{"passwd", "-6", "-stdin"}, in: strings.NewReader(word + "\n"), out: &b}.run(i.ctx)
	return strings.TrimSpace(b.String()), err
}

// maildir finds the mailbox in an unpacked part.
func (i *importer) maildir(at, local string) string {
	for _, p := range []string{at + "/Maildir", at + "/" + local + "/Maildir", at + "/" + local, at} {
		if i.isDir(p+"/cur") || i.isDir(p+"/new") {
			return p
		}
	}
	found := at
	_ = fs.WalkDir(i.root.FS(), at, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipAll
		}
		if d.IsDir() && (d.Name() == "cur" || d.Name() == "new") && !strings.HasPrefix(path.Base(path.Dir(p)), ".") {
			found = path.Dir(p)
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// merge moves the content of a folder into another one that may be there already, and the links with it.
func (i *importer) merge(from, to string) error {
	for at, target := range maps.Clone(i.links) {
		if rest, ok := strings.CutPrefix(at, from+"/"); ok {
			delete(i.links, at)
			i.links[to+"/"+rest] = target
		}
	}
	if !i.isDir(to) {
		return i.move(from, to)
	}
	for _, d := range i.list(from) {
		a, b := from+"/"+d.Name(), to+"/"+d.Name()
		var err error
		if d.IsDir() && i.isDir(b) {
			err = i.merge(a, b)
		} else if _, e := i.root.Lstat(b); e != nil {
			err = i.move(a, b)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// sqlIn returns the dump in a file: the file itself, or the biggest one in it when it is an archive.
func (i *importer) sqlIn(file, tmp string) string {
	f, err := i.root.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 4)
	_, _ = io.ReadFull(f, head)
	if string(head) != "PK\x03\x04" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return ""
		}
		r, err := decompressed(f)
		if err != nil {
			return ""
		}
		if start, _ := bufio.NewReader(r).Peek(262); len(start) < 262 || string(start[257:262]) != "ustar" {
			return file
		}
	}
	if err := i.archive(file, tmp, nil); err != nil {
		return ""
	}
	best, size := "", int64(0)
	_ = fs.WalkDir(i.root.FS(), tmp, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipAll
		}
		if st, err := d.Info(); err == nil && st.Mode().IsRegular() && st.Size() > size {
			best, size = p, st.Size()
		}
		return nil
	})
	return best
}

func certNames(chain, name string) bool {
	b, _ := pem.Decode([]byte(chain))
	if b == nil {
		return false
	}
	c, err := x509.ParseCertificate(b.Bytes)
	return err == nil && c.VerifyHostname(name) == nil
}

// Anything else: files, and a dump beside them

func (i *importer) plain(domain string) error {
	f := &i.st.Found
	f.Kind = "files"
	d, err := core.Domain("domain", domain)
	if err != nil {
		return core.Bad("domain", core.T("This is not a backup of a panel we know, so it is taken as the files of one website. Write the domain of that website.", "Bu, tanıdığımız bir panelin yedeği değil; tek bir sitenin dosyaları sayılıyor. Sitenin alan adını yazın."))
	}
	f.Account = "files"
	base, dumps := "raw", []string{}
	take := func(dir string) {
		for _, x := range i.list(dir) {
			if n := strings.ToLower(x.Name()); !x.IsDir() && (strings.HasSuffix(n, ".sql") || strings.HasSuffix(n, ".sql.gz")) && len(dumps) < 20 {
				dumps = append(dumps, dir+"/"+x.Name())
			}
		}
	}
	// Folders around everything say nothing.
	for take(base); ; take(base) {
		in := i.list(base)
		in = slices.DeleteFunc(in, func(x fs.DirEntry) bool {
			return !x.IsDir() && slices.Contains(dumps, base+"/"+x.Name()) || x.Name() == "__MACOSX" || x.Name() == ".DS_Store"
		})
		if len(in) != 1 || !in[0].IsDir() || slices.Contains(visible, in[0].Name()) && !slices.Contains([]string{"htdocs"}, in[0].Name()) {
			break
		}
		base += "/" + in[0].Name()
	}
	h, docroot := moved{nowhere, base}, ""
	index := i.is(base+"/index.php") || i.is(base+"/index.html") || i.is(base+"/index.htm")
	for _, n := range visible {
		if docroot == "" && !index && i.isDir(base+"/"+n) {
			docroot = n
		}
	}
	program := docroot == "public" || docroot == "web"
	if docroot == "" || program {
		h.To = path.Dir(base)
		if base == "raw" {
			h.To = "raw-site"
			if err := i.merge("raw", "raw-site/site"); err != nil {
				return err
			}
			for n, x := range dumps {
				if rest, ok := strings.CutPrefix(x, "raw/"); ok {
					dumps[n] = "raw-site/site/" + rest
				}
			}
			base = "raw-site/site"
		}
		docroot = path.Join(path.Base(base), docroot)
	}
	var dbs []foundDB
	for n, x := range dumps { // out of the folder that visitors see
		to := "sql/" + strconv.Itoa(n)
		if err := i.move(x, to); err != nil {
			return err
		}
		dbs = append(dbs, foundDB{file: to})
	}
	if len(dbs) > 1 {
		for n := range dbs {
			dbs[n].name = strings.Trim(reNotDB.ReplaceAllString(strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(path.Base(dumps[n]), ".gz"), ".sql")), "_"), "_")
		}
	}
	dir, err := i.sites(h, []foundSite{{domain: d, names: []string{"www." + d}, docroot: docroot}})
	if err != nil {
		return err
	}
	if !program && h.To == base {
		if err := i.rest(h, dir); err != nil {
			return err
		}
	}
	if err := i.databases(dbs); err != nil {
		return err
	}
	for _, x := range []string{"sql", "raw-site"} {
		if err := i.root.RemoveAll(x); err != nil {
			return err
		}
	}
	return nil
}

// nowhere stands for the folder on the old server when nobody knows it. No path begins like this.
const nowhere = "/\x01"

// visible are the usual names of the folder that visitors see.
var visible = []string{"public_html", "httpdocs", "htdocs", "www", "public", "web"}

// XML

// xmlNode is one element. Nothing outside the file is read, and there are no entities to grow.
type xmlNode struct {
	name string
	attr map[string]string
	text string
	kids []*xmlNode
	size int
}

// mostNodes is how many elements all the files of one import may have together: every one stays in memory.
const mostNodes = 300_000

func (i *importer) xml(p string) *xmlNode { return parseXML(i.text(p, 16<<20), &i.nodes) }

// parseXML adds to nodes what it reads. A file that goes over the limit is not read at all.
func parseXML(text string, nodes *int) *xmlNode {
	d := xml.NewDecoder(strings.NewReader(text))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	top := &xmlNode{}
	open := []*xmlNode{top}
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil
		}
		now := open[len(open)-1]
		switch t := t.(type) {
		case xml.StartElement:
			if *nodes += 1 + len(t.Attr); len(open) > 200 || *nodes > mostNodes {
				return nil
			}
			x := &xmlNode{name: t.Name.Local}
			if len(t.Attr) > 0 {
				x.attr = map[string]string{}
			}
			for _, a := range t.Attr {
				x.attr[a.Name.Local] = a.Value
			}
			now.kids = append(now.kids, x)
			open = append(open, x)
		case xml.EndElement:
			if len(open) > 1 {
				now.text = strings.TrimSpace(now.text)
				open = open[:len(open)-1]
				open[len(open)-1].size += now.size + 1
			}
		case xml.CharData:
			if len(open) > 1 && len(now.text)+len(t) < 1<<20 {
				now.text += string(t)
			}
		}
	}
	if len(top.kids) == 0 {
		return nil
	}
	return top.kids[0]
}

func (x *xmlNode) kid(name string) *xmlNode {
	for _, k := range x.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

func (x *xmlNode) get(name string) string {
	if k := x.kid(name); k != nil {
		return k.text
	}
	return ""
}

func (x *xmlNode) each(f func(*xmlNode)) {
	f(x)
	for _, k := range x.kids {
		k.each(f)
	}
}

// all finds the elements of a name below this one, but not those inside each other.
func (x *xmlNode) all(name string) (out []*xmlNode) {
	for _, k := range x.kids {
		if k.name == name {
			out = append(out, k)
		} else {
			out = append(out, k.all(name)...)
		}
	}
	return out
}

func first(all []*xmlNode) *xmlNode {
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

func findText(x *xmlNode, name string) string {
	if k := first(x.all(name)); k != nil {
		return k.text
	}
	return ""
}
