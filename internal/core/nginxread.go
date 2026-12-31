package core

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// order is one statement of an nginx configuration.
type order struct {
	at   int
	args []string
	kids []order
	open bool // has a block of its own
}

// orders reads statements until the text or the block ends.
func orders(s string, i, at *int, depth int) (out []order) {
	var args []string
	from := 0
	word, had := strings.Builder{}, false
	push := func() {
		if had {
			if len(args) == 0 {
				from = *at
			}
			args = append(args, word.String())
			word.Reset()
			had = false
		}
	}
	for ; *i < len(s) && len(out) < 5000; *i++ {
		switch c := s[*i]; c {
		case '\n':
			push()
			*at++
		case ' ', '\t', '\r':
			push()
		case '#':
			if had {
				word.WriteByte(c)
				continue
			}
			for *i+1 < len(s) && s[*i+1] != '\n' {
				*i++
			}
		case ';':
			push()
			if len(args) > 0 {
				out = append(out, order{at: from, args: args})
				args = nil
			}
		case '{':
			if had && *i > 0 && s[*i-1] != ' ' && s[*i-1] != ')' && (s[*i-1] == '$' || *i+1 < len(s) && (s[*i+1] >= '0' && s[*i+1] <= '9' || s[*i+1] == ',')) {
				for ; *i < len(s) && s[*i] != '}'; *i++ { // ${name} and a{2,3}
					word.WriteByte(s[*i])
				}
				word.WriteByte('}')
				continue
			}
			push()
			o := order{at: from, args: args, open: true}
			args = nil
			*i++
			if depth < 10 {
				o.kids = orders(s, i, at, depth+1)
			}
			out = append(out, o)
		case '}':
			return out
		case '"', '\'':
			if had {
				word.WriteByte(c)
				continue
			}
			had = true
			for *i++; *i < len(s) && s[*i] != c; *i++ {
				if s[*i] == '\\' && *i+1 < len(s) && (s[*i+1] == c || s[*i+1] == '\\') {
					*i++
				}
				if s[*i] == '\n' {
					*at++
				}
				word.WriteByte(s[*i])
			}
		case '\\':
			had = true
			word.WriteByte(c)
			if *i+1 < len(s) {
				*i++
				word.WriteByte(s[*i])
			}
		default:
			had = true
			word.WriteByte(c)
		}
	}
	push()
	if len(args) > 0 {
		out = append(out, order{at: from, args: args})
	}
	return out
}

// spot is where a statement stands: the whole site or one location.
type spot struct {
	match string
	any   bool
	path  string // the plain beginning of a path, "" when it is a pattern
	conds []Cond
	exact bool
}

func (p spot) whole() bool { return p.match == "" || p.match == "^/" }

type nginxReader struct {
	t     Taken
	named map[string][]order
	seen  map[int]int // the statement at a line → its place in t.Lines
}

// ReadNginx translates lines of an nginx configuration: a server block, some locations or single lines.
func ReadNginx(text string) *Taken {
	r := &nginxReader{named: map[string][]order{}, seen: map[int]int{}}
	i, at := 0, 1
	all := orders(text[:min(len(text), 1<<20)], &i, &at, 0)
	r.names(all)
	r.block(all, spot{})
	slices.SortStableFunc(r.t.Lines, func(a, b Taking) int { return a.At - b.At })
	return &r.t
}

func (r *nginxReader) names(all []order) {
	for _, o := range all {
		if o.open && len(o.args) == 2 && o.args[0] == "location" && strings.HasPrefix(o.args[1], "@") {
			r.named[o.args[1]] = o.kids
		} else if o.open {
			r.names(o.kids)
		}
	}
}

func (r *nginxReader) say(o order, state string, note Text) {
	text := strings.Join(o.args, " ")
	if o.open {
		text += " { … }"
	}
	// Several statements may stand in one line. The worst of them speaks for the line.
	if i, ok := r.seen[o.at]; ok {
		l := &r.t.Lines[i]
		if !strings.Contains(l.Text, text) && len(l.Text) < 1000 {
			l.Text += "; " + text[:min(len(text), 1000)]
		}
		rank := []string{already, taken, near, left}
		if slices.Index(rank, state) >= slices.Index(rank, l.State) {
			l.State, l.Note = state, note
		}
		return
	}
	r.seen[o.at] = len(r.t.Lines)
	r.t.Lines = append(r.t.Lines, Taking{o.at, text[:min(len(text), 1000)], state, note})
}

