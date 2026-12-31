package core

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// A reseller chooses one colour. Texts have to stay readable whatever they choose, so pages never use it as it is: Shades
// makes it darker for light pages and lighter for dark ones, just as far as it has to.

type rgb [3]float64 // 0 to 255

// Colour reads #3a6ea5 or 3a6ea5. Empty means none.
func Colour(field, s string) (string, error) {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	if s == "" {
		return "", nil
	}
	if _, err := strconv.ParseUint(s, 16, 32); err != nil || len(s) != 6 {
		return "", Bad(field, T("Write a colour as # and six signs, such as #3a6ea5.", "Rengi # ve altı karakterle yazın, örneğin #3a6ea5."))
	}
	return "#" + s, nil
}

func rgbOf(s string) (c rgb) {
	n, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return rgb{float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n & 255)}
}

func (c rgb) String() string {
	return fmt.Sprintf("#%02x%02x%02x", uint8(math.Round(c[0])), uint8(math.Round(c[1])), uint8(math.Round(c[2])))
}

// mix takes part of the way to another colour.
func (c rgb) mix(to rgb, part float64) rgb {
	for i := range c {
		c[i] = math.Round(c[i] + (to[i]-c[i])*part)
	}
	return c
}

// light is the brightness as WCAG counts it, 0 to 1.
func (c rgb) light() float64 {
	sum := 0.0
	for i, w := range []float64{.2126, .7152, .0722} {
		v := c[i] / 255
		if v <= .04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+.055)/1.055, 2.4)
		}
		sum += v * w
	}
	return sum
}

// Contrast is how well one colour reads on another, 1 to 21. Texts need 4.5.
func Contrast(a, b string) float64 { return contrast(rgbOf(a), rgbOf(b)) }

func contrast(a, b rgb) float64 {
	x, y := a.light(), b.light()
	return (max(x, y) + .05) / (min(x, y) + .05)
}

// Shades are the colours of a page that come from one: buttons, a pressed button, links, and the ground of what is chosen.
// The first of each is for light pages, the second for dark ones.
type Shades struct{ Fill, Press, Link, Sky [2]string }

// The grounds a link can stand on: page, card, and what is softly set off. They are those of static/app.css.
var (
	Grounds = [2][]string{{"#f4f6f8", "#ffffff", "#edf0f4"}, {"#1a1d21", "#22262b", "#2b3037"}}
	Inks    = [2]string{"#272b31", "#edeff2"}
	OnFill  = [2]string{"#ffffff", "#18222f"}
)

const readable = 4.6 // a little more than the 4.5 of the rule, for what rounding takes away

func ShadesOf(colour string) (s Shades) {
	c := rgbOf(colour)
	for i, to := range []rgb{{}, {255, 255, 255}} { // darker, lighter
		// away moves a colour until it stands out from all of these.
		away := func(c rgb, from ...rgb) rgb {
			for part := 0.0; part < 1; part += .02 {
				x, ok := c.mix(to, part), true
				for _, f := range from {
					ok = ok && contrast(x, f) >= readable
				}
				if ok {
					return x
				}
			}
			return to
		}
		var ground []rgb
		for _, g := range Grounds[i] {
			ground = append(ground, rgbOf(g))
		}
		fill := away(c, rgbOf(OnFill[i]), ground[1])
		sky := ground[1].mix(fill, []float64{.13, .2}[i])
		s.Fill[i], s.Press[i], s.Sky[i] = fill.String(), fill.mix(to, .2).String(), sky.String()
		s.Link[i] = away(fill, append(ground, sky)...).String()
	}
	return s
}
