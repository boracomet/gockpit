package core

import (
	"cmp"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
)

// Taking over the sites of a server that runs nginx or Apache without a panel. Reading changes nothing: the result says how
// every site would look here, and beside each line of the old settings what becomes of it.

// Old is what was found in the settings of another web server.
type Old struct {
	Sites []OldSite `json:"sites"`
	Lines []OldLine `json:"lines,omitempty"` // what stands outside of every site
	Files []string  `json:"files"`           // the files that were read
}

// OldSite is one site as it would look here.
type OldSite struct {
	Site    Site        `json:"site"`   // without a number and an account
	Server  string      `json:"server"` // nginx or apache
	At      string      `json:"at"`     // sites-enabled/shop.conf:3
	Folder  string      `json:"folder,omitempty"`
	Copy    string      `json:"copy,omitempty"`   // the folder that would be copied on the same server
	Beside  []OldFolder `json:"beside,omitempty"` // folders from elsewhere that visitors see below the site
	Cert    string      `json:"cert,omitempty"`   // the file of its certificate
	Program Text        `json:"program,omitzero"` // what answers behind it
	Why     Text        `json:"why,omitzero"`     // why it cannot be made here
	Lines   []OldLine   `json:"lines"`
}

type OldFolder struct {
	From string `json:"from"`
	To   string `json:"to"` // below the folder visitors see
}

// OldLine is one statement of the old settings and what became of it.
type OldLine struct {
	File  string `json:"file,omitempty"`
	At    int    `json:"at"`
	Text  string `json:"text"`
	State string `json:"state"` // taken, already, near (a little different) or left
	Note  Text   `json:"note,omitzero"`
	Own   bool   `json:"own,omitempty"` // becomes a line of the web server, which only administrators write
}

const near = "near"

// Count tells how many lines have one of the states.
func (s OldSite) Count(state ...string) (n int) {
	for _, l := range s.Lines {
		if slices.Contains(state, l.State) {
			n++
		}
	}
	return n
}

// With are the lines that have one of the states.
func (s OldSite) With(state ...string) (out []OldLine) {
	for _, l := range s.Lines {
		if slices.Contains(state, l.State) {
			out = append(out, l)
		}
	}
	return out
}

// Exact, Near and Left are for the pages.
func (s OldSite) Exact() []OldLine { return s.With(taken, already) }
func (s OldSite) Near() []OldLine  { return s.With(near) }
func (s OldSite) Left() []OldLine  { return s.With(left) }

// Bare takes away what only administrators may set.
func (o *Old) Bare() {
	for i := range o.Sites {
		s := &o.Sites[i]
		s.Site.Nginx, s.Copy, s.Beside = "", "", nil
		for j := range s.Lines {
			if l := &s.Lines[j]; l.Own {
				l.State, l.Own, l.Note = left, false, T("Only the administrator of this server can take this over.", "Bunu yalnızca bu sunucunun yöneticisi aktarabilir.")
			}
		}
	}
}

// Quiet takes the passwords away, which nobody needs to see. They stay on the server even in their scrambled form.
func (o *Old) Quiet() {
	hush := func(in []Login) []Login {
		in = slices.Clone(in)
		for i := range in {
			in[i].Hash = ""
		}
		return in
	}
	for i := range o.Sites {
		s := &o.Sites[i].Site
		s.Lock = hush(s.Lock)
		s.Folders = slices.Clone(s.Folders)
		for j := range s.Folders {
			s.Folders[j].Logins = hush(s.Folders[j].Logins)
		}
	}
}

// OldFact is one thing about a site in plain words, for the list a person looks at first.
type OldFact struct {
	Title Text `json:"title"`
	Value Text `json:"value"`
}

