package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// The panel behind a VPN. The engine keeps the network and the door. Here is who may change them, and in which order, so
// that nobody locks themselves out: first somebody has to come through, only then the outside is closed.

type outsideKey struct{}

// FromOutside marks what comes from outside while the door is closed. Only the web server knows where a request came from.
func FromOutside(ctx context.Context) context.Context {
	return context.WithValue(ctx, outsideKey{}, true)
}

func Outside(ctx context.Context) bool { return ctx.Value(outsideKey{}) != nil }

var (
	ErrOutside  = &core.Error{Status: 403, Code: "vpn", Msg: core.T("This part of the panel only opens over the VPN.", "Panelin bu bölümü yalnızca VPN üzerinden açılır.")}
	errProgram  = &core.Error{Status: 403, Code: "by_hand", Msg: core.T("A program cannot change this. Do it yourself in the panel.", "Bunu bir program değiştiremez. Panelde kendiniz yapın.")}
	errUsing    = core.Conflict(core.T("You are here through exactly this. Open the panel to everyone first, or do it from another device.", "Şu anda tam da bununla buradasınız. Önce paneli herkese açın ya da bunu başka bir cihazdan yapın."))
	errWrongOut = &core.Error{Status: 401, Code: "wrong_login", Field: "password", Msg: core.T("The e-mail address or the password is not right. Administrators sign in over the VPN only.", "E-posta adresi ya da parola yanlış. Yöneticiler yalnızca VPN üzerinden giriş yapar.")}
)

// wrongLogin says the same to everybody, so that nobody learns who is an administrator or whether a password was right.
func wrongLogin(ctx context.Context) error {
	if Outside(ctx) {
		return errWrongOut
	}
	return errWrong
}

// behind adds the same words to the answer of the other ways to sign in, for everybody as well.
func behind(ctx context.Context, err error) error {
	e := core.AsError(err)
	if !Outside(ctx) || e.Status != errWrong.Status {
		return err
	}
	out := *e
	out.Msg = core.T(e.Msg.EN+" Administrators sign in over the VPN only.", e.Msg.TR+" Yöneticiler yalnızca VPN üzerinden giriş yapar.")
	return &out
}

// VPN is what the panel knows without asking.
func (p *Panel) VPN() *core.VPN {
	if v := p.vpn.Load(); v != nil {
		return v
	}
	return &core.VPN{}
}

// Door tells who needs the VPN at this moment.
func (p *Panel) Door() string { return p.VPN().At(p.now()) }

// recallVPN brings back what was known before a restart. Until the engine answers, a closed door stays closed.
func (p *Panel) recallVPN(ctx context.Context) {
	var v core.VPN
	if raw := p.Setting(ctx, "vpn"); raw != "" && json.Unmarshal([]byte(raw), &v) == nil {
		p.vpn.Store(&v)
	}
}

// LookVPN asks the engine how things stand.
func (p *Panel) LookVPN(ctx context.Context) (s engine.VPNState, err error) {
	e, err := p.Engine(ctx, 1)
	if err != nil {
		return s, err
	}
	if err := e.Call(ctx, "vpn.get", struct{}{}, &s, nil); err != nil {
		return s, err
	}
	p.vpn.Store(&s.VPN)
	raw, err := json.Marshal(s.VPN)
	if err == nil && string(raw) != p.Setting(ctx, "vpn") {
		err = p.SetSetting(ctx, "vpn", string(raw))
	}
	return s, err
}

