package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/wire"
)

func vpnCommands() []command {
	return []command{
		{"vpn", core.T("the panel behind a VPN: who needs it, and the devices", "panel VPN arkasında: kimlere gerekir ve cihazlar"), vpnShow},
		{"vpn make", core.T("make a VPN on this server; closes nothing yet", "bu sunucuda bir VPN kur; henüz hiçbir şeyi kapatmaz"), func(c *cmd) error { return c.done(c.Post(c, "/vpn/make", nil)) }},
		{"vpn add NAME [--for iphone|android|mac|windows|linux] [--at ADDRESS]", core.T("let a device in; shows its settings once", "bir cihazı içeri al; ayarlarını bir kez gösterir"), vpnAdd},
		{"vpn remove NAME", core.T("take a device out", "bir cihazı çıkar"), func(c *cmd) error {
			return c.done(c.Post(c, "/vpn/devices/remove", map[string]string{"name": strings.Join(c.args, " ")}))
		}},
		{"vpn own [NETWORK…] [--through INTERFACE] [--forget]", core.T("use a VPN you already have, such as Tailscale", "Tailscale gibi zaten kullandığınız bir VPN'i kullan"), vpnOwn},
		{"vpn on [--all]", core.T("close the panel to the outside for administrators, with --all for everybody", "paneli yöneticiler için dışarıya kapat, --all ile herkes için"), vpnOn},
		{"vpn off", core.T("open the panel to everyone again, also when nothing else works", "paneli yeniden herkese aç, başka hiçbir şey çalışmasa bile"), vpnOff},
		{"vpn drop --yes", core.T("remove the VPN with all its devices", "VPN'i bütün cihazlarıyla kaldır"), func(c *cmd) error { return c.done(c.Post(c, "/vpn/drop", nil)) }},
	}
}

type vpnView struct {
	engine.VPNState
	Now   string `json:"now"`
	Left  int64  `json:"left"`
	Inner string `json:"inner"`
	At    string `json:"at"`
}

func doorWords(door string) string {
	switch door {
	case core.DoorAdmins:
		return "● " + tr("administrators need the VPN", "yöneticilere VPN gerekir")
	case core.DoorAll:
		return "● " + tr("everybody needs the VPN", "herkese VPN gerekir")
	}
	return "○ " + tr("open from everywhere", "her yerden açık")
}

func vpnShow(c *cmd) error {
	if len(c.args) > 0 {
		return errors.New(tr("There is no command ", "Böyle bir komut yok: ") + "vpn " + strings.Join(c.args, " ") + ". " + brand.Bin + " help")
	}
	var v vpnView
	if err := c.Get(c, "/vpn", &v); err != nil {
		return err
	}
	rows := [][]string{{"panel", doorWords(v.Now)}}
	if v.Left > 0 {
		rows = append(rows, []string{"▲", fmt.Sprintf(tr("on trial for %d more seconds, press Keep at %s/vpn", "%d saniye daha denemede, %s/vpn adresinde “Kalsın” düğmesine basın"), v.Left, v.Inner)})
	}
	if v.Range != "" {
		rows = append(rows, []string{"VPN", map[bool]string{true: "● ", false: "▲ "}[v.State == "active"] + v.State + ", UDP " + fmt.Sprint(v.Port) + ", " + v.Inner})
	}
	for _, d := range v.Devices {
		seen := tr("never came through", "henüz hiç girmedi")
		if d.Seen > 0 {
			seen = tr("last seen ", "son görülme ") + when(d.Seen)
		}
		rows = append(rows, []string{tr("device", "cihaz"), d.Name + ", " + d.Kind + ", " + d.At + ", " + seen})
	}
	if v.Face != "" {
		rows = append(rows, []string{tr("through", "üzerinden"), v.Face})
	}
	for _, n := range v.Nets {
		rows = append(rows, []string{tr("counts, too", "bu da sayılır"), n})
	}
	return c.show(v, nil, rows)
}

