package auth

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Passwords stay expensive to guess: only the samples may make them cheap, and the program itself does not contain those.
func TestCosts(t *testing.T) {
	if want := (argonParams{memory: 19 * 1024, time: 2, threads: 1}); currentParams != want {
		t.Errorf("the costs are %+v", currentParams)
	}
	seen := false
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != "../.." && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text, sample := string(raw), strings.HasPrefix(path, "../../internal/stand/")
		if strings.Contains(text, "auth.Quick(") {
			seen = true
			if !sample {
				t.Errorf("%s makes passwords cheap", path)
			}
		}
		if !sample && !strings.HasPrefix(path, "../../cmd/preview/") && strings.Contains(text, "gockpit/internal/stand") {
			t.Errorf("%s contains the samples", path)
		}
		return nil
	})
	if err != nil || !seen {
		t.Errorf("nothing found: %v", err)
	}
}