func (p *Panel) firstLook(ctx context.Context) {
	for range 20 {
		if _, err := p.LookVPN(ctx); err == nil || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// vpnDo changes something. What the panel knows is new afterwards, also when only half of it worked.
func (p *Panel) vpnDo(ctx context.Context, op string, in, out any, log func(string)) error {
	e, err := p.Engine(ctx, 1)
	if err != nil {
		return err
	}
	err = e.Call(ctx, op, in, out, log)
	if _, look := p.LookVPN(context.WithoutCancel(ctx)); err == nil {
		err = look
	}
	return err
}

// mayVPN keeps everybody else away from the door, programs with an app password too.
func mayVPN(u *User) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	if u.Mate != nil {
		return errTeam
	}
	if u.Via != "" {
		return errProgram
	}
	return nil
}

func (p *Panel) MakeVPN(ctx context.Context, u *User) (int64, error) {
	if err := mayVPN(u); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "vpn.make", "")
	return p.Start(ctx, u, core.T("Make a VPN for the panel", "Panel için VPN kuruluyor"), "/vpn", func(ctx context.Context, log func(string)) error {
		return p.vpnDo(ctx, "vpn.make", struct{}{}, nil, log)
	})
}

// DropVPN takes the network away. from is where the person comes from, nothing for the command line.
func (p *Panel) DropVPN(ctx context.Context, u *User, from netip.Addr) error {
	if err := mayVPN(u); err != nil {
		return err
	}
	if v := p.VPN(); p.Door() != core.DoorOpen && from.IsValid() && v.Holds(from) && !v.Known(from) {
		return errUsing
	}
	p.Audit(ctx, u, "vpn.drop", "")
	return p.vpnDo(ctx, "vpn.drop", struct{}{}, nil, nil)
}

// NewDevice is all a device needs. It is shown once and kept nowhere.
type NewDevice struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	File string `json:"file"`
	QR   string `json:"qr"`
}

// AddDevice makes the keys here and gives only the public one to the engine. host is the address the person sees the panel at.
func (p *Panel) AddDevice(ctx context.Context, u *User, name, kind, host string) (d NewDevice, err error) {
	if err := mayVPN(u); err != nil {
		return d, err
	}
	if d.Name, err = core.DeviceName(name); err != nil {
		return d, err
	}
	private, public, err := core.NewVPNKey()
	if err != nil {
		return d, err
	}
	d.Kind = kind
	var at string
	if err := p.vpnDo(ctx, "vpn.add", core.Device{Name: d.Name, Kind: kind, Key: public}, &at, nil); err != nil {
		return d, err
	}
	p.Audit(ctx, u, "vpn.device", d.Name)
	v := p.VPN()
	d.File = fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/32\n\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s/32\nPersistentKeepalive = 25\n",
		private, at, v.Key, net.JoinHostPort(p.VPNAt(ctx, host), strconv.Itoa(v.Port)), v.Here)
	d.QR, err = auth.QRDataURI(d.File)
	return d, err
}

// VPNAt is where devices look for this server. A number is surer than a name: a name may lead to Cloudflare, which does not
// pass this kind of traffic on.
func (p *Panel) VPNAt(ctx context.Context, host string) string {
	if at := p.Setting(ctx, "vpn_at"); at != "" {
		return at
	}
	var i engine.Info
	if e, err := p.Engine(ctx, 1); err == nil {
		_ = e.Call(ctx, "sys.info", struct{}{}, &i, nil)
	}
	public := func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.IsGlobalUnicast() && !a.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(a)
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	for _, a := range append(slices.Clone(i.IPs), strings.Trim(host, "[]")) {
		if public(a) {
			return a
		}
	}
	home, _, _ := net.SplitHostPort(p.Home(ctx))
	return home
}

// SetVPNAt is for servers behind a router, which do not know their own address. "" finds it out again.
func (p *Panel) SetVPNAt(ctx context.Context, u *User, at string) (err error) {
	if err := mayVPN(u); err != nil {
		return err
	}
	if at = strings.TrimSpace(at); at != "" {
		if a, bad := netip.ParseAddr(at); bad == nil && a.Zone() == "" {
			at = a.Unmap().String()
		} else if at, err = core.Domain("at", at); err != nil {
			return err
		}
	}
	p.Audit(ctx, u, "settings", "vpn "+at)
	return p.SetSetting(ctx, "vpn_at", at)
}

