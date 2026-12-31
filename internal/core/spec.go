package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Kind is what a site runs.
type Kind string

const (
	KindPHP    Kind = "php"
	KindNode   Kind = "node"
	KindPython Kind = "python"
	KindStatic Kind = "static"
	KindProxy  Kind = "proxy"
	KindOther  Kind = "other" // any program that listens on a port: Go, Ruby, Java, Rust, .NET …
)

var Kinds = []Kind{KindPHP, KindNode, KindPython, KindStatic, KindOther, KindProxy}

// WebServers can run the PHP of a site. Only one program can hold the ports 80 and 443, so the others work behind it.
var WebServers = []string{"nginx", "apache", "openlitespeed", "litespeed"}

// App tells whether the kind is a program of the customer that keeps running.
// NoName is the ending of names the panel makes up for sites without a domain. No such name ever exists in the DNS.
const NoName = ".test"

// Nameless tells whether the site still waits for a real domain.
func (s Site) Nameless() bool { return strings.HasSuffix(s.Domain, NoName) }

func (k Kind) App() bool {
	return k == KindNode || k == KindPython || k == KindOther || k == KindContainer
}

// Site is everything the engine needs to know about one site. The panel owns it, the engine makes it true.
type Site struct {
	ID        int64    `json:"id"`
	Account   string   `json:"account"`
	Domain    string   `json:"domain"`
	Aliases   []string `json:"aliases,omitempty"`
	Kind      Kind     `json:"kind"`
	Dir       string   `json:"dir"`           // the name of its folder below sites/
	Public    string   `json:"public"`        // what visitors see, below Dir
	Web       string   `json:"web,omitempty"` // nginx, apache, openlitespeed or litespeed: who runs the PHP of the site
	Suspended bool     `json:"suspended,omitempty"`
	Over      bool     `json:"over,omitempty"` // suspended because the traffic of the month is used up

	PHP   PHP    `json:"php"`
	App   App    `json:"app"`
	Proxy string `json:"proxy,omitempty"`

	Container Container `json:"container,omitzero"`

	Targets []string `json:"targets,omitempty"` // a proxy with more than one target, see Weighted
	Stick   bool     `json:"stick,omitempty"`   // a visitor stays with the target of the first visit

	Cert       string            `json:"cert"` // self, acme or own
	ForceHTTPS bool              `json:"force_https"`
	HSTS       bool              `json:"hsts,omitempty"`
	Redirects  []Redirect        `json:"redirects,omitempty"`
	Lock       []Login           `json:"lock,omitempty"`    // a password in front of the whole site
	Folders    []Folder          `json:"folders,omitempty"` // a password in front of single folders
	Block      []string          `json:"block,omitempty"`
	Gate       Gate              `json:"gate,omitzero"`     // who may come in
	Rules      Rules             `json:"rules,omitzero"`    // what happens to addresses and files
	Main       string            `json:"main,omitempty"`    // www or bare: everybody is sent to this form of the domain
	Hotlink    bool              `json:"hotlink,omitempty"` // other websites may not show the pictures and files of this one
	Friends    []string          `json:"friends,omitempty"` // …apart from these
	NoRobots   bool              `json:"no_robots,omitempty"`
	Pages      map[string]string `json:"pages,omitempty"` // 404 → /404.html
	WAF        bool              `json:"waf,omitempty"`
	Cache      bool              `json:"cache,omitempty"`
	NoHTTP3    bool              `json:"no_http3,omitempty"`   // the site stays with the older ways, whatever the server can
	Pictures   bool              `json:"pictures,omitempty"`   // browsers that know WebP and AVIF get smaller copies of the pictures
	OnlyCloud  bool              `json:"only_cloud,omitempty"` // whoever does not come through Cloudflare stays outside
	Rate       int               `json:"rate,omitempty"`       // requests a second and visitor, 0 = no limit
	Nginx      string            `json:"nginx,omitempty"`      // extra lines, written by administrators only
	Git        Git               `json:"git"`
	Behind     []string          `json:"behind,omitempty"` // the old server after a move: it passes visitors on and says who they are
	Sign       bool              `json:"sign,omitempty"`   // on that old server: nothing but a sign to the new one
}

