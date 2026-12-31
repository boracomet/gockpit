package foreign

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/boracomet/gockpit/internal/core"
)

// The folders of an import. The archive lies in "archive", what comes out of it goes to "raw", and "files" is laid out
// like a backup of this panel: home/sites/…, mail/… and meta/….
const (
	Archive = "archive"
	Dump    = "dump" // a database that was handed in beside the archive
	raw     = "raw"
	files   = "files"
)

// Options say how far an import may go.
type Options struct {
	Most   int64  // bytes on the disk
	Domain string // of the website, when the archive has nothing but its files
	Was    string // the folder it lay in over there, when that is known
	Lost   int    // things that could not be fetched
}

type reader struct {
	root  *os.Root
	left  budget
	log   func(string)
	f     core.Found
	words map[string]string // the stored passwords of database users
	next  int64
	opt   Options
	named map[string][]string // the files of a Plesk backup by their names
}

// Read makes sense of an archive.
func Read(dir string, o Options, log func(string)) (core.Found, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return core.Found{}, err
	}
	defer root.Close()
	r := &reader{root: root, log: log, opt: o, words: map[string]string{}, left: budget{bytes: o.Most, entries: 3_000_000, skipped: o.Lost}}
	r.f = core.Found{Moved: []core.Moved{}, Lost: []string{}, Boxes: []string{}, Notes: []core.Text{}, Parcel: core.Parcel{Format: core.ParcelFormat, IPs: []string{}, Sites: []core.ParcelSite{},
		Databases: []core.ParcelDB{}, Jobs: []core.Job{}, Zones: []core.Zone{}, Mail: []core.ParcelMail{}, FTP: []core.FTPUser{}, Keys: []core.ParcelKey{}}}
	old := root.RemoveAll(files)
	if r.exists(Archive) { // nothing stays of a first try
		old = errors.Join(old, root.RemoveAll(raw))
	}
	if old != nil {
		return r.f, old
	}
	for _, d := range []string{raw, files + "/meta/databases", files + "/meta/sites", files + "/home/sites", files + "/mail"} {
		if err := root.MkdirAll(d, 0o755); err != nil {
			return r.f, err
		}
	}
	if r.exists(Archive) {
		if err := r.left.unpack(root, Archive, raw); err != nil {
			return r.f, err
		}
	}
	for _, junk := range []string{"__MACOSX", ".DS_Store"} { // what a Mac puts beside everything
		if err := root.RemoveAll(raw + "/" + junk); err != nil {
			return r.f, err
		}
	}
	top := r.top(raw)
	switch {
	case r.dir(top+"/cp") && (r.exists(top+"/homedir") || r.exists(top+"/homedir.tar")):
		err = r.cpanel(top)
	case r.exists(top+"/meta.xml") && strings.Contains(string(r.small(top+"/meta.xml", 4<<20)), "<metaFile"):
		err = r.cyberpanel(top)
	case r.isPlesk():
		err = r.plesk()
	default:
		err = r.website(top)
	}
	if err != nil {
		return r.f, err
	}
	if err := r.links(); err != nil {
		return r.f, err
	}
	if r.left.skipped > 0 {
		r.note("%d entries of the archive were left out: devices, links that lead out of it, or names that make no sense.", "Arşivdeki %d öğe alınmadı: aygıtlar, dışarı çıkan bağlantılar ya da anlamsız adlar.", r.left.skipped)
	}
	r.f.Size = o.Most - r.left.bytes
	slices.SortStableFunc(r.f.Moved, func(a, b core.Moved) int { return len(b.From) - len(a.From) })
	if err := r.save(); err != nil {
		return r.f, err
	}
	return r.f, errors.Join(root.RemoveAll(raw), root.RemoveAll(Archive), root.RemoveAll(Dump))
}

// links gives the links with a full path of the old server their goal here. Those that led out of the old folders go.
func (r *reader) links() error {
	home := files + "/home"
	return fs.WalkDir(r.root.FS(), home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		to, err := r.root.Readlink(p)
		if err != nil || !strings.HasPrefix(to, far) {
			return err
		}
		if err := r.root.Remove(p); err != nil {
			return err
		}
		goal := r.now(path.Clean(to[len(far):]))
		if goal == "" {
			r.left.skipped++
			return nil
		}
		up := strings.Count(strings.TrimPrefix(p, home+"/"), "/")
		return r.root.Symlink(strings.Repeat("../", up)+goal, p)
	})
}

