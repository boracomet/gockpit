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