func (r *nginxReader) block(all []order, p spot) {
	var allow, deny []string
	var lines []order
	closed := false
	for _, o := range all {
		if len(o.args) == 0 {
			r.block(o.kids, p)
			continue
		}
		a := o.args[1:]
		switch name := strings.ToLower(o.args[0]); name {
		case "server", "http":
			r.block(o.kids, p)
		case "location":
			r.location(o, p)
		case "if":
			r.when(o, p)
		case "return", "rewrite", "break":
			r.move(o, p)
		case "try_files":
			r.try(o, p)
		case "allow", "deny":
			if len(a) != 1 {
				r.say(o, left, noteLeft)
				continue
			}
			if strings.EqualFold(a[0], "all") {
				closed = closed || name == "deny"
				lines = append(lines, o)
				continue
			}
			n, ok := network(a[0])
			if !ok {
				r.say(o, left, noteLeft)
				continue
			}
			if name == "allow" {
				allow = append(allow, n)
			} else {
				deny = append(deny, n)
			}
			lines = append(lines, o)
		case "add_header":
			r.header(o, p)
		case "more_clear_headers", "fastcgi_hide_header", "proxy_hide_header":
			if len(a) != 1 {
				r.say(o, left, noteLeft)
				continue
			}
			r.take(o, Rules{Headers: []Header{{Name: strings.Trim(a[0], "'\""), Files: r.files(p)}}})
		case "expires":
			n, ok := nginxSpan(a)
			if !ok {
				r.say(o, already, noteAlready)
				continue
			}
			f := r.files(p)
			if f == "" {
				f = "^/"
			}
			r.take(o, Rules{Keep: []Keep{{Files: f, Time: n}}})
		case "error_page":
			r.page(o, a, p)
		case "index":
			if !p.whole() {
				r.say(o, left, T("Can only be set for the whole site.", "Yalnızca bütün site için ayarlanabilir."))
				continue
			}
			if slices.Equal(a, []string{"index.php", "index.html", "index.htm"}) || slices.Equal(a, []string{"index.html", "index.htm"}) || len(a) == 1 && a[0] == "index.php" {
				r.say(o, already, noteAlready)
				continue
			}
			r.take(o, Rules{Index: a})
		case "autoindex":
			if len(a) == 1 && a[0] == "on" && p.whole() {
				r.take(o, Rules{List: true})
			} else if len(a) == 1 && a[0] == "off" {
				r.say(o, already, noteAlready)
			} else {
				r.say(o, left, T("Can only be set for the whole site.", "Yalnızca bütün site için ayarlanabilir."))
			}
		case "charset":
			if len(a) == 1 && a[0] != "off" {
				r.take(o, Rules{Charset: strings.ToLower(a[0])})
			} else {
				r.say(o, already, noteAlready)
			}
		case "types":
			t := map[string]string{}
			for _, k := range o.kids {
				if len(k.args) == 0 {
					continue
				}
				for _, e := range k.args[1:] {
					t[strings.ToLower(e)] = strings.ToLower(k.args[0])
				}
			}
			r.take(o, Rules{Types: t})
		case "auth_basic", "auth_basic_user_file":
			r.say(o, left, noteDoor)
		case "proxy_pass", "uwsgi_pass", "grpc_pass":
			r.say(o, left, T("Make a site of the kind “Another address” or “Program” for this.", "Bunun için “Başka adres” ya da “Program” türünde bir site açın."))
		case "set", "map", "geo", "limit_req_zone", "limit_conn_zone", "upstream", "sub_filter", "js_content", "content_by_lua_block", "mirror", "auth_request", "secure_link", "alias", "internal", "limit_except", "satisfy":
			r.say(o, left, noteLeft)
		case "limit_req", "limit_conn", "limit_rate":
			r.say(o, left, T("The Security page has a limit of requests for every visitor.", "Güvenlik sayfasında ziyaretçi başına istek sınırı var."))
		default:
			known := strings.HasPrefix(name, "ssl") || strings.HasPrefix(name, "fastcgi") || strings.HasPrefix(name, "proxy_") || strings.HasPrefix(name, "gzip") || strings.HasPrefix(name, "brotli") || strings.HasPrefix(name, "http2") || strings.HasPrefix(name, "http3") || strings.HasPrefix(name, "keepalive") || strings.HasPrefix(name, "client_") || strings.HasPrefix(name, "open_file") ||
				slices.Contains([]string{"listen", "server_name", "root", "access_log", "error_log", "log_not_found", "include", "server_tokens", "sendfile", "tcp_nopush", "tcp_nodelay", "resolver", "resolver_timeout", "etag", "default_type", "charset_types", "disable_symlinks", "port_in_redirect", "absolute_redirect", "user", "worker_processes", "events", "send_timeout", "merge_slashes", "recursive_error_pages", "uninitialized_variable_warn", "if_modified_since", "types_hash_max_size", "quic_retry"}, name)
			if known {
				r.say(o, already, noteAlready)
			} else {
				r.say(o, left, noteLeft)
			}
		}
	}
	if len(lines) > 0 {
		r.access(lines, allow, deny, closed, p)
	}
}

