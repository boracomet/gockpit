package foreign

import (
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// oldNames are names of a zone that only made sense on the old server.
var oldNames = []string{"cpanel", "webmail", "whm", "webdisk", "cpcalendars", "cpcontacts", "autoconfig", "autodiscover", "ns1", "ns2", "ns3", "ns4", "localhost", "_autodiscover._tcp", "_caldav._tcp", "_caldavs._tcp", "_carddav._tcp", "_carddavs._tcp", "_cpanel-dcv-test-record", "_acme-challenge", "whmcs", "plesk"}

var kinds = []string{"A", "AAAA", "CNAME", "MX", "TXT", "SRV", "CAA"}

// zone adds a zone. Records nobody can use are left out one by one.
func (r *reader) zone(domain string, recs []core.Record) {
	d, err := core.Domain("domain", domain)
	if err != nil || slices.ContainsFunc(r.f.Parcel.Zones, func(z core.Zone) bool { return z.Name == d }) {
		return
	}
	out, bad := []core.Record{}, 0
	for _, x := range recs {
		x.Name = strings.ToLower(strings.TrimSuffix(x.Name, "."))
		switch {
		case x.Name == d || x.Name == "" || x.Name == "@":
			x.Name = "@"
		case strings.HasSuffix(x.Name, "."+d):
			x.Name = strings.TrimSuffix(x.Name, "."+d)
		}
		x.Type = strings.ToUpper(x.Type)
		switch {
		case x.Type == "SOA", x.Type == "NS" && x.Name == "@", slices.Contains(oldNames, x.Name), strings.HasPrefix(x.Name, "_acme-challenge"):
			continue // the panel writes these itself
		case x.Type == "TXT" && strings.HasSuffix(x.Name, "._domainkey") && strings.HasPrefix(x.Name, "default.") && r.mailHere(d):
			continue // the key stayed on the old server; the panel makes its own
		case x.Type != "NS" && !slices.Contains(kinds, x.Type):
			bad++
			continue
		}
		if x.Type != "TXT" && x.Type != "CAA" {
			x.Value = strings.TrimSuffix(x.Value, ".")
		}
		x.ID = int64(len(out) + 1)
		if !slices.ContainsFunc(out, func(o core.Record) bool { return o.Name == x.Name && o.Type == x.Type && o.Value == x.Value }) {
			out = append(out, x)
		}
	}
	if bad > 0 {
		r.note("%d DNS records of %s are of a kind this panel does not have.", "%[2]s alan adının %[1]d DNS kaydı bu panelde olmayan türden.", bad, d)
	}
	if len(out) > 0 && len(out) <= 1900 {
		r.f.Parcel.Zones = append(r.f.Parcel.Zones, core.Zone{Name: d, Records: out})
	}
}

func (r *reader) mailHere(domain string) bool {
	return slices.ContainsFunc(r.f.Parcel.Mail, func(m core.ParcelMail) bool { return m.Domain == domain })
}

// parseZone reads a zone file the way BIND writes and people edit it.
func parseZone(text, origin string) (out []core.Record) {
	origin = strings.ToLower(strings.TrimSuffix(origin, "."))
	base, name, ttl := origin, origin, 0
	full := func(s string) string {
		s = strings.ToLower(s)
		if s == "@" {
			return base
		}
		if t, ok := strings.CutSuffix(s, "."); ok {
			return t
		}
		return s + "." + base
	}
	for _, l := range zoneLines(text) {
		w := l.words
		if len(w) == 0 || len(out) > 5000 {
			continue
		}
		switch strings.ToUpper(w[0].text) {
		case "$ORIGIN":
			if len(w) > 1 {
				base = strings.TrimSuffix(full(w[1].text), ".")
			}
			continue
		case "$TTL":
			if len(w) > 1 {
				ttl = seconds(w[1].text)
			}
			continue
		case "$INCLUDE", "$GENERATE":
			continue
		}
		if !l.indented {
			name = full(w[0].text)
			w = w[1:]
		}
		r := core.Record{Name: name, TTL: ttl}
		for len(w) > 0 && !w[0].quoted {
			t := strings.ToUpper(w[0].text)
			if t == "IN" {
				w = w[1:]
				continue
			}
			if n := seconds(t); n > 0 {
				r.TTL, w = n, w[1:]
				continue
			}
			break
		}
		if len(w) < 2 {
			continue
		}
		r.Type = strings.ToUpper(w[0].text)
		v := w[1:]
		switch r.Type {
		case "TXT", "SPF":
			r.Type = "TXT"
			for _, x := range v {
				r.Value += x.text
			}
		case "MX":
			if len(v) != 2 {
				continue
			}
			r.Prio, _ = strconv.Atoi(v[0].text)
			r.Value = full(v[1].text)
		case "SRV":
			if len(v) != 4 {
				continue
			}
			r.Prio, _ = strconv.Atoi(v[0].text)
			r.Value = v[1].text + " " + v[2].text + " " + full(v[3].text)
		case "CNAME", "NS":
			r.Value = full(v[0].text)
		case "CAA":
			if len(v) != 3 {
				continue
			}
			r.Value = v[0].text + " " + v[1].text + ` "` + v[2].text + `"`
		default:
			r.Value = v[0].text
		}
		out = append(out, r)
	}
	return out
}

// seconds reads 3600, 1H or 1W2D.
func seconds(s string) (n int) {
	num, any := 0, false
	for _, c := range strings.ToUpper(s) {
		if c >= '0' && c <= '9' {
			num, any = num*10+int(c-'0'), true
			if num > 1<<31 {
				return 0
			}
			continue
		}
		by, ok := map[rune]int{'S': 1, 'M': 60, 'H': 3600, 'D': 86400, 'W': 604800}[c]
		if !ok || !any {
			return 0
		}
		n, num, any = n+num*by, 0, false
	}
	return n + num
}

type word struct {
	text   string
	quoted bool
}

type zoneLine struct {
	words    []word
	indented bool
}

// zoneLines cuts a zone file into its entries: brackets join lines, a semicolon starts a comment, quotes hold spaces.
func zoneLines(text string) (out []zoneLine) {
	var l zoneLine
	var w strings.Builder
	begun, quoted, comment, deep, first := false, false, false, 0, true
	end := func(q bool) {
		if begun {
			l.words = append(l.words, word{w.String(), q})
		}
		w.Reset()
		begun = false
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if comment && c != '\n' {
			continue
		}
		if quoted {
			switch {
			case c == '\\' && i+1 < len(text):
				i++
				w.WriteByte(text[i])
			case c == '"':
				quoted = false
				end(true)
			case c != '\n':
				w.WriteByte(c)
			}
			continue
		}
		switch c {
		case ' ', '\t', '\r':
			end(false)
			if first {
				l.indented = true
			}
		case '\n':
			comment = false
			end(false)
			if deep == 0 {
				if len(l.words) > 0 {
					out = append(out, l)
				}
				l, first = zoneLine{}, true
				continue
			}
		case ';':
			end(false)
			comment = true
		case '(':
			end(false)
			deep++
		case ')':
			end(false)
			deep = max(deep-1, 0)
		case '"':
			end(false)
			quoted, begun = true, true
		case '\\':
			if i+1 < len(text) {
				i++
				w.WriteByte(text[i])
				begun = true
			}
		default:
			w.WriteByte(c)
			begun = true
		}
		first = false
	}
	end(quoted)
	if len(l.words) > 0 {
		out = append(out, l)
	}
	return out
}
