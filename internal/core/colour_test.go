package core

import (
	"fmt"
	"testing"
)

// Whatever somebody chooses, everything stays readable on light and on dark pages.
func TestShades(t *testing.T) {
	for r := 0; r < 256; r += 15 {
		for g := 0; g < 256; g += 15 {
			for b := 0; b < 256; b += 15 {
				c := fmt.Sprintf("#%02x%02x%02x", r, g, b)
				s := ShadesOf(c)
				for i, side := range []string{"light", "dark"} {
					for _, x := range []struct {
						what, a, b string
						least      float64
					}{
						{"text on a button", OnFill[i], s.Fill[i], 4.5},
						{"text on a pressed button", OnFill[i], s.Press[i], 4.5},
						{"a button on a card", s.Fill[i], Grounds[i][1], 3},
						{"text on what is chosen", Inks[i], s.Sky[i], 4.5},
						{"a link on what is chosen", s.Link[i], s.Sky[i], 4.5},
						{"a link on the page", s.Link[i], Grounds[i][0], 4.5},
						{"a link on a card", s.Link[i], Grounds[i][1], 4.5},
						{"a link on something soft", s.Link[i], Grounds[i][2], 4.5},
					} {
						if n := Contrast(x.a, x.b); n < x.least {
							t.Errorf("%s, %s: %s is %.2f (%s on %s)", c, side, x.what, n, x.a, x.b)
						}
					}
				}
			}
		}
	}
	if n := Contrast("#000000", "#ffffff"); n != 21 {
		t.Errorf("black on white is %v", n)
	}
	if s := ShadesOf("#3a6ea5"); s.Fill[0] != "#3a6ea5" {
		t.Errorf("a good colour was changed: %+v", s)
	}
}

func TestColour(t *testing.T) {
	for in, want := range map[string]string{"": "", " #3A6ea5 ": "#3a6ea5", "ff0000": "#ff0000"} {
		if got, err := Colour("colour", in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"red", "#fff", "#12345g", "#1234567", "+12345", "0x1234", "#3a6ea5;}", "url(x)", "#３a6ea5"} {
		if got, err := Colour("colour", in); err == nil {
			t.Errorf("%q became %q", in, got)
		}
	}
}
