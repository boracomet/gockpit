package engine

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Who may come into a site: the rules of core.Gate in the words of each web server. Nginx decides with one map, Apache
// with nested Require blocks, OpenLiteSpeed with rewrite rules and a small file that knows countries and networks.

const (
	gateOpen = `/\.well-known/acme-challenge/|/\.panel/` // certificates and error pages are for everybody
	fieldEnd = `\n`
	// OpenLiteSpeed hands rules a single value about an address, and only under a name that begins like this one.
	lsVisitor = "GEOIP_VISITOR" // COUNTRY,NETWORKS,
)

type gate struct {
	On    bool
	Page  string // what those see who are kept out
	Nets  []gateNets
	Lines []gateLine // nginx: the first one that fits decides
	Stop  bool       // … and this decides about the rest
	id    int64
	g     *core.Gate
	own   string // the site's own page for 403
}

type gateNets struct {
	Name string
	Nets []string
}

type gateLine struct {
	Match string
	Stop  bool
}

func gateOf(s *core.Site) gate {
	w := gate{On: s.Gate.On(), Page: "/.panel/blocked.html", id: s.ID, g: &s.Gate, own: s.Pages["403"]}
	if !w.On {
		return w
	}
	open := gateOpen
	if w.own != "" {
		w.Page = w.own
		open += "|" + regexp.QuoteMeta(w.own) + `\z`
	}
	// What nginx looks at: COUNTRY NETWORKS METHOD ⏎ BROWSER ⏎ ADDRESS. Neither of the first two lines can hold a line
	// break, so nothing a visitor sends can pretend to be another field.
	const field = `[^` + fieldEnd + `]*` + fieldEnd
	w.Lines = append(w.Lines, gateLine{Match: "^" + field + field + "(?:" + open + ")"})
	rules := s.Gate.Active()
	for i, r := range rules {
		if _, nets := r.Split(); len(nets) > 0 {
			w.Nets = append(w.Nets, gateNets{fmt.Sprintf("%d_%d", s.ID, i), nets})
		}
	}
	at := 0
	for _, r := range rules {
		lands, nets := r.Split()
		from := `[^ ]* [01]* `
		var some []string
		if len(lands) > 0 {
			some = append(some, "(?:"+strings.Join(lands, "|")+`) [01]* `)
		}
		if len(nets) > 0 {
			some = append(some, fmt.Sprintf(`[^ ]* [01]{%d}1[01]* `, at))
			at++
		}
		if len(some) > 0 {
			from = "(?:" + strings.Join(some, "|") + ")"
		}
		how := `[^` + fieldEnd + ` ]*`
		if r.Method == "GET" {
			how = "(?:GET|HEAD)"
		} else if r.Method != "" {
			how = r.Method
		}
		who, where := field, ""
		if p := r.AgentPattern(); p != "" {
			who = `[^` + fieldEnd + `]*(?i:` + p + `)` + field
		}
		if p := r.PathPattern(); p != "" {
			where = "(?s:" + p + `)\z`
		}
		w.Lines = append(w.Lines, gateLine{"^" + from + how + fieldEnd + who + where, r.Do == "block"})
	}
	switch s.Gate.Mode {
	case core.GateOnly:
		w.Stop = true
		w.Lines = append(w.Lines, gateLine{"^(?:" + strings.Join(s.Gate.Lands, "|") + "|" + core.AtHome + ") ", false})
	case core.GateNot:
		w.Lines = append(w.Lines, gateLine{"^(?:" + strings.Join(s.Gate.Lands, "|") + ") ", true})
	}
	return w
}

