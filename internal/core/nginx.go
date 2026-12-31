package core

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Nginx is what the rules of a site are for nginx: some lines beside the server block and some inside it.
type Nginx struct {
	Beside string
	Heads  string // headers; a location with headers of its own needs them once more
	Inside string
	Keep   string // what follows "expires", "" when the rules say nothing about it
}

// Standard are headers every site sends unless its rules say something else.
type Standard struct{ Name, Value string }

// staticKeep is how long browsers keep files of a site that says nothing about it.
const staticKeep = `\.(?:css|js|jpg|jpeg|png|gif|ico|svg|webp|avif|woff2?|ttf|mp4|webm)$`

// nq writes a text in quotes for nginx.
func nq(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// brake ends the search of a pattern after so many steps. Without it a pattern with two repetitions keeps the web server,
// which works for everybody, busy for a tenth of a second with every long address. Such a request gets an error instead.
const brake = "(*LIMIT_MATCH=200000)"

func braked(p string) string {
	if strings.ContainsAny(p, "*+{") {
		return brake + p
	}
	return p
}

// kept are addresses rules never touch: certificates are fetched there and error pages of the panel live there.
const keptPath = `^/(?:\.well-known/acme-challenge|\.panel)/`

// Nginx writes the rules. id makes names that no other site uses; standard are the headers to begin with.
func (r *Rules) Nginx(id int64, standard []Standard) Nginx {
	n := Nginx{}
	var in, out strings.Builder
	var heads strings.Builder
	n.headers(r, id, standard, &out, &in, &heads)
	n.Heads = heads.String()
	n.keep(r, id, &out, &in)
	if len(r.Types) > 0 {
		in.WriteString("include /etc/nginx/mime.types;\ntypes {\n")
		for _, e := range slices.Sorted(maps.Keys(r.Types)) {
			fmt.Fprintf(&in, "\t%s %s;\n", r.Types[e], strings.ToLower(e))
		}
		in.WriteString("}\n")
	}
	if r.List {
		in.WriteString("autoindex on;\n")
	}
	if r.Charset != "" {
		in.WriteString("charset " + r.Charset + ";\n")
	}
	if moves := r.Active(); len(moves) > 0 {
		// Every page a rule or the web server opens by itself runs through these lines again. Only the first time counts.
		in.WriteString("if ($uri ~ \"" + keptPath + "\") { set $panel_first 1; }\n")
		// A line break in an address has only one purpose: to add lines to the answer.
		in.WriteString("if ($uri ~ \"[\\x00-\\x1f\\x7f]\") { return 400; }\n")
		for i := range moves {
			in.WriteString(moves[i].nginx())
		}
	}
	n.Beside, n.Inside = out.String(), in.String()
	return n
}

func (n *Nginx) headers(r *Rules, id int64, standard []Standard, out, in, heads *strings.Builder) {
	for _, s := range standard {
		if !slices.ContainsFunc(r.Headers, func(h Header) bool { return strings.EqualFold(h.Name, s.Name) && h.Files == "" }) {
			fmt.Fprintf(heads, "add_header %s %s always;\n", s.Name, nq(s.Value))
		}
	}
	var names []string
	for _, h := range r.Headers {
		if k := strings.ToLower(h.Name); !slices.Contains(names, k) {
			names = append(names, k)
		}
	}
	for i, k := range names {
		var all []Header
		for _, h := range r.Headers {
			if strings.EqualFold(h.Name, k) {
				all = append(all, h)
			}
		}
		// What the program behind the site sends under this name goes away first, so that there is never a second line.
		if k != "set-cookie" {
			fmt.Fprintf(in, "fastcgi_hide_header %s;\nproxy_hide_header %s;\n", all[0].Name, all[0].Name)
		}
		value := nq(all[0].Value)
		if len(all) > 1 || all[0].Files != "" {
			v := fmt.Sprintf("$panel_head%d_%d", id, i)
			rest := `$upstream_http_` + strings.ReplaceAll(k, "-", "_")
			for _, s := range standard {
				if strings.EqualFold(s.Name, k) {
					rest = nq(s.Value)
				}
			}
			fmt.Fprintf(out, "map $uri %s {\n\tvolatile;\n", v)
			for _, h := range all {
				if h.Files == "" {
					rest = nq(h.Value)
				}
			}
			fmt.Fprintf(out, "\tdefault %s;\n", rest)
			for _, h := range slices.Backward(all) { // the last word counts, nginx takes the first
				if h.Files != "" {
					fmt.Fprintf(out, "\t%s %s;\n", nq("~"+braked(h.Files)), nq(h.Value))
				}
			}
			out.WriteString("}\n")
			value = v
		}
		if value != `""` {
			fmt.Fprintf(heads, "add_header %s %s always;\n", all[0].Name, value)
		}
	}
}

func (n *Nginx) keep(r *Rules, id int64, out, in *strings.Builder) {
	var own []string // files whose Cache-Control the site writes itself
	whole := false
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, "Cache-Control") || strings.EqualFold(h.Name, "Expires") {
			own = append(own, h.Files)
			whole = whole || h.Files == ""
		}
	}
	if len(r.Keep) == 0 && len(own) == 0 {
		return
	}
	n.Keep = "off"
	if whole {
		return
	}
	a, b, c := fmt.Sprintf("$panel_keep%d", id), fmt.Sprintf("$panel_keep%d_kind", id), fmt.Sprintf("$panel_keep%d_file", id)
	rest := fmt.Sprintf("$panel_keep%d_rest", id)
	all := ""
	for _, k := range r.Keep {
		if k.Type == "" && (k.Files == "" || k.Files == "^/") {
			all = strconv.Itoa(k.Time) + "s"
		}
	}
	// A smaller copy of a picture is of another kind than its original, and is kept as long.
	copies := ""
	for _, k := range slices.Backward(r.Keep) {
		if f := map[string]string{"image/jpeg": `\.jpe?g$`, "image/png": `\.png$`}[k.Type]; f != "" {
			copies += fmt.Sprintf("\t%s %ds;\n", nq("~*"+f), k.Time)
		}
	}
	switch {
	case all == "":
		fmt.Fprintf(out, "map $uri %s {\n\tvolatile;\n\tdefault off;\n%s\t%s 7d;\n}\n", rest, copies, nq("~*"+staticKeep))
	case copies == "":
		rest = all
	default:
		fmt.Fprintf(out, "map $uri %s {\n\tvolatile;\n\tdefault %s;\n%s}\n", rest, all, copies)
	}
	fmt.Fprintf(out, "map $sent_http_content_type %s {\n\tvolatile;\n\tdefault %s;\n", b, rest)
	seen := map[string]bool{}
	for _, k := range slices.Backward(r.Keep) {
		if k.Type != "" && !seen[k.Type] {
			seen[k.Type] = true
			fmt.Fprintf(out, "\t%s %ds;\n", nq("~*^"+strings.ReplaceAll(regexp.QuoteMeta(k.Type), `\*`, "")), k.Time)
		}
	}
	fmt.Fprintf(out, "}\nmap $uri %s {\n\tvolatile;\n\tdefault \"\";\n", c)
	for _, f := range own {
		fmt.Fprintf(out, "\t%s off;\n", nq("~"+braked(f)))
	}
	for _, k := range slices.Backward(r.Keep) {
		if k.Type == "" && k.Files != "" && k.Files != "^/" {
			fmt.Fprintf(out, "\t%s %ds;\n", nq("~"+braked(k.Files)), k.Time)
		}
	}
	fmt.Fprintf(out, "}\nmap %s %s {\n\tvolatile;\n\tdefault %s;\n\t\"\" %s;\n}\n", c, a, c, b)
	n.Keep = a
	fmt.Fprintf(in, "expires %s;\n", a)
}