// Facts says what the site would be here.
func (s OldSite) Facts() (out []OldFact) {
	x := s.Site
	say := func(title, value Text) { out = append(out, OldFact{title, value}) }
	same := func(v string) Text { return Text{EN: v, TR: v} }
	count := func(n int, title, one, many Text) {
		if n == 1 {
			say(title, one)
		} else if n > 1 {
			say(title, Tf(many.EN, many.TR, n))
		}
	}
	names := make([]string, len(x.Aliases))
	for i, a := range x.Aliases {
		names[i] = ShowDomain(a)
	}
	if len(names) > 0 {
		say(T("Other names", "Diğer adları"), same(strings.Join(names, ", ")))
	}
	switch {
	case x.Kind == KindPHP:
		say(T("Runs on", "Çalıştığı şey"), same(strings.TrimSpace("PHP "+x.PHP.Version)))
	case x.Kind == KindStatic:
		say(T("Runs on", "Çalıştığı şey"), T("plain files, no program", "düz dosyalar, program yok"))
	case x.Kind == KindProxy && len(x.Targets) > 0:
		all := make([]string, len(x.Targets))
		for i, t := range x.Targets {
			all[i] = strings.TrimSuffix(strings.Replace(t, " ", " ×", 1), " ×1")
		}
		say(T("Shows", "Gösterdiği"), same(strings.Join(all, ", ")))
	case x.Kind == KindProxy:
		say(T("Shows", "Gösterdiği"), same(x.Proxy))
	}
	if s.Program != (Text{}) {
		say(T("Behind it", "Arkasında"), s.Program)
	}
	if s.Folder != "" {
		say(T("Folder there", "Oradaki klasörü"), same(s.Folder))
	}
	switch {
	case s.Copy != "":
		say(T("Files", "Dosyalar"), Tf("are copied from %s", "%s klasöründen kopyalanır", s.Copy))
	case x.Kind == KindPHP || x.Kind == KindStatic:
		if x.Public != "" && x.Public != "public" {
			say(T("Files", "Dosyalar"), Tf("bring them yourself: the folder that has %q in it goes into the folder of the site", "kendiniz getirin: içinde %q olan klasör sitenin klasörüne gelir", x.Public))
		} else {
			say(T("Files", "Dosyalar"), T("bring them yourself, into the folder public of the site", "kendiniz getirin, sitenin public klasörüne"))
		}
	}
	if s.Cert != "" {
		say(T("Certificate", "Sertifika"), Tf("a new one is fetched. The old one lies in %s", "yenisi alınır. Eskisi şurada: %s", s.Cert))
	}
	switch x.Main {
	case "www":
		say(T("One address", "Tek adres"), T("everybody is sent to the one with www", "herkes www'li adrese gider"))
	case "bare":
		say(T("One address", "Tek adres"), T("everybody is sent to the one without www", "herkes www'siz adrese gider"))
	}
	if x.ForceHTTPS {
		say(T("https", "https"), T("visitors are sent to https", "ziyaretçiler https'e gider"))
	}
	count(len(x.Redirects), T("Redirects", "Yönlendirmeler"), T("one address", "bir adres"), T("%d addresses", "%d adres"))
	count(len(x.Rules.Moves), T("Address rules", "Adres kuralları"), T("one rule", "bir kural"), T("%d rules", "%d kural"))
	if len(x.Lock) > 0 {
		count(len(x.Lock), T("Password", "Parola"), T("in front of the site, for one person", "sitenin önünde, bir kişi için"), T("in front of the site, for %d people", "sitenin önünde, %d kişi için"))
	}
	for _, f := range x.Folders {
		say(T("Password", "Parola"), Tf("in front of %s", "%s klasörünün önünde", f.Path))
	}
	count(len(x.Rules.Headers), T("Lines for browsers", "Tarayıcı satırları"), T("one header", "bir başlık"), T("%d headers", "%d başlık"))
	count(len(x.Gate.Rules)+len(x.Block), T("Who gets in", "Kimler girebilir"), T("one rule", "bir kural"), T("%d rules", "%d kural"))
	if x.Rate > 0 {
		say(T("Limit", "Sınır"), Tf("%d requests a second for each visitor", "ziyaretçi başına saniyede %d istek", x.Rate))
	}
	return out
}

func (o *Old) join(b *Old) {
	have := map[string]bool{}
	for _, s := range o.Sites {
		have[s.Site.Domain] = true
	}
	for _, s := range b.Sites {
		if s.Site.Domain != "" && have[s.Site.Domain] {
			s.Why = T("The same site also stands in the settings of the other web server. Take over the one that visitors see.", "Aynı site diğer web sunucusunun ayarlarında da var. Ziyaretçilerin gördüğünü aktarın.")
		}
		o.Sites = append(o.Sites, s)
	}
	o.Lines = append(o.Lines, b.Lines...)
	o.Files = append(o.Files, b.Files...)
}

