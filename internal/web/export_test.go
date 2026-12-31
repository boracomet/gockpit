package web

import (
	"crypto/tls"
	"fmt"
	"regexp"
	"strings"
)

func (s *Server) CertificateFor(name string) (*tls.Certificate, error) {
	return s.certificate(&tls.ClientHelloInfo{ServerName: name})
}

// Changes are the addresses that change something.
func (s *Server) Changes() (out []string) {
	for _, r := range s.router.Routes() {
		if r.Method != "GET" && r.Method != "HEAD" {
			out = append(out, r.Path)
		}
	}
	return out
}

// Routes are all addresses, each with whether it has a class. Dead are classes nothing answers to.
func (s *Server) Routes() (all map[string]bool, dead []string) {
	all = map[string]bool{}
	for _, r := range s.router.Routes() {
		if r.Method != "HEAD" {
			_, all[r.Method+" "+r.Path] = classes[r.Method+" "+r.Path]
		}
	}
	for c := range classes {
		if _, ok := all[c]; !ok {
			dead = append(dead, c)
		}
	}
	return all, dead
}

// CheckTools looks whether every tool of the AI programs leads to an address that exists.
func (s *Server) CheckTools() error {
	field := regexp.MustCompile(`\{\w+\}`)
	seen := map[string]bool{}
	for i := range tools {
		t := &tools[i]
		if seen[t.name] || t.about == "" {
			return fmt.Errorf("%s: there twice, or without a word", t.name)
		}
		seen[t.name] = true
		found := false
		for _, r := range s.router.Routes() {
			if r.Method == t.method && regexp.MustCompile("^"+regexp.MustCompile(`:\w+`).ReplaceAllString(r.Path, `[^/]+`)+"$").MatchString(field.ReplaceAllString(t.path, "x")) {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%s: nothing answers at %s %s", t.name, t.method, t.path)
		}
		for _, f := range field.FindAllString(t.path, -1) {
			ok := false
			for _, a := range t.args {
				if n := strings.Trim(f, "{}"); a.need && (a.to == n || a.to == "" && a.name == n) {
					ok = true
				}
			}
			if !ok {
				return fmt.Errorf("%s: nobody fills in %s", t.name, f)
			}
		}
	}
	return nil
}
