package foreign

import (
	"cmp"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

func parseInt(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func unescape(s string) string {
	if out, err := url.PathUnescape(s); err == nil && strings.Contains(s, "%") {
		return out
	}
	return s
}

// ErrDomain asks for the name of a website whose archive does not tell it.
var ErrDomain = core.Bad("domain", core.T("Write the domain of this website. The archive holds only its files.", "Bu sitenin alan adını yazın. Arşivde yalnızca dosyaları var."))

// website takes the files of one website from any server, with a dump of its database beside them or inside.
func (r *reader) website(top string) error {
	f := &r.f
	f.Kind = "files"
	if len(r.list(top)) == 0 {
		return errUnknown
	}
	if r.opt.Domain == "" {
		return ErrDomain
	}
	s := r.site(r.opt.Domain, "")
	if s == nil {
		return ErrDomain
	}
	// CloudPanel keeps websites in htdocs/DOMAIN.
	for _, d := range []string{"htdocs/" + s.Domain, "domains/" + s.Domain, "htdocs/www." + s.Domain} {
		if r.dir(top + "/" + d) {
			top += "/" + d
			break
		}
	}
	var dumps []string
	for _, at := range []string{top, path.Dir(top)} {
		for _, e := range r.list(at) {
			if n := e.Name(); strings.HasPrefix(at, raw) && e.Type().IsRegular() && (strings.HasSuffix(n, ".sql") || strings.HasSuffix(n, ".sql.gz")) {
				dumps = append(dumps, at+"/"+n)
			}
		}
		if len(dumps) > 0 {
			break
		}
	}
	if len(dumps) > 20 {
		r.note("There are %d database dumps in the archive. The first 20 are taken over.", "Arşivde %d veritabanı dökümü var. İlk 20 tanesi alınır.", len(dumps))
	}
	c := r.config(top)
	for i, dump := range dumps {
		name, user, site := cmp.Or(c.name, "db"), cmp.Or(c.user, c.name, "db"), s.ID
		if len(dumps) > 1 { // the names of the files tell them apart
			if n := strings.TrimSuffix(strings.TrimSuffix(path.Base(dump), ".gz"), ".sql"); n != c.name {
				name, user, site = n, n, 0
			}
		}
		if i < 20 {
			if err := r.database(name, user, "", dump, site); err != nil {
				return err
			}
		}
		if err := r.root.Remove(dump); err != nil { // it must not lie where visitors can read it
			return err
		}
	}
	if len(dumps) > 0 { // now a folder may stand alone
		top = r.top(top)
	}
	index := func(at string) bool {
		return r.exists(at+"/index.php") || r.exists(at+"/index.html") || r.exists(at+"/index.htm")
	}
	to, public := files+"/home/sites/"+s.Dir, ""
	if !index(top) {
		for _, d := range []string{"public_html", "httpdocs", "htdocs", "public", "web", "pub", "www", "html"} {
			if r.dir(top+"/"+d) && index(top+"/"+d) {
				public = d
				break
			}
		}
	}
	if public == "" {
		if !index(top) && len(r.list(top)) > 0 {
			r.note("No start page (index.php or index.html) was found. Check the public folder of the website afterwards.", "Başlangıç sayfası (index.php ya da index.html) bulunamadı. Sonra sitenin açık klasörünü kontrol edin.")
		}
		if err := r.shift(top, to+"/public", nil); err != nil {
			return err
		}
		r.was(s.ID, "public")
	} else {
		if err := r.shift(top, to, nil); err != nil {
			return err
		}
		s.Public = public
		r.was(s.ID, "")
	}
	r.rules(s)
	return nil
}

func (r *reader) was(id int64, to string) {
	if h := path.Clean("/" + r.opt.Was); r.opt.Was != "" && h != "/" {
		r.f.Moved = append(r.f.Moved, core.Moved{From: h, Site: id, To: to})
	}
}

// config is what the settings of a program say about its database.
type config struct{ file, name, user, word string }

// configs are the files programs keep the password of their database in, and those that name folders of the server.
var configs = []string{
	"wp-config.php", ".env", "configuration.php", "config.php", "config.inc.php", "settings.php", "settings.local.php", "local.php", "env.php", "database.php", "db.php", "conf.php",
	"parameters.php", "parameters.yml", "settings.inc.php", "local.xml", "connect.php", "connection.php", "baglan.php", "ayar.php", "Config.php", "Database.php", "secrets.php", ".htaccess", ".user.ini", "php.ini", ".env.local", ".env.production",
}

const deepest = 5

// each calls f for every such file of a folder.
func (r *reader) each(at string, f func(name string)) { each(r.root, at, 0, f) }

var (
	reAsk   = regexp.MustCompile(`(?i)(?:db|database|dsn|mysql|user|name|pass|pwd|host)`)
	rePass  = regexp.MustCompile(`(?i)(?:pass|pwd|parola|sifre)`)
	reUser  = regexp.MustCompile(`(?i)(?:user|login|kullanici)`)
	reName  = regexp.MustCompile(`(?i)(?:db_?name|dbname|database|\$db\b|db_db\b|['"]name['"]|['"]db['"])`)
	reValue = regexp.MustCompile(`(?:=>?|:|,|\()\s*(?:'((?:[^'\\]|\\.){0,200})'|"((?:[^"\\]|\\.){0,200})"|([^\s'",;()]{1,200}))\s*\)?\s*[;,\])]*\s*(?:(?://|#|/\*).*)?$`)
)

func value(line string) string {
	m := reValue.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	v := cmp.Or(m[1], m[2], m[3])
	return strings.NewReplacer(`\\`, `\`, `\'`, `'`, `\"`, `"`, `\$`, `$`).Replace(v)
}

func readConfig(text string) (c config) {
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if l == "" || len(l) > 1000 || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "*") || strings.HasPrefix(l, "/*") {
			continue
		}
		v := value(l)
		if v == "" {
			continue
		}
		key := l[:max(strings.LastIndex(l, v), 0)]
		switch {
		case rePass.MatchString(key):
			c.word = cmp.Or(c.word, v)
		case reUser.MatchString(key):
			c.user = cmp.Or(c.user, v)
		case reName.MatchString(key):
			c.name = cmp.Or(c.name, v)
		}
	}
	return c
}

// config finds the settings of the program in a folder.
func (r *reader) config(at string) (found config) {
	r.each(at, func(name string) {
		if found.name == "" {
			if c := readConfig(string(r.small(name, 1<<20))); c.name != "" && c.user != "" {
				c.file = name
				found = c
			}
		}
	})
	return found
}

// passwords looks into the settings of the programs for what the archive does not tell: which website uses a database,
// and the password of its user.
func (r *reader) passwords() {
	dbs := r.f.Parcel.Databases
	for i := range r.f.Parcel.Sites {
		s := &r.f.Parcel.Sites[i]
		r.each(files+"/home/sites/"+s.Dir, func(name string) {
			c := readConfig(string(r.small(name, 1<<20)))
			for i := range dbs {
				if d := &dbs[i]; c.name == d.Name {
					if d.Site == 0 {
						d.Site = s.ID
					}
					if d.User == "" {
						d.User = c.user
					}
					if d.User == c.user && c.word != "" {
						if h := nativeHash(c.word); r.words["mariadb "+d.User] == "" {
							r.words["mariadb "+d.User] = h
						}
					}
				}
			}
		})
	}
	for _, d := range dbs {
		if r.words["mariadb "+d.User] == "" {
			r.f.Lost = append(r.f.Lost, d.Name)
		}
	}
}
