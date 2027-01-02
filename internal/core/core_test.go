package core

import (
	"strings"
	"testing"
	"time"
)

func TestDomain(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM": "example.com", "https://shop.example.com/x?y": "shop.example.com", "örnek.com": "xn--rnek-4qa.com", "example.com.": "example.com",
		"localhost": "", "10.0.0.1": "", "a b.com": "", "-x.com": "", "x_y.com": "", "example.com;rm": "", "example.com\nserver": "", "*.example.com": "", "": "",
	} {
		got, err := Domain("d", in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Domain(%q) = %q, %v", in, got, err)
		}
	}
	if got, err := ServerName("d", "*.Example.com"); err != nil || got != "*.example.com" {
		t.Error(got, err)
	}
}

func TestRelStaysInside(t *testing.T) {
	for in, want := range map[string]string{"": ".", "/": ".", "../../etc/passwd": "etc/passwd", "a/../../b": "b", `..\..\x`: "x", "a//b/": "a/b"} {
		if got, err := Rel("p", in); err != nil || got != want {
			t.Errorf("Rel(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := Rel("p", "a\nb"); err == nil {
		t.Error("a line break passed")
	}
	if _, err := PlainPath("p", "a; include /etc/passwd"); err == nil {
		t.Error("nginx syntax passed")
	}
}

func TestSSHKey(t *testing.T) {
	key := "ssh-ed25519 " + strings.Repeat("A", 68)
	for in, ok := range map[string]bool{key: true, key + " me@home": true, `command="x" ` + key: false, key + "\nssh-rsa x": false, "": false} {
		if _, err := SSHKey(in); (err == nil) != ok {
			t.Errorf("SSHKey(%q): %v", in, err)
		}
	}
}

func TestCron(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse(time.DateTime, s); return v }
	for _, c := range []struct {
		when, at string
		due      bool
	}{
		{"* * * * *", "2026-12-31 10:11:00", true}, {"*/15 * * * *", "2026-12-31 10:45:00", true}, {"*/15 * * * *", "2026-12-31 10:46:00", false},
		{"0 3 * * *", "2026-12-31 03:00:00", true}, {"0 9-17 * * mon-fri", "2026-12-31 12:00:00", true}, {"0 9-17 * * mon-fri", "2027-01-02 12:00:00", false},
		{"0 0 1 * 7", "2027-01-03 00:00:00", true}, {"0 0 1 * 7", "2027-01-01 00:00:00", true}, {"0 0 1 * 7", "2027-01-02 00:00:00", false},
		{"@monthly", "2027-01-01 00:00:00", true},
	} {
		s, err := ParseCron(c.when)
		if err != nil || s.Due(at(c.at)) != c.due {
			t.Errorf("%s at %s: %v %v", c.when, c.at, s.Due(at(c.at)), err)
		}
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "a * * * *", "*/0 * * * *", "5-1 * * * *", "* * * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	s, _ := ParseCron("30 4 29 2 *")
	if got := s.Next(at("2027-12-31 00:00:00")); !got.Equal(at("2028-02-29 04:30:00")) {
		t.Error(got)
	}
}

func site() Site {
	return Site{ID: 1, Account: "ayse", Domain: "example.com", Kind: KindPHP, PHP: PHP{Version: "8.3"}}
}

func TestSiteClean(t *testing.T) {
	s := site()
	if err := s.Clean(); err != nil || s.PHP.Memory != 256 || s.Public != "public" || s.Dir != "example.com" {
		t.Fatal(err, s)
	}
	for name, change := range map[string]func(*Site){
		"account":           func(s *Site) { s.Account = "root;" },
		"dir":               func(s *Site) { s.Dir = "../x" },
		"public":            func(s *Site) { s.Public = "x;}" },
		"php":               func(s *Site) { s.PHP.Version = "8.3/../../x" },
		"ioncube":           func(s *Site) { s.PHP.Version, s.PHP.IonCube = "8.0", true },
		"redirect":          func(s *Site) { s.Redirects = []Redirect{{From: "/a", To: "https://x.com/$host;"}} },
		"redirect newline":  func(s *Site) { s.Redirects = []Redirect{{From: "/a", To: "/x\nCustomLog\t|/tmp/x.sh\tcommon\n#"}} },
		"redirect tab from": func(s *Site) { s.Redirects = []Redirect{{From: "/a\tb", To: "/x"}} },
		"redirect pipe":     func(s *Site) { s.Redirects = []Redirect{{From: "/a", To: "/x|y"}} },
		"lock":              func(s *Site) { s.Lock = []Login{{Name: "a:b", Hash: "$6$x"}} },
		"block":             func(s *Site) { s.Block = []string{"1.2.3.4; allow all"} },
		"proxy":             func(s *Site) { s.Kind, s.Proxy = KindProxy, "http://127.0.0.1:80; x" },
		"env":               func(s *Site) { s.Kind, s.App = KindNode, App{Version: "24", Env: map[string]string{"A": "x\ny"}} },
		"start":             func(s *Site) { s.Kind, s.App = KindNode, App{Version: "24", Start: "node x\nrm"} },
		"git":               func(s *Site) { s.Git = Git{URL: "ext::sh -c x"} },
		"branch":            func(s *Site) { s.Git = Git{URL: "https://x.com/y.git", Branch: "--upload-pack=x"} },
	} {
		s := site()
		change(&s)
		if s.Clean() == nil {
			t.Errorf("%s: a dangerous value passed", name)
		}
	}
}
