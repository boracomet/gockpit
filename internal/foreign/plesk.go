package foreign

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// node is any element of the description of a Plesk backup. Its form differs between versions, so elements are looked
// for by name and not at a fixed place.
type node struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Kids    []node     `xml:",any"`
}

func (n *node) attr(name string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// all collects the elements of a name, but does not look into elements named in stop.
func (n *node) all(name string, stop ...string) (out []*node) {
	for i := range n.Kids {
		k := &n.Kids[i]
		if k.XMLName.Local == name {
			out = append(out, k)
		} else if !slices.Contains(stop, k.XMLName.Local) {
			out = append(out, k.all(name, stop...)...)
		}
	}
	return out
}

func (n *node) first(name string, stop ...string) *node {
	if all := n.all(name, stop...); len(all) > 0 {
		return all[0]
	}
	return &node{}
}

func (n *node) kid(name string) string {
	for i := range n.Kids {
		if n.Kids[i].XMLName.Local == name {
			return n.Kids[i].text()
		}
	}
	return ""
}

// anywhere finds an attribute, or a setting of that name, below an element.
func (n *node) anywhere(name, stop string) string {
	if v := n.attr(name); v != "" {
		return v
	}
	if n.attr("name") == name || n.kid("name") == name {
		return cmp.Or(n.kid("value"), n.text())
	}
	for i := range n.Kids {
		if n.Kids[i].XMLName.Local != stop {
			if v := n.Kids[i].anywhere(name, stop); v != "" {
				return v
			}
		}
	}
	return ""
}

func (n *node) text() string { return strings.TrimSpace(n.Text) }

var (
	rePleskPart = regexp.MustCompile(`^(?:.*_)?(user-data|domainmail|sqldump|databases?|vhost|private|statistics|conf|webstat|phosting|sites?|maildirs?|mail)_(\d{6,14})\.(?:tgz|tar|tar\.gz|tzst|tar\.zst|zip)(\d*)$`)
)

// isInfo tells whether a file is a description of a Plesk backup. Usually its name says so; the begin of the file always does.
func (r *reader) isInfo(p string, d fs.DirEntry) bool {
	if !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".xml") {
		return false
	}
	f, err := r.root.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 8<<10)
	n, _ := io.ReadFull(f, head)
	return bytes.Contains(head[:n], []byte("<migration-dump"))
}

func (r *reader) isPlesk() (yes bool) {
	_ = fs.WalkDir(r.root.FS(), raw, func(p string, d fs.DirEntry, err error) error {
		if err == nil && r.isInfo(p, d) {
			yes = true
			return fs.SkipAll
		}
		return nil
	})
	return yes
}

