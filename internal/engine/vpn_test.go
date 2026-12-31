package engine

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestVPNRules(t *testing.T) {
	net := core.VPN{Range: "10.71.12.0/24", Here: "10.71.12.1", Port: 51820, Devices: []core.Device{{Name: "a", At: "10.71.12.2"}}}
	const shut = "\t\ttcp dport 8443 drop\n"
	if s := VPNRules(core.VPN{}, 0, 8443); strings.Contains(s, "chain") {
		t.Errorf("rules for a VPN that is not there:\n%s", s)
	}
	s := VPNRules(net, 0, 8443)
	for _, want := range []string{
		`iifname "` + VPNName + `" ip saddr 10.71.12.0/24 ip daddr 10.71.12.1 tcp dport 8443 accept`, `iifname "` + VPNName + `" drop`,
		"ip saddr 10.71.12.0/24 drop", "ip daddr 10.71.12.1 drop", "chain forward", `oifname "` + VPNName + `" drop`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing: %s\n%s", want, s)
		}
	}
	if strings.Contains(s, shut) {
		t.Error("closed without being asked")
	}
	// Only when everybody needs the VPN the port itself closes, and not while programs of others need it.
	for name, c := range map[string]struct {
		door string
		slit bool
		want bool
	}{"admins": {core.DoorAdmins, false, false}, "all": {core.DoorAll, false, true}, "all, with a slit": {core.DoorAll, true, false}} {
		v := net
		v.Door, v.Slit = c.door, c.slit
		s := VPNRules(v, 0, 8443)
		if strings.Contains(s, shut) != c.want {
			t.Errorf("%s:\n%s", name, s)
		}
		if c.want && strings.Index(s, shut) < strings.Index(s, "dport 8443 accept") {
			t.Errorf("%s: closed before the devices are let in", name)
		}
	}
	// A trial that is over leaves nothing behind.
	v := net
	v.Trial, v.Until = core.DoorAll, 100
	if !strings.Contains(VPNRules(v, 99, 8443), shut) || strings.Contains(VPNRules(v, 100, 8443), shut) {
		t.Error("the trial does not end by itself")
	}
	// Addresses of a VPN that has a network here count only when they arrive through it.
	v = core.VPN{Face: "tailscale0", Nets: []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}}
	s = VPNRules(v, 0, 8443)
	for _, want := range []string{"iifname \"tailscale0\" ip saddr { 100.64.0.0/10 } tcp dport 8443 accept\n\t\tip saddr { 100.64.0.0/10 } tcp dport 8443 drop", "ip6 saddr { fd7a:115c:a1e0::/48 } tcp dport 8443 drop"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing: %s\n%s", want, s)
		}
	}
	if strings.Contains(s, "forward") {
		t.Error("the forwarding of another VPN is none of our business")
	}
}

func TestVPNConf(t *testing.T) {
	s := VPNConf(core.VPN{Port: 51821, Devices: []core.Device{{Key: "one=", At: "10.71.12.2"}, {Key: "two=", At: "10.71.12.3"}}}, "secret=")
	if want := "[Interface]\nPrivateKey = secret=\nListenPort = 51821\n\n[Peer]\nPublicKey = one=\nAllowedIPs = 10.71.12.2/32\n\n[Peer]\nPublicKey = two=\nAllowedIPs = 10.71.12.3/32\n"; s != want {
		t.Errorf("%s", s)
	}
}