const (
	fileStep    = 1_000_000 // the number of a line carries the number of its file in front
	maxOldDepth = 12        // files that include each other
	maxOldSites = 1000
)

// oldBase is what both readers share: the files, and how much of them was read.
type oldBase struct {
	src   *Source
	out   *Old
	total int
	full  bool
}

// file gives a file its number.
func (b *oldBase) file(name string) int {
	if i := slices.Index(b.out.Files, name); i >= 0 {
		return i
	}
	b.out.Files = append(b.out.Files, name)
	return len(b.out.Files) - 1
}

func (b *oldBase) where(at int) (file string, line int) {
	if i := at / fileStep; i < len(b.out.Files) {
		file = b.out.Files[i]
	}
	return file, at % fileStep
}

func (b *oldBase) lines(in []Taking, own map[int]bool) []OldLine {
	slices.SortStableFunc(in, func(x, y Taking) int { return cmp.Compare(x.At, y.At) })
	out := make([]OldLine, 0, len(in))
	for _, l := range in {
		f, at := b.where(l.At)
		out = append(out, OldLine{f, at, l.Text, l.State, l.Note, own[l.At] && l.State == near})
	}
	return out
}

func (b *oldBase) loose(at int, text string, note Text) {
	if len(b.out.Lines) < 500 {
		f, n := b.where(at)
		b.out.Lines = append(b.out.Lines, OldLine{File: f, At: n, Text: text[:min(len(text), 1000)], State: left, Note: note})
	}
}

// spend counts what was read and tells whether it is still a sensible amount.
func (b *oldBase) spend(n int) bool {
	if b.total += n; b.total > maxOldPlaces && !b.full {
		b.full = true
		b.out.Lines = append(b.out.Lines, OldLine{Text: "…", State: left, Note: T("These are too many settings. The rest was not read.", "Bu kadar çok ayar okunamaz. Gerisi okunmadı.")})
	}
	return !b.full
}

// Names

// oldNames sorts the names of a site: those that work here, and those that do not.
func oldNames(in []string) (names, odd []string) {
	add := func(n string) {
		if !slices.Contains(names, n) && len(names) < 300 {
			names = append(names, n)
		}
	}
	for _, n := range in {
		n = strings.ToLower(strings.Trim(n, `"'`))
		n, _, _ = strings.Cut(n, ":")
		if n == "" || n == "_" || n == "localhost" {
			continue
		}
		dot := strings.HasPrefix(n, ".")
		d, err := ServerName("domain", strings.TrimPrefix(n, "."))
		if err != nil || strings.ContainsAny(n, "$~^") {
			odd = append(odd, n)
			continue
		}
		add(d)
		if dot {
			add("*." + d)
		}
	}
	return names, odd
}

// oldMain is the name a site is known by: the first one, and the short one when both are there.
func oldMain(names []string) (domain string, rest []string) {
	for _, n := range names {
		if !strings.HasPrefix(n, "*.") {
			domain = n
			break
		}
	}
	if bare, ok := strings.CutPrefix(domain, "www."); ok && slices.Contains(names, bare) {
		domain = bare
	}
	return domain, slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == domain })
}

// Passwords

// oldLogins reads a file made by htpasswd. bad are the people whose password is kept in a way this panel does not use.
func oldLogins(text string) (in []Login, bad []string) {
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || len(in) >= 500 {
			continue
		}
		name, hash, _ := strings.Cut(l, ":")
		hash, _, _ = strings.Cut(hash, ":")
		one := Login{strings.TrimSpace(name), strings.TrimSpace(hash)}
		if logins([]Login{one}) != nil || len(hash) > 300 {
			bad = append(bad, clip(one.Name, 40))
			continue
		}
		if !slices.ContainsFunc(in, func(x Login) bool { return x.Name == one.Name }) {
			in = append(in, one)
		}
	}
	return in, bad
}