func (r *nginxReader) access(lines []order, allow, deny []string, closed bool, p spot) {
	mark := func(state string, note Text) {
		for _, o := range lines {
			r.say(o, state, note)
		}
	}
	switch {
	case closed && len(allow) == 0 && !p.whole():
		r.t.Rules.Moves = append(r.t.Rules.Moves, Move{Match: p.match, Any: p.any, Code: 403, If: p.conds})
		mark(taken, Text{})
		return
	case !p.whole() && p.path == "" || len(p.conds) > 0:
		mark(left, T("Addresses together with a pattern of files cannot be taken over. Write a rule for the page under “Who gets in”.", "Adres ile dosya kalıbı birlikte aktarılamıyor. “Kimler girebilir” altında o sayfa için kural yazın."))
		return
	case len(allow) == 0 && len(deny) == 0 && !closed:
		mark(already, T("Everybody gets in anyway.", "Zaten herkes girebiliyor."))
		return
	}
	path := strings.TrimRight(p.path, "/")
	if len(allow) > 0 {
		r.t.Gate = append(r.t.Gate, GateRule{Do: "allow", From: allow, Path: path})
	}
	if closed {
		r.t.Gate = append(r.t.Gate, GateRule{Do: "block", Path: path})
	} else if len(deny) > 0 {
		r.t.Gate = append(r.t.Gate, GateRule{Do: "block", From: deny, Path: path})
	}
	mark(taken, noteGate)
}

func (r *nginxReader) take(o order, one Rules) {
	if err := one.Clean(); err != nil {
		r.say(o, left, AsError(err).Msg)
		return
	}
	r.t.Rules.Add(one)
	r.say(o, taken, Text{})
}

func (r *nginxReader) files(p spot) string {
	if p.whole() {
		return ""
	}
	if p.any {
		return "(?i)" + p.match
	}
	return p.match
}

// nginxPlace reads what stands behind the word location.
func nginxPlace(a []string) (mod, path string) {
	if len(a) == 0 {
		return "", ""
	}
	if path = a[len(a)-1]; len(a) > 1 {
		return a[0], path
	}
	for _, m := range []string{"~*", "^~", "~", "="} {
		if rest, ok := strings.CutPrefix(path, m); ok {
			return m, rest
		}
	}
	return "", path
}

func (r *nginxReader) location(o order, p spot) {
	a := o.args[1:]
	if len(a) == 0 || len(p.conds) > 0 {
		r.say(o, left, noteLeft)
		return
	}
	q := spot{}
	mod, path := nginxPlace(a)
	switch mod {
	case "~", "~*":
		q.match, q.any = path, mod == "~*"
	case "=":
		q.match, q.path, q.exact = "^"+regexp.QuoteMeta(path)+"$", path, true
	default:
		if strings.HasPrefix(path, "@") {
			return // read where it is named
		}
		q.match, q.path = "^"+regexp.QuoteMeta(path), path
	}
	if Pattern("match", q.match) != nil {
		r.say(o, left, Tf("%q is not a pattern this server understands.", "%q bu sunucunun anladığı bir kalıp değil.", path))
		return
	}
	// The usual block that runs PHP says nothing new.
	if slices.ContainsFunc(o.kids, func(k order) bool { return len(k.args) > 0 && k.args[0] == "fastcgi_pass" }) {
		r.say(o, already, T("PHP runs .php files anyway.", ".php dosyalarını zaten PHP çalıştırıyor."))
		return
	}
	if strings.HasPrefix(path, `/\.`) || strings.HasPrefix(path, `\/\.`) || path == "/.well-known/acme-challenge/" {
		r.say(o, already, T("Hidden files stay closed and certificates are fetched anyway.", "Gizli dosyalar zaten kapalı, sertifikalar zaten alınıyor."))
		return
	}
	r.block(o.kids, q)
}