// plesk reads a backup made with the Backup Manager of Plesk, for one subscription, a client or a whole server.
func (r *reader) plesk() error {
	f := &r.f
	f.Kind = "plesk"
	// The description of a client may only name its domains and leave the rest to theirs, so all of them are read.
	var docs []node
	var parts []string
	var split bool
	odd := 0
	r.named = map[string][]string{}
	err := fs.WalkDir(r.root.FS(), raw, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		if r.isInfo(p, d) {
			var n node
			if readXML(r.small(p, 64<<20), &n) == nil {
				docs = append(docs, n)
			} else {
				odd++
			}
		} else {
			r.named[d.Name()] = append(r.named[d.Name()], p)
		}
		if m := rePleskPart.FindStringSubmatch(d.Name()); m != nil {
			if m[3] != "" {
				split = true
			}
			parts = append(parts, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if split {
		return core.Conflict(core.T("This Plesk backup is cut into volumes. Make one without “Multivolume backup” and try again.", "Bu Plesk yedeği parçalara bölünmüş. “Çok birimli yedek” seçeneği olmadan yeniden yedek alın."))
	}
	var domains []*node
	add := func(d *node) {
		name, _ := core.Domain("domain", d.attr("name"))
		for i, o := range domains {
			if n, _ := core.Domain("domain", o.attr("name")); n == name {
				if len(d.Kids) > len(o.Kids) {
					domains[i] = d
				}
				return
			}
		}
		if name != "" {
			domains = append(domains, d)
		}
	}
	for i := range docs {
		for _, d := range docs[i].all("domain") {
			add(d)
		}
		if f.Name == "" {
			f.Name = docs[i].first("client").attr("name")
		}
		for _, k := range docs[i].all("pinfo") {
			if k.attr("name") == "email" && f.Parcel.Owner.Email == "" {
				f.Parcel.Owner.Email = k.text()
			}
		}
	}
	if len(domains) == 0 {
		return errBroken
	}
	if odd > 0 {
		r.note("%d descriptions in the backup are damaged or too large. What only they name is missing.", "Yedekteki %d açıklama dosyası bozuk ya da çok büyük. Yalnızca onların andığı şeyler eksik.", odd)
	}
	if len(domains) > 1 {
		r.note("This backup holds %d subscriptions. All of them go into one account.", "Bu yedekte %d abonelik var. Hepsi tek hesaba gelir.", len(domains))
	}
	for _, d := range domains {
		if err := r.pleskDomain(d, parts); err != nil {
			return err
		}
	}
	if slices.ContainsFunc(domains, func(d *node) bool { return len(d.all("ftpuser")) > 0 }) {
		r.note("FTP accounts are left out: Plesk stores their passwords in a form only it can read.", "FTP hesapları alınmaz: Plesk parolalarını yalnızca kendisinin okuyabildiği biçimde saklar.")
	}
	if slices.ContainsFunc(domains, func(d *node) bool { return len(d.all("maillists")) > 0 && len(d.all("maillist")) > 0 }) {
		r.note("Mailing lists are not taken over.", "E-posta listeleri alınmaz.")
	}
	return nil
}

// parts finds the files an element names as its own. They are used when the folders of the archive do not tell.
func (r *reader) parts(n *node, kinds ...string) (out []string) {
	for _, c := range n.all("cid") {
		if !slices.Contains(kinds, c.attr("type")) {
			continue
		}
		for _, f := range c.all("content-file") {
			all := r.named[path.Base(f.text())]
			at := slices.IndexFunc(all, func(p string) bool {
				return strings.HasSuffix(p, "/"+strings.Trim(path.Join(c.attr("path"), path.Base(f.text())), "/"))
			})
			switch {
			case at >= 0:
				out = append(out, all[at])
			case len(all) == 1:
				out = append(out, all[0])
			}
		}
	}
	return out
}

// letters looks for the folder with the messages in an unpacked part.
func (r *reader) letters(at string) (found string) {
	_ = fs.WalkDir(r.root.FS(), at, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && (d.Name() == "cur" || d.Name() == "new") && !strings.HasPrefix(path.Base(path.Dir(p)), ".") {
			found = path.Dir(p)
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func (r *reader) pleskDomain(d *node, parts []string) error {
	name, err := core.Domain("domain", d.attr("name"))
	if err != nil {
		return nil
	}
	// mine finds the archives of a kind that belong to this domain: they lie in a folder with its name.
	mine := func(kind string) (out []string) {
		for _, p := range parts {
			at := strings.Split(path.Dir(p), "/")
			i := slices.Index(at, "domains")
			if m := rePleskPart.FindStringSubmatch(path.Base(p)); m == nil || !strings.HasPrefix(m[1], kind) || i >= 0 && i+1 < len(at) && !strings.EqualFold(at[i+1], name) && at[i+1] != d.attr("name") {
				continue
			}
			out = append(out, p)
		}
		return out
	}
	for _, ip := range d.all("ip-address") {
		if a, err := core.Net("ip", ip.text()); err == nil && !strings.Contains(a, "/") && !slices.Contains(r.f.Parcel.IPs, a) {
			r.f.Parcel.IPs = append(r.f.Parcel.IPs, a)
		}
	}

	// Websites
	host := d.first("phosting", "sites")
	php := func(h *node) string {
		return cmp.Or(h.anywhere("php_handler_id", "sites"), h.anywhere("php-handler-id", "sites"))
	}
	root := func(h *node, or string) string {
		w := h.attr("www-root")
		if w == "" {
			return or
		}
		return strings.TrimPrefix(w, "/var/www/vhosts/"+name+"/")
	}
	var webs []web
	if len(host.Attrs)+len(host.Kids) > 0 || len(mine("user-data")) > 0 {
		if s := r.site(name, php(host)); s != nil {
			webs = append(webs, web{s.ID, root(host, "httpdocs")})
			r.pleskCert(s, d, host)
		}
	}
	for _, sites := range d.all("sites") {
		for _, x := range sites.all("site") {
			h := x.first("phosting")
			if len(h.Attrs)+len(h.Kids) == 0 {
				r.note("%s has no website over there, only a name.", "%s adının orada sitesi yok, yalnızca adı var.", x.attr("name"))
				continue
			}
			if s := r.site(x.attr("name"), php(h)); s != nil {
				webs = append(webs, web{s.ID, root(h, x.attr("name"))})
				r.pleskCert(s, d, h)
			}
		}
	}
	for _, x := range d.all("subdomain") { // older versions
		n := x.attr("name")
		if n == "" {
			continue
		}
		if !strings.HasSuffix(n, "."+name) {
			n += "." + name
		}
		if s := r.site(n, cmp.Or(php(x), php(host))); s != nil {
			webs = append(webs, web{s.ID, root(x, "subdomains/"+x.attr("name")+"/httpdocs")})
			r.pleskCert(s, d, x)
		}
	}
	for _, a := range slices.Concat(d.all("domain-alias"), d.all("alias", "mailsystem", "sites", "mailuser")) {
		if len(webs) > 0 && a.attr("name") != "" && a.attr("web") != "false" {
			r.alias(r.siteByID(webs[0].id), a.attr("name"))
		}
	}

	// Mail
	at := raw + "/.mail-" + name
	for _, p := range slices.Concat(mine("domainmail"), mine("mail")) {
		if err := r.left.unpack(r.root, p, at); err != nil {
			return err
		}
	}
	folder := func(local string) string {
		for _, p := range []string{at + "/" + local, at + "/" + name + "/" + local, at + "/mailnames/" + name + "/" + local} {
			if r.dir(p) {
				return p
			}
		}
		return ""
	}
	forwards := map[string][]string{}
	mails := func(m *node, domain string) error {
		for _, u := range m.all("mailuser") {
			local := strings.ToLower(u.attr("name"))
			if local == "" || path.Base(local) != local {
				continue
			}
			address := local + "@" + domain
			var goes []string
			if u.attr("forwarding-enabled") != "false" {
				for _, x := range slices.Concat(u.all("forwarding"), u.all("redirect"), u.all("mailgroup-member")) {
					if x.attr("enabled") == "false" {
						continue
					}
					goes = append(goes, strings.Fields(strings.NewReplacer(",", " ", ";", " ").Replace(x.text()))...)
				}
			}
			for _, x := range u.all("alias") {
				forwards[strings.ToLower(x.text())+"@"+domain] = []string{address}
			}
			if u.attr("mailbox-enabled") == "false" || len(u.all("mailbox")) == 0 && len(goes) > 0 {
				forwards[address] = goes
				continue
			}
			if len(goes) > 0 {
				r.note("%s has a mailbox and also sends its mail on to %s. Here an address does one of both, so only the mailbox is made.", "%s adresinin hem posta kutusu var hem de postayı %s adresine iletiyor. Burada bir adres ikisinden birini yapar, bu yüzden yalnızca posta kutusu açılır.", address, strings.Join(goes, ", "))
			}
			word := u.first("password")
			hash := ""
			switch word.attr("type") {
			case "crypt", "":
				hash = word.text()
			case "plain":
				hash = plainWord + word.text()
			}
			lies := folder(local)
			if lies == "" { // a file for every mailbox
				for i, p := range r.parts(u, "mailbox", "mailuser", "mail", "maildir") {
					to := at + "/.one-" + itoa(int64(i)) + "-" + local
					if err := r.left.unpack(r.root, p, to); err != nil {
						return err
					}
					lies = cmp.Or(lies, r.letters(to))
				}
			}
			mb := 0
			if n := max(parseInt(u.attr("mailbox-quota")), parseInt(u.first("mailbox-quota").text())); n > 0 {
				mb = int(n >> 20)
			}
			if err := r.box(address, hash, quota(mb), lies); err != nil {
				return err
			}
		}
		for _, x := range m.all("catch-all") {
			if strings.Contains(x.text(), "@") {
				forwards["@"+domain] = strings.Fields(x.text())
			}
		}
		return nil
	}
	if err := mails(d.first("mailsystem", "sites"), name); err != nil {
		return err
	}
	for _, sites := range d.all("sites") {
		for _, x := range sites.all("site") {
			if n, err := core.Domain("domain", x.attr("name")); err == nil {
				if err := mails(x.first("mailsystem"), n); err != nil {
					return err
				}
			}
		}
	}
	for _, from := range sorted(forwards) {
		if !slices.Contains(r.mails(), from) {
			r.forward(from, forwards[from])
		}
	}

	// DNS
	zone := func(of *node, domain string, stop ...string) {
		var recs []core.Record
		for _, x := range of.all("dnsrec", stop...) {
			rec := core.Record{Name: strings.TrimSuffix(x.attr("src"), "."), Type: x.attr("type"), Value: x.attr("dst")}
			switch strings.ToUpper(rec.Type) {
			case "MX":
				rec.Prio = int(parseInt(x.attr("opt")))
			case "SRV": // "0 5 5060": what stands before the name of the target
				if o := strings.Fields(x.attr("opt")); len(o) == 3 {
					rec.Prio = int(parseInt(o[0]))
					rec.Value = o[1] + " " + o[2] + " " + rec.Value
				}
			case "CAA":
				rec.Value = strings.TrimSpace(x.attr("opt")) + ` "` + strings.Trim(rec.Value, `"`) + `"`
			case "PTR":
				continue
			}
			recs = append(recs, rec)
		}
		if len(recs) > 0 {
			r.zone(domain, recs)
		}
	}
	zone(d, name, "sites")
	for _, sites := range d.all("sites") {
		for _, x := range sites.all("site") {
			zone(x, x.attr("name"))
		}
	}

	if err := r.pleskDB(d, name, parts); err != nil {
		return err
	}

	// Files
	if len(webs) == 0 {
		return nil
	}
	home := raw + "/.home-" + name
	content := slices.Concat(mine("user-data"), mine("vhost"), mine("phosting"))
	if len(content) == 0 {
		content = r.parts(d, "user-data", "docroot", "vhost", "domainuser")
	}
	for _, p := range content {
		if err := r.left.unpack(r.root, p, home); err != nil {
			return err
		}
	}
	first := home
	if r.dir(home + "/" + name + "/httpdocs") {
		first = home + "/" + name
	}
	if err := r.settle(first, []string{"/var/www/vhosts/" + name}, webs); err != nil {
		return err
	}
	for _, c := range slices.Concat(d.all("cron"), d.all("crontab"), d.all("scheduled-tasks")) {
		for l := range strings.Lines(c.Text) {
			if w := strings.Fields(l); len(w) > 5 && !strings.HasPrefix(w[0], "#") {
				r.job(strings.Join(w[:5], " "), strings.Join(w[5:], " "))
			}
		}
	}
	return nil
}

// pleskCert finds the certificate a website uses. Its parts are written with %-signs.
func (r *reader) pleskCert(s *core.ParcelSite, d, h *node) {
	want := h.first("certificate-ref").text() + h.attr("certificate-ref")
	for _, c := range d.all("certificate") {
		if want != "" && c.attr("name") != want {
			continue
		}
		var all [][]byte
		for _, k := range c.Kids {
			all = append(all, []byte(unescape(k.text())))
		}
		if err := r.cert(s, all...); err != nil {
			r.log("! " + err.Error())
		}
		return
	}
}

func (r *reader) pleskDB(d *node, name string, parts []string) error {
	for _, x := range d.all("database") {
		db := x.attr("name")
		if db == "" || path.Base(db) != db {
			continue
		}
		if t := x.attr("type"); t != "" && t != "mysql" && t != "mariadb" {
			r.note("%s is a %s database. Only MySQL and MariaDB are taken over.", "%s bir %s veritabanı. Yalnızca MySQL ve MariaDB alınır.", db, t)
			continue
		}
		u := x.first("dbuser")
		hash := ""
		if p := u.first("password"); p.attr("type") != "sym" {
			hash = p.text()
			if p.attr("type") == "plain" {
				hash = nativeHash(hash)
			}
		}
		from := ""
		for _, p := range parts {
			// databases/NAME_ID/backup_sqldump_DATE.tgz
			dir := path.Base(path.Dir(p))
			if (dir == db || strings.HasPrefix(dir, db+"_") && parseInt(dir[len(db)+1:]) > 0) && strings.Contains(p, "/databases/") {
				from = p
			}
		}
		if all := r.parts(x, "sqldump", "database", "dbdump"); from == "" && len(all) > 0 {
			from = all[0]
		}
		if from == "" {
			r.note("The database %s is not in the archive.", "%s veritabanı arşivde yok.", db)
			continue
		}
		at := raw + "/.db-" + itoa(int64(len(r.f.Parcel.Databases)))
		if err := r.left.unpack(r.root, from, at); err != nil {
			return err
		}
		dump, size := "", int64(-1)
		err := fs.WalkDir(r.root.FS(), at, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if st, err := e.Info(); err == nil && st.Size() > size {
					dump, size = p, st.Size()
				}
			}
			return err
		})
		if err != nil {
			return err
		}
		if dump != "" {
			if err := r.database(db, u.attr("name"), hash, dump, 0); err != nil {
				return err
			}
		}
	}
	return nil
}
