package core

import (
	"maps"
	"testing"
)

func TestExtras(t *testing.T) {
	base := func() Site {
		return Site{ID: 1, Account: "ali", Domain: "a.example", Aliases: []string{"www.a.example", "old.example"}, Kind: KindPHP, PHP: PHP{Version: "8.4"}}
	}
	login := []Login{{"nil", "$6$x$y"}}
	good := map[string]func(*Site){
		"below":  func(s *Site) { s.Redirects = []Redirect{{From: "/old/*", To: "/new/*", Name: "old.example"}} },
		"whole":  func(s *Site) { s.Redirects = []Redirect{{From: "/*", To: "https://b.example/*"}} },
		"one":    func(s *Site) { s.Redirects = []Redirect{{From: "/old/*", To: "/new"}} },
		"asks":   func(s *Site) { s.Redirects = []Redirect{{From: "/index.php?id=5", To: "/five"}} },
		"folder": func(s *Site) { s.Folders = []Folder{{"/admin", login}} },
		"main":   func(s *Site) { s.Main = "www" },
		"page":   func(s *Site) { s.Pages = map[string]string{"404": "/404.html", "500": ""} },
		"ini": func(s *Site) {
			s.PHP.Ini, s.PHP.Without = map[string]string{"session.gc_maxlifetime": "7200", "error_reporting": "E_ALL & ~E_DEPRECATED"}, []string{"Imagick"}
		},
	}
	for name, f := range good {
		s := base()
		f(&s)
		if err := s.Clean(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]func(*Site){
		"star in the middle": func(s *Site) { s.Redirects = []Redirect{{From: "/o*d", To: "/new"}} },
		"star without slash": func(s *Site) { s.Redirects = []Redirect{{From: "/old/*", To: "https://b.example*"}} },
		"rest of nothing":    func(s *Site) { s.Redirects = []Redirect{{From: "/old", To: "/new/*"}} },
		"foreign name":       func(s *Site) { s.Redirects = []Redirect{{From: "/", To: "/new", Name: "b.example"}} },
		"two slashes":        func(s *Site) { s.Redirects = []Redirect{{From: "//b.example/*", To: "/new"}} },
		"quote":              func(s *Site) { s.Redirects = []Redirect{{From: "/a\"b", To: "/new"}} },
		"folder up":          func(s *Site) { s.Folders = []Folder{{"/a/../b", login}} },
		"folder with space":  func(s *Site) { s.Folders = []Folder{{"/a b", login}} },
		"folder regex":       func(s *Site) { s.Folders = []Folder{{"/a(b", login}} },
		"empty folder":       func(s *Site) { s.Folders = []Folder{{"/admin", nil}} },
		"twice":              func(s *Site) { s.Folders = []Folder{{"/admin", login}, {"/admin/", login}} },
		"main without www":   func(s *Site) { s.Aliases, s.Main = nil, "www" },
		"page code":          func(s *Site) { s.Pages = map[string]string{"200": "/x.html"} },
		"page elsewhere":     func(s *Site) { s.Pages = map[string]string{"404": "https://b.example/"} },
		"extension":          func(s *Site) { s.PHP.Ini = map[string]string{"extension": "/home/ali/x.so"} },
		"functions":          func(s *Site) { s.PHP.Ini = map[string]string{"disable_functions": "x"} },
		"ffi":                func(s *Site) { s.PHP.Ini = map[string]string{"ffi.enable": "true"} },
		"second line":        func(s *Site) { s.PHP.Ini = map[string]string{"a": "1\nextension=x.so"} },
		"way out of quotes":  func(s *Site) { s.PHP.Ini = map[string]string{"a": `1" b="2`} },
		"swallows the quote": func(s *Site) { s.PHP.Ini = map[string]string{"a": `x;\ `} },
		"target quote":       func(s *Site) { s.Redirects = []Redirect{{From: "/a", To: `https://b.example/"; return 200 "x`}} },
		"target backslash":   func(s *Site) { s.Redirects = []Redirect{{From: "/a", To: `https://b.example/x\`}} },
		"target variable":    func(s *Site) { s.Redirects = []Redirect{{From: "/a/*", To: `https://b.example/${request_body}/*`}} },
		"friend":             func(s *Site) { s.Friends = []string{"x.example;}"} },
		"section":            func(s *Site) { s.PHP.Ini = map[string]string{"[path=/x]": "1"} },
		"extension path":     func(s *Site) { s.PHP.Without = []string{"../x"} },
	}
	for name, f := range bad {
		s := base()
		f(&s)
		if err := s.Clean(); err == nil {
			t.Errorf("%s: went through", name)
		}
	}
	s := base()
	good["page"](&s)
	if err := s.Clean(); err != nil || !maps.Equal(s.Pages, map[string]string{"404": "/404.html"}) {
		t.Errorf("pages: %v %v", s.Pages, err)
	}
	for _, x := range [][3]string{{"a.example", "www", "a.example"}, {"a.example", "bare", "www.a.example"}} {
		s := base()
		s.Main = x[1]
		if got := s.Other(); got != x[2] {
			t.Errorf("%v: %s sends on", x, got)
		}
	}
	for v, want := range map[string]string{"E_ALL & ~E_NOTICE": "a = E_ALL & ~E_NOTICE\n", "x;y": "a = \"x;y\"\n", "/tmp/x": "a = \"/tmp/x\"\n"} {
		if got := IniLine("a", v); got != want {
			t.Errorf("%q", got)
		}
	}
}

func TestTargets(t *testing.T) {
	site := func(first string, more ...string) Site {
		return Site{ID: 1, Account: "ali", Domain: "a.example", Kind: KindProxy, Proxy: first, Targets: more, Stick: true}
	}
	s := site("http://203.0.113.1:3000/", " http://203.0.113.2:3000  3 ", "", "http://203.0.113.3:3000 0")
	if err := s.Clean(); err != nil {
		t.Fatal(err)
	}
	if b := s.Backs(); len(b) != 3 || b[0] != (Back{"http://203.0.113.1:3000", 1}) || b[1] != (Back{"http://203.0.113.2:3000", 3}) || b[2].Weight != 0 {
		t.Errorf("%+v", b)
	}
	s = site("http://203.0.113.1:3000", "http://203.0.113.1:3000 5", "http://203.0.113.2:3000")
	if err := s.Clean(); err != nil || len(s.Backs()) != 2 || s.Backs()[0].Weight != 5 {
		t.Errorf("the first address has no weight of its own: %+v, %v", s.Backs(), err)
	}
	s = site("http://203.0.113.1:3000", "", " ")
	if err := s.Clean(); err != nil || s.Backs() == nil || len(s.Backs()) != 0 || s.Stick {
		t.Errorf("one address is no list: %+v, %v", s, err)
	}
	for name, s := range map[string]Site{
		"twice": site("http://203.0.113.1:1", "http://203.0.113.2:1", "http://203.0.113.2:1 2"), "folder": site("http://203.0.113.1:1", "http://203.0.113.2:1/x"),
		"mixed": site("http://203.0.113.1:1", "https://203.0.113.2:1"), "all asleep": site("http://203.0.113.1:1", "http://203.0.113.1:1 0", "http://203.0.113.2:1 0"),
		"weight": site("http://203.0.113.1:1", "http://203.0.113.2:1 11"), "minus": site("http://203.0.113.1:1", "http://203.0.113.2:1 -1"), "words": site("http://203.0.113.1:1", "http://203.0.113.2:1 2 3"),
		"no address": site("http://203.0.113.1:1", "x"), "line": site("http://203.0.113.1:1", "http://203.0.113.2:1;\nserver"),
	} {
		if err := s.Clean(); err == nil {
			t.Errorf("%s: %+v is taken", name, s.Targets)
		}
	}
}
