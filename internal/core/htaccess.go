package core

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Taken is what a file with rules of another server means here.
type Taken struct {
	Rules Rules             `json:"rules,omitzero"`
	Gate  []GateRule        `json:"gate,omitempty"`  // who may open what
	Pages map[string]string `json:"pages,omitempty"` // own error pages
	Ini   map[string]string `json:"ini,omitempty"`   // settings of PHP
	Size  PHP               `json:"size,omitzero"`   // those with a field of their own: memory, uploads, time
	PHP   string            `json:"php,omitempty"`   // the version the file asks for
	HTTPS bool              `json:"https,omitempty"` // everybody goes to https
	Lines []Taking          `json:"lines"`
	Open  []string          `json:"-"` // files everybody may have although the folder is shut
}

// Taking is one line of the file and what became of it.
type Taking struct {
	At    int    `json:"at"`
	Text  string `json:"text"`
	State string `json:"state"` // taken, already (the panel does it anyway) or left
	Note  Text   `json:"note,omitzero"`
}

// Left counts the lines that could not be translated.
func (t *Taken) Left() (n int) {
	for _, l := range t.Lines {
		if l.State == "left" {
			n++
		}
	}
	return n
}

// More tells whether there is something to take over beyond the usual last rule of PHP programs, which leads everything that
// is no file to index.php.
func (t *Taken) More() bool {
	x := *t
	x.Rules.Moves = slices.DeleteFunc(slices.Clone(t.Rules.Moves), func(m Move) bool {
		return m.Front() || m.Code == Stay && m.Match == `^/index\.php$`
	})
	return x.Something()
}

// Touches gives a function that tells whether something in the file may decide about a file that is there: refuse it, ask for
// a password, send the visitor on or show something else. When in doubt it says yes.
func (t *Taken) Touches() func(path string) bool {
	if slices.ContainsFunc(t.Lines, func(l Taking) bool { return (l.State == left || l.Note == noteSkip) && decides(l.Text) }) {
		return func(string) bool { return true }
	}
	var moves []func(string) bool
	for _, m := range t.Rules.Active() {
		if f := m.touches(); f != nil {
			moves = append(moves, f)
		}
	}
	return func(path string) bool {
		return slices.ContainsFunc(t.Gate, func(g GateRule) bool {
			return g.Path == "" || path == g.Path || strings.HasPrefix(path, strings.TrimSuffix(g.Path, "/")+"/")
		}) || slices.ContainsFunc(moves, func(f func(string) bool) bool { return f(path) })
	}
}

// decides tells whether a line nobody could translate is about who gets a file or where an address leads.
func decides(line string) bool {
	w := words(strings.TrimPrefix(line, "<"))
	if len(w) == 0 {
		return false
	}
	name := strings.ToLower(w[0])
	if name == "rewriterule" && len(w) > 2 && w[2] == "-" {
		// Without a new address only these do more than to set a value.
		return slices.ContainsFunc(flags(w[3:]), func(f string) bool {
			k, _, _ := strings.Cut(strings.ToUpper(f), "=")
			return slices.Contains([]string{"F", "FORBIDDEN", "G", "GONE", "R", "REDIRECT", "H", "HANDLER", "P", "PROXY"}, k)
		})
	}
	return slices.ContainsFunc([]string{"rewriterule", "redirect", "auth", "require", "deny", "allow", "order", "satisfy", "sethandler", "limit"}, func(p string) bool { return strings.HasPrefix(name, p) })
}

// touches is nil for a rule that never changes anything for a file that is there.
func (m *Move) touches() func(path string) bool {
	if m.Code == Stay {
		return nil
	}
	for i, c := range m.If {
		alone := !c.Or && (i == 0 || !m.If[i-1].Or)
		if alone && c.What == "path" && (c.Is == "file" && c.Not || c.Is == "folder" && !c.Not) {
			return nil // only for what is no file
		}
	}
	p := m.Match
	if m.Any {
		p = "(?i)" + p
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return func(string) bool { return true }
	}
	return func(path string) bool { return re.MatchString(path) != m.Not }
}

// Something tells whether there is anything to take over.
func (t *Taken) Something() bool {
	return !t.Rules.Empty() || len(t.Gate) > 0 || len(t.Pages) > 0 || len(t.Ini) > 0 || !reflect.DeepEqual(t.Size, PHP{}) || t.HTTPS
}

// Clean drops what does not pass the checks of a site and says so at its line.
func (t *Taken) Clean() error {
	if err := t.Rules.Clean(); err != nil {
		return err
	}
	g := Gate{Rules: t.Gate}
	if err := g.clean(); err != nil {
		return err
	}
	t.Gate = g.Rules
	return nil
}

// ini keeps a setting of PHP, those the panel has a field for in that field.
func (t *Taken) ini(k, v string) error {
	n := megabytes(v)
	plain, _ := strconv.Atoi(v)
	switch k {
	case "memory_limit":
		if n < 1 { // -1 means no limit
			n = 1024
		}
		t.Size.Memory = n
	case "upload_max_filesize", "post_max_size":
		t.Size.Upload = max(t.Size.Upload, n)
	case "max_execution_time", "max_input_time":
		t.Size.Time = max(t.Size.Time, plain)
	case "max_input_vars":
		t.Size.Vars = plain
	case "display_errors":
		t.Size.Errors = slices.Contains([]string{"1", "on", "true", "yes"}, strings.ToLower(v))
	default:
		p := PHP{Ini: map[string]string{k: v}}
		if err := p.extras(); err != nil {
			return err
		}
		if t.Ini == nil {
			t.Ini = map[string]string{}
		}
		t.Ini[k] = v
	}
	return nil
}