// fact is the name of a question for nginx, written so that letters may follow.
func fact(p string) string {
	f, _ := FactOf(p)
	return "${" + f.Nginx + "}"
}

func (m *Move) nginx() string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	if m.Note != "" {
		w("# %s", strings.NewReplacer("{", "(", "}", ")", ";", ",").Replace(m.Note))
	}
	match := m.Match
	if m.Any {
		match = "(?i)" + match
	}
	// One question after the other can take the 1 away.
	w(`set $panel_r "1$panel_first";`)
	if m.Not {
		w("if ($uri ~ %s) { set $panel_r 0; }", nq(braked(match)))
		match = "^"
	}
	for i := 0; i < len(m.If); i++ {
		c := m.If[i]
		if !c.Or {
			if strings.Contains(c.What, "$") && c.Is != "like" && c.Is != "same" { // $1 stands for a part of the address
				w("if ($uri !~ %s) { set $panel_r 0; }", nq(braked(match)))
			}
			w("if (%s) { set $panel_r 0; }", c.nginx(true, i == len(m.If)-1))
			continue
		}
		w("set $panel_o 0;")
		for ; ; i++ {
			if strings.Contains(m.If[i].What, "$") {
				w("if ($uri !~ %s) { set $panel_r 0; }", nq(braked(match)))
			}
			w("if (%s) { set $panel_o 1; }", m.If[i].nginx(false, false))
			if !m.If[i].Or {
				break
			}
		}
		w("if ($panel_o = 0) { set $panel_r 0; }")
	}
	refuse := m.Code == Stay || m.Code >= 400
	if refuse {
		if match != "^" {
			w("if ($uri !~ %s) { set $panel_r 0; }", nq(braked(match)))
		}
		if m.Code == Stay {
			w("if ($panel_r = 1) { break; }")
		} else {
			w("if ($panel_r = 1) { return %d; }", m.Code)
		}
		return b.String()
	}
	to, whole := m.To, strings.Contains(m.To, "%{path}")
	shift := 0
	if whole { // the path as a part that was caught is written into addresses correctly, as a variable it is not
		match, shift = "^(?=(.*)$)(?s:.*?)(?:"+match+")", 1
	}
	at := strings.IndexByte(to, '?')
	to = part.ReplaceAllStringFunc(to, func(p string) string {
		switch {
		case p[0] == '$':
			return "$" + strconv.Itoa(int(p[1]-'0')+shift)
		case p == "%{path}":
			return "$1"
		case len(p) == 4 && p[2] >= '1' && p[2] <= '9':
			return "${panel_c" + p[2:3] + "}"
		}
		return fact(p[2 : len(p)-1])
	})
	// nginx adds what was behind the ? of the visitor, unless the new address ends with one.
	if at >= 0 && m.Query != "add" || m.Query == "drop" {
		to += "?"
	}
	if m.Code == 0 && strings.Contains(to, "$") {
		// Put together from parts, an address must not lead out of the site.
		path, _, _ := strings.Cut(to, "?")
		w("if ($uri !~ %s) { set $panel_r 0; }", nq(braked(match)))
		w("set $panel_to \"\";\nif ($panel_r = 1) { set $panel_to %s; }", nq(path))
		w(`if ($panel_to ~ "(?:^|/)\.\.?(?:/|$)") { return 400; }`)
	}
	flag := " last"
	switch {
	case m.Code == 301 || m.Code == 308:
		flag = " permanent"
	case m.Code != 0:
		flag = " redirect"
	case m.On:
		flag = ""
	}
	if m.Code == 303 || m.Code == 307 || m.Code == 308 {
		// nginx knows these answers only for addresses that need no rewriting of signs. The others get 301 or 302.
		w("if ($uri !~ %s) { set $panel_r 0; }", nq(braked(match)))
		w("set $panel_s $panel_r;\nif ($uri ~ \"[^!-~]|[%%?#<>\\\"]\") { set $panel_s 0; }")
		w("set $panel_q \"\";\nif ($args) { set $panel_q \"?$args\"; }")
		answer := strings.TrimSuffix(to, "?")
		if at < 0 && m.Query != "drop" {
			answer += "$panel_q"
		}
		w("if ($uri ~ %s) { set $panel_to %s; }", nq(braked(match)), nq(answer))
		w("if ($panel_s = 1) { return %d $panel_to; }", m.Code)
	}
	w("if ($panel_r = 1) { rewrite %s %s%s; }", nq(braked(match)), nq(to), flag)
	return b.String()
}

