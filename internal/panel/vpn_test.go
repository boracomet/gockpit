package panel_test

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

var inVPN = netip.MustParseAddr("10.71.12.2")

func openDoor(t *testing.T) {
	t.Helper()
	here.Engine.VPN.Set(func(s *engine.VPNState) { s.Door, s.Trial, s.Until, s.Slit = "", "", 0, false })
	_, err := here.Panel.LookVPN(t.Context())
	do(t, err)
}

func TestCloseFromTheCommandLine(t *testing.T) {
	openDoor(t)
	defer openDoor(t)
	p, u := here.Panel, person(t, "yonetici")
	if err := p.CloseDoor(t.Context(), u, core.DoorAdmins, netip.Addr{}); err == nil || p.Door() != core.DoorOpen {
		t.Fatal("closed although nobody came through")
	}
	p.Came()
	do(t, p.CloseDoor(t.Context(), u, core.DoorAdmins, netip.Addr{}))
	if p.Door() != core.DoorAdmins {
		t.Error("it is still open")
	}
	if err := p.KeepDoor(t.Context(), u, netip.Addr{}); err == nil {
		t.Error("the command line cannot know that somebody still comes through")
	}
	if err := p.KeepDoor(t.Context(), u, netip.MustParseAddr("203.0.113.7")); err == nil {
		t.Error("confirmed from outside")
	}
	// What is known survives a restart: it lies in the settings, without anything secret.
	var kept core.VPN
	do(t, json.Unmarshal([]byte(p.Setting(t.Context(), "vpn")), &kept))
	if kept.At(time.Now().Unix()) != core.DoorAdmins {
		t.Errorf("%+v", kept)
	}
}

func TestOnlyPeopleCloseTheDoor(t *testing.T) {
	openDoor(t)
	p, u := here.Panel, *person(t, "yonetici")
	u.Via = "Claude"
	for name, err := range map[string]error{
		"close": p.CloseDoor(t.Context(), &u, core.DoorAll, inVPN), "open": p.OpenDoor(t.Context(), &u), "keep": p.KeepDoor(t.Context(), &u, inVPN), "drop": p.DropVPN(t.Context(), &u, inVPN),
		"own": p.OwnVPN(t.Context(), &u, "", nil, inVPN), "remove": p.RemoveDevice(t.Context(), &u, "MacBook", inVPN), "at": p.SetVPNAt(t.Context(), &u, "192.0.2.1"),
	} {
		if e := core.AsError(err); err == nil || e.Code != "by_hand" {
			t.Errorf("%s: a program may do it: %v", name, err)
		}
	}
}

// When everybody needs the VPN, programs of others keep a way to the addresses made for them, and only while they need it.
func TestSlit(t *testing.T) {
	openDoor(t)
	defer openDoor(t)
	p, u, ctx := here.Panel, person(t, "yonetici"), t.Context()
	last := func(op string) string {
		all := here.Engine.Calls(op)
		if len(all) == 0 {
			return ""
		}
		return string(all[len(all)-1].In)
	}
	_, err := p.DB.ExecContext(ctx, `UPDATE sites SET spec = json_remove(spec, '$.git')`)
	do(t, err)
	_, err = p.DB.ExecContext(ctx, `UPDATE servers SET token = '', token_until = 0`)
	do(t, err)
	if n := p.GitSites(ctx); n != 0 {
		t.Errorf("%d sites with a Git service that are not there", n)
	}
	do(t, p.CloseDoor(ctx, u, core.DoorAll, inVPN))
	do(t, p.KeepDoor(ctx, u, inVPN))
	if s := last("vpn.close"); !strings.Contains(s, `"slit":false`) {
		t.Errorf("a way for nobody: %s", s)
	}
	id, _, err := p.AddServer(ctx, u, "vpn-test")
	do(t, err)
	if !p.VPN().Slit {
		t.Error("a new server cannot join")
	}
	do(t, p.RemoveServer(ctx, u, id))
	letters, err := p.Letters(ctx, 5)
	do(t, err)
	found := false
	for _, l := range letters {
		found = found || strings.Contains(l.Subject, "VPN")
	}
	if !found {
		t.Error("the administrators were not told")
	}
}

func TestAddressForDevices(t *testing.T) {
	p, u, ctx := here.Panel, person(t, "yonetici"), t.Context()
	defer func() { do(t, p.SetVPNAt(ctx, u, "")) }()
	for in, want := range map[string]string{"192.0.2.9": "192.0.2.9", " VPN.Panel.example ": "vpn.panel.example", "2001:db8::1": "2001:db8::1"} {
		do(t, p.SetVPNAt(ctx, u, in))
		if got := p.VPNAt(ctx, "x"); got != want {
			t.Errorf("%s became %s", in, got)
		}
	}
	for _, bad := range []string{"a b", "x\nPostUp = rm", "192.0.2.9:51820", "fe80::1%eth0", "-"} {
		if err := p.SetVPNAt(ctx, u, bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	do(t, p.SetVPNAt(ctx, u, "2001:db8::1"))
	d, err := p.AddDevice(ctx, u, "six", "mac", "x")
	do(t, err)
	if !strings.Contains(d.File, "Endpoint = [2001:db8::1]:51820\n") {
		t.Error("the address is written wrongly")
	}
	do(t, p.RemoveDevice(ctx, u, "six", inVPN))
}
