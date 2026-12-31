package engine

import (
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// The rules of a site about addresses, headers and files, in the words of each web server. core.Rules writes them; here
// stands what the web servers of this panel need around them.

type rules struct {
	N       core.Nginx
	Heads   []core.Standard // for the whole site, standard ones and own ones together
	Index   string          // the pages of a folder
	Apache  string          // for a virtual host
	Behind  string          // for the Apache of the site itself
	Rewrite string          // for LiteSpeed
	Expires string          // for LiteSpeed: kinds of files and seconds
	Kinds   string          // for LiteSpeed: kinds of files and their endings
	r       *core.Rules
}

func rulesOf(s *core.Site) rules {
	behind := ""
	standard := []core.Standard{{Name: "X-Content-Type-Options", Value: "nosniff"}, {Name: "X-Frame-Options", Value: "SAMEORIGIN"}, {Name: "Referrer-Policy", Value: "strict-origin-when-cross-origin"}}
	if s.HSTS {
		standard = append(standard, core.Standard{Name: "Strict-Transport-Security", Value: "max-age=31536000"})
	}
	if s.NoRobots {
		standard = append(standard, core.Standard{Name: "X-Robots-Tag", Value: "noindex, nofollow"})
	}
	if front() == "nginx" && http3For(s) { // LiteSpeed says it by itself
		standard = append(standard, core.Standard{Name: "Alt-Svc", Value: `h3=":443"; ma=86400`})
	} else if s.NoHTTP3 && http3On() { // browsers remember it for days
		standard = append(standard, core.Standard{Name: "Alt-Svc", Value: "clear"})
	}
	// PHP has to see the address the visitor asked for. Behind another web server it does only when the one that runs PHP
	// follows the rules.
	front := s.Rules
	if s.Kind == core.KindPHP && backTo(s) != "" {
		behind, front.Moves = s.Rules.Behind(), nil
	}
	own := front
	if n := len(own.Moves); s.Kind == core.KindPHP && !s.Rules.Follow && n > 0 && own.Moves[n-1].Front() {
		own.Moves = own.Moves[:n-1] // nginx does this by itself, after it has closed hidden files and missing programs
	}
	w := rules{N: own.Nginx(s.ID, standard), r: &s.Rules, Index: "index.html index.htm", Behind: behind}
	if s.Kind == core.KindPHP {
		w.Index = "index.php index.html index.htm"
	}
	if len(s.Rules.Index) > 0 {
		w.Index = strings.Join(s.Rules.Index, " ")
	}
	// Apache and LiteSpeed get the headers for the whole site in one list.
	for _, h := range standard {
		if v, own := s.Rules.Head(h.Name); !own {
			w.Heads = append(w.Heads, h)
		} else if v != "" {
			w.Heads = append(w.Heads, core.Standard{Name: h.Name, Value: v})
		}
	}
	for _, h := range s.Rules.Headers {
		if h.Files == "" && h.Value != "" && !isStandard(standard, h.Name) {
			w.Heads = append(w.Heads, core.Standard{Name: h.Name, Value: h.Value})
		}
	}
	w.Apache = front.Apache(true)
	if front.Loose() {
		// Hands the new address on to the program behind Apache.
		w.Apache += "RewriteRule ^(.*)$ $1 [PT]\n"
	}
	w.Apache, w.Behind = once(w.Apache), once(w.Behind)
	w.Rewrite = front.Apache(true)
	if s.LiteSpeed() && behind != "" {
		w.Rewrite = behind
	}
	for _, k := range s.Rules.Keep {
		if k.Type != "" {
			w.Expires += "," + k.Type + "=A" + strconv.Itoa(k.Time)
		}
	}
	w.Expires = strings.TrimPrefix(w.Expires, ",")
	for _, e := range sortedKeys(s.Rules.Types) {
		w.Kinds += ", " + s.Rules.Types[e] + " " + e
	}
	w.Kinds = strings.TrimPrefix(w.Kinds, ", ")
	return w
}

// once keeps rules away from the questions Apache asks itself, for instance whether a folder has an index.php. Otherwise
// "what is no file goes to index.php" would swallow the index.html of a folder.
func once(rules string) string {
	var b strings.Builder
	for l := range strings.Lines(rules) {
		if l = strings.TrimSuffix(l, "\n"); strings.HasPrefix(l, "RewriteRule ") {
			if strings.HasSuffix(l, "]") && strings.Contains(l, " [") {
				l = strings.TrimSuffix(l, "]") + ",NS]"
			} else {
				l += " [NS]"
			}
		}
		b.WriteString(l + "\n")
	}
	return b.String()
}

func isStandard(all []core.Standard, name string) bool {
	for _, s := range all {
		if strings.EqualFold(s.Name, name) {
			return true
		}
	}
	return false
}

// ApacheHeads writes headers and times for a virtual host. What the program behind it sent under the same name goes away.
func (w rules) ApacheHeads() string {
	var b strings.Builder
	for _, h := range w.Heads {
		if _, own := w.r.Head(h.Name); !own {
			b.WriteString("Header always set " + h.Name + ` "` + h.Value + "\"\n")
		}
	}
	return b.String() + w.r.ApacheHeaders(true) + w.r.ApacheKeep(true)
}

// ApacheFiles is what the Apache that opens the files has to know.
func (w rules) ApacheFiles() string {
	b := "DirectoryIndex " + w.Index + "\n"
	if w.r.Charset != "" {
		b += "AddDefaultCharset " + w.r.Charset + "\n"
	}
	for _, e := range sortedKeys(w.r.Types) {
		b += "AddType " + w.r.Types[e] + " ." + e + "\n"
	}
	return b
}