// Apache is what has to be true for a visitor of Apache.
func (w gate) Apache() string {
	if !w.On {
		return "Require all granted\n"
	}
	any := func(what string, all []string) string {
		return "<Require" + what + ">\n" + strings.Join(all, "") + "</Require" + what + ">\n"
	}
	rest := "Require all granted\n"
	var lands []string
	for _, c := range w.g.Lands {
		lands = append(lands, "Require land-"+c+"\n")
	}
	switch w.g.Mode {
	case core.GateOnly:
		rest = any("Any", append(lands, "Require land-home\n"))
	case core.GateNot:
		rest = any("Any", []string{"Require land-home\n", any("All", []string{rest, any("None", lands)})})
	}
	for _, r := range slices.Backward(w.g.Active()) {
		var fits, from []string
		lands, nets := r.Split()
		for _, c := range lands {
			from = append(from, "Require land-"+c+"\n")
		}
		if len(nets) > 0 {
			from = append(from, "Require ip "+strings.Join(nets, " ")+"\n")
		}
		if len(from) > 0 {
			fits = append(fits, any("Any", from))
		}
		if r.Method != "" {
			fits = append(fits, "Require method "+r.Method+"\n")
		}
		if p := r.PathPattern(); p != "" {
			fits = append(fits, `Require expr "%{REQUEST_URI} =~ m#(?s)^(?:`+p+")\\z#\"\n")
		}
		if p := r.AgentPattern(); p != "" {
			fits = append(fits, `Require expr "%{HTTP_USER_AGENT} =~ m#(?:`+p+")#i\"\n")
		}
		if len(fits) == 0 {
			fits = []string{"Require all granted\n"}
		}
		if r.Do == "allow" {
			rest = any("Any", []string{any("All", fits), rest})
		} else {
			rest = any("All", []string{any("None", []string{any("All", fits)}), rest})
		}
	}
	// Only what the visitor asked for is judged, not where the site leads it afterwards (index.php, error pages).
	return any("Any", []string{"Require env REDIRECT_STATUS\n", "Require expr \"%{IS_SUBREQ} == 'true'\"\n", rest})
}

// Own is the site's own page for people who are kept out.
func (w gate) Own() string { return w.own }

// LiteSpeed are the rules for OpenLiteSpeed when it stands in front.
func (w gate) LiteSpeed() string {
	if !w.On {
		return ""
	}
	open := "^(?:" + gateOpen
	if w.own != "" {
		open += "|" + regexp.QuoteMeta(w.own) + "$"
	}
	open += ")"
	type rule struct {
		conds []string
		stop  bool
	}
	all := []rule{
		// OpenLiteSpeed shows rules the address as it was written, so /open/../closed/ would look open. No browser asks like that.
		{[]string{`RewriteCond %{REQUEST_URI} "/\.\.?(/|$)"`}, true},
		{conds: []string{`RewriteCond %{REQUEST_URI} "` + open + `"`}},
	}
	for i, r := range w.g.Active() {
		var c []string
		lands, nets := r.Split()
		if len(lands) > 0 {
			c = append(c, "RewriteCond %{ENV:"+lsVisitor+"} ^("+strings.Join(lands, "|")+"),")
		}
		if len(nets) > 0 {
			if len(c) > 0 {
				c[0] += " [OR]"
			}
			c = append(c, fmt.Sprintf("RewriteCond %%{ENV:%s} ,%d_%d,", lsVisitor, w.id, i))
		}
		if r.Method == "GET" {
			c = append(c, "RewriteCond %{REQUEST_METHOD} ^(GET|HEAD)$")
		} else if r.Method != "" {
			c = append(c, "RewriteCond %{REQUEST_METHOD} ^"+r.Method+"$")
		}
		if p := r.PathPattern(); p != "" {
			c = append(c, `RewriteCond %{REQUEST_URI} "^(?:`+p+`)$"`)
		}
		if p := r.AgentPattern(); p != "" {
			c = append(c, `RewriteCond %{HTTP_USER_AGENT} "(`+p+`)" [NC]`)
		}
		all = append(all, rule{c, r.Do == "block"})
	}
	switch w.g.Mode {
	case core.GateOnly:
		all = append(all, rule{[]string{"RewriteCond %{ENV:" + lsVisitor + "} !^(" + strings.Join(w.g.Lands, "|") + "|" + core.AtHome + "),"}, true})
	case core.GateNot:
		all = append(all, rule{[]string{"RewriteCond %{ENV:" + lsVisitor + "} ^(" + strings.Join(w.g.Lands, "|") + "),"}, true})
	}
	var b strings.Builder
	for i, r := range all {
		for _, c := range r.conds {
			b.WriteString(c + "\n")
		}
		if r.stop {
			b.WriteString("RewriteRule .* - [F,L]\n")
		} else if left := len(all) - 1 - i; left > 0 {
			fmt.Fprintf(&b, "RewriteRule .* - [S=%d]\n", left)
		} else {
			b.WriteString("RewriteRule .* -\n")
		}
	}
	return b.String()
}