var nginxVars = map[string]string{
	"uri": "path", "document_uri": "path", "request_uri": "path", "host": "host", "http_host": "host", "server_name": "host", "args": "query", "query_string": "query", "request_method": "method",
	"http_user_agent": "agent", "http_referer": "from", "remote_addr": "address", "http_cookie": "cookie", "https": "https", "scheme": "scheme", "server_port": "port", "request": "asked", "http_accept": "accept", "http_x_forwarded_proto": "scheme",
}

func nginxFact(v string) string {
	if n := nginxVars[v]; n != "" {
		return n
	}
	if h, ok := strings.CutPrefix(v, "http_"); ok {
		return "header:" + strings.ReplaceAll(h, "_", "-")
	}
	return ""
}

// when reads if (…) { … }.
func (r *nginxReader) when(o order, p spot) {
	s := strings.TrimSpace(strings.Join(o.args[1:], " "))
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "("), ")"))
	fail := func() {
		r.say(o, left, T("This condition asks about something the panel does not know.", "Bu koşul panelin bilmediği bir şeyi soruyor."))
	}
	q := p
	q.conds = slices.Clone(p.conds)
	if not, rest := strings.HasPrefix(s, "!-"), strings.TrimPrefix(s, "!"); strings.HasPrefix(rest, "-") {
		flag, place, _ := strings.Cut(rest, " ")
		if place = strings.Trim(place, `"'`); place != "$request_filename" && place != "$document_root$uri" {
			fail()
			return
		}
		file, folder := Cond{What: "path", Is: "file", Not: not}, Cond{What: "path", Is: "folder", Not: not}
		switch flag {
		case "-f":
			q.conds = append(q.conds, file)
		case "-d":
			q.conds = append(q.conds, folder)
		case "-e":
			file.Or = !not
			q.conds = append(q.conds, file, folder)
		default:
			fail()
			return
		}
	} else {
		w := o.args[1:]
		if len(w) > 0 {
			w = slices.Clone(w)
			w[0] = strings.TrimPrefix(w[0], "(")
			w[len(w)-1] = strings.TrimSuffix(w[len(w)-1], ")")
			w = slices.DeleteFunc(w, func(x string) bool { return x == "" })
		}
		if len(w) == 0 || !strings.HasPrefix(w[0], "$") || nginxFact(strings.Trim(w[0][1:], "{}")) == "" || len(w) == 2 {
			fail()
			return
		}
		c := Cond{What: nginxFact(strings.Trim(w[0][1:], "{}"))}
		if len(w) == 1 { // is there anything at all
			c.Is, c.Not = "same", true
		} else {
			text := strings.Join(w[2:], " ")
			switch w[1] {
			case "=", "!=":
				c.Is, c.Text, c.Not = "same", text, w[1] == "!="
			case "~", "~*", "!~", "!~*":
				c.Is, c.Text, c.Not, c.Any = "like", text, w[1][0] == '!', strings.HasSuffix(w[1], "*")
			default:
				fail()
				return
			}
		}
		q.conds = append(q.conds, c)
	}
	for _, k := range o.kids {
		if len(k.args) > 0 && slices.Contains([]string{"return", "rewrite", "break"}, k.args[0]) {
			r.move(k, q)
		} else {
			r.say(k, left, noteLeft)
		}
	}
}

var nginxVar = regexp.MustCompile(`\$\{?([a-z_][a-z0-9_]*)\}?`)

// target turns an address of nginx into one of ours. asks tells whether it carries the questions of the visitor itself.
func nginxTarget(to string, caught bool) (out string, asks bool, bad *Text) {
	to = strings.NewReplacer("$is_args$args", "", "?$args", "\x01", "?$query_string", "\x01").Replace(to)
	if rest, ok := strings.CutSuffix(to, "\x01"); ok {
		to, asks = rest, true
	}
	to = strings.ReplaceAll(to, "\x01", "?$args")
	if strings.Contains(to, "$request_uri") {
		asks = true
	}
	out = nginxVar.ReplaceAllStringFunc(to, func(v string) string {
		n := nginxVar.FindStringSubmatch(v)[1]
		if f := nginxFact(n); f != "" {
			return "%{" + f + "}"
		}
		if bad == nil {
			t := Tf("The panel does not know %s.", "Panel %s değerini bilmiyor.", v)
			bad = &t
		}
		return ""
	})
	return out, asks, bad
}

