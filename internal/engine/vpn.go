package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// The panel behind a VPN. The kernel does the work: WireGuard is part of it, and the rules stand in a table of their own.
// Nothing here stays in memory.

const (
	VPNName  = brand.Bin + "-vpn" // of the interface and of the unit
	VPNTable = "inet panel_vpn"
	vpnFirst = 51820
)

var (
	vpnDir      = filepath.Join(brand.Etc, "vpn")
	vpnKey      = filepath.Join(vpnDir, "key")
	vpnConf     = filepath.Join(vpnDir, "wg.conf")
	vpnWall     = filepath.Join(vpnDir, "rules.nft")
	vpnUnit     = "/etc/systemd/system/" + VPNName + ".service"
	errNoKernel = core.Conflict(core.T("The kernel of this server has no WireGuard. Use a VPN you already have, the second way on the page.", "Bu sunucunun çekirdeğinde WireGuard yok. Zaten kullandığınız bir VPN'i kullanın, sayfadaki ikinci yol."))
	errNoWay    = core.Conflict(core.T("Nobody could open the panel then. Add a device first, or name the VPN you have.", "O zaman paneli kimse açamaz. Önce bir cihaz ekleyin ya da kullandığınız VPN'i yazın."))
	errShut     = core.Conflict(core.T("The panel is closed to the outside and this is the only way in. Open it to everyone first.", "Panel dışarıya kapalı ve tek giriş yolu bu. Önce paneli herkese açın."))
)

// VPNState is what the page shows.
type VPNState struct {
	core.VPN
	State string `json:"state,omitempty"` // of the unit
	Faces []Face `json:"faces"`           // networks of other VPNs on this server
}

// Face is a network interface that a VPN made.
type Face struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	At    string   `json:"at"`
	Nets  []string `json:"nets"`
}

func savedVPN() (core.VPN, error) {
	v, err := load[core.VPN]("vpn", "panel")
	if errors.Is(err, core.ErrNotFound) {
		err = nil
	}
	if v.Devices == nil {
		v.Devices = []core.Device{}
	}
	if v.Nets == nil {
		v.Nets = []string{}
	}
	return v, err
}