type PHP struct {
	Version  string `json:"version,omitempty"`
	Memory   int    `json:"memory,omitempty"`   // MB
	Upload   int    `json:"upload,omitempty"`   // MB
	Time     int    `json:"time,omitempty"`     // seconds
	Vars     int    `json:"vars,omitempty"`     // max_input_vars
	Children int    `json:"children,omitempty"` // how many requests at once
	IonCube  bool   `json:"ioncube,omitempty"`
	Exec     bool   `json:"exec,omitempty"` // may start other programs
	Errors   bool   `json:"errors,omitempty"`

	Ini     map[string]string `json:"ini,omitempty"`     // any other setting of PHP
	Without []string          `json:"without,omitempty"` // extensions that stay off
}

type App struct {
	Version string            `json:"version,omitempty"`
	Install string            `json:"install,omitempty"` // npm install && npm run build
	Start   string            `json:"start,omitempty"`   // npm start
	Port    int               `json:"port,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Stopped bool              `json:"stopped,omitempty"`
}

// Redirect sends visitors on. With a * at the end From means everything below it; a * at the end of To takes the rest of
// the address along.
type Redirect struct {
	From string `json:"from"`
	To   string `json:"to"`
	Code int    `json:"code"`
	Name string `json:"name,omitempty"` // only for this name of the site
}

type Folder struct {
	Path   string  `json:"path"`
	Logins []Login `json:"logins"`
}

type Login struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

type Git struct {
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// Limits are what a package gives. -1 means no limit.
type Limits struct {
	Domains   int      `json:"domains" form:"domains"`
	Disk      int      `json:"disk" form:"disk"` // MB
	RAM       int      `json:"ram" form:"ram"`   // MB
	CPU       int      `json:"cpu" form:"cpu"`   // percent of one core
	Procs     int      `json:"procs" form:"procs"`
	IOPS      int      `json:"iops" form:"iops"`       // reads a second, and as many writes
	IO        int      `json:"io" form:"io"`           // MB a second read, and as many written
	Traffic   int      `json:"traffic" form:"traffic"` // MB a month that visitors get
	Databases int      `json:"databases" form:"databases"`
	Mailboxes int      `json:"mailboxes" form:"mailboxes"`
	FTP       int      `json:"ftp" form:"ftp"`
	Cron      int      `json:"cron" form:"cron"`
	Backups   int      `json:"backups" form:"backups"`     // kept on the server and at places somebody shares
	Targets   int      `json:"targets" form:"targets"`     // backup places of their own
	Customers int      `json:"customers" form:"customers"` // resellers only
	Apps      bool     `json:"apps" form:"apps"`           // Node.js, Python and other programs
	Shell     bool     `json:"shell" form:"shell"`         // a command line over SSH
	Soft      bool     `json:"soft" form:"soft"`           // sites stay open when the traffic is used up, only letters go out
	Oversell  bool     `json:"oversell" form:"oversell"`   // resellers only: may promise more than they have
	Addresses bool     `json:"addresses" form:"addresses"` // resellers only: may give the panel names of their own
	Off       []string `json:"off" form:"-"`               // parts of the panel that are not there
}

// Signposts is where the numbers of signposts begin. A signpost is a site that only sends visitors on to the panel: it
// stands at the ordinary port of a name whose panel answers at another one. Real sites never get such a high number.
const Signposts = 1 << 40

// Account is one Linux user with its limits. All sites of a customer live in it.
type Account struct {
	Name      string   `json:"name"`
	Disk      int      `json:"disk"`
	RAM       int      `json:"ram"`
	CPU       int      `json:"cpu"`
	Procs     int      `json:"procs"`
	IOPS      int      `json:"iops"`
	IO        int      `json:"io"` // MB a second
	Shell     bool     `json:"shell"`
	Password  string   `json:"password,omitempty"` // only when it changes
	Keys      []string `json:"keys,omitempty"`
	Suspended bool     `json:"suspended,omitempty"`
}

type FTPUser struct {
	Name    string `json:"name"`
	Hash    string `json:"hash"` // made by the engine, see ftp.hash
	Account string `json:"account"`
	Path    string `json:"path"` // below the home folder
}

type Job struct {
	ID      int64  `json:"id"`
	Site    int64  `json:"site"`
	When    string `json:"when"`
	Command string `json:"command"`
	Off     bool   `json:"off,omitempty"`
}

type Zone struct {
	Name    string   `json:"name"`
	DNSSEC  bool     `json:"dnssec,omitempty"`
	SOA     *SOA     `json:"soa,omitempty"`
	Records []Record `json:"records"`
}

// SOA are the numbers at the head of a zone. Zero means the usual one.
type SOA struct {
	Mail    string `json:"mail,omitempty"`    // hostmaster@… when empty
	Refresh int    `json:"refresh,omitempty"` // second servers ask this often
	Retry   int    `json:"retry,omitempty"`   // and this often after no answer
	Expire  int    `json:"expire,omitempty"`  // and give up after this long
	Minimum int    `json:"minimum,omitempty"` // how long others remember that a name does not exist
}

type Record struct {
	ID    int64  `json:"id,omitempty"`
	Name  string `json:"name" form:"name"`
	Type  string `json:"type" form:"type"`
	Value string `json:"value" form:"value"`
	Prio  int    `json:"prio,omitempty" form:"prio"`
	TTL   int    `json:"ttl,omitempty" form:"ttl"`
}

type MailState struct {
	Hostname string       `json:"hostname"`
	Domains  []MailDomain `json:"domains"`
	Boxes    []Mailbox    `json:"boxes"`
	Aliases  []MailAlias  `json:"aliases"`
}

type MailDomain struct {
	Name string `json:"name"`
}

type Mailbox struct {
	Address string `json:"address"`
	Hash    string `json:"hash"` // {ARGON2ID}… or {SHA512-CRYPT}…
	Quota   int    `json:"quota"`
	Off     bool   `json:"off,omitempty"`
	Reply   string `json:"reply,omitempty"` // an automatic answer
	Subject string `json:"subject,omitempty"`
}

type MailAlias struct {
	From string   `json:"from"` // info@example.com, or @example.com for everything
	To   []string `json:"to"`
}

type Firewall struct {
	On    bool     `json:"on"`
	Open  []Port   `json:"open"`
	Block []string `json:"block"`
	Trust []string `json:"trust"` // never blocked
	Guard bool     `json:"guard"` // lock out password guessers
}

type Port struct {
	Number int    `json:"number"`
	To     int    `json:"to,omitempty"`
	Proto  string `json:"proto"`
	Note   string `json:"note,omitempty"`
}

// CertInfo describes the certificate a site uses at the moment.
type CertInfo struct {
	Issuer string    `json:"issuer"`
	Names  []string  `json:"names"`
	Until  time.Time `json:"until"`
	Self   bool      `json:"self"`
}

// Names are all the names a site answers to.
func (s Site) Names() []string { return append([]string{s.Domain}, s.Aliases...) }

// Apache tells whether the site has an Apache of its own.
func (s *Site) Apache() bool { return s.Kind == KindPHP && s.Web == "apache" }

// LiteSpeed tells whether one of the two LiteSpeed servers runs the site.
func (s *Site) LiteSpeed() bool {
	return s.Kind == KindPHP && (s.Web == "openlitespeed" || s.Web == "litespeed")
}

func (s *Site) Unit() string { return fmt.Sprintf("gockpit-site-%d.service", s.ID) }

// Clean checks a site and fills in what is missing. The panel and the engine both call it.
func (s *Site) Clean() (err error) {
	if s.ID <= 0 {
		return Bad("id", T("This site has no number.", "Bu sitenin numarası yok."))
	}
	if err := AccountName(s.Account); err != nil {
		return err
	}
	if s.Domain, err = Domain("domain", s.Domain); err != nil {
		return err
	}
	seen := []string{s.Domain}
	for _, a := range s.Aliases {
		if a, err = ServerName("aliases", a); err != nil {
			return err
		}
		if !slices.Contains(seen, a) {
			seen = append(seen, a)
		}
	}
	s.Aliases = seen[1:]
	if len(s.Aliases) > 100 {
		return Bad("aliases", T("A site can have at most 100 more names.", "Bir sitenin en fazla 100 ek adı olabilir."))
	}
	if !slices.Contains(Kinds, s.Kind) {
		return Bad("kind", T("Choose what the site runs.", "Sitenin ne çalıştıracağını seçin."))
	}
	if s.Dir == "" {
		s.Dir = s.Domain
	}
	if d, err := PlainPath("dir", s.Dir); err != nil || d != s.Dir || strings.Contains(d, "/") || strings.HasPrefix(d, ".") {
		return Bad("dir", T("This folder name cannot be used.", "Bu klasör adı kullanılamaz."))
	}
	if s.Public == "" {
		s.Public = "public"
	}
	if s.Public, err = PlainPath("public", s.Public); err != nil {
		return err
	}
	if s.Kind == KindPHP {
		if err := s.PHP.clean(); err != nil {
			return err
		}
		if !slices.Contains(WebServers, s.Web) {
			s.Web = "nginx"
		}
	} else {
		s.PHP, s.Web = PHP{}, "nginx"
	}
	if s.Kind.App() {
		if err := s.App.clean(s.Kind); err != nil {
			return err
		}
	} else {
		s.App = App{}
	}
	if s.Kind != KindContainer {
		s.Container = Container{}
	} else if err := s.Container.clean(); err != nil {
		return err
	}
	if s.Kind == KindProxy {
		if s.Proxy, err = Target("proxy", s.Proxy); err != nil {
			return err
		}
		if err := s.targets(); err != nil {
			return err
		}
	} else {
		s.Proxy, s.Targets, s.Stick = "", nil, false
	}
	for i := range s.Behind {
		if s.Behind[i], err = Net("behind", s.Behind[i]); err != nil {
			return err
		}
	}
	if !slices.Contains([]string{"self", "acme", "own"}, s.Cert) {
		s.Cert = "self"
	}
	if len(s.Redirects) > 500 {
		return Bad("redirects", T("A site can have at most 500 redirects.", "Bir sitenin en fazla 500 yönlendirmesi olabilir."))
	}
	for i, r := range s.Redirects {
		if r.Name != "" && !slices.Contains(s.Names(), r.Name) {
			return Bad("name", Tf("%s is not a name of this site.", "%s bu sitenin bir adı değil.", r.Name))
		}
		r.From, r.To = strings.TrimSpace(r.From), strings.TrimSpace(r.To)
		from, below := strings.CutSuffix(r.From, "*")
		to, rest := strings.CutSuffix(r.To, "*")
		if below && !strings.HasSuffix(from, "/") || rest && (!below || !strings.HasSuffix(to, "/")) {
			return Bad("redirects", T("The * stands at the end after a /, as in /old/* to /new/*.", "* en sonda, bir / işaretinden sonra durur; /eski/* → /yeni/* gibi."))
		}
		r.From, r.To = from, to
		if !strings.HasPrefix(r.From, "/") || strings.HasPrefix(r.From, "//") || strings.ContainsAny(r.From, " \"'`;{}$\\<>*") || len(r.From) > 500 {
			return Bad("redirects", Tf("%q must start with / and have no spaces.", "%q / ile başlamalı ve boşluk içermemeli.", r.From))
		}
		if strings.HasPrefix(r.To, "/") {
			if strings.ContainsAny(r.To, " \"'`;{}$\\<>") || len(r.To) > 1000 {
				return Bad("redirects", Tf("%q cannot be used as an address.", "%q adres olarak kullanılamaz.", r.To))
			}
		} else if r.To, err = Target("redirects", r.To); err != nil {
			return err
		}
		if below {
			r.From += "*"
		}
		if rest {
			r.To += "*"
		}
		if r.Code != 302 {
			r.Code = 301
		}
		s.Redirects[i] = r
	}
	if err := logins(s.Lock); err != nil {
		return err
	}
	if err := s.extras(); err != nil {
		return err
	}
	for i, n := range s.Block {
		if s.Block[i], err = Net("block", n); err != nil {
			return err
		}
	}
	if err := s.Gate.clean(); err != nil {
		return err
	}
	if err := s.Rules.Clean(); err != nil {
		return err
	}
	s.Rate = min(max(s.Rate, 0), 10_000)
	s.Pictures = s.Pictures && s.OpensFiles()
	if s.Git.URL != "" {
		if err := s.Git.clean(); err != nil {
			return err
		}
	}
	return nil
}

