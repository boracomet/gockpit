package engine

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// built keeps patterns: the same few stand in thousands of rules, and building one takes longer than using it.
var built = map[string]*regexp.Regexp{}

func builtOf(p string) *regexp.Regexp {
	if built[p] == nil {
		built[p] = regexp.MustCompile(p)
	}
	return built[p]
}

// All web servers have to decide as core.Gate.Judge does. Their rules are played through here with many visitors.

func TestGateEverywhere(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 11))
	pick := func(l []string) string { return l[r.IntN(len(l))] }
	some := func(l []string, most int) (out []string) {
		for range r.IntN(most + 1) {
			if x := pick(l); !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		return out
	}
	from := []string{"TR", "DE", "CN", "203.0.113.7", "198.51.100.0/24", "2001:db8::/32", "10.0.0.0/8"}
	addresses := []string{"203.0.113.7", "198.51.100.9", "198.51.101.9", "2001:db8::5", "10.1.2.3", "8.8.8.8"}
	paths := []string{"", "/wp-login.php", "/wp-admin", "*.sql", "/a*/b", "/x.y+z"}
	asked := []string{"/", "/wp-login.php", "/wp-login.php/x", "/wp-login_php", "/wp-admin", "/wp-admin/x.php", "/wp-administrator", "/dump.sql", "/dump.sql.gz", "/ab/b", "/ab/bc", "/x.y+z", "/xxy+z", "/a\n/wp-admin", "/.panel/x", "/.well-known/acme-challenge/x", "/x\n/.panel/", "/403.html"}
	agents := []string{"", "Mozilla/5.0", "GPTBot/1.1", "my gptbot", "curl/8 (x)"}
	in, out := 0, 0
	for i := range 1500 {
		s := core.Site{ID: 7, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: core.KindStatic, Public: "public"}
		s.Gate.Mode = pick([]string{"", "only", "not"})
		if s.Gate.Lands = some([]string{"TR", "DE", "CN", "US"}, 3); len(s.Gate.Lands) == 0 {
			s.Gate.Mode = ""
		}
		for range r.IntN(6) {
			s.Gate.Rules = append(s.Gate.Rules, core.GateRule{Do: pick([]string{"allow", "block"}), From: some(from, 3), Path: pick(paths), Method: pick([]string{"", "", "GET", "POST"}), Agents: some([]string{"GPTBot", "curl/8 (x)"}, 2), Off: r.IntN(5) == 0})
		}
		if i%3 == 0 {
			s.Pages = map[string]string{"403": "/403.html"}
		}
		if err := s.Clean(); err != nil {
			t.Fatal(err)
		}
		w := gateOf(&s)
		if !w.On {
			continue
		}
		for range 25 {
			v := core.Visitor{Address: netip.MustParseAddr(pick(addresses)), Land: pick([]string{"TR", "DE", "CN", "", core.AtHome}), Path: pick(asked), Method: pick([]string{"GET", "HEAD", "POST"}), Agent: pick(agents)}
			want, by := s.Gate.Judge(v)
			if strings.HasPrefix(v.Path, "/.panel/") || strings.HasPrefix(v.Path, "/.well-known/acme-challenge/") || v.Path == s.Pages["403"] {
				want = true
			}
			if want {
				in++
			} else {
				out++
			}
			for name, got := range map[string]bool{"nginx": playNginx(t, w, v), "apache": playApache(t, w, v), "litespeed": playLiteSpeed(t, w, v)} {
				if name == "apache" && (strings.HasPrefix(v.Path, "/.panel/") || strings.HasPrefix(v.Path, "/.well-known/") || v.Path == s.Pages["403"]) {
					continue // sections of their own open these
				}
				if got != want {
					t.Fatalf("%s says %v, not %v (rule %d)\n%+v\n%+v\n%s", name, got, want, by, s.Gate, v, w.Apache())
				}
			}
		}
	}
	if in < 1000 || out < 1000 {
		t.Errorf("%d got in and %d did not: that is no fair sample", in, out)
	}
}

func holdsNet(nets []string, a netip.Addr) bool {
	return slices.ContainsFunc(nets, func(n string) bool {
		if x, err := netip.ParseAddr(n); err == nil {
			return x == a
		}
		return netip.MustParsePrefix(n).Contains(a)
	})
}

func playNginx(t *testing.T, w gate, v core.Visitor) bool {
	subject := v.Land + " "
	for _, n := range w.Nets {
		if holdsNet(n.Nets, v.Address) {
			subject += "1"
		} else {
			subject += "0"
		}
	}
	subject += " " + v.Method + "\n" + v.Agent + "\n" + v.Path
	for _, l := range w.Lines {
		if builtOf(l.Match).MatchString(subject) {
			return !l.Stop
		}
	}
	return !w.Stop
}