func (e *Engine) vpn() {
	// change runs f on what is saved, and puts the result in place.
	change := func(ctx context.Context, f func(v *core.VPN) error) error {
		e.wall.mu.Lock()
		defer e.wall.mu.Unlock()
		v, err := savedVPN()
		if err != nil {
			return err
		}
		if err := f(&v); err != nil {
			return err
		}
		if err := save("vpn", "panel", v); err != nil {
			return err
		}
		return putDoor(ctx, v)
	}
	add(e, "vpn.get", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		e.wall.mu.Lock()
		defer e.wall.mu.Unlock()
		v, err := savedVPN()
		if err != nil {
			return nil, err
		}
		if lookedIn(ctx, &v) {
			if err := save("vpn", "panel", v); err != nil {
				return nil, err
			}
		}
		out := VPNState{VPN: v, Faces: faces(ctx)}
		if v.Range != "" {
			if out.State, _ = output(ctx, "systemctl", "show", VPNName+".service", "-p", "ActiveState", "--value"); out.State == "active" && !up(VPNName) {
				out.State = "failed" // somebody took the network away by hand
			}
		}
		return out, nil
	})
	add(e, "vpn.make", func(ctx context.Context, _ struct{}, log func(string)) (any, error) { return nil, e.makeVPN(ctx, log) })
	add(e, "vpn.drop", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		err := change(ctx, func(v *core.VPN) error {
			if v.Range == "" {
				return core.ErrNotFound
			}
			if v.At(time.Now().Unix()) != core.DoorOpen && len(v.Nets) == 0 {
				return errShut
			}
			v.Range, v.Here, v.Port, v.Key, v.Devices = "", "", 0, "", []core.Device{}
			return endVPN(ctx)
		})
		if err != nil {
			return nil, err
		}
		return nil, e.raiseWall(ctx) // closes the port
	})
	add(e, "vpn.add", func(ctx context.Context, in core.Device, _ func(string)) (any, error) {
		err := change(ctx, func(v *core.VPN) (err error) {
			if v.Range == "" {
				return core.ErrNotFound
			}
			if in.Name, err = core.DeviceName(in.Name); err != nil {
				return err
			}
			if !slices.Contains(core.DeviceKinds, in.Kind) {
				return core.Bad("kind", core.T("Choose one from the list.", "Listeden birini seçin."))
			}
			if !core.VPNKey(in.Key) {
				return core.ErrDenied
			}
			if slices.ContainsFunc(v.Devices, func(d core.Device) bool { return strings.EqualFold(d.Name, in.Name) }) {
				return core.Bad("name", core.T("A device has this name already.", "Bu adda bir cihaz zaten var."))
			}
			if slices.ContainsFunc(v.Devices, func(d core.Device) bool { return d.Key == in.Key }) || in.Key == v.Key {
				return core.ErrDenied
			}
			if in.At = freeDevice(*v); in.At == "" {
				return core.Conflict(core.T("The network is full. Remove devices that are no longer used.", "Ağ dolu. Artık kullanılmayan cihazları kaldırın."))
			}
			in.Added, in.Seen = time.Now().Unix(), 0
			v.Devices = append(v.Devices, in)
			return tellVPN(ctx, *v)
		})
		return in.At, err
	})
	add(e, "vpn.remove", func(ctx context.Context, in struct{ Name string }, _ func(string)) (any, error) {
		return nil, change(ctx, func(v *core.VPN) error {
			i := slices.IndexFunc(v.Devices, func(d core.Device) bool { return strings.EqualFold(d.Name, in.Name) })
			if i < 0 {
				return core.ErrNotFound
			}
			v.Devices = slices.Delete(v.Devices, i, i+1)
			if v.At(time.Now().Unix()) != core.DoorOpen && !v.Way() {
				return errShut
			}
			return tellVPN(ctx, *v)
		})
	})
	add(e, "vpn.own", func(ctx context.Context, in struct {
		Face string
		Nets []string
	}, _ func(string)) (any, error) {
		return nil, change(ctx, func(v *core.VPN) (err error) {
			v.Face, v.FaceAt = "", ""
			if v.Nets, err = core.VPNNets(in.Nets); err != nil {
				return err
			}
			if in.Face != "" {
				if err := core.Face(in.Face); err != nil {
					return err
				}
				all := faces(ctx)
				i := slices.IndexFunc(all, func(f Face) bool { return f.Name == in.Face })
				if i < 0 {
					return core.Bad("face", core.T("There is no such network on this server any more.", "Bu sunucuda artık böyle bir ağ yok."))
				}
				v.Face, v.FaceAt = in.Face, all[i].At
				if len(v.Nets) == 0 {
					v.Nets = all[i].Nets
				}
				if len(v.Nets) == 0 {
					return core.Bad("nets", core.T("The server does not know the addresses of this network. Write them here.", "Sunucu bu ağın adreslerini bilmiyor. Buraya yazın."))
				}
			}
			if v.At(time.Now().Unix()) != core.DoorOpen && !v.Way() {
				return errShut
			}
			return nil
		})
	})
	add(e, "vpn.close", func(ctx context.Context, in struct {
		Door string
		Slit bool
	}, _ func(string)) (any, error) {
		err := change(ctx, func(v *core.VPN) error {
			if in.Door != core.DoorAdmins && in.Door != core.DoorAll {
				return core.Bad("door", core.T("Say who needs the VPN.", "VPN'in kimlere gerektiğini seçin."))
			}
			if !v.Way() {
				return errNoWay
			}
			v.Trial, v.Until, v.Slit = in.Door, time.Now().Add(trial).Unix(), in.Slit
			if e.door != nil {
				e.door.Stop()
			}
			// Somebody may have locked themselves out. Without a word from them the panel is open again.
			var t *time.Timer
			t = time.AfterFunc(trial, func() {
				e.wall.mu.Lock()
				defer e.wall.mu.Unlock()
				if e.door != t {
					return
				}
				e.door = nil
				if err := endTrial(context.Background()); err != nil {
					slog.Error("the panel was not opened again", "err", err)
				}
			})
			e.door = t
			return nil
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"trial": int(trial.Seconds())}, nil
	})
	add(e, "vpn.keep", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		return nil, change(ctx, func(v *core.VPN) error {
			if e.door == nil || v.Trial == "" || time.Now().Unix() >= v.Until {
				return core.Conflict(core.T("The minute is over, so the panel is open again as before. Try again.", "Bir dakika doldu, panel yeniden eskisi gibi açık. Yeniden deneyin."))
			}
			e.door.Stop()
			e.door = nil
			v.Door, v.Trial, v.Until = v.Trial, "", 0
			return nil
		})
	})
	add(e, "vpn.open", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		return nil, change(ctx, func(v *core.VPN) error {
			if e.door != nil {
				e.door.Stop()
				e.door = nil
			}
			v.Door, v.Trial, v.Until, v.Slit = core.DoorOpen, "", 0, false
			return nil
		})
	})
	add(e, "vpn.slit", func(ctx context.Context, in struct{ Open bool }, _ func(string)) (any, error) {
		return nil, change(ctx, func(v *core.VPN) error { v.Slit = in.Open; return nil })
	})
}