// megabytes reads a size of PHP such as 256M or 1G.
func megabytes(s string) int {
	s = strings.ToUpper(strings.TrimSpace(s))
	by := 1.0 / (1 << 20)
	for u, f := range map[string]float64{"K": 1.0 / 1024, "M": 1, "G": 1024} {
		if x, ok := strings.CutSuffix(s, u); ok {
			s, by = x, f
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1<<40 {
		return 0
	}
	return int(float64(n)*by + 0.999)
}

var (
	noteLeft    = T("This panel has nothing like it.", "Bu panelde karşılığı yok.")
	noteAlready = T("The panel does this anyway.", "Panel bunu zaten yapıyor.")
	noteHTTPS   = T("Becomes the switch “Always encrypted”.", "“Her zaman şifreli” seçeneği olur.")
	noteGate    = T("Becomes a rule under “Who gets in”.", "“Kimler girebilir” altında bir kural olur.")
	notePages   = T("Becomes an own error page.", "Özel hata sayfası olur.")
	notePHP     = T("Becomes a setting of PHP.", "PHP ayarı olur.")
	noteDoor    = T("Set the password again under Security, for the whole site or one folder.", "Parolayı Güvenlik sayfasında yeniden belirleyin; bütün site ya da tek klasör için.")
	noteSkip    = T("Meant for a server without that module.", "O modülü olmayan sunucular için yazılmış.")
)

const (
	taken   = "taken"
	already = "already"
	left    = "left"
)

// scope is a block such as <Files "x"> with what was said in it about who gets in.
type scope struct {
	name  string
	files string // regular expression for the path
	bad   bool   // nothing in it can be taken
	skip  bool   // not meant for this server
	allow []string
	deny  []string
	all   string // deny or grant
	only  bool   // Require ip: nobody else
	lines []int
}

type reader struct {
	t      Taken
	folder string // "" or /blog
	base   string
	on     bool // RewriteEngine
	conds  []Cond
	odd    *Text // why the conditions so far cannot be taken
	held   []int // the lines of these conditions
	stack  []scope
	text   map[int]string
	seen   map[int]int // the number of a line → its place in t.Lines
	skips  int         // rules a rule with [S=n] would jump over
	server bool        // stands in the settings of the server, where patterns see the whole path
}

// ReadHtaccess translates a .htaccess file that lies in folder ("" for the main folder of the site).
func ReadHtaccess(text, folder string) *Taken {
	r := &reader{folder: strings.TrimRight(folder, "/"), text: map[int]string{}, seen: map[int]int{}, on: true, stack: []scope{{}}}
	r.base = r.folder
	raw := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r", ""), "\n")
	for i := 0; i < len(raw) && i < 5000; i++ {
		at, l := i+1, strings.TrimSpace(raw[i])
		for strings.HasSuffix(l, `\`) && i+1 < len(raw) {
			i++
			l = strings.TrimSuffix(l, `\`) + " " + strings.TrimSpace(raw[i])
		}
		if l == "" || l[0] == '#' {
			continue
		}
		r.text[at] = l[:min(len(l), 1000)]
		r.line(at, l)
	}
	for len(r.stack) > 1 {
		r.close()
	}
	r.access(&r.stack[0])
	r.finish()
	return &r.t
}

func (r *reader) say(at int, state string, note Text) {
	if i, ok := r.seen[at]; ok {
		r.t.Lines[i].State, r.t.Lines[i].Note = state, note
		return
	}
	r.seen[at] = len(r.t.Lines)
	r.t.Lines = append(r.t.Lines, Taking{at, r.text[at], state, note})
}

func (r *reader) top() *scope { return &r.stack[len(r.stack)-1] }

// words cuts a line the way Apache does.
func words(l string) (out []string) {
	for l = strings.TrimSpace(l); l != ""; l = strings.TrimSpace(l) {
		var b strings.Builder
		q := byte(0)
		if l[0] == '"' || l[0] == '\'' {
			q, l = l[0], l[1:]
		}
		i := 0
		for ; i < len(l); i++ {
			c := l[i]
			if c == '\\' && i+1 < len(l) && (l[i+1] == '\\' || q != 0 && l[i+1] == q || q == 0 && l[i+1] == ' ') {
				if l[i+1] == '\\' && q == 0 {
					b.WriteByte(c) // a pattern without quotes keeps both
				}
				i++
				b.WriteByte(l[i])
				continue
			}
			if q != 0 && c == q || q == 0 && (c == ' ' || c == '\t') {
				break
			}
			b.WriteByte(c)
		}
		out = append(out, b.String())
		l = l[min(i+1, len(l)):]
	}
	return out
}

func (r *reader) line(at int, l string) {
	if strings.HasPrefix(l, "</") {
		if len(r.stack) > 1 {
			r.close()
		}
		return
	}
	if l[0] == '<' {
		r.open(at, strings.TrimSuffix(strings.TrimSpace(l[1:]), ">"))
		return
	}
	s := r.top()
	if s.skip {
		r.say(at, already, noteSkip)
		return
	}
	if s.bad {
		r.say(at, left, Tf("Stands inside <%s>, which this panel does not have.", "Bu panelde olmayan <%s> bloğunun içinde.", s.name))
		return
	}
	w := words(l)
	if len(w) == 0 { // a \ that joins two empty lines
		return
	}
	name, a := strings.ToLower(w[0]), w[1:]
	if len(a) == 0 {
		r.say(at, left, noteLeft)
		return
	}
	r.word(at, name, a)
}

func (r *reader) open(at int, l string) {
	w := words(l)
	if len(w) == 0 {
		w = []string{""}
	}
	s := scope{name: w[0]}
	up := r.top()
	s.skip, s.bad, s.files = up.skip, up.bad, up.files
	arg := ""
	if len(w) > 1 {
		arg = w[len(w)-1]
	}
	switch strings.ToLower(w[0]) {
	case "ifmodule":
		s.skip = s.skip || strings.HasPrefix(arg, "!")
		// Orders for LiteSpeed's cache have no meaning elsewhere, everything else is read.
	case "ifversion", "ifdefine":
		s.skip = true
	case "files", "filesmatch":
		p := arg
		if strings.EqualFold(w[0], "files") && (len(w) < 3 || w[1] != "~") {
			p = "^" + strings.NewReplacer(`\*`, "[^/]*", `\?`, "[^/]").Replace(regexp.QuoteMeta(arg)) + "$"
		}
		s.files = r.fileMatch(p)
		if s.bad = s.bad || Pattern("files", s.files) != nil || up.files != ""; s.bad {
			r.say(at, left, noteLeft)
		}
	case "if":
		p, ok := strings.CutPrefix(arg, "%{REQUEST_URI} =~ m#")
		p, end := strings.CutSuffix(p, "#")
		s.files = strings.ReplaceAll(p, `\#`, "#")
		if s.bad = s.bad || !ok || !end || r.folder != "" || Pattern("files", s.files) != nil || up.files != ""; s.bad {
			r.say(at, left, noteLeft)
		}
	case "limit", "limitexcept", "requireany", "requireall":
		// <Limit GET POST> around the usual lines says nothing more than the lines alone. For single kinds of requests it does.
		if n := strings.ToLower(w[0]); n == "limitexcept" || n == "limit" && !(slices.Contains(w, "GET") && slices.Contains(w, "POST")) {
			s.bad = true
			r.say(at, left, T("Rules for a kind of request can be written under “Who gets in”.", "Tek bir istek türü için kural “Kimler girebilir” altında yazılabilir."))
		}
	default:
		s.bad = true
		r.say(at, left, noteLeft)
	}
	r.stack = append(r.stack, s)
}

func (r *reader) close() {
	s := r.stack[len(r.stack)-1]
	r.stack = r.stack[:len(r.stack)-1]
	if up := r.top(); s.files == up.files { // a block that only groups lines
		up.allow, up.deny, up.lines = append(up.allow, s.allow...), append(up.deny, s.deny...), append(up.lines, s.lines...)
		up.all, up.only = cmp.Or(s.all, up.all), up.only || s.only
		return
	}
	r.access(&s)
}

// alternatives cuts a pattern at every | that stands outside of brackets.
func alternatives(p string) []string {
	var out []string
	depth, class, from := 0, false, 0
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '\\':
			i++
		case class:
			class = c != ']'
		case c == '[':
			class = true
			if i+1 < len(p) && p[i+1] == ']' || strings.HasPrefix(p[i+1:], "^]") {
				i += 1 + strings.Count(p[i+1:min(i+2, len(p))], "^")
			}
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '|' && depth == 0:
			out, from = append(out, p[from:i]), i+1
		}
	}
	return append(out, p[from:])
}

func each(p string, f func(string) string) string {
	all := alternatives(p)
	for i := range all {
		all[i] = f(all[i])
	}
	if s := strings.Join(all, "|"); len(all) == 1 || s == p {
		return s
	}
	return strings.Join(all, "|")
}

// fileMatch turns a pattern for the name of a file into one for the path.
func (r *reader) fileMatch(p string) string {
	in := regexp.QuoteMeta(r.folder)
	if rest, ok := strings.CutPrefix(p, "(?i)"); ok { // it stays in front, or a ^ behind it would never fit
		return "(?i)" + r.fileMatch(rest)
	}
	return each(p, func(a string) string {
		if !strings.HasSuffix(a, "$") || strings.HasSuffix(a, `\$`) {
			a += "[^/]*$"
		}
		switch rest, fixed := strings.CutPrefix(a, "^"); {
		case fixed && in == "":
			return "/" + rest
		case fixed:
			return "^" + in + "/(?:.*/)?" + rest
		case in != "":
			return "^" + in + "/.*" + rest
		}
		return a
	})
}

// pathMatch turns the pattern of a RewriteRule, which sees the address below the folder, into one for the whole path.
func (r *reader) pathMatch(p string) string {
	in := regexp.QuoteMeta(r.folder) + "/"
	return each(p, func(a string) string {
		switch {
		case r.server && strings.HasPrefix(a, "^/?"):
			return "^/" + a[3:]
		case r.server && a != "" && a != "^":
			return a
		case a == "" || a == "^":
			return "^" + in
		case r.folder == "" && strings.HasPrefix(a, "(?:^|/)"):
			return "/" + a[7:]
		case strings.HasPrefix(a, "^"):
			return "^" + in + a[1:]
		case strings.HasPrefix(a, ".") || strings.HasPrefix(a, "(.*") || strings.HasPrefix(a, "(.+"):
			return "^" + in + a
		case r.folder == "" && (strings.HasPrefix(a, `\.`) || a[0] >= 'a' && a[0] <= 'z' || a[0] >= 'A' && a[0] <= 'Z' || a[0] >= '0' && a[0] <= '9'):
			return a
		}
		return "^" + in + ".*?" + a
	})
}

func (r *reader) word(at int, name string, a []string) {
	s := r.top()
	switch name {
	case "rewriteengine":
		r.on = strings.EqualFold(a[0], "on")
		r.say(at, already, Text{})
	case "rewritebase":
		r.base = "/" + strings.Trim(a[0], "/")
		if r.base == "/" {
			r.base = ""
		}
		r.say(at, already, Text{})
	case "rewriteoptions", "rewritelog", "rewriteloglevel":
		r.say(at, already, noteAlready)
	case "rewritecond":
		r.cond(at, a)
	case "rewriterule":
		r.rule(at, a)
	case "redirect", "redirectpermanent", "redirecttemp", "redirectmatch":
		r.redirect(at, name, a)
	case "errordocument":
		if len(a) == 2 && strings.HasPrefix(a[1], "/") && slices.Contains([]string{"400", "401", "403", "404", "410", "500", "502", "503", "504"}, a[0]) {
			if r.t.Pages == nil {
				r.t.Pages = map[string]string{}
			}
			r.t.Pages[a[0]] = a[1]
			r.say(at, taken, notePages)
			return
		}
		r.say(at, left, T("Only a page of the site itself can be an error page.", "Hata sayfası yalnızca sitenin kendi sayfası olabilir."))
	case "header":
		r.header(at, s, a)
	case "fileetag":
		r.say(at, already, noteAlready)
	case "expiresactive":
		r.say(at, already, Text{})
	case "expiresdefault", "expiresbytype":
		k := Keep{Files: s.files}
		when := a[len(a)-1]
		if name == "expiresbytype" {
			if len(a) < 2 || s.files != "" {
				r.say(at, left, noteLeft)
				return
			}
			k = Keep{Type: strings.ToLower(a[0])}
			when = strings.Join(a[1:], " ")
		} else {
			when = strings.Join(a, " ")
			if k.Files == "" {
				k.Files = "^" + regexp.QuoteMeta(r.folder) + "/"
			}
		}
		n, ok := span(when)
		if !ok {
			r.say(at, left, T("This time counts from the day the file was changed, which is not possible here.", "Bu süre dosyanın değiştiği günden sayılıyor; burada olmaz."))
			return
		}
		k.Time = n
		r.t.Rules.Add(Rules{Keep: []Keep{k}})
		r.say(at, taken, Text{})
	case "directoryindex":
		if r.folder != "" || s.files != "" {
			r.say(at, left, T("Can only be set for the whole site.", "Yalnızca bütün site için ayarlanabilir."))
			return
		}
		r.t.Rules.Index = a
		r.say(at, taken, Text{})
	case "options":
		r.options(at, a)
	case "adddefaultcharset":
		if strings.EqualFold(a[0], "off") {
			r.say(at, already, noteAlready)
			return
		}
		if strings.EqualFold(a[0], "on") {
			a[0] = "iso-8859-1"
		}
		r.t.Rules.Charset = strings.ToLower(a[0])
		r.say(at, taken, Text{})
	case "addcharset":
		r.say(at, left, T("AddDefaultCharset sets it for the whole site.", "AddDefaultCharset bunu bütün site için ayarlar."))
	case "addtype", "addhandler", "sethandler", "forcetype":
		if v := phpIn(a[0]); v != "" || strings.Contains(strings.ToLower(a[0]), "php") {
			if v == "" || s.files != "" && !strings.Contains(s.files, "php") {
				r.say(at, already, T("PHP runs .php files. The version is chosen in the settings of the site.", ".php dosyalarını PHP çalıştırır. Sürümü sitenin ayarlarında seçilir."))
				return
			}
			r.t.PHP = v
			r.say(at, already, Tf("Asks for PHP %s. The version is chosen in the settings of the site.", "PHP %s istiyor. Sürümü sitenin ayarlarında seçilir.", v))
			return
		}
		if name != "addtype" || len(a) < 2 {
			r.say(at, left, noteLeft)
			return
		}
		for _, e := range a[1:] {
			e = strings.ToLower(strings.TrimPrefix(e, "."))
			r.t.Rules.Add(Rules{Types: map[string]string{e: strings.ToLower(a[0])}})
		}
		r.say(at, taken, Text{})
	case "php_value", "php_flag", "php_admin_value", "php_admin_flag":
		if len(a) != 2 {
			r.say(at, left, noteLeft)
			return
		}
		if err := r.t.ini(strings.ToLower(a[0]), a[1]); err != nil {
			r.say(at, left, AsError(err).Msg)
			return
		}
		r.say(at, taken, notePHP)
	case "addoutputfilterbytype", "addoutputfilter", "setoutputfilter", "deflatecompressionlevel", "browsermatch", "mod_gzip_on", "mod_gzip_item_include", "mod_gzip_item_exclude", "mod_gzip_dechunk", "brotlicompressionquality":
		r.say(at, already, T("Pages are sent compressed anyway.", "Sayfalar zaten sıkıştırılarak gönderiliyor."))
	case "serversignature", "contentdigest", "limitrequestbody", "addencoding":
		r.say(at, already, noteAlready)
	case "order":
		s.lines = append(s.lines, at)
	case "allow", "deny":
		if len(a) < 2 || !strings.EqualFold(a[0], "from") {
			r.say(at, left, noteLeft)
			return
		}
		r.from(at, s, name == "allow", a[1:])
	case "require":
		r.require(at, s, a)
	case "satisfy":
		s.lines = append(s.lines, at)
	case "authtype", "authname", "authuserfile", "authgroupfile", "authbasicprovider":
		r.say(at, left, noteDoor)
	case "setenv", "setenvif", "setenvifnocase", "requestheader", "passenv", "unsetenv":
		if strings.Contains(strings.ToLower(strings.Join(a, " ")), "authorization") {
			r.say(at, already, T("PHP gets this line anyway.", "PHP bu satırı zaten alıyor."))
			return
		}
		r.say(at, left, noteLeft)
	default:
		r.say(at, left, noteLeft)
	}
}

var phpVersion = regexp.MustCompile(`php-?([5-8])\.?([0-9])`)

// phpIn finds the version in the names cPanel, Plesk and others give their PHP: application/x-httpd-ea-php81___lsphp.
func phpIn(s string) string {
	m := phpVersion.FindStringSubmatch(strings.ToLower(s))
	if m == nil {
		return ""
	}
	return m[1] + "." + m[2]
}

func (r *reader) options(at int, a []string) {
	state, note := already, noteAlready
	for _, o := range a {
		switch strings.ToLower(o) {
		case "indexes", "+indexes", "all", "+all":
			if r.folder != "" {
				state, note = left, T("Can only be set for the whole site.", "Yalnızca bütün site için ayarlanabilir.")
				continue
			}
			r.t.Rules.List = true
			state, note = taken, Text{}
		case "-indexes":
			r.t.Rules.List = false
		case "+execcgi", "execcgi", "+includes", "includes", "+multiviews", "multiviews", "+includesnoexec":
			state, note = left, noteLeft
		}
	}
	r.say(at, state, note)
}

var spanWord = regexp.MustCompile(`(\d+)\s*(year|month|week|day|hour|minute|second)s?`)

// span reads "access plus 1 month" and A2592000.
func span(s string) (int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if n, ok := strings.CutPrefix(s, "a"); ok {
		if v, err := strconv.Atoi(n); err == nil && v >= 0 {
			return v, true
		}
	}
	if strings.HasPrefix(s, "m") {
		return 0, false
	}
	if s == "access" || s == "now" {
		return 0, true
	}
	total, found := 0, false
	for _, m := range spanWord.FindAllStringSubmatch(s, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || n > 1e9 {
			return 0, false
		}
		total += n * map[string]int{"year": 31536000, "month": 2592000, "week": 604800, "day": 86400, "hour": 3600, "minute": 60, "second": 1}[m[2]]
		found = true
	}
	return total, found
}

func (r *reader) header(at int, s *scope, a []string) {
	if len(a) > 0 && (strings.EqualFold(a[0], "always") || strings.EqualFold(a[0], "onsuccess")) {
		a = a[1:]
	}
	if len(a) < 2 {
		r.say(at, left, noteLeft)
		return
	}
	h := Header{Name: a[1], Files: s.files}
	if h.Files == "" && r.folder != "" {
		h.Files = "^" + regexp.QuoteMeta(r.folder) + "/"
	}
	switch strings.ToLower(a[0]) {
	case "set", "add", "append", "merge", "setifempty":
		if len(a) < 3 || a[2] == "" || len(a) > 3 {
			r.say(at, left, T("Depends on something the panel does not know.", "Panelin bilmediği bir koşula bağlı."))
			return
		}
		h.Value = strings.ReplaceAll(a[2], "%%", "%")
	case "unset":
		if n := strings.ToLower(h.Name); n == "etag" || n == "server" {
			r.say(at, already, noteAlready)
			return
		}
	default:
		r.say(at, left, noteLeft)
		return
	}
	one := Rules{Headers: []Header{h}}
	if err := one.Clean(); err != nil {
		r.say(at, left, AsError(err).Msg)
		return
	}
	r.t.Rules.Add(one)
	r.say(at, taken, Text{})
}

// Who gets in

func (r *reader) from(at int, s *scope, in bool, who []string) {
	for _, w := range who {
		if strings.EqualFold(w, "all") {
			s.all = map[bool]string{true: "grant", false: "deny"}[in]
			if in && len(s.allow) == 0 && len(s.deny) > 0 {
				s.all = ""
			}
			continue
		}
		n, ok := network(w)
		if !ok {
			r.say(at, left, T("Only addresses can be named here, not names or variables.", "Burada yalnızca adres yazılabilir, ad ya da değişken yazılamaz."))
			return
		}
		if in {
			s.allow = append(s.allow, n)
		} else {
			s.deny = append(s.deny, n)
		}
	}
	s.lines = append(s.lines, at)
}

// network reads 203.0.113.7, 203.0.113.0/24, 203.0.113.0/255.255.255.0 and the short 203.0.113.
func network(w string) (string, bool) {
	if head, mask, ok := strings.Cut(w, "/"); ok && strings.Contains(mask, ".") {
		bits := 0
		for _, p := range strings.Split(mask, ".") {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 || n > 255 {
				return "", false
			}
			bits += strings.Count(strconv.FormatInt(int64(n), 2), "1")
		}
		w = head + "/" + strconv.Itoa(bits)
	}
	if p := strings.Split(strings.TrimSuffix(w, "."), "."); !strings.ContainsAny(w, "/:") && len(p) < 4 && len(p) > 0 && p[0] != "" {
		n := len(p)
		for len(p) < 4 {
			p = append(p, "0")
		}
		w = strings.Join(p, ".") + "/" + strconv.Itoa(n*8)
	}
	n, err := Net("from", w)
	return n, err == nil
}

func (r *reader) require(at int, s *scope, a []string) {
	not := strings.EqualFold(a[0], "not")
	if not {
		a = a[1:]
	}
	if len(a) == 0 {
		r.say(at, left, noteLeft)
		return
	}
	switch what := strings.ToLower(a[0]); {
	case what == "all" && len(a) == 2:
		s.all = map[bool]string{true: "grant", false: "deny"}[strings.EqualFold(a[1], "granted") != not]
		s.lines = append(s.lines, at)
	case what == "ip" && len(a) > 1:
		r.from(at, s, !not, a[1:])
		s.only = s.only || !not
	case what == "valid-user" || what == "user" || what == "group":
		r.say(at, left, noteDoor)
	default:
		r.say(at, left, noteLeft)
	}
}

// access turns what a block says about visitors into rules.
func (r *reader) access(s *scope) {
	if len(s.lines) == 0 {
		return
	}
	mark := func(state string, note Text) {
		for _, at := range s.lines {
			r.say(at, state, note)
		}
	}
	closed := len(s.allow) == 0 && s.all == "deny"
	if len(s.allow) == 0 && len(s.deny) == 0 && !closed {
		if s.files != "" {
			r.t.Open = append(r.t.Open, s.files)
		}
		mark(already, T("Everybody gets in anyway.", "Zaten herkes girebiliyor."))
		return
	}
	if s.files != "" && closed {
		r.t.Rules.Moves = append(r.t.Rules.Moves, Move{Match: s.files, Code: 403, Any: false})
		mark(taken, Text{})
		return
	}
	path := r.folder
	if s.files != "" {
		// A single file by its plain name
		m := regexp.MustCompile(`^(?:/|\^` + regexp.QuoteMeta(regexp.QuoteMeta(r.folder)) + `/\(\?:\.\*/\)\?)((?:[A-Za-z0-9_-]|\\\.)+)\$$`).FindStringSubmatch(s.files)
		if m == nil && len(s.allow) > 0 && (s.only || s.all == "deny") {
			if one, ok := onlyFrom(Move{Match: s.files}, s.allow); ok {
				r.t.Rules.Moves = append(r.t.Rules.Moves, one)
				mark(taken, T("Becomes a rule for these addresses.", "Bu adresler için bir kural olur."))
				return
			}
		}
		if m == nil && r.server { // better too few visitors than too many
			r.t.Rules.Moves = append(r.t.Rules.Moves, Move{Match: s.files, Code: 403})
			mark(near, T("This network cannot be written here. So that nobody else gets in, these addresses are closed.", "Bu ağ burada yazılamıyor. Başkası girmesin diye bu adresler kapatılır."))
			return
		}
		if m == nil {
			mark(left, T("Addresses together with a pattern of files cannot be taken over. Write a rule for the page under “Who gets in”.", "Adres ile dosya kalıbı birlikte aktarılamıyor. “Kimler girebilir” altında o sayfa için kural yazın."))
			return
		}
		path = r.folder + "/" + strings.ReplaceAll(m[1], `\`, "")
	}
	if len(s.deny) > 0 && s.all != "deny" && !s.only {
		r.t.Gate = append(r.t.Gate, GateRule{Do: "block", From: s.deny, Path: path})
	} else {
		if len(s.allow) > 0 {
			r.t.Gate = append(r.t.Gate, GateRule{Do: "allow", From: s.allow, Path: path})
		}
		r.t.Gate = append(r.t.Gate, GateRule{Do: "block", Path: path})
	}
	mark(taken, noteGate)
}

// Addresses

var facts = func() map[string]string {
	m := map[string]string{"SERVER_NAME": "host", "REQUEST_FILENAME": "path", "SCRIPT_FILENAME": "path", "HTTP:HOST": "host", "HTTP:X-FORWARDED-PROTO": "scheme", "HTTP:X-FORWARDED-SSL": "https", "HTTP:COOKIE": "cookie", "HTTP:USER-AGENT": "agent", "HTTP:REFERER": "from", "HTTP:ACCEPT": "accept", "SCRIPT_NAME": "path", "REQUEST_URI": "path", "HTTP:CF-VISITOR": "header:CF-Visitor", "REMOTE_HOST": "address"}
	for _, f := range Facts {
		m[f.Apache] = f.Name
	}
	return m
}()

func factNamed(v string) string {
	if n := facts[strings.ToUpper(v)]; n != "" {
		return n
	}
	if h, ok := strings.CutPrefix(strings.ToUpper(v), "HTTP:"); ok && headerName.MatchString(h) {
		return "header:" + v[len(v)-len(h):]
	}
	return ""
}

var apacheVar = regexp.MustCompile(`%\{([^{}]*)\}`)

func (r *reader) cond(at int, a []string) {
	r.held = append(r.held, at)
	r.say(at, taken, Text{})
	no := func(t Text) {
		if r.odd == nil {
			r.odd = &t
		}
	}
	if len(a) < 2 {
		no(noteLeft)
		return
	}
	c := Cond{}
	for _, f := range flags(a[2:]) {
		switch strings.ToUpper(f) {
		case "NC", "NOCASE":
			c.Any = true
		case "OR", "ORNEXT":
			c.Or = true
		}
	}
	text, p := a[0], a[1]
	p, c.Not = strings.CutPrefix(p, "!")
	// Asks whether this is the first time the address is looked at. Here it always is.
	if strings.Contains(strings.ToUpper(text), "ENV:REDIRECT_STATUS") {
		r.say(at, already, Text{})
		return
	}
	switch p {
	case "-f", "-s", "-F", "-d":
		c.Is = "file"
		if p == "-d" {
			c.Is = "folder"
		}
		place := apacheVar.ReplaceAllStringFunc(strings.ReplaceAll(text, `\`, ""), func(v string) string {
			switch n := strings.ToUpper(v[2 : len(v)-1]); n {
			case "DOCUMENT_ROOT", "CONTEXT_DOCUMENT_ROOT":
				return ""
			case "REQUEST_FILENAME", "REQUEST_URI", "SCRIPT_FILENAME":
				return "%{path}"
			case "HTTP_HOST", "SERVER_NAME":
				return "%{host}"
			}
			return "%{?}"
		})
		if place != "%{path}" && !strings.HasPrefix(place, "/") && !strings.HasPrefix(place, "%{path}") {
			place = r.folder + "/" + place
		}
		c.What = strings.ReplaceAll(place, "//", "/")
		if c.What == "%{path}" {
			c.What = "path"
		}
	case "-l", "-L", "-h", "-U", "-x":
		if p != "-U" && c.Not {
			r.say(at, already, T("Links into other folders are not followed anyway.", "Başka klasörlere giden bağlantılar zaten izlenmez."))
			return
		}
		// "a file, a link or a folder": what is left asks for the file and the folder.
		if last := len(r.conds) - 1; p != "-U" && (c.Or || last >= 0 && r.conds[last].Or) {
			if !c.Or {
				r.conds[last].Or = false
			}
			r.say(at, already, T("Links into other folders are not followed anyway.", "Başka klasörlere giden bağlantılar zaten izlenmez."))
			return
		}
		no(noteLeft)
		return
	default:
		m := apacheVar.FindStringSubmatch(text)
		switch {
		case m != nil && m[0] == text && factNamed(m[1]) != "":
			c.What = factNamed(m[1])
			if n := strings.ToUpper(m[1]); (n == "REQUEST_FILENAME" || n == "SCRIPT_FILENAME") && strings.HasPrefix(p, "^") {
				no(noteLeft)
				return
			}
		case text == "$1":
			c.What = "$1" // the rule tells what it is
		default:
			no(T("This condition asks about something the panel does not know.", "Bu koşul panelin bilmediği bir şeyi soruyor."))
			return
		}
		if t, same := strings.CutPrefix(p, "="); same {
			c.Is, c.Text = "same", strings.Trim(t, `"`)
		} else if strings.HasPrefix(p, "<") || strings.HasPrefix(p, ">") || len(p) > 2 && p[0] == '-' && strings.Contains("-eq-ne-lt-le-gt-ge", p) {
			no(noteLeft)
			return
		} else {
			c.Is, c.Text = "like", p
		}
	}
	r.conds = append(r.conds, c)
}

// flags reads [NC,L,R=301].
func flags(a []string) []string {
	s := strings.Join(a, " ")
	i, j := strings.Index(s, "["), strings.LastIndex(s, "]")
	if i < 0 || j < i {
		return nil
	}
	var out []string
	for _, f := range strings.Split(s[i+1:j], ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func (r *reader) rule(at int, a []string) {
	conds, held, odd := r.conds, r.held, r.odd
	r.conds, r.held, r.odd = nil, nil, nil
	mark := func(state string, note Text) {
		for _, h := range held {
			if r.t.Lines[r.seen[h]].State != already || state == left {
				r.say(h, state, note)
			}
		}
		r.say(at, state, note)
	}
	if !r.on {
		mark(already, T("Rewriting is switched off in this file.", "Bu dosyada yeniden yazma kapalı."))
		return
	}
	if r.skips > 0 {
		r.skips--
		mark(left, T("Belongs to a rule above that jumps over others.", "Yukarıda başka kuralları atlayan bir kurala ait."))
		return
	}
	if odd != nil {
		mark(left, *odd)
		return
	}
	if len(a) < 2 || r.top().files != "" {
		mark(left, noteLeft)
		return
	}
	m := Move{If: conds, On: true}
	p, to := a[0], a[1]
	p, m.Not = strings.CutPrefix(p, "!")
	m.Match = r.pathMatch(p)
	base, asks := false, strings.Contains(to, "?")
	for _, f := range flags(a[2:]) {
		k, v, _ := strings.Cut(f, "=")
		switch strings.ToUpper(k) {
		case "L", "LAST", "END":
			m.On = false
		case "NC", "NOCASE":
			m.Any = true
		case "QSA", "QSAPPEND":
			if asks {
				m.Query = "add"
			}
		case "QSD", "QSDISCARD":
			m.Query = "drop"
		case "R", "REDIRECT":
			n, err := strconv.Atoi(cmp.Or(map[string]string{"permanent": "301", "temp": "302", "seeother": "303", "": "302"}[strings.ToLower(v)], v))
			if err != nil || n == Stay || n == 0 || !slices.Contains(MoveCodes, n) {
				mark(left, Tf("The answer %s is not possible here.", "%s yanıtı burada verilemez.", v))
				return
			}
			m.Code = n
			if n < 400 {
				m.On = false
			}
		case "F", "FORBIDDEN":
			m.Code = 403
		case "G", "GONE":
			m.Code = 410
		case "E", "ENV":
			u := strings.ToUpper(v)
			base = base || strings.HasPrefix(u, "BASE:") || strings.HasPrefix(u, "REWRITEBASE:")
			if to == "-" && (base || strings.HasPrefix(u, "HTTP_AUTHORIZATION") || strings.HasPrefix(u, "HTTP_")) {
				mark(already, T("PHP gets this line anyway.", "PHP bu satırı zaten alıyor."))
				return
			}
		case "NE", "NOESCAPE", "PT", "PASSTHROUGH", "B", "NS", "NOSUBREQ", "DPI", "T", "TYPE", "BNP", "BCTLS":
		case "S", "SKIP":
			r.skips, _ = strconv.Atoi(v)
			mark(left, T("Rules that jump over others are not possible here. Neither are the ones they jump over.", "Başka kuralları atlayan kurallar burada olmaz; atladıkları da aktarılmaz."))
			return
		default:
			mark(left, Tf("The switch [%s] is not possible here.", "[%s] seçeneği burada olmaz.", f))
			return
		}
	}
	// $1 as a question: the part of the address the rule itself catches
	for i, c := range m.If {
		if c.What != "$1" {
			continue
		}
		if p != "^(.*)$" && p != "(.*)" && p != "^(.+)$" && p != "(.+)" {
			mark(left, noteLeft)
			return
		}
		m.If[i].What = "path"
		m.If[i].Text = r.pathMatch(c.Text)
	}
	// A target that is nothing but the path a condition caught: write it with its / in front.
	if n := len(m.If); n > 0 && strings.HasPrefix(to, "%1") && m.If[n-1].What == "path" && m.If[n-1].Is == "like" {
		if rest := strings.TrimPrefix(m.If[n-1].Text, "^"); strings.HasPrefix(rest, "(.") {
			m.If[n-1].Text, to = "^/"+rest, "/"+to
		}
	}
	switch {
	case m.Code >= 400:
		m.To, m.On = "", false
	case to == "-":
		if m.Code != 0 {
			mark(left, noteLeft)
			return
		}
		if m.On {
			mark(already, T("Changes nothing.", "Hiçbir şeyi değiştirmiyor."))
			return
		}
		m.Code = Stay
	default:
		var bad *Text
		if m.To, bad = r.target(to, p, len(conds) > 0); bad != nil {
			mark(left, *bad)
			return
		}
		if strings.HasSuffix(m.To, "?") {
			m.To, m.Query = strings.TrimSuffix(m.To, "?"), "drop"
		}
		if urlStart.MatchString(m.To) && m.Code == 0 {
			m.Code, m.On = 302, false
		}
	}
	if httpsOnly(&m) {
		r.t.HTTPS = true
		mark(taken, noteHTTPS)
		return
	}
	if err := (&Rules{Moves: []Move{m}}).Clean(); err != nil {
		mark(left, AsError(err).Msg)
		return
	}
	r.t.Rules.Moves = append(r.t.Rules.Moves, m)
	mark(taken, Text{})
}

// httpsOnly recognizes the usual lines that send everybody to https.
func httpsOnly(m *Move) bool {
	if m.Code < 300 || m.Code > 308 || m.Not || len(m.If) == 0 || m.To != "https://%{host}%{path}" && m.To != "https://%{host}/$1" {
		return false
	}
	for _, c := range m.If {
		if c.What != "https" && c.What != "scheme" && c.What != "port" && c.What != "header:CF-Visitor" {
			return false
		}
	}
	return true
}

var backRef = regexp.MustCompile(`%([0-9])`)

func (r *reader) target(to, match string, asked bool) (string, *Text) {
	var b strings.Builder
	for i := 0; i < len(to); i++ {
		switch c := to[i]; {
		case c == '\\' && i+1 < len(to):
			if i++; to[i] == '$' {
				return "", &noteLeft
			}
			b.WriteByte(to[i])
		case c == '%' && i+1 < len(to) && to[i+1] == '{':
			j := strings.IndexByte(to[i:], '}')
			if j < 0 {
				return "", &noteLeft
			}
			v := strings.ToUpper(to[i+2 : i+j])
			i += j
			switch {
			case v == "ENV:BASE" || v == "ENV:REWRITEBASE":
				if b.WriteString(r.base); i+1 < len(to) && to[i+1] != '/' { // some write it with the / at its end
					b.WriteByte('/')
				}
			case v == "DOCUMENT_ROOT":
			case factNamed(v) != "":
				b.WriteString("%{" + factNamed(v) + "}")
			default:
				t := Tf("The panel does not know %%{%s}.", "Panel %%{%s} değerini bilmiyor.", v)
				return "", &t
			}
		case c == '%' && i+1 < len(to) && to[i+1] >= '1' && to[i+1] <= '9' && (asked || i+2 >= len(to) || !hex(to[i+2])):
			i++
			b.WriteString("%{" + to[i:i+1] + "}")
		default:
			b.WriteByte(c)
		}
	}
	s := b.String()
	if !urlStart.MatchString(s) && !strings.HasPrefix(s, "%{scheme}://") && !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "%{path}") {
		s = r.base + "/" + s
	}
	if strings.Contains(s, "$0") {
		if r.folder != "" || !strings.Contains(s, "/$0") || !(strings.HasPrefix(match, "^") && strings.HasSuffix(match, "$") || match == ".*" || match == ".+") {
			return "", &noteLeft
		}
		s = strings.ReplaceAll(s, "/$0", "%{path}")
	}
	return s, nil
}

func (r *reader) redirect(at int, name string, a []string) {
	code := 302
	if name == "redirectpermanent" {
		code = 301
	} else if name != "redirecttemp" && len(a) > 1 {
		if n, ok := map[string]int{"permanent": 301, "temp": 302, "seeother": 303, "gone": 410}[strings.ToLower(a[0])]; ok {
			code, a = n, a[1:]
		} else if n, err := strconv.Atoi(a[0]); err == nil {
			code, a = n, a[1:]
		}
	}
	m := Move{Code: code}
	if !slices.Contains(MoveCodes, code) || code < 300 || len(a) == 0 || code < 400 && len(a) != 2 || r.top().files != "" {
		r.say(at, left, noteLeft)
		return
	}
	from := a[0]
	if name == "redirectmatch" {
		m.Match = from
		if code < 400 {
			m.To = a[1]
		}
		if in := "^" + regexp.QuoteMeta(r.folder) + "/"; r.folder != "" && !strings.HasPrefix(from, in) { // it only counts below its folder
			if code >= 400 && everything(from) {
				m.Match = in
			} else {
				m.If = []Cond{{What: "path", Is: "like", Text: in}}
			}
		}
	} else {
		if !strings.HasPrefix(from, "/") {
			r.say(at, left, noteLeft)
			return
		}
		switch {
		case code >= 400 && !strings.HasSuffix(from, "/"):
			m.Match = "^" + regexp.QuoteMeta(from) + "(?:/|$)"
		case code >= 400:
			m.Match = "^" + regexp.QuoteMeta(from)
		case strings.HasSuffix(from, "/"):
			m.Match, m.To = "^"+regexp.QuoteMeta(from)+"(.*)$", strings.ReplaceAll(a[1], "$", "%24")+"$1"
		default:
			m.Match, m.To = "^"+regexp.QuoteMeta(from)+"(/.*|)$", strings.ReplaceAll(a[1], "$", "%24")+"$1"
		}
	}
	if strings.HasSuffix(m.To, "?") {
		m.To, m.Query = strings.TrimSuffix(m.To, "?"), "drop"
	}
	if err := (&Rules{Moves: []Move{m}}).Clean(); err != nil {
		r.say(at, left, AsError(err).Msg)
		return
	}
	r.t.Rules.Moves = append(r.t.Rules.Moves, m)
	r.say(at, taken, Text{})
}

// Front tells whether a rule is the usual last one of PHP programs: what is no file goes to index.php.
func (m *Move) Front() bool {
	if m.Off || m.Not || m.Code != 0 || m.To != "/index.php" || len(m.If) == 0 || !slices.Contains([]string{"^/.", "^/", "^/.*", "^/(.*)$", "^/(.*)", "^/.*$", "^/(.+)$", "^/."}, m.Match) {
		return false
	}
	for _, c := range m.If {
		if c.What != "path" || c.Is != "file" && c.Is != "folder" || !c.Not {
			return false
		}
	}
	return true
}

func (r *reader) finish() {
	for _, at := range r.held { // conditions without a rule
		r.say(at, left, T("No rule follows this condition.", "Bu koşuldan sonra bir kural gelmiyor."))
	}
	slices.SortStableFunc(r.t.Lines, func(a, b Taking) int { return a.At - b.At })
}

// Writing

func quoted(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'<>#") {
		return s
	}
	var b strings.Builder
	for i := range len(s) {
		if s[i] == '"' || s[i] == '\\' && (i+1 == len(s) || s[i+1] == '\\' || s[i+1] == '"') {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return `"` + b.String() + `"`
}

// Apache writes the rules about addresses. In a .htaccess file patterns see the path without the / at its beginning; in
// the configuration of the server they see all of it.
func (r *Rules) Apache(server bool) string {
	var b strings.Builder
	for _, m := range r.Active() {
		if m.Note != "" {
			b.WriteString("# " + m.Note + "\n")
		}
		b.WriteString(m.apache(server))
	}
	return b.String()
}

func (m *Move) apache(server bool) string {
	var b strings.Builder
	match, own := m.Match, true
	if !server {
		match, own = below(match)
	}
	if m.Code == 0 && !server && m.loops() {
		b.WriteString("RewriteCond %{ENV:REDIRECT_STATUS} ^$\n")
	}
	refs := map[string]string{"%{host}": "%{HTTP_HOST}"}
	if !own { // no way to write the pattern below the folder: ask for the whole path first
		not, flag := "", ""
		if m.Not {
			not = "!"
		}
		if m.Any {
			flag = " [NC]"
		}
		b.WriteString("RewriteCond %{REQUEST_URI} " + quoted(not+m.Match) + flag + "\n")
	}
	for _, c := range m.If {
		b.WriteString(c.apache(server))
	}
	to := "-"
	if m.To != "" {
		to = part.ReplaceAllStringFunc(strings.ReplaceAll(m.To, "%", "\x00"), func(p string) string { return p })
		to = strings.ReplaceAll(to, "\x00", "%")
		to = part.ReplaceAllStringFunc(escapes(to), func(p string) string {
			if v := refs[p]; v != "" {
				return v
			}
			if p[0] == '$' {
				return p
			}
			if len(p) == 4 && p[2] >= '1' && p[2] <= '9' {
				return "%" + p[2:3]
			}
			f, _ := FactOf(p[2 : len(p)-1])
			return "%{" + f.Apache + "}"
		})
		if m.Query == "drop" && !strings.Contains(to, "?") {
			to += "?"
		}
	}
	var fl []string
	switch {
	case m.Code == 403:
		fl = append(fl, "F")
	case m.Code == 410:
		fl = append(fl, "G")
	case m.Code > Stay:
		fl = append(fl, "R="+strconv.Itoa(m.Code))
	}
	if m.Any && own {
		fl = append(fl, "NC")
	}
	if m.Query == "add" {
		fl = append(fl, "QSA")
	}
	if m.Code >= 300 && m.Code < 400 && strings.ContainsAny(part.ReplaceAllString(m.To, ""), "%#") {
		fl = append(fl, "NE")
	}
	if server && m.Code == 0 && !m.On {
		fl = append(fl, "PT") // to the program behind the server, too
	}
	if !m.On || m.Code != 0 {
		fl = append(fl, "L")
	}
	if server {
		match = braked(match)
	}
	if !own {
		match = "^"
	} else if m.Not {
		match = "!" + match
	}
	b.WriteString("RewriteRule " + quoted(match) + " " + quoted(to))
	if len(fl) > 0 {
		b.WriteString(" [" + strings.Join(fl, ",") + "]")
	}
	b.WriteString("\n")
	return b.String()
}

// escapes marks the % of %20, which would mean something else inside a rule.
func escapes(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if s[i] == '%' && (i+1 >= len(s) || s[i+1] != '{') {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// below writes a pattern for the path without its first /. ok is false when that is not certain to mean the same.
func below(p string) (string, bool) {
	ok := true
	out := each(p, func(a string) string {
		switch {
		case a == "^" || a == "^/" || a == "":
			return "^"
		case strings.HasPrefix(a, "^/") && (len(a) < 3 || !strings.ContainsRune("*+?{", rune(a[2]))):
			return "^" + a[2:]
		case strings.HasPrefix(a, `\.`) || a[0] >= 'a' && a[0] <= 'z' || a[0] >= 'A' && a[0] <= 'Z' || a[0] >= '0' && a[0] <= '9':
			return a
		case len(a) > 1 && a[0] == '/' && !strings.ContainsRune("*+?{", rune(a[1])):
			return "(?:^|/)" + a[1:]
		}
		ok = false
		return a
	})
	return out, ok
}

// loops tells whether the new address fits the rule again. In a .htaccess file that would never end.
func (m *Move) loops() bool {
	re, err := regexp.Compile(easier(m.Match))
	if err != nil {
		return true
	}
	path, _, _ := strings.Cut(part.ReplaceAllString(m.To, "x"), "?")
	return re.MatchString(path) != m.Not && !slices.ContainsFunc(m.If, func(c Cond) bool { return c.Not && (c.Is == "file" || c.Is == "folder") })
}

func (c *Cond) apache(server bool) string {
	not, fl := "", []string{}
	if c.Not {
		not = "!"
	}
	if c.Any && c.Is != "file" && c.Is != "folder" {
		fl = append(fl, "NC")
	}
	if c.Or {
		fl = append(fl, "OR")
	}
	end := ""
	if len(fl) > 0 {
		end = " [" + strings.Join(fl, ",") + "]"
	}
	if c.Is == "file" || c.Is == "folder" {
		flag := map[string]string{"file": "-f", "folder": "-d"}[c.Is]
		place := "%{REQUEST_FILENAME}"
		if c.What != "path" {
			place = "%{DOCUMENT_ROOT}" + strings.NewReplacer("%{host}", "%{HTTP_HOST}", "%{path}", "%{REQUEST_URI}").Replace(c.What)
		} else if server {
			place = "%{DOCUMENT_ROOT}%{REQUEST_URI}"
		}
		return "RewriteCond " + place + " " + not + flag + end + "\n"
	}
	f, _ := FactOf(c.What)
	p := c.Text
	if c.Is == "same" {
		if p = "=" + p; c.Text == "" {
			p = "^$"
		}
	} else if server {
		p = braked(p)
	}
	return "RewriteCond %{" + f.Apache + "} " + quoted(not+p) + end + "\n"
}

// Behind writes the rules about addresses for a server that stands behind another one, which says in a header how the
// visitor came.
func (r *Rules) Behind() string {
	const proto = "header:X-Forwarded-Proto"
	o := Rules{}
	for _, m := range r.Moves {
		m.If = slices.Clone(m.If)
		for i, c := range m.If {
			by := map[string][2]string{"https": {"on", "off"}, "scheme": {"https", "http"}, "port": {"443", "80"}}[c.What]
			if by[0] == "" {
				continue
			}
			var fit []string
			for k, v := range by {
				ok := c.Text == v
				if c.Is == "like" {
					re, err := regexp.Compile(easier(c.Text))
					ok = err == nil && re.MatchString(v)
				}
				if ok {
					fit = append(fit, [2]string{"https", "http"}[k])
				}
			}
			m.If[i] = Cond{What: proto, Is: "like", Text: "^(?:" + cmp.Or(strings.Join(fit, "|"), "never") + ")$", Not: c.Not, Or: c.Or}
		}
		m.To = strings.ReplaceAll(m.To, "%{scheme}", "%{"+proto+"}")
		o.Moves = append(o.Moves, m)
	}
	return o.Apache(true)
}

// Htaccess writes everything as a .htaccess file for the main folder of a site.
func (r *Rules) Htaccess() string {
	var b strings.Builder
	block := func(module, body string) {
		if body != "" {
			b.WriteString("<IfModule " + module + ">\n\t" + strings.ReplaceAll(strings.TrimRight(body, "\n"), "\n", "\n\t") + "\n</IfModule>\n")
		}
	}
	if len(r.Index) > 0 {
		b.WriteString("DirectoryIndex " + strings.Join(r.Index, " ") + "\n")
	}
	if r.List {
		b.WriteString("Options +Indexes\n")
	}
	if r.Charset != "" {
		b.WriteString("AddDefaultCharset " + r.Charset + "\n")
	}
	for _, e := range slices.Sorted(maps.Keys(r.Types)) {
		b.WriteString("AddType " + r.Types[e] + " ." + e + "\n")
	}
	if s := r.Apache(false); s != "" {
		block("mod_rewrite.c", "RewriteEngine On\n"+s)
	}
	block("mod_headers.c", r.ApacheHeaders(false))
	block("mod_expires.c", r.ApacheKeep(false))
	return b.String()
}

// around puts lines into a block for some files only.
func around(files, body string, server bool) string {
	if files == "" || files == "^/" {
		return body
	}
	open, end := `<LocationMatch `+quoted(braked(files))+`>`, "</LocationMatch>"
	if !server {
		if !strings.Contains(files, "/") && !strings.HasPrefix(files, "^") {
			open, end = "<FilesMatch "+quoted(files)+">", "</FilesMatch>"
		} else {
			open, end = `<If "%{REQUEST_URI} =~ m#`+strings.NewReplacer(`#`, `\#`, `"`, `\"`).Replace(files)+`#">`, "</If>"
		}
	}
	return open + "\n\t" + strings.ReplaceAll(strings.TrimRight(body, "\n"), "\n", "\n\t") + "\n" + end + "\n"
}

func (r *Rules) ApacheHeaders(server bool) string {
	var b strings.Builder
	for _, h := range r.Headers {
		s := "Header unset " + h.Name + "\nHeader always unset " + h.Name + "\n"
		if h.Value != "" {
			s = "Header unset " + h.Name + "\nHeader always set " + h.Name + ` "` + strings.NewReplacer("%", "%%", `\`, `\\`, `"`, `\"`).Replace(h.Value) + "\"\n"
		}
		b.WriteString(around(h.Files, s, server))
	}
	return b.String()
}

// known are the kinds of files that image/* and its like stand for.
var known = map[string][]string{
	"image/*": {"image/jpeg", "image/png", "image/gif", "image/webp", "image/avif", "image/svg+xml", "image/x-icon", "image/vnd.microsoft.icon"},
	"font/*":  {"font/woff2", "font/woff", "font/ttf", "font/otf", "application/font-woff", "application/vnd.ms-fontobject"},
	"video/*": {"video/mp4", "video/webm", "video/ogg", "video/quicktime"},
	"audio/*": {"audio/mpeg", "audio/ogg", "audio/wav", "audio/webm"},
	"text/*":  {"text/html", "text/css", "text/plain", "text/javascript", "text/xml"},
}

// Kinds writes out what a * stands for, where the web server needs every kind by its name.
func (k *Keep) Kinds() []string {
	if all := known[k.Type]; all != nil {
		return all
	}
	return []string{k.Type}
}

func (r *Rules) ApacheKeep(server bool) string {
	if len(r.Keep) == 0 {
		return ""
	}
	b := "ExpiresActive On\n"
	for _, k := range r.Keep {
		if k.Type != "" {
			for _, t := range k.Kinds() {
				b += fmt.Sprintf("ExpiresByType %s \"access plus %d seconds\"\n", t, k.Time)
			}
			continue
		}
		b += around(k.Files, fmt.Sprintf("ExpiresDefault \"access plus %d seconds\"\n", k.Time), server)
	}
	return b
}
