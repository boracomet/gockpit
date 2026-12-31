package panel_test

import (
	"slices"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// The traffic of a month: it is counted once, pauses the websites at the limit, and lets them go when there is room again.
func TestTraffic(t *testing.T) {
	ctx, p := t.Context(), here.Panel
	root, err := p.Root(ctx)
	do(t, err)
	plan := panel.Plan{Role: panel.Customer, Name: "Az trafik", Limits: core.Limits{Domains: 5, Disk: -1, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1, Traffic: 100, Databases: 1, Mailboxes: 1, FTP: 1, Cron: 1, Backups: 1}}
	plan.ID, err = p.SavePlan(ctx, root, plan)
	do(t, err)
	x, err := p.AddPerson(ctx, root, panel.NewPerson{Role: panel.Customer, Email: "trafik@az.example", Name: "Trafik", Account: "trafik", Password: "Sincap-Ucak-Bulut-26", Plan: plan.ID, Locale: "tr"})
	do(t, err)
	me := person(t, "trafik")
	made, err := p.AddSite(ctx, me, panel.NewSite{Domain: "az.example", Kind: core.KindStatic})
	do(t, err)
	_, err = wait(t, root, made.Task)
	do(t, err)

	today := time.Now().Format(time.DateOnly)
	month := today[:7]
	old := time.Now().AddDate(0, 0, -time.Now().Day()).Format(time.DateOnly) // the last day of the month before
	say := func(mb int64) {
		here.Engine.Say("site.traffic", []engine.Traffic{{Site: made.ID, Day: today, Hits: mb * 10, Bytes: mb << 20}, {Site: made.ID, Day: old, Hits: 5, Bytes: 900 << 20}, {Site: 99999, Day: today, Hits: 1, Bytes: 1 << 50}, {Site: made.ID, Day: "x", Hits: 1, Bytes: 1 << 50}})
		p.Measure(ctx)
	}
	defer here.Engine.Say("site.traffic", []engine.Traffic{})
	// state waits for the work in the background and says whether the site is paused.
	state := func(what string, want bool) {
		t.Helper()
		if u := person(t, "trafik"); u.Over != want || u.Suspended {
			t.Fatalf("%s: over %v, suspended %v", what, u.Over, u.Suspended)
		}
		for range 100 {
			s, err := p.Site(ctx, root, made.ID)
			do(t, err)
			if s.Suspended == want && s.Over == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: the site is not %v", what, want)
	}
	letters := func() (out []string) {
		all, err := p.Letters(ctx, 200)
		do(t, err)
		for _, l := range all {
			if l.To == x.Email {
				out = append(out, l.Subject)
			}
		}
		return out
	}

	say(40)
	say(40)
	state("40 of 100 MB", false)
	use, err := p.Traffic(ctx, me)
	do(t, err)
	if len(use.Months) != 2 || use.Months[0] != (panel.Month{Month: month, Hits: 400, Bytes: 40 << 20}) || use.Months[1].Bytes != 900<<20 || len(use.Sites) != 1 || use.Sites[0].Domain != "az.example" {
		t.Errorf("%+v", use)
	}
	say(85)
	state("85 of 100 MB", false)
	if l := letters(); !slices.Contains(l, "Bu ayın trafiği bitmek üzere") {
		t.Errorf("letters: %q", l)
	}
	say(101)
	state("101 of 100 MB", true)
	if l := letters(); !slices.Contains(l, "Web siteleriniz duraklatıldı: trafik bitti") {
		t.Errorf("letters: %q", l)
	}
	if _, err := p.AddSite(ctx, me, panel.NewSite{Domain: "yeni.az.example", Kind: core.KindStatic}); err == nil {
		t.Error("a new site although the traffic is used up")
	}
	// Saving the site does not open it.
	id, err := p.EditSite(ctx, me, made.ID, func(s *panel.Site) error {
		s.Suspended, s.Over, s.NoRobots = false, false, true
		return nil
	})
	do(t, err)
	_, err = wait(t, root, id)
	do(t, err)
	state("saved by the owner", true)

	if err := p.OpenTraffic(ctx, me, me.ID); err == nil {
		t.Error("people open their own sites")
	}
	do(t, p.OpenTraffic(ctx, root, x.ID))
	state("opened until the end of the month", false)
	say(150)
	state("still open", false)
	_, err = p.DB.ExecContext(ctx, `UPDATE users SET open = '2020-01' WHERE id = ?`, x.ID)
	do(t, err)
	p.Measure(ctx)
	state("that was another month", true)

	plan.Limits.Traffic = 1000
	_, err = p.SavePlan(ctx, root, plan)
	do(t, err)
	for range 100 {
		if !person(t, "trafik").Over {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	state("a larger package", false)

	// Everything of a month counts, also of a site that is gone.
	plan.Limits.Traffic, plan.Limits.Soft = 100, true
	_, err = p.SavePlan(ctx, root, plan)
	do(t, err)
	p.Measure(ctx)
	state("only letters", false)
	do(t, p.RemoveSite(ctx, root, made.ID, "az.example", true, true))
	use, err = p.Traffic(ctx, me)
	do(t, err)
	if len(use.Sites) != 1 || use.Sites[0].Site != 0 || use.Sites[0].Bytes != 150<<20 {
		t.Errorf("after the site is gone: %+v", use.Sites)
	}
	id, err = p.RemovePerson(ctx, root, x.ID, "trafik", false)
	do(t, err)
	_, err = wait(t, root, id)
	do(t, err)
	do(t, p.RemovePlan(ctx, root, plan.ID))
}