// endTrial lets a door that nobody confirmed fall back.
func endTrial(ctx context.Context) error {
	v, err := savedVPN()
	if err != nil {
		return err
	}
	v.Trial, v.Until = "", 0
	if err := save("vpn", "panel", v); err != nil {
		return err
	}
	return putDoor(ctx, v)
}

// raiseDoor puts the rules back in place when the engine starts. What was on trial then is not kept.
func (e *Engine) raiseDoor(ctx context.Context) {
	if !exists(statePath("vpn", "panel")) || !has("nft") {
		return
	}
	e.wall.mu.Lock()
	defer e.wall.mu.Unlock()
	if err := endTrial(ctx); err != nil {
		slog.Error("the door of the panel was not put back", "err", err)
	}
}

// VPNRules writes the table of the VPN. It stands beside the firewall and holds even when that is off. A drop here is
// final, an accept only means that the firewall decides. The tools for databases answer at a port of their own, which is a
// second way in: whatever holds for the panel holds there too, only that no program of others has business there.
func VPNRules(v core.VPN, now int64, port int, tools ...int) string {
	ports := append([]int{port}, tools...)
	var b strings.Builder
	b.WriteString("table " + VPNTable + " {}\ndelete table " + VPNTable + "\n")
	if !v.Way() && v.Range == "" {
		return b.String()
	}
	b.WriteString("table " + VPNTable + " {\n\tchain input {\n\t\ttype filter hook input priority -6; policy accept;\n\t\tiif lo accept\n")
	if v.Range != "" {
		// Devices reach the panel and nothing else on this server, and nobody else can look like one of them.
		for _, p := range ports {
			fmt.Fprintf(&b, "\t\tiifname %q ip saddr %s ip daddr %s tcp dport %d accept\n", VPNName, v.Range, v.Here, p)
		}
		fmt.Fprintf(&b, "\t\tiifname %q drop\n\t\tip saddr %s drop\n\t\tip daddr %s drop\n", VPNName, v.Range, v.Here)
	}
	var four, six []string
	for _, n := range v.Nets {
		if strings.Contains(n, ":") {
			six = append(six, n)
		} else {
			four = append(four, n)
		}
	}
	for _, f := range []struct {
		word string
		nets []string
	}{{"ip", four}, {"ip6", six}} {
		if len(f.nets) == 0 {
			continue
		}
		from := ""
		if v.Face != "" {
			from = fmt.Sprintf("iifname %q ", v.Face)
		}
		for _, p := range ports {
			who := f.word + " saddr { " + strings.Join(f.nets, ", ") + " } tcp dport " + strconv.Itoa(p)
			b.WriteString("\t\t" + from + who + " accept\n")
			if v.Face != "" {
				b.WriteString("\t\t" + who + " drop\n")
			}
		}
	}
	if v.At(now) == core.DoorAll {
		for i, p := range ports {
			if i > 0 || !v.Slit {
				fmt.Fprintf(&b, "\t\ttcp dport %d drop\n", p)
			}
		}
	}
	b.WriteString("\t}\n")
	if v.Range != "" {
		// No way from a device to another one, into the internet or to the programs of customers, and none back.
		fmt.Fprintf(&b, "\tchain forward {\n\t\ttype filter hook forward priority -6; policy accept;\n\t\tiifname %q drop\n\t\toifname %q drop\n\t}\n", VPNName, VPNName)
		fmt.Fprintf(&b, "\tchain output {\n\t\ttype filter hook output priority 1; policy accept;\n\t\toifname %q ct direction original reject\n\t}\n", VPNName)
	}
	b.WriteString("}\n")
	return b.String()
}

