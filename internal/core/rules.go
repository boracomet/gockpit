package core

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
)

// Rules are what a site does with addresses and files beyond handing them out. They are kept in words of our own, so that
// every web server can be told the same thing. They come from the form in the panel, from a .htaccess file or from lines
// of an nginx configuration. Nothing somebody typed ever goes into a configuration as it is.
type Rules struct {
	Moves   []Move            `json:"moves,omitempty"`   // redirects and rewrites, read from top to bottom
	Headers []Header          `json:"headers,omitempty"` // lines browsers get along with a page
	Keep    []Keep            `json:"keep,omitempty"`    // how long browsers keep files
	Types   map[string]string `json:"types,omitempty"`   // ending → kind of file
	Index   []string          `json:"index,omitempty"`   // the page of a folder, the first one that is there
	List    bool              `json:"list,omitempty"`    // a folder without such a page shows its files
	Charset string            `json:"charset,omitempty"`
	Follow  bool              `json:"follow,omitempty"` // the .htaccess file of the site counts too, where no web server reads it
}

// Move is one rule about an address: it sends the visitor on, opens another page behind the same address or refuses.
type Move struct {
	If    []Cond `json:"if,omitempty"`    // all have to be true
	Match string `json:"match"`           // regular expression for the path, which begins with /
	Not   bool   `json:"not,omitempty"`   // every path but these
	Any   bool   `json:"any,omitempty"`   // A and a are the same
	To    string `json:"to,omitempty"`    // /index.php?page=$1 or https://…; $1 is a part Match caught, %{1} one of the last condition, %{host} something about the visit
	Code  int    `json:"code,omitempty"`  // 0: the address in the browser stays; 301 302 303 307 308: sent on; 403 404 410 503: refused; 1: leave everything as it is
	Query string `json:"query,omitempty"` // what is behind the ?: "" stays unless To has its own, add: both, drop: goes away
	On    bool   `json:"on,omitempty"`    // the rules below are read too
	Note  string `json:"note,omitempty"`
	Off   bool   `json:"off,omitempty"`
}

// Stay is the code of a rule that ends the list without changing anything.
const Stay = 1

// Cond is a question about the visit.
type Cond struct {
	What string `json:"what"`           // one of Facts, header:Name, or a path such as /cache/%{host}%{path} for file and folder
	Is   string `json:"is"`             // like (a regular expression), same, file, folder
	Text string `json:"text,omitempty"` // what it is compared with
	Not  bool   `json:"not,omitempty"`  // the opposite
	Any  bool   `json:"any,omitempty"`  // A and a are the same
	Or   bool   `json:"or,omitempty"`   // this one or the next one
}

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"` // "" takes the line away
	Files string `json:"files,omitempty"` // regular expression for the path, "" for everything
}

type Keep struct {
	Files string `json:"files,omitempty"` // regular expression for the path
	Type  string `json:"type,omitempty"`  // or a kind of file: image/png, image/*
	Time  int    `json:"time"`            // seconds, 0 = ask every time
}

// Fact is something a rule can ask about a visit, and its name for each web server.
type Fact struct {
	Name   string
	Title  Text
	Apache string // LiteSpeed uses the same names
	Nginx  string
	Theirs bool // the visitor can write anything into it
}

