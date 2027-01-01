package core

import (
	"regexp"
	"testing"
)

// Grav for one refuses a password without a capital letter or a digit.
func TestPassword(t *testing.T) {
	form, digit := regexp.MustCompile(`^[A-Z][a-z2-9]{7}-[a-z2-9]{8}-[a-z2-9]{8}$`), regexp.MustCompile(`[2-9]`)
	for range 5000 {
		if p := Password(); !form.MatchString(p) || !digit.MatchString(p) {
			t.Fatalf("%q", p)
		}
	}
}
