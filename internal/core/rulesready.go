package core

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Files that belong together, for forms. Whoever wants something else writes a pattern.
var FileGroups = []struct {
	Name  string
	Title Text
	Files string
}{
	{"all", T("Everything", "Her şey"), "^/"},
	{"pictures", T("Pictures", "Görseller"), `(?i)\.(?:jpe?g|png|gif|webp|avif|svg|ico|bmp)$`},
	{"code", T("Styles and scripts", "Stil ve betik dosyaları"), `(?i)\.(?:css|js|mjs)$`},
	{"fonts", T("Fonts", "Yazı tipleri"), `(?i)\.(?:woff2?|ttf|otf|eot)$`},
	{"media", T("Video and sound", "Video ve ses"), `(?i)\.(?:mp4|webm|mov|mp3|ogg|wav|m4a)$`},
	{"documents", T("Documents and downloads", "Belgeler ve indirmeler"), `(?i)\.(?:pdf|docx?|xlsx?|pptx?|zip|rar|7z|gz)$`},
}

// FilesNamed turns the name of a group into its pattern and leaves everything else as it is.
func FilesNamed(s string) string {
	for _, g := range FileGroups {
		if g.Name == s {
			return g.Files
		}
	}
	return s
}

// PathPattern writes the pattern for a path that somebody named in plain words: same, begins, ends or like.
func PathPattern(how, path string) (string, error) {
	path = strings.TrimSpace(path)
	if how == "like" {
		return path, nil
	}
	if path == "" {
		return "^/", nil
	}
	if err := plain("path", path, 500); err != nil {
		return "", err
	}
	if how != "ends" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	p := quoteMeta(path)
	switch how {
	case "same", "":
		return "^" + p + "$", nil
	case "begins":
		return "^" + p, nil
	case "ends":
		return p + "$", nil
	}
	return "", Bad("how", T("Say how the address is compared.", "Adresin nasıl karşılaştırılacağını seçin."))
}