func vpnAdd(c *cmd) error {
	kind := c.get("for")
	if kind == "" {
		kind = "linux"
	}
	if c.on("at") {
		if _, err := c.Post(c, "/vpn/at", map[string]string{"at": c.get("at")}); err != nil {
			return err
		}
	}
	d, err := c.Post(c, "/vpn/devices", map[string]string{"name": strings.Join(c.args, " "), "kind": kind})
	if err != nil {
		return err
	}
	var data struct{ File string }
	if err := json.Unmarshal(d.Data, &data); err != nil {
		return err
	}
	if c.on("json") {
		fmt.Println(string(d.Data))
		return nil
	}
	fmt.Println("● " + d.Message)
	for _, s := range d.Show {
		if s.Name != "" {
			fmt.Println("\n  " + s.Name)
		}
		if s.Image != "" {
			code, err := auth.QRText(data.File)
			if err != nil {
				return err
			}
			fmt.Print("\n" + code)
		}
		if s.Value != "" {
			fmt.Println("\n" + s.Value)
		}
		if s.Link != "" {
			fmt.Println("  " + s.Link)
		}
	}
	return nil
}

func vpnOwn(c *cmd) error {
	var nets []string
	for _, a := range c.args {
		nets = append(nets, names(a)...)
	}
	if len(nets) > 0 || c.on("through") || c.on("forget") {
		if c.on("forget") {
			nets = nil
		}
		return c.done(c.Post(c, "/vpn/own", map[string]any{"face": c.get("through"), "nets": nets}))
	}
	var v vpnView
	if err := c.Get(c, "/vpn", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, f := range v.Faces {
		rows = append(rows, []string{f.Name, f.Title, f.At, strings.Join(f.Nets, " ")})
	}
	return c.show(v.Faces, []string{"--through", "VPN", tr("address here", "buradaki adresi"), tr("networks", "ağlar")}, rows)
}

func vpnOn(c *cmd) error {
	door := core.DoorAdmins
	if c.on("all") {
		door = core.DoorAll
	}
	d, err := c.Post(c, "/vpn/close", map[string]string{"door": door})
	if err := c.done(d, err); err != nil {
		return err
	}
	var v vpnView
	if err := c.Get(c, "/vpn", &v); err != nil {
		return err
	}
	if c.on("json") {
		return nil
	}
	fmt.Println("  " + tr("Press Keep here, over the VPN: ", "“Kalsın” düğmesine VPN üzerinden burada basın: ") + v.Inner + "/vpn")
	fmt.Println("  " + tr("In an emergency: ", "Acil durumda: ") + brand.Bin + " vpn off")
	if !terminal() {
		return nil
	}
	for v.Trial != "" {
		select {
		case <-c.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
		v = vpnView{}
		if err := c.Get(c, "/vpn", &v); err != nil {
			return err
		}
	}
	if v.Now == door {
		fmt.Println("● " + tr("It stays closed.", "Kapalı kalıyor."))
		return nil
	}
	return say("Nobody pressed Keep, so the panel is open again as before.", "Kimse “Kalsın” düğmesine basmadı; panel yeniden eskisi gibi açık.")
}

// vpnOff is the way out of every trouble, so it does not need the panel: the engine opens the door by itself.
func vpnOff(c *cmd) error {
	d, err := c.Post(c, "/vpn/open", nil)
	if err == nil {
		return c.done(d, nil)
	}
	if os.Geteuid() != 0 && errors.Is(err, api.ErrAway) {
		return say("Run this as root.", "Bunu root olarak çalıştırın.")
	}
	ctx, stop := context.WithTimeout(c, 30*time.Second)
	defer stop()
	if direct := wire.Local(engine.Socket).Call(ctx, "vpn.open", struct{}{}, nil, nil); direct != nil {
		return errors.Join(err, direct)
	}
	fmt.Println("● " + tr("The panel opens from everywhere again. It does not answer itself at the moment: ", "Panel yeniden her yerden açılır. Şu anda kendisi yanıt vermiyor: ") + "systemctl restart " + brand.Bin)
	return nil
}
