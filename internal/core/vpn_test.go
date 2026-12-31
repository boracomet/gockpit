package core

import (
	"net/netip"
	"slices"
	"testing"
)

func TestVPNNets(t *testing.T) {
	for _, bad := range []string{"0.0.0.0/0", "::/0", "0.0.0.0", "0.0.0.0/1", "128.0.0.0/1", "8.0.0.0/8", "203.0.0.0/16", "10.0.0.0/7", "2000::/3", "2001:db8::/32", "fc00::/7", "127.0.0.0/8", "127.0.0.1", "::1", "169.254.1.1", "fe80::1", "224.0.0.0/4", "ff02::1", "::ffff:10.0.0.1/120", "10.0.0.0/33", "1.2.3", "10.0.0.1 or 1=1", "}; drop", "a.example"} {
		if out, err := VPNNets([]string{bad}); err == nil {
			t.Errorf("%s was taken: %v", bad, out)
		}
	}
	for in, want := range map[string]string{"10.8.0.0/24": "10.8.0.0/24", "10.8.0.7/24": "10.8.0.0/24", "10.0.0.0/8": "10.0.0.0/8", "100.64.0.0/10": "100.64.0.0/10", "203.0.113.7": "203.0.113.7", "203.0.113.7/32": "203.0.113.7", "203.0.113.0/24": "203.0.113.0/24", "fd7a:115c:a1e0::/48": "fd7a:115c:a1e0::/48", "2001:db8:1::/48": "2001:db8:1::/48"} {
		if out, err := VPNNets([]string{in}); err != nil || len(out) != 1 || out[0] != want {
			t.Errorf("%s: %v, %v", in, out, err)
		}
	}
	// The firewall refuses ranges that lie in each other.
	out, err := VPNNets([]string{"10.8.0.0/24", "10.8.0.9", "10.8.0.0/24", "10.0.0.0/8", "203.0.113.7"})
	if err != nil || !slices.Equal(out, []string{"10.0.0.0/8", "203.0.113.7"}) {
		t.Errorf("%v, %v", out, err)
	}
}

func TestVPNHolds(t *testing.T) {
	v := VPN{Range: "10.71.12.0/24", Here: "10.71.12.1", Nets: []string{"203.0.113.7", "fd7a:115c:a1e0::/48"}}
	for in, want := range map[string]bool{"10.71.12.2": true, "::ffff:10.71.12.2": true, "10.71.12.1": false, "10.71.13.2": false, "203.0.113.7": true, "203.0.113.8": false, "fd7a:115c:a1e0::5": true, "fd7a:115c:a1e1::5": false, "::1": false} {
		if got := v.Holds(netip.MustParseAddr(in)); got != want {
			t.Errorf("%s: %v", in, got)
		}
	}
	if v.Holds(netip.Addr{}) || (&VPN{}).Holds(netip.MustParseAddr("10.71.12.2")) {
		t.Error("nobody came through")
	}
}

func TestVPNTrial(t *testing.T) {
	v := VPN{Door: DoorOpen, Trial: DoorAll, Until: 100}
	if v.At(99) != DoorAll || v.At(100) != DoorOpen || v.At(5000) != DoorOpen {
		t.Error("the trial does not end")
	}
	if v = (VPN{Door: DoorAdmins, Trial: DoorAll, Until: 100}); v.At(101) != DoorAdmins {
		t.Error("what stood before does not come back")
	}
}

func TestVPNKey(t *testing.T) {
	private, public, err := NewVPNKey()
	if err != nil || !VPNKey(private) || !VPNKey(public) || private == public {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{"", "x", public[:43], public + "=", public + "\nEndpoint = x", "%" + public[1:]} {
		if VPNKey(bad) {
			t.Errorf("%q was taken", bad)
		}
	}
}