func (r *nginxReader) move(o order, p spot) {
	a := o.args[1:]
	m := Move{Match: p.match, Any: p.any, If: slices.Clone(p.conds)}
	if m.Match == "" {
		m.Match = "^/"
	}
	fail := func(t Text) { r.say(o, left, t) }
	switch o.args[0] {
	case "break":
		m.Code = Stay
	case "return":
		if len(a) == 1 && urlStart.MatchString(a[0]) {
			a = []string{"302", a[0]}
		}
		n := 0
		if len(a) > 0 {
			n, _ = strconv.Atoi(a[0])
		}
		if n == 444 {
			n = 403
		}
		if n < 300 || !slices.Contains(MoveCodes, n) || n < 400 && len(a) != 2 {
			fail(Tf("The answer %s is not possible here.", "%s yanıtı burada verilemez.", strings.Join(a, " ")))
			return
		}
		m.Code = n
		if n < 400 {
			to, asks, bad := nginxTarget(a[1], false)
			if bad != nil {
				fail(*bad)
				return
			}
			// $1 may come from the condition in front of it
			if len(m.If) > 0 && m.If[len(m.If)-1].Is == "like" && groups(m.If[len(m.If)-1].Text) > 0 {
				to = regexp.MustCompile(`\$([1-9])`).ReplaceAllString(to, "%{$1}")
			}
			m.To = to
			if !asks {
				m.Query = "drop"
			}
			if strings.Contains(to, "?") {
				m.Query = ""
			}
		}
	case "rewrite":
		if len(a) < 2 {
			fail(noteLeft)
			return
		}
		if p.match != "" {
			m.If = append(m.If, Cond{What: "path", Is: "like", Text: p.match, Any: p.any})
			// The parts belong to the pattern of the rewrite, not to this question.
		}
		m.Match, m.Any = a[0], false
		if rest, ok := strings.CutPrefix(m.Match, "(?i)"); ok {
			m.Match, m.Any = rest, true
		}
		flag := ""
		if len(a) > 2 {
			flag = a[2]
		}
		to, asks, bad := nginxTarget(a[1], true)
		if bad != nil {
			fail(*bad)
			return
		}
		if rest, ok := strings.CutSuffix(to, "?"); ok {
			to, m.Query = rest, "drop"
		} else if asks || strings.Contains(to, "?") {
			m.Query = "add"
			if !strings.Contains(to, "?") {
				m.Query = ""
			}
		}
		m.To = to
		switch flag {
		case "permanent":
			m.Code = 301
		case "redirect":
			m.Code = 302
		case "":
			m.On = true
		}
		if urlStart.MatchString(to) || strings.HasPrefix(to, "%{scheme}://") {
			m.On = false
			if m.Code == 0 {
				m.Code = 302
			}
		}
	}
	if httpsOnly(&m) || m.Code >= 301 && m.Code <= 308 && len(m.If) == 0 && m.Match == "^/" && m.To == "https://%{host}%{path}" {
		r.t.HTTPS = true
		r.say(o, taken, noteHTTPS)
		return
	}
	if err := (&Rules{Moves: []Move{m}}).Clean(); err != nil {
		fail(AsError(err).Msg)
		return
	}
	r.t.Rules.Moves = append(r.t.Rules.Moves, m)
	r.say(o, taken, Text{})
}