// Countries

// landsUsed are the countries the sites ask for. s is the site that changes just now.
func landsUsed(s *core.Site) (map[string]bool, error) {
	all, err := gated(s)
	out := map[string]bool{}
	for _, o := range all {
		for _, c := range o.Gate.Used() {
			out[c] = true
		}
	}
	return out, err
}

// gated are the sites that do not let everybody in.
func gated(s *core.Site) ([]core.Site, error) {
	all, err := loadAll[core.Site]("sites")
	if s != nil {
		all = append(slices.DeleteFunc(all, func(o core.Site) bool { return o.ID == s.ID }), *s)
	}
	all = slices.DeleteFunc(all, func(o core.Site) bool { return !o.Gate.On() })
	slices.SortFunc(all, func(a, b core.Site) int { return int(a.ID - b.ID) })
	return all, err
}

func landsPath() string {
	switch front() {
	case "apache":
		return brand.Etc + "/apache/sites/0-lands.conf"
	case "openlitespeed", "litespeed":
		return brand.Etc + "/litespeed/lands.mmdb"
	}
	return brand.Etc + "/nginx/lands.conf"
}

// landFiles tells the web server in front the networks of the countries the sites ask for.
func landFiles(st *steps, s *core.Site) error {
	sites, err := gated(s)
	if err != nil {
		return err
	}
	path := landsPath()
	if len(sites) == 0 && !exists(path) {
		return nil
	}
	if len(sites) > 0 && front() == "litespeed" {
		return core.Conflict(core.T("LiteSpeed Enterprise cannot follow rules about visitors yet. Put Nginx in front of it.", "LiteSpeed Enterprise ziyaretçi kurallarını henüz uygulayamıyor. Önüne Nginx koyun."))
	}
	codes, err := landsUsed(s)
	if err != nil {
		return err
	}
	key := path + fmt.Sprint(landsAge() < 1<<61)
	for _, o := range sites {
		key += fmt.Sprintf(" %d %v", o.ID, o.Gate)
	}
	if st.lands == key {
		return nil
	}
	st.lands = key
	list := &lands{}
	made := time.Time{}
	if len(codes) > 0 {
		if list, err = readLands(); err != nil {
			return err
		}
		if f, err := os.Stat(landFile); err == nil {
			made = f.ModTime()
		}
	}
	var b strings.Builder
	switch front() {
	case "apache":
		b.WriteString("# Written by the panel: networks of countries.\n<AuthzProviderAlias ip land-home \"")
		for _, p := range ownNets() {
			b.WriteString(p.String() + " ")
		}
		b.WriteString("\">\n</AuthzProviderAlias>\n")
		for _, c := range slices.Sorted(maps.Keys(codes)) {
			b.WriteString("<AuthzProviderAlias ip land-" + c + " \"")
			list.nets(map[string]bool{c: true}, func(p netip.Prefix, _ string) { b.WriteString(p.String() + " ") })
			b.WriteString("\">\n</AuthzProviderAlias>\n")
		}
	case "nginx":
		b.WriteString("# Written by the panel: networks of countries.\ngeo $remote_addr $panel_land {\n\tdefault \"\";\n")
		for _, p := range ownNets() {
			b.WriteString("\t" + p.String() + " \"" + core.AtHome + "\";\n")
		}
		list.nets(codes, func(p netip.Prefix, code string) { b.WriteString("\t" + p.String() + " " + code + ";\n") })
		b.WriteString("}\n")
	default:
		t := &landTree{}
		list.nets(codes, func(p netip.Prefix, code string) { t.paint(p, func(v landMark) landMark { v.land = code; return v }) })
		for _, p := range ownNets() {
			t.paint(p, func(v landMark) landMark { v.land = core.AtHome; return v })
		}
		for _, o := range sites {
			for i, r := range o.Gate.Active() {
				_, nets := r.Split()
				for _, n := range nets {
					p, err := netip.ParsePrefix(n)
					if err != nil {
						a, err := netip.ParseAddr(n)
						if err != nil {
							return err
						}
						p = netip.PrefixFrom(a, a.BitLen())
					}
					t.paint(p, func(v landMark) landMark {
						if mark := fmt.Sprintf("%d_%d,", o.ID, i); !strings.Contains(","+v.nets, ","+mark) {
							v.nets += mark
						}
						return v
					})
				}
			}
		}
		b.Write(t.file(made))
	}
	return st.put(path, b.String(), 0o644)
}

