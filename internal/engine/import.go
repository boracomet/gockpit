package engine

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// An import turns what another panel has saved into the same folders a backup of this panel has. From then on it comes
// back like a backup. Everything happens below one folder that only root can enter:
//
//	archive        the file that was sent
//	raw/           what was in it
//	files/         home, mail and meta, as in a backup
//	orig/          files as they were before names in them were changed
//	import.json    what was found

// Found is what an archive of another panel holds.
type Found struct {
	Kind    string      `json:"kind"`    // cpanel, plesk, cyberpanel or files
	Account string      `json:"account"` // its name there
	Email   string      `json:"email"`
	Size    int64       `json:"size"`
	Files   int         `json:"files"`
	Parcel  core.Parcel `json:"parcel"` // databases have the names they had there
	Notes   []core.Text `json:"notes"`  // what cannot come along, or needs a hand
}

// importState is what the engine remembers of an import.
type importState struct {
	Found   Found
	Moved   []moved      // where parts of the old home folders lie now
	Dumps   []importDump // in the order of Parcel.Databases
	Configs []string     // files that may name a database or the old folder, below files/home
}

type moved struct{ From, To string } // the whole path on the old server; below files/home

type importDump struct {
	File string // below the folder of the import
	Hash string // of the password, when it is known
}

type importer struct {
	*unpacker
	ctx   context.Context
	log   func(string)
	base  string          // the folder in raw/ with the parts of the archive
	home  []moved         // the old home folders: their path on the old server, and where they were unpacked
	used  map[string]bool // names of sites
	lists bool            // there were mailing lists
	nodes int             // elements of XML that were read
	st    importState
}

func newImporter(ctx context.Context, u *unpacker, log func(string)) *importer {
	return &importer{unpacker: u, ctx: ctx, log: log, base: "raw", used: map[string]bool{}}
}

func (i *importer) note(en, tr string, args ...any) {
	if t := core.Tf(en, tr, args...); len(i.st.Found.Notes) < 200 && !slices.Contains(i.st.Found.Notes, t) {
		i.st.Found.Notes = append(i.st.Found.Notes, t)
	}
}

func (e *Engine) imports() {
	add(e, "import.new", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		sweepImports()
		if err := os.MkdirAll(stageDir, 0o700); err != nil {
			return nil, err
		}
		word := core.Secret(20)
		return word, os.Mkdir(stageDir+"/"+word, 0o700)
	})
	add(e, "import.look", func(ctx context.Context, in struct{ Stage, Domain string }, log func(string)) (any, error) {
		return lookImport(ctx, in.Stage, in.Domain, log)
	})
	add(e, "import.dump", func(ctx context.Context, in struct{ Stage string }, log func(string)) (any, error) {
		return addDump(ctx, in.Stage, log)
	})
	add(e, "import.fetch", func(ctx context.Context, in fetchArgs, log func(string)) (any, error) {
		return e.fetchImport(ctx, in, log)
	})
	add(e, "import.ready", func(ctx context.Context, in readyArgs, log func(string)) (any, error) {
		return readyImport(ctx, in, log)
	})
	add(e, "import.drop", func(ctx context.Context, in struct{ Stage string }, _ func(string)) (any, error) {
		if !reStage.MatchString(in.Stage) {
			return nil, core.ErrNotFound
		}
		return nil, os.RemoveAll(stageDir + "/" + in.Stage)
	})
}

// sweepImports deletes what nobody has touched for a while.
func sweepImports() {
	all, _ := os.ReadDir(stageDir)
	for _, d := range all {
		if st, err := d.Info(); err == nil && time.Since(st.ModTime()) > 8*24*time.Hour {
			_ = os.RemoveAll(stageDir + "/" + d.Name())
		}
	}
}

func openStage(word string) (*os.Root, error) {
	if !reStage.MatchString(word) {
		return nil, core.ErrNotFound
	}
	root, err := os.OpenRoot(stageDir + "/" + word)
	if err != nil {
		return nil, core.ErrNotFound.With(err)
	}
	return root, nil
}

