package dns

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// Serial stands in the text of File for the number of the version.
const Serial = "SOA_SERIAL"

// aliasMark is a comment for other programs. Read knows it, so what the panel writes out it can also read.
const aliasMark = ";=ALIAS "

var (
	reMail  = regexp.MustCompile(`^[a-z0-9][a-z0-9.+_-]{0,60}@[a-z0-9][a-z0-9.-]{1,180}[a-z0-9]$`)
	soaSays = core.T("Whole numbers of seconds, from one minute to 60 days.", "Bir dakikadan 60 güne kadar tam saniye değerleri.")
)

func soa(zone string, s *core.SOA) (mail, numbers string, err error) {
	if s == nil {
		s = &core.SOA{}
	}
	mail = "hostmaster." + zone + "."
	if m := strings.ToLower(strings.TrimSpace(s.Mail)); m != "" {
		if !reMail.MatchString(m) || strings.Contains(m, "..") {
			return "", "", core.Bad("mail", core.T("Write an e-mail address.", "Bir e-posta adresi yazın."))
		}
		name, domain, _ := strings.Cut(m, "@")
		mail = strings.ReplaceAll(name, ".", `\.`) + "." + domain + "."
	}
	for i, x := range []struct {
		field    string
		n, usual int
	}{{"refresh", s.Refresh, 7200}, {"retry", s.Retry, 3600}, {"expire", s.Expire, 1209600}, {"minimum", s.Minimum, 3600}} {
		if x.n == 0 {
			x.n = x.usual
		}
		if x.n < 60 || x.n > 60*86400 {
			return "", "", core.Bad(x.field, soaSays)
		}
		if i > 0 {
			numbers += " "
		}
		numbers += strconv.Itoa(x.n)
	}
	return mail, numbers, nil
}