// landsAgain gives the web server the networks of a new list.
func (e *Engine) landsAgain(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := &steps{changed: map[string]bool{}}
	err := landFiles(st, nil)
	if err == nil && len(st.changed) == 0 {
		return nil
	}
	if err == nil {
		err = testWeb(ctx)
	}
	if err != nil {
		st.back()
		return err
	}
	return e.reloadWeb(ctx)
}

// needLands makes sure that there is a list when a site asks for countries.
func (e *Engine) needLands(ctx context.Context, s *core.Site, log func(string)) error {
	if len(s.Gate.Used()) == 0 || landsAge() < 1<<61 {
		return nil
	}
	log("› " + landSource)
	return e.fetchLands(ctx)
}

func (e *Engine) gates() {
	// Where an address comes from.
	add(e, "land.of", func(ctx context.Context, in struct {
		Address string
		Fetch   bool
	}, _ func(string)) (any, error) {
		a, err := netip.ParseAddr(strings.TrimSpace(in.Address))
		if err != nil {
			return nil, core.Bad("address", core.T("Write an IP address such as 203.0.113.7.", "203.0.113.7 gibi bir IP adresi yazın."))
		}
		var out struct {
			Land string `json:"land"`
		}
		if landsAge() > 1<<61 {
			if !in.Fetch {
				return out, nil
			}
			if err := e.fetchLands(ctx); err != nil {
				return nil, err
			}
		}
		l, err := readLands()
		if err != nil {
			return nil, err
		}
		out.Land = l.of(a)
		return out, nil
	})
}

