package builder

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func bright(t *testing.T, c string) float64 {
	t.Helper()
	sum := 0.0
	for i, w := range []float64{.2126, .7152, .0722} {
		n, err := strconv.ParseUint(c[1+2*i:3+2*i], 16, 8)
		if err != nil {
			t.Fatal(c, err)
		}
		v := float64(n) / 255
		if v <= .04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+.055)/1.055, 2.4)
		}
		sum += w * v
	}
	return sum
}

func TestLooksAreReadable(t *testing.T) {
	for _, l := range Looks {
		for _, p := range [][2]string{{l.Ink, l.Page}, {l.Ink, l.Soft}, {l.Dim, l.Page}, {l.Dim, l.Soft}, {l.Accent, l.Page}, {l.Accent, l.Soft}, {l.On, l.Accent}} {
			a, b := bright(t, p[0]), bright(t, p[1])
			if c := (max(a, b) + .05) / (min(a, b) + .05); c < 4.5 {
				t.Errorf("%s: %s on %s has only %.2f", l.Name, p[0], p[1], c)
			}
		}
	}
}

func TestStarts(t *testing.T) {
	for _, x := range Starts {
		for _, l := range []string{"en", "tr", "de", "es"} {
			s, err := Begin(x.Name, "Kahve & Kek", l)
			if err != nil {
				t.Fatalf("%s %s: %v", x.Name, l, err)
			}
			names, all, err := s.Files("ornek.example", "public")
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range names[1:] {
				if !Made(all[n]) || !strings.Contains(all[n], "Kahve &amp; Kek") || strings.Contains(all[n], "ZgotmplZ") {
					t.Errorf("%s %s %s: %s", x.Name, l, n, all[n])
				}
				root, _ := html.Parse(strings.NewReader(all[n]))
				for d := range root.Descendants() { // no link of a start leads nowhere
					for _, a := range d.Attr {
						if d.Data == "a" && a.Key == "href" && strings.HasSuffix(a.Val, ".html") && all[a.Val] == "" {
							t.Errorf("%s: %s leads to %s", x.Name, n, a.Val)
						}
					}
				}
			}
			if strings.Contains(all[Style], "%!") {
				t.Error(all[Style][:400])
			}
		}
	}
	if _, err := Begin("nothing", "x", "en"); err == nil {
		t.Error("it begins with nothing")
	}
}

func TestHostileWords(t *testing.T) {
	x := `"><script>alert(1)</script><img src=x onerror=alert(1)>`
	s := Site{Name: x, Foot: x, Pages: []Page{{Title: x, About: x}}}
	for _, k := range Kinds {
		s.Pages[0].Parts = append(s.Pages[0].Parts, Part{Kind: k.Name, Title: x, Text: x + "\n\n- " + x, Alt: x, Picture: `a"onload=x .png`, Button: x, Link: "https://example.org/?a=\"><b>", Items: []Item{{Title: x, Text: x, Price: x[:40], Link: "https://example.org"}}})
	}
	if err := s.Fix(); err != nil {
		t.Fatal(err)
	}
	b, err := s.HTML(0)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := html.Parse(strings.NewReader(string(b)))
	for d := range root.Descendants() {
		if d.Data == "script" {
			t.Fatal("a script got through")
		}
		for _, a := range d.Attr {
			if d.Type == html.ElementNode && (strings.HasPrefix(a.Key, "on") || a.Key == "style") {
				t.Fatalf("%s %s=%s", d.Data, a.Key, a.Val)
			}
		}
	}
}

func TestLinks(t *testing.T) {
	pages := []Page{{}, {Slug: "menu"}}
	for in, want := range map[string]string{
		"": "", "menu": "menu.html", "/menu": "menu.html", "menu.html": "menu.html", "/": "index.html", "example.org/a": "https://example.org/a", "https://example.org/?a=1": "https://example.org/?a=1",
		"info@example.org": "mailto:info@example.org", "mailto:info@example.org": "mailto:info@example.org", "+90 (212) 555 44 33": "tel:+902125554433", "tel:112233": "tel:112233", "/files/a.pdf": "/files/a.pdf",
	} {
		if got, err := link(in, pages); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"javascript:alert(1)", "JavaScript://x.example/%0aalert(1)", "data:text/html,x", "//evil.example", "https://user:pass@example.org", "vbscript:x.y", "nothing", `\\evil.example`, "https://", "jav\tascript:x", "mailto:a@b.example?bcc=c@d.example", "blob:https://x.example/1", "file:///etc/passwd"} {
		if got, err := link(in, pages); err == nil {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestFix(t *testing.T) {
	one := func(f func(s *Site)) error {
		s, err := Begin("restaurant", "Kahve", "tr")
		if err != nil {
			t.Fatal(err)
		}
		f(s)
		return s.Fix()
	}
	for name, f := range map[string]func(s *Site){
		"no name": func(s *Site) { s.Name = " " }, "two pages with one address": func(s *Site) { s.Pages[2].Slug = "menu" }, "the address of the first page": func(s *Site) { s.Pages[1].Slug = "index" },
		"a way out": func(s *Site) { s.Pages[1].Slug = "../x" }, "a picture elsewhere": func(s *Site) { s.Pages[0].Parts[0].Picture = "../../x.png" }, "a hidden picture": func(s *Site) { s.Pages[0].Parts[0].Picture = ".x.png" },
		"no picture": func(s *Site) { s.Pages[0].Parts[0].Picture = "x.php" }, "colours": func(s *Site) { s.Look = "red;}" }, "font": func(s *Site) { s.Font = "x" }, "language": func(s *Site) { s.Lang = `en"` },
		"a part": func(s *Site) { s.Pages[0].Parts[0].Kind = "html" }, "a button to nowhere": func(s *Site) { s.Pages[0].Parts[0].Link = "" }, "long": func(s *Site) { s.Pages[0].Parts[0].Title = strings.Repeat("ü", 201) },
		"pages": func(s *Site) { s.Pages = make([]Page, MaxPages+1) }, "parts": func(s *Site) { s.Pages[0].Parts = make([]Part, MaxParts+1) }, "entries": func(s *Site) { s.Pages[1].Parts[0].Items = make([]Item, MaxItems+1) },
	} {
		if one(f) == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if err := one(func(s *Site) {
		s.Written = []string{"index.html", "../../.bashrc", "wp-config.php", "/etc/x.html", "old.html"}
		if err := s.Fix(); err != nil || strings.Join(s.Written, " ") != "index.html old.html" {
			t.Errorf("%v %v", s.Written, err)
		}
	}); err != nil {
		t.Error(err)
	}
	if got := Slug("İletişim & Çalışma Saatleri!"); got != "iletisim-calisma-saatleri" {
		t.Error(got)
	}
	if _, err := Read("{"); err == nil {
		t.Error("half a file was read")
	}
	s, _ := Begin("business", "X", "en")
	b, _ := json.Marshal(s)
	if again, err := Read(string(b)); err != nil || len(again.Pages) != 2 || again.Find("contact.html") != 1 || again.Find("index.html") != 0 || again.Find("") != 0 || again.Find("x") != -1 {
		t.Error(again, err)
	}
}