var Facts = []Fact{
	{"path", T("Address of the page", "Sayfanın adresi"), "REQUEST_URI", "uri", false},
	{"host", T("Domain", "Alan adı"), "HTTP_HOST", "host", false},
	{"query", T("What is behind the ?", "? işaretinden sonrası"), "QUERY_STRING", "args", true},
	{"method", T("Kind of request", "İstek türü"), "REQUEST_METHOD", "request_method", false},
	{"agent", T("Browser", "Tarayıcı"), "HTTP_USER_AGENT", "http_user_agent", true},
	{"from", T("Page the visitor comes from", "Geldiği sayfa"), "HTTP_REFERER", "http_referer", true},
	{"address", T("Address of the visitor", "Ziyaretçinin adresi"), "REMOTE_ADDR", "remote_addr", false},
	{"cookie", T("Cookies", "Çerezler"), "HTTP_COOKIE", "http_cookie", true},
	{"https", T("Encrypted (on or off)", "Şifreli bağlantı (on ya da off)"), "HTTPS", "panel_https", false},
	{"scheme", T("http or https", "http ya da https"), "REQUEST_SCHEME", "scheme", false},
	{"port", T("Port", "Bağlantı noktası"), "SERVER_PORT", "server_port", false},
	{"asked", T("The first line of the request", "İsteğin ilk satırı"), "THE_REQUEST", "request", true},
	{"accept", T("Kinds of files the browser takes", "Tarayıcının kabul ettiği dosyalar"), "HTTP_ACCEPT", "http_accept", true},
}

// FactOf finds a fact by our name. header:X-Name is one too.
func FactOf(name string) (Fact, bool) {
	if h, ok := strings.CutPrefix(name, "header:"); ok {
		if !headerName.MatchString(h) {
			return Fact{}, false
		}
		return Fact{name, Text{EN: h, TR: h}, "HTTP:" + h, "http_" + strings.ToLower(strings.ReplaceAll(h, "-", "_")), true}, true
	}
	i := slices.IndexFunc(Facts, func(f Fact) bool { return f.Name == name })
	if i < 0 {
		return Fact{}, false
	}
	return Facts[i], true
}

var (
	headerName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,99}$`)
	mimeName   = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]{0,60}/([a-z0-9][a-z0-9.+-]{0,100}|\*)$`)
	ending     = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)
	indexName  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)
	charset    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{1,30}$`)
	part       = regexp.MustCompile(`\$[1-9]|%\{[^{}]*\}`)
	urlStart   = regexp.MustCompile(`^https?://`)
)

// MoveCodes are the answers a rule can give.
var MoveCodes = []int{0, Stay, 301, 302, 303, 307, 308, 403, 404, 410, 503}

// Closed headers belong to the web server itself. A second one of them would break the answer.
var closedHeaders = []string{"content-length", "transfer-encoding", "connection", "upgrade", "content-encoding", "content-type", "date", "server", "trailer", "keep-alive", "status", "x-accel-redirect", "x-sendfile", "x-litespeed-location", "alt-svc"}

// Empty tells whether there is nothing to do.
func (r *Rules) Empty() bool {
	return len(r.Moves) == 0 && len(r.Headers) == 0 && len(r.Keep) == 0 && len(r.Types) == 0 && len(r.Index) == 0 && !r.List && r.Charset == ""
}

// Head is what the rules say about one header of the whole site.
func (r *Rules) Head(name string) (value string, own bool) {
	for _, h := range r.Headers {
		if h.Files == "" && strings.EqualFold(h.Name, name) {
			value, own = h.Value, true
		}
	}
	return value, own
}

// Loose tells whether some rule opens another page and lets the next ones read on.
func (r *Rules) Loose() bool {
	return slices.ContainsFunc(r.Active(), func(m Move) bool { return m.Code == 0 && m.On })
}

// Active are the rules that are switched on.
func (r *Rules) Active() []Move {
	return slices.DeleteFunc(slices.Clone(r.Moves), func(m Move) bool { return m.Off })
}