// doors reads the file with the people who may enter.
func (b *oldBase) door(file string) (in []Login, state string, note Text) {
	text, ok := "", false
	if file != "" && !strings.Contains(file, "$") {
		text, ok = b.src.Read(file)
	}
	in, bad := oldLogins(text)
	switch {
	case !ok:
		return nil, near, T("The file with the passwords was not given. So that nobody gets in without one, this stays closed until you set a password under Security.", "Parola dosyası verilmedi. Kimse parolasız girmesin diye, Güvenlik sayfasında parola belirleyene kadar burası kapalı kalır.")
	case len(in) == 0:
		return nil, near, T("None of these passwords can be used here. This stays closed until you set a password under Security.", "Bu parolaların hiçbiri burada kullanılamıyor. Güvenlik sayfasında parola belirleyene kadar burası kapalı kalır.")
	case len(bad) > 0:
		return in, near, Tf("Names and passwords stay the same, but these people need a new one: %s.", "Adlar ve parolalar aynı kalır, ama şu kişilere yeni parola gerekir: %s.", strings.Join(bad, ", "))
	}
	return in, taken, T("Names and passwords stay the same.", "Adlar ve parolalar aynı kalır.")
}

// lock puts a password in front of a path, "" for the whole site. Without a usable password it closes the path.
func (s *OldSite) lock(p string, in []Login) error {
	if p == "" {
		if len(in) == 0 {
			s.Site.Gate.Rules = append([]GateRule{{Do: "block", Note: "takeover"}}, s.Site.Gate.Rules...)
			return nil
		}
		s.Site.Lock = in
		return nil
	}
	p, err := FolderPath("path", p)
	if err != nil {
		return err
	}
	if len(in) == 0 {
		s.Site.Gate.Rules = append([]GateRule{{Do: "block", Path: p, Note: "takeover"}}, s.Site.Gate.Rules...)
		return nil
	}
	if !slices.ContainsFunc(s.Site.Folders, func(f Folder) bool { return f.Path == p }) {
		s.Site.Folders = append(s.Site.Folders, Folder{p, in})
	}
	return nil
}

// Folders

