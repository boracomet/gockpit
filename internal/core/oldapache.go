package core

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// stanza is one line of the settings of Apache, or a block with what stands in it.
type stanza struct {
	at   int
	text string
	w    []string
	kids []stanza
	open bool
}

func (d stanza) name() string { return strings.ToLower(d.w[0]) }

type oldApacheReader struct {
	oldBase
	base    string // where names of files without a / in front begin
	cache   map[string][]stanza
	vars    map[string]string
	all     []stanza // what stands outside of every site
	servers []*oldServer
	main    bool   // the main file was there, so what it does not say is not so
	php     bool   // Apache runs PHP for every site
	version string // … in this version
}

// oldApache reads the settings of Apache, beginning with these files.
func oldApache(src *Source, main []string, base string) *Old {
	r := &oldApacheReader{oldBase: oldBase{src: src, out: &Old{Files: []string{}}}, base: base, cache: map[string][]stanza{}, vars: map[string]string{"APACHE_LOG_DIR": "/var/log/apache2"}}
	for _, f := range main {
		if n := path.Base(f); n == "apache2.conf" || n == "httpd.conf" {
			r.main = true
		}
		if l, ok := r.load(f); ok {
			r.collect(r.expand(l, 0, []string{f}))
		}
	}
	if len(r.servers) == 0 {
		r.alone()
	}
	for _, g := range r.groups(r.servers) {
		r.site(g)
	}
	return r.out
}

func (r *oldApacheReader) load(name string) ([]stanza, bool) {
	if l, ok := r.cache[name]; ok {
		return l, true
	}
	text, ok := r.src.Read(name)
	if !ok {
		return nil, false
	}
	raw := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text[:min(len(text), maxOldFile)], "\ufeff"), "\r", ""), "\n")
	i := 0
	out := []stanza{}
	for i < len(raw) { // a closing line too many ends a block that never began
		out = append(out, stanzas(raw, &i, r.file(name)*fileStep, 0)...)
	}
	r.cache[name] = out
	return out, true
}

