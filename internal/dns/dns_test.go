package dns

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

const zone = "kahve.example"

func TestClean(t *testing.T) {
	hex32, hex20 := strings.Repeat("ab", 32), strings.Repeat("AB", 20)
	for _, x := range []struct {
		name, kind, value string
		want              string // the line, or part of what is said when it starts with !
	}{
		{"@", "a", " 203.0.113.7 ", "@ 3600 IN A 203.0.113.7"},
		{"WWW.kahve.example.", "A", "203.0.113.7", "www 3600 IN A 203.0.113.7"},
		{"kahve.example", "A", "203.0.113.7", "@ 3600 IN A 203.0.113.7"},
		{"çay", "AAAA", "2001:DB8::1", "xn--ay-3ia 3600 IN AAAA 2001:db8::1"},
		{"*", "A", "203.0.113.7", "* 3600 IN A 203.0.113.7"},
		{"*.eu", "A", "203.0.113.7", "*.eu 3600 IN A 203.0.113.7"},
		{"a..b", "A", "203.0.113.7", "!cannot be the name"},
		{"a b", "A", "203.0.113.7", "!cannot be the name"},
		{"x.*", "A", "203.0.113.7", "!cannot be the name"},
		{strings.Repeat("a", 64), "A", "203.0.113.7", "!cannot be the name"},
		{strings.Repeat("abc.", 62) + "a", "A", "203.0.113.7", "!cannot be the name"},
		{"www", "A", "2001:db8::1", "!Choose AAAA"},
		{"www", "AAAA", "203.0.113.7", "!Choose A for"},
		{"www", "A", "other.example", "!choose CNAME"},
		{"www", "A", "203.0.113.0/24", "!Write an IP"},
		{"www", "CNAME", "https://shop.example.net/", "www 3600 IN CNAME shop.example.net."},
		{"www", "CNAME", "shop", "www 3600 IN CNAME shop.kahve.example."},
		{"www", "CNAME", "@", "www 3600 IN CNAME kahve.example."},
		{"www", "CNAME", "www", "!leads to itself"},
		{"@", "ALIAS", "kahve.example", "!leads to itself"},
		{"www", "CNAME", "203.0.113.7", "!not an IP address"},
		{"@", "CNAME", "shop.example.net", "!Choose ALIAS"},
		{"@", "ALIAS", "shop.example.net.", "@ 3600 IN ALIAS shop.example.net."},
		{"@", "MX", "10 mail", "@ 3600 IN MX 10 mail.kahve.example."},
		{"@", "MX", "203.0.113.7", "!not an IP address"},
		{"@", "MX", ".", "@ 3600 IN MX 0 ."},
		{"_sip._tcp", "SRV", "20 5 5060 sip", "_sip._tcp 3600 IN SRV 20 5 5060 sip.kahve.example."},
		{"_sip._tcp", "SRV", "0 0 .", "_sip._tcp 3600 IN SRV 0 0 0 ."},
		{"sip", "SRV", "5 5060 sip", "!begins with the service"},
		{"_sip._tcp", "SRV", "5 70000 sip", "!port is a number"},
		{"_sip._tcp", "SRV", "sip", "!Weight, port and server"},
		{"@", "CAA", "0 issue letsencrypt.org", `@ 3600 IN CAA 0 issue "letsencrypt.org"`},
		{"@", "CAA", `0 issuewild ";"`, `@ 3600 IN CAA 0 issuewild ";"`},
		{"@", "CAA", `0 nothing "x"`, "!company that issues"},
		{"_443._tcp", "TLSA", "3 1 1 " + strings.ToUpper(hex32), "_443._tcp 3600 IN TLSA 3 1 1 " + hex32},
		{"_443._tcp", "TLSA", "3 1 1 " + hex32[:40] + " " + hex32[40:], "_443._tcp 3600 IN TLSA 3 1 1 " + hex32},
		{"_443._tcp", "TLSA", "3 1 1 abc", "!no fingerprint"},
		{"_443._tcp", "TLSA", "4 1 1 " + hex32, "!cannot stand here"},
		{"www", "TLSA", "3 1 1 " + hex32, "!begins with the port"},
		{"ssh", "SSHFP", "4 1 " + hex20, "ssh 3600 IN SSHFP 4 1 " + strings.ToLower(hex20)},
		{"ssh", "SSHFP", "4 2 " + hex20, "!no fingerprint"},
		{"sub", "DS", "31337 13 2 " + hex32, "sub 3600 IN DS 31337 13 2 " + hex32},
		{"@", "DS", "31337 13 2 " + hex32, "!for subdomains"},
		{"@", "TXT", `v=spf1 mx ~all`, `@ 3600 IN TXT "v=spf1 mx ~all"`},
		{"@", "TXT", `"one" "two"`, `@ 3600 IN TXT "onetwo"`},
		{"@", "TXT", `( "v=DKIM1; p=AAA" ` + "\n" + ` "BBB" )`, `@ 3600 IN TXT "v=DKIM1; p=AAABBB"`},
		{"@", "TXT", "v=DKIM1; p=AAA\n  BBB\n", `@ 3600 IN TXT "v=DKIM1; p=AAABBB"`},
		{"@", "TXT", `a \ "b" c`, `@ 3600 IN TXT "a \\ \"b\" c"`},
		{"@", "TXT", "çay", `@ 3600 IN TXT "\195\167ay"`},
		{"@", "TXT", "a\x00b", "!cannot be seen"},
		{"@", "TXT", "a\xffb", "!cannot be seen"},
		{"@", "TXT", strings.Repeat("x", 300), `@ 3600 IN TXT "` + strings.Repeat("x", 250) + `" "` + strings.Repeat("x", 50) + `"`},
		{"@", "TXT", strings.Repeat("x", 4001), "!at most 4000"},
		{"@", "TXT", "", "!is missing"},
		{"@", "HINFO", "x", "!not supported"},
		{"www", "A", "203.0.113.7\n@ IN NS evil.example.", "!Write an IP"},
		{"www", "CNAME", "a.example\nx", "!Write a name"},
		{"www\n", "CNAME", "a.example.;x", "!Write a name"},
	} {
		r, err := Clean(zone, core.Record{Name: x.name, Type: x.kind, Value: x.value})
		line := ""
		if err == nil {
			line, err = Line(r)
		}
		if say, bad := strings.CutPrefix(x.want, "!"); bad {
			if err == nil || !strings.Contains(core.AsError(err).Msg.EN, say) {
				t.Errorf("%s %s %q: %q %v, want %s", x.name, x.kind, x.value, line, err, x.want)
			}
			continue
		}
		if err != nil || line != x.want {
			t.Errorf("%s %s %q: %q %v, want %s", x.name, x.kind, x.value, line, err, x.want)
			continue
		}
		if again, err := Clean(zone, r); err != nil || again != r {
			t.Errorf("a second time changes %+v to %+v %v", r, again, err)
		}
		if k := ByName(r.Type); len(k.Parts) > 1 {
			parts := Split(r)
			if v := Join(r.Type, func(k string) string { return parts[k] }); v != r.Value {
				t.Errorf("the form makes %q of %q", v, r.Value)
			}
		}
	}
	for _, k := range Kinds {
		name := map[string]string{"SRV": "_sip._tcp", "TLSA": "_443._tcp", "DS": "sub", "CNAME": "www"}[k.Name]
		if _, err := Clean(zone, core.Record{Name: name, Type: k.Name, Value: k.Example}); err != nil {
			t.Errorf("the example of %s is not taken: %v", k.Name, err)
		}
	}
	if r, err := Clean("113.0.203.in-addr.arpa", core.Record{Name: "203.0.113.7", Type: "PTR", Value: "server.kahve.example"}); err != nil || r.Name != "7" {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := Clean("113.0.203.in-addr.arpa", core.Record{Name: "203.0.114.7", Type: "PTR", Value: "server.kahve.example"}); err == nil {
		t.Error("an address of another network is taken")
	}
	if n := Reverse(netip.MustParseAddr("2001:db8::7")); n != "7.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa" {
		t.Error(n)
	}
}

func recs(lines ...string) (out []core.Record) {
	for _, l := range lines {
		f := strings.SplitN(l, " ", 3)
		out = append(out, core.Record{Name: f[0], Type: f[1], Value: f[2]})
	}
	return out
}

func TestFits(t *testing.T) {
	base := []string{"@ NS ns1.kahve.example", "ns1 A 203.0.113.7"}
	for _, x := range []struct{ more, want string }{
		{"www A 203.0.113.7", ""},
		{"www CNAME kahve.example", ""},
		{"ns1 CNAME kahve.example", "nothing else can stand"},
		{"ns1 ALIAS other.example", "brings its own addresses"},
		{"sub NS ns.sub.kahve.example", "has no address yet"},
		{"sub NS ns.other.example", ""},
	} {
		err := Fits(zone, recs(append(slices.Clone(base), x.more)...))
		if (err == nil) != (x.want == "") || err != nil && !strings.Contains(core.AsError(err).Msg.EN, x.want) {
			t.Errorf("%s: %v, want %q", x.more, err, x.want)
		}
	}
	if Fits(zone, recs("www A 203.0.113.7")) == nil {
		t.Error("a domain without a name server fits")
	}
	many := slices.Clone(base)
	for i := range maxAlias + 1 {
		if err := Fits(zone, recs(many...)); err != nil {
			t.Errorf("%d ALIAS: %v", i, err)
		}
		many = append(many, fmt.Sprintf("n%d ALIAS other.example", i))
	}
	if Fits(zone, recs(many...)) == nil {
		t.Error("there is no end to ALIAS records")
	}
	if err := Fits(zone, recs("@ NS ns1.kahve.example", "* A 203.0.113.7")); err != nil {
		t.Errorf("* stands for ns1: %v", err)
	}
}

// What existing servers have in their zone files may not change by a letter: a new number would go out for every zone.
func TestFileStays(t *testing.T) {
	z := core.Zone{Name: zone, Records: []core.Record{
		{Name: "@", Type: "NS", Value: "ns1.kahve.example"}, {Name: "@", Type: "A", Value: "203.0.113.7"}, {Name: "www", Type: "CNAME", Value: "@", TTL: 30},
		{Name: "@", Type: "MX", Value: "mail.kahve.example", Prio: 10}, {Name: "_dmarc", Type: "TXT", Value: `v=DMARC1; p=none "x"y\`}, {Name: "_sip._tcp", Type: "SRV", Value: "0 5060 sip.example.net", Prio: 5}, {Name: "@", Type: "CAA", Value: `0 issue "letsencrypt.org"`}}}
	const want = "$ORIGIN kahve.example.\n$TTL 3600\n@ IN SOA ns1.kahve.example. hostmaster.kahve.example. (\n\tSOA_SERIAL\n\t7200 3600 1209600 3600 )\n" +
		"@ 3600 IN NS ns1.kahve.example.\n@ 3600 IN A 203.0.113.7\nwww 60 IN CNAME @\n@ 3600 IN MX 10 mail.kahve.example.\n" +
		`_dmarc 3600 IN TXT "v=DMARC1; p=none \"x\"y\\"` + "\n_sip._tcp 3600 IN SRV 5 0 5060 sip.example.net.\n" + `@ 3600 IN CAA 0 issue "letsencrypt.org"` + "\n"
	got, err := File(z, nil)
	if err != nil || got != want {
		t.Errorf("%v\n%s\nwant\n%s", err, got, want)
	}
	z.SOA = &core.SOA{Mail: "dns.admin@kahve.example", Refresh: 600}
	z.Records = append(z.Records[:1], core.Record{Name: "@", Type: "ALIAS", Value: "Shop.example.net"})
	got, err = File(z, func(n string) []netip.Addr {
		if n != "shop.example.net" {
			t.Errorf("asked for %q", n)
		}
		return []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")}
	})
	if err != nil || !strings.Contains(got, `dns\.admin.kahve.example. (`) || !strings.Contains(got, "\t600 3600 ") || !strings.Contains(got, "@ 300 IN A 192.0.2.1\n@ 300 IN AAAA 2001:db8::1\n") {
		t.Errorf("%v\n%s", err, got)
	}
	for _, bad := range []core.SOA{{Mail: "x"}, {Mail: "a@b.example\n@ IN A 1.2.3.4"}, {Refresh: 5}, {Expire: 1 << 40}, {Minimum: -1}} {
		z.SOA = &bad
		if _, err := File(z, nil); err == nil {
			t.Errorf("%+v is taken", bad)
		}
	}
}

const sample = `; Zone file of another panel
$TTL 4h
@	86400	IN	SOA	ns1.old.example. admin.old.example. (
		2026010101 ; serial
		3600 1800 1209600 86400 )
kahve.example.	86400	IN	NS	ns1.old.example.
kahve.example.	IN 14400	A	198.51.100.7
	IN	MX	0 kahve.example.
	TXT	"v=spf1 +a +mx ~all"
www	CNAME	kahve.example.
default._domainkey 14400 IN TXT ( "v=DKIM1; k=rsa; p=MIIB\"x;y"
	"QEFAAOCAQ8A" ) ; a key
_sip._tcp 1h30m SRV 10 5 5060 sip
$ORIGIN eu.kahve.example.
shop A 198.51.100.8
@ AAAA 2001:db8::8
$ORIGIN kahve.example.
$INCLUDE /etc/shadow
$GENERATE 1-99999999 host$ A 10.0.0.$
other.example. A 198.51.100.9
old HINFO "PC" "DOS"
www2 A 198.51.100.300
www	CNAME	kahve.example.
;=ALIAS cdn 300 IN ALIAS cdn.example.net.
`

func TestRead(t *testing.T) {
	f, err := Read(sample, zone)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range f.Records {
		l, err := Line(r)
		if err != nil {
			t.Error(err)
		}
		got = append(got, l)
	}
	want := []string{"@ 14400 IN A 198.51.100.7", "@ 14400 IN MX 0 kahve.example.", `@ 14400 IN TXT "v=spf1 +a +mx ~all"`, "www 14400 IN CNAME kahve.example.", `default._domainkey 14400 IN TXT "v=DKIM1; k=rsa; p=MIIB\"x;yQEFAAOCAQ8A"`, "_sip._tcp 5400 IN SRV 10 5 5060 sip.kahve.example.", "shop.eu 14400 IN A 198.51.100.8", "eu 14400 IN AAAA 2001:db8::8", "cdn 300 IN ALIAS cdn.example.net."}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var left []string
	for _, l := range f.Left {
		left = append(left, l.Why.EN)
	}
	if want := []string{whySelf.EN, whyNS.EN, whyInside.EN, whyMake.EN, whyOther.EN, whyKind.EN, "Write an IP address", whyTwice.EN}; len(left) != len(want) || !strings.HasPrefix(left[6], want[6]) || !slices.Equal(left[:6], want[:6]) || left[7] != want[7] {
		t.Errorf("left out: %q", left)
	}
	if len(f.Left) > 2 && f.Left[2].Text != "$INCLUDE /etc/shadow" {
		t.Errorf("%+v", f.Left[2])
	}
}

func TestReadHostile(t *testing.T) {
	for name, text := range map[string]string{
		"nothing":         "",
		"open bracket":    "@ IN TXT ( \"a\"\n" + strings.Repeat("\"b\"\n", 100_000),
		"many brackets":   strings.Repeat("(", 1_000_000),
		"growing origin":  strings.Repeat("$ORIGIN aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n", 40_000) + "x A 1.2.3.4",
		"long line":       "x TXT " + strings.Repeat("\"a\" ", 400_000),
		"zeros":           strings.Repeat("\x00", 1_000_000),
		"many mistakes":   strings.Repeat("x\n", 500_000),
		"open quote":      "x TXT \"" + strings.Repeat("\\", 1_000_001),
		"other domain":    "$ORIGIN evil.example.\n@ A 1.2.3.4\nwww A 1.2.3.4",
		"outside by dots": "www.kahve.example.evil.example. A 1.2.3.4",
		"no origin":       "$ORIGIN ..\nwww A 1.2.3.4",
	} {
		at := time.Now()
		f, err := Read(text, zone)
		if err != nil || len(f.Records) != 0 || len(f.Left) > mostLeft {
			t.Errorf("%s: %v %d %d", name, err, len(f.Records), len(f.Left))
		}
		if d := time.Since(at); d > 5*time.Second {
			t.Errorf("%s took %s", name, d)
		}
	}
	if _, err := Read(strings.Repeat("a", MostFile+1), zone); err == nil {
		t.Error("a huge file is read")
	}
	var b strings.Builder
	for i := range 5000 {
		b.WriteString("h" + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676)) + " A 192.0.2.1\n")
	}
	if f, _ := Read(b.String(), zone); len(f.Records) != MostRecords || len(f.Left)+f.More != 5000-MostRecords {
		t.Errorf("%d records, %d left", len(f.Records), len(f.Left)+f.More)
	}
}

// Whatever a file says, what is taken can be written, stays the same when it is read again, and never leaves the zone.
func FuzzRead(f *testing.F) {
	for _, s := range []string{sample, "@ A 1.2.3.4", "x TXT \"\\255\\\"\" (\n\"b\")", "$TTL 1w2d\n* MX 5 @", "a CAA 0 issue \"x\"", "_1._tcp TLSA 3 1 1 ab", ";=ALIAS @ 1 ALIAS b", "a.b\\.c A 1.1.1.1", "x SRV 1 2 3 .", "\t A ::1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		got, err := Read(text, zone)
		if err != nil {
			return
		}
		z := core.Zone{Name: zone, Records: got.Records}
		out, err := File(z, nil)
		if err != nil {
			t.Fatalf("taken, but cannot be written: %v", err)
		}
		if n := strings.Count(out, "\n"); n != 5+len(got.Records) {
			t.Fatalf("%d records make %d lines:\n%s", len(got.Records), n, out)
		}
		again, err := Read(out, zone)
		if err != nil {
			t.Fatal(err)
		}
		if len(again.Records) != len(got.Records) || len(again.Left) != 1 {
			t.Fatalf("%d records became %d, left %+v:\n%s", len(got.Records), len(again.Records), again.Left, out)
		}
		for i, r := range got.Records {
			if r.TTL == 0 {
				r.TTL = 3600
			}
			if !Same(r, again.Records[i]) || again.Records[i].TTL != r.TTL {
				t.Fatalf("%+v became %+v", r, again.Records[i])
			}
		}
	})
}