// putDoor loads the rules, and keeps those that should stand from the first moment after a restart.
func putDoor(ctx context.Context, v core.VPN) error {
	now := time.Now().Unix()
	if err := (cmd{name: "nft", args: []string{"-f", "-"}, in: strings.NewReader(VPNRules(v, now, panelPort(), toolPorts()...))}).run(ctx); err != nil {
		return err
	}
	v.Trial = ""
	if err := os.MkdirAll(vpnDir, 0o700); err != nil {
		return err
	}
	_, err := write(vpnWall, VPNRules(v, now, panelPort(), toolPorts()...), 0o600)
	return err
}

// The network made here

func (e *Engine) makeVPN(ctx context.Context, log func(string)) error {
	if v, err := savedVPN(); err != nil {
		return err
	} else if v.Range != "" {
		return core.Conflict(core.T("The network is there already.", "Ağ zaten kurulu."))
	}
	if !has("wg") {
		log("› WireGuard")
		_ = e.aptGet(ctx, nil, "update")
		if err := e.aptGet(ctx, log, "install", "--no-install-recommends", "wireguard-tools", "iproute2"); err != nil {
			return err
		}
	}
	_ = run(ctx, "ip", "link", "delete", "dev", VPNName)
	if err := run(ctx, "ip", "link", "add", "dev", VPNName, "type", "wireguard"); err != nil {
		return errNoKernel.With(err)
	}
	if err := run(ctx, "ip", "link", "delete", "dev", VPNName); err != nil {
		return err
	}
	e.wall.mu.Lock()
	defer e.wall.mu.Unlock()
	v, err := savedVPN()
	if err != nil || v.Range != "" { // somebody else pressed the button too
		return err
	}
	network, ok := freeRange(takenNets(ctx), rand.IntN)
	if !ok {
		return core.Conflict(core.T("There is no free range of addresses on this server.", "Bu sunucuda boş bir adres aralığı yok."))
	}
	private, public, err := core.NewVPNKey()
	if err != nil {
		return err
	}
	v.Range, v.Here, v.Port, v.Key = network.String(), network.Addr().Next().String(), freePort(), public
	log("› " + v.Range + ", UDP " + strconv.Itoa(v.Port))
	err = func() error {
		if err := os.MkdirAll(vpnDir, 0o700); err != nil {
			return err
		}
		if _, err := write(vpnKey, private+"\n", 0o600); err != nil {
			return err
		}
		if err := tellVPN(ctx, v); err != nil {
			return err
		}
		if _, err := write(vpnUnit, vpnService(v), 0o644); err != nil {
			return err
		}
		// The rules stand before the first device can knock.
		if err := save("vpn", "panel", v); err != nil {
			return err
		}
		if err := putDoor(ctx, v); err != nil {
			return err
		}
		if err := e.lift(ctx); err != nil {
			return err
		}
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
		if err := systemctl(ctx, "enable", VPNName+".service"); err != nil {
			return err
		}
		return systemctl(ctx, "restart", VPNName+".service")
	}()
	if err == nil {
		log("› ready")
		return nil
	}
	// Half a network helps nobody.
	v.Range, v.Here, v.Port, v.Key = "", "", 0, ""
	return errors.Join(core.Conflict(core.T("The network did not start. The log of the engine says why.", "Ağ başlamadı. Nedeni motorun günlüğünde yazıyor.")).With(err), endVPN(ctx), save("vpn", "panel", v), putDoor(ctx, v), e.lift(ctx))
}