// Clean checks everything. What passes can be written into the configuration of every web server.
func (r *Rules) Clean() error {
	if len(r.Moves) > 200 || len(r.Headers) > 100 || len(r.Keep) > 100 || len(r.Types) > 100 || len(r.Index) > 20 {
		return Bad("rules", T("These are too many rules for one site.", "Tek bir site için bu kadar çok kural olamaz."))
	}
	for i := range r.Moves {
		if err := r.Moves[i].clean(); err != nil {
			return err
		}
	}
	for i := range r.Headers {
		h := &r.Headers[i]
		h.Name, h.Value = strings.TrimSpace(h.Name), strings.TrimSpace(h.Value)
		if !headerName.MatchString(h.Name) {
			return Bad("name", Tf("%q is not the name of a header.", "%q bir başlık adı değil.", h.Name))
		}
		if slices.Contains(closedHeaders, strings.ToLower(h.Name)) {
			return Bad("name", Tf("The web server takes care of %s itself.", "%s başlığını web sunucusu kendisi yönetir.", h.Name))
		}
		if err := plain("value", h.Value, 4000); err != nil {
			return err
		}
		if strings.ContainsAny(h.Value, "$%`") && !harmless(h.Value) {
			return Bad("value", T("A header cannot have $, % or ` in it.", "Başlık değerinde $, % ve ` olamaz."))
		}
		if h.Files != "" {
			if err := Pattern("files", h.Files); err != nil {
				return err
			}
		}
	}
	for i := range r.Keep {
		k := &r.Keep[i]
		k.Time = min(max(k.Time, 0), 10*365*86400)
		k.Type = strings.ToLower(strings.TrimSpace(k.Type))
		switch {
		case k.Type != "" && k.Files != "":
			return Bad("files", T("Name files or a kind of file, not both.", "Ya dosyaları ya da dosya türünü yazın, ikisini birden değil."))
		case k.Type != "" && !mimeName.MatchString(k.Type):
			return Bad("type", Tf("%q is not a kind of file. image/png is one.", "%q bir dosya türü değil. Örneğin image/png yazın.", k.Type))
		case k.Files != "":
			if err := Pattern("files", k.Files); err != nil {
				return err
			}
		}
	}
	for e, t := range r.Types {
		if !ending.MatchString(e) || !mimeName.MatchString(t) || strings.HasSuffix(t, "*") {
			return Bad("types", Tf("%s %s is not an ending and its kind.", "%s %s bir uzantı ve türü değil.", e, t))
		}
		if slices.Contains([]string{"php", "phtml", "phar"}, strings.ToLower(e)) || strings.HasPrefix(strings.ToLower(e), "php") {
			return Bad("types", T("PHP files are never handed out as text.", "PHP dosyaları metin olarak gösterilmez."))
		}
	}
	for _, n := range r.Index {
		if !indexName.MatchString(n) || strings.Contains(n, "..") {
			return Bad("index", Tf("%q is not the name of a file.", "%q bir dosya adı değil.", n))
		}
	}
	if r.Charset != "" && !charset.MatchString(r.Charset) {
		return Bad("charset", Tf("%q is not a character set. utf-8 is one.", "%q bir karakter kümesi değil. Örneğin utf-8 yazın.", r.Charset))
	}
	return nil
}

func plain(field, s string, most int) error {
	if len(s) > most {
		return Bad(field, T("This is too long.", "Bu çok uzun."))
	}
	if strings.IndexFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f || r == '\ufffd' }) >= 0 {
		return Bad(field, T("Write it in one line, without special characters.", "Özel karakter kullanmadan tek satırda yazın."))
	}
	return nil
}

// harmless lets a % through that belongs to an address (%20) and not to a variable.
func harmless(s string) bool {
	if strings.ContainsAny(s, "$`") {
		return false
	}
	for i := range len(s) {
		if s[i] == '%' && (i+2 >= len(s) || !hex(s[i+1]) || !hex(s[i+2])) {
			return false
		}
	}
	return true
}