func (r *nginxReader) try(o order, p spot) {
	a := o.args[1:]
	if len(a) == 0 {
		r.say(o, left, noteLeft)
		return
	}
	last := a[len(a)-1]
	var conds []Cond
	for _, t := range a[:len(a)-1] {
		switch t {
		case "$uri":
			conds = append(conds, Cond{What: "path", Is: "file", Not: true})
		case "$uri/":
			conds = append(conds, Cond{What: "path", Is: "folder", Not: true})
		case "$uri.html":
			// Static sites find page.html behind /page anyway.
		case "$uri/index.html", "$uri/index.php":
		default:
			r.say(o, left, noteLeft)
			return
		}
	}
	if strings.HasPrefix(last, "=") {
		r.say(o, already, noteAlready)
		return
	}
	p.conds = append(slices.Clone(p.conds), conds...)
	if strings.HasPrefix(last, "@") {
		kids, ok := r.named[last]
		if !ok || slices.ContainsFunc(kids, func(k order) bool { return len(k.args) > 0 && strings.HasSuffix(k.args[0], "_pass") }) {
			r.say(o, left, noteLeft)
			return
		}
		r.say(o, taken, Text{})
		if p.whole() {
			p.match = ""
		}
		r.block(kids, p)
		return
	}
	to, asks, bad := nginxTarget(last, false)
	if bad != nil {
		r.say(o, left, *bad)
		return
	}
	m := Move{Match: p.match, Any: p.any, If: p.conds, To: to}
	if m.Match == "" {
		m.Match = "^/"
	}
	_ = asks // without its own questions the address keeps those of the visitor, which is what everybody means
	if err := (&Rules{Moves: []Move{m}}).Clean(); err != nil {
		r.say(o, left, AsError(err).Msg)
		return
	}
	r.t.Rules.Moves = append(r.t.Rules.Moves, m)
	r.say(o, taken, Text{})
}

func (r *nginxReader) header(o order, p spot) {
	a := o.args[1:]
	if len(a) > 2 && a[len(a)-1] == "always" {
		a = a[:len(a)-1]
	}
	if len(a) != 2 || a[1] == "" {
		r.say(o, left, noteLeft)
		return
	}
	r.take(o, Rules{Headers: []Header{{Name: a[0], Value: a[1], Files: r.files(p)}}})
}

func (r *nginxReader) page(o order, a []string, p spot) {
	if len(a) < 2 || !p.whole() || !strings.HasPrefix(a[len(a)-1], "/") || strings.Contains(a[len(a)-1], "$") {
		r.say(o, left, T("Only a page of the site itself can be an error page.", "Hata sayfası yalnızca sitenin kendi sayfası olabilir."))
		return
	}
	for _, c := range a[:len(a)-1] {
		if slices.Contains([]string{"400", "401", "403", "404", "410", "500", "502", "503", "504"}, c) {
			if r.t.Pages == nil {
				r.t.Pages = map[string]string{}
			}
			r.t.Pages[c] = a[len(a)-1]
		}
	}
	r.say(o, taken, notePages)
}

var nginxTime = regexp.MustCompile(`(\d+)([yMwdhms]?)`)

func nginxSpan(a []string) (int, bool) {
	if len(a) == 0 || a[0] == "off" {
		return 0, false
	}
	s := a[len(a)-1]
	switch {
	case s == "max":
		return 10 * 365 * 86400, true
	case s == "epoch" || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "@"):
		return 0, true
	}
	n, found := 0, false
	for _, m := range nginxTime.FindAllStringSubmatch(s, -1) {
		v, err := strconv.Atoi(m[1])
		if err != nil || v > 1e9 {
			return 0, false
		}
		n += v * map[string]int{"y": 31536000, "M": 2592000, "w": 604800, "d": 86400, "h": 3600, "m": 60, "s": 1, "": 1}[m[2]]
		found = true
	}
	return n, found
}

// Seconds reads a time such as 30d, 12h or 3600.
func Seconds(s string) (int, bool) {
	if !regexp.MustCompile(`^(?:\d{1,9}[yMwdhms]?)+$`).MatchString(s) {
		return 0, false
	}
	return nginxSpan([]string{s})
}

var (
	likeNginx  = regexp.MustCompile(`(?m)^\s*(?:location|server|rewrite|return|add_header|expires|try_files|if\s*\(|deny|allow|error_page|index)\b[^\n]*[;{]\s*(?:#.*)?$`)
	likeApache = regexp.MustCompile(`(?mi)^\s*(?:Rewrite(?:Engine|Rule|Cond|Base)|Redirect(?:Match|Permanent)?|<IfModule|<Files|Order|Header|Expires|php_(?:value|flag)|AddType|AddHandler|Options|ErrorDocument|DirectoryIndex|Require)\b`)
)

// ReadRules finds out what kind of file it is and translates it.
func ReadRules(text, folder string) (kind string, t *Taken) {
	if len(likeNginx.FindAllString(text, 50)) > len(likeApache.FindAllString(text, 50)) {
		return "nginx", ReadNginx(text)
	}
	return "htaccess", ReadHtaccess(text, folder)
}