// importPut takes the archive.
func (e *Engine) importPut(w http.ResponseWriter, r *http.Request) {
	err := func() error {
		root, err := openStage(r.URL.Query().Get("stage"))
		if err != nil {
			return err
		}
		defer root.Close()
		u, err := roomFor(root)
		if err != nil {
			return err
		}
		name := "archive"
		if r.URL.Query().Get("what") == "dump" {
			name = "dump"
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err = errors.Join(u.copy(f, r.Body), f.Close()); errors.Is(err, errTooMuch) || errors.Is(err, syscall.ENOSPC) {
			err = errTooMuch
		}
		if err != nil {
			_ = root.Remove(name)
		}
		return err
	}()
	if err != nil {
		fail(w, err)
	}
}

// lookImport unpacks the archive and finds out what is in it.
func lookImport(ctx context.Context, word, domain string, log func(string)) (out any, err error) {
	root, err := openStage(word)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	_, err = root.Lstat("archive")
	fetched := err != nil // the files lie in raw already
	clean := func() (err error) {
		for _, d := range []string{"raw", "raw-plesk", "raw-site", "sql", "dumps", "files", "orig"} {
			if d != "raw" || !fetched {
				err = errors.Join(err, root.RemoveAll(d))
			}
		}
		return err
	}
	if err := clean(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil { // nothing of it is of use, and it may be large
			_ = clean()
		}
	}()
	u, err := roomFor(root)
	if err != nil {
		return nil, err
	}
	files := u.files
	i := newImporter(ctx, u, log)
	if fetched {
		if err := i.fetched(); err != nil {
			return nil, err
		}
	} else if err := u.archive("archive", "raw", i.wanted); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if err := i.sort(domain); err != nil {
		return nil, err
	}
	i.st.Found.Size, i.st.Found.Files = u.wrote, files-u.files
	return i.finish()
}

// addDump takes a database that was sent after the files.
func addDump(ctx context.Context, word string, log func(string)) (any, error) {
	root, err := openStage(word)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer func() { _ = errors.Join(root.RemoveAll("sql"), root.RemoveAll("dump")) }()
	u, err := roomFor(root)
	if err != nil {
		return nil, err
	}
	i := newImporter(ctx, u, log)
	raw, err := root.ReadFile("import.json")
	if err != nil {
		return nil, core.ErrNotFound.With(err)
	}
	if err := json.Unmarshal(raw, &i.st); err != nil {
		return nil, err
	}
	before := len(i.st.Dumps)
	i.st.Configs = nil
	if err := i.databases([]foundDB{{file: cmp.Or(i.sqlIn("dump", "sql/x"), "dump")}}); err != nil {
		return nil, err
	}
	if len(i.st.Dumps) == before {
		return nil, core.Bad("", core.T("There is no new database in this file. It is damaged, holds several databases, or its database is there already.", "Bu dosyada yeni bir veritabanı yok. Dosya bozuk, içinde birden çok veritabanı var ya da bu veritabanı zaten eklenmiş."))
	}
	return i.st.Found, i.write("import.json", mustJSON(i.st))
}

// wanted leaves out what no import uses: logs, statistics, caches and backups inside the backup.
func (i *importer) wanted(name string) bool {
	if i.ctx.Err() != nil {
		return false
	}
	p := strings.Split(name, "/")
	if len(p) < 2 || !strings.HasPrefix(p[0], "cpmove-") && !strings.HasPrefix(p[0], "backup-") {
		return true
	}
	if p[1] == "mm" && len(p) > 2 {
		i.lists = true
	}
	if p[1] == "homedir" {
		return len(p) < 3 || i.wantedHome(strings.Join(p[2:], "/"))
	}
	return !slices.Contains([]string{"logs", "bandwidth", "bandwidth_db", "counters", "mm", "mma", "mms", "locale"}, p[1])
}

// wantedHome is the same for the home folder of cPanel.
func (i *importer) wantedHome(name string) bool {
	top, _, deep := strings.Cut(name, "/")
	return !slices.Contains([]string{"tmp", "logs", "access-logs", ".trash", ".cpanel", ".cphorde", "lscache", ".softaculous", "softaculous_backups", ".cagefs", ".clwpos"}, top) &&
		(deep || !strings.HasPrefix(top, "backup-") || !strings.Contains(top, ".tar"))
}

// sort finds out which panel made the archive.
func (i *importer) sort(domain string) error {
	// Some archives have one folder around everything, some do not.
	for _, base := range append([]string{"raw"}, i.dirs("raw")...) {
		if i.is(base+"/meta.xml") && !i.is(base+"/version") {
			i.base = base
			return i.cyberPanel()
		}
		if i.isDir(base+"/cp") || i.is(base+"/homedir.tar") || i.isDir(base+"/homedir") {
			i.base = base
			return i.cPanel()
		}
	}
	if x := i.pleskFiles(); len(x) > 0 {
		return i.plesk(x)
	}
	return i.plain(domain)
}

// Small helpers for looking around in raw/. Links are never there: they are only written down.

func (i *importer) is(p string) bool {
	st, err := i.root.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

func (i *importer) isDir(p string) bool {
	st, err := i.root.Lstat(p)
	return err == nil && st.IsDir()
}

func (i *importer) list(p string) []fs.DirEntry {
	all, _ := fs.ReadDir(i.root.FS(), p)
	return all
}

func (i *importer) dirs(p string) (out []string) {
	for _, d := range i.list(p) {
		if d.IsDir() {
			out = append(out, p+"/"+d.Name())
		}
	}
	return out
}

// text reads a small file; one that is too big or not there is empty.
func (i *importer) text(p string, most int64) string {
	f, err := i.root.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > most {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(f, most))
	return string(b)
}

func (i *importer) write(p string, b []byte) error {
	if err := i.root.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	return i.root.WriteFile(p, b, 0o600)
}

// move takes a file or folder to another place in the import.
func (i *importer) move(from, to string) error {
	if err := i.root.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	return i.root.Rename(from, to)
}

// Sites

// foundSite is a website as the old panel describes it.
type foundSite struct {
	domain  string
	names   []string
	docroot string // below the old home folder
	php     string // 8.1
	key     string // the private key and the certificate with its chain, PEM
	cert    string
}

var goodPublic = []string{"public", "web", "htdocs", "webroot"}

// sites moves the folders of websites out of an old home folder, the innermost first. It returns the folder of the
// first one.
func (i *importer) sites(h moved, all []foundSite) (string, error) {
	from, used := h.To, i.used
	seen := map[string]int{} // the folder of a site: its place in list
	var list []foundSite
	i.home = append(i.home, h)
	for _, s := range all {
		d, err := core.Domain("domain", s.domain)
		if err != nil || used[d] {
			if err != nil {
				i.note("The website %q has a name that cannot be used.", "%q sitesinin adı kullanılamıyor.", brief(s.domain))
			}
			continue
		}
		used[d] = true
		s.domain, s.docroot = d, tame(s.docroot)
		names := []string{}
		for _, n := range s.names {
			if n, err := core.ServerName("aliases", n); err == nil && !used[n] && len(names) < 100 {
				used[n] = true
				names = append(names, n)
			}
		}
		s.names = names
		if n, ok := seen[s.docroot]; ok && s.docroot != "" { // the same folder under another name
			list[n].names = append(append(list[n].names, s.domain), s.names...)
			continue
		}
		seen[s.docroot] = len(list)
		list = append(list, s)
	}
	order := make([]int, len(list))
	for n := range order {
		order[n] = n
	}
	depth := func(n int) int { return strings.Count(list[n].docroot, "/") }
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(depth(b), depth(a)) })
	out, before := make([]core.ParcelSite, len(list)), len(i.st.Found.Parcel.Sites)
	for _, n := range order {
		s := list[n]
		dir, public := "sites/"+s.domain, "public"
		take, to := s.docroot, dir+"/public"
		// A program such as Laravel lies around its public folder.
		if up, last := path.Split(s.docroot); up != "" && slices.Contains(goodPublic, last) && path.Clean(up) != "public_html" {
			if up = path.Clean(up); !slices.ContainsFunc(list, func(o foundSite) bool {
				return o.domain != s.domain && (o.docroot == up || strings.HasPrefix(o.docroot, up+"/") || strings.HasPrefix(up+"/", o.docroot+"/") && o.docroot != "")
			}) {
				take, to, public = up, dir, last
			}
		}
		if s.docroot == "" || !i.isDir(from+"/"+take) {
			i.note("The folder of %s is not in the archive. The site comes without files.", "%s klasörü arşivde yok. Site dosyasız gelir.", core.ShowDomain(s.domain))
			if err := i.root.MkdirAll("files/home/"+dir+"/public", 0o755); err != nil {
				return "", err
			}
			public = "public"
		} else {
			if err := i.move(from+"/"+take, "files/home/"+to); err != nil {
				return "", err
			}
			i.st.Moved = append(i.st.Moved, moved{h.From + "/" + take, to})
		}
		site := core.Site{ID: int64(before + n + 1), Account: "old", Domain: s.domain, Aliases: s.names, Kind: core.KindPHP, Dir: s.domain, Public: public, Cert: "acme", ForceHTTPS: true, PHP: core.PHP{Version: s.php}}
		if !i.hasPHP("files/home/" + dir) {
			site.Kind = core.KindStatic
		}
		if needsApache(tidyRules(i.text("files/home/"+dir+"/"+public+"/.htaccess", 1<<20))) {
			site.Web = "apache"
		}
		if err := i.pair(site.ID, s.cert, s.key); err != nil {
			return "", err
		}
		out[n] = core.ParcelSite{Site: site, Backup: true, Files: true}
	}
	i.st.Found.Parcel.Sites = append(i.st.Found.Parcel.Sites, out...)
	if len(out) == 0 {
		return "", nil
	}
	return out[0].Dir, nil
}