func hex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func (m *Move) clean() (err error) {
	if m.Match == "" {
		m.Match = "^"
	}
	if err := Pattern("match", m.Match); err != nil {
		return err
	}
	if m.Note, err = Line("note", m.Note, 200); err != nil {
		return err
	}
	if !slices.Contains(MoveCodes, m.Code) {
		return Bad("code", Tf("A rule cannot answer with %d.", "Bir kural %d yanıtını veremez.", m.Code))
	}
	if !slices.Contains([]string{"", "add", "drop"}, m.Query) {
		m.Query = ""
	}
	if len(m.If) > 20 {
		return Bad("if", T("A rule can ask at most 20 questions.", "Bir kural en fazla 20 koşul içerebilir."))
	}
	for i := range m.If {
		if err := m.If[i].clean(); err != nil {
			return err
		}
		if c := m.If[i]; c.Is == "file" || c.Is == "folder" {
			for _, p := range part.FindAllString(c.What, -1) {
				if p[0] == '$' && (m.Not || int(p[1]-'0') > m.groups()) {
					return Bad("if", Tf("%s stands for a part in brackets, but the rule has no such part.", "%s parantez içindeki bir bölümü gösterir ama kuralda böyle bir bölüm yok.", p))
				}
			}
		}
	}
	if len(m.If) > 0 {
		m.If[len(m.If)-1].Or = false
	}
	m.To = strings.TrimSpace(m.To)
	if m.Code == Stay || m.Code >= 400 {
		m.To, m.On, m.Query = "", false, ""
		return nil
	}
	return m.target()
}

func (m *Move) target() error {
	if m.To == "" {
		return Bad("to", T("Say where the address leads.", "Adresin nereye gideceğini yazın."))
	}
	if err := plain("to", m.To, 2000); err != nil {
		return err
	}
	out := urlStart.MatchString(m.To) || strings.HasPrefix(m.To, "%{scheme}://")
	if !out && !strings.HasPrefix(m.To, "%{path}") && (!strings.HasPrefix(m.To, "/") || strings.HasPrefix(m.To, "//")) {
		return Bad("to", T("Begin with / for a page of this site, or with https:// for another one.", "Bu sitedeki bir sayfa için / ile, başka bir site için https:// ile başlayın."))
	}
	if out && m.Code == 0 {
		return Bad("to", T("A page of another website cannot open behind this address. Send visitors there with 301 or 302.", "Başka bir sitenin sayfası bu adresin arkasında açılamaz. Ziyaretçiyi 301 ya da 302 ile oraya gönderin."))
	}
	bare := part.ReplaceAllString(m.To, "")
	if strings.ContainsAny(bare, " \"'`;{}$\\<>^|") || !harmless(bare) {
		return Bad("to", Tf("%q cannot be used as an address.", "%q adres olarak kullanılamaz.", m.To))
	}
	path, _, _ := strings.Cut(m.To, "?")
	if slices.Contains(strings.Split(path, "/"), "..") {
		return Bad("to", T("An address cannot lead upwards with .. in it.", "Adres .. ile yukarı çıkamaz."))
	}
	// Parts of the address are put in where they stand.
	groups, last := m.groups(), m.lastGroups()
	for _, at := range part.FindAllStringIndex(m.To, -1) {
		p := m.To[at[0]:at[1]]
		asks := strings.Contains(m.To[:at[0]], "?")
		switch {
		case p[0] == '%' && !(len(p) == 4 && p[2] >= '1' && p[2] <= '9'):
			f, ok := FactOf(p[2 : len(p)-1])
			if !ok {
				return Bad("to", Tf("%s is not known here.", "%s burada bilinmiyor.", p))
			}
			if f.Theirs && (f.Name != "query" || !asks) {
				return Bad("to", Tf("%s comes from the visitor and cannot be a part of an address.", "%s ziyaretçiden gelir, bir adresin parçası olamaz.", p))
			}
			if out && m.host(at[0]) && f.Name != "host" && f.Name != "scheme" {
				return Bad("to", T("Only the domain itself can be put in before the first /.", "İlk / işaretinden önce yalnızca alan adı konabilir."))
			}
		case p[0] == '$':
			if n := int(p[1] - '0'); n > groups || m.Not && n > 0 {
				return Bad("to", Tf("%s stands for a part in brackets, but the rule has no such part.", "%s parantez içindeki bir bölümü gösterir ama kuralda böyle bir bölüm yok.", p))
			}
			if out && m.host(at[0]) {
				return Bad("to", T("Only the domain itself can be put in before the first /.", "İlk / işaretinden önce yalnızca alan adı konabilir."))
			}
		default:
			if n := int(p[2] - '0'); n > last {
				return Bad("to", Tf("%s stands for a part in brackets of the last condition, but it has no such part.", "%s son koşulda parantez içindeki bir bölümü gösterir ama orada böyle bir bölüm yok.", p))
			}
			c := m.If[len(m.If)-1]
			f, _ := FactOf(c.What)
			if !asks && f.Theirs && m.Code == 0 {
				return Bad("to", T("Something the visitor wrote cannot decide which file opens. Put it behind a ?.", "Ziyaretçinin yazdığı bir şey hangi dosyanın açılacağını belirleyemez. ? işaretinden sonra kullanın."))
			}
			if out && m.host(at[0]) && f.Name != "host" {
				return Bad("to", T("Only the domain itself can be put in before the first /.", "İlk / işaretinden önce yalnızca alan adı konabilir."))
			}
		}
	}
	return nil
}

