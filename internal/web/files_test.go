package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The scripts of the file manager and their words belong together: nothing is missing, and nothing is left over.
func TestFileWords(t *testing.T) {
	for name, list := range map[string]map[string]bool{"files": keysOf(fileWords), "edit": keysOf(editWords)} {
		raw, err := os.ReadFile("static/" + name + ".js")
		if err != nil {
			t.Fatal(err)
		}
		js := string(raw)
		used := map[string]bool{}
		for _, m := range regexp.MustCompile(`\bW\.([a-z_]+)|\bsay\("([a-z_]+)"`).FindAllStringSubmatch(js, -1) {
			used[m[1]+m[2]] = true
		}
		for k := range used {
			if !list[k] {
				t.Errorf("%s.js says %q, and there is no such word", name, k)
			}
		}
		for k := range list {
			if !used[k] && !strings.Contains(js, `"`+k+`"`) {
				t.Errorf("%s.js never says %q", name, k)
			}
		}
		// The template brings the drawings along.
		page, _ := os.ReadFile("templates/" + map[string]string{"files": "files", "edit": "file-edit"}[name] + ".html")
		_, page2, _ := strings.Cut(string(page), `<template id="icons">`)
		there, _, _ := strings.Cut(page2, "}}")
		for _, m := range regexp.MustCompile(`icon(?:\(|: )"([a-z]+)"|(?:small|button|press|pull)\("([a-z]+)"`).FindAllStringSubmatch(js, -1) {
			if n := m[1] + m[2]; !strings.Contains(there, `"`+n+`"`) {
				t.Errorf("%s.js draws %q, and the page does not have it", name, n)
			} else if icons[n] == "" {
				t.Errorf("there is no drawing %q", n)
			}
		}
	}
}

// Everything done to files that is written down has words of its own.
func TestFileActions(t *testing.T) {
	raw, _ := os.ReadFile("../panel/files.go")
	list := regexp.MustCompile(`noted = \[\]string\{(.*)\}`).FindSubmatch(raw)
	if list == nil {
		t.Fatal("the list is gone")
	}
	for _, m := range regexp.MustCompile(`"([a-z]+)"`).FindAllSubmatch(append(list[1], `, "copy"`...), -1) {
		if _, ok := actions["files."+string(m[1])]; !ok {
			t.Errorf("no words for files.%s", m[1])
		}
	}
}

func keysOf[V any](m map[string]V) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}
