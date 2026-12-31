package foreign

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// cpanel reads what /scripts/pkgacct packs and what "Download a Full Account Backup" gives: cpmove-NAME.tar.gz and
// backup-DATE_NAME.tar.gz.
func (r *reader) cpanel(top string) error {
	f := &r.f
	f.Kind = "cpanel"
	for _, e := range r.list(top + "/cp") {
		if e.Type().IsRegular() {
			f.Name = e.Name()
			break
		}
	}
	user := map[string]string{}
	for _, l := range r.lines(top + "/cp/" + f.Name) {
		if k, v, ok := strings.Cut(l, "="); ok {
			user[k] = v
		}
	}
	if u := user["USER"]; u != "" {
		f.Name = u
	}
	f.Parcel.Owner.Email = user["CONTACTEMAIL"]
	f.Parcel.Owner.Plan = user["PLAN"]
	if ip, err := core.Net("ip", user["IP"]); err == nil && !strings.Contains(ip, "/") {
		f.Parcel.IPs = append(f.Parcel.IPs, ip)
	}
	if r.exists(top + "/homedir.tar") { // very large accounts have their files in an archive of their own
		if err := r.left.unpack(r.root, top+"/homedir.tar", top+"/homedir"); err != nil {
			return err
		}
	}
	home := top + "/homedir"
	was := []string{"/home/" + f.Name}
	for _, l := range r.lines(top + "/homedir_paths") {
		if strings.HasPrefix(l, "/") && !slices.Contains(was, path.Clean(l)) && len(was) < 5 {
			was = append(was, path.Clean(l))
		}
	}

	// Websites
	main := yaml(string(r.small(top+"/userdata/main", 4<<20)))
	domain := main.one("main_domain")
	if domain == "" {
		domain = user["DNS"]
	}
	addons := main.pairs("addon_domains")
	if len(addons) == 0 {
		for _, l := range r.lines(top + "/addons") {
			if a, sub, ok := strings.Cut(l, "="); ok {
				addons = append(addons, [2]string{a, strings.Replace(sub, "_", ".", 1)})
			}
		}
	}
	folders := map[string]string{} // of subdomains, from the older list
	for _, name := range []string{"sds", "sds2"} {
		for _, l := range r.lines(top + "/" + name) {
			sub, dir, _ := strings.Cut(l, "=")
			sub = strings.Replace(sub, "_", ".", 1)
			if folders[sub] == "" {
				folders[sub] = dir
			}
		}
	}
	php := func(name string) string {
		return yaml(string(r.small(top+"/userdata/"+path.Base(name), 1<<20))).one("phpversion")
	}
	docs := func(name, or string) string {
		d := yaml(string(r.small(top+"/userdata/"+path.Base(name), 1<<20))).one("documentroot")
		for _, h := range was {
			if rest, ok := strings.CutPrefix(d, h+"/"); ok {
				return rest
			}
		}
		if d := folders[name]; d != "" {
			return d
		}
		return or
	}
	var webs []web
	add := func(name, from, or string) {
		if s := r.site(name, php(from)); s != nil {
			webs = append(webs, web{s.ID, docs(from, or)})
			if err := r.cert(s, r.small(top+"/apache_tls/"+s.Domain, 1<<20), r.small(top+"/sslkeys/"+s.Domain+".key", 1<<20), r.small(top+"/sslcerts/"+s.Domain+".crt", 1<<20), r.small(top+"/sslcerts/"+s.Domain+".cabundle", 1<<20)); err != nil {
				r.log("! " + err.Error())
			}
		}
	}
	add(domain, domain, "public_html")
	if len(webs) == 0 {
		return errBroken
	}
	parked := main.many("parked_domains")
	if len(parked) == 0 {
		for _, l := range r.lines(top + "/pds") {
			name, _, _ := strings.Cut(l, "=")
			parked = append(parked, name)
		}
	}
	for _, name := range parked {
		r.alias(r.siteByID(webs[0].id), name)
	}
	var taken []string
	for _, a := range addons {
		taken = append(taken, a[1])
		add(a[0], a[1], "public_html/"+a[0])
	}
	subs := main.many("sub_domains")
	if len(subs) == 0 {
		for name := range folders {
			subs = append(subs, name)
		}
		slices.Sort(subs)
	}
	for _, name := range subs {
		if slices.Contains(taken, name) {
			continue // cPanel makes one for every addon domain
		}
		if strings.HasPrefix(name, "_wildcard_") {
			r.note("%s is for every name below the domain. Add it to the website here by hand.", "%s, alan adının altındaki her ad için. Buradaki siteye elle ekleyin.", strings.Replace(name, "_wildcard_", "*", 1))
			continue
		}
		add(name, name, "public_html/"+strings.Split(name, ".")[0])
	}

	if err := r.cpanelMail(top, home, domain); err != nil {
		return err
	}
	for _, e := range r.list(top + "/dnszones") {
		if name, ok := strings.CutSuffix(e.Name(), ".db"); ok {
			recs := parseZone(string(r.small(top+"/dnszones/"+e.Name(), 4<<20)), name)
			r.zone(name, recs)
		}
	}
	if err := r.cpanelDB(top); err != nil {
		return err
	}
	if err := r.settle(home, was, webs); err != nil {
		return err
	}
	for _, e := range r.list(top + "/cron") {
		r.crontab(top + "/cron/" + e.Name())
	}
	for _, l := range r.lines(top + "/proftpdpasswd") {
		p := strings.Split(l, ":")
		if len(p) < 6 || p[0] == f.Name || strings.HasSuffix(p[0], "_logs") {
			continue
		}
		name, _, _ := strings.Cut(p[0], "@")
		r.ftp(name, p[1], p[5])
	}
	var pg []string
	for _, e := range r.list(top + "/psql") {
		if name, ok := strings.CutSuffix(e.Name(), ".tar"); ok && len(pg) < 20 {
			pg = append(pg, name)
		}
	}
	if len(pg) > 0 {
		r.note("PostgreSQL databases of cPanel are not taken over: %s. Export them there and load them here under Databases.", "cPanel'in PostgreSQL veritabanları alınmaz: %s. Orada dışa aktarıp burada Veritabanları bölümünden yükleyin.", strings.Join(pg, ", "))
	}
	if len(r.list(top+"/mm")) > 0 || len(r.list(top+"/mma")) > 0 {
		r.note("Mailing lists are not taken over.", "E-posta listeleri alınmaz.")
	}
	if user["HASSHELL"] == "1" || r.exists(home+"/.ssh/authorized_keys") {
		r.note("SSH keys are left out on purpose. Add the ones you still use again.", "SSH anahtarları bilerek alınmaz. Hâlâ kullandıklarınızı yeniden ekleyin.")
	}
	return nil
}

