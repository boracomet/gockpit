package stand

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// VPN stands in for the way to the panel. It remembers what it is told, so that a door can be closed and opened here too.
type VPN struct {
	mu sync.Mutex
	engine.VPNState
}

func (v *VPN) Set(f func(s *engine.VPNState)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	f(&v.VPNState)
}

func (e *Engine) vpn() {
	now := time.Now().Unix()
	const key = "sampleSampleSampleSampleSampleSampleSample0="
	v := &VPN{VPNState: engine.VPNState{State: "active", Faces: []engine.Face{{Name: "tailscale0", Title: "Tailscale", At: "100.101.102.103", Nets: []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}}},
		VPN: core.VPN{Range: "10.71.12.0/24", Here: "10.71.12.1", Port: 51820, Key: key, Nets: []string{}, Devices: []core.Device{
			{Name: "Bora iPhone", Kind: "iphone", Key: "a" + key[1:], At: "10.71.12.2", Added: now - 9e5, Seen: now - 240}, {Name: "MacBook", Kind: "mac", Key: "b" + key[1:], At: "10.71.12.3", Added: now - 9e5, Seen: now - 7200}, {Name: "Ofis", Kind: "windows", Key: "c" + key[1:], At: "10.71.12.4", Added: now - 600}}}}}
	e.VPN = v
	on := func(op string, f func(in json.RawMessage) (any, error)) {
		e.On(op, func(in json.RawMessage) (out any, err error) {
			v.Set(func(*engine.VPNState) { out, err = f(in) })
			return out, err
		})
	}
	on("vpn.get", func(json.RawMessage) (any, error) {
		if v.Trial != "" && time.Now().Unix() >= v.Until {
			v.Trial, v.Until = "", 0
		}
		return json.RawMessage(must(json.Marshal(v.VPNState))), nil
	})
	on("vpn.make", func(json.RawMessage) (any, error) {
		v.Range, v.Here, v.Port, v.Key, v.State = "10.71.12.0/24", "10.71.12.1", 51820, key, "active"
		return nil, nil
	})
	on("vpn.drop", func(json.RawMessage) (any, error) {
		v.Range, v.Here, v.Port, v.Key, v.State, v.Devices = "", "", 0, "", "", []core.Device{}
		return nil, nil
	})
	on("vpn.add", func(in json.RawMessage) (any, error) {
		var d core.Device
		if err := json.Unmarshal(in, &d); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(v.Devices, func(x core.Device) bool { return x.Name == d.Name }) {
			return nil, core.Bad("name", core.T("A device has this name already.", "Bu adda bir cihaz zaten var."))
		}
		if !slices.Contains(core.DeviceKinds, d.Kind) || !core.VPNKey(d.Key) {
			return nil, core.Bad("kind", core.T("Choose one from the list.", "Listeden birini seçin."))
		}
		d.At, d.Added = "10.71.12."+strconv.Itoa(len(v.Devices)+2), time.Now().Unix()
		v.Devices = append(v.Devices, d)
		return d.At, nil
	})
	on("vpn.remove", func(in json.RawMessage) (any, error) {
		var d struct{ Name string }
		_ = json.Unmarshal(in, &d)
		n := len(v.Devices)
		if v.Devices = slices.DeleteFunc(v.Devices, func(x core.Device) bool { return x.Name == d.Name }); len(v.Devices) == n {
			return nil, core.ErrNotFound
		}
		return nil, nil
	})
	on("vpn.own", func(in json.RawMessage) (_ any, err error) {
		var d struct {
			Face string
			Nets []string
		}
		_ = json.Unmarshal(in, &d)
		if d.Nets, err = core.VPNNets(d.Nets); err != nil {
			return nil, err
		}
		v.Face, v.FaceAt, v.Nets = d.Face, "", d.Nets
		for _, f := range v.Faces {
			if f.Name == d.Face {
				v.FaceAt = f.At
				if len(v.Nets) == 0 {
					v.Nets = f.Nets
				}
			}
		}
		return nil, nil
	})
	on("vpn.close", func(in json.RawMessage) (any, error) {
		var d struct {
			Door string
			Slit bool
		}
		_ = json.Unmarshal(in, &d)
		if d.Door != core.DoorAdmins && d.Door != core.DoorAll {
			return nil, core.Bad("door", core.T("Say who needs the VPN.", "VPN'in kimlere gerektiğini seçin."))
		}
		v.Trial, v.Until, v.Slit = d.Door, time.Now().Unix()+60, d.Slit
		return map[string]any{"trial": 60}, nil
	})
	on("vpn.keep", func(json.RawMessage) (any, error) {
		if v.Trial == "" || time.Now().Unix() >= v.Until {
			return nil, core.Conflict(core.T("The minute is over, so the panel is open again as before. Try again.", "Bir dakika doldu, panel yeniden eskisi gibi açık. Yeniden deneyin."))
		}
		v.Door, v.Trial, v.Until = v.Trial, "", 0
		return nil, nil
	})
	on("vpn.open", func(json.RawMessage) (any, error) {
		v.Door, v.Trial, v.Until, v.Slit = "", "", 0, false
		return nil, nil
	})
	on("vpn.slit", func(in json.RawMessage) (any, error) {
		var d struct{ Open bool }
		_ = json.Unmarshal(in, &d)
		v.Slit = d.Open
		return nil, nil
	})
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(fmt.Sprint("the sample cannot be written: ", err))
	}
	return b
}