func (r *reader) save() error {
	r.passwords()
	for name, v := range map[string]any{"account.json": r.f.Parcel, "secrets.json": map[string]any{"db": r.words}, "found.json": r.f} {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if len(b) > MostAnswer-1<<20 {
			return ErrHuge
		}
		if err := r.root.WriteFile(files+"/meta/"+name, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Add takes the dump of a database that was handed in on its own. The website whose settings name a database that is
// not here yet gets it.
func Add(dir string, o Options, log func(string)) (core.Found, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return core.Found{}, core.ErrNotFound.With(err)
	}
	defer root.Close()
	r := &reader{root: root, log: log, opt: o, words: map[string]string{}, left: budget{bytes: o.Most, entries: 10}}
	var words struct {
		DB map[string]string `json:"db"`
	}
	if err := errors.Join(json.Unmarshal(r.small(files+"/meta/found.json", 64<<20), &r.f), json.Unmarshal(r.small(files+"/meta/secrets.json", 64<<20), &words)); err != nil || !r.exists(Dump) {
		return r.f, core.ErrNotFound.With(err)
	}
	if words.DB != nil {
		r.words = words.DB
	}
	has := func(name string) bool {
		return slices.ContainsFunc(r.f.Parcel.Databases, func(d core.ParcelDB) bool { return d.Name == name })
	}
	name, user, site := "", "", int64(0)
	for _, s := range r.f.Parcel.Sites {
		if c := r.config(files + "/home/sites/" + s.Dir); c.name != "" && !has(c.name) {
			name, user, site = c.name, c.user, s.ID
			break
		}
	}
	for i := 1; name == "" || has(name); i++ {
		name = "db" + strings.TrimPrefix(itoa(int64(i)), "1")
	}
	if user == "" {
		user = name
	}
	before := r.left.bytes
	if err := r.root.Remove(files + "/meta/databases/" + (core.ParcelDB{Engine: "mariadb", Name: name}).File()); err != nil && !errors.Is(err, fs.ErrNotExist) { // of a try that was cut off
		return r.f, err
	}
	if err := r.database(name, user, "", Dump, site); err != nil {
		return r.f, errors.Join(err, root.RemoveAll(Dump))
	}
	r.f.Size += before - r.left.bytes
	r.f.Lost = []string{}
	return r.f, errors.Join(r.save(), root.RemoveAll(Dump))
}

func (r *reader) note(en, tr string, args ...any) {
	r.f.Notes = append(r.f.Notes, core.Tf(en, tr, args...))
}

func (r *reader) exists(name string) bool { _, err := r.root.Lstat(name); return err == nil }

func (r *reader) dir(name string) bool {
	st, err := r.root.Lstat(name)
	return err == nil && st.IsDir()
}

// small reads a file of the archive that has to be small. A link or a big file reads as nothing.
func (r *reader) small(name string, most int64) []byte { return small(r.root, name, most) }

func small(root *os.Root, name string, most int64) []byte {
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > most {
		return nil
	}
	b, _ := root.ReadFile(name)
	return b
}

func (r *reader) lines(name string) (out []string) {
	for l := range strings.Lines(string(r.small(name, 8<<20))) {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func (r *reader) list(name string) []fs.DirEntry {
	if !r.dir(name) {
		return nil
	}
	all, _ := fs.ReadDir(r.root.FS(), name)
	return all
}

// top goes down as long as a folder holds nothing but one other folder.
func (r *reader) top(at string) string {
	for range 5 {
		all := r.list(at)
		if len(all) != 1 || !all[0].IsDir() || known(all[0].Name()) {
			return at
		}
		at += "/" + all[0].Name()
	}
	return at
}

func known(name string) bool {
	return slices.Contains([]string{"public_html", "httpdocs", "htdocs", "www", "public", "domains", "clients", "resellers"}, name)
}

// site adds a website and answers with it. A name that is no domain, or is there already, gives nil.
func (r *reader) site(domain, php string) *core.ParcelSite {
	d, err := core.Domain("domain", domain)
	if err != nil || slices.ContainsFunc(r.f.Parcel.Sites, func(s core.ParcelSite) bool { return slices.Contains(s.Names(), d) }) {
		if err != nil {
			r.note("%q is not a domain this panel can use.", "%q bu panelin kullanabileceği bir alan adı değil.", domain)
		}
		return nil
	}
	r.next++
	s := core.ParcelSite{Files: true, Backup: true}
	s.ID, s.Domain, s.Dir, s.Public, s.Kind, s.Cert, s.ForceHTTPS = r.next, d, d, "public", core.KindPHP, "acme", true
	s.PHP.Version = phpVersion(php)
	s.Aliases = []string{}
	r.f.Parcel.Sites = append(r.f.Parcel.Sites, s)
	return &r.f.Parcel.Sites[len(r.f.Parcel.Sites)-1]
}

func (r *reader) siteByID(id int64) *core.ParcelSite {
	for i := range r.f.Parcel.Sites {
		if r.f.Parcel.Sites[i].ID == id {
			return &r.f.Parcel.Sites[i]
		}
	}
	return nil
}

// alias gives a website another name. www in front of a name it has already comes for free.
func (r *reader) alias(s *core.ParcelSite, name string) {
	d, err := core.Domain("domain", name)
	if s == nil || err != nil || slices.ContainsFunc(r.f.Parcel.Sites, func(o core.ParcelSite) bool { return slices.Contains(o.Names(), d) }) {
		return
	}
	s.Aliases = append(s.Aliases, d)
}

var rePHP = regexp.MustCompile(`([5-8])\.?([0-9])`)

// phpVersion finds 8.1 in "ea-php81", "PHP 8.1" and "plesk-php81-fpm".
func phpVersion(s string) string {
	m := rePHP.FindStringSubmatch(s)
	if m == nil {
		return "8.3"
	}
	v := m[1] + "." + m[2]
	return min(max(v, "5.6"), "8.5")
}

// web is a website of the old server and the folder of its pages, below the home folder.
type web struct {
	id   int64
	docs string
}

// own are parts of a home folder that belong to the old server and not to the websites.
var own = []string{"mail", "etc", "logs", "tmp", "ssl", "access-logs", "www", "public_ftp", "cache", "backup", "backups", "error_docs", "statistics", "conf", "pd", "cgi-bin", "bin", "dev", "lib", "lib64", "usr", "var", "proc", "sys", "web_users", "anon_ftp", "chroot", "private_backup"}

// settle takes a home folder apart: every website gets a folder of its own. was is where the home folder lay. The first
// website gets what belongs to none of them, next to its pages, where programs look for it.
func (r *reader) settle(home string, was []string, webs []web) error {
	if !r.dir(home) || len(webs) == 0 {
		return nil
	}
	first := webs[0].id
	for i := range webs {
		var ok bool
		if webs[i].docs, ok = inside(webs[i].docs); !ok {
			webs[i].docs = "."
		}
	}
	// Two names for the same folder are one website.
	var each []web
	for _, w := range webs {
		if i := slices.IndexFunc(each, func(o web) bool { return o.docs == w.docs }); i >= 0 {
			s, other := r.siteByID(each[i].id), r.siteByID(w.id)
			names := other.Names()
			r.f.Parcel.Sites = slices.DeleteFunc(r.f.Parcel.Sites, func(x core.ParcelSite) bool { return x.ID == w.id })
			s = r.siteByID(s.ID)
			for _, n := range names {
				r.alias(s, n)
			}
			continue
		}
		each = append(each, w)
	}
	moved := func(from string, id int64, to string) {
		for _, h := range was {
			r.f.Moved = append(r.f.Moved, core.Moved{From: strings.TrimSuffix(path.Join(h, from), "/"), Site: id, To: to})
		}
	}
	// Folders that lie in others go first.
	deep := slices.Clone(each)
	slices.SortStableFunc(deep, func(a, b web) int { return strings.Count(b.docs, "/") - strings.Count(a.docs, "/") })
	for _, w := range deep {
		s := r.siteByID(w.id)
		to := files + "/home/sites/" + s.Dir
		if err := r.root.MkdirAll(to, 0o755); err != nil {
			return err
		}
		if w.docs == "." { // the home folder itself is what visitors see
			if err := r.shift(home, to+"/public", own); err != nil {
				return err
			}
			moved("", w.id, "public")
			continue
		}
		if !r.dir(home + "/" + w.docs) {
			r.note("The folder of %s is not in the archive.", "%s klasörü arşivde yok.", s.Domain)
			continue
		}
		at, below, _ := strings.Cut(w.docs, "/")
		alone := !slices.ContainsFunc(each, func(o web) bool { return o.id != w.id && (o.docs + "/")[:min(len(o.docs)+1, len(at)+1)] == at+"/" })
		if below != "" && alone && w.id != first && !known(at) && at != "subdomains" {
			// shop/public: the program lies above its pages.
			if err := r.shift(home+"/"+at, to, nil); err != nil {
				return err
			}
			s.Public = below
			moved(at, w.id, "")
			continue
		}
		if err := r.root.Rename(home+"/"+w.docs, to+"/public"); err != nil {
			return err
		}
		moved(w.docs, w.id, "public")
	}
	rest := files + "/home/sites/" + r.siteByID(first).Dir
	if err := r.shift(home, rest, append([]string{"public", ".home", ".cpanel", ".cphorde", ".trash", ".cagefs", ".cl.selector", ".softaculous", ".spamassassin", ".ssh", ".bash_history", ".lastlogin", ".mysql_history", ".caldav", ".razor", ".pki", ".rustic"}, own...)); err != nil {
		return err
	}
	moved("", first, "")
	for _, w := range each {
		r.rules(r.siteByID(w.id))
	}
	return nil
}

// shift moves what is in a folder into another one. What is there already stays.
func (r *reader) shift(from, to string, but []string) error {
	if err := r.root.MkdirAll(to, 0o755); err != nil {
		return err
	}
	for _, e := range r.list(from) {
		if slices.Contains(but, e.Name()) || r.exists(to+"/"+e.Name()) {
			continue
		}
		if err := r.root.Rename(from+"/"+e.Name(), to+"/"+e.Name()); err != nil {
			return err
		}
	}
	return nil
}

var reOwnRules = regexp.MustCompile(`(?s)# BEGIN WordPress\b.*?# END WordPress|# php -- BEGIN cPanel-generated handler.*?# php -- END cPanel-generated handler[^\n]*|# BEGIN cPanel-generated.*?# END cPanel-generated[^\n]*`)

// rules looks whether a website needs Apache: Nginx does not read .htaccess files.
func (r *reader) rules(s *core.ParcelSite) {
	text := reOwnRules.ReplaceAllString(string(r.small(files+"/home/sites/"+s.Dir+"/"+s.Public+"/.htaccess", 2<<20)), "")
	for l := range strings.Lines(text) {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			s.Web = "apache"
			r.note("%s has rules of its own in .htaccess, so it runs with Apache.", "%s kendi .htaccess kurallarını kullanıyor, bu yüzden Apache ile çalışacak.", s.Domain)
			return
		}
	}
}

var (
	reKey   = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	reChain = regexp.MustCompile(`(?s)-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----`)
)

// cert keeps the certificate of a website until it gets a new one here.
func (r *reader) cert(s *core.ParcelSite, pems ...[]byte) error {
	all := ""
	for _, p := range pems {
		all += string(p) + "\n"
	}
	key, chain := reKey.FindString(all), reChain.FindAllString(all, 12)
	if s == nil || key == "" || len(chain) == 0 {
		return nil
	}
	dir := files + "/meta/sites/" + itoa(s.ID)
	if err := r.root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return errors.Join(r.root.WriteFile(dir+"/key.pem", []byte(key+"\n"), 0o600), r.root.WriteFile(dir+"/full.pem", []byte(strings.Join(chain, "\n")+"\n"), 0o600))
}

const plainWord = "\x00plain\x00"

// box adds a mailbox with the messages in a folder of the archive.
func (r *reader) box(address, hash string, quota int, at string) error {
	address = strings.ToLower(address)
	local, domain, ok := strings.Cut(address, "@")
	if domain2, err := core.Domain("domain", domain); !ok || err != nil || domain2 != domain || core.MailLocal(local) != nil {
		r.note("The mailbox %q has a name this panel cannot use.", "%q posta kutusunun adını bu panel kullanamaz.", address)
		return nil
	}
	m := r.mail(domain)
	if slices.ContainsFunc(m.Boxes, func(b core.Mailbox) bool { return b.Address == address }) {
		return nil
	}
	if word, ok := strings.CutPrefix(hash, plainWord); ok { // it was kept in a form everybody can read
		if b, err := bcrypt.GenerateFromPassword([]byte(word), 10); err == nil && len(word) > 7 {
			hash = string(b)
		}
	}
	if hash = MailHash(hash); hash == "" {
		r.f.Boxes = append(r.f.Boxes, address)
	}
	m.Boxes = append(m.Boxes, core.Mailbox{Address: address, Hash: hash, Quota: quota})
	if at == "" || !r.dir(at) {
		return nil
	}
	if r.dir(at + "/Maildir") {
		at += "/Maildir"
	}
	if r.exists(at+"/storage") || r.exists(at+"/mailboxes") {
		r.note("The mail of %s is kept in a form (mdbox) only its old server can read. Copy it over with a mail program.", "%s postaları yalnızca eski sunucunun okuyabildiği bir biçimde (mdbox) duruyor. Bir posta programıyla kopyalayın.", address)
		return nil
	}
	to := files + "/mail/" + domain + "/" + local + "/Maildir" // where the mail server of this panel looks
	if err := r.root.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	if err := r.root.Rename(at, to); err != nil {
		return err
	}
	return r.maildir(to)
}

// maildir leaves only messages, and unpacks those the old server had compressed. Mail programs show only the folders that
// stand in a list, so there is a new one.
func (r *reader) maildir(at string) error {
	err := fs.WalkDir(r.root.FS(), at, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if in := path.Base(path.Dir(p)); !d.Type().IsRegular() || in != "cur" && in != "new" {
			return r.root.Remove(p)
		}
		f, err := r.root.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		var head [2]byte
		if n, _ := io.ReadFull(f, head[:]); n < 2 || head != [2]byte{0x1f, 0x8b} {
			return nil
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		st, err := f.Stat()
		if err != nil {
			return err
		}
		in, _, done, err := plain(f)
		defer done()
		if err != nil {
			return err
		}
		if err := r.left.put(r.root, p+".plain", 0o600, st.ModTime(), in); err != nil {
			return err
		}
		return r.root.Rename(p+".plain", p)
	})
	if err != nil {
		return err
	}
	list := ""
	for _, d := range r.list(at) {
		if name, ok := strings.CutPrefix(d.Name(), "."); ok && d.IsDir() && name != "" && !strings.ContainsAny(name, "\r\n\t") {
			list += name + "\n"
		}
	}
	if list == "" {
		return nil
	}
	return r.root.WriteFile(at+"/subscriptions", []byte(list), 0o600)
}

func (r *reader) mail(domain string) *core.ParcelMail {
	for i := range r.f.Parcel.Mail {
		if r.f.Parcel.Mail[i].Domain == domain {
			return &r.f.Parcel.Mail[i]
		}
	}
	r.f.Parcel.Mail = append(r.f.Parcel.Mail, core.ParcelMail{Domain: domain, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}})
	return &r.f.Parcel.Mail[len(r.f.Parcel.Mail)-1]
}

// forward sends mail for from on. An empty name before the @ means everything nobody else takes.
func (r *reader) forward(from string, to []string) {
	from = strings.ToLower(from)
	local, domain, ok := strings.Cut(from, "@")
	d, err := core.Domain("domain", domain)
	if !ok || err != nil || d != domain || local != "" && core.MailLocal(local) != nil {
		return
	}
	var good []string
	for _, t := range to {
		if a, err := core.Email("to", t); err == nil && !slices.Contains(good, a) {
			good = append(good, a)
		}
	}
	m := r.mail(domain)
	if len(good) == 0 || slices.ContainsFunc(m.Aliases, func(a core.MailAlias) bool { return a.From == from }) {
		return
	}
	m.Aliases = append(m.Aliases, core.MailAlias{From: from, To: good})
}

var reMailHash = regexp.MustCompile(`^(\{[A-Z0-9.-]{1,20}\})?(\$(6|5|2a|2b|2y)\$[A-Za-z0-9./$=]{20,200})$`)

// MailHash answers with a stored password the mail server understands, or with nothing. Old forms that are easy to guess
// do not count.
func MailHash(h string) string {
	m := reMailHash.FindStringSubmatch(strings.TrimSpace(h))
	if m == nil {
		return ""
	}
	switch m[3] {
	case "6":
		return m[2]
	case "5":
		return "{SHA256-CRYPT}" + m[2]
	}
	return "{BLF-CRYPT}" + m[2]
}

var (
	reNative = regexp.MustCompile(`^\*[0-9A-F]{40}$`)
	reDBOff  = regexp.MustCompile(`[^a-z0-9_]+`)
)

// database takes over a dump. A user of the database may be unknown, and so may the password.
func (r *reader) database(name, user, hash, at string, site int64) error {
	if name == "" || strings.ContainsAny(name, "/\\\x00") || len(name) > 100 {
		return nil
	}
	d := core.ParcelDB{Engine: "mariadb", Name: name, User: user, Site: site}
	r.log("› " + name)
	in, err := r.root.Open(at)
	if err != nil {
		return err
	}
	defer in.Close()
	src, kind, done, err := plain(in)
	defer done()
	if err != nil {
		return err
	}
	if kind != "" {
		return errBroken
	}
	out, err := r.root.OpenFile(files+"/meta/databases/"+d.File(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	w := &counted{w: out, left: &r.left.bytes}
	if err := errors.Join(cleanSQL(w, src), out.Close()); err != nil {
		if errors.Is(err, errTooBig) {
			return errTooBig
		}
		return err
	}
	r.f.Parcel.Databases = append(r.f.Parcel.Databases, d)
	if hash = strings.ToUpper(hash); user != "" && reNative.MatchString(hash) {
		r.words["mariadb "+user] = hash
	}
	return nil
}

type counted struct {
	w    io.Writer
	left *int64
}

func (c *counted) Write(p []byte) (int, error) {
	if *c.left -= int64(len(p)); *c.left < 0 {
		return 0, errTooBig
	}
	return c.w.Write(p)
}

// NewName makes the name of a database or its user one of an account here: old_shop becomes ali_shop.
func NewName(account, old, name string) string {
	name = strings.ToLower(name)
	if old = strings.ToLower(old); old != "" {
		name = strings.TrimPrefix(name, old+"_")
	}
	name = strings.TrimPrefix(name, account+"_")
	name = strings.Trim(reDBOff.ReplaceAllString(name, "_"), "_")
	if name == "" {
		name = "db"
	}
	return (account + "_" + name)[:min(len(account)+1+len(name), 48)]
}

// nativeHash is how MariaDB stores a password.
func nativeHash(password string) string {
	a := sha1.Sum([]byte(password)) //nolint:gosec // the form is given by MariaDB
	b := sha1.Sum(a[:])             //nolint:gosec
	return "*" + strings.ToUpper(hex.EncodeToString(b[:]))
}

// job adds a line of a crontab. The website is the one whose folder the line names, or the first one.
func (r *reader) job(when, command string) {
	if _, err := core.ParseCron(when); err != nil || strings.TrimSpace(command) == "" || len(r.f.Parcel.Sites) == 0 || len(command) > 1000 {
		return
	}
	site, best := r.f.Parcel.Sites[0].ID, ""
	for _, m := range r.f.Moved {
		if len(m.From) > len(best) && holds(command, m.From) {
			site, best = m.Site, m.From
		}
	}
	command = rePHPProgram.ReplaceAllString(command, "${1}php")
	r.f.Parcel.Jobs = append(r.f.Parcel.Jobs, core.Job{Site: site, When: when, Command: command})
}

var rePHPProgram = regexp.MustCompile(`(^|[\s;&|])(?:/usr/local/bin/(?:ea-)?php\d*|/usr/bin/php[\d.]*|/opt/cpanel/ea-php\d+/root/usr/bin/php|/opt/plesk/php/[\d.]+/bin/php|/usr/local/lsws/lsphp\d+/bin/php)\b`)

// crontab reads the lines of a crontab.
func (r *reader) crontab(name string) {
	for _, l := range r.lines(name) {
		if i := strings.IndexByte(l, '='); i > 0 && !strings.ContainsAny(l[:i], " \t*@") {
			continue // MAILTO=…
		}
		f := strings.Fields(l)
		n := 5
		if strings.HasPrefix(l, "@") {
			n = 1
		}
		if len(f) <= n {
			continue
		}
		rest := l
		for range n {
			rest = strings.TrimLeft(rest[strings.IndexAny(rest, " \t"):], " \t")
		}
		r.job(strings.Join(f[:n], " "), rest)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