func (r *reader) cpanelMail(top, home, domain string) error {
	// Most mailboxes stand in a list. Some archives have only their folders.
	var domains []string
	for _, e := range slices.Concat(r.list(home+"/etc"), r.list(home+"/mail")) {
		if d := e.Name(); e.IsDir() && !strings.HasPrefix(d, ".") && strings.Contains(d, ".") && !slices.Contains(domains, d) {
			domains = append(domains, d)
		}
	}
	for _, d := range domains {
		at := home + "/etc/" + d
		hashes, quotas, names := map[string]string{}, map[string]int{}, []string{}
		for _, l := range r.lines(at + "/shadow") {
			if p := strings.Split(l, ":"); len(p) > 1 {
				hashes[p[0]] = p[1]
				names = append(names, p[0])
			}
		}
		for _, l := range r.lines(at + "/passwd") {
			if name, _, _ := strings.Cut(l, ":"); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		for _, l := range r.lines(at + "/quota") {
			if name, size, ok := strings.Cut(l, ":"); ok {
				n, _ := strconv.ParseInt(size, 10, 64)
				quotas[name] = int(n >> 20)
			}
		}
		for _, e := range r.list(home + "/mail/" + d) {
			if name := e.Name(); !slices.Contains(names, name) && r.dir(home+"/mail/"+d+"/"+name+"/cur") {
				names = append(names, name)
			}
		}
		for _, name := range names {
			if err := r.box(name+"@"+d, hashes[name], quota(quotas[name]), home+"/mail/"+d+"/"+path.Base(name)); err != nil {
				return err
			}
		}
	}
	// Letters to the account itself have no mailbox of their own over there.
	n := len(r.list(home+"/mail/cur")) + len(r.list(home+"/mail/new"))
	if n > 0 {
		r.note("%d letters lie in the system mailbox of the account and stay behind: messages of the server and of programs.", "Hesabın sistem posta kutusunda %d ileti var ve orada kalıyor: sunucunun ve programların iletileri.", n)
	}
	for _, e := range r.list(top + "/va") {
		for _, l := range r.lines(top + "/va/" + e.Name()) {
			from, to, ok := strings.Cut(l, ":")
			if !ok {
				continue
			}
			to = strings.TrimSpace(to)
			if from == "*" {
				from = "@" + e.Name()
			} else if !strings.Contains(from, "@") {
				continue
			}
			switch {
			case strings.HasPrefix(to, ":fail:"), strings.HasPrefix(to, `":fail:`), strings.HasPrefix(to, ":blackhole:"), to == r.f.Name:
				continue
			case strings.Contains(to, "autorespond"):
				r.note("The automatic answer of %s is not taken over. Write it again in the mailbox.", "%s adresinin otomatik yanıtı alınmaz. Posta kutusunda yeniden yazın.", from)
				continue
			case strings.Contains(to, "|"):
				r.note("Mail to %s went into a program. That is not possible here.", "%s adresine gelen postalar bir programa gidiyordu. Bu burada mümkün değil.", from)
				continue
			}
			if m := strings.ToLower(from); slices.ContainsFunc(r.mails(), func(a string) bool { return a == m }) {
				r.note("%s has a mailbox and also sends its mail on to %s. Here an address does one of both, so only the mailbox is made.", "%s adresinin hem posta kutusu var hem de postayı %s adresine iletiyor. Burada bir adres ikisinden birini yapar, bu yüzden yalnızca posta kutusu açılır.", from, to)
				continue
			}
			r.forward(from, strings.FieldsFunc(to, func(c rune) bool { return c == ',' || c == ' ' || c == '"' }))
		}
	}
	return nil
}

func (r *reader) mails() (out []string) {
	for _, m := range r.f.Parcel.Mail {
		for _, b := range m.Boxes {
			out = append(out, b.Address)
		}
	}
	return out
}

// quota gives a mailbox without a limit a generous one.
func quota(mb int) int {
	if mb <= 0 {
		return 10240
	}
	return min(mb, 1<<20)
}

var (
	reWho   = regexp.MustCompile("(?i)^(?:GRANT|CREATE USER)\\b.*?['`]([^'`]+)['`]@['`]")
	reWord  = regexp.MustCompile(`\*[0-9A-Fa-f]{40}`)
	reGrant = regexp.MustCompile("(?i)^GRANT .* ON [`']([^`']+)[`']\\.\\* TO ['`]([^'`]+)['`]")
)

func (r *reader) cpanelDB(top string) error {
	hashes, uses := map[string]string{}, map[string]string{}
	for _, l := range r.lines(top + "/mysql.sql") {
		if m := reWho.FindStringSubmatch(l); m != nil {
			if h := reWord.FindString(l); h != "" {
				hashes[m[1]] = h
			}
		}
		if m := reGrant.FindStringSubmatch(l); m != nil {
			if db := strings.ReplaceAll(m[1], `\`, ""); m[2] != r.f.Name && uses[db] == "" {
				uses[db] = m[2]
			}
		}
	}
	// Newer versions keep the passwords beside it.
	var auth map[string]map[string]struct {
		Hash string `json:"pass_hash"`
	}
	if json.Unmarshal(r.small(top+"/mysql.sql-auth.json", 8<<20), &auth) == nil {
		for who, hosts := range auth {
			for _, h := range hosts {
				if hashes[who] == "" {
					hashes[who] = h.Hash
				}
			}
		}
	}
	for _, e := range r.list(top + "/mysql") {
		name, ok := strings.CutSuffix(strings.TrimSuffix(e.Name(), ".gz"), ".sql")
		if !ok || !e.Type().IsRegular() || name == "horde" || name == "roundcube" {
			continue
		}
		if err := r.database(name, uses[name], hashes[uses[name]], top+"/mysql/"+e.Name(), 0); err != nil {
			return err
		}
	}
	return nil
}

// ftp adds an account for FTP. Its folder has to be one that came along.
func (r *reader) ftp(name, hash, dir string) {
	if !strings.HasPrefix(hash, "$6$") || strings.ContainsAny(hash, ":\n") || core.MailLocal(strings.ToLower(name)) != nil {
		r.note("The FTP account %s cannot keep its password. Add it again.", "%s FTP hesabı parolasını koruyamıyor. Yeniden ekleyin.", name)
		return
	}
	to := r.now(path.Clean(dir))
	if to == "" {
		r.note("The folder of the FTP account %s did not come along.", "%s FTP hesabının klasörü arşivde yok.", name)
		return
	}
	r.f.Parcel.FTP = append(r.f.Parcel.FTP, core.FTPUser{Name: strings.ToLower(name), Hash: hash, Path: to})
}

// now answers where a folder of the old server lies, below the home folder of the account here.
func (r *reader) now(dir string) string {
	best, to := "", ""
	for _, m := range r.f.Moved {
		if s := r.siteByID(m.Site); s != nil && len(m.From) >= len(best) && (dir == m.From || strings.HasPrefix(dir, m.From+"/")) {
			best, to = m.From, path.Join("sites", s.Dir, m.To, strings.TrimPrefix(dir, m.From))
		}
	}
	return to
}

// holds tells whether a text names a folder, and not only one whose name begins like it.
func holds(text, dir string) bool {
	for rest := text; ; {
		i := strings.Index(rest, dir)
		if i < 0 {
			return false
		}
		if rest = rest[i+len(dir):]; rest == "" || !pathByte(rest[0]) {
			return true
		}
	}
}

func pathByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
}

// The files cPanel keeps about domains are YAML of a very simple kind: names, lists and pairs, one level deep.
type simple map[string][][2]string

func yaml(text string) simple {
	out, at := simple{}, ""
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, " \t\r\n")
		t := strings.TrimSpace(l)
		if t == "" || t == "---" || strings.HasPrefix(t, "#") {
			continue
		}
		item, isItem := strings.CutPrefix(t, "- ")
		k, v, ok := strings.Cut(t, ":")
		clean := func(s string) string { return strings.Trim(strings.TrimSpace(s), `"'`) }
		switch {
		case isItem:
			out[at] = append(out[at], [2]string{clean(item)})
		case !ok:
		case l[0] != ' ' && l[0] != '\t':
			at = clean(k)
			if v = clean(v); v != "" && v != "{}" && v != "[]" && v != "~" {
				out[at] = append(out[at], [2]string{v})
			}
		default:
			out[at] = append(out[at], [2]string{clean(k), clean(v)})
		}
	}
	return out
}

func (y simple) one(k string) string {
	if len(y[k]) == 0 {
		return ""
	}
	return y[k][0][0]
}

func (y simple) many(k string) (out []string) {
	for _, v := range y[k] {
		out = append(out, v[0])
	}
	return out
}

func (y simple) pairs(k string) (out [][2]string) {
	for _, v := range y[k] {
		if v[1] != "" {
			out = append(out, v)
		}
	}
	return out
}
