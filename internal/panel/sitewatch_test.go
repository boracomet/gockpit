package panel

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// Every letter is a look: + good, - bad, ~ slow. The second line says what people hear of it.
func TestSteps(t *testing.T) {
	for _, c := range []struct{ looks, heard, end string }{
		{"++++++", "......", Up},
		{"+-+-+-+", ".......", Up},       // flapping, but never two bad ones in a row
		{"+--", "..D", Down},             // two in a row
		{"+-----", "..D...", Down},       // said once
		{"+--+-+-+", "..D.....", Down},   // one good look in between is not the end
		{"+--++++", "..D.B..", Up},       // back after two good ones
		{"+--++--++", "..D.B.D.B", Up},   // and all of it again
		{"--++", ".D.B", Up},             // down from the beginning
		{"+~~+", "....", Up},             // slow is no outage
		{"+--~~", "..D.B", Slow},         // slow counts as back
		{"-", ".", ""},                   // nothing is known after one bad look
		{"-+", "..", Up},                 //
		{"+-+--++", "....D.B", Up},       //
		{"+---+---++", "..D......B", Up}, // one outage, not two
	} {
		w := Watch{Every: 15, Slow: 5000}
		heard := ""
		now := int64(1_800_000_000)
		for _, l := range c.looks {
			g := map[rune]glance{'+': {state: Up, code: 200, ms: 90}, '~': {state: Slow, code: 200, ms: 7000}, '-': {state: Down, why: "refused"}}[l]
			event, _, _ := w.step(now, g)
			heard += map[string]string{"down": "D", "back": "B", "": "."}[event]
			if w.Due <= now || w.Due > now+15*60 {
				t.Errorf("%s: the next look is in %d seconds", c.looks, w.Due-now)
			}
			if l == '-' && w.Misses < 10 && w.Due != now+60 {
				t.Errorf("%s: after a bad look the next one comes in %d seconds", c.looks, w.Due-now)
			}
			now = w.Due
		}
		if heard != c.heard || w.State != c.end {
			t.Errorf("%s: heard %s and ended %q, want %s and %q", c.looks, heard, w.State, c.heard, c.end)
		}
	}
}

// An outage begins with the first bad look and ends with the first good one, though both are only told later.
func TestOutageTimes(t *testing.T) {
	w := Watch{Every: 5, Slow: 5000}
	good, bad := glance{state: Up}, glance{state: Wrong, why: "code", code: 500}
	w.step(1000, good)
	w.step(1300, bad)
	if e, _, _ := w.step(1360, bad); e != "down" || w.Since != 1300 {
		t.Errorf("%q since %d", e, w.Since)
	}
	w.step(1420, bad)
	w.step(1480, good)
	if e, _, _ := w.step(1540, good); e != "back" || w.Since != 1480 {
		t.Errorf("%q since %d", e, w.Since)
	}
}

func TestShares(t *testing.T) {
	w := Watch{Every: 5, Slow: 5000}
	var secs, good int64
	look := func(at int64, g glance) {
		_, s, k := w.step(at, g)
		secs, good = secs+s, good+k
	}
	up, down := glance{state: Up}, glance{state: Down, why: "late"}
	look(0, up)
	w.Seen = 1 // the first look says nothing about the time before it
	look(301, up)
	look(601, down) // it was there until now
	look(661, down)
	look(721, up)
	look(1021, up)
	if secs != 1020 || good != 900 {
		t.Errorf("%d of %d seconds", good, secs)
	}
	// The panel was off for a day: that time is nobody's fault.
	if _, s, _ := w.step(1021+86400, up); s > 900 {
		t.Errorf("a day without looks counts as %d seconds", s)
	}

	hours := []Hour{{At: 100, Secs: 3600, Good: 3600}, {At: 101, Secs: 3600, Good: 1800}, {At: 90, Secs: 3600, Good: 0}}
	for _, c := range []struct {
		since int64
		want  float64
	}{{100, 75}, {101, 50}, {0, 50}, {200, -1}} {
		if got := share(hours, c.since); got != c.want {
			t.Errorf("since %d: %v, want %v", c.since, got, c.want)
		}
	}
}

func TestJudge(t *testing.T) {
	seen := func(why string, code, ms int, word bool) *core.Seen {
		return &core.Seen{Why: why, Code: code, MS: ms, Word: word}
	}
	good := seen("", 200, 80, true)
	for name, c := range map[string]struct {
		in, out    *core.Seen
		state, why string
	}{
		"good":              {good, good, Up, ""},
		"only inside":       {good, nil, Up, ""},
		"slow":              {seen("", 200, 9000, true), nil, Slow, ""},
		"refused":           {seen("refused", 0, 1, false), nil, Down, "refused"},
		"its program":       {seen("", 502, 1, true), good, Down, "code"},
		"an error":          {seen("", 500, 1, true), nil, Wrong, "code"},
		"not there":         {seen("", 404, 1, true), nil, Wrong, "code"},
		"asks for password": {seen("", 401, 1, true), nil, Up, ""},
		"too many":          {seen("", 429, 1, true), nil, Up, ""},
		"sends on":          {seen("", 301, 1, false), nil, Up, ""},
		"word is missing":   {seen("", 200, 1, false), nil, Wrong, "word"},
		"not from outside":  {good, seen("late", 0, 1, false), Down, "outside"},
		"countries outside": {good, seen("", 403, 1, false), Up, ""},
		"no engine":         {nil, good, Up, ""},
		"being made":        {seen("gone", 0, 0, false), nil, "", ""},
		"nobody looked":     {nil, nil, "", ""},
	} {
		w := Watch{Slow: 5000}
		g, ok := w.judge(c.in, c.out, false)
		if g.state != c.state || g.why != c.why || ok != (c.state != "") {
			t.Errorf("%s: %+v %v", name, g, ok)
		}
	}
	w := Watch{Slow: 5000}
	if g, _ := w.judge(seen("", 403, 1, false), nil, true); g.state != Up {
		t.Errorf("the rules keep this server out: %+v", g)
	}
	if g, _ := w.judge(seen("", 502, 1, false), nil, true); g.state != Down {
		t.Errorf("down behind the rules: %+v", g)
	}
	if g, _ := w.judge(seen("", 403, 1, false), nil, false); g.state != Wrong {
		t.Errorf("forbidden without a rule: %+v", g)
	}
	for _, why := range []string{"refused", "late", "broken", "outside", "word", "code"} {
		if x := WhyText(&Watch{Why: why, Word: "a", Code: 1}); x.EN == "" || x.TR == "" || strings.Contains(x.EN, "%!") {
			t.Errorf("%s has no words", why)
		}
	}
}