// nginx writes a question. other asks for the opposite; caught gives names to what is in brackets.
func (c *Cond) nginx(other, caught bool) string {
	not := c.Not != other
	if c.Is == "file" || c.Is == "folder" {
		place := "$document_root$uri"
		if c.What != "path" {
			place = "$document_root" + part.ReplaceAllStringFunc(c.What, func(p string) string {
				if p[0] == '$' {
					return p
				}
				return fact(p[2 : len(p)-1])
			})
		}
		op := map[string]string{"file": "-f", "folder": "-d"}[c.Is]
		if not {
			op = "!" + op
		}
		return op + " " + nq(place)
	}
	f, _ := FactOf(c.What)
	if c.Is == "same" && !c.Any {
		return "$" + f.Nginx + map[bool]string{true: " != ", false: " = "}[not] + nq(c.Text)
	}
	text := c.Text
	if c.Is == "same" {
		text = "^" + regexp.QuoteMeta(text) + "$"
	} else if caught {
		text = named(text)
	}
	op := "~"
	if c.Any {
		op = "~*"
	}
	if not {
		op = "!" + op
	}
	return "$" + f.Nginx + " " + op + " " + nq(braked(text))
}

// named gives the parts in brackets names, because the next pattern would overwrite numbers.
func named(p string) string {
	var b strings.Builder
	n, class := 0, false
	for i := 0; i < len(p); i++ {
		c := p[i]
		b.WriteByte(c)
		switch {
		case c == '\\' && i+1 < len(p):
			i++
			b.WriteByte(p[i])
		case class:
			class = c != ']'
		case c == '[':
			class = true
			if i+1 < len(p) && p[i+1] == '^' {
				i++
				b.WriteByte('^')
			}
			if i+1 < len(p) && p[i+1] == ']' {
				i++
				b.WriteByte(']')
			}
		case c == '(' && (i+1 >= len(p) || p[i+1] != '?'):
			if n++; n <= 9 {
				b.WriteString("?<panel_c" + strconv.Itoa(n) + ">")
			}
		}
	}
	return b.String()
}

// Server writes the rules for somebody who wants to use them on a server of their own.
func (r *Rules) Server(domain string) string {
	n := r.Nginx(1, nil)
	var b strings.Builder
	b.WriteString("# Beside the server block\nmap $https $panel_https { default off; on on; }\n" + n.Beside)
	b.WriteString("\nserver {\n\tserver_name " + cmp.Or(domain, "example.com") + ";\n\t# listen, root and certificates stay as they are\n\n")
	if len(r.Index) > 0 {
		b.WriteString("\tindex " + strings.Join(r.Index, " ") + ";\n")
	}
	if n.Heads != "" {
		b.WriteString("\t" + strings.ReplaceAll(strings.TrimRight(n.Heads, "\n"), "\n", "\n\t") + "\n")
	}
	if n.Inside != "" {
		b.WriteString("\tuninitialized_variable_warn off;\n\tset $panel_first \"$panel_in\";\n\tset $panel_in 1;\n\t" + strings.ReplaceAll(strings.TrimRight(n.Inside, "\n"), "\n", "\n\t") + "\n")
	}
	b.WriteString("}\n")
	return strings.ReplaceAll(b.String(), brake, "")
}