var reWordPress = regexp.MustCompile(`(?s)# BEGIN WordPress.*?# END WordPress`)

// needsApache tells whether .htaccess says something Nginx would not do by itself.
func needsApache(text string) bool {
	for l := range strings.Lines(reWordPress.ReplaceAllString(text, "")) {
		if l = strings.TrimSpace(l); l != "" && l[0] != '#' {
			return true
		}
	}
	return false
}

var (
	reHandler = regexp.MustCompile(`(?s)# php -- BEGIN cPanel-generated handler.*?# php -- END cPanel-generated handler[^\n]*\n?`)
	reOldRule = regexp.MustCompile(`(?im)^([ \t]*)((?:AddHandler|SetHandler|AddType|Action|suPHP_ConfigPath)\s[^\n]*php[^\n]*|php_(?:admin_)?(?:value|flag)\s[^\n]*|suPHP_[^\n]*)$`)
)

// tidyRules switches off rules in .htaccess that only the old server understood. Here they would stop the site.
func tidyRules(text string) string {
	return reOldRule.ReplaceAllString(reHandler.ReplaceAllString(text, ""), "$1# $2")
}

// rest keeps the other files of the home folder beside its first site, where no visitor sees them.
func (i *importer) rest(h moved, site string, junk ...string) error {
	if site == "" {
		return nil
	}
	from, to := h.To, "sites/"+site+"/old-home"
	names := []string{}
	for _, d := range i.list(from) {
		n := d.Name()
		if slices.Contains(junk, n) || strings.HasPrefix(n, ".") && n != ".htpasswds" || d.IsDir() && len(i.list(from+"/"+n)) == 0 {
			continue
		}
		if err := i.move(from+"/"+n, "files/home/"+to+"/"+n); err != nil {
			return err
		}
		i.st.Moved = append(i.st.Moved, moved{h.From + "/" + n, to + "/" + n})
		names = append(names, n)
	}
	if len(names) > 0 {
		i.note("The other files of the old home folder (%s) lie in %s, where no visitor sees them.", "Eski ev klasörünün diğer dosyaları (%s) %s içinde duruyor, ziyaretçiler görmez.", few(names), to)
	}
	return nil
}

