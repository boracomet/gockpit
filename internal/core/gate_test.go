package core

import (
	"net/netip"
	"slices"
	"testing"
)

func TestGate(t *testing.T) {
	g := Gate{Mode: "only", Lands: []string{"tr", "DE", "TR"}, Rules: []GateRule{{Do: "allow", From: []string{"203.0.113.7", " us "}, Path: "wp-login.php"}, {Do: "block", Path: "/wp-login.php/"}, {Do: "block", Agents: []string{"GPTBot", ""}}, {Do: "allow", Path: "*", Method: "post", Off: true}}}
	if err := g.clean(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(g.Lands, []string{"DE", "TR"}) || g.Rules[0].Path != "/wp-login.php" || g.Rules[1].Path != "/wp-login.php" || g.Rules[0].From[1] != "US" || g.Rules[3].Path != "" || len(g.Rules[2].Agents) != 1 || !slices.Equal(g.Used(), []string{"DE", "TR", "US"}) {
		t.Errorf("%+v", g)
	}
	for _, c := range []struct {
		address, land, path, method, agent string
		in                                 bool
		by                                 int
	}{
		{"78.160.0.1", "TR", "/", "GET", "", true, -1}, {"8.8.8.8", "US", "/", "GET", "", false, -1}, {"8.8.8.8", "US", "/wp-login.php", "POST", "", true, 0}, {"203.0.113.7", "", "/wp-login.php/x", "GET", "", true, 0},
		{"78.160.0.1", "TR", "/wp-login.php", "GET", "", false, 1}, {"78.160.0.1", "TR", "/wp-login.phpx", "GET", "", true, -1}, {"78.160.0.1", "TR", "/", "GET", "x gptbot/2", false, 2}, {"10.0.0.1", AtHome, "/", "GET", "", true, -1}, {"9.9.9.9", "", "/", "POST", "", false, -1},
	} {
		if in, by := g.Judge(Visitor{netip.MustParseAddr(c.address), c.land, c.path, c.method, c.agent}); in != c.in || by != c.by {
			t.Errorf("%+v: %v by %d", c, in, by)
		}
	}
	for name, bad := range map[string]Gate{
		"no country": {Mode: "only"}, "no such mode": {Mode: "sometimes", Lands: []string{"TR"}}, "unknown country": {Mode: "not", Lands: []string{"XX"}}, "what": {Rules: []GateRule{{Do: "drop"}}}, "address": {Rules: []GateRule{{Do: "block", From: []string{"1.2.3"}}}},
		"line in path": {Rules: []GateRule{{Do: "block", Path: "/a\nb"}}}, "quote in path": {Rules: []GateRule{{Do: "block", Path: `/a"b`}}}, "space in path": {Rules: []GateRule{{Do: "block", Path: "/a b"}}}, "variable in path": {Rules: []GateRule{{Do: "block", Path: "/$host"}}}, "end of a rule": {Rules: []GateRule{{Do: "block", Path: "/a#b"}}},
		"quote in agent": {Rules: []GateRule{{Do: "block", Agents: []string{`a"b`}}}}, "line in agent": {Rules: []GateRule{{Do: "block", Agents: []string{"a\nb"}}}}, "short agent": {Rules: []GateRule{{Do: "block", Agents: []string{"a"}}}}, "method": {Rules: []GateRule{{Do: "block", Method: "GET /"}}},
	} {
		if err := bad.clean(); err == nil {
			t.Errorf("%s goes through", name)
		}
	}
	for _, k := range GateReady {
		g := Gate{Rules: slices.Clone(k.Rules)}
		for i, r := range g.Rules {
			if slices.Contains(r.From, "me") {
				g.Rules[i].From = []string{"203.0.113.7"}
			}
		}
		if err := g.clean(); err != nil {
			t.Errorf("%s: %v", k.Name, err)
		}
	}
	if n := len(Lands()); n < 240 || LandName("TR").In("tr") != "Türkiye" || LandName("DE").In("en") != "Germany" || LandName("QQ").In("en") != "QQ" || hasLand("|A") {
		t.Errorf("%d countries", n)
	}
}

func TestStopsSelf(t *testing.T) {
	for name, c := range map[string]struct {
		g    Gate
		path string
		want bool
	}{
		"no rules":            {Gate{}, "/", false},
		"only one country":    {Gate{Mode: GateOnly, Lands: []string{"TR"}}, "/", false},
		"only one address":    {Gate{Rules: []GateRule{{Do: "allow", From: []string{"192.0.2.1"}}, {Do: "block"}}}, "/", true},
		"another part":        {Gate{Rules: []GateRule{{Do: "block", Path: "/wp-admin"}}}, "/", false},
		"this part":           {Gate{Rules: []GateRule{{Do: "block", Path: "/wp-admin"}}}, "/wp-admin/x?a=1", true},
		"a rule that is off":  {Gate{Rules: []GateRule{{Do: "block", Off: true}}}, "/", false},
		"another robot":       {Gate{Rules: []GateRule{{Do: "block", Agents: []string{"GPTBot"}}}}, "/", false},
		"whoever looks at it": {Gate{Rules: []GateRule{{Do: "block", Agents: []string{"watch"}}}}, "/", true},
	} {
		if got := c.g.StopsSelf(c.path, "Gockpit-Watch/1.0"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