// host tells whether a place in To lies before the path, where it would decide which website opens.
func (m *Move) host(at int) bool {
	_, rest, _ := strings.Cut(m.To, "://")
	start := len(m.To) - len(rest)
	i := strings.IndexAny(strings.ReplaceAll(rest, "%{path}", "/%{pat}"), "/?#") // the path brings its / along
	return i < 0 || at < start+i
}

func (m *Move) groups() int { return groups(m.Match) }

// lastGroups counts the parts %{1} … of the last condition. Behind a "not" and among several with "or" there are none that
// are certain.
func (m *Move) lastGroups() int {
	if len(m.If) == 0 {
		return 0
	}
	c := m.If[len(m.If)-1]
	if c.Not || c.Is != "like" || len(m.If) > 1 && m.If[len(m.If)-2].Or {
		return 0
	}
	return groups(c.Text)
}

func groups(p string) int {
	re, err := syntax.Parse(easier(p), syntax.Perl)
	if err != nil {
		return 0
	}
	return re.MaxCap()
}

func (c *Cond) clean() error {
	if c.Is == "file" || c.Is == "folder" {
		c.Text = ""
		if c.What == "path" {
			return nil
		}
		if err := plain("if", c.What, 500); err != nil {
			return err
		}
		bare := part.ReplaceAllStringFunc(c.What, func(p string) string {
			if p == "%{host}" || p == "%{path}" || p[0] == '$' {
				return ""
			}
			return "$"
		})
		if !strings.HasPrefix(c.What, "/") && !strings.HasPrefix(c.What, "%{path}") || strings.ContainsAny(bare, " \"'`;{}$%\\<>*?[]") || strings.Contains(bare, "..") {
			return Bad("if", Tf("%q is not a place in this site.", "%q bu sitede bir yer değil.", c.What))
		}
		return nil
	}
	if _, ok := FactOf(c.What); !ok {
		return Bad("if", Tf("%q cannot be asked about.", "%q hakkında koşul yazılamaz.", c.What))
	}
	switch c.Is {
	case "like":
		if c.Text == "" { // would fit everything, and nobody means that
			return Bad("text", T("Say what it is compared with.", "Neyle karşılaştırılacağını yazın."))
		}
		return Pattern("if", c.Text)
	case "same":
		if err := plain("if", c.Text, 1000); err != nil {
			return err
		}
		if strings.ContainsAny(c.Text, "$`") {
			return Bad("if", T("$ and ` cannot be used here.", "Burada $ ve ` kullanılamaz."))
		}
		return nil
	}
	return Bad("if", T("Say how it is compared.", "Nasıl karşılaştırılacağını seçin."))
}

var (
	looks = strings.NewReplacer("(?!", "(?:", "(?=", "(?:", "(?<!", "(?:", "(?<=", "(?:")
)

// easier is a pattern without looking around, which Go does not know. It is only good for counting and for checking.
func easier(p string) string { return looks.Replace(p) }