func ownAddresses() (out []netip.Addr) {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// landTree is a file in the format OpenLiteSpeed reads (MaxMind DB 2.0), made from networks.
type landTree struct {
	root *landNode
}

type landMark struct{ land, nets string }

type landNode struct {
	kids [2]*landNode
	mark landMark // of a leaf
}

func (n *landNode) leaf() bool { return n.kids[0] == nil }

// paint changes the mark of every address of a network.
func (t *landTree) paint(p netip.Prefix, change func(landMark) landMark) {
	if t.root == nil {
		t.root = &landNode{}
	}
	x := p.Addr().As16()
	many := p.Bits()
	if p.Addr().Is4() {
		x[10], x[11] = 0, 0 // the file keeps IPv4 at ::1.2.3.4
		many += 96
	}
	n := t.root
	for i := range many {
		if n.leaf() {
			n.kids = [2]*landNode{{mark: n.mark}, {mark: n.mark}}
		}
		n = n.kids[x[i/8]>>(7-i%8)&1]
	}
	var all func(n *landNode)
	all = func(n *landNode) {
		if n.leaf() {
			n.mark = change(n.mark)
			return
		}
		all(n.kids[0])
		all(n.kids[1])
	}
	all(n)
}

// file is what OpenLiteSpeed reads. A list without a date is dated 1970 and one second: zero counts as damaged there.
func (t *landTree) file(made time.Time) []byte {
	if t.root == nil {
		t.root = &landNode{}
	}
	if t.root.leaf() {
		t.root.kids = [2]*landNode{{mark: t.root.mark}, {mark: t.root.mark}}
	}
	// Addresses written as ::ffff:1.2.3.4 are the same ones.
	at := func(n *landNode, bits string) *landNode {
		for _, b := range bits {
			if n.leaf() {
				n.kids = [2]*landNode{{mark: n.mark}, {mark: n.mark}}
			}
			n = n.kids[b-'0']
		}
		return n
	}
	v4 := at(t.root, strings.Repeat("0", 96))
	mapped := at(t.root, strings.Repeat("0", 80)+strings.Repeat("1", 15))
	if mapped.leaf() {
		mapped.kids = [2]*landNode{{mark: mapped.mark}, {mark: mapped.mark}}
	}
	mapped.kids[1] = v4
	number := map[*landNode]uint32{}
	var order []*landNode
	var count func(n *landNode)
	count = func(n *landNode) {
		if _, seen := number[n]; seen || n.leaf() {
			return
		}
		number[n] = uint32(len(order))
		order = append(order, n)
		count(n.kids[0])
		count(n.kids[1])
	}
	count(t.root)
	text := func(s string) []byte { return append(mmControl(2, len(s)), s...) }
	var data []byte
	where := map[landMark]uint32{}
	many := uint32(len(order))
	out := make([]byte, 0, len(order)*8+1024)
	for _, n := range order {
		for _, k := range n.kids {
			v := many
			if !k.leaf() {
				v = number[k]
			} else { // also for unknown addresses: OpenLiteSpeed refuses a file that does not know 88.252.206.167
				pos, seen := where[k.mark]
				if !seen {
					pos = uint32(len(data))
					where[k.mark] = pos
					data = append(data, mmControl(7, 1)...)
					data = append(append(data, text("visitor")...), text(k.mark.land+","+k.mark.nets)...)
				}
				v = many + 16 + pos
			}
			out = binary.BigEndian.AppendUint32(out, v)
		}
	}
	out = append(append(out, make([]byte, 16)...), data...)
	num := func(kind int, v uint64) []byte {
		var x [8]byte
		binary.BigEndian.PutUint64(x[:], v)
		b := x[:]
		for len(b) > 0 && b[0] == 0 {
			b = b[1:]
		}
		return append(mmControl(kind, len(b)), b...)
	}
	out = append(out, "\xab\xcd\xefMaxMind.com"...)
	out = append(out, mmControl(7, 9)...)
	for _, f := range []struct {
		name  string
		value []byte
	}{
		{"node_count", num(6, uint64(many))}, {"record_size", num(5, 32)}, {"ip_version", num(5, 6)}, {"database_type", text("Panel-Country")},
		{"languages", append(mmControl(11, 1), text("en")...)}, {"binary_format_major_version", num(5, 2)}, {"binary_format_minor_version", num(5, 0)},
		{"build_epoch", num(9, uint64(max(made.Unix(), 1)))}, {"description", append(append(mmControl(7, 1), text("en")...), text("Networks of countries")...)},
	} {
		out = append(append(out, text(f.name)...), f.value...)
	}
	return out
}

// mmControl begins a value: 2 text, 5 and 6 and 9 numbers, 7 map, 11 list.
func mmControl(kind, size int) []byte {
	b := []byte{byte(kind << 5)}
	if kind > 7 {
		b = []byte{0, byte(kind - 7)}
	}
	switch {
	case size < 29:
		b[0] |= byte(size)
	case size < 29+256:
		b[0] |= 29
		b = append(b, byte(size-29))
	default:
		b[0] |= 30
		b = binary.BigEndian.AppendUint16(b, uint16(min(size-285, 65535)))
	}
	return b
}