// stanzas reads lines until the block ends.
func stanzas(raw []string, i *int, from, depth int) (out []stanza) {
	for ; *i < len(raw); *i++ {
		at, l := from+*i+1, strings.TrimSpace(raw[*i])
		if strings.HasSuffix(l, `\`) && !strings.HasPrefix(l, "#") {
			var b strings.Builder
			for strings.HasSuffix(l, `\`) && *i+1 < len(raw) && b.Len() < 100_000 {
				b.WriteString(strings.TrimSuffix(l, `\`) + " ")
				*i++
				l = strings.TrimSpace(raw[*i])
			}
			l = strings.TrimSpace(b.String() + strings.TrimSuffix(l, `\`))
		}
		switch {
		case l == "" || l[0] == '#':
		case strings.HasPrefix(l, "</"):
			*i++
			return out
		case l[0] == '<':
			l = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(l[1:]), ">"))
			d := stanza{at: at, text: l, open: true}
			if depth < 10 {
				*i++
				d.kids = stanzas(raw, i, from, depth+1)
				*i--
			}
			out = append(out, d)
		default:
			out = append(out, stanza{at: at, text: l})
		}
	}
	return out
}

var apacheName = regexp.MustCompile(`\$\{([A-Za-z0-9_.-]{1,100})\}`)

func (r *oldApacheReader) fill(s string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	s = apacheName.ReplaceAllStringFunc(s, func(v string) string {
		if to, ok := r.vars[v[2:len(v)-1]]; ok {
			return to
		}
		return v
	})
	return s[:min(len(s), 100_000)]
}

// expand follows includes, puts in the values of names and leaves out what is meant for other servers.
func (r *oldApacheReader) expand(list []stanza, depth int, stack []string) (out []stanza) {
	for _, d := range list {
		if !r.spend(1) {
			return out
		}
		d.text = r.fill(d.text)
		d.w = words(d.text)
		if len(d.w) == 0 {
			continue
		}
		arg := ""
		if len(d.w) > 1 {
			arg = d.w[1]
		}
		switch name := d.name(); {
		case d.open && name == "ifmodule":
			if !strings.HasPrefix(arg, "!") {
				out = append(out, r.expand(d.kids, depth, stack)...)
			}
		case d.open && name == "ifdefine":
			n, not := strings.CutPrefix(arg, "!")
			if _, ok := r.vars[n]; ok != not {
				out = append(out, r.expand(d.kids, depth, stack)...)
			}
		case d.open && name == "ifversion":
			if newer(d.w[1:]) {
				out = append(out, r.expand(d.kids, depth, stack)...)
			}
		case d.open && name == "macro":
			r.loose(d.at, "<"+d.text+">", T("Templates for sites are not read.", "Site şablonları okunmaz."))
		case d.open:
			d.kids = r.expand(d.kids, depth, stack)
			out = append(out, d)
		case name == "define":
			if arg != "" && len(r.vars) < 1000 {
				v := ""
				if len(d.w) > 2 {
					v = d.w[2]
				}
				r.vars[arg] = v[:min(len(v), 2000)]
			}
		case name == "undefine":
			delete(r.vars, arg)
		case name == "include" || name == "includeoptional":
			out = append(out, r.include(d, arg, depth, stack)...)
		default:
			out = append(out, d)
		}
	}
	return out
}

func (r *oldApacheReader) include(d stanza, arg string, depth int, stack []string) (out []stanza) {
	if arg == "" {
		return nil
	}
	full := arg
	if !strings.HasPrefix(arg, "/") && r.base != "" {
		full = r.base + "/" + arg
	}
	names := r.src.List(full)
	if len(names) == 0 && !strings.ContainsAny(arg, "*?[") {
		names = r.src.List(strings.TrimSuffix(full, "/") + "/*")
	}
	if len(names) == 0 && !strings.ContainsAny(arg, "*?[") && d.name() == "include" {
		return []stanza{d}
	}
	for _, n := range names {
		if depth >= maxOldDepth || slices.Contains(stack, n) {
			continue
		}
		if l, ok := r.load(n); ok {
			out = append(out, r.expand(l, depth+1, append(slices.Clone(stack), n))...)
		}
	}
	return out
}

// newer answers <IfVersion>. Everything Apache has been for ten years is 2.4.
func newer(a []string) bool {
	op, v := "=", ""
	switch len(a) {
	case 1:
		v = a[0]
	case 2:
		op, v = a[0], a[1]
	default:
		return false
	}
	not := strings.HasPrefix(op, "!")
	op = strings.TrimPrefix(op, "!")
	p := strings.Split(v+".0.0", ".")
	x, _ := strconv.Atoi(p[0])
	y, _ := strconv.Atoi(p[1])
	z, _ := strconv.Atoi(p[2])
	c := cmp.Compare(2*1000+4, min(x, 99)*1000+min(y, 99))
	if c == 0 && z > 0 {
		c = cmp.Compare(60, z)
	}
	ok := false
	switch op {
	case "=", "==":
		ok = c == 0
	case ">":
		ok = c > 0 || c == 0 && z == 0 && len(strings.Split(v, ".")) == 3
	case ">=":
		ok = c >= 0
	case "<":
		ok = c < 0
	case "<=":
		ok = c <= 0
	}
	return ok != not
}

func (r *oldApacheReader) collect(list []stanza) {
	for _, d := range list {
		switch name := d.name(); {
		case d.open && name == "virtualhost":
			if len(r.servers) < maxOldSites {
				r.servers = append(r.servers, r.server(d))
			}
		case name == "use":
			r.loose(d.at, d.text, T("Templates for sites are not read.", "Site şablonları okunmaz."))
		case name == "include":
			r.loose(d.at, d.text, T("This file was not given, so nobody knows what stands in it.", "Bu dosya verilmedi, içinde ne yazdığı bilinmiyor."))
		default:
			r.all = append(r.all, d)
			r.global(d)
		}
	}
}

// global finds out whether Apache runs PHP for all sites.
func (r *oldApacheReader) global(d stanza) {
	if d.open && !strings.HasPrefix(d.name(), "files") {
		return
	}
	for _, k := range d.kids {
		r.global(k)
	}
	switch d.name() {
	case "loadmodule", "sethandler", "addhandler", "addtype":
		if s := strings.ToLower(d.text); strings.Contains(s, "libphp") || d.name() != "loadmodule" && strings.Contains(s, "php") {
			r.php = true
			r.version = cmp.Or(phpIn(s), r.version)
		}
	}
}

// alone takes the settings of the server itself for a site when there is no VirtualHost at all.
func (r *oldApacheReader) alone() {
	d := stanza{open: true, w: []string{"VirtualHost", "*:80"}, text: "VirtualHost *:80"}
	var rest []stanza
	for _, k := range r.all {
		if slices.Contains([]string{"loadmodule", "listen", "user", "group", "serverroot", "serveradmin", "servertokens"}, k.name()) {
			rest = append(rest, k)
			continue
		}
		if d.at == 0 && k.name() == "servername" {
			d.at = k.at
		}
		d.kids = append(d.kids, k)
	}
	if s := r.server(d); d.at > 0 && len(s.names) > 0 {
		r.servers, r.all = []*oldServer{s}, rest
	}
}

func (r *oldApacheReader) server(d stanza) *oldServer {
	s := &oldServer{at: d.at, d: d}
	var names []string
	for _, k := range d.kids {
		if len(k.w) < 2 {
			continue
		}
		switch k.name() {
		case "servername":
			n := k.w[1]
			if _, rest, ok := strings.Cut(n, "://"); ok {
				n = rest
			}
			names = append([]string{n}, names...)
		case "serveralias":
			names = append(names, k.w[1:]...)
		case "sslengine":
			s.ssl = s.ssl || strings.EqualFold(k.w[1], "on")
		}
	}
	for _, a := range d.w[1:] {
		if _, port, ok := cutPort(a); ok && port == 443 {
			s.ssl = true
		} else if ok && port != 80 {
			s.port = strconv.Itoa(port)
		}
	}
	s.plain = !s.ssl
	s.names, s.odd = oldNames(names)
	s.to = r.only(s)
	return s
}

// everything tells whether a pattern of Apache fits every address.
func everything(p string) bool {
	return slices.Contains([]string{"^", "^/", "/", ".*", "(.*)", "^(.*)$", "^(.*)", "^.*$", "^/(.*)$", "^/(.*)", "^/?(.*)$", "^/?(.*)", "^/.*$", "^/?.*$", "^.*"}, p)
}

// only finds out whether a VirtualHost sends everybody on. What else stands in it is never reached then.
func (r *oldApacheReader) only(s *oldServer) *oldTo {
	on, asks := false, true
	var hosts []string // the names the next rule is for, nil = all
	or := false
	for _, k := range s.d.kids {
		a := k.w[1:]
		switch name := k.name(); name {
		case "rewriteengine":
			on = len(a) > 0 && strings.EqualFold(a[0], "on")
		case "rewritecond":
			if len(a) < 2 {
				asks = false
				continue
			}
			host := strings.TrimPrefix(a[1], "=")
			switch strings.ToUpper(a[0]) {
			case "%{HTTPS}":
				asks = asks && !s.ssl && (strings.EqualFold(host, "off") || strings.EqualFold(host, "!on") || strings.EqualFold(host, "!=on"))
			case "%{SERVER_PORT}":
				asks = asks && !s.ssl && (strings.Contains(host, "80") || strings.HasPrefix(host, "!") && strings.Contains(host, "443"))
			case "%{SERVER_NAME}", "%{HTTP_HOST}":
				asks = asks && (hosts == nil || or)
				hosts = append(hosts, strings.ToLower(strings.Trim(strings.ReplaceAll(host, `\`, ""), "^$")))
			case "%{REQUEST_URI}":
				asks = asks && strings.Contains(host, "well-known")
			default:
				asks = false
			}
			or = slices.ContainsFunc(flags(a[2:]), func(f string) bool { return strings.EqualFold(f, "OR") || strings.EqualFold(f, "ornext") })
		case "rewriterule":
			all := hosts == nil || !slices.ContainsFunc(s.names, func(n string) bool { return !slices.Contains(hosts, n) })
			fits := asks && all && on && len(a) > 2 && everything(a[0])
			asks, hosts, or = true, nil, false
			if !fits {
				if len(a) > 1 && a[1] == "-" {
					continue
				}
				return nil
			}
			code := 0
			for _, f := range flags(a[2:]) {
				if n, v, _ := strings.Cut(f, "="); strings.EqualFold(n, "R") || strings.EqualFold(n, "redirect") {
					code, _ = strconv.Atoi(cmp.Or(map[string]string{"permanent": "301", "temp": "302", "seeother": "303", "": "302"}[strings.ToLower(v)], v))
				}
			}
			return readTo(code, a[1])
		case "redirect", "redirectpermanent", "redirecttemp", "redirectmatch":
			code := map[string]int{"redirectpermanent": 301}[name]
			if len(a) == 3 {
				code, _ = strconv.Atoi(cmp.Or(map[string]string{"permanent": "301", "temp": "302", "seeother": "303"}[strings.ToLower(a[0])], a[0]))
				a = a[1:]
			}
			if len(a) != 2 || name != "redirectmatch" && a[0] != "/" || name == "redirectmatch" && !everything(a[0]) {
				if len(a) == 2 && name != "redirectmatch" && a[0] != "/" {
					continue // a single address, the site itself follows
				}
				return nil
			}
			t := readTo(cmp.Or(code, 302), a[1])
			if t != nil && name != "redirectmatch" {
				t.rest = true
			}
			return t
		}
	}
	return nil
}

// oldHost goes through one VirtualHost.
type oldHost struct {
	r       *oldApacheReader
	n       *reader
	s       *OldSite
	own     map[int]bool
	root    string
	pass    []back // what answers at /
	passAt  int
	php     bool
	front   bool // what is no file goes to index.php
	follow  int  // length of the folder that decided about .htaccess files
	conds   []stanza
	proxies map[string][]stanza
}

func (r *oldApacheReader) site(g *oldGroup) {
	n := &reader{text: map[int]string{}, seen: map[int]int{}, stack: []scope{{}}, server: true}
	s := r.begin("apache", g)
	h := &oldHost{r: r, n: n, s: &s, own: map[int]bool{}, follow: -1, proxies: map[string][]stanza{}}
	if g.main.to != nil {
		h.lead(oldLead{g.main, taken, T("Becomes a redirect of the whole site.", "Bütün sitenin yönlendirmesi olur.")})
	} else {
		h.walk(g)
	}
	for _, x := range g.others {
		h.twin(g, x)
	}
	for _, x := range g.lead {
		h.lead(x)
	}
	n.finish()
	s.Site.ForceHTTPS = g.https || n.t.HTTPS
	n.t.HTTPS = false
	r.place(&s, h.root)
	s.done(&n.t, h.front)
	s.Lines = r.lines(n.t.Lines, h.own)
	r.out.Sites = append(r.out.Sites, s)
}

func (h *oldHost) say(d stanza, state string, note Text) {
	text := d.text
	if d.open {
		text = "<" + text + ">"
	}
	h.n.text[d.at] = text[:min(len(text), 1000)]
	h.n.say(d.at, state, note)
}

func (h *oldHost) lead(x oldLead) {
	for _, k := range x.s.d.kids {
		switch name := k.name(); name {
		case "redirect", "redirectpermanent", "redirecttemp", "redirectmatch", "rewriterule", "rewritecond":
			h.say(k, x.state, x.note)
		default:
			h.say(k, already, T("Nobody gets this far: everybody is sent on.", "Buraya kimse ulaşmaz: herkes yönlendirilir."))
		}
	}
}

func (h *oldHost) twin(g *oldGroup, x *oldServer) {
	sign := func(s *oldServer) string {
		var b strings.Builder
		var write func([]stanza)
		write = func(list []stanza) {
			for _, k := range list {
				if n := k.name(); strings.HasPrefix(n, "ssl") || slices.Contains([]string{"servername", "serveralias", "serveradmin", "errorlog", "customlog", "loglevel"}, n) {
					continue
				}
				b.WriteString(strings.Join(k.w, " ") + "{")
				write(k.kids)
				b.WriteString("}")
			}
		}
		write(s.d.kids)
		return b.String()
	}
	if sign(x) == sign(g.main) {
		h.say(x.d, already, T("Says the same as the other block of this site.", "Bu sitenin diğer bloğuyla aynı şeyi söylüyor."))
		return
	}
	h.say(x.d, left, T("This name has two blocks that differ. The one with encryption is taken over, not this one.", "Bu adın birbirinden farklı iki bloğu var. Şifreli olanı aktarılır, bu değil."))
}

// Lines outside of every site that all of them follow.
var apacheInherits = []string{"header", "errordocument", "expiresactive", "expiresbytype", "expiresdefault", "adddefaultcharset", "directoryindex", "php_value", "php_flag", "php_admin_value", "php_admin_flag"}

// Lines the panel takes care of itself.
var apacheKnown = []string{"serveradmin", "errorlog", "customlog", "transferlog", "loglevel", "logformat", "sslengine", "protocols", "keepalive", "keepalivetimeout", "maxkeepaliverequests", "serversignature", "servertokens", "hostnamelookups", "usecanonicalname", "timeout", "limitrequestbody", "limitrequestline", "limitrequestfieldsize",
	"suexecusergroup", "assignuserid", "proxypassreverse", "proxypassreversecookiedomain", "proxypassreversecookiepath", "proxypreservehost", "proxyrequests", "proxytimeout", "proxyvia", "proxyaddheaders", "proxyiobuffersize", "proxyerroroverride", "enablesendfile", "enablemmap", "acceptpathinfo", "traceenable", "directoryslash", "wsgidaemonprocess", "wsgiprocessgroup", "wsgiapplicationgroup", "wsgipassauthorization", "contentdigest", "forensiclog", "modpagespeed", "allowencodedslashes", "http2push", "h2push"}

func (h *oldHost) walk(g *oldGroup) {
	kids := g.main.d.kids
	for _, k := range kids {
		if len(k.w) > 1 && k.name() == "documentroot" {
			h.root = strings.TrimSuffix(k.w[1], "/")
			if !strings.HasPrefix(h.root, "/") {
				h.root = path.Join(cmp.Or(h.r.base, "/"), h.root)
			}
			h.root = path.Clean(h.root)
		}
	}
	h.php = h.phpIn(kids) || h.r.php
	if h.s.Site.PHP.Version == "" && h.r.php {
		h.s.Site.PHP.Version = h.r.version
	}
	for _, d := range append(slices.Clone(h.r.all), kids...) {
		if d.open && d.name() == "proxy" && len(d.w) > 1 {
			h.proxies[strings.ToLower(strings.TrimSuffix(d.w[1], "/"))] = d.kids
		}
	}
	guess := false
	if !h.php && !h.r.main && h.root != "" {
		// Only a part of the settings was given. Nearly every site on an Apache is one of PHP.
		h.php, guess = true, true
	}
	if h.php {
		h.s.Site.Kind = KindPHP
		if has := h.r.src.Has; has != nil && h.root != "" && h.s.Site.PHP.Version == h.r.version && !h.phpIn(kids) && has(h.root+"/index.html") && !has(h.root+"/index.php") {
			h.s.Site.Kind, h.s.Site.PHP.Version = KindStatic, ""
		}
	}

	// What stands around the block, then the block, then the folders in it: that is the order in which Apache reads.
	var folders, all []stanza
	for _, d := range h.r.all {
		if slices.Contains(apacheInherits, d.name()) {
			all = append(all, d)
		}
		if d.open && d.name() == "directory" && len(d.w) > 1 {
			if dir := path.Clean(d.w[1]); h.root != "" && (dir == h.root || strings.HasPrefix(dir, h.root+"/")) {
				folders = append(folders, d)
			} else if h.root != "" && (dir == "/" || strings.HasPrefix(h.root+"/", dir+"/")) {
				h.around(d, dir)
			}
		}
	}
	for _, d := range kids {
		if d.open && (d.name() == "directory" || strings.HasPrefix(d.name(), "files")) {
			folders = append(folders, d)
		} else {
			all = append(all, d)
		}
	}
	h.block(all, "", g)
	h.flush()
	for _, d := range folders {
		h.section(d, g)
	}
	h.n.access(&h.n.stack[0])
	h.doors(kids, "", "")
	if guess && len(h.pass) == 0 {
		h.say(g.main.d, near, T("PHP is not mentioned here, but nearly every site on Apache uses it. The newest one on this server is used.", "Burada PHP'den söz edilmiyor, ama Apache'deki hemen her site onu kullanır. Bu sunucudaki en yenisi kullanılır."))
	} else if h.s.Site.Kind == KindPHP && h.s.Site.PHP.Version == "" && len(h.pass) == 0 {
		h.say(g.main.d, near, T("The version of PHP does not stand here. The newest one on this server is used.", "PHP sürümü burada yazmıyor. Bu sunucudaki en yenisi kullanılır."))
	} else if !g.main.ssl && !g.https {
		h.say(g.main.d, near, T("The site was not encrypted. It stays open that way and gets a certificate besides. “Always encrypted” is a switch under Security.", "Site şifreli değildi. Öyle de açık kalır, yanında sertifika alır. “Her zaman şifreli” seçeneği Güvenlik sayfasındadır."))
	}
	if g.main.port != "" {
		h.say(g.main.d, near, Tf("The site answered on port %s. Here it answers on the usual ones, so nobody has to write a number.", "Site %s numaralı porttan yanıt veriyordu. Burada olağan portlardan yanıt verir, numara yazmak gerekmez.", g.main.port))
	}
	if len(h.pass) > 0 {
		h.n.t.Size, h.s.Site.PHP = PHP{}, PHP{}
		state, note := h.r.proxy(h.s, h.pass, h.s.Site.Domain, h.root, h.s.At)
		h.n.say(h.passAt, state, note)
	}
	if h.follow < 0 { // Apache does not read them unless it is told to. Without the main file nobody knows.
		h.s.Site.Rules.Follow = !h.r.main
	}
	h.s.Site.Rules.Follow = h.s.Site.Rules.Follow && (h.s.Site.Kind == KindPHP || h.s.Site.Kind == KindStatic)
	if h.r.main && h.s.Site.Kind == KindPHP && !h.s.Site.Rules.Follow && !h.front && !slices.ContainsFunc(h.n.t.Rules.Moves, func(m Move) bool { return m.Code == 0 }) {
		// Nothing led to index.php, so what is no file was “not found”. /index.php/page is one: PHP reads the rest itself.
		h.n.t.Rules.Moves = append(h.n.t.Rules.Moves, Move{Match: "^/", Code: 404, If: []Cond{{What: "path", Is: "file", Not: true}, {What: "path", Is: "folder", Not: true}, {What: "path", Is: "like", Text: `\.php/`, Not: true}}})
	}
}

// phpIn tells whether a site has PHP of its own, and in which version.
func (h *oldHost) phpIn(list []stanza) (found bool) {
	for _, k := range list {
		s := strings.ToLower(k.text)
		switch k.name() {
		case "sethandler", "addhandler", "addtype", "fcgidwrapper", "fcgiwrapper", "proxypassmatch", "action":
			if strings.Contains(s, "php") || strings.Contains(s, "fcgi://") && k.name() != "addtype" {
				found = true
				h.s.Site.PHP.Version = cmp.Or(h.s.Site.PHP.Version, phpIn(s))
			}
		case "php_value", "php_flag", "php_admin_value", "php_admin_flag":
			found = true
		}
		found = h.phpIn(k.kids) || found
	}
	return found
}

// around reads what the whole server says about the folder a site lies in.
func (h *oldHost) around(d stanza, dir string) {
	for _, k := range d.kids {
		if k.name() == "allowoverride" {
			h.override(k, dir)
		}
	}
}

// override decides whether .htaccess files count. The deepest folder has the last word.
func (h *oldHost) override(k stanza, dir string) {
	if len(k.w) < 2 || len(dir) < h.follow {
		return
	}
	h.follow = len(dir)
	h.s.Site.Rules.Follow = !strings.EqualFold(k.w[1], "none")
}

// block goes through lines that count for one path of the site, "" for all of it.
func (h *oldHost) block(list []stanza, at string, g *oldGroup) {
	for _, k := range list {
		h.line(k, at, g)
	}
}

func (h *oldHost) flush() {
	for _, c := range h.conds {
		h.pour(c)
	}
	h.conds = nil
}

// pour gives a line to the reader for .htaccess files.
func (h *oldHost) pour(k stanza) {
	h.n.text[k.at] = k.text[:min(len(k.text), 1000)]
	h.n.line(k.at, k.text)
}

func (h *oldHost) line(k stanza, at string, g *oldGroup) {
	if len(h.n.t.Lines) > 20_000 {
		return
	}
	a := k.w[1:]
	name := k.name()
	if name == "rewritecond" {
		h.conds = append(h.conds, k)
		return
	}
	if name == "rewriterule" {
		h.rule(k, a, at)
		return
	}
	h.flush()
	if k.open {
		h.section(k, g)
		return
	}
	switch {
	case strings.HasPrefix(name, "sslcertificatefile") && len(a) > 0:
		h.s.Cert = a[0]
		h.say(k, near, T("A new certificate is fetched. The old one stays where it is.", "Yeni bir sertifika alınır. Eskisi yerinde kalır."))
	case strings.HasPrefix(name, "ssl"), slices.Contains(apacheKnown, name):
		h.say(k, already, noteAlready)
	case name == "servername" || name == "serveralias":
		if odd := slices.DeleteFunc(slices.Clone(g.main.odd), func(o string) bool { return !strings.Contains(strings.ToLower(k.text), o) }); len(odd) > 0 {
			h.say(k, near, Tf("%s cannot be a name of a site here.", "%s burada bir sitenin adı olamaz.", strings.Join(odd, ", ")))
		} else {
			h.say(k, already, noteAlready)
		}
	case name == "documentroot":
		h.say(k, taken, T("The files belong here. The folder has a new place below the customer.", "Dosyalar buraya gelir. Klasörün yeni yeri müşterinin altındadır."))
	case name == "include":
		h.say(k, left, T("This file was not given, so nobody knows what stands in it.", "Bu dosya verilmedi, içinde ne yazdığı bilinmiyor."))
	case name == "allowoverride" && len(a) > 0:
		if strings.EqualFold(a[0], "none") {
			h.say(k, taken, T("Files called .htaccess are not read, as before.", ".htaccess dosyaları eskisi gibi okunmaz."))
		} else if strings.EqualFold(a[0], "all") {
			h.say(k, taken, T("Files called .htaccess count, as before.", ".htaccess dosyaları eskisi gibi geçerlidir."))
		} else {
			h.say(k, near, T("Files called .htaccess count here with everything in them.", ".htaccess dosyaları burada bütün içeriğiyle geçerlidir."))
		}
	case name == "alias" && len(a) == 2:
		state, note := h.r.beside(h.s, a[0], a[1], h.root)
		h.say(k, state, note)
	case strings.HasPrefix(name, "auth"):
		h.say(k, already, Text{}) // doors says more about it
	case name == "require" && len(a) > 0 && slices.Contains([]string{"valid-user", "user", "group"}, strings.ToLower(a[0])):
		h.say(k, already, Text{})
	case name == "satisfy" && len(a) > 0 && strings.EqualFold(a[0], "any"):
		h.say(k, near, T("One of address and password was enough. Here both are asked for.", "Adres ya da paroladan biri yetiyordu. Burada ikisi de istenir."))
	case name == "proxypass" || name == "proxypassmatch":
		h.proxy(k, name, a, at)
	case name == "sethandler" || name == "addhandler" || name == "addtype" || name == "fcgidwrapper" || name == "action":
		if s := strings.ToLower(k.text); strings.Contains(s, "php") {
			switch v := phpIn(s); {
			case v == "" && h.s.Site.PHP.Version == "":
				h.say(k, near, T("The version of PHP does not stand here. The newest one on this server is used.", "PHP sürümü burada yazmıyor. Bu sunucudaki en yenisi kullanılır."))
			case v != "" && v != h.s.Site.PHP.Version && h.s.Site.PHP.Version != "":
				h.say(k, near, Tf("The whole site runs on PHP %s here.", "Burada bütün site PHP %s ile çalışır.", h.s.Site.PHP.Version))
			default:
				h.say(k, taken, Tf("Runs on PHP %s.", "PHP %s ile çalışır.", h.s.Site.PHP.Version))
			}
			return
		}
		h.pour(k)
	case strings.HasPrefix(name, "php_") && len(a) > 0 && slices.Contains([]string{"open_basedir", "sendmail_path", "session.save_path", "upload_tmp_dir", "error_log", "log_errors", "doc_root"}, strings.ToLower(a[0])):
		h.say(k, already, noteAlready)
	case name == "requestheader":
		h.say(k, already, T("Programs learn anyway how the visitor came.", "Programlar ziyaretçinin nasıl geldiğini zaten öğrenir."))
	case name == "wsgiscriptalias" && len(a) > 1:
		if a[0] != "/" {
			h.say(k, left, T("A second program below one address needs a site of its own here, for instance api.example.com.", "Tek bir adresin altındaki ikinci program burada ayrı bir site ister, örneğin api.ornek.com."))
			return
		}
		h.program(KindPython, T("a Python program", "bir Python programı"))
		h.say(k, near, T("The site is made for a Python program that speaks HTTP. Upload its files and say how it starts, for instance with gunicorn.", "Site, HTTP konuşan bir Python programı için açılır. Dosyalarını yükleyin ve nasıl başladığını yazın, örneğin gunicorn ile."))
	case strings.HasPrefix(name, "passenger"):
		if h.s.Site.Kind == KindPHP || h.s.Site.Kind == KindStatic {
			kind := guess(0, k.text, h.root)
			h.program(kind, T("a program", "bir program"))
		}
		h.say(k, near, T("The site is made for the program. Say how it starts on the page of the site.", "Site bu program için açılır. Nasıl başladığını sitenin sayfasında yazın."))
	case name == "fallbackresource" && len(a) > 0:
		if h.php && a[0] == "/index.php" && at == "" {
			h.front = true
			h.say(k, already, T("What is no file goes to index.php anyway.", "Dosya olmayan her adres zaten index.php'ye gider."))
			return
		}
		m := Move{Match: "^" + regexp.QuoteMeta(at) + "/", To: a[0], If: []Cond{{What: "path", Is: "file", Not: true}, {What: "path", Is: "folder", Not: true}}}
		if err := (&Rules{Moves: []Move{m}}).Clean(); err != nil || !strings.HasPrefix(a[0], "/") {
			h.say(k, left, noteLeft)
			return
		}
		h.n.t.Rules.Moves = append(h.n.t.Rules.Moves, m)
		h.say(k, taken, Text{})
	default:
		h.pour(k)
	}
}

func (h *oldHost) program(k Kind, what Text) {
	h.s.Site.Kind, h.s.Program, h.s.Site.PHP = k, what, PHP{}
	h.php = false
}

// rule looks for rules that lead to a program before the ordinary reader gets them.
func (h *oldHost) rule(k stanza, a []string, at string) {
	conds := h.conds
	proxied := len(a) > 2 && slices.ContainsFunc(flags(a[2:]), func(f string) bool { return strings.EqualFold(f, "P") || strings.EqualFold(f, "proxy") })
	if !proxied || at != "" {
		h.flush()
		// Here the path begins with /, in a .htaccess file it does not. So http://example.com$1 is a whole address.
		if len(a) > 1 && at == "" && slices.Contains([]string{"^(.*)$", "^(.*)", "(.*)", "^(/.*)$", "^(/.*)"}, a[0]) {
			if host, ok := strings.CutSuffix(a[1], "$1"); ok && urlStart.MatchString(host) && strings.Count(host, "/") == 2 {
				h.say(k, taken, Text{})
				h.n.line(k.at, strings.Replace(k.text, a[1], host+"%{REQUEST_URI}", 1))
				return
			}
		}
		h.pour(k)
		return
	}
	h.conds = nil
	mark := func(state string, note Text) {
		for _, c := range conds {
			h.say(c, state, note)
		}
		h.say(k, state, note)
	}
	b, ok := readBack(strings.TrimSuffix(strings.TrimSuffix(a[1], "$1"), "%{REQUEST_URI}"))
	upgrade := slices.ContainsFunc(conds, func(c stanza) bool { return strings.Contains(strings.ToLower(c.text), "upgrade") })
	switch {
	case ok && upgrade || strings.HasPrefix(a[1], "ws"):
		mark(already, T("Lasting connections (WebSocket) get through anyway.", "Sürekli bağlantılar (WebSocket) zaten geçer."))
	case ok && everything(a[0]) && len(conds) == 0:
		b.path = strings.TrimSuffix(b.path, "/")
		h.pass, h.passAt = h.backs(b), k.at
		mark(taken, Text{})
	case ok && everything(a[0]) && !slices.ContainsFunc(conds, func(c stanza) bool { return !strings.Contains(c.text, "!-") }):
		b.path = strings.TrimSuffix(b.path, "/")
		h.pass, h.passAt = h.backs(b), k.at
		mark(near, T("The program is asked for every address, for files too.", "Her adres için program çağrılır, dosyalar için de."))
	default:
		mark(left, T("A second program below one address needs a site of its own here, for instance api.example.com.", "Tek bir adresin altındaki ikinci program burada ayrı bir site ister, örneğin api.ornek.com."))
	}
}

func (h *oldHost) proxy(k stanza, name string, a []string, at string) {
	if at != "" && len(a) > 0 && strings.Contains(a[0], "://") { // inside of <Location>
		a = append([]string{at}, a...)
	}
	if len(a) < 2 {
		h.say(k, left, noteLeft)
		return
	}
	from, to := a[0], a[1]
	if strings.Contains(to, "fcgi://") || strings.HasPrefix(to, "unix:") && strings.Contains(to, "php") {
		if v := h.s.Site.PHP.Version; v != "" {
			h.say(k, taken, Tf("Runs on PHP %s.", "PHP %s ile çalışır.", v))
		} else {
			h.say(k, near, T("The version of PHP does not stand here. The newest one on this server is used.", "PHP sürümü burada yazmıyor. Bu sunucudaki en yenisi kullanılır."))
		}
		return
	}
	if to == "!" {
		if strings.Contains(from, "well-known") {
			h.say(k, already, noteAlready)
		} else {
			h.say(k, left, T("Here the program itself hands out its files.", "Burada dosyaları programın kendisi verir."))
		}
		return
	}
	if sock, rest, ok := strings.Cut(to, "|"); ok && strings.HasPrefix(sock, "unix:") {
		scheme, _, _ := strings.Cut(rest, "://")
		to = scheme + "://" + sock
	}
	whole := from == "/" || name == "proxypassmatch" && everything(from)
	if name == "proxypassmatch" {
		to = strings.TrimSuffix(strings.TrimSuffix(to, "$1"), "$0")
	}
	b, ok := readBack(to)
	switch {
	case !ok:
		h.say(k, left, T("A program that is spoken to in this way needs a site of its own here.", "Bu yolla konuşulan bir program burada kendi sitesini ister."))
		if whole {
			h.program(KindOther, T("a program", "bir program"))
			h.say(k, near, T("The site is made for the program. It has to speak HTTP here. Say how it starts on the page of the site.", "Site bu program için açılır. Burada HTTP konuşmalı. Nasıl başladığını sitenin sayfasında yazın."))
		}
	case whole:
		if h.pass != nil {
			h.say(k, left, T("Only one program can answer for the whole site.", "Bütün site için yalnızca bir program yanıt verebilir."))
			return
		}
		b.path = strings.TrimSuffix(b.path, "/")
		h.pass, h.passAt = h.backs(b), k.at
		h.say(k, taken, Text{})
	case strings.HasPrefix(strings.ToLower(to), "ws") && strings.HasPrefix(from, "/") && h.pass != nil && len(h.pass) == 1 && h.pass[0].host == b.host:
		h.say(k, already, T("Lasting connections (WebSocket) get through anyway.", "Sürekli bağlantılar (WebSocket) zaten geçer."))
	default:
		_, err := PlainPath("path", strings.Trim(from, "/"))
		if err != nil || name == "proxypassmatch" || !strings.HasPrefix(from, "/") || b.socket != "" || b.scheme == "balancer" || len(h.s.Site.Nginx) > 20_000 {
			h.say(k, left, T("A second program below one address needs a site of its own here, for instance api.example.com.", "Tek bir adresin altındaki ikinci program burada ayrı bir site ister, örneğin api.ornek.com."))
			return
		}
		// Apache puts what follows the address behind the target, so both need a / at the end or neither.
		if strings.HasSuffix(from, "/") != strings.HasSuffix(b.path, "/") {
			from, b.path = strings.TrimSuffix(from, "/"), strings.TrimSuffix(b.path, "/")
		}
		if b.path == "" {
			b.path = "/"
			from = strings.TrimSuffix(from, "/") + "/"
		}
		h.s.Site.Nginx += "location ^~ " + from + " {\n\tproxy_pass " + b.scheme + "://" + b.host + b.path + ";\n" + oldLane + "}\n"
		h.own[k.at] = true
		h.say(k, near, T("Becomes a line of the web server. You find it on the page of the site, under the settings for administrators.", "Web sunucusunun bir satırı olur. Sitenin sayfasında, yönetici ayarları altında durur."))
	}
}

// backs are the programs behind balancer://name.
func (h *oldHost) backs(b back) []back {
	if b.scheme != "balancer" {
		return []back{b}
	}
	out := []back{}
	for _, k := range h.proxies["balancer://"+strings.ToLower(b.host)] {
		if k.name() != "balancermember" || len(k.w) < 2 || len(out) >= 100 {
			continue
		}
		x, ok := readBack(k.w[1])
		if !ok || x.scheme == "balancer" {
			continue
		}
		for _, f := range k.w[2:] {
			f = strings.ToLower(f)
			if v, ok := strings.CutPrefix(f, "loadfactor="); ok {
				n, _ := strconv.ParseFloat(v, 64)
				x.weight = int(min(max(n, 1), 100_000))
			}
			if f == "status=+h" || f == "status=+d" {
				x.weight = 0
			}
		}
		out = append(out, x)
	}
	return out
}

// section reads a block inside of a site: a folder, an address or some files.
func (h *oldHost) section(d stanza, g *oldGroup) {
	arg, like := "", strings.HasSuffix(d.name(), "match")
	if len(d.w) > 1 {
		arg = d.w[len(d.w)-1]
		like = like || len(d.w) > 2 && d.w[1] == "~"
	}
	keep := *h.n
	back := func() {
		h.flush()
		t, seen, text, moves := h.n.t, h.n.seen, h.n.text, h.n.skips
		*h.n = keep
		h.n.t, h.n.seen, h.n.text, h.n.skips = t, seen, text, moves
	}
	switch name := d.name(); name {
	case "directory", "directorymatch", "location", "locationmatch":
		at := ""
		if strings.HasPrefix(name, "directory") {
			if like {
				if arg = strings.Replace(arg, regexp.QuoteMeta(h.root), "", 1); strings.HasPrefix(arg, "^") && !strings.HasPrefix(arg, "^/") {
					h.whole(d, left, T("Belongs to a folder outside of this site.", "Bu sitenin dışındaki bir klasöre ait."))
					return
				}
			} else {
				dir := path.Clean(arg)
				switch {
				case h.root != "" && strings.HasPrefix(dir, h.root+"/"):
					at = dir[len(h.root):]
				case dir == h.root || dir == "/" || strings.HasPrefix(h.root+"/", dir+"/"):
				default:
					state, note := already, T("Belongs to a folder outside of this site.", "Bu sitenin dışındaki bir klasöre ait.")
					if i := slices.IndexFunc(h.s.Beside, func(f OldFolder) bool { return f.From == dir }); i >= 0 {
						at = "/" + h.s.Beside[i].To
						break
					}
					h.whole(d, state, note)
					return
				}
				for _, k := range d.kids {
					if k.name() == "allowoverride" && at == "" {
						h.override(k, dir)
					}
				}
			}
		} else if !like {
			at = strings.TrimSuffix(path.Clean("/"+strings.TrimPrefix(arg, "/")), "/")
		}
		if like {
			if Pattern("files", arg) != nil {
				h.whole(d, left, noteLeft)
				return
			}
			h.n.stack = []scope{{}, {name: d.w[0], files: arg}}
			h.n.conds, h.n.held, h.n.odd = nil, nil, nil
			h.block(d.kids, "", g)
			h.flush()
			h.n.close()
			h.doors(d.kids, "", arg)
			back()
			return
		}
		h.n.folder, h.n.base, h.n.server, h.n.on = at, at, false, false
		h.n.conds, h.n.held, h.n.odd = nil, nil, nil
		h.n.stack = []scope{{}}
		h.block(d.kids, at, g)
		h.flush()
		for _, c := range h.n.held {
			h.n.say(c, left, T("No rule follows this condition.", "Bu koşuldan sonra bir kural gelmiyor."))
		}
		h.n.access(&h.n.stack[0])
		h.doors(d.kids, at, "")
		back()
	case "files", "filesmatch":
		h.n.text[d.at] = "<" + d.text + ">"
		h.n.open(d.at, d.text)
		files := h.n.top().files
		h.block(d.kids, h.n.folder, g)
		h.flush()
		h.n.close()
		h.doors(d.kids, h.n.folder, files)
	case "proxy", "proxymatch":
		h.whole(d, already, T("Belongs to the program behind the site.", "Sitenin arkasındaki programa ait."))
	case "limit", "limitexcept", "requireany", "requireall", "if":
		h.n.text[d.at] = "<" + d.text + ">"
		h.n.open(d.at, d.text)
		h.block(d.kids, h.n.folder, g)
		h.flush()
		h.n.close()
	default:
		h.whole(d, left, noteLeft)
	}
}

func (h *oldHost) whole(d stanza, state string, note Text) {
	h.say(d, state, note)
	for _, k := range d.kids {
		h.whole(k, state, note)
	}
}

// doors looks for a password in front of a place.
func (h *oldHost) doors(list []stanza, at, files string) {
	var file, group string
	var who []stanza
	var look func([]stanza)
	look = func(l []stanza) {
		for _, k := range l {
			if k.open {
				if n := k.name(); n == "limit" || n == "requireany" || n == "requireall" {
					look(k.kids)
				}
				continue
			}
			if len(k.w) < 2 {
				continue
			}
			switch k.name() {
			case "authuserfile":
				file = k.w[1]
			case "authgroupfile":
				group = k.w[1]
			case "require":
				if slices.Contains([]string{"valid-user", "user", "group"}, strings.ToLower(k.w[1])) {
					who = append(who, k)
				}
			}
		}
	}
	look(list)
	if len(who) == 0 {
		return
	}
	if file != "" && !strings.HasPrefix(file, "/") && h.r.base != "" {
		file = h.r.base + "/" + file
	}
	in, state, note := h.r.door(file)
	some, every := []string{}, false
	for _, k := range who {
		switch strings.ToLower(k.w[1]) {
		case "valid-user":
			every = true
		case "user":
			some = append(some, k.w[2:]...)
		case "group":
			if text, ok := h.r.src.Read(group); ok && group != "" {
				for l := range strings.Lines(text) {
					if n, all, ok := strings.Cut(l, ":"); ok && slices.Contains(k.w[2:], strings.TrimSpace(n)) {
						some = append(some, strings.Fields(all)...)
					}
				}
			}
		}
	}
	if !every {
		in = slices.DeleteFunc(slices.Clone(in), func(l Login) bool { return !slices.Contains(some, l.Name) })
		if len(in) == 0 && state == taken {
			state, note = near, T("None of these people was found in the file with the passwords. This stays closed until you set a password under Security.", "Bu kişilerin hiçbiri parola dosyasında bulunamadı. Güvenlik sayfasında parola belirleyene kadar burası kapalı kalır.")
		}
	}
	if files != "" {
		if at = literal(files); at == "" {
			if m := onlyFile.FindStringSubmatch(files); m != nil {
				at = "/" + strings.ReplaceAll(m[1], `\`, "")
			}
		}
	}
	if files != "" && at == "" || h.s.lock(at, in) != nil {
		m := Move{Match: cmp.Or(files, "^"+regexp.QuoteMeta(at)), Code: 403}
		if (&Rules{Moves: []Move{m}}).Clean() == nil {
			h.n.t.Rules.Moves = append(h.n.t.Rules.Moves, m)
		} else if h.s.Why == (Text{}) {
			h.s.Why = T("A part of this site had a password, and it cannot be closed here.", "Bu sitenin bir bölümü parolalıydı ve burada kapatılamıyor.")
		}
		state, note = near, T("A password can only stand in front of a plain folder. So that nobody gets in without one, these addresses are closed.", "Parola yalnızca düz bir klasörün önüne konabilir. Kimse parolasız girmesin diye bu adresler kapatılır.")
	}
	for _, k := range who {
		h.say(k, state, note)
	}
}

// onlyFile is the pattern <Files name> becomes in the main folder.
var onlyFile = regexp.MustCompile(`^/((?:[A-Za-z0-9_-]|\\\.)+)\$$`)