// endVPN takes the network off the server, with its key.
func endVPN(ctx context.Context) error {
	if exists(vpnUnit) {
		_ = systemctl(ctx, "disable", "--now", VPNName+".service")
	}
	if up(VPNName) {
		_ = run(ctx, "ip", "link", "delete", "dev", VPNName)
	}
	if err := drop(vpnUnit, vpnKey, vpnConf); err != nil {
		return err
	}
	_ = systemctl(ctx, "reset-failed", VPNName+".service")
	return systemctl(ctx, "daemon-reload")
}

// EndVPN is for the day the panel is taken off this server.
func EndVPN(ctx context.Context) error {
	if !exists(statePath("vpn", "panel")) {
		return nil
	}
	v, err := savedVPN()
	if err != nil {
		return err
	}
	if v.Range != "" {
		err = endVPN(ctx)
	}
	return errors.Join(err, putDoor(ctx, core.VPN{}), os.RemoveAll(vpnDir), drop(statePath("vpn", "panel")))
}

func vpnService(v core.VPN) string {
	bits := v.Range[strings.Index(v.Range, "/"):]
	return `[Unit]
Description=` + brand.Name + ` VPN, the way to the panel
After=network.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-/sbin/ip link delete dev ` + VPNName + `
ExecStartPre=/usr/sbin/nft -f ` + vpnWall + `
ExecStart=/sbin/ip link add dev ` + VPNName + ` type wireguard
ExecStart=/usr/bin/wg setconf ` + VPNName + ` ` + vpnConf + `
ExecStart=/sbin/ip address add ` + v.Here + bits + ` dev ` + VPNName + `
ExecStart=/sbin/ip link set dev ` + VPNName + ` up
ExecStop=/sbin/ip link delete dev ` + VPNName + `

[Install]
WantedBy=multi-user.target
`
}

// VPNConf is what the kernel gets: every device may only use the one address it was given.
func VPNConf(v core.VPN, private string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nListenPort = %d\n", private, v.Port)
	for _, d := range v.Devices {
		fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\nAllowedIPs = %s/32\n", d.Key, d.At)
	}
	return b.String()
}

// tellVPN writes the list of devices down, and tells it to the kernel when the network runs. The others stay connected.
func tellVPN(ctx context.Context, v core.VPN) error {
	private, err := os.ReadFile(vpnKey)
	if err != nil {
		return err
	}
	if _, err := write(vpnConf, VPNConf(v, strings.TrimSpace(string(private))), 0o600); err != nil {
		return err
	}
	if !up(VPNName) {
		return nil
	}
	return run(ctx, "wg", "syncconf", VPNName, vpnConf)
}

// lookedIn notes when devices were there. The kernel forgets it at every restart.
func lookedIn(ctx context.Context, v *core.VPN) (news bool) {
	if len(v.Devices) == 0 || !up(VPNName) {
		return false
	}
	s, err := output(ctx, "wg", "show", VPNName, "latest-handshakes")
	if err != nil {
		return false
	}
	for l := range strings.Lines(s) {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		at, _ := strconv.ParseInt(f[1], 10, 64)
		for i := range v.Devices {
			if d := &v.Devices[i]; d.Key == f[0] && at > d.Seen {
				d.Seen, news = at, true
			}
		}
	}
	return news
}

func freeDevice(v core.VPN) string {
	p, err := netip.ParsePrefix(v.Range)
	if err != nil {
		return ""
	}
	// The last address belongs to everybody.
	for a := p.Addr().Next().Next(); p.Contains(a.Next()); a = a.Next() {
		if !slices.ContainsFunc(v.Devices, func(d core.Device) bool { return d.At == a.String() }) {
			return a.String()
		}
	}
	return ""
}