// Pattern checks a regular expression. All web servers share one kind (PCRE), which can take very long for some patterns:
// those that repeat something that repeats itself are refused, because they would keep the server busy for everybody.
func Pattern(field, p string) error {
	if err := plain(field, p, 1000); err != nil {
		return err
	}
	bad := Bad(field, Tf("%q is not a pattern this server understands.", "%q bu sunucunun anladığı bir kalıp değil.", p))
	re, err := syntax.Parse(easier(p), syntax.Perl)
	if err != nil || strings.Contains(p, "(?>") || strings.Contains(p, "(*") || strings.Contains(p, "(?#") || strings.Contains(p, `\Q`) || strings.Contains(p, "(?P") || strings.Contains(p, "(?<") && !strings.Contains(p, "(?<!") && !strings.Contains(p, "(?<=") {
		return bad
	}
	loops := 0
	if deep(re, 0, &loops) || loops > 6 {
		return Bad(field, Tf("The pattern %q would take too long. Repeat less in it.", "%q kalıbı çok uzun sürer. Daha az tekrar kullanın.", p))
	}
	return nil
}

// deep finds a repetition inside a repetition.
func deep(re *syntax.Regexp, in int, loops *int) bool {
	open := re.Op == syntax.OpStar || re.Op == syntax.OpPlus || re.Op == syntax.OpRepeat && (re.Max < 0 || re.Max > 20)
	if open {
		if *loops++; in > 0 {
			return true
		}
		in++
	}
	for _, s := range re.Sub {
		if deep(s, in, loops) {
			return true
		}
	}
	return false
}

// whole are the ways people write "every address".
var whole = []string{"", "^", "^/", "/", ".*", "^.*", "^.*$", "^/.*", "^/.*$", "(.*)", "^(.*)", "^(.*)$", "^/(.*)", "^/(.*)$", "^/.", "^/.+"}