var (
	// Folders visitors see inside of a larger project.
	oldPublic = []string{"public", "web", "webroot", "pub", "public_html", "htdocs", "httpdocs", "www", "html", "dist", "build"}
	// Files that tell where such a project begins.
	oldSigns = []string{"composer.json", "artisan", "package.json", ".env", "vendor", "symfony.lock", "bin/console"}
	// Folders that belong to the server and not to a site.
	oldSystem = []string{"/", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/dev", "/proc", "/sys", "/run", "/root", "/tmp", "/var", "/var/lib", "/var/log", "/var/www", "/home", "/srv", "/opt", "/mnt", "/media"}
)

// OldFolderFits tells whether a folder may be copied into a site.
func OldFolderFits(dir string) bool {
	if !strings.HasPrefix(dir, "/") || path.Clean(dir) != dir || slices.Contains(oldSystem, dir) || len(dir) > 1000 || strings.ContainsAny(dir, "\x00\n") {
		return false
	}
	for _, no := range []string{"/etc/", "/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/boot/", "/dev/", "/proc/", "/sys/", "/run/", "/root/", "/var/log/", "/var/lib/mysql", "/var/lib/postgresql", brand.Lib} { // with brand.Lib also the servers for databases from the makers, which stand beside it
		if strings.HasPrefix(dir+"/", no) && !strings.HasPrefix(dir, "/usr/local/") && !strings.HasPrefix(dir, "/usr/share/nginx/") {
			return false
		}
	}
	return true
}

// place finds out what is to be copied and which part of it visitors see.
func (b *oldBase) place(s *OldSite, root string) {
	if s.Folder = root; root == "" || s.Site.Kind != KindPHP && s.Site.Kind != KindStatic {
		return
	}
	s.Copy, s.Site.Public = root, "public"
	up, name := path.Dir(root), path.Base(root)
	whole := false
	if b.src.Has != nil {
		whole = slices.Contains(oldPublic, name) && slices.ContainsFunc(oldSigns, func(f string) bool { return b.src.Has(up + "/" + f) })
	} else {
		whole = s.Site.Kind == KindPHP && slices.Contains(oldPublic[:4], name)
	}
	if whole && OldFolderFits(up) {
		s.Copy, s.Site.Public = up, name
	}
	if !OldFolderFits(s.Copy) {
		s.Copy = ""
	}
	if b.src.Has == nil || !b.src.Has(s.Copy) {
		s.Copy = ""
	}
}

// inside tells where a folder of the old server lies below the site, for a folder that visitors see under another address.
func (b *oldBase) beside(s *OldSite, address, dir, root string) (state string, note Text) {
	address, dir = strings.Trim(address, "/"), path.Clean(dir)
	if root != "" && dir == path.Join(root, address) {
		return already, T("This folder lies inside the site anyway.", "Bu klasör zaten sitenin içinde.")
	}
	if clean, err := PlainPath("path", address); err != nil || clean != address || address == "" {
		return left, T("Copy this folder into the site yourself.", "Bu klasörü siteye kendiniz kopyalayın.")
	}
	if s.Site.Kind != KindPHP && s.Site.Kind != KindStatic {
		return left, T("Here the program itself hands out its files.", "Burada dosyaları programın kendisi verir.")
	}
	if !OldFolderFits(dir) {
		return left, T("This folder belongs to the old server and not to the site.", "Bu klasör siteye değil, eski sunucuya ait.")
	}
	if len(s.Beside) < 50 && !slices.ContainsFunc(s.Beside, func(f OldFolder) bool { return f.To == address }) {
		s.Beside = append(s.Beside, OldFolder{dir, address})
	}
	if b.src.Has == nil {
		return near, Tf("Put the files of %s into the folder %s of the site.", "%s klasörünün dosyalarını sitenin %s klasörüne koyun.", dir, address)
	}
	return near, Tf("%s is copied into the folder %s of the site.", "%s klasörü sitenin %s klasörüne kopyalanır.", dir, address)
}

// Programs

var oldPrograms = []struct {
	kind  Kind
	words []string
	ports []int
}{
	{KindPython, []string{"python", "django", "gunicorn", "uvicorn", "uwsgi", "wsgi", "flask", "fastapi", "odoo", "streamlit"}, []int{5000, 8000, 8069, 8501}},
	{KindNode, []string{"node", "next", "nuxt", "express", "strapi", "ghost", "pm2", "react", "remix", "nest", "npm", "bun", "deno"}, []int{1337, 2368, 3000, 3001, 3002, 3003, 3333, 4000, 4200, 5173}},
}

// guess tells what kind of program probably answers.
func guess(port int, hints ...string) Kind {
	all := strings.ToLower(strings.Join(hints, " "))
	fields := strings.FieldsFunc(all, func(r rune) bool { return (r < 'a' || r > 'z') && r != '.' })
	for _, p := range oldPrograms {
		for _, w := range p.words {
			if slices.ContainsFunc(fields, func(f string) bool {
				return f == w || strings.HasPrefix(f, w+".") || strings.HasSuffix(f, "."+w) || len(w) > 5 && strings.Contains(f, w)
			}) {
				return p.kind
			}
		}
	}
	for _, p := range oldPrograms {
		if slices.Contains(p.ports, port) {
			return p.kind
		}
	}
	return KindOther
}

// atHome tells whether an address means the server itself.
func atHome(host string) bool {
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "::1" || host == "0.0.0.0" || strings.HasPrefix(host, "127.")
}

// back is one program behind the web server.
type back struct {
	scheme, host string // host with its port
	path         string
	weight       int
	socket       string
}

// proxy leads a site to the programs behind it.
func (b *oldBase) proxy(s *OldSite, backs []back, hints ...string) (state string, note Text) {
	if len(backs) == 0 {
		return left, T("The address behind it could not be read.", "Arkasındaki adres okunamadı.")
	}
	home := 0
	for _, x := range backs {
		h, _, _ := cutPort(x.host)
		if x.socket != "" || atHome(h) {
			home++
		}
	}
	first := backs[0]
	_, port, _ := cutPort(first.host)
	runs := ""
	if b.src.Port != nil && port > 0 {
		runs = b.src.Port(port)
	}
	kind := guess(port, append(hints, runs, first.socket)...)
	words := map[Kind]Text{KindNode: T("a Node.js program", "bir Node.js programı"), KindPython: T("a Python program", "bir Python programı"), KindOther: T("a program", "bir program")}[kind]
	if home == len(backs) && b.src.Port == nil || first.socket != "" {
		// The program stays behind on the old server. Here it gets a place of its own.
		s.Site.Kind, s.Program = kind, words
		return near, T("On the old server "+words.EN+" answered. The site is made for it: upload its files and say how it starts.", "Eski sunucuda "+words.TR+" yanıt veriyordu. Site onun için açılır: dosyalarını yükleyin ve nasıl başladığını yazın.")
	}
	s.Site.Kind = KindProxy
	if home > 0 {
		s.Program = words
	}
	s.Site.Proxy = first.scheme + "://" + first.host + first.path
	state = taken
	if len(backs) > 1 {
		most := 0
		for _, x := range backs {
			most = max(most, x.weight)
		}
		for _, x := range backs {
			w := x.weight
			if most > 10 {
				if w = int(math.Round(float64(w) * 10 / float64(most))); w == 0 && x.weight > 0 {
					w = 1
				}
				state, note = near, T("Weights go up to 10 here. The shares stay about the same.", "Ağırlıklar burada en fazla 10. Paylar aşağı yukarı aynı kalır.")
			}
			if len(s.Site.Targets) == 20 {
				state, note = near, T("Only the first 20 targets are taken over.", "Yalnızca ilk 20 hedef aktarılır.")
				break
			}
			s.Site.Targets = append(s.Site.Targets, x.scheme+"://"+x.host+" "+strconv.Itoa(w))
		}
		s.Site.Proxy = first.scheme + "://" + first.host
		if first.path != "" && first.path != "/" {
			state, note = near, T("With more than one target nothing can stand behind the port.", "Birden çok hedefte porttan sonra bir şey yazılamaz.")
		}
	}
	return state, note
}

func cutPort(host string) (name string, port int, ok bool) {
	i := strings.LastIndexByte(host, ':')
	if i < 0 || strings.HasSuffix(host, "]") {
		return host, 0, false
	}
	n, err := strconv.Atoi(host[i+1:])
	return host[:i], n, err == nil
}

// readBack takes an address such as http://127.0.0.1:3000/app apart.
func readBack(s string) (b back, ok bool) {
	b.weight = 1
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return b, false
	}
	if b.scheme = map[string]string{"http": "http", "https": "https", "ws": "http", "wss": "https", "balancer": "balancer"}[strings.ToLower(scheme)]; b.scheme == "" {
		return b, false
	}
	if sock, ok := strings.CutPrefix(rest, "unix:"); ok {
		b.socket, _, _ = strings.Cut(sock, ":")
		return b, true
	}
	host, tail, found := strings.Cut(rest, "/")
	if b.host = host; found {
		b.path = "/" + tail
	}
	if b.scheme == "balancer" {
		return b, b.host != ""
	}
	_, err := Target("proxy", b.scheme+"://"+b.host+b.path)
	return b, err == nil
}

