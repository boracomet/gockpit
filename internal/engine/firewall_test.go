package engine

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestRules(t *testing.T) {
	s := Rules(core.Firewall{On: true, Open: []core.Port{{Number: 80, Proto: "tcp"}, {Number: 40110, To: 40210, Proto: "tcp"}}, Block: []string{"192.0.2.0/24", "2001:db8::/32"}}, []int{22, 8443}, []int{1000, 1001}, []int{6379, 11334})
	for _, want := range []string{
		"tcp dport 22 accept", "tcp dport 8443 accept", "tcp dport 40110-40210 accept", "set block4 { type ipv4_addr; flags interval; auto-merge; elements = { 192.0.2.0/24 } }", "elements = { 2001:db8::/32 }",
		"set customers { type uid; flags interval; elements = { 1000, 1001, 1879048192-2147352575 } }", "meta skuid @customers tcp dport 25 reject",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing in\n%s", want, s)
		}
	}
	shut, open := strings.Index(s, "oif lo meta skuid @customers tcp dport { 6379, 11334 } reject"), strings.LastIndex(s, "oif lo accept")
	if shut < 0 || shut > open {
		t.Error("customers' programs reach the services of the server on localhost")
	}
	if off := Rules(core.Firewall{}, nil, nil, nil); strings.Contains(off, "\t\tdrop\n") || strings.Contains(off, "{  }") {
		t.Errorf("rules that are off must not close anything:\n%s", off)
	}
}

func TestGuesser(t *testing.T) {
	for line, ip := range map[string]string{
		"Failed password for root from 192.0.2.7 port 4022 ssh2":                                                     "192.0.2.7",
		"Failed password for invalid user x from 2001:db8::7 port 4022 ssh2":                                         "2001:db8::7",
		"Accepted publickey for bora from 192.0.2.7 port 4022":                                                       "",
		"warning: unknown[192.0.2.9]: SASL LOGIN authentication failed: UGFzc3dvcmQ6":                                "192.0.2.9",
		"imap-login: Disconnected (auth failed, 1 attempts in 2 secs): user=<a@b.c>, method=PLAIN, rip=192.0.2.8, x": "192.0.2.8",
	} {
		if got := Guesser(line); got != ip {
			t.Errorf("%q: got %q, want %q", line, got, ip)
		}
	}
}
