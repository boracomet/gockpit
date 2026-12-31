package core

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// oldServer is one server block of nginx or one VirtualHost of Apache.
type oldServer struct {
	at         int
	o          order
	d          stanza
	names, odd []string
	ssl, plain bool
	port       string // when it answers on neither 80 nor 443
	to         *oldTo // it does nothing but send everybody on
}

// oldTo is where a server block sends everybody.
type oldTo struct {
	code   int
	scheme string // "" stays as it is
	host   string // "" is the name the visitor asked for
	path   string
	rest   bool // the address behind the name comes along
}

// oldMap is a map or geo block: one value for each value of another one.
type oldMap struct {
	from    string
	entries [][2]string
	other   string // default
	geo     bool
}

type oldNginxReader struct {
	oldBase
	cache   map[string][]order
	maps    map[string]*oldMap
	ups     map[string][]order
	zones   map[string]float64
	http    []order // what every site inherits
	servers []*oldServer
}

// oldNginx reads the settings of nginx, beginning with these files.
func oldNginx(src *Source, main []string) *Old {
	r := &oldNginxReader{oldBase: oldBase{src: src, out: &Old{Files: []string{}}}, cache: map[string][]order{}, maps: map[string]*oldMap{}, ups: map[string][]order{}, zones: map[string]float64{}}
	for _, f := range main {
		if l, ok := r.load(f); ok {
			r.collect(r.expand(l, 0, []string{f}), 0)
		}
	}
	for _, g := range r.groups(r.servers) {
		r.site(g)
	}
	return r.out
}

// load reads one file and cuts it into its statements.
func (r *oldNginxReader) load(name string) ([]order, bool) {
	if l, ok := r.cache[name]; ok {
		return l, true
	}
	text, ok := r.src.Read(name)
	if !ok {
		return nil, false
	}
	at := r.file(name)*fileStep + 1
	var out []order
	text = strings.TrimPrefix(text[:min(len(text), maxOldFile)], "\ufeff")
	for i := 0; i < len(text); i++ { // a } too many ends a block that never began
		out = append(out, orders(text, &i, &at, 0)...)
	}
	r.cache[name] = out
	return out, true
}

// expand puts the content of other files where they are included.
func (r *oldNginxReader) expand(list []order, depth int, stack []string) []order {
	out := make([]order, 0, len(list))
	for _, o := range list {
		if !r.spend(1) {
			return out
		}
		if o.open {
			o.kids = r.expand(o.kids, depth, stack)
		}
		if o.open || len(o.args) != 2 || !strings.EqualFold(o.args[0], "include") {
			out = append(out, o)
			continue
		}
		names := r.src.List(o.args[1])
		if len(names) == 0 && !strings.ContainsAny(o.args[1], "*?[") {
			out = append(out, o) // stays, so that it is said
		}
		for _, n := range names {
			if n == r.src.Own || depth >= maxOldDepth || slices.Contains(stack, n) {
				continue
			}
			if l, ok := r.load(n); ok {
				out = append(out, r.expand(l, depth+1, append(slices.Clone(stack), n))...)
			}
		}
	}
	return out
}

// Statements that a server block takes from the http block around it.
var nginxInherits = []string{"add_header", "auth_basic", "auth_basic_user_file", "allow", "deny", "root", "index", "error_page", "client_max_body_size", "limit_req", "charset", "autoindex", "expires", "ssl_certificate"}

// Files that come with nginx and say nothing about a site.
var nginxOwnFiles = []string{"mime.types", "fastcgi_params", "fastcgi.conf", "proxy_params", "uwsgi_params", "scgi_params", "fastcgi-php.conf", "options-ssl-nginx.conf", "koi-utf", "win-utf"}

func (r *oldNginxReader) collect(list []order, depth int) {
	for _, o := range list {
		if len(o.args) == 0 {
			continue
		}
		switch name := strings.ToLower(o.args[0]); name {
		case "http":
			if depth < 3 {
				r.collect(o.kids, depth+1)
			}
		case "server":
			if o.open && len(r.servers) < maxOldSites {
				r.servers = append(r.servers, r.server(o))
			}
		case "map", "geo":
			r.table(o)
		case "upstream":
			if len(o.args) == 2 {
				r.ups[strings.ToLower(o.args[1])] = o.kids
			}
		case "limit_req_zone":
			r.zone(o)
		case "stream", "mail":
			r.loose(o.at, name+" { … }", T("This panel only takes over websites.", "Bu panel yalnızca web sitelerini aktarır."))
		case "include":
			if len(o.args) == 2 && !slices.Contains(nginxOwnFiles, path.Base(o.args[1])) {
				r.loose(o.at, strings.Join(o.args, " "), T("This file was not given, so nobody knows what stands in it.", "Bu dosya verilmedi, içinde ne yazdığı bilinmiyor."))
			}
		default:
			if slices.Contains(nginxInherits, name) && len(r.http) < 100 {
				r.http = append(r.http, o)
			}
		}
	}
}

func (r *oldNginxReader) table(o order) {
	a := o.args[1:]
	if len(a) == 0 || len(a) > 2 {
		return
	}
	m := &oldMap{geo: strings.EqualFold(o.args[0], "geo"), from: a[0]}
	if len(a) == 1 {
		m.from = "$remote_addr"
	}
	for _, k := range o.kids {
		switch {
		case len(k.args) == 2 && k.args[0] == "default":
			m.other = k.args[1]
		case len(k.args) == 2 && k.args[0] != "include":
			m.entries = append(m.entries, [2]string{k.args[0], k.args[1]})
		}
	}
	r.maps[strings.Trim(a[len(a)-1], "${}")] = m
}

func (r *oldNginxReader) zone(o order) {
	name, rate := "", 0.0
	for _, a := range o.args[1:] {
		if v, ok := strings.CutPrefix(a, "zone="); ok {
			name, _, _ = strings.Cut(v, ":")
		}
		if v, ok := strings.CutPrefix(a, "rate="); ok {
			by := 1.0
			if x, ok := strings.CutSuffix(v, "r/m"); ok {
				v, by = x, 60
			}
			n, _ := strconv.Atoi(strings.TrimSuffix(v, "r/s"))
			rate = float64(n) / by
		}
	}
	r.zones[name] = rate
}

func (r *oldNginxReader) server(o order) *oldServer {
	s := &oldServer{at: o.at, o: o}
	var names []string
	listens := false
	for _, k := range o.kids {
		if len(k.args) < 2 {
			continue
		}
		switch strings.ToLower(k.args[0]) {
		case "server_name":
			names = append(names, k.args[1:]...)
		case "listen":
			listens = true
			_, port, ok := cutPort(k.args[1])
			if n, err := strconv.Atoi(k.args[1]); err == nil {
				port, ok = n, true
			}
			if port == 443 || slices.Contains(k.args[2:], "ssl") || slices.Contains(k.args[2:], "quic") {
				s.ssl = true
			} else {
				s.plain = true
			}
			if ok && port != 80 && port != 443 {
				s.port = strconv.Itoa(port)
			}
		case "ssl":
			s.ssl = s.ssl || k.args[1] == "on"
		}
	}
	s.plain = s.plain || !listens
	s.names, s.odd = oldNames(names)
	s.to = r.only(s)
	return s
}

