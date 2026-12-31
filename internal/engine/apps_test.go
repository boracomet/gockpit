package engine

import (
	"strings"
	"testing"
)

// What does not belong to a program stays out of its copies, and stays where it is when one comes back.
func TestAppLeavesOut(t *testing.T) {
	whole := AppAt{Dir: ".", Skip: []string{"public/blog"}}
	tar, find := whole.not()
	for _, w := range []string{".home", ".pictures", "public/blog"} {
		if !strings.Contains(tar, " --exclude=./"+w) || !strings.Contains(find, "-path ./"+w) {
			t.Errorf("%s is not left out: %s %s", w, tar, find)
		}
	}
	folder := AppAt{Dir: "public/blog", Skip: []string{"public/blog/wiki", "public/shop"}}
	if tar, find := folder.not(); tar != " --exclude=./wiki" || !strings.Contains(find, "-path ./wiki ") || strings.Contains(find, "shop") {
		t.Errorf("a folder: %q %q", tar, find)
	}
}