// OpensFiles tells whether the web server opens the files of a site itself, instead of asking a program for them.
func (s Site) OpensFiles() bool { return s.Kind == KindPHP || s.Kind == KindStatic }

func within(v *int, or, low, high int) {
	if *v == 0 {
		*v = or
	}
	*v = min(max(*v, low), high)
}

func (p *PHP) clean() error {
	if err := VersionNumber(p.Version); err != nil {
		return err
	}
	if err := p.extras(); err != nil {
		return err
	}
	within(&p.Memory, 256, 32, 8192)
	within(&p.Upload, 128, 1, 8192)
	within(&p.Time, 120, 5, 3600)
	within(&p.Vars, 3000, 100, 100_000)
	within(&p.Children, 8, 1, 500)
	if p.IonCube && !IonCube(p.Version) {
		return Bad("ioncube", Tf("ionCube has no loader for PHP %s. Choose 5.6 to 7.4 or 8.1 to 8.5.", "ionCube'ün PHP %s için yükleyicisi yok. 5.6-7.4 ya da 8.1-8.5 seçin.", p.Version))
	}
	return nil
}

// IonCube tells whether ionCube makes a loader for a version. There never was one for 8.0.
func IonCube(version string) bool {
	return slices.Contains([]string{"5.6", "7.0", "7.1", "7.2", "7.3", "7.4", "8.1", "8.2", "8.3", "8.4", "8.5"}, version)
}