func quoteMeta(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if strings.IndexByte(`\.+*?()|[]{}^$`, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// RulesReady are rules many sites want. "me" in a condition stands for the address of whoever adds them.
var RulesReady = []struct {
	Name  string
	Title Text
	Note  Text
	Kinds []Kind // only for these, empty for all
	Rules Rules
}{
	{"app", T("One page for every address", "Her adres için tek sayfa"), T("For programs made with React, Vue or Angular: what is no file opens index.html.", "React, Vue ya da Angular ile yapılan uygulamalar için: dosya olmayan her adres index.html açar."), []Kind{KindStatic}, Rules{Moves: []Move{
		{Match: "^/", To: "/index.html", If: []Cond{{What: "path", Is: "file", Not: true}, {What: "path", Is: "folder", Not: true}}, Note: "index.html"}}}},
	{"no-php", T("Addresses without .php", "Adreslerde .php görünmesin"), T("/contact opens contact.php. Who asks for /contact.php is sent to /contact.", "/iletisim adresi iletisim.php dosyasını açar. /iletisim.php isteyen /iletisim adresine gider."), []Kind{KindPHP}, Rules{Moves: []Move{
		{Match: `^/(.+)\.php$`, To: "/$1", Code: 301, If: []Cond{{What: "asked", Is: "like", Text: `^(?:GET|HEAD) [^? ]+\.php[? ]`}, {What: "path", Is: "like", Text: `^/(?:wp-|index\.php)`, Not: true}}, Note: ".php"},
		{Match: `^/(.+[^/])$`, To: "/$1.php", If: []Cond{{What: "path", Is: "file", Not: true}, {What: "/$1.php", Is: "file"}}, Note: ".php"}}}},
	{"no-html", T("Addresses without .html", "Adreslerde .html görünmesin"), T("/contact opens contact.html. Who asks for /contact.html is sent to /contact.", "/iletisim adresi iletisim.html dosyasını açar. /iletisim.html isteyen /iletisim adresine gider."), []Kind{KindPHP, KindStatic}, Rules{Moves: []Move{
		{Match: `^/(.+)\.html$`, To: "/$1", Code: 301, If: []Cond{{What: "asked", Is: "like", Text: `^(?:GET|HEAD) [^? ]+\.html[? ]`}, {What: "path", Is: "like", Text: `^/index\.html$`, Not: true}}, Note: ".html"},
		{Match: `^/(.+[^/])$`, To: "/$1.html", If: []Cond{{What: "path", Is: "file", Not: true}, {What: "/$1.html", Is: "file"}}, Note: ".html"}}}},
	{"slash-off", T("No / at the end of addresses", "Adreslerin sonunda / olmasın"), T("/about/ leads to /about. Folders stay as they are.", "/hakkimizda/ adresi /hakkimizda adresine gider. Klasörler olduğu gibi kalır."), nil, Rules{Moves: []Move{
		{Match: `^/(.+)/$`, To: "/$1", Code: 301, If: []Cond{{What: "path", Is: "folder", Not: true}, {What: "path", Is: "like", Text: "^/wp-admin", Not: true}}, Note: "/"}}}},
	{"slash-on", T("Always a / at the end of addresses", "Adreslerin sonunda hep / olsun"), T("/about leads to /about/. Files such as picture.jpg stay as they are.", "/hakkimizda adresi /hakkimizda/ adresine gider. resim.jpg gibi dosyalar olduğu gibi kalır."), nil, Rules{Moves: []Move{
		{Match: `^/(?:.*/)?[^/.]+$`, To: "%{path}/", Code: 301, If: []Cond{{What: "path", Is: "file", Not: true}, {What: "method", Is: "same", Text: "GET"}, {What: "path", Is: "like", Text: "^/wp-json", Not: true}}, Note: "/"}}}},
	{"wordpress", T("WordPress: close what nobody should open", "WordPress: kimsenin açmaması gerekenleri kapat"), T("PHP files in the uploads folder, wp-config.php and the files that tell the version.", "Yükleme klasöründeki PHP dosyaları, wp-config.php ve sürümü söyleyen dosyalar."), []Kind{KindPHP}, Rules{Moves: []Move{
		{Match: `^/wp-content/uploads/.*\.(?:php[0-9]?|phtml|phar)`, Any: true, Code: 403, Note: "WordPress: uploads"}, {Match: `^/(?:wp-config\.php|wp-admin/install\.php|readme\.html|license\.txt)$`, Any: true, Code: 403, Note: "WordPress"}, {Match: `^/wp-includes/(?:[^/]+\.php|js/tinymce/langs/.+\.php|theme-compat/)`, Any: true, Code: 403, Note: "WordPress: wp-includes", If: []Cond{{What: "path", Is: "like", Text: `^/wp-includes/ms-files\.php$`, Not: true}}}}}},
	{"maintenance", T("Closed for work", "Bakım nedeniyle kapalı"), T("Everybody but you sees that the site is closed for now. Take the rule away when you are done.", "Siz dışında herkes sitenin şimdilik kapalı olduğunu görür. İşiniz bitince kuralı kaldırın."), nil, Rules{Moves: []Move{
		{Match: "^/", Code: 503, If: []Cond{{What: "address", Is: "same", Text: "me", Not: true}}, Note: "503"}}}},
	{"keep", T("Let browsers keep files", "Tarayıcılar dosyaları saklasın"), T("Pictures and fonts for a year, styles and scripts for a month. Pages are asked for every time.", "Görseller ve yazı tipleri bir yıl, stil ve betik dosyaları bir ay saklanır. Sayfalar her seferinde sorulur."), nil, Rules{Keep: []Keep{
		{Files: FileGroups[1].Files, Time: 365 * 86400}, {Files: FileGroups[3].Files, Time: 365 * 86400}, {Files: FileGroups[2].Files, Time: 30 * 86400}, {Type: "text/html", Time: 0}}}},
	{"shield", T("Strict browser rules", "Tarayıcı için sıkı kurallar"), T("The site cannot use camera, microphone or place, old plugins stay out, and everything loads encrypted.", "Site kamera, mikrofon ve konum kullanamaz, eski eklentiler çalışmaz, her şey şifreli yüklenir."), nil, Rules{Headers: []Header{
		{Name: "Permissions-Policy", Value: "camera=(), microphone=(), geolocation=()"}, {Name: "X-Permitted-Cross-Domain-Policies", Value: "none"}, {Name: "Content-Security-Policy", Value: "upgrade-insecure-requests"}}}},
	{"fonts", T("Other websites may use my fonts", "Başka siteler yazı tiplerimi kullanabilsin"), T("Needed when the site is opened from another domain, for instance behind a CDN.", "Site başka bir alan adından, örneğin bir CDN arkasından açılıyorsa gerekir."), nil, Rules{Headers: []Header{
		{Name: "Access-Control-Allow-Origin", Value: "*", Files: FileGroups[3].Files}}}},
}

// Ready adds rules many sites want, once. me is the address of whoever asks.
func (r *Rules) Ready(name, me string) error {
	for _, k := range RulesReady {
		if k.Name != name {
			continue
		}
		o := Rules{Headers: k.Rules.Headers, Keep: k.Rules.Keep}
		for _, m := range k.Rules.Moves {
			m.If = slices.Clone(m.If)
			for i := range m.If {
				if m.If[i].What == "address" && m.If[i].Text == "me" {
					if me == "" {
						return Bad("address", T("Your own address is not known here. Say it.", "Kendi adresiniz burada bilinmiyor. Yazın."))
					}
					m.If[i].Text = me
				}
			}
			o.Moves = append(o.Moves, m)
		}
		r.Add(o)
		return nil
	}
	return ErrNotFound
}

// same tells whether two rules do the same.
func (m Move) same(o Move) bool {
	m.Note, o.Note, m.Off, o.Off = "", "", false, false
	return fmt.Sprint(m) == fmt.Sprint(o)
}

// Take puts what a file of another server says into the settings of a site.
func (s *Site) Take(t *Taken) error {
	if err := t.Clean(); err != nil {
		return err
	}
	s.Rules.Add(t.Rules)
	for _, g := range t.Gate {
		if !slices.ContainsFunc(s.Gate.Rules, func(o GateRule) bool { return fmt.Sprint(o) == fmt.Sprint(g) }) {
			s.Gate.Rules = append(s.Gate.Rules, g)
		}
	}
	if len(t.Pages) > 0 {
		if s.Pages == nil {
			s.Pages = map[string]string{}
		}
		for c, p := range t.Pages {
			if slices.Contains(ErrorCodes, c) {
				s.Pages[c] = p
			}
		}
	}
	if s.Kind == KindPHP && len(t.Ini) > 0 {
		if s.PHP.Ini == nil {
			s.PHP.Ini = map[string]string{}
		}
		maps.Copy(s.PHP.Ini, t.Ini)
	}
	if z := t.Size; s.Kind == KindPHP {
		s.PHP.Memory, s.PHP.Upload = cmp.Or(z.Memory, s.PHP.Memory), cmp.Or(z.Upload, s.PHP.Upload)
		s.PHP.Time, s.PHP.Vars, s.PHP.Errors = cmp.Or(z.Time, s.PHP.Time), cmp.Or(z.Vars, s.PHP.Vars), s.PHP.Errors || z.Errors
	}
	s.ForceHTTPS = s.ForceHTTPS || t.HTTPS
	return nil
}

// With is the site as it has to look while its .htaccess file is followed: the rules of the panel first, then those of the
// file. Where both say something about the same thing, the panel counts. The settings of PHP stay as they are.
func (s *Site) With(t *Taken) (*Site, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var v Site
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if err := t.Clean(); err != nil {
		return nil, err
	}
	own, r := v.Rules, t.Rules
	moves := Rules{Moves: own.Moves}
	for _, m := range r.Moves {
		// nginx leads what is no file to index.php anyway.
		if s.Kind == KindPHP && m.Front() || slices.ContainsFunc(own.Moves, func(o Move) bool { return o.same(m) }) {
			continue
		}
		moves.Append(m)
	}
	own.Moves, r.Moves = nil, nil
	r.Add(own)
	r.Moves, r.Follow = moves.Moves, true
	v.Rules = r
	pages := maps.Clone(v.Pages)
	if err := v.Take(&Taken{Gate: t.Gate, Pages: t.Pages}); err != nil {
		return nil, err
	}
	maps.Copy(v.Pages, pages)
	v.ForceHTTPS = s.ForceHTTPS || t.HTTPS
	return &v, v.Clean()
}

// LiteSpeed writes the rules for the virtual host of somebody's own LiteSpeed.
func (r *Rules) LiteSpeed() string {
	var b strings.Builder
	if len(r.Index) > 0 || r.List {
		b.WriteString("index {\n  useServer 0\n  indexFiles " + strings.Join(r.Index, ", ") + "\n")
		if r.List {
			b.WriteString("  autoIndex 1\n")
		}
		b.WriteString("}\n")
	}
	var types []string
	for _, k := range r.Keep {
		if k.Type != "" {
			types = append(types, fmt.Sprintf("%s=A%d", k.Type, k.Time))
		}
	}
	if len(types) > 0 {
		b.WriteString("expires {\n  enableExpires 1\n  expiresByType " + strings.Join(types, ",") + "\n}\n")
	}
	var heads string
	for _, h := range r.Headers {
		if h.Files == "" && h.Value != "" {
			heads += h.Name + " " + h.Value + "\n"
		}
	}
	if heads != "" {
		b.WriteString("context / {\n  allowBrowse 1\n  extraHeaders <<<END_headers\n" + heads + "  END_headers\n}\n")
	}
	if m := r.Apache(true); m != "" {
		b.WriteString("rewrite {\n  enable 1\n  rules <<<END_rules\n" + m + "  END_rules\n}\n")
	}
	return strings.ReplaceAll(b.String(), brake, "")
}

// LiteSpeedMisses tells whether something in the rules is beyond LiteSpeed, which knows headers and times only for the
// whole site or a kind of file.
func (r *Rules) LiteSpeedMisses() bool {
	return slices.ContainsFunc(r.Headers, func(h Header) bool { return h.Files != "" }) || slices.ContainsFunc(r.Keep, func(k Keep) bool { return k.Type == "" })
}