// Rules beyond those of a site itself

// only stops everybody but some addresses, for places that are named by a pattern. ok is false when a network cannot be
// written as a pattern.
func onlyFrom(m Move, allow []string) (Move, bool) {
	m.Code = 403
	m.If = slices.Clone(m.If)
	for _, a := range allow {
		n, bits, isNet := strings.Cut(a, "/")
		if !isNet {
			m.If = append(m.If, Cond{What: "address", Is: "same", Text: n, Not: true})
			continue
		}
		p := strings.Split(n, ".")
		b, _ := strconv.Atoi(bits)
		if len(p) != 4 || b%8 != 0 || b == 0 {
			return m, false
		}
		m.If = append(m.If, Cond{What: "address", Is: "like", Text: "^" + regexp.QuoteMeta(strings.Join(p[:b/8], ".")+"."), Not: true})
	}
	return m, (&Rules{Moves: []Move{m}}).Clean() == nil
}

// done looks at the finished site as the panel will. front: what is no file goes to index.php.
func (s *OldSite) done(t *Taken, front bool) {
	mark := func(note Text) {
		t.Lines = append(t.Lines, Taking{At: 0, Text: "…", State: left, Note: note})
	}
	cut := func(n, most int, note Text) int {
		if n > most {
			mark(note)
		}
		return min(n, most)
	}
	if s.Site.Kind == KindPHP {
		t.Rules.Moves = slices.DeleteFunc(t.Rules.Moves, func(m Move) bool {
			front = front || m.Front()
			return m.Front()
		})
	}
	if len(t.Rules.Moves) > 100 { // long lists of old addresses have a place of their own
		t.Rules.Moves = slices.DeleteFunc(t.Rules.Moves, func(m Move) bool {
			r, ok := m.redirect()
			if ok {
				s.Site.Redirects = append(s.Site.Redirects, r)
			}
			return ok
		})
	}
	t.Rules.Moves = t.Rules.Moves[:cut(len(t.Rules.Moves), 199, T("A site can have at most 200 rules for addresses. The first ones were taken over.", "Bir sitede en fazla 200 adres kuralı olabilir. Baştakiler aktarıldı."))]
	if front && s.Site.Kind == KindPHP && !s.Site.Rules.Follow {
		// nginx does it anyway. Apache and LiteSpeed learn it from a .htaccess file, which this site may not have.
		t.Rules.Moves = append(t.Rules.Moves, Move{Match: "^/", To: "/index.php", If: []Cond{{What: "path", Is: "file", Not: true}, {What: "path", Is: "folder", Not: true}}})
	}
	t.Rules.Headers = t.Rules.Headers[:min(len(t.Rules.Headers), 100)]
	t.Rules.Keep = t.Rules.Keep[:min(len(t.Rules.Keep), 100)]
	s.Site.Redirects = s.Site.Redirects[:cut(len(s.Site.Redirects), 500, T("A site can have at most 500 redirects. The first ones were taken over.", "Bir sitenin en fazla 500 yönlendirmesi olabilir. Baştakiler aktarıldı."))]
	t.Gate = slices.DeleteFunc(t.Gate, func(g GateRule) bool {
		if g.clean() == nil {
			return false
		}
		// Better too few visitors than too many.
		m := Move{Match: "^" + regexp.QuoteMeta(g.Path), Code: 403}
		if g.Do == "block" && len(g.From) == 0 && g.Path != "" && (&Rules{Moves: []Move{m}}).Clean() == nil {
			t.Rules.Moves = append([]Move{m}, t.Rules.Moves...)
		}
		return true
	})
	s.Site.Aliases = s.Site.Aliases[:cut(len(s.Site.Aliases), 100, T("A site can have at most 100 more names.", "Bir sitenin en fazla 100 ek adı olabilir."))]
	if err := s.Site.Take(t); err != nil && s.Why == (Text{}) {
		s.Why = AsError(err).Msg
	}
	if s.Why != (Text{}) {
		return
	}
	if err := s.Try(); err != nil {
		s.Why = AsError(err).Msg
	}
}