func (a *App) clean(k Kind) (err error) {
	if k != KindOther && k != KindContainer {
		if err := VersionNumber(a.Version); err != nil {
			return err
		}
	} else {
		a.Version = ""
	}
	if a.Port != 0 && (a.Port < 1024 || a.Port > 65535) {
		return Bad("port", T("Use a port from 1024 to 65535.", "1024 ile 65535 arasında bir port kullanın."))
	}
	if a.Start, err = Line("start", a.Start, 1000); err != nil {
		return err
	}
	if k == KindContainer {
		if _, err := Words("start", a.Start); err != nil {
			return err
		}
	}
	if a.Install, err = Line("install", a.Install, 1000); err != nil {
		return err
	}
	if len(a.Env) > 500 {
		return Bad("env", T("These are too many variables.", "Bu kadar çok değişken olamaz."))
	}
	for k, v := range a.Env {
		if err := EnvName(k); err != nil {
			return err
		}
		if len(v) > 32<<10 || strings.ContainsAny(v, "\x00\r\n") {
			return Bad("env", Tf("The value of %s is too long or has more than one line.", "%s değeri çok uzun ya da birden fazla satır içeriyor.", k))
		}
	}
	return nil
}

func (g *Git) clean() (err error) {
	bad := Bad("git_url", T("Write the address of the repository, such as https://github.com/you/shop.git.", "https://github.com/siz/magaza.git gibi depo adresini yazın."))
	if g.URL, err = Line("git_url", g.URL, 500); err != nil || strings.HasPrefix(g.URL, "-") || strings.ContainsAny(g.URL, " '\"`$;|&<>\\") {
		return bad
	}
	if !strings.HasPrefix(g.URL, "https://") && !strings.HasPrefix(g.URL, "ssh://") && !strings.HasPrefix(g.URL, "git@") {
		return bad
	}
	if g.Branch == "" {
		g.Branch = "main"
	}
	if strings.HasPrefix(g.Branch, "-") || strings.Contains(g.Branch, "..") || strings.ContainsAny(g.Branch, " '\"`$;|&<>\\~^:?*[") || len(g.Branch) > 200 {
		return Bad("git_branch", T("This is not a branch name.", "Bu bir dal adı değil."))
	}
	return nil
}

// ApacheModules are what the .htaccess files of common programs expect.
func (s *Site) ApacheModules() []string {
	return []string{"mpm_event", "authz_core", "authz_host", "authn_core", "authn_file", "authz_user", "auth_basic", "access_compat", "dir", "mime", "alias", "rewrite", "headers", "expires", "setenvif", "env", "filter", "deflate", "autoindex", "negotiation", "remoteip", "proxy", "proxy_fcgi"}
}