func (p *Panel) RemoveDevice(ctx context.Context, u *User, name string, from netip.Addr) error {
	if err := mayVPN(u); err != nil {
		return err
	}
	if p.Door() != core.DoorOpen && from.IsValid() && slices.ContainsFunc(p.VPN().Devices, func(d core.Device) bool { return strings.EqualFold(d.Name, name) && d.At == from.String() }) {
		return errUsing
	}
	p.Audit(ctx, u, "vpn.device_remove", name)
	return p.vpnDo(ctx, "vpn.remove", map[string]string{"name": name}, nil, nil)
}

// OwnVPN names a VPN that was there before: its network on this server, or the addresses people have in it. Both empty
// forgets it.
func (p *Panel) OwnVPN(ctx context.Context, u *User, face string, nets []string, from netip.Addr) error {
	if err := mayVPN(u); err != nil {
		return err
	}
	if p.Door() != core.DoorOpen && from.IsValid() && p.VPN().Known(from) {
		return errUsing
	}
	p.Audit(ctx, u, "vpn.own", strings.TrimSpace(face+" "+strings.Join(nets, " ")))
	return p.vpnDo(ctx, "vpn.own", map[string]any{"face": face, "nets": nets}, nil, nil)
}

// Came remembers that an administrator came through. The command line needs to know it before it closes the outside.
func (p *Panel) Came() { p.came.Store(p.now()) }

// InnerURL is the address of the panel for people in the VPN.
func (p *Panel) InnerURL(ctx context.Context) string {
	if in := p.VPN().Inner(); in != "" {
		return "https://" + net.JoinHostPort(in, strconv.Itoa(p.Port))
	}
	return "https://" + p.Home(ctx)
}

// CloseDoor closes the panel to the outside, for a minute at first.
func (p *Panel) CloseDoor(ctx context.Context, u *User, door string, from netip.Addr) error {
	if err := mayVPN(u); err != nil {
		return err
	}
	v := p.VPN()
	if from.IsValid() && !v.Holds(from) {
		return core.Conflict(core.Tf("You are still coming from outside, from %s. Turn on the VPN, open %s/vpn and close the outside there.", "Hâlâ dışarıdan, %s adresinden geliyorsunuz. VPN'i açın, %s/vpn adresine gidin ve dışarıyı oradan kapatın.", from, p.InnerURL(ctx)))
	}
	if !from.IsValid() && v.Way() && p.now()-p.came.Load() > 600 {
		return core.Conflict(core.Tf("Nobody came through the VPN in the last ten minutes. Open %s/vpn over the VPN first, then try again.", "Son on dakikada VPN üzerinden gelen olmadı. Önce VPN üzerinden %s/vpn adresini açın, sonra yeniden deneyin.", p.InnerURL(ctx)))
	}
	p.Audit(ctx, u, "vpn.close", door)
	return p.vpnDo(ctx, "vpn.close", map[string]any{"door": door, "slit": p.strangersNeedUs(ctx)}, nil, nil)
}

// KeepDoor is the word that has to come through the VPN within the minute.
func (p *Panel) KeepDoor(ctx context.Context, u *User, from netip.Addr) error {
	if err := mayVPN(u); err != nil {
		return err
	}
	if !p.VPN().Holds(from) {
		return core.Conflict(core.Tf("This has to come through the VPN. Open %s/vpn there and press Keep.", "Bunun VPN üzerinden gelmesi gerekir. %s/vpn adresini oradan açın ve “Kalsın” düğmesine basın.", p.InnerURL(ctx)))
	}
	if err := p.vpnDo(ctx, "vpn.keep", struct{}{}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "vpn.keep", p.Door())
	who := core.T("Administrators open the panel only over the VPN now. Everybody else signs in as before.", "Yöneticiler paneli artık yalnızca VPN üzerinden açar. Diğer herkes eskisi gibi giriş yapar.")
	if p.Door() == core.DoorAll {
		who = core.T("Everybody opens the panel only over the VPN now.", "Paneli artık herkes yalnızca VPN üzerinden açar.")
	}
	p.tellAdmins(ctx, Letter{Must: true, Subject: core.T("The panel is behind the VPN now", "Panel artık VPN arkasında"), Path: "/vpn", Button: core.T("Open the panel", "Paneli aç"), Lines: []core.Text{
		who,
		core.Tf("Its address in the VPN: %s. If you have no device for it yet, ask %s.", "VPN içindeki adresi: %s. Bunun için henüz bir cihazınız yoksa %s ile görüşün.", p.InnerURL(ctx), u.Email),
		core.Tf("In an emergency, root opens the panel to everyone again on the server: %s vpn off", "Acil durumda sunucudaki root, paneli yeniden herkese açar: %s vpn off", brand.Bin),
	}})
	return nil
}