// freeRange finds addresses that nothing on this server uses. Networks at home are mostly 192.168.x and 10.0.x, those of
// Docker 172.x and 192.168.x, those of clusters 10.42, 10.43 and from 10.96 on.
func freeRange(taken []netip.Prefix, pick func(int) int) (netip.Prefix, bool) {
	for i := range 600 {
		at := [4]byte{10, byte(66 + pick(30)), byte(1 + pick(250)), 0}
		if i >= 300 { // a company has all of 10.x
			at = [4]byte{192, 168, byte(100 + pick(150)), 0}
		}
		p := netip.PrefixFrom(netip.AddrFrom4(at), 24)
		if !slices.ContainsFunc(taken, p.Overlaps) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}

var reNet = regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+(?:/[0-9]+)?`)

// takenNets are all networks the kernel knows a way to, also those of Docker and of other VPNs.
func takenNets(ctx context.Context) (out []netip.Prefix) {
	ways, _ := output(ctx, "ip", "-4", "route", "show", "table", "all")
	here, _ := output(ctx, "ip", "-4", "-o", "address", "show")
	return netsIn(ways + "\n" + here)
}

func netsIn(s string) (out []netip.Prefix) {
	for _, w := range reNet.FindAllString(s, -1) {
		if !strings.Contains(w, "/") {
			w += "/32"
		}
		if p, err := netip.ParsePrefix(w); err == nil && p.Bits() >= 8 { // wider ones lead into the internet
			out = append(out, p.Masked())
		}
	}
	return out
}

func freePort() int {
	for n := vpnFirst; n < vpnFirst+50; n++ {
		if c, err := net.ListenPacket("udp", ":"+strconv.Itoa(n)); err == nil {
			_ = c.Close()
			return n
		}
	}
	return vpnFirst
}

func up(face string) bool {
	_, err := os.Stat("/sys/class/net/" + face)
	return err == nil
}

// VPNs that were there before

// tailNets are the addresses Tailscale gives out. They are the same for everybody.
var tailNets = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}

// faces finds the networks other VPNs made on this server.
func faces(ctx context.Context) []Face {
	out := []Face{}
	all, _ := net.Interfaces()
	for _, i := range all {
		title, ok := faceTitle(i.Name)
		if !ok || i.Name == VPNName || core.Face(i.Name) != nil {
			continue
		}
		f := Face{Name: i.Name, Title: title, Nets: []string{}}
		addrs, _ := i.Addrs()
		var nets []string
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || p.Addr().IsLinkLocalUnicast() {
				continue
			}
			if f.At == "" || p.Addr().Is4() && strings.Contains(f.At, ":") {
				f.At = p.Addr().String()
			}
			if !p.IsSingleIP() {
				nets = append(nets, p.Masked().String())
			}
		}
		if f.At == "" {
			continue // a cable for a virtual machine, not a network
		}
		if title == "Tailscale" {
			nets = tailNets
		} else {
			for _, v := range []string{"-4", "-6"} {
				s, _ := output(ctx, "ip", v, "route", "show", "table", "all", "dev", i.Name)
				for l := range strings.Lines(s) {
					if w := strings.Fields(l); len(w) > 0 && strings.Contains(w[0], "/") {
						nets = append(nets, w[0])
					}
				}
			}
		}
		// What leads everywhere is a way out of this server, not a sign of who comes in.
		for _, n := range nets {
			if ok, err := core.VPNNets([]string{n}); err == nil {
				f.Nets = append(f.Nets, ok...)
			}
		}
		f.Nets, _ = core.VPNNets(f.Nets)
		out = append(out, f)
	}
	return out
}

func faceTitle(name string) (string, bool) {
	at := "/sys/class/net/" + name
	about, _ := os.ReadFile(at + "/uevent")
	kind, _ := os.ReadFile(at + "/type")
	guard := strings.Contains(string(about), "DEVTYPE=wireguard")
	if !guard && !exists(at+"/tun_flags") && strings.TrimSpace(string(kind)) != "512" {
		return "", false
	}
	switch {
	case strings.HasPrefix(name, "tailscale"):
		return "Tailscale", true
	case strings.HasPrefix(name, "zt"):
		return "ZeroTier", true
	case strings.HasPrefix(name, "wt"):
		return "NetBird", true
	case guard:
		return "WireGuard", true
	}
	return "VPN", true
}
