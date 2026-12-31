package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// door is the panel behind a VPN: who needs it, and the devices that come through.
func door(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		engine.VPNState
		Now   string `json:"now"`
		Left  int64  `json:"left"`
		Inner string `json:"inner"`
	}
	if err := c.Get(ctx, "/vpn", &v); err != nil {
		return nil, nil, nil, err
	}
	now := map[string]core.Text{core.DoorOpen: core.T("○ open from everywhere", "○ her yerden açık"), core.DoorAdmins: core.T("● administrators need the VPN", "● yöneticilere VPN gerekir"), core.DoorAll: core.T("● everybody needs the VPN", "● herkese VPN gerekir")}[v.Now]
	rows := []row{{cells: []string{"Panel", now.In(l), ""}}}
	if v.Left > 0 {
		rows[0].cells[2] = fmt.Sprintf(core.T("%d s left, press Keep in the browser", "%d sn kaldı, tarayıcıda “Kalsın” deyin").In(l), v.Left)
		rows[0].note = v.Inner + "/vpn"
	}
	if v.Range != "" {
		rows = append(rows, row{cells: []string{"VPN", v.Inner, fmt.Sprintf("UDP %d", v.Port)}, bad: v.State != "active"})
	}
	for _, d := range v.Devices {
		seen := core.T("never came through", "henüz hiç girmedi").In(l)
		if d.Seen > 0 {
			seen = when(d.Seen)
		}
		rows = append(rows, row{cells: []string{d.Name, d.Kind + " " + d.At, seen}, acts: []action{
			{title: core.T("Remove…", "Çıkar…"), ask: core.Tf("%s cannot come through any more.", "%s artık içeri giremez.", d.Name), do: post(c, "/vpn/devices/remove", map[string]string{"name": d.Name})},
		}})
	}
	for _, n := range v.Nets {
		rows = append(rows, row{cells: []string{n, v.Face, core.T("counts, too", "bu da sayılır").In(l)}})
	}
	var acts []action
	if v.Range == "" {
		acts = append(acts, action{title: core.T("Make a VPN", "VPN kur"), do: post(c, "/vpn/make", nil)})
	} else {
		kinds := []option{}
		for _, k := range core.DeviceKinds {
			kinds = append(kinds, option{k, map[string]string{"iphone": "iPhone", "android": "Android", "mac": "Mac", "windows": "Windows", "linux": "Linux"}[k]})
		}
		acts = append(acts, action{title: core.T("Add a device", "Cihaz ekle"), fields: []field{{key: "name", label: core.T("Name", "Ad")}, {key: "kind", label: core.T("What is it?", "Bu nedir?"), options: kinds}}, do: func(ctx context.Context, in map[string]string) (api.Done, error) {
			return c.Post(ctx, "/vpn/devices", in)
		}})
	}
	faces := []option{{"", core.T("none, only addresses", "yok, yalnızca adresler").In(l)}}
	for _, f := range v.Faces {
		faces = append(faces, option{f.Name, f.Title + " " + f.Name})
	}
	acts = append(acts, action{title: core.T("Use a VPN you have", "Olan bir VPN'i kullan"), fields: []field{{key: "face", label: core.T("Network", "Ağ"), value: v.Face, options: faces}, {key: "nets", label: core.T("Addresses", "Adresler"), value: strings.Join(v.Nets, " ")}}, do: func(ctx context.Context, in map[string]string) (api.Done, error) {
		return c.Post(ctx, "/vpn/own", map[string]any{"face": in["face"], "nets": words(in["nets"])})
	}})
	if v.Now == core.DoorOpen {
		acts = append(acts, action{title: core.T("Close the outside", "Dışarıyı kapat"), fields: []field{{key: "door", label: core.T("Who needs the VPN?", "VPN kimlere gereksin?"), hint: core.Tf("In an emergency, as root: %s vpn off", "Acil durumda root olarak: %s vpn off", brand.Bin), value: core.DoorAdmins, options: []option{{core.DoorAdmins, core.T("only administrators", "yalnızca yöneticiler").In(l)}, {core.DoorAll, core.T("everybody", "herkes").In(l)}}}}, do: func(ctx context.Context, in map[string]string) (api.Done, error) {
			return c.Post(ctx, "/vpn/close", in)
		}})
	} else {
		acts = append(acts, action{title: core.T("Open to everyone", "Herkese aç"), ask: core.T("The panel opens from everywhere again.", "Panel yeniden her yerden açılır."), do: post(c, "/vpn/open", nil)})
	}
	if v.Range != "" {
		acts = append(acts, action{title: core.T("Remove the VPN…", "VPN'i kaldır…"), ask: core.T("The VPN goes, with all its devices.", "VPN bütün cihazlarıyla kaldırılır."), do: post(c, "/vpn/drop", nil)})
	}
	rows[0].acts = acts
	return nil, rows, acts, nil
}