func TestFreeRange(t *testing.T) {
	taken := netsIn("default via 172.17.0.1 dev eth0\n10.66.0.0/16 dev wt0\n172.17.0.0/16 dev eth0 proto kernel src 172.17.0.2\nbroadcast 10.67.1.255 dev x\nlocal 127.0.0.1\n0.0.0.0/1 dev tun0")
	for _, want := range []string{"10.66.0.0/16", "172.17.0.0/16", "172.17.0.2/32", "10.67.1.255/32"} {
		if !slices.Contains(taken, netip.MustParsePrefix(want)) {
			t.Errorf("%s was overlooked: %v", want, taken)
		}
	}
	n := 0
	p, ok := freeRange(taken, func(int) int { n++; return []int{0, 0, 1, 0, 2, 4}[n-1] })
	if !ok || p.String() != "10.68.5.0/24" {
		t.Errorf("%v", p)
	}
	if p, ok := freeRange(netsIn("10.0.0.0/8 dev x"), func(int) int { return 3 }); !ok || p.String() != "192.168.103.0/24" {
		t.Errorf("%v", p)
	}
	if _, ok := freeRange(netsIn("10.0.0.0/8 dev x\n192.168.0.0/16 dev y"), func(int) int { return 3 }); ok {
		t.Error("a range in use was taken")
	}
}

func TestFreeDevice(t *testing.T) {
	v := core.VPN{Range: "10.71.12.0/24", Here: "10.71.12.1", Devices: []core.Device{{At: "10.71.12.2"}, {At: "10.71.12.4"}}}
	if got := freeDevice(v); got != "10.71.12.3" {
		t.Error(got)
	}
	v.Devices = nil
	seen := map[string]bool{}
	for {
		at := freeDevice(v)
		if at == "" {
			break
		}
		if seen[at] || at == v.Here || at == "10.71.12.0" || at == "10.71.12.255" {
			t.Fatalf("%s is no address for a device", at)
		}
		seen[at] = true
		v.Devices = append(v.Devices, core.Device{At: at})
	}
	if len(v.Devices) != 253 {
		t.Errorf("%d devices", len(v.Devices))
	}
}

// The tools for databases are a second way in. It is open and closed exactly like the first one, but never for programs of others.
func TestVPNRulesForTools(t *testing.T) {
	const shut, slit = "\t\ttcp dport 8445 drop\n", "\t\ttcp dport 8443 drop\n"
	v := core.VPN{Range: "10.71.12.0/24", Here: "10.71.12.1", Face: "tailscale0", Nets: []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}}
	s := VPNRules(v, 0, 8443, 8445)
	for _, want := range []string{
		`iifname "` + VPNName + `" ip saddr 10.71.12.0/24 ip daddr 10.71.12.1 tcp dport 8445 accept`,
		"iifname \"tailscale0\" ip saddr { 100.64.0.0/10 } tcp dport 8445 accept\n\t\tip saddr { 100.64.0.0/10 } tcp dport 8445 drop",
		"iifname \"tailscale0\" ip6 saddr { fd7a:115c:a1e0::/48 } tcp dport 8445 accept\n\t\tip6 saddr { fd7a:115c:a1e0::/48 } tcp dport 8445 drop",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing: %s\n%s", want, s)
		}
	}
	if strings.Index(s, "dport 8445 accept") > strings.Index(s, `iifname "`+VPNName+`" drop`) {
		t.Error("devices are sent away before they reach the tools")
	}
	for name, c := range map[string]struct {
		door         string
		slit         bool
		panel, tools bool
	}{"open": {"", false, false, false}, "admins": {core.DoorAdmins, false, false, false}, "all": {core.DoorAll, false, true, true}, "all, with a slit": {core.DoorAll, true, false, true}} {
		v.Door, v.Slit = c.door, c.slit
		s := VPNRules(v, 0, 8443, 8445)
		if strings.Contains(s, slit) != c.panel || strings.Contains(s, shut) != c.tools {
			t.Errorf("%s:\n%s", name, s)
		}
		if c.tools && strings.Index(s, shut) < strings.LastIndex(s, "dport 8445 accept") {
			t.Errorf("%s: closed before the inside is let in", name)
		}
		if strings.Contains(VPNRules(v, 0, 8443), "8445") {
			t.Errorf("%s: a port without tools has rules", name)
		}
	}
}
