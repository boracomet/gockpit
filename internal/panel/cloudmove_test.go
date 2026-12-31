package panel_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The names at Cloudflare and the tunnel move along with the account.
func TestMoveTakesCloudflareAlong(t *testing.T) {
	x := start(t)
	p, defne := x.Panel, x.who(`account = 'defne'`)
	_, err := p.DB.Exec(`UPDATE users SET limits = json_set(limits, '$.domains', 20) WHERE id = ?`, x.defne)
	do(t, err)
	do(t, p.LinkCloud(t.Context(), &defne, cftest.Token))
	made := map[string]int64{}
	for _, name := range []string{"duz.kahve.example", "tunel.kahve.example", "elle.kahve.example"} {
		if name == "elle.kahve.example" { // somebody wrote this one there by hand
			x.Cloud.Record("kahve.example", "A", name, server, true)
		}
		m, err := p.AddSite(t.Context(), x.boss, panel.NewSite{User: defne.ID, Domain: name, Kind: core.KindStatic})
		if x.end(m.Task, err).State != "done" {
			t.Fatal(name)
		}
		made[name] = m.ID
	}
	task, err := p.SetSiteCloud(t.Context(), &defne, made["tunel.kahve.example"], func(in *panel.CloudSwitches) error { in.Tunnel = true; return nil })
	if x.end(task, err).State != "done" {
		t.Fatal("no tunnel")
	}
	only, err := p.SetSiteCloud(t.Context(), &defne, made["duz.kahve.example"], func(in *panel.CloudSwitches) error { in.Only = true; return nil })
	if err != nil || only != 0 {
		t.Fatal(err)
	}
	tunnel := func() (id string) {
		x.Cloud.Look(func() {
			if len(x.Cloud.Tunnels) != 1 {
				t.Errorf("%d tunnels", len(x.Cloud.Tunnels))
			}
			for id = range x.Cloud.Tunnels {
			}
		})
		return id
	}
	old := tunnel()

	if done := x.end(p.Move(t.Context(), x.boss, x.defne, x.id)); done.State != "done" {
		t.Fatalf("%s %+v", done.Log, done.Error)
	}
	now := tunnel()
	if now == old {
		t.Error("the tunnel stayed on the old server")
	}
	for name, want := range map[string]string{
		"duz.kahve.example":   "A 198.51.100.20 orange",
		"tunel.kahve.example": "CNAME " + now + ".cfargotunnel.com orange",
		"elle.kahve.example":  "A " + server + " orange",
	} {
		if got := x.Cloud.Find(name); !slices.Equal(got, []string{want}) {
			t.Errorf("%s leads to %q, not to %q", name, got, want)
		}
	}
	if n := x.count(`SELECT count(*) FROM tunnels WHERE server <> ?`, x.id); n != 0 {
		t.Error("the panel still knows the old tunnel")
	}
	if all := x.Engine.Calls("tunnel.put"); !strings.Contains(string(all[len(all)-1].In), `"token":""`) {
		t.Error("the old server still has the key of a tunnel")
	}
	if all := x.other.Calls("tunnel.put"); len(all) == 0 || strings.Contains(string(all[len(all)-1].In), `"token":""`) {
		t.Error("the new server got no key")
	}
	if s := lastSites(x.Engine)["duz.kahve.example"]; !s.Sign || !s.OnlyCloud {
		t.Errorf("around the old server one gets past Cloudflare: %+v", s)
	}
	if s := lastSites(x.other)["duz.kahve.example"]; s.Sign || !s.OnlyCloud {
		t.Errorf("the site on the new server: %+v", s)
	}

	// From outside one sees only Cloudflare in front of a name, so the panel asks there where it leads.
	m, err := p.MoveOf(t.Context(), x.boss, x.defne)
	do(t, err)
	if names := p.StillOld(t.Context(), m); !slices.Contains(names, "elle.kahve.example") || slices.Contains(names, "duz.kahve.example") {
		t.Errorf("names that still lead to the old server: %q", names)
	}
}

// A site that comes back has its names at Cloudflare again.
func TestRestoreTellsCloudflare(t *testing.T) {
	x := start(t)
	p, defne := x.Panel, x.who(`account = 'defne'`)
	do(t, p.LinkCloud(t.Context(), &defne, cftest.Token))
	m, err := p.AddSite(t.Context(), &defne, panel.NewSite{Domain: "geri.kahve.example", Kind: core.KindStatic})
	if x.end(m.Task, err).State != "done" {
		t.Fatal("no site")
	}
	do(t, p.SetWatch(t.Context(), &defne, m.ID, func(w *panel.Watch) { w.Every, w.Path, w.Word = 5, "/ana", "Merhaba" }))
	v, err := p.VaultFor(t.Context(), &defne, defne.ID)
	do(t, err)
	before, err := p.Snaps(t.Context(), &defne, &v, 0)
	do(t, err)
	if done := x.end(p.MakeBackup(t.Context(), &defne, defne.ID, 0)); done.State != "done" {
		t.Fatalf("%s %+v", done.Log, done.Error)
	}
	snaps, err := p.Snaps(t.Context(), &defne, &v, 0)
	snaps = slices.DeleteFunc(snaps, func(s panel.Snap) bool {
		return slices.ContainsFunc(before, func(b panel.Snap) bool { return b.ID == s.ID })
	})
	if err != nil || len(snaps) == 0 {
		t.Fatal(err, len(snaps))
	}
	do(t, p.RemoveSite(t.Context(), &defne, m.ID, "geri.kahve.example", true, true))
	if got := x.Cloud.Find("geri.kahve.example"); len(got) != 0 {
		t.Fatalf("still there: %q", got)
	}
	_, err = p.DB.Exec(`UPDATE users SET over = 1 WHERE id = ?`, defne.ID)
	do(t, err)
	if done := x.end(p.Restore(t.Context(), &defne, v.ID, snaps[0].Place, snaps[0].ID, panel.Pick{Sites: []int64{m.ID}, Settings: true, Content: true})); done.State != "done" {
		t.Fatalf("%s %+v", done.Log, done.Error)
	}
	if got := x.Cloud.Find("geri.kahve.example"); !slices.Equal(got, []string{"A " + server + " orange"}) {
		t.Errorf("it leads to %q", got)
	}
	// The copy is from before the traffic was used up. The site waits for the next month all the same.
	if s := lastSites(x.Engine)["geri.kahve.example"]; !s.Suspended || !s.Over {
		t.Errorf("a backup opened the site: %+v", s)
	}
	if w, err := p.Watch(t.Context(), &defne, m.ID); err != nil || w.Every != 5 || w.Path != "/ana" || w.Word != "Merhaba" {
		t.Errorf("how it was watched is lost: %+v %v", w, err)
	}
}