func (i *importer) hasPHP(dir string) bool {
	found, seen := false, 0
	_ = fs.WalkDir(i.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if seen++; err != nil || seen > 20_000 {
			return fs.SkipAll
		}
		if !d.IsDir() && strings.HasSuffix(p, ".php") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// pair keeps a certificate and its key when they belong together and are still good.
func (i *importer) pair(site int64, cert, key string) error {
	if cert == "" || key == "" || pair(cert, key) != nil {
		return nil
	}
	b, _ := pem.Decode([]byte(cert))
	if b == nil {
		return nil
	}
	if x, err := x509.ParseCertificate(b.Bytes); err != nil || time.Now().After(x.NotAfter) {
		return nil
	}
	at := fmt.Sprintf("files/meta/sites/%d/", site)
	return errors.Join(i.write(at+"key.pem", []byte(key)), i.write(at+"full.pem", []byte(cert)))
}

// pems sorts what lies in one file into certificates and the key.
func pems(s string) (cert, key string) {
	rest := []byte(s)
	for {
		var b *pem.Block
		if b, rest = pem.Decode(rest); b == nil {
			return cert, key
		}
		if b.Type == "CERTIFICATE" {
			cert += string(pem.EncodeToMemory(b))
		} else if strings.HasSuffix(b.Type, "PRIVATE KEY") && key == "" {
			key = string(pem.EncodeToMemory(b))
		}
	}
}

func brief(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

func few(names []string) string {
	if len(names) > 6 {
		return brief(strings.Join(names[:6], ", ")) + " …"
	}
	return brief(strings.Join(names, ", "))
}

// Databases

type foundDB struct {
	name   string
	file   string            // the dump, below the folder of the import
	logins map[string]string // its users and the hashes of their passwords
}

var reOldDB = regexp.MustCompile(`^[A-Za-z0-9_$.-]{1,64}$`)

// databases cleans the dumps and finds out which site uses which database.
func (i *importer) databases(all []foundDB) error {
	i.configs()
	texts, room := map[string]string{}, 32<<20
	for _, c := range i.st.Configs {
		if slices.Contains([]string{".php", ".inc", ".ini"}, path.Ext(c)) || strings.Contains(path.Base(c), "env") || strings.HasSuffix(c, ".yml") || strings.HasSuffix(c, ".xml") {
			if t := i.text("files/home/"+c, 256<<10); len(t) <= room {
				texts[c] = t
				room -= len(t)
			}
		}
	}
	for n := range all { // a dump alone does not say what the database was called
		for _, c := range i.st.Configs {
			if all[n].name == "" {
				if m := reName.FindStringSubmatch(texts[c]); m != nil {
					all[n].name = cmp.Or(m[1], m[2], m[3])
				} else {
					_, _, all[n].name = signIn(texts[c])
				}
			}
		}
		all[n].name = cmp.Or(all[n].name, "import")
	}
	for _, d := range all {
		if !reOldDB.MatchString(d.name) {
			i.note("The database %q has a name that cannot be used.", "%q veritabanının adı kullanılamıyor.", brief(d.name))
			continue
		}
		n := len(i.st.Found.Parcel.Databases)
		if n >= 1000 || slices.ContainsFunc(i.st.Found.Parcel.Databases, func(o core.ParcelDB) bool { return o.Name == d.name }) {
			continue
		}
		i.log("› " + d.name)
		to := fmt.Sprintf("dumps/%d.sql", n+1)
		if err := i.dump(d.file, to); err != nil {
			if errors.Is(err, errSeveral) {
				i.note("The dump of %s holds several databases. Export them one by one and load them under Databases.", "%s dökümünde birden çok veritabanı var. Tek tek dışa aktarıp Veritabanları bölümünden yükleyin.", d.name)
				continue
			}
			if errors.Is(err, errTooMuch) || i.ctx.Err() != nil {
				return err
			}
			i.note("The dump of %s is damaged.", "%s dökümü bozuk.", d.name)
			continue
		}
		// The site that names the database uses it, with the user and password from its settings.
		var site int64
		user, hash := "", ""
		for _, c := range i.st.Configs {
			t := texts[c]
			if hash != "" || t == "" || !namesDB(t, d.name) {
				continue
			}
			for _, s := range i.st.Found.Parcel.Sites {
				if site == 0 && strings.HasPrefix(c, "sites/"+s.Dir+"/") {
					site = s.ID
				}
			}
			if u, pw := loginIn(t); reOldDB.MatchString(u) {
				user, hash = u, goodHash("mariadb", d.logins[u])
				if hash == "" && pw != "" {
					hash = nativeHash(pw)
				}
			}
		}
		if user == "" {
			for _, u := range slices.Sorted(maps.Keys(d.logins)) {
				if reOldDB.MatchString(u) && user == "" {
					user, hash = u, goodHash("mariadb", d.logins[u])
				}
			}
		}
		if site == 0 {
			i.note("No settings of a website name the database %s. It comes along under a new name: write that into your program.", "Hiçbir sitenin ayarında %s veritabanının adı geçmiyor. Yeni bir adla geliyor: bu adı programınıza yazın.", d.name)
		}
		if hash == "" {
			i.note("The password of the database %s is not in the archive. Give it a new one under Databases and write it into the settings of the site.", "%s veritabanının parolası arşivde yok. Veritabanları bölümünden yeni bir parola verip sitenin ayarlarına yazın.", d.name)
		}
		i.st.Found.Parcel.Databases = append(i.st.Found.Parcel.Databases, core.ParcelDB{Engine: "mariadb", Name: d.name, User: cmp.Or(user, d.name), Site: site})
		i.st.Dumps = append(i.st.Dumps, importDump{File: to, Hash: hash})
	}
	return nil
}

var (
	errSeveral = errors.New("several databases in one dump")
	reUse      = regexp.MustCompile("(?i)^(USE|CREATE DATABASE( /\\*!.*?\\*/)?( IF NOT EXISTS)?)\\s+`?([^`;\\s]+)`?")
	re0900     = regexp.MustCompile(`utf8mb4_(0900_[a-z_]+|[a-z]+_0900_[a-z_]+)`)
)

// dump copies a dump and takes out what does not belong into one database: other databases, settings of the whole
// server, and sort orders only MySQL 8 knows. Data are not touched. What it may do is decided when it is loaded.
func (i *importer) dump(from, to string) error {
	f, err := i.root.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return core.ErrNotFound.With(err)
	}
	defer f.Close()
	r, err := decompressed(f)
	if err != nil {
		return errArchive.With(err)
	}
	if err := i.root.MkdirAll(path.Dir(to), 0o700); err != nil {
		return err
	}
	out, err := i.root.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	b, w := bufio.NewReaderSize(r, 256<<10), bufio.NewWriterSize(out, 256<<10)
	start, drop, data, used := true, false, false, ""
	for {
		part, err := b.ReadSlice('\n')
		if start {
			drop, data = false, bytes.HasPrefix(part, []byte("INSERT")) || bytes.HasPrefix(part, []byte("("))
			if m := reUse.FindSubmatch(part); m != nil {
				if name := string(m[len(m)-1]); used != "" && used != name {
					return errSeveral
				} else {
					used, drop = name, true
				}
			} else if bytes.HasPrefix(part, []byte("SET @@GLOBAL")) || bytes.HasPrefix(part, []byte("SET @@SESSION.SQL_LOG_BIN")) || bytes.HasPrefix(part, []byte("SET @MYSQLDUMP_TEMP_LOG_BIN")) {
				drop = true
			}
		}
		if len(part) > 0 {
			start = part[len(part)-1] == '\n'
			if !data {
				part = re0900.ReplaceAll(part, []byte("utf8mb4_unicode_ci"))
			}
			if !drop {
				if err := i.spend(int64(len(part))); err != nil {
					return err
				}
				if _, err := w.Write(part); err != nil {
					return err
				}
			}
		}
		if err == io.EOF {
			return errors.Join(w.Flush(), i.root.Remove(from))
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return errArchive.With(err)
		}
	}
}

// Settings of programs

var configNames = []string{"wp-config.php", "configuration.php", "config.php", "config.inc.php", "settings.php", "settings.inc.php", "parameters.php", "parameters.yml", "configure.php", "database.php", "db.php", "connect.php", "connection.php", "conn.php", "local.xml", "env.php", "LocalSettings.php", "local.php", "global.php", "app.php", ".env", ".htaccess", ".user.ini", "php.ini"}

// configs collects the files that may name a database or the old folder: those with the usual names, and in the upper
// folders every small program that signs in to a database.
func (i *importer) configs() {
	read := 0
	for _, s := range i.st.Found.Parcel.Sites {
		n, top := 0, "files/home/sites/"+s.Dir
		_ = fs.WalkDir(i.root.FS(), top, func(p string, d fs.DirEntry, err error) error {
			if n++; err != nil || n > 300_000 || len(i.st.Configs) > 5000 {
				return fs.SkipAll
			}
			if d.IsDir() {
				if slices.Contains([]string{"node_modules", "vendor", "cache", "uploads", "old-home", ".git", "wp-admin", "wp-includes"}, d.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			if slices.Contains(configNames, d.Name()) || strings.HasPrefix(d.Name(), ".env.") {
				i.st.Configs = append(i.st.Configs, strings.TrimPrefix(p, "files/home/"))
			} else if e := path.Ext(d.Name()); (e == ".php" || e == ".inc" || e == ".ini") && strings.Count(p, "/")-strings.Count(top, "/") < 5 && read < 5000 && !strings.Contains(p, "/wp-content/") {
				if read++; !reAsks.MatchString(i.text(p, 64<<10)) {
					return nil
				}
				i.st.Configs = append(i.st.Configs, strings.TrimPrefix(p, "files/home/"))
			}
			return nil
		})
	}
}

// named finds a name where settings have it: alone in quotes or tags, after = in .env files, or in an address.
func named(name string) *regexp.Regexp {
	q := regexp.QuoteMeta(name)
	return regexp.MustCompile(`(['">\[]|^[A-Za-z_]+\s*=\s*|dbname=|database=|/)(` + q + `)(['"<\]?;:]|\s*$)`)
}

func namesDB(text, name string) bool {
	if !strings.Contains(text, name) {
		return false
	}
	re := named(name)
	for l := range strings.Lines(text) {
		if strings.Contains(l, name) && re.MatchString(strings.TrimRight(l, "\r\n")) {
			return true
		}
	}
	return false
}

var (
	reName = regexp.MustCompile(`(?im)(?:^|[^a-z])(?:db_?name|dbname|database|db_database)['"\]]*\s*(?:=>|=|,|:)\s*(?:'([^'\n]+)'|"([^"\n]+)"|([^\s'"#;,]+)\s*$)`)
	rePass = regexp.MustCompile(`(?im)(?:^|[^a-z])(?:db_?|database_?)?(?:password|passwd|pass|pwd)['"\]]*\s*(?:=>|=|,|:)\s*(?:'((?:[^'\\\n]|\\.)+)'|"((?:[^"\\\n]|\\.)+)"|([^\s'"#;,]+)\s*$)`)
	reUser = regexp.MustCompile(`(?im)(?:^|[^a-z])(?:db_?|database_?)?(?:username|user)['"\]]*\s*(?:=>|=|,|:)\s*(?:'([^'\n]+)'|"([^"\n]+)"|([^\s'"#;,]+)\s*$)`)
)

// loginIn finds user and password of the database in the settings of a program.
func loginIn(text string) (user, password string) {
	pick := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(text); m != nil {
			return strings.NewReplacer(`\\`, `\`, `\'`, `'`, `\"`, `"`).Replace(cmp.Or(m[1], m[2], m[3]))
		}
		return ""
	}
	if u, p, _ := signIn(text); u != "" {
		return u, p
	}
	return pick(reUser), pick(rePass)
}

func signIn(text string) (user, password, name string) {
	m := reSignIn.FindStringSubmatch(text)
	if m == nil {
		return "", "", ""
	}
	word := func(s string) string { // "" when it is not written there but kept elsewhere
		if s = strings.TrimSpace(s); len(s) < 2 || s[0] != '\'' && s[0] != '"' {
			return ""
		}
		return strings.NewReplacer(`\\`, `\`, `\'`, `'`, `\"`, `"`).Replace(s[1 : len(s)-1])
	}
	return word(m[2]), word(m[3]), word(m[4])
}

const argument = `\s*('(?:[^'\\\n]|\\.)*'|"(?:[^"\\\n]|\\.)*"|[^,()'"\n]+)\s*`

var (
	// reSignIn finds user, password and name where a program opens its database: mysqli("localhost", "ali", "x", "shop")
	reSignIn = regexp.MustCompile(`(?i)\b(?:mysqli(?:_connect)?|mysql_p?connect|new\s+\\?PDO)\s*\(` + argument + `,` + argument + `,` + argument + `(?:,` + argument + `)?`)
	// reAsks finds programs that do that, or keep what they need for it.
	reAsks = regexp.MustCompile(`(?i)\b(?:mysqli|mysqli_connect|mysql_p?connect|new\s+\\?PDO)\s*\(|\bdb_?(?:name|user|pass)|\bveritaban|\bvt_?(?:ad|kullanici|sifre)`)
)

// Mail

// box takes the messages of one mailbox. Only messages come along: filters, indexes and the like could be anything.
func (i *importer) box(address, from string) error {
	local, domain, _ := strings.Cut(address, "@")
	to := "files/mail/" + domain + "/" + local + "/Maildir"
	if err := i.root.MkdirAll(to, 0o755); err != nil {
		return err
	}
	folders := []string{""}
	for _, d := range i.list(from) {
		if n := d.Name(); d.IsDir() && strings.HasPrefix(n, ".") && len(n) > 1 && !strings.ContainsAny(n, "\r\n") {
			folders = append(folders, n)
		}
	}
	var known strings.Builder
	for _, f := range folders {
		for _, sub := range []string{"cur", "new"} {
			at := path.Join(from, f, sub)
			if !i.isDir(at) {
				continue
			}
			if err := i.move(at, path.Join(to, f, sub)); err != nil {
				return err
			}
		}
		if f != "" {
			if err := i.root.MkdirAll(path.Join(to, f, "tmp"), 0o755); err != nil {
				return err
			}
			if err := i.write(path.Join(to, f, "maildirfolder"), nil); err != nil {
				return err
			}
			known.WriteString(f[1:] + "\n")
		}
	}
	if len(i.list(from+"/storage")) > 0 || len(i.list(from+"/mailboxes")) > 0 {
		i.note("The mail of %s is kept in a form the panel cannot read (mdbox). Copy it with a mail program.", "%s postaları panelin okuyamadığı bir biçimde (mdbox) saklanmış. Bir e-posta programıyla kopyalayın.", address)
	}
	if known.Len() > 0 {
		return i.write(to+"/subscriptions", []byte(known.String()))
	}
	return nil
}

var reCrypt = regexp.MustCompile(`^\$6\$(rounds=[0-9]{4,6}\$)?[./A-Za-z0-9]{1,16}\$[./A-Za-z0-9]{86}$`)

// mailbox adds an address with the password it had, or one nobody knows.
func (i *importer) mailbox(m *core.ParcelMail, local, hash string, quota int) string {
	local = strings.ToLower(local)
	if core.MailLocal(local) != nil || len(m.Boxes) >= 5000 || slices.ContainsFunc(m.Boxes, func(b core.Mailbox) bool { return b.Address == local+"@"+m.Domain }) {
		i.note("The mailbox %q has a name that cannot be used.", "%q posta kutusunun adı kullanılamıyor.", brief(local+"@"+m.Domain))
		return ""
	}
	a := local + "@" + m.Domain
	for _, p := range []string{"{CRYPT}", "{SHA512-CRYPT}"} {
		hash = strings.TrimPrefix(hash, p)
	}
	if tame(local) != local {
		return ""
	}
	if !reCrypt.MatchString(hash) {
		hash = ("$6$" + core.Secret(10) + "$" + core.Secret(60))[:3+16+1+86] // looks like one, but no password leads to it
		i.note("The password of %s cannot come along. Give the mailbox a new one.", "%s parolası gelemiyor. Posta kutusuna yeni bir parola verin.", a)
	}
	if quota <= 0 {
		quota = 1024
	}
	m.Boxes = append(m.Boxes, core.Mailbox{Address: a, Hash: hash, Quota: min(quota, 1<<20)})
	return a
}

// forward adds an address that passes mail on.
func (i *importer) forward(m *core.ParcelMail, from string, to []string) {
	from = strings.ToLower(strings.TrimSpace(from))
	if from == "*" {
		from = "@" + m.Domain
	} else if !strings.Contains(from, "@") {
		from += "@" + m.Domain
	}
	good := []string{}
	for _, t := range to {
		t = strings.TrimSpace(t)
		if t == "" || strings.Contains(t, ":fail:") || strings.Contains(t, ":blackhole:") {
			continue
		}
		if !strings.Contains(t, "@") && core.MailLocal(strings.ToLower(t)) == nil {
			t += "@" + m.Domain
		}
		if a, err := core.Email("to", t); err == nil {
			good = append(good, a)
		} else {
			i.note("Mail to %s went to %q. The panel cannot do that.", "%s adresine gelen postalar %q hedefine gidiyordu. Panel bunu yapamıyor.", from, brief(t))
		}
	}
	local, ok := strings.CutSuffix(from, "@"+m.Domain)
	if !ok || len(good) == 0 || local != "" && core.MailLocal(local) != nil || len(m.Aliases) >= 5000 {
		return
	}
	if slices.ContainsFunc(m.Aliases, func(a core.MailAlias) bool { return a.From == from }) {
		return
	}
	if slices.ContainsFunc(m.Boxes, func(b core.Mailbox) bool { return b.Address == from }) {
		if !slices.Equal(good, []string{from}) {
			i.note("%s is a mailbox and also passed its mail on to %s. The mailbox comes along, passing on does not.", "%s hem posta kutusu hem de %s adresine yönlendirmeydi. Kutu geliyor, yönlendirme gelmiyor.", from, few(good))
		}
		return
	}
	m.Aliases = append(m.Aliases, core.MailAlias{From: from, To: good[:min(len(good), 50)]})
}

// Scheduled jobs

var (
	reCronEnv = regexp.MustCompile(`^[A-Za-z_]+\s*=`)
	rePHPBin  = regexp.MustCompile(`(^|[\s;&|])(/usr/local/bin/ea-php[0-9]+|/usr/local/bin/php|/usr/bin/php[0-9.]*|/opt/cpanel/ea-php[0-9]+/root/usr/bin/php|/opt/plesk/php/[0-9.]+/bin/php|/usr/local/lsws/lsphp[0-9]+/bin/php|ea-php[0-9]+)(\s)`)
)

// cron reads a crontab. The jobs stay off, because the old server may still run them.
func (i *importer) cron(text string) {
	n := 0
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || reCronEnv.MatchString(l) {
			continue
		}
		f := strings.Fields(l)
		fields := 5
		if l[0] == '@' {
			fields = 1
		}
		if len(i.st.Found.Parcel.Sites) == 0 {
			return
		}
		when, rest := strings.Join(f[:min(fields, len(f))], " "), l
		for range fields {
			_, rest, _ = strings.Cut(strings.TrimLeft(rest, " \t"), firstSpace(rest))
		}
		rest = strings.ReplaceAll(rest, `\%`, "%") // only cron itself wants it written like this
		rest, err := core.Line("command", rePHPBin.ReplaceAllString(rest, "${1}php$3"), 4000)
		if _, e := core.ParseCron(when); e != nil || err != nil || rest == "" || n >= 500 {
			i.note("The scheduled job %q cannot come along.", "%q zamanlanmış işi gelemiyor.", brief(l))
			continue
		}
		site := i.st.Found.Parcel.Sites[0].ID
		best := 0
		for _, m := range i.st.Moved {
			if len(m.From) > best && holdsPath(rest, m.From) {
				for _, s := range i.st.Found.Parcel.Sites {
					if m.To == "sites/"+s.Dir || strings.HasPrefix(m.To, "sites/"+s.Dir+"/") {
						site, best = s.ID, len(m.From)
					}
				}
			}
		}
		n++
		i.st.Found.Parcel.Jobs = append(i.st.Found.Parcel.Jobs, core.Job{ID: int64(n), Site: site, When: when, Command: rest, Off: true})
	}
	if n > 0 {
		i.note("The scheduled jobs come switched off, so that they do not run on both servers. Switch them on once the domain leads here.", "Zamanlanmış işler iki sunucuda birden çalışmasın diye kapalı gelir. Alan adı buraya yönlenince açın.")
	}
}

// firstSpace returns the white space after the first word.
func firstSpace(s string) string {
	s = strings.TrimLeft(s, " \t")
	if n := strings.IndexAny(s, " \t"); n >= 0 {
		return s[n : n+1]
	}
	return "\n"
}

// holdsPath tells whether a path or something below it is in a text.
func holdsPath(text, p string) bool {
	for at := 0; ; {
		n := strings.Index(text[at:], p)
		if n < 0 {
			return false
		}
		end := at + n + len(p)
		if end == len(text) || !isWord(text[end]) {
			return true
		}
		at = end
	}
}

func isWord(c byte) bool {
	return c == '_' || c == '-' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// DNS

// zone reads a zone file of BIND. Name servers of the old host and the names of its panel stay behind.
func (i *importer) zone(name, text string) {
	name, err := core.Domain("domain", name)
	if err != nil {
		return
	}
	z := core.Zone{Name: name, Records: []core.Record{}}
	origin, last := name+".", "@"
	short := func(n string) string {
		n = strings.ToLower(n)
		if n == "@" {
			n = origin
		} else if !strings.HasSuffix(n, ".") {
			n += "." + origin
		}
		if n == name+"." {
			return "@"
		}
		if s, ok := strings.CutSuffix(n, "."+name+"."); ok {
			return s
		}
		return ""
	}
	full := func(n string) string {
		if n == "@" {
			return strings.TrimSuffix(origin, ".")
		}
		if !strings.HasSuffix(n, ".") {
			n += "." + origin
		}
		return strings.TrimSuffix(n, ".")
	}
	for _, l := range zoneLines(text) {
		w := l.words
		if len(w) == 0 {
			continue
		}
		if strings.HasPrefix(w[0], "$") {
			if strings.EqualFold(w[0], "$ORIGIN") && len(w) > 1 {
				origin = strings.TrimSuffix(strings.ToLower(w[1]), ".") + "."
			}
			continue
		}
		if !l.same {
			last, w = w[0], w[1:]
		}
		ttl := 0
		for len(w) > 0 {
			if n, err := strconv.Atoi(w[0]); err == nil {
				ttl, w = n, w[1:]
			} else if strings.EqualFold(w[0], "IN") {
				w = w[1:]
			} else {
				break
			}
		}
		if len(w) < 2 {
			continue
		}
		i.record(&z, short(last), w[0], ttl, w[1:], full)
	}
	if len(z.Records) > 0 {
		i.st.Found.Parcel.Zones = append(i.st.Found.Parcel.Zones, z)
	}
}

var panelNames = []string{"cpanel", "whm", "webdisk", "cpcontacts", "cpcalendars", "_cpanel-dcv-test-record", "ftp.cpanel"}

// record adds one line of a zone when the panel can keep it.
func (i *importer) record(z *core.Zone, name, kind string, ttl int, v []string, full func(string) string) {
	kind = strings.ToUpper(kind)
	if name == "" || kind == "SOA" || kind == "RRSIG" || kind == "DNSKEY" || kind == "NSEC" || kind == "NSEC3PARAM" || kind == "NS" && name == "@" || slices.Contains(panelNames, name) || strings.HasPrefix(name, "_caldav") || strings.HasPrefix(name, "_carddav") || len(v) == 0 {
		return
	}
	r := core.Record{ID: int64(len(z.Records) + 1), Name: name, Type: kind, TTL: ttl, Value: v[0]}
	switch kind {
	case "CNAME", "NS":
		r.Value = full(v[0])
	case "MX":
		if len(v) > 1 {
			r.Prio, _ = strconv.Atoi(v[0])
			r.Value = full(v[1])
		}
	case "SRV":
		if len(v) > 3 {
			r.Prio, _ = strconv.Atoi(v[0])
			r.Value = v[1] + " " + v[2] + " " + full(v[3])
		}
	case "TXT":
		r.Value = strings.ReplaceAll(strings.Join(v, ""), "+ip4:", "ip4:")
	case "CAA":
		if len(v) > 2 {
			r.Value = v[0] + " " + v[1] + ` "` + v[2] + `"`
		}
	}
	if _, err := recordLine(r); err != nil || len(z.Records) >= 5000 {
		i.note("The DNS record %s %s of %s cannot come along.", "%[3]s alan adının %[1]s %[2]s DNS kaydı gelemiyor.", brief(name), brief(kind), z.Name)
		return
	}
	z.Records = append(z.Records, r)
}

type zoneLine struct {
	words []string
	same  bool // it begins with a space: the name of the line before counts
}

// zoneLines cuts a zone file into words, across lines when there are brackets.
func zoneLines(text string) (out []zoneLine) {
	var l zoneLine
	deep, fresh := 0, true
	for n := 0; n < len(text); n++ {
		c := text[n]
		switch {
		case c == '\n':
			if deep == 0 {
				out, l, fresh = append(out, l), zoneLine{}, true
			}
			continue
		case c == ' ' || c == '\t' || c == '\r':
			if fresh {
				l.same = true
			}
		case c == ';':
			for n+1 < len(text) && text[n+1] != '\n' {
				n++
			}
		case c == '(':
			deep++
		case c == ')':
			deep = max(deep-1, 0)
		case c == '"':
			var b strings.Builder
			for n++; n < len(text) && text[n] != '"'; n++ {
				if text[n] == '\\' && n+1 < len(text) {
					n++
				}
				b.WriteByte(text[n])
			}
			l.words = append(l.words, b.String())
		default:
			from := n
			for n+1 < len(text) && !strings.ContainsRune(" \t\r\n;()\"", rune(text[n+1])) {
				n++
			}
			l.words = append(l.words, text[from:n+1])
		}
		fresh = false
	}
	return append(out, l)
}

// The end of looking

// finish puts the links back that stay inside a site, and writes down what was found.
func (i *importer) finish() (any, error) {
	if err := i.ctx.Err(); err != nil {
		return nil, err
	}
	for _, d := range []string{"files/home/sites", "files/meta/databases"} {
		if err := i.root.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	lost := 0
	for at, target := range i.links {
		if !i.relink(at, target) {
			lost++
		}
	}
	if lost > 0 {
		i.note("%d links to places outside the websites were left out.", "Sitelerin dışını gösteren %d bağlantı alınmadı.", lost)
	}
	if i.odd > 0 {
		i.note("%d entries of the archive were left out because of their name or kind.", "Arşivdeki %d kayıt, adı ya da türü yüzünden alınmadı.", i.odd)
	}
	f := &i.st.Found
	p := &f.Parcel
	p.Format = core.ParcelFormat
	if p.IPs == nil {
		p.IPs = []string{}
	}
	// Where the sites were until now is the old server. Records with these addresses move along.
	for _, z := range p.Zones {
		for _, r := range z.Records {
			if r.Name == "@" && (r.Type == "A" || r.Type == "AAAA") && len(p.IPs) < 50 && !slices.Contains(p.IPs, r.Value) &&
				slices.ContainsFunc(p.Sites, func(s core.ParcelSite) bool { return s.Domain == z.Name }) {
				p.IPs = append(p.IPs, r.Value)
			}
		}
	}
	for _, x := range []error{i.write("import.json", mustJSON(i.st)), i.root.RemoveAll("raw")} {
		if x != nil {
			return nil, x
		}
	}
	_ = i.root.Remove("archive")
	if f.Notes == nil {
		f.Notes = []core.Text{}
	}
	return *f, nil
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		panic(err)
	}
	return b
}

// place tells where something of the old server lies now, below files/home.
func (s *importState) place(old string) (to string, ok bool) {
	best := 0
	for _, m := range s.Moved {
		if (old == m.From || strings.HasPrefix(old, m.From+"/")) && len(m.From) > best {
			best, to = len(m.From), path.Join(m.To, strings.TrimPrefix(old, m.From))
		}
	}
	return to, best > 0
}

// relink makes a link again when both of its ends lie in the same site.
func (i *importer) relink(at, target string) bool {
	old := ""
	for _, h := range i.home {
		if rest, ok := strings.CutPrefix(at, h.To+"/"); ok {
			old = h.From + "/" + rest
		}
	}
	now, ok := i.st.place(old)
	if !ok {
		return true // not a part of a site: nobody needs it
	}
	if !path.IsAbs(target) {
		target = path.Dir(old) + "/" + target
	}
	target = path.Clean(target)
	goal, ok := i.st.place(target)
	if !ok || strings.Count(now, "/") < 2 || strings.Count(goal, "/") < 2 || !slices.Equal(strings.SplitN(now, "/", 3)[:2], strings.SplitN(goal, "/", 3)[:2]) {
		return false
	}
	up := strings.Split(path.Dir(now), "/")
	down := strings.Split(goal, "/")
	for len(up) > 0 && len(down) > 1 && up[0] == down[0] {
		up, down = up[1:], down[1:]
	}
	if err := i.root.MkdirAll(path.Dir("files/home/"+now), 0o755); err != nil {
		return false
	}
	return i.root.Symlink(strings.Repeat("../", len(up))+strings.Join(down, "/"), "files/home/"+now) == nil
}

// Getting ready for an account

type readyArgs struct {
	Stage   string
	Account string   // who gets it
	Taken   []string // names of databases and their users that are in use
	PHP     string   // for sites whose version is not known
	Have    []string // versions of PHP this server has or can get
}

// readyImport gives the databases names of the new account and changes them in the settings of the sites. The answer is
// a parcel that can come back like that of a backup.
func readyImport(ctx context.Context, in readyArgs, log func(string)) (any, error) {
	root, err := openStage(in.Stage)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := core.AccountName(in.Account); err != nil {
		return nil, err
	}
	// What a first try has made belongs to this import and may be used again.
	mine := map[string]bool{}
	if raw, err := root.ReadFile("files/meta/account.json"); err == nil {
		var before core.Parcel
		if json.Unmarshal(raw, &before) == nil && before.Account == in.Account {
			for _, d := range before.Databases {
				mine[d.Name], mine[d.User] = true, true
			}
		}
	}
	raw, err := root.ReadFile("import.json")
	if err != nil {
		return nil, core.ErrNotFound.With(err)
	}
	var st importState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	p := &st.Found.Parcel
	p.Account = in.Account
	if err := errors.Join(root.RemoveAll("files/meta/databases"), root.MkdirAll("files/meta/databases", 0o700)); err != nil {
		return nil, err
	}
	s := secrets{DB: map[string]string{}}
	taken := map[string]bool{}
	for _, t := range in.Taken {
		taken[t] = !mine[t]
	}
	type change struct{ old, now core.ParcelDB }
	var changes []change
	users := map[string]string{}
	for n := range p.Databases {
		d := &p.Databases[n]
		old := *d
		d.Name = freeName(in.Account, st.Found.Account, old.Name, taken)
		// A user of its own for every database. The first database keeps the user it had.
		if u, ok := users[old.User]; ok {
			d.User = freeName(in.Account, "", strings.TrimPrefix(d.Name, in.Account+"_")+"_u", taken)
			log("  " + old.Name + ": " + u + " → " + d.User)
		} else if old.User == old.Name {
			d.User = d.Name
		} else {
			d.User = freeName(in.Account, st.Found.Account, old.User, taken)
		}
		users[old.User] = d.User
		changes = append(changes, change{old, *d})
		if n < len(st.Dumps) {
			s.DB[d.Engine+" "+d.User] = st.Dumps[n].Hash
			if err := root.Link(st.Dumps[n].File, "files/meta/databases/"+d.File()); err != nil {
				return nil, err
			}
		}
	}
	for n := range p.Sites {
		if v := &p.Sites[n].PHP.Version; !slices.Contains(in.Have, *v) {
			now := nearPHP(*v, in.PHP, in.Have)
			if *v != "" && p.Sites[n].Kind == core.KindPHP {
				log("  " + p.Sites[n].Domain + ": PHP " + *v + " → " + now)
			}
			*v = now
		}
		p.Sites[n].Account = in.Account
	}
	// Settings of the sites: names of databases, and the folder everything lay in.
	i := newImporter(ctx, &unpacker{root: root}, log)
	repath := st.repath()
	for n, c := range st.Configs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		at, orig := "files/home/"+c, fmt.Sprintf("orig/%d", n)
		if !i.is(orig) {
			if err := i.write(orig, []byte(i.text(at, 1<<20))); err != nil {
				return nil, err
			}
		}
		text := i.text(orig, 1<<20)
		now := text
		if text == "" {
			continue
		}
		if path.Base(c) == ".htaccess" {
			now = tidyRules(now)
		}
		for _, x := range changes {
			if namesDB(now, x.old.Name) {
				now = rename(now, x.old.Name, x.now.Name)
				if x.old.User != x.old.Name {
					now = rename(now, x.old.User, x.now.User)
				}
				break // one program, one database
			}
		}
		now = repath(now, home(in.Account))
		if have := i.text(at, 1<<20); now != have {
			f, err := root.OpenFile(at, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return nil, err
			}
			if _, err := f.WriteString(now); errors.Join(err, f.Close()) != nil {
				return nil, err
			}
			log("  " + c)
		}
	}
	for n := range p.FTP {
		p.FTP[n].Name = in.Account + "-" + p.FTP[n].Name
		p.FTP[n].Account = in.Account
	}
	for n := range p.Jobs {
		p.Jobs[n].Command = repath(p.Jobs[n].Command, home(in.Account))
	}
	for name, v := range map[string]any{"secrets.json": s, "account.json": *p} {
		if err := i.write("files/meta/"+name, mustJSON(v)); err != nil {
			return nil, err
		}
	}
	return *p, nil
}

// nearPHP is the version to take when there is none like the old one: the next newer one.
func nearPHP(old, otherwise string, have []string) string {
	best := ""
	for _, v := range have {
		if old != "" && newer(v, old) > 0 && (best == "" || newer(v, best) < 0) {
			best = v
		}
	}
	return cmp.Or(best, otherwise)
}

var reNotDB = regexp.MustCompile(`[^a-z0-9_]+`)

// freeName gives a database a name of the new account that nobody uses.
func freeName(account, before, old string, taken map[string]bool) string {
	short := old
	if before != "" {
		short = strings.TrimPrefix(short, before+"_")
	}
	short = strings.Trim(reNotDB.ReplaceAllString(strings.ToLower(short), "_"), "_")
	name := account + "_" + cmp.Or(short, "db")
	name = strings.TrimRight(name[:min(len(name), 44)], "_")
	try := name
	for n := 2; taken[try]; n++ {
		try = name + strconv.Itoa(n)
	}
	taken[try] = true
	return try
}

// rename changes the name of a database or user where settings have it.
func rename(text, old, now string) string {
	re := named(old)
	var b strings.Builder
	for l := range strings.Lines(text) {
		body := strings.TrimRight(l, "\r\n")
		if strings.Contains(body, old) && reSetting.MatchString(body) {
			body = re.ReplaceAllString(body, "${1}"+now+"${3}") + l[len(body):]
			b.WriteString(body)
			continue
		}
		b.WriteString(l)
	}
	return b.String()
}

// reSetting recognizes lines about a database, so that an ordinary word such as 'admin' elsewhere stays.
var reSetting = regexp.MustCompile(`(?i)db|database|user|name|mysql|dsn|sql|pdo|url|connect`)

// repath changes paths of the old server to those of this one, the longest first.
func (s *importState) repath() func(text, home string) string {
	if len(s.Moved) == 0 {
		return func(text, _ string) string { return text }
	}
	all := slices.Clone(s.Moved)
	slices.SortStableFunc(all, func(a, b moved) int { return cmp.Compare(len(b.From), len(a.From)) })
	var words []string
	to := map[string]string{}
	for _, m := range all {
		if to[m.From] == "" {
			words = append(words, regexp.QuoteMeta(m.From))
			to[m.From] = m.To
		}
	}
	re := regexp.MustCompile("(" + strings.Join(words, "|") + `)([^A-Za-z0-9_.-]|$)`)
	return func(text, home string) string {
		var b strings.Builder
		at := 0
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			b.WriteString(text[at:m[2]] + home + "/" + to[text[m[2]:m[3]]])
			at = m[3]
		}
		return b.String() + text[at:]
	}
}