// Statements that change nothing about where a server block sends its visitors.
func idle(name string) bool {
	return strings.HasPrefix(name, "ssl") || strings.HasPrefix(name, "http2") || strings.HasPrefix(name, "http3") ||
		slices.Contains([]string{"listen", "server_name", "access_log", "error_log", "root", "index", "charset", "add_header", "server_tokens", "include", "keepalive_timeout", "client_max_body_size"}, name)
}

// only finds out whether a server block does nothing but send everybody on.
func (r *oldNginxReader) only(s *oldServer) *oldTo {
	var found *oldTo
	asked := 0
	var look func(list []order, deep bool) bool
	look = func(list []order, deep bool) bool {
		for _, k := range list {
			if len(k.args) == 0 {
				return false
			}
			name := strings.ToLower(k.args[0])
			switch {
			case found != nil && !deep && name == "return" && asked > 0: // what certbot leaves: return 404 behind its questions
			case found != nil && (name == "return" || name == "rewrite"):
				return false
			case name == "return" && len(k.args) == 3:
				n, _ := strconv.Atoi(k.args[1])
				if found = readTo(n, k.args[2]); found == nil {
					return false
				}
			case name == "return" && len(k.args) == 2 && urlStart.MatchString(k.args[1]):
				if found = readTo(302, k.args[1]); found == nil {
					return false
				}
			case name == "rewrite" && len(k.args) == 4 && slices.Contains([]string{"^", "^/", "^/(.*)$", "^/(.*)", "^(.*)$", "^(.*)", "(.*)", "^/?(.*)$"}, k.args[1]):
				to := k.args[2]
				if strings.HasPrefix(k.args[1], "^(") || k.args[1] == "(.*)" {
					to = strings.ReplaceAll(to, "$1", "$uri")
				}
				code := map[string]int{"permanent": 301, "redirect": 302}[k.args[3]]
				if found = readTo(code, to); found == nil {
					return false
				}
			case name == "location":
				mod, p := nginxPlace(k.args[1:])
				switch {
				case strings.Contains(p, "well-known"):
				case p == "/" && (mod == "" || mod == "^~"):
					if !look(k.kids, true) {
						return false
					}
				default:
					return false
				}
			case name == "if" && !deep:
				// if ($host = shop.example) { return 301 https://$host$request_uri; }
				w := strings.Trim(strings.Join(k.args[1:], " "), "() ")
				if !strings.HasPrefix(w, "$host =") && !strings.HasPrefix(w, "$host=") && !strings.HasPrefix(w, "$scheme") && !strings.HasPrefix(w, "$https") {
					return false
				}
				if len(k.kids) != 1 || len(k.kids[0].args) != 3 || k.kids[0].args[0] != "return" {
					return false
				}
				n, _ := strconv.Atoi(k.kids[0].args[1])
				t := readTo(n, k.kids[0].args[2])
				if t == nil || t.host != "" && !slices.Contains(s.names, t.host) || t.scheme != "https" || found != nil && *found != *t {
					return false
				}
				found = t
				asked++
			case idle(name):
			default:
				return false
			}
		}
		return true
	}
	if !look(s.o.kids, false) || found == nil {
		return nil
	}
	if asked > 0 && !slices.ContainsFunc(s.o.kids, func(k order) bool { return len(k.args) > 1 && k.args[0] == "return" }) {
		return nil // who does not fit the questions sees the site
	}
	return found
}

// readTo reads an address such as https://$host$request_uri.
func readTo(code int, s string) *oldTo {
	t := &oldTo{code: code}
	if code != 301 && code != 302 && code != 307 && code != 308 && code != 303 {
		return nil
	}
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || scheme != "http" && scheme != "https" && scheme != "$scheme" {
		return nil
	}
	if scheme != "$scheme" {
		t.scheme = scheme
	}
	for _, v := range []string{"$host", "$http_host", "$server_name", "${host}", "%{HTTP_HOST}", "%{SERVER_NAME}"} {
		if tail, ok := strings.CutPrefix(rest, v); ok {
			rest = tail
			goto path
		}
	}
	{
		end := strings.IndexAny(rest, "/$?%")
		if end < 0 {
			end = len(rest)
		}
		host := strings.ToLower(rest[:end])
		name, port, ok := cutPort(host)
		if ok && (port == 443 && t.scheme == "https" || port == 80 && t.scheme == "http") {
			host = name
		}
		if _, err := Domain("to", name); err != nil || strings.Contains(host, ":") {
			return nil
		}
		t.host, rest = host, rest[end:]
	}
path:
	for _, v := range []string{"$request_uri", "$uri$is_args$args", "$uri", "$document_uri", "/$1", "$1", "%{REQUEST_URI}"} {
		if head, ok := strings.CutSuffix(rest, v); ok {
			rest, t.rest = head, true
			break
		}
	}
	if head, ok := strings.CutSuffix(rest, "$request_uri?"); ok {
		rest, t.rest = head, true
	}
	if strings.ContainsAny(rest, "$%*") || rest != "" && rest[0] != '/' {
		return nil
	}
	t.path = strings.TrimSuffix(rest, "/")
	return t
}

// url writes the address for a redirect of the panel, which marks the rest with a star.
func (t *oldTo) url() string {
	u := t.scheme
	if u == "" {
		u = "https"
	}
	u += "://" + t.host + t.path + "/"
	if t.rest {
		u += "*"
	}
	return u
}

// oldGroup is one site: the block that shows it and those that lead to it.
type oldGroup struct {
	main   *oldServer
	others []*oldServer
	names  []string
	https  bool
	www    string // www or bare
	reds   []Redirect
	lead   []oldLead
}

type oldLead struct {
	s     *oldServer
	state string
	note  Text
}

func (g *oldGroup) add(names []string) {
	for _, n := range names {
		if !slices.Contains(g.names, n) {
			g.names = append(g.names, n)
		}
	}
}