// File writes a zone the way BIND reads it. look finds the addresses of an ALIAS; without it they are left out.
func File(z core.Zone, look func(name string) []netip.Addr) (string, error) {
	var b strings.Builder
	ns := "ns1." + z.Name + "."
	for _, r := range z.Records {
		if r.Type == "NS" && (r.Name == "@" || r.Name == "") {
			if ns = dot(r.Value); ns == "@." {
				ns = z.Name + "."
			}
			break
		}
	}
	mail, numbers, err := soa(z.Name, z.SOA)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "$ORIGIN %s.\n$TTL 3600\n@ IN SOA %s %s (\n\t"+Serial+"\n\t%s )\n", z.Name, ns, mail, numbers)
	for _, r := range z.Records {
		line, err := Line(r)
		if err != nil {
			return "", err
		}
		if r.Type != "ALIAS" {
			b.WriteString(line + "\n")
			continue
		}
		b.WriteString(aliasMark + line + "\n")
		if look == nil {
			continue
		}
		for _, a := range look(strings.TrimSuffix(strings.ToLower(r.Value), ".")) {
			x := core.Record{Name: r.Name, Type: "A", Value: a.String(), TTL: r.TTL}
			if x.TTL == 0 {
				x.TTL = 300 // the other name may move at any time
			}
			if !a.Is4() {
				x.Type = "AAAA"
			}
			line, err := Line(x)
			if err != nil {
				return "", err
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String(), nil
}

// Found is what came out of a zone file.
type Found struct {
	Records []core.Record `json:"records"`
	Left    []Left        `json:"left"` // what is not taken, and why
	More    int           `json:"more,omitempty"`
}

type Left struct {
	Line int       `json:"line"`
	Text string    `json:"text"`
	Why  core.Text `json:"why"`
}

// What is read at most. A zone file of a real domain has some hundred lines.
const (
	MostFile    = 2 << 20
	MostRecords = 2000
	mostLeft    = 200
	mostWords   = 400
)

type word struct {
	text   string // as it stands there, with its backslashes
	quoted bool
}

type entry struct {
	line   int
	raw    string // the first line of it
	same   bool   // it begins with a space: the name above goes on
	words  []word
	broken core.Text
}

// entries cuts a zone file into its entries: brackets join lines, ; begins a comment, quotes keep spaces.
func entries(text string, each func(entry) bool) {
	var e entry
	depth := 0
	flush := func() bool {
		go1 := len(e.words) == 0 || each(e)
		e, depth = entry{}, 0
		return go1
	}
	at := 0
	for line := range strings.Lines(text) {
		at++
		line = strings.TrimRight(line, "\r\n")
		if rest, ok := strings.CutPrefix(line, aliasMark); ok && depth == 0 {
			line = rest
		}
		if len(e.words) == 0 {
			e.line, e.raw = at, line
			e.same = line != "" && (line[0] == ' ' || line[0] == '\t')
		}
		for i := 0; i < len(line); {
			switch c := line[i]; {
			case c == ';':
				i = len(line)
			case c == ' ' || c == '\t' || c == '\f' || c == '\v':
				i++
			case c == '(':
				depth++
				i++
			case c == ')':
				if depth--; depth < 0 {
					depth = 0
					e.broken = core.T("There is a ) without a ( before it.", "Öncesinde ( olmayan bir ) var.")
				}
				i++
			case c == '"':
				j := i + 1
				for j < len(line) && line[j] != '"' {
					if line[j] == '\\' {
						j++
					}
					j++
				}
				if j >= len(line) {
					e.broken = core.T("A quotation mark is missing.", "Bir tırnak işareti eksik.")
					j = len(line)
				}
				e.words = append(e.words, word{line[i+1 : min(j, len(line))], true})
				i = j + 1
			default:
				j := i
				for j < len(line) && !strings.ContainsRune(" \t\f\v;()\"", rune(line[j])) {
					if line[j] == '\\' {
						j++
					}
					j++
				}
				j = min(j, len(line))
				e.words = append(e.words, word{line[i:j], false})
				i = j
			}
			if len(e.words) > mostWords {
				e.words = e.words[:mostWords]
				e.broken = core.T("This entry is too long.", "Bu kayıt çok uzun.")
			}
		}
		if depth == 0 && !flush() {
			return
		}
	}
	if depth > 0 {
		e.broken = core.T("The bracket is never closed.", "Parantez hiç kapanmıyor.")
	}
	flush()
}

var reTTL = regexp.MustCompile(`^([0-9]{1,9}|([0-9]{1,6}[smhdw]){1,5})$`)

func seconds(s string) (int, bool) {
	s = strings.ToLower(s)
	if !reTTL.MatchString(s) {
		return 0, false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	sum, n := 0, 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
			continue
		}
		sum += n * map[rune]int{'s': 1, 'm': 60, 'h': 3600, 'd': 86400, 'w': 604800}[c]
		n = 0
	}
	return min(sum, 1<<30), true
}

var (
	whySelf   = core.T("The panel writes this itself.", "Bunu panel kendisi yazar.")
	whyNS     = core.T("The name servers of the domain stay those of this panel.", "Alan adının ad sunucuları bu panelinkiler olarak kalır.")
	whyOther  = core.T("It belongs to another domain.", "Başka bir alan adına ait.")
	whyKind   = core.T("This kind of record is not supported here.", "Bu kayıt türü burada desteklenmiyor.")
	whyInside = core.T("It would read another file, and that is not allowed here. Paste that file separately.", "Başka bir dosyayı okurdu, buna burada izin verilmez. O dosyayı ayrıca yapıştırın.")
	whyMake   = core.T("It makes many records with a counter. Write out the ones you need.", "Sayaçla çok sayıda kayıt üretir. Gerekenleri tek tek yazın.")
	whyTwice  = core.T("It stands there twice.", "İki kez yazılmış.")
	whyMany   = core.Tf("A domain can have at most %d records.", "Bir alan adının en fazla %d kaydı olabilir.", MostRecords)
	whyRead   = core.T("This line cannot be read.", "Bu satır okunamıyor.")
	whyName   = core.T("The name is not one a record can have.", "Ad, bir kaydın alabileceği bir ad değil.")
)

// Read takes the records out of a zone file in the form of BIND, which other panels write too. It never opens another
// file, and what it does not take it tells.
func Read(text, zone string) (*Found, error) {
	if len(text) > MostFile {
		return nil, core.Bad("text", core.Tf("This is too long. At most %d MB are read.", "Bu çok uzun. En fazla %d MB okunur.", MostFile>>20))
	}
	out := &Found{Records: []core.Record{}, Left: []Left{}}
	leave := func(e entry, why core.Text) {
		if len(out.Left) >= mostLeft {
			out.More++
			return
		}
		raw := strings.ToValidUTF8(strings.TrimSpace(e.raw), "?")
		if len(raw) > 200 {
			raw = strings.ToValidUTF8(raw[:200], "") + "…"
		}
		out.Left = append(out.Left, Left{e.line, raw, why})
	}
	seen := map[string]bool{}
	origin, owner := zone, ""
	ttl := 0
	entries(text, func(e entry) bool {
		if out.More > 10*MostRecords { // this is no zone file: the rest is only counted
			out.More++
			return true
		}
		first := e.words[0]
		if e.broken.EN != "" {
			leave(e, e.broken)
			return true
		}
		if !e.same && !first.quoted && strings.HasPrefix(first.text, "$") {
			arg := ""
			if len(e.words) > 1 {
				arg = e.words[1].text
			}
			switch strings.ToUpper(first.text) {
			case "$ORIGIN":
				origin = full(arg, origin)
				if origin == "" {
					leave(e, whyName)
				}
			case "$TTL":
				if n, ok := seconds(arg); ok {
					ttl = n
				} else {
					leave(e, whyRead)
				}
			case "$INCLUDE":
				leave(e, whyInside)
			case "$GENERATE":
				leave(e, whyMake)
			default:
				leave(e, whyRead)
			}
			return true
		}
		w := e.words
		if !e.same {
			owner = ""
			if !first.quoted {
				owner = full(first.text, origin)
			}
			w = w[1:]
		}
		// The time and the class stand in any order before the kind.
		r := core.Record{TTL: ttl}
		for len(w) > 0 && !w[0].quoted {
			if n, ok := seconds(w[0].text); ok {
				r.TTL = n
			} else if !strings.EqualFold(w[0].text, "IN") {
				break
			}
			w = w[1:]
		}
		if len(w) < 2 || w[0].quoted {
			leave(e, whyRead)
			return true
		}
		r.Type = strings.ToUpper(w[0].text)
		if r.Type == "ANAME" {
			r.Type = "ALIAS"
		}
		if r.Type == "SOA" {
			leave(e, whySelf)
			return true
		}
		if slices.Contains([]string{"RRSIG", "NSEC", "NSEC3", "NSEC3PARAM", "DNSKEY", "CDS", "CDNSKEY", "TYPE65534"}, r.Type) {
			return true // the signatures of the old place, hundreds of them: they mean nothing here
		}
		if ByName(r.Type) == nil {
			leave(e, whyKind)
			return true
		}
		if owner == "" {
			leave(e, whyName)
			return true
		}
		if owner != zone && !strings.HasSuffix(owner, "."+zone) {
			leave(e, whyOther)
			return true
		}
		if r.Type == "NS" && owner == zone {
			leave(e, whyNS)
			return true
		}
		r.Name = owner + "."
		if r.TTL != 0 {
			r.TTL = min(max(r.TTL, 60), 604800)
		}
		r.Value = value(r.Type, w[1:], origin)
		r, err := Clean(zone, r)
		if err != nil {
			leave(e, core.AsError(err).Msg)
			return true
		}
		key, _ := Line(core.Record{Name: r.Name, Type: r.Type, Value: r.Value, Prio: r.Prio})
		if seen[key] {
			leave(e, whyTwice)
			return true
		}
		if len(out.Records) >= MostRecords {
			leave(e, whyMany)
			return true
		}
		seen[key] = true
		out.Records = append(out.Records, r)
		return true
	})
	return out, nil
}

// full makes a whole name from one in a zone file, without the dot at the end. It returns "" for one that cannot be.
func full(s, origin string) string {
	s = strings.ToLower(s)
	switch {
	case s == "@":
		return origin
	case strings.HasSuffix(s, "."):
		s = strings.TrimSuffix(s, ".")
	case origin == "":
		return ""
	default:
		s += "." + origin
	}
	if s = ascii(s); !fits(s) {
		return ""
	}
	return s
}

// value puts the words after the kind together the way Clean reads them. Names get their dot at the end.
func value(kind string, w []word, origin string) string {
	name := func(i int) string {
		if i >= len(w) || w[i].quoted {
			return "?"
		}
		if w[i].text == "." {
			return "."
		}
		if n := full(w[i].text, origin); n != "" {
			return n + "."
		}
		return "?"
	}
	all := func(from int) string {
		var b strings.Builder
		for i := from; i < len(w); i++ {
			if i > from {
				b.WriteByte(' ')
			}
			b.WriteString(w[i].text)
		}
		return b.String()
	}
	switch kind {
	case "CNAME", "ALIAS", "NS", "PTR":
		if len(w) != 1 {
			return "?"
		}
		return name(0)
	case "MX":
		if len(w) != 2 {
			return "?"
		}
		return w[0].text + " " + name(1)
	case "SRV":
		if len(w) != 4 {
			return "?"
		}
		return w[0].text + " " + w[1].text + " " + w[2].text + " " + name(3)
	case "CAA":
		if len(w) != 3 {
			return "?"
		}
		return w[0].text + " " + w[1].text + ` "` + w[2].text + `"`
	case "TXT":
		var b strings.Builder
		for _, x := range w { // a quotation mark inside has its backslash already
			b.WriteString(`"` + x.text + `"`)
		}
		return b.String()
	}
	return all(0)
}
