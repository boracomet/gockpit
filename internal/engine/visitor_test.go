package engine

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestNetworks(t *testing.T) {
	good := "173.245.48.0/20\n103.21.244.0/22\n\n2400:cb00::/32\n"
	if n, err := readNets(good); err != nil || len(n) != 3 {
		t.Errorf("%v, %v", n, err)
	}
	for name, bad := range map[string]string{
		"everybody": good + "0.0.0.0/0\n", "half": good + "128.0.0.0/1\n", "all of v6": good + "::/0\n", "own network": good + "10.0.0.0/8\n", "this machine": good + "127.0.0.0/8\n",
		"a page": "<html>\n</html>\n", "nothing": "", "too few": "173.245.48.0/20\n", "a line of nginx": good + "1.2.3.0/24; include /etc/passwd\n",
	} {
		if n, err := readNets(bad); err == nil {
			t.Errorf("%s: %v is believed", name, n)
		}
	}
	for address, want := range map[string]bool{"104.16.1.1": true, "::ffff:104.16.1.1": true, "2606:4700::1": true, "203.0.113.7": false, "": false, "104.16.1.1.example": false} {
		if OfCloudflare(address) != want {
			t.Errorf("%q", address)
		}
	}
}

// Whoever steers the tunnel at Cloudflare must not reach anything here but the web server.
func TestRelayRules(t *testing.T) {
	s := Rules(core.Firewall{}, nil, []int{1000}, []int{6379}, relayRules(977))
	order := []string{
		"oif lo ip saddr 127.77.0.1 ct state new meta skuid != 977 reject",
		"oif lo meta skuid 977 ip saddr 127.77.0.1 tcp dport 443 accept",
		"oif lo meta skuid 977 ct state new meta l4proto { tcp, udp } th dport != 53 reject",
		"\t\toif lo accept",
	}
	last := -1
	for _, l := range order {
		at := strings.Index(s, l)
		if at <= last {
			t.Errorf("%q is missing or too late in\n%s", l, s)
		}
		last = at
	}
}

func TestTargetsInNginx(t *testing.T) {
	site := core.Site{ID: 7, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: core.KindProxy, Web: "nginx", Proxy: "http://203.0.113.1:3000", Targets: []string{"http://203.0.113.2:3000 3", "http://203.0.113.3:3000 0"}, Stick: true, OnlyCloud: true}
	if err := site.Clean(); err != nil {
		t.Fatal(err)
	}
	text, err := nginxText(&site)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"upstream panel_app7 {", "ip_hash;", "server 203.0.113.1:3000 weight=1", "server 203.0.113.2:3000 weight=3", "server 203.0.113.3:3000 down;", "proxy_pass http://panel_app7", "proxy_next_upstream", "return 403"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in\n%s", want, text)
		}
	}
	site.Targets, site.Stick, site.OnlyCloud = nil, false, false
	if text, err = nginxText(&site); err != nil || strings.Contains(text, "upstream") || strings.Contains(text, "panel_through") || !strings.Contains(text, "proxy_pass http://203.0.113.1:3000") {
		t.Errorf("a plain proxy changed: %v\n%s", err, text)
	}
}

func TestTargetsInLiteSpeed(t *testing.T) {
	site := core.Site{ID: 7, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: core.KindProxy, Proxy: "http://203.0.113.1:3000", Targets: []string{"http://203.0.113.2:3000 3", "http://203.0.113.3:3000 0"}}
	if err := site.Clean(); err != nil {
		t.Fatal(err)
	}
	d := lsData{S: &site, Alone: true, X: extrasOf(&site), Back: "203.0.113.1:3000", Backs: backsOf(&site)}
	for name, made := range map[string]func() (string, error){"open": func() (string, error) { return render(lsSite, d) }, "paid": func() (string, error) { return lsXMLSite(d), nil }} {
		text, err := made()
		if err != nil {
			t.Fatal(err)
		}
		// The page has to ask for the same kind as the program is, or the free one refuses everything.
		for _, want := range []string{"loadbalancer", "proxy::app7t1, proxy::app7t2", "203.0.113.2:3000", "300"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: %q is missing in\n%s", name, want, text)
			}
		}
		if strings.Contains(text, "proxy::app7t3") {
			t.Errorf("%s: a target that rests is used\n%s", name, text)
		}
	}
	d.Backs = nil
	if text, err := render(lsSite, d); err != nil || strings.Contains(text, "loadbalancer") || !strings.Contains(text, "handler app7") {
		t.Errorf("a plain proxy changed: %v\n%s", err, text)
	}
}

func TestTunnelNames(t *testing.T) {
	for _, bad := range []string{"", "short", strings.Repeat("a", 40) + "\nExecStart=/bin/sh", strings.Repeat("a", 40) + " x", "'" + strings.Repeat("a", 40)} {
		if reTunnelToken.MatchString(bad) {
			t.Errorf("%q counts as a key", bad)
		}
	}
	for address, want := range map[string]bool{"https://some-words-here.trycloudflare.com": true, "https://evil.example/x.trycloudflare.com": false, "https://a.trycloudflare.com.evil.example": false, "http://a.trycloudflare.com": false} {
		if reTestAddress.MatchString(address) != want {
			t.Error(address)
		}
	}
	box := strings.Join(relayBox("/run/gockpit-tunnel-ali", "ali"), "\n")
	for _, want := range []string{"Slice=gockpit-ali.slice", "User=gockpit-tunnel", "ProtectSystem=strict", "NoNewPrivileges=yes", "CapabilityBoundingSet="} {
		if !strings.Contains(box, want) {
			t.Errorf("%q is missing", want)
		}
	}
}