// groups puts together what belongs to one site.
func (r *oldBase) groups(servers []*oldServer) []*oldGroup {
	var all []*oldGroup
	by := map[string]*oldGroup{}
	own := func(g *oldGroup, names []string) {
		g.add(names)
		for _, n := range names {
			if by[n] == nil {
				by[n] = g
			}
		}
	}
	for _, s := range servers {
		if s.to != nil {
			continue
		}
		var g *oldGroup
		for _, n := range s.names {
			if g = by[n]; g != nil {
				break
			}
		}
		switch {
		case g == nil:
			g = &oldGroup{main: s}
			all = append(all, g)
		case s.ssl && !g.main.ssl:
			g.main, g.others = s, append(g.others, g.main)
		default:
			g.others = append(g.others, s)
		}
		own(g, s.names)
	}
	for _, s := range servers {
		if s.to == nil {
			continue
		}
		if len(s.names) == 0 {
			r.loose(s.at, "…", T("Sends on everybody who asks for a name that belongs to no site. Not needed here.", "Hiçbir siteye ait olmayan adları soran herkesi yönlendiriyor. Burada gerekmez."))
			continue
		}
		goal := by[s.to.host]
		var fresh *oldGroup
		for _, n := range s.names {
			g := by[n]
			switch {
			case g != nil && (s.to.host == "" || s.to.host == n):
				if s.to.scheme == "https" {
					g.https = true
				}
				g.lead = append(g.lead, oldLead{s, taken, noteHTTPS})
			case g != nil && slices.ContainsFunc(g.reds, func(x Redirect) bool { return x.Name == n }), g != nil && g == goal && g.www != "" && !slices.Contains(g.main.names, n):
				g.lead = append(g.lead, oldLead{s, taken, Text{}}) // the same once more, with encryption
			case g != nil && g == goal:
				g.https = g.https || s.to.scheme == "https"
				g.lead = append(g.lead, oldLead{s, near, Tf("Only visitors without encryption were sent from %s to %s. Here they first get the encrypted form of the same name.", "Yalnızca şifresiz gelenler %s adresinden %s adresine gidiyordu. Burada önce aynı adın şifreli hâlini görürler.", n, s.to.host)})
			case g != nil:
				g.lead = append(g.lead, oldLead{s, left, Tf("%s has a site of its own, and here a name can only do one thing.", "%s adının kendi sitesi var; burada bir ad tek bir iş yapabilir.", n)})
			case goal != nil:
				own(goal, []string{n})
				h := s.to.host
				if (n == "www."+h || h == "www."+n) && s.to.path == "" && s.to.rest && goal.www == "" && !slices.ContainsFunc(goal.names, func(x string) bool {
					return x != n && x != h && strings.TrimPrefix(x, "www.") == strings.TrimPrefix(h, "www.")
				}) {
					goal.www = map[bool]string{true: "www", false: "bare"}[strings.HasPrefix(h, "www.")]
					if goal.main.ssl {
						goal.lead = append(goal.lead, oldLead{s, taken, T("Becomes “one form of the domain”: with or without www.", "“Tek alan adı biçimi” olur: www ile ya da www'siz.")})
					} else {
						goal.lead = append(goal.lead, oldLead{s, near, T("Becomes “one form of the domain”: with or without www. Here it leads to the encrypted address.", "“Tek alan adı biçimi” olur: www ile ya da www'siz. Burada şifreli adrese götürür.")})
					}
				} else {
					goal.reds = append(goal.reds, Redirect{From: "/*", To: s.to.url(), Code: s.to.code, Name: n})
					goal.lead = append(goal.lead, oldLead{s, taken, Tf("%s becomes one more name of the site and leads to %s.", "%s sitenin ek bir adı olur ve %s adresine götürür.", n, h)})
				}
				goal.https = goal.https || slices.Contains(s.names, h) && s.to.scheme == "https"
			default: // leads out of this server
				if fresh == nil {
					fresh = &oldGroup{main: s}
					all = append(all, fresh)
				}
				own(fresh, []string{n})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b *oldGroup) int { return a.main.at - b.main.at })
	return all
}

// begin makes the site a group stands for, with its names.
func (r *oldBase) begin(server string, g *oldGroup) OldSite {
	s := OldSite{Server: server, Site: Site{Kind: KindStatic, Public: "public"}}
	f, at := r.where(g.main.at)
	s.At = f + ":" + strconv.Itoa(at)
	s.Site.Domain, s.Site.Aliases = oldMain(g.names)
	switch {
	case s.Site.Domain != "":
	case len(g.names) > 0:
		s.Why = T("Every name of this site begins with a star. It needs one plain name.", "Bu sitenin bütün adları yıldızla başlıyor. En az bir düz ad gerekir.")
	default:
		s.Why = T("This block has no name. It answers whoever asks for a name nobody else has.", "Bu bloğun adı yok. Başka kimsede olmayan bir adı soran herkese yanıt veriyor.")
	}
	bare, isWWW := strings.CutPrefix(s.Site.Domain, "www.")
	if g.www != "" && slices.Contains(s.Site.Aliases, map[bool]string{true: bare, false: "www." + bare}[isWWW]) {
		s.Site.Main = g.www
	}
	s.Site.Redirects = g.reds
	if g.main.to != nil {
		s.Site.Redirects = append(s.Site.Redirects, Redirect{From: "/*", To: g.main.to.url(), Code: g.main.to.code})
		s.Program = T("sends everybody on", "herkesi yönlendirir")
	}
	return s
}

// OldNamed tells whether an nginx setting has a site with a name of its own in it.
func OldNamed(text string) bool {
	i, at := 0, 1
	var named func([]order) bool
	named = func(list []order) bool {
		return slices.ContainsFunc(list, func(o order) bool {
			return len(o.args) > 1 && o.args[0] == "server_name" && slices.ContainsFunc(o.args[1:], func(n string) bool { return n != "_" && n != "" && n != "localhost" }) || named(o.kids)
		})
	}
	return named(orders(text[:min(len(text), 1<<20)], &i, &at, 0))
}

// oldWalk goes through one server block.
type oldWalk struct {
	r     *oldNginxReader
	n     *nginxReader
	s     *OldSite
	own   map[int]bool // lines that become lines of the web server
	root  string
	pass  *order // what answers at /
	door  string // the file with the passwords of the whole site
	php   bool
	plain bool // PHP runs only for addresses that end in .php
	front bool // what is no file goes to index.php
	miss  bool // what is no file is “not found” in the whole site
	named map[string][]order
}

func (r *oldNginxReader) site(g *oldGroup) {
	n := &nginxReader{named: map[string][]order{}, seen: map[int]int{}}
	s := r.begin("nginx", g)
	w := &oldWalk{r: r, n: n, s: &s, own: map[int]bool{}, named: n.named}
	if g.main.to != nil {
		w.lead(oldLead{g.main, taken, T("Becomes a redirect of the whole site.", "Bütün sitenin yönlendirmesi olur.")})
	} else {
		w.walk(g)
	}
	for _, x := range g.others {
		r.twin(n, g, x)
	}
	for _, x := range g.lead {
		w.lead(x)
	}
	s.Site.ForceHTTPS = g.https || n.t.HTTPS
	n.t.HTTPS = false
	r.place(&s, w.root)
	s.done(&n.t, w.front)
	s.Lines = r.lines(n.t.Lines, w.own)
	r.out.Sites = append(r.out.Sites, s)
}

// lead says what became of a block that sends its visitors to the site.
func (w *oldWalk) lead(x oldLead) {
	var say func(list []order)
	say = func(list []order) {
		for _, k := range list {
			if len(k.args) == 0 {
				continue
			}
			switch name := strings.ToLower(k.args[0]); {
			case name == "location" || name == "if":
				say(k.kids)
			case name == "return" || name == "rewrite":
				w.n.say(k, x.state, x.note)
			case name == "ssl_certificate":
				w.n.say(k, already, T("A new certificate is fetched.", "Yeni bir sertifika alınır."))
			default:
				w.n.say(k, already, noteAlready)
			}
		}
	}
	say(x.s.o.kids)
}

// twin says what became of a second block for the same name.
func (r *oldNginxReader) twin(n *nginxReader, g *oldGroup, x *oldServer) {
	sign := func(s *oldServer) string {
		var b strings.Builder
		var write func(list []order)
		write = func(list []order) {
			for _, k := range list {
				if len(k.args) > 0 && (k.args[0] == "listen" || k.args[0] == "server_name" || k.args[0] == "access_log" || k.args[0] == "error_log" || strings.HasPrefix(k.args[0], "ssl") || strings.HasPrefix(k.args[0], "http2")) {
					continue
				}
				b.WriteString(strings.Join(k.args, " ") + "{")
				write(k.kids)
				b.WriteString("}")
			}
		}
		write(s.o.kids)
		return b.String()
	}
	if sign(x) == sign(g.main) {
		n.say(x.o, already, T("Says the same as the other block of this site.", "Bu sitenin diğer bloğuyla aynı şeyi söylüyor."))
		return
	}
	n.say(x.o, left, T("This name has two blocks that differ. The one with encryption is taken over, not this one.", "Bu adın birbirinden farklı iki bloğu var. Şifreli olanı aktarılır, bu değil."))
}

func has(list []order, name string) (order, bool) {
	i := slices.IndexFunc(list, func(k order) bool { return len(k.args) > 0 && strings.EqualFold(k.args[0], name) })
	if i < 0 {
		return order{}, false
	}
	return list[i], true
}

// swap writes values into a statement in place of their names.
func swap(o order, vars map[string]string) order {
	if len(vars) == 0 {
		return o
	}
	args := slices.Clone(o.args)
	for i, a := range args {
		if strings.Contains(a, "$") {
			args[i] = nginxVar.ReplaceAllStringFunc(a, func(v string) string {
				if to, ok := vars[strings.Trim(v, "${}")]; ok {
					return to
				}
				return v
			})
			args[i] = args[i][:min(len(args[i]), 4000)]
		}
	}
	o.args = args
	kids := make([]order, 0, len(o.kids))
	for _, k := range o.kids {
		kids = append(kids, swap(k, vars))
	}
	o.kids = kids
	return o
}

func (w *oldWalk) walk(g *oldGroup) {
	kids := g.main.o.kids
	// What stands around the block counts as long as the block says nothing about it itself.
	var list []order
	for _, h := range w.r.http {
		name := strings.ToLower(h.args[0])
		_, own := has(kids, name)
		if name == "allow" || name == "deny" {
			_, a := has(kids, "allow")
			_, d := has(kids, "deny")
			own = a || d
		}
		if !own {
			list = append(list, h)
		}
	}
	list = append(list, kids...)

	// Names for values, used further down: set $folder /var/www/shop;
	vars, twice := map[string]string{}, map[string]bool{}
	var sets func([]order, bool)
	sets = func(l []order, top bool) {
		for _, k := range l {
			if len(k.args) == 3 && strings.EqualFold(k.args[0], "set") {
				v := strings.Trim(k.args[1], "${}")
				if _, had := vars[v]; had || !top {
					twice[v] = true
				}
				vars[v] = swap(order{args: []string{k.args[2]}}, vars).args[0]
			}
			sets(k.kids, false)
		}
	}
	sets(list, true)
	for v, to := range vars {
		if twice[v] || strings.Contains(to, "$") {
			delete(vars, v)
		}
	}
	for i, o := range list {
		if len(o.args) == 3 && strings.EqualFold(o.args[0], "set") {
			if _, ok := vars[strings.Trim(o.args[1], "${}")]; ok {
				w.n.say(o, already, T("Only a name for something used further down.", "Yalnızca aşağıda kullanılan bir şeyin adı."))
				list[i] = order{}
				continue
			}
		}
		list[i] = swap(o, vars)
	}
	list = w.unfold(list)
	w.n.names(list)
	w.php = w.isPHP(list)
	w.plain = !slices.ContainsFunc(list, func(o order) bool {
		return len(o.args) > 1 && o.args[0] == "location" && w.isPHP(o.kids) && !strings.HasSuffix(o.args[len(o.args)-1], `\.php$`)
	})
	if w.php {
		w.s.Site.Kind = KindPHP
	}
	if o, ok := has(list, "root"); ok && len(o.args) == 2 {
		w.root = o.args[1]
	}
	if w.root == "" { // people also write it into the location for /
		for _, o := range list {
			if len(o.args) > 1 && o.args[0] == "location" {
				if mod, p := nginxPlace(o.args[1:]); p == "/" && mod != "~" && mod != "~*" || w.root == "" && strings.Contains(p, "php") {
					if x, ok := has(o.kids, "root"); ok && len(x.args) == 2 {
						w.root = x.args[1]
					}
				}
			}
		}
	}
	w.place()

	var rest, places []order
	for _, o := range list {
		if len(o.args) == 0 {
			continue
		}
		if name := strings.ToLower(o.args[0]); name == "location" {
			places = append(places, o)
		} else if o = w.common(o, list, spot{}); o.args != nil {
			rest = append(rest, o)
		}
	}
	for _, o := range rest {
		if name := o.args[0]; name == "listen" {
			w.listen(o, g)
		} else if name == "server_name" && len(g.main.odd) > 0 {
			w.n.say(o, near, Tf("%s cannot be a name of a site here.", "%s burada bir sitenin adı olamaz.", strings.Join(g.main.odd, ", ")))
		}
	}
	w.n.block(slices.DeleteFunc(rest, func(o order) bool {
		return o.args[0] == "listen" || o.args[0] == "server_name" && len(g.main.odd) > 0
	}), spot{})
	w.places(places)
	if w.miss {
		w.missing(spot{match: "^/"})
	}
	if w.pass != nil {
		w.program(*w.pass)
	}
}

func (w *oldWalk) listen(o order, g *oldGroup) {
	switch {
	case g.main.port != "" && strings.Contains(strings.Join(o.args, " "), g.main.port):
		w.n.say(o, near, Tf("The site answered on port %s. Here it answers on the usual ones, so nobody has to write a number.", "Site %s numaralı porttan yanıt veriyordu. Burada olağan portlardan yanıt verir, numara yazmak gerekmez.", g.main.port))
	case !g.main.ssl && !g.https:
		w.n.say(o, near, T("The site was not encrypted. It stays open that way and gets a certificate besides. “Always encrypted” is a switch under Security.", "Site şifreli değildi. Öyle de açık kalır, yanında sertifika alır. “Her zaman şifreli” seçeneği Güvenlik sayfasındadır."))
	default:
		w.n.say(o, already, noteAlready)
	}
}

func (w *oldWalk) place() {
	if !strings.Contains(w.root, "$") {
		return
	}
	for _, v := range []string{"$host", "$server_name", "$http_host", "${host}"} {
		w.root = strings.ReplaceAll(w.root, v, w.s.Site.Domain)
	}
	if strings.Contains(w.root, "$") {
		w.root = ""
	}
}

func (w *oldWalk) isPHP(list []order) bool {
	for _, k := range list {
		if len(k.args) > 1 && strings.EqualFold(k.args[0], "fastcgi_pass") && !strings.Contains(k.args[1], "fcgiwrap") || w.isPHP(k.kids) {
			return true
		}
	}
	return false
}

// unfold writes questions about a map as questions about what the map looks at.
func (w *oldWalk) unfold(list []order) []order {
	out := make([]order, 0, len(list))
	for _, o := range list {
		if o.open && len(o.args) > 0 && o.args[0] == "location" {
			o.kids = w.unfold(o.kids)
		}
		if !o.open || len(o.args) < 2 || o.args[0] != "if" {
			out = append(out, o)
			continue
		}
		q := slices.DeleteFunc(strings.Fields(strings.Trim(strings.Join(o.args[1:], " "), "() ")), func(x string) bool { return x == "" })
		if len(q) == 0 || !strings.HasPrefix(q[0], "$") {
			out = append(out, o)
			continue
		}
		v := strings.Trim(q[0], "${}")
		m := w.r.maps[v]
		fits := func(x string) bool {
			if len(q) == 1 {
				return x != "" && x != "0"
			}
			want := strings.Trim(strings.Join(q[2:], " "), `"'`)
			return q[1] == "=" && x == want || q[1] == "!=" && x != want
		}
		if m == nil || len(q) > 1 && q[1] != "=" && q[1] != "!=" || fits(m.other) || !m.geo && nginxFact(strings.Trim(m.from, "${}")) == "" {
			out = append(out, o)
			continue
		}
		for _, e := range m.entries {
			if !fits(e[1]) {
				continue
			}
			if !w.r.spend(1) {
				return out
			}
			if m.geo {
				if len(o.kids) == 1 && len(o.kids[0].args) == 2 && o.kids[0].args[0] == "return" && (o.kids[0].args[1] == "403" || o.kids[0].args[1] == "444") {
					out = append(out, order{at: o.at, args: []string{"deny", e[0]}})
				} else {
					out = append(out, o)
				}
				continue
			}
			x := swap(order{at: o.at, open: true, kids: o.kids}, map[string]string{v: e[1]})
			for i := range x.kids {
				x.kids[i].at = o.at
			}
			switch key := e[0]; {
			case strings.HasPrefix(key, "~*"):
				x.args = []string{"if", "(" + m.from, "~*", key[2:] + ")"}
			case strings.HasPrefix(key, "~"):
				x.args = []string{"if", "(" + m.from, "~", key[1:] + ")"}
			default:
				x.args = []string{"if", "(" + m.from, "=", strings.TrimPrefix(key, `\`) + ")"}
			}
			out = append(out, x)
		}
	}
	return out
}

// common takes the statements that mean the same in the whole site and in a location. What it does not know comes back.
func (w *oldWalk) common(o order, around []order, p spot) order {
	a := o.args[1:]
	name := strings.ToLower(o.args[0])
	if len(a) == 0 {
		return o
	}
	switch name {
	case "ssl_certificate":
		w.s.Cert = a[0]
		w.n.say(o, near, T("A new certificate is fetched. The old one stays where it is.", "Yeni bir sertifika alınır. Eskisi yerinde kalır."))
	case "auth_basic":
		if strings.EqualFold(a[0], "off") {
			if w.door == "" || p.whole() {
				w.n.say(o, already, T("Everybody gets in anyway.", "Zaten herkes girebiliyor."))
			} else {
				w.n.say(o, left, T("The password in front of the whole site also stands here.", "Bütün sitenin önündeki parola burada da sorulur."))
			}
			return order{}
		}
		file := w.door
		if f, ok := has(around, "auth_basic_user_file"); ok && len(f.args) == 2 {
			file = f.args[1]
		}
		in, state, note := w.r.door(file)
		if p.whole() {
			w.door = file
		}
		w.n.say(o, state, note)
		w.guard(o, p, in)
	case "auth_basic_user_file":
		w.n.say(o, already, Text{})
	case "satisfy":
		if strings.EqualFold(a[0], "any") {
			w.n.say(o, near, T("One of address and password was enough. Here both are asked for.", "Adres ya da paroladan biri yetiyordu. Burada ikisi de istenir."))
		} else {
			w.n.say(o, already, noteAlready)
		}
	case "limit_req":
		rate := 0.0
		for _, x := range a {
			if z, ok := strings.CutPrefix(x, "zone="); ok {
				rate = w.r.zones[z]
			}
		}
		if !p.whole() || rate <= 0 {
			return o
		}
		w.s.Site.Rate = int(math.Ceil(rate))
		w.n.say(o, near, Tf("At most %d requests a second and visitor. How many may come at once is set by the panel.", "Ziyaretçi başına saniyede en fazla %d istek. Bir anda kaç istek gelebileceğini panel belirler.", w.s.Site.Rate))
	case "client_max_body_size":
		if n := megabytes(a[0]); w.s.Site.Kind == KindPHP && p.whole() {
			if a[0] == "0" {
				n = 8192
			}
			w.n.t.Size.Upload = max(n, 1)
			w.n.say(o, taken, notePHP)
		} else {
			w.n.say(o, already, noteAlready)
		}
	case "root", "alias":
		w.folder(o, a[0], p)
	case "include":
		if slices.Contains(nginxOwnFiles, path.Base(a[0])) {
			w.n.say(o, already, noteAlready)
		} else {
			w.n.say(o, left, T("This file was not given, so nobody knows what stands in it.", "Bu dosya verilmedi, içinde ne yazdığı bilinmiyor."))
		}
	case "fastcgi_pass":
		if strings.Contains(a[0], "fcgiwrap") {
			w.n.say(o, left, noteLeft)
			return order{}
		}
		w.version(o, a[0])
	case "fastcgi_param":
		if v := strings.ToUpper(a[0]); (v == "PHP_VALUE" || v == "PHP_ADMIN_VALUE") && len(a) > 1 {
			for l := range strings.Lines(strings.ReplaceAll(strings.Join(a[1:], " "), `\n`, "\n")) {
				k, x, ok := strings.Cut(l, "=")
				if !ok {
					continue
				}
				if err := w.n.t.ini(strings.ToLower(strings.TrimSpace(k)), strings.Trim(strings.TrimSpace(x), `"'`)); err != nil {
					w.n.say(o, left, AsError(err).Msg)
					return order{}
				}
			}
			w.n.say(o, taken, notePHP)
		} else if slices.Contains([]string{"SCRIPT_FILENAME", "SCRIPT_NAME", "PATH_INFO", "PATH_TRANSLATED", "DOCUMENT_ROOT", "HTTPS", "HTTP_PROXY", "QUERY_STRING", "REQUEST_METHOD", "CONTENT_TYPE", "CONTENT_LENGTH", "REMOTE_ADDR", "SERVER_NAME", "SERVER_PORT", "REDIRECT_STATUS", "HTTP_AUTHORIZATION",
			"REQUEST_URI", "DOCUMENT_URI", "SERVER_PROTOCOL", "REQUEST_SCHEME", "GATEWAY_INTERFACE", "SERVER_SOFTWARE", "REMOTE_PORT", "REMOTE_USER", "SERVER_ADDR", "HTTP_HOST"}, v) {
			w.n.say(o, already, noteAlready)
		} else {
			w.n.say(o, left, T("Values for the program belong into its own settings, for instance the file .env.", "Program için değerler kendi ayarlarına, örneğin .env dosyasına yazılır."))
		}
	case "fastcgi_read_timeout":
		if n, ok := Seconds(a[0]); ok && w.php {
			w.n.t.Size.Time = max(w.n.t.Size.Time, n)
			w.n.say(o, taken, notePHP)
		} else {
			w.n.say(o, already, noteAlready)
		}
	case "try_files":
		last := a[len(a)-1]
		switch {
		case w.php && (p.whole() || p.path == "/") && slices.Contains([]string{"/index.php", "/index.php?$args", "/index.php?$query_string", "/index.php$is_args$args", "/index.php$is_args$query_string"}, last):
			w.front = true
			w.n.say(o, already, T("What is no file goes to index.php anyway.", "Dosya olmayan her adres zaten index.php'ye gider."))
		case w.php && (p.whole() || p.path == "/" && !p.exact) && last == "=404" && w.plain:
			w.miss = true
			w.n.say(o, taken, T("What is no file is “not found”, as before.", "Dosya olmayan her adres eskisi gibi “bulunamadı” olur."))
		case w.php && (p.whole() || p.path == "/") && strings.HasPrefix(last, "="):
			w.n.say(o, near, T("What is no file goes to index.php when there is one. Otherwise the answer is “not found”, as before.", "Dosya olmayan her adres, varsa index.php'ye gider. Yoksa yanıt eskisi gibi “bulunamadı” olur."))
		case strings.HasPrefix(last, "@"):
			if x, ok := has(w.named[last], "proxy_pass"); ok {
				if p.whole() || p.path == "/" {
					w.pass = &x
					w.n.say(o, near, T("The program is asked for every address, for files too.", "Her adres için program çağrılır, dosyalar için de."))
				} else {
					w.n.say(o, left, noteLeft)
				}
				return order{}
			}
			return o
		default:
			return o
		}
	default:
		return o
	}
	return order{}
}

// guard puts the password in front of a place. What cannot be guarded that way is closed.
func (w *oldWalk) guard(o order, p spot, in []Login) {
	at := strings.TrimSuffix(p.path, "/")
	if !p.whole() && at == "" {
		at = literal(p.match)
	}
	if p.whole() || p.path == "/" {
		at = ""
	} else if at == "" || w.s.lock(at, in) != nil {
		w.n.t.Rules.Moves = append(w.n.t.Rules.Moves, Move{Match: p.match, Any: p.any, Code: 403})
		w.n.say(o, near, T("A password can only stand in front of a plain folder. So that nobody gets in without one, these addresses are closed.", "Parola yalnızca düz bir klasörün önüne konabilir. Kimse parolasız girmesin diye bu adresler kapatılır."))
		return
	} else {
		return
	}
	_ = w.s.lock(at, in)
}

// literal finds the plain folder a pattern stands for: ^/admin, ^/admin/.*, /wp-login\.php$.
func literal(p string) string {
	p = strings.TrimPrefix(strings.TrimPrefix(p, "(?i)"), "^")
	for _, end := range []string{"$", "/.*", "/(.*)", ".*", "(/|$)", "(/.*)?", "/"} {
		p = strings.TrimSuffix(p, end)
	}
	plainly := strings.ReplaceAll(p, `\`, "")
	if regexp.QuoteMeta(plainly) != p && strings.ReplaceAll(p, `\/`, "/") != plainly && regexp.QuoteMeta(plainly) != strings.ReplaceAll(p, `\/`, "/") {
		return ""
	}
	if _, err := FolderPath("path", plainly); err != nil || !strings.HasPrefix(plainly, "/") {
		return ""
	}
	return plainly
}

func (w *oldWalk) folder(o order, dir string, p spot) {
	if p.whole() || p.path == "/" && strings.EqualFold(o.args[0], "root") {
		if w.root == "" {
			w.n.say(o, left, T("The folder depends on what the visitor asks for. Copy the files yourself.", "Klasör, ziyaretçinin sorduğu şeye bağlı. Dosyaları kendiniz kopyalayın."))
		} else {
			w.n.say(o, taken, T("The files belong here. The folder has a new place below the customer.", "Dosyalar buraya gelir. Klasörün yeni yeri müşterinin altındadır."))
		}
		return
	}
	dir = strings.TrimSuffix(dir, "/")
	switch {
	case strings.Contains(dir, "$"):
		w.n.say(o, left, noteLeft)
	case p.path == "" || p.exact && strings.EqualFold(o.args[0], "alias"):
		if dir == strings.TrimSuffix(w.root, "/") {
			w.n.say(o, already, noteAlready)
		} else {
			w.n.say(o, left, T("Copy these files into the site yourself.", "Bu dosyaları siteye kendiniz kopyalayın."))
		}
	default:
		if strings.EqualFold(o.args[0], "root") {
			if dir == strings.TrimSuffix(w.root, "/") {
				w.n.say(o, already, noteAlready)
				return
			}
			dir += "/" + strings.Trim(p.path, "/")
		}
		state, note := w.r.beside(w.s, p.path, dir, w.root)
		w.n.say(o, state, note)
	}
}

// version finds the PHP of a site in the name of its socket: unix:/run/php/php8.2-fpm.sock.
func (w *oldWalk) version(o order, to string) {
	names := []string{to}
	for _, k := range w.r.ups[strings.ToLower(to)] {
		if len(k.args) > 1 && k.args[0] == "server" {
			names = append(names, k.args[1])
		}
	}
	for _, n := range names {
		if v := phpIn(n); v != "" {
			if had := w.s.Site.PHP.Version; had != "" && had != v {
				w.n.say(o, near, Tf("The whole site runs on PHP %s here.", "Burada bütün site PHP %s ile çalışır.", had))
				return
			}
			w.s.Site.PHP.Version = v
			w.n.say(o, taken, Tf("Runs on PHP %s.", "PHP %s ile çalışır.", v))
			return
		}
	}
	if w.s.Site.PHP.Version != "" {
		w.n.say(o, already, Text{})
		return
	}
	w.n.say(o, near, T("The version of PHP does not stand here. The newest one on this server is used.", "PHP sürümü burada yazmıyor. Bu sunucudaki en yenisi kullanılır."))
}

// places goes through the locations in the order in which nginx looks at them.
func (w *oldWalk) places(list []order) {
	rank := func(o order) (kind, size int) {
		mod, p := nginxPlace(o.args[1:])
		switch mod {
		case "=":
			return 0, 0
		case "^~":
			return 1, -len(p)
		case "~", "~*":
			return 2, 0
		}
		return 3, -len(p)
	}
	slices.SortStableFunc(list, func(a, b order) int {
		k, n := rank(a)
		l, m := rank(b)
		if k != l {
			return k - l
		}
		return n - m
	})
	sends := func(o order) bool {
		return slices.ContainsFunc(o.kids, func(k order) bool {
			return len(k.args) > 1 && (k.args[0] == "return" || k.args[0] == "rewrite")
		})
	}
	from := len(list)
	for i, o := range list {
		if sends(o) {
			from = i
		}
	}
	for i, o := range list {
		if moved := w.inside(o, 0); i >= from || moved || len(w.n.t.Rules.Moves) > 200 {
			continue
		}
		// A later location sends its visitors on. Those of this one stay.
		mod, p := nginxPlace(o.args[1:])
		if strings.HasPrefix(p, "@") || strings.Contains(p, "well-known") || len(o.args) < 2 {
			continue
		}
		for _, x := range list[i+1:] {
			m, q := nginxPlace(x.args[1:])
			if !sends(x) || !strings.HasPrefix(p, q) && mod != "~" && mod != "~*" && m != "~" && m != "~*" {
				continue
			}
			stay := Move{Match: "^" + regexp.QuoteMeta(p), Code: Stay}
			if mod == "=" {
				stay.Match += "$"
			} else if mod == "~" || mod == "~*" {
				stay.Match, stay.Any = p, mod == "~*"
			}
			if (&Rules{Moves: []Move{stay}}).Clean() == nil {
				w.n.t.Rules.Moves = append(w.n.t.Rules.Moves, stay)
			}
			break
		}
	}
}

// inside reads a location and tells whether it became a rule about addresses. Where the old site only looked for a file,
// a missing one was “not found”. Here index.php would answer for it.
func (w *oldWalk) inside(o order, depth int) bool {
	before := len(w.n.t.Rules.Moves)
	w.location(o, depth)
	if len(w.n.t.Rules.Moves) > before {
		return true
	}
	mod, at := nginxPlace(o.args[1:])
	if !w.php || len(o.kids) == 0 || at == "" || at == "/" && mod != "=" || strings.HasPrefix(at, "@") || strings.HasPrefix(at, `/\.`) || strings.HasPrefix(at, `\/\.`) || strings.Contains(at, "well-known") || w.isPHP(o.kids) {
		return false
	}
	if slices.ContainsFunc(o.kids, func(k order) bool {
		return len(k.args) > 0 && (k.open || strings.HasSuffix(k.args[0], "_pass") || slices.Contains([]string{"try_files", "return", "rewrite", "error_page", "include"}, k.args[0]))
	}) {
		return false
	}
	p := spot{match: "^" + regexp.QuoteMeta(at)}
	if mod == "=" {
		p.match += "$"
	} else if mod == "~" || mod == "~*" {
		p = spot{match: at, any: mod == "~*"}
	}
	w.missing(p)
	return false
}

// missing is the rule for what is no file: not found.
func (w *oldWalk) missing(p spot) {
	m := Move{Match: p.match, Any: p.any, Code: 404, If: []Cond{{What: "path", Is: "file", Not: true}, {What: "path", Is: "folder", Not: true}}}
	if (&Rules{Moves: []Move{m}}).Clean() == nil {
		w.n.t.Rules.Moves = append(w.n.t.Rules.Moves, m)
	}
}

func (w *oldWalk) location(o order, depth int) {
	mod, at := nginxPlace(o.args[1:])
	if strings.HasPrefix(at, "@") || at == "" || depth > 5 {
		return // read where it is named
	}
	if strings.HasPrefix(at, `/\.`) || strings.HasPrefix(at, `\/\.`) || strings.Contains(at, "well-known") {
		w.n.location(o, spot{})
		return
	}
	p := spot{}
	switch mod {
	case "~", "~*":
		p.match, p.any = at, mod == "~*"
		if at == "/" || at == "^/" || at == ".*" || at == "^/(.*)$" {
			p = spot{match: "^/", path: "/"}
		}
	case "=":
		p.match, p.path, p.exact = "^"+regexp.QuoteMeta(at)+"$", at, true
	default:
		p.match, p.path = "^"+regexp.QuoteMeta(at), at
	}
	if Pattern("match", p.match) != nil {
		w.n.say(o, left, Tf("%q is not a pattern this server understands.", "%q bu sunucunun anladığı bir kalıp değil.", at))
		return
	}
	whole := p.path == "/" && !p.exact
	_, php := has(o.kids, "fastcgi_pass")
	var rest, places, access []order
	for _, k := range o.kids {
		if len(k.args) == 0 {
			continue
		}
		switch name := strings.ToLower(k.args[0]); {
		case name == "location":
			places = append(places, k)
		case name == "proxy_pass" && len(k.args) == 2:
			if whole {
				w.pass = &k
			} else {
				w.lane(k, o, mod, at)
			}
		case name == "uwsgi_pass" || name == "scgi_pass" || name == "grpc_pass":
			if whole {
				w.pass = &k
			} else {
				w.n.say(k, left, noteLeft)
			}
		case name == "allow" || name == "deny":
			access = append(access, k)
		case name == "internal":
			w.n.t.Rules.Moves = append(w.n.t.Rules.Moves, Move{Match: p.match, Any: p.any, Code: 404})
			w.n.say(o, near, T("Stays closed from outside. The program cannot hand out these files through the web server here.", "Dışarıdan kapalı kalır. Program bu dosyaları burada web sunucusu üzerinden veremez."))
		case name == "limit_except":
			w.methods(k, p)
		case php && (name == "try_files" || name == "set" || name == "index" || name == "include" || strings.HasPrefix(name, "fastcgi_split")):
			w.n.say(k, already, noteAlready)
		default:
			if k = w.common(k, o.kids, p); k.args != nil {
				rest = append(rest, k)
			}
		}
	}
	rest = append(rest, w.access(access, p)...)
	if whole {
		p = spot{match: "^/", path: "/"}
	}
	w.n.block(rest, p)
	for _, k := range places {
		w.inside(k, depth+1)
	}
}

// access reads allow and deny. Lines for a plain folder go back to the ordinary reader.
func (w *oldWalk) access(list []order, p spot) []order {
	if p.path != "" || len(list) == 0 {
		return list
	}
	var allow []string
	closed, fits := false, true
	for _, o := range list {
		if len(o.args) != 2 {
			return list
		}
		if o.args[1] == "all" {
			closed = closed || o.args[0] == "deny"
			continue
		}
		n, ok := network(o.args[1])
		if fits = fits && ok; o.args[0] == "allow" {
			allow = append(allow, n)
		}
	}
	if !closed || len(allow) == 0 {
		return list
	}
	m, ok := onlyFrom(Move{Match: p.match, Any: p.any}, allow)
	state, note := taken, T("Becomes a rule for these addresses.", "Bu adresler için bir kural olur.")
	if !ok || !fits {
		m = Move{Match: p.match, Any: p.any, Code: 403}
		state, note = near, T("This network cannot be written here. So that nobody else gets in, these addresses are closed.", "Bu ağ burada yazılamıyor. Başkası girmesin diye bu adresler kapatılır.")
	}
	w.n.t.Rules.Moves = append(w.n.t.Rules.Moves, m)
	for _, o := range list {
		w.n.say(o, state, note)
	}
	return nil
}

// methods reads limit_except GET POST { deny all; }.
func (w *oldWalk) methods(o order, p spot) {
	deny, ok := has(o.kids, "deny")
	names := o.args[1:]
	for _, n := range names {
		ok = ok && regexp.MustCompile(`^[A-Z]{3,10}$`).MatchString(n)
	}
	if !ok || len(names) == 0 || len(deny.args) != 2 || deny.args[1] != "all" || len(o.kids) != 1 {
		w.n.say(o, left, noteLeft)
		return
	}
	if slices.Contains(names, "GET") {
		names = append(slices.Clone(names), "HEAD")
	}
	w.n.t.Rules.Moves = append(w.n.t.Rules.Moves, Move{Match: p.match, Any: p.any, Code: 403, If: []Cond{{What: "method", Is: "like", Text: "^(?:" + strings.Join(names, "|") + ")$", Not: true}}})
	w.n.say(o, taken, Text{})
}

// lane keeps a program that answers below one address of the site. The panel has no field for it, but administrators can
// write lines for the web server.
func (w *oldWalk) lane(k, o order, mod, at string) {
	to := k.args[1]
	b, ok := readBack(to)
	if _, up := w.r.ups[strings.ToLower(b.host)]; up {
		if all := w.backs(b); len(all) == 1 && all[0].socket == "" {
			b.host = all[0].host
		} else {
			ok = false
		}
	}
	if ok = ok && b.socket == "" && b.scheme != "balancer"; ok {
		_, err := PlainPath("path", strings.Trim(at, "/"))
		ok = err == nil && (mod == "" || mod == "^~" || mod == "=") && len(w.s.Site.Nginx) < 20_000
	}
	if !ok {
		w.n.say(k, left, T("A second program below one address needs a site of its own here, for instance api.example.com.", "Tek bir adresin altındaki ikinci program burada ayrı bir site ister, örneğin api.ornek.com."))
		return
	}
	if mod == "" { // it has to win against the patterns of the panel, as an address with files such as /app/main.js shows
		mod = "^~"
	}
	w.s.Site.Nginx += "location " + mod + " " + at + " {\n\tproxy_pass " + b.scheme + "://" + b.host + b.path + ";\n" + oldLane + "}\n"
	w.own[k.at] = true
	w.n.say(k, near, T("Becomes a line of the web server. You find it on the page of the site, under the settings for administrators.", "Web sunucusunun bir satırı olur. Sitenin sayfasında, yönetici ayarları altında durur."))
}

const oldLane = `	proxy_http_version 1.1;
	proxy_set_header Host $host;
	proxy_set_header X-Real-IP $remote_addr;
	proxy_set_header X-Forwarded-For $remote_addr;
	proxy_set_header X-Forwarded-Proto $scheme;
	proxy_set_header Upgrade $http_upgrade;
	proxy_set_header Connection $panel_upgrade;
	proxy_read_timeout 300s;
`

// backs are the programs behind a name of an upstream block.
func (w *oldWalk) backs(b back) (out []back) {
	for _, k := range w.r.ups[strings.ToLower(b.host)] {
		if len(k.args) < 2 || k.args[0] != "server" || len(out) >= 100 {
			continue
		}
		x := back{scheme: b.scheme, path: b.path, host: k.args[1], weight: 1}
		if s, ok := strings.CutPrefix(k.args[1], "unix:"); ok {
			x.host, x.socket = "", s
		} else if _, _, ok := cutPort(x.host); !ok {
			x.host += ":80"
		}
		for _, f := range k.args[2:] {
			if v, ok := strings.CutPrefix(f, "weight="); ok {
				n, _ := strconv.Atoi(v)
				x.weight = min(max(n, 1), 100_000)
			}
			if f == "down" || f == "backup" {
				x.weight = 0
			}
		}
		out = append(out, x)
	}
	return out
}

// program leads the site to what answered at /.
func (w *oldWalk) program(k order) {
	hints := []string{w.s.Site.Domain, w.root, w.s.At}
	if len(k.args) < 2 {
		w.n.say(k, left, noteLeft)
		return
	}
	to := k.args[1]
	if !strings.EqualFold(k.args[0], "proxy_pass") {
		w.s.Site.Kind, w.s.Program = KindPython, T("a Python program", "bir Python programı")
		if strings.EqualFold(k.args[0], "grpc_pass") {
			w.s.Site.Kind, w.s.Program = KindOther, T("a program", "bir program")
		}
		w.n.say(k, near, T("The site is made for a Python program that speaks HTTP. Upload its files and say how it starts, for instance with gunicorn.", "Site, HTTP konuşan bir Python programı için açılır. Dosyalarını yükleyin ve nasıl başladığını yazın, örneğin gunicorn ile."))
		return
	}
	b, ok := readBack(to)
	if !ok || strings.Contains(to, "$") {
		w.n.say(k, left, T("The address behind it depends on the visitor.", "Arkasındaki adres ziyaretçiye göre değişiyor."))
		if w.s.Why == (Text{}) && !w.php {
			w.s.Why = T("The address of the program behind this site could not be read.", "Bu sitenin arkasındaki programın adresi okunamadı.")
		}
		return
	}
	all := []back{b}
	block, up := w.r.ups[strings.ToLower(b.host)]
	if up {
		all = w.backs(b)
		hints = append(hints, b.host)
	}
	if w.php {
		w.n.t.Size = PHP{}
	}
	state, note := w.r.proxy(w.s, all, hints...)
	w.n.say(k, state, note)
	if !up || w.s.Site.Kind != KindProxy {
		return
	}
	for _, x := range block {
		if len(x.args) == 0 {
			continue
		}
		switch name := strings.ToLower(x.args[0]); name {
		case "server":
			if slices.Contains(x.args, "backup") {
				w.n.say(x, near, T("A target that waits until the others fail rests here. Give it a weight when you need it.", "Diğerleri düşünce devreye giren hedef burada bekler. Gerektiğinde ona ağırlık verin."))
			} else {
				w.n.say(x, state, note)
			}
		case "ip_hash":
			w.s.Site.Stick = len(w.s.Site.Targets) > 0
			w.n.say(x, taken, T("A visitor stays with the same target.", "Ziyaretçi hep aynı hedefte kalır."))
		case "least_conn", "hash", "random", "least_time":
			w.n.say(x, near, T("Visitors are shared out in turn, by weight.", "Ziyaretçiler sırayla, ağırlığa göre dağıtılır."))
		default:
			w.n.say(x, already, noteAlready)
		}
	}
}