// playApache reads the nested blocks. nil stands for "says nothing", as with Require blocks that only deny.
func playApache(t *testing.T, w gate, v core.Visitor) bool {
	lines := strings.Split(strings.TrimSpace(w.Apache()), "\n")
	at := 0
	var one func() bool
	one = func() bool {
		l := lines[at]
		at++
		if strings.HasPrefix(l, "<Require") {
			var got []bool
			for !strings.HasPrefix(lines[at], "</") {
				got = append(got, one())
			}
			at++
			switch l {
			case "<RequireAll>":
				return !slices.Contains(got, false)
			case "<RequireAny>":
				return slices.Contains(got, true)
			case "<RequireNone>":
				return !slices.Contains(got, true)
			}
			t.Fatal(l)
		}
		f := strings.Fields(l)
		switch {
		case l == "Require env REDIRECT_STATUS", l == `Require expr "%{IS_SUBREQ} == 'true'"`: // what follows inside the server
			return false
		case l == "Require all granted":
			return true
		case l == "Require land-home":
			return v.Land == core.AtHome
		case strings.HasPrefix(l, "Require land-"):
			return v.Land == strings.TrimPrefix(l, "Require land-")
		case f[1] == "ip":
			return holdsNet(f[2:], v.Address)
		case f[1] == "method":
			return f[2] == v.Method || f[2] == "GET" && v.Method == "HEAD"
		case strings.HasPrefix(l, `Require expr "%{REQUEST_URI} =~ m#`):
			return builtOf(strings.TrimSuffix(strings.TrimPrefix(l, `Require expr "%{REQUEST_URI} =~ m#`), `#"`)).MatchString(v.Path)
		case strings.HasPrefix(l, `Require expr "%{HTTP_USER_AGENT} =~ m#`):
			return builtOf("(?i)" + strings.TrimSuffix(strings.TrimPrefix(l, `Require expr "%{HTTP_USER_AGENT} =~ m#`), `#i"`)).MatchString(v.Agent)
		}
		t.Fatal(l)
		return false
	}
	return one()
}

func playLiteSpeed(t *testing.T, w gate, v core.Visitor) bool {
	nets := ","
	for i, r := range w.g.Active() {
		if _, n := r.Split(); holdsNet(n, v.Address) {
			nets += fmt.Sprintf("%d_%d,", w.id, i)
		}
	}
	skip := 0
	fits, open := true, false // open: an [OR] waits for the next line
	for _, l := range strings.Split(strings.TrimSpace(w.LiteSpeed()), "\n") {
		if rest, ok := strings.CutPrefix(l, "RewriteCond "); ok {
			what, rest, _ := strings.Cut(rest, " ")
			or, no := strings.HasSuffix(rest, " [OR]"), strings.HasSuffix(rest, " [NC]")
			p := strings.Trim(strings.TrimSuffix(strings.TrimSuffix(rest, " [OR]"), " [NC]"), `"`)
			s := map[string]string{"%{ENV:" + lsVisitor + "}": v.Land + nets, "%{REQUEST_METHOD}": v.Method, "%{REQUEST_URI}": v.Path, "%{HTTP_USER_AGENT}": v.Agent}[what]
			p, not := strings.CutPrefix(p, "!")
			if no {
				p = "(?i)" + p
			}
			yes := builtOf("(?s)"+p).MatchString(s) != not
			if open {
				fits = fits || yes
			} else {
				fits = fits && yes
			}
			open = or
			continue
		}
		if skip > 0 {
			skip--
		} else if fits {
			switch {
			case strings.HasSuffix(l, "[F,L]"):
				return false
			case strings.Contains(l, "[S="):
				skip, _ = strconv.Atoi(strings.TrimSuffix(l[strings.Index(l, "[S=")+3:], "]"))
			}
		}
		fits, open = true, false
	}
	return true
}

// Countries

