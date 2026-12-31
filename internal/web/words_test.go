package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every entry of the activity log has a sentence of its own.
func TestActions(t *testing.T) {
	files, _ := filepath.Glob("../panel/*.go")
	entry := regexp.MustCompile(`Audit\([^"\n]*"([a-z_.]+)"`)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range entry.FindAllStringSubmatch(string(raw), -1) {
			if _, ok := actions[m[1]]; !ok && !strings.HasSuffix(m[1], "_") && !strings.HasSuffix(m[1], ".") {
				t.Errorf("%s: no words for %s", f, m[1])
			}
		}
	}
}