// from names the addresses of a rule as somebody without patterns would.
func (m *Move) from() Text {
	from := Text{EN: m.Match, TR: m.Match}
	bare := strings.TrimPrefix(strings.TrimSuffix(m.Match, "$"), "^")
	plain := !strings.ContainsAny(strings.NewReplacer(`\.`, "", `\+`, "", `\*`, "", `\?`, "", `\(`, "", `\)`, "", `\-`, "").Replace(bare), `\.+*?()|[]{}^$`)
	bare = strings.ReplaceAll(bare, `\`, "")
	switch begins, ends := strings.HasPrefix(m.Match, "^"), strings.HasSuffix(m.Match, "$"); {
	case slices.Contains(whole, m.Match) && !strings.Contains(m.To, "$1"):
		from = T("Every address", "Her adres")
	case !plain:
	case begins && ends:
		from = Text{EN: bare, TR: bare}
	case begins:
		from = Text{EN: bare + "…", TR: bare + "…"}
	case ends:
		from = Text{EN: "…" + bare, TR: "…" + bare}
	}
	if m.Not {
		from = Text{EN: "Everything but " + from.EN, TR: from.TR + " dışındaki her adres"}
	}
	return from
}

// Says is a rule in one plain line, for lists.
func (m *Move) Says() Text {
	from := m.from()
	say := func(en, tr string, more ...any) Text {
		return Text{EN: from.EN + ": " + fmt.Sprintf(en, more...), TR: from.TR + ": " + fmt.Sprintf(tr, more...)}
	}
	switch m.Code {
	case Stay:
		return say("leave as it is and stop reading", "olduğu gibi bırak ve okumayı bitir")
	case 403:
		return say("refuse", "reddet")
	case 410:
		return say("gone for good", "kalıcı olarak kaldırıldı")
	case 404:
		return say("there is no such page", "böyle bir sayfa yok")
	case 503:
		return say("closed for now", "şimdilik kapalı")
	case 0:
		return say("opens %s", "%s açılır", m.To)
	}
	return say("goes to %s (%d)", "%s adresine gider (%d)", m.To, m.Code)
}

// Says is a condition in plain words.
func (c Cond) Says() Text {
	f, ok := FactOf(c.What)
	what := f.Title
	if !ok {
		what = Text{EN: c.What, TR: c.What}
	}
	not := map[bool][2]string{false: {"is", "şu"}, true: {"is not", "şu değil"}}[c.Not]
	switch c.Is {
	case "file", "folder":
		en, tr := "there is a file", "dosya var"
		if c.Is == "folder" {
			en, tr = "there is a folder", "klasör var"
		}
		if c.Not {
			en, tr = strings.Replace(en, "is a", "is no", 1), strings.Replace(tr, "var", "yok", 1)
		}
		if c.What != "path" {
			return Tf("%s: "+strings.ReplaceAll(en, "%", ""), "%s: "+tr, c.What)
		}
		return Text{EN: en, TR: tr}
	case "like":
		if c.Not {
			not = [2]string{"does not fit", "uymuyor"}
		} else {
			not = [2]string{"fits", "uyuyor"}
		}
	}
	text := c.Text
	if text == "" {
		text = "∅"
	}
	return Text{EN: fmt.Sprintf("%s %s %s", what.EN, not[0], text), TR: fmt.Sprintf("%s %s: %s", what.TR, not[1], text)}
}

// FilesSay names the files a header or a time is for.
func FilesSay(files string) Text {
	if files == "" {
		files = "^/"
	}
	for _, g := range FileGroups {
		if g.Files == files {
			return g.Title
		}
	}
	return Text{EN: files, TR: files}
}

// end is the place for a new rule: the last one, but in front of "what is no file goes to index.php", behind which hardly
// any address would ever arrive.
func (r *Rules) end() int {
	n := len(r.Moves)
	if n > 0 && r.Moves[n-1].Front() {
		n--
	}
	return n
}

// Append puts a rule at the end.
func (r *Rules) Append(m Move) { r.Moves = slices.Insert(r.Moves, r.end(), m) }

// Add puts the rules of o behind these. What o says about single things wins.
func (r *Rules) Add(o Rules) {
	at := r.end()
	for _, m := range o.Moves {
		if i := slices.IndexFunc(r.Moves, func(x Move) bool { return x.same(m) }); i >= 0 {
			r.Moves[i].Off = false
		} else {
			r.Moves = slices.Insert(r.Moves, at, m)
			at++
		}
	}
	for _, h := range o.Headers {
		r.Headers = slices.DeleteFunc(r.Headers, func(x Header) bool { return strings.EqualFold(x.Name, h.Name) && x.Files == h.Files })
		r.Headers = append(r.Headers, h)
	}
	for _, k := range o.Keep {
		r.Keep = slices.DeleteFunc(r.Keep, func(x Keep) bool { return x.Files == k.Files && x.Type == k.Type })
		r.Keep = append(r.Keep, k)
	}
	if len(o.Types) > 0 {
		if r.Types == nil {
			r.Types = map[string]string{}
		}
		maps.Copy(r.Types, o.Types)
	}
	if len(o.Index) > 0 {
		r.Index = o.Index
	}
	r.List = r.List || o.List
	r.Charset = cmp.Or(o.Charset, r.Charset)
}

// Span writes seconds as people say them.
func Span(s int) Text {
	for _, u := range []struct {
		n      int
		en, tr string
	}{{31536000, "year", "yıl"}, {2592000, "month", "ay"}, {604800, "week", "hafta"}, {86400, "day", "gün"}, {3600, "hour", "saat"}, {60, "minute", "dakika"}} {
		if s >= u.n && s%u.n == 0 {
			many := ""
			if s/u.n > 1 {
				many = "s"
			}
			return Text{EN: fmt.Sprintf("%d %s%s", s/u.n, u.en, many), TR: fmt.Sprintf("%d %s", s/u.n, u.tr)}
		}
	}
	return Text{EN: strconv.Itoa(s) + " seconds", TR: strconv.Itoa(s) + " saniye"}
}