func sampleLands(t *testing.T) *lands {
	t.Helper()
	l, err := parseLands(strings.NewReader("1.0.0.0,1.0.0.255,AU\n1.0.1.0,1.0.3.255,CN\n1.0.4.0,1.0.4.255,CN\n78.160.0.0,78.191.255.255,TR\n203.0.113.5,203.0.113.6,DE\n255.255.255.255,255.255.255.255,US\n"),
		strings.NewReader("2001:200::,2001:200:ffff:ffff:ffff:ffff:ffff:ffff,JP\n2001:218::,2001:218:4000:5:ffff:ffff:ffff:ffff,JP\n2001:218:4000:6::,2001:218:4000:6:ffff:ffff:ffff:ffff,SG\n2a00:1d34::,2a00:1d34:ffff:ffff:ffff:ffff:ffff:ffff,TR\n"), 6, 4)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLands(t *testing.T) {
	l := sampleLands(t)
	want := map[string]string{"1.0.0.1": "AU", "1.0.1.0": "CN", "1.0.4.255": "CN", "1.0.5.0": "", "0.0.0.1": "", "78.160.0.0": "TR", "78.191.255.255": "TR", "78.192.0.0": "", "203.0.113.4": "", "203.0.113.5": "DE", "203.0.113.7": "", "255.255.255.255": "US",
		"::ffff:78.160.0.1": "TR", "2001:200::1": "JP", "2001:201::1": "", "2001:218:4000:6::1": "JP", "2001:218:4001::1": "", "2a00:1d34:5::1": "TR", "ffff::1": "", "127.0.0.1": core.AtHome, "10.4.5.6": core.AtHome, "::1": core.AtHome}
	for a, c := range want {
		if got := l.of(netip.MustParseAddr(a)); got != c {
			t.Errorf("%s is %q, not %q", a, got, c)
		}
	}
	count := map[string]int{}
	seen := map[string]bool{}
	l.nets(map[string]bool{"TR": true, "CN": true, "DE": true, "US": true}, func(p netip.Prefix, c string) {
		count[c]++
		seen[p.String()] = true
		if p != p.Masked() || l.of(p.Addr()) != c {
			t.Errorf("%s is no network of %s", p, c)
		}
	})
	if !seen["78.160.0.0/11"] || !seen["1.0.2.0/23"] || !seen["1.0.4.0/24"] || !seen["2a00:1d34::/32"] || !seen["255.255.255.255/32"] || count["CN"] != 3 || count["DE"] != 2 || count["TR"] != 2 {
		t.Errorf("%v %v", count, seen)
	}
	for name, bad := range map[string][2]string{"short": {"1.0.0.0,1.0.0.255,AU\n", ""}, "mixed": {"1.0.0.0,::1,AU\n", ""}, "back": {"5.0.0.0,5.0.0.255,AU\n1.0.0.0,1.0.0.255,AU\n", ""}, "strange": {"1.0.0.0,1.0.0.255,\"A\n\"\n", ""}} {
		if _, err := parseLands(strings.NewReader(bad[0]), strings.NewReader(bad[1]), 6, 4); err == nil {
			t.Errorf("%s goes through", name)
		}
	}
}

// The file for OpenLiteSpeed says the same as the list.
func TestLandTree(t *testing.T) {
	l := sampleLands(t)
	tree := &landTree{}
	l.nets(map[string]bool{"TR": true, "CN": true, "DE": true}, func(p netip.Prefix, c string) {
		tree.paint(p, func(m landMark) landMark { m.land = c; return m })
	})
	mark := func(n string, s string) {
		tree.paint(netip.MustParsePrefix(n), func(m landMark) landMark { m.nets += s; return m })
	}
	mark("78.160.0.0/16", "7_1,")
	mark("78.160.5.0/24", "8_0,")
	mark("0.0.0.0/0", "9_0,")
	b := tree.file(time.Unix(1767190000, 0))
	for a, want := range map[string][2]string{"78.160.0.1": {"TR", ",7_1,9_0,"}, "78.160.5.9": {"TR", ",7_1,8_0,9_0,"}, "78.161.0.1": {"TR", ",9_0,"}, "::ffff:78.160.5.9": {"TR", ",7_1,8_0,9_0,"}, "9.9.9.9": {"", ",9_0,"}, "1.0.2.7": {"CN", ",9_0,"}, "2a00:1d34::7": {"TR", ","}, "2a00:1d35::7": {"", ","}} {
		if land, nets := findLand(t, b, netip.MustParseAddr(a)); land != want[0] || nets != want[1] {
			t.Errorf("%s: %q %q, not %q", a, land, nets, want)
		}
	}
	if land, nets := findLand(t, (&landTree{}).file(time.Time{}), netip.MustParseAddr("88.252.206.167")); land != "" || nets != "," { // the address OpenLiteSpeed asks for
		t.Error("an empty file knows countries, or has no answer")
	}
}

func findLand(t *testing.T, b []byte, a netip.Addr) (land, nets string) {
	t.Helper()
	meta := bytes.LastIndex(b, []byte("\xab\xcd\xefMaxMind.com"))
	i := bytes.Index(b[meta:], []byte("node_count"))
	size := int(b[meta+i+10] & 31)
	many := 0
	for _, c := range b[meta+i+11 : meta+i+11+size] {
		many = many<<8 | int(c)
	}
	x := a.As16()
	if a.Is4() {
		x[10], x[11] = 0, 0
	}
	n := 0
	for i := 0; i < 128 && n < many; i++ {
		n = int(binary.BigEndian.Uint32(b[n*8+4*int(x[i/8]>>(7-i%8)&1):]))
	}
	if n <= many {
		return "", ""
	}
	d := b[many*8+16+n-many-16:]
	text := func() string {
		s := int(d[0] & 31)
		d = d[1:]
		if s == 29 {
			s = 29 + int(d[0])
			d = d[1:]
		}
		out := string(d[:s])
		d = d[s:]
		return out
	}
	if d[0] != 7<<5|1 {
		t.Fatalf("no map: %x", d[0])
	}
	d = d[1:]
	if text() != "visitor" {
		t.Fatal("another name")
	}
	land, nets, _ = strings.Cut(text(), ",")
	return land, "," + nets
}
