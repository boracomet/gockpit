package core

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Who needs the VPN to open the panel.
const (
	DoorOpen   = ""       // nobody
	DoorAdmins = "admins" // administrators, everybody else comes in from anywhere
	DoorAll    = "all"
)

// VPN is the way to the panel for devices the server knows. The engine keeps it; the panel asks it who comes through.
type VPN struct {
	Door    string   `json:"door"`
	Trial   string   `json:"trial,omitempty"` // a door that stands until Until, and falls back when nobody says yes
	Until   int64    `json:"until,omitempty"`
	Slit    bool     `json:"slit"`            // with "all": programs of others still reach the few addresses made for them
	Range   string   `json:"range,omitempty"` // the network made here, such as 10.71.12.0/24
	Here    string   `json:"here,omitempty"`  // the server in it
	Port    int      `json:"port,omitempty"`  // UDP
	Key     string   `json:"key,omitempty"`   // the public one of the server
	Devices []Device `json:"devices"`
	Face    string   `json:"face,omitempty"`   // the interface of a VPN that was there before, such as tailscale0
	FaceAt  string   `json:"faceat,omitempty"` // the server in that one
	Nets    []string `json:"nets"`             // its addresses, or fixed ones somebody has
}

// Device is one that may come through the network made here. Its private key is only on the device itself.
type Device struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	At    string `json:"at"`
	Added int64  `json:"added"`
	Seen  int64  `json:"seen"`
}

// DeviceKinds are the systems there is a guide for.
var DeviceKinds = []string{"iphone", "android", "mac", "windows", "linux"}

// At tells how the door stands at a moment.
func (v *VPN) At(now int64) string {
	if v.Trial != "" && now < v.Until {
		return v.Trial
	}
	return v.Door
}

// Holds says whether an address belongs to somebody who came through. The server itself does not count.
func (v *VPN) Holds(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if v.Range != "" && a.String() != v.Here {
		if p, err := netip.ParsePrefix(v.Range); err == nil && p.Contains(a) {
			return true
		}
	}
	return v.Known(a)
}

// Known is Holds for the VPN that was there before.
func (v *VPN) Known(a netip.Addr) bool {
	return slices.ContainsFunc(v.Nets, func(n string) bool {
		p, err := prefix(n)
		return err == nil && p.Contains(a.Unmap().WithZone(""))
	})
}

// Way says whether anybody could come through at all.
func (v *VPN) Way() bool { return v.Range != "" && len(v.Devices) > 0 || len(v.Nets) > 0 }

// Inner is where the panel answers for devices, "" when that is its ordinary address.
func (v *VPN) Inner() string {
	if v.Range != "" {
		return v.Here
	}
	return v.FaceAt
}

func prefix(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	return netip.ParsePrefix(s)
}

// Networks nobody on the internet has an address of, with the shortest length that still makes sense in them.
var privateNets = []struct {
	net  netip.Prefix
	bits int
}{
	{netip.MustParsePrefix("10.0.0.0/8"), 8}, {netip.MustParsePrefix("172.16.0.0/12"), 12}, {netip.MustParsePrefix("192.168.0.0/16"), 16},
	{netip.MustParsePrefix("100.64.0.0/10"), 10}, {netip.MustParsePrefix("fc00::/7"), 32},
}

// VPNNets checks the addresses that count as coming through a VPN. Ranges so wide that strangers live in them are refused.
func VPNNets(l []string) ([]string, error) {
	const field = "nets"
	if len(l) > 50 {
		return nil, Bad(field, T("These are too many. Write the few that are yours.", "Bu kadarı çok fazla. Yalnızca size ait olan birkaçını yazın."))
	}
	var all []netip.Prefix
	for _, s := range l {
		short, err := Net(field, s)
		if err != nil {
			return nil, err
		}
		p, err := prefix(short)
		if err != nil {
			return nil, err
		}
		a, bits := p.Addr(), p.Bits()
		if a.Is4In6() || a.IsLoopback() || a.IsUnspecified() && bits > 0 || a.IsMulticast() || a.IsLinkLocalUnicast() {
			return nil, Bad(field, Tf("%s is not an address of a VPN.", "%s bir VPN adresi değil.", s))
		}
		least := 20
		if a.Is6() {
			least = 48
		}
		for _, n := range privateNets {
			if n.net.Contains(a) && bits >= n.net.Bits() {
				least = n.bits
			}
		}
		if bits < least {
			return nil, Bad(field, Tf("%s is so wide that strangers would count as yours. Write only the addresses of your VPN.", "%s o kadar geniş ki yabancılar da sizden sayılır. Yalnızca VPN'inizin adreslerini yazın.", s))
		}
		all = append(all, p)
	}
	// Without the ones that are part of another: the firewall does not take a range twice.
	out := []string{}
	for i, p := range all {
		if slices.ContainsFunc(all, func(o netip.Prefix) bool { return o.Bits() < p.Bits() && o.Contains(p.Addr()) }) || slices.Contains(all[:i], p) {
			continue
		}
		if p.IsSingleIP() {
			out = append(out, p.Addr().String())
		} else {
			out = append(out, p.String())
		}
	}
	return out, nil
}

var reFace = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// Face checks the name of a network interface.
func Face(s string) error {
	if !reFace.MatchString(s) || strings.Trim(s, ".") == "" {
		return Bad("face", T("Choose one from the list.", "Listeden birini seçin."))
	}
	return nil
}

// DeviceName checks what somebody calls a device.
func DeviceName(s string) (string, error) {
	s, err := Line("name", s, 40)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", Bad("name", T("Give the device a name, such as My phone.", "Cihaza bir ad verin, örneğin Telefonum."))
	}
	return s, nil
}

// NewVPNKey returns a key pair in the form the tools of WireGuard use.
func NewVPNKey() (private, public string, err error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	// Clamped as "wg genkey" does it (RFC 7748, section 5).
	b[0] &= 248
	b[31] = b[31]&127 | 64
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(b), base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// VPNKey says whether a key has the right form.
func VPNKey(s string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32 && len(s) == 44
}