func (p *Panel) OpenDoor(ctx context.Context, u *User) error {
	if err := mayVPN(u); err != nil {
		return err
	}
	p.Audit(ctx, u, "vpn.open", "")
	return p.vpnDo(ctx, "vpn.open", struct{}{}, nil, nil)
}

// strangersNeedUs says whether programs outside have an address here that they must reach: Git services that tell about new
// code, and a new server that is about to join.
func (p *Panel) strangersNeedUs(ctx context.Context) (yes bool) {
	if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE COALESCE(json_extract(spec, '$.git.url'), '') <> '') OR EXISTS (SELECT 1 FROM servers WHERE token <> '' AND token_until > ?)`, p.now()).Scan(&yes); err != nil {
		slog.Error("not known who needs the panel from outside", "err", err)
		return true
	}
	return yes
}

// GitSites counts the sites whose Git service calls the panel.
func (p *Panel) GitSites(ctx context.Context) (n int) {
	_ = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM sites WHERE COALESCE(json_extract(spec, '$.git.url'), '') <> ''`).Scan(&n)
	return n
}

// tendDoor leaves a slit for those programs while they need it. Whoever else comes through it is sent away by the panel.
func (p *Panel) tendDoor(ctx context.Context) {
	v := p.VPN()
	if p.Door() != core.DoorAll {
		return
	}
	if want := p.strangersNeedUs(ctx); want != v.Slit {
		if err := p.vpnDo(ctx, "vpn.slit", map[string]bool{"open": want}, nil, nil); err != nil {
			slog.Error("the way for programs from outside was not changed", "err", err)
		}
	}
}

func (p *Panel) watchVPN(ctx context.Context) {
	if v := p.VPN(); !v.Way() && v.Range == "" {
		return
	}
	p.tendDoor(ctx)
	s, err := p.LookVPN(ctx)
	if err != nil || s.Range == "" || s.State != "failed" && s.State != "inactive" {
		return
	}
	l := Letter{Must: true, Mark: "vpn:" + p.day(), Subject: core.T("The VPN for the panel does not run", "Panelin VPN'i çalışmıyor"), Path: "/vpn", Button: core.T("Look at it", "Bak"), Lines: []core.Text{
		core.T("It did not start, so devices cannot reach the panel through it. The websites are not affected.", "Başlamadı; bu yüzden cihazlar panele onun üzerinden ulaşamıyor. Web siteleri bundan etkilenmez."),
	}}
	if p.Door() != core.DoorOpen {
		l.Lines = append(l.Lines, core.Tf("The panel is closed to the outside. As root on the server, over SSH, this opens it to everyone again: %s vpn off", "Panel dışarıya kapalı. Sunucuda root olarak SSH üzerinden şu komut onu yeniden herkese açar: %s vpn off", brand.Bin))
	}
	server, _ := p.Server(ctx, 1)
	p.warnAdmins(ctx, "service", server.Name, l)
}

// innerHome is the address letters and messages lead to when their reader needs the VPN, "" when they do not.
func (p *Panel) innerHome(boss bool) string {
	in := p.VPN().Inner()
	if d := p.Door(); in == "" || d == core.DoorOpen || d == core.DoorAdmins && !boss {
		return ""
	}
	return net.JoinHostPort(in, strconv.Itoa(p.Port))
}