// redirect writes a rule that sends a single address on as a simple redirect, when that means the same.
func (m Move) redirect() (r Redirect, ok bool) {
	from := ""
	switch {
	case len(m.If) == 1 && m.Match == "^/" && m.If[0].What == "path" && m.If[0].Is == "same" && !m.If[0].Not:
		from = m.If[0].Text
	case len(m.If) == 0 && strings.HasPrefix(m.Match, "^/") && strings.HasSuffix(m.Match, "$"):
		from = strings.ReplaceAll(m.Match[1:len(m.Match)-1], `\`, "")
		if "^"+regexp.QuoteMeta(from)+"$" != m.Match {
			return r, false
		}
	}
	r = Redirect{From: from, To: m.To, Code: m.Code}
	if from == "" || m.Not || m.Any || m.Off || m.Code != 301 && m.Code != 302 || strings.ContainsAny(m.To, "$%*") || strings.Contains(from, "*") {
		return r, false
	}
	c := Site{ID: 1, Account: "abc", Domain: "a.example", Kind: KindStatic, Redirects: []Redirect{r}}
	return r, c.Clean() == nil
}

// Try checks a site before it has a number, an account and a version.
func (s *OldSite) Try() error {
	c := s.Site
	c.ID, c.Account = 1, "abc"
	c.PHP.Version, c.App.Version = cmp.Or(c.PHP.Version, "8.4"), "22"
	c.Aliases, c.Redirects, c.Targets = slices.Clone(c.Aliases), slices.Clone(c.Redirects), slices.Clone(c.Targets)
	return c.Clean()
}
