package panel_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// account makes somebody with a package until the test ends.
func account(t *testing.T, by *panel.User, role, name string, l core.Limits) (*panel.User, panel.Plan) {
	t.Helper()
	p, ctx := here.Panel, context.Background()
	pl := panel.Plan{Name: "Paket " + name, Role: role, Limits: l}
	var err error
	if pl.ID, err = p.SavePlan(ctx, by, pl); err != nil {
		t.Fatal(err)
	}
	x, err := p.AddPerson(ctx, by, panel.NewPerson{Role: role, Email: name + "@deneme.example", Name: name, Account: name, Password: stand.Password, Plan: pl.ID, Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Wait(10 * time.Second)
		if _, err := p.RemovePerson(ctx, by, x.ID, x.Account, false); err != nil {
			t.Error(err)
		}
		p.Wait(10 * time.Second)
		if by.Role == panel.Admin {
			if err := p.RemovePlan(ctx, by, pl.ID); err != nil {
				t.Error(err)
			}
		}
	})
	return &x, pl
}

func again(t *testing.T, u *panel.User) *panel.User {
	t.Helper()
	root, err := here.Panel.Root(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	x, err := here.Panel.Person(t.Context(), root, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &x
}

// One customer gets more than the package has, and keeps it whatever happens to the package.
func TestExtra(t *testing.T) {
	p, ctx, boss := here.Panel, t.Context(), who(t, "bora@panel.example")
	x, small := account(t, boss, panel.Customer, "ekli", core.Limits{Disk: 2048, Domains: 3, Mailboxes: 5, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1})
	if err := p.SetExtra(ctx, boss, x.ID, core.Limits{Disk: 5120, Domains: 1, RAM: 512, Shell: true, Customers: 9, Addresses: true}); err != nil {
		t.Fatal(err)
	}
	is := func(what string, disk, domains int, shell bool) {
		t.Helper()
		if l := again(t, x).Limits; l.Disk != disk || l.Domains != domains || l.RAM != -1 || l.Shell != shell || l.Mailboxes != 5 || l.Customers != 0 || l.Addresses {
			t.Errorf("%s: %+v", what, l)
		}
	}
	is("more than the package", 7168, 4, true)
	small.Limits.Disk = 4096
	if _, err := p.SavePlan(ctx, boss, small); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	is("the package grew", 9216, 4, true)

	big := small
	big.ID, big.Name, big.Limits.Disk = 0, "Paket ekli 2", 10240
	var err error
	if big.ID, err = p.SavePlan(ctx, boss, big); err != nil {
		t.Fatal(err)
	}
	edit := func(plan int64) {
		t.Helper()
		if err := p.EditPerson(ctx, boss, x.ID, panel.ChangePerson{Email: x.Email, Name: "Ekli", Plan: plan}); err != nil {
			t.Fatal(err)
		}
	}
	edit(big.ID)
	is("another package", 15360, 4, true)
	edit(0)
	is("only the name", 15360, 4, true)
	if s := panel.ExtraText(again(t, x).Extra, "en"); s != "Websites +1, Disk space +5 GB, Memory +512 MB, Command line over SSH" {
		t.Errorf("in words: %s", s)
	}
	used, _ := p.Used(ctx, again(t, x))
	if i := slices.IndexFunc(used, func(s panel.Share) bool { return s.Key == "disk" }); used[i].Extra != 5120 || used[i].Most != 15360 {
		t.Errorf("the bar says %+v", used[i])
	}

	defne := who(t, "defne@kahve.example")
	helper, _ := joins(t, boss, panel.SaveMate{Email: "yonetici2@panel.example", Role: panel.RoleAll})
	for _, c := range []struct {
		what string
		by   *panel.User
		id   int64
		in   core.Limits
		code int
	}{
		{"less than nothing", boss, x.ID, core.Limits{Disk: -1}, 422},
		{"far too much", boss, x.ID, core.Limits{Disk: 200_000_000}, 422},
		{"an administrator", boss, boss.ID, core.Limits{Disk: 1}, 403},
		{"a customer for themself", x, x.ID, core.Limits{Disk: 1}, 403},
		{"a customer for somebody else", defne, x.ID, core.Limits{Disk: 1}, 404},
		{"a reseller for the customer of somebody else", who(t, "ege@ajans.example"), x.ID, core.Limits{Disk: 1}, 404},
		{"somebody of the team", helper, x.ID, core.Limits{Disk: 1}, 409},
	} {
		if n := code(p.SetExtra(ctx, c.by, c.id, c.in)); n != c.code && (c.code != 422 || n != 400) {
			t.Errorf("%s: %d, not %d", c.what, n, c.code)
		}
	}
	is("after all that", 15360, 4, true)
	if err := p.SetExtra(ctx, boss, x.ID, core.Limits{}); err != nil {
		t.Fatal(err)
	}
	is("taken back", 10240, 3, false)
	edit(small.ID)
	if err := p.RemovePlan(ctx, boss, big.ID); err != nil {
		t.Error(err)
	}
}

// A reseller gives extras out of what they have themselves.
func TestExtraOfReseller(t *testing.T) {
	p, ctx, boss := here.Panel, t.Context(), who(t, "bora@panel.example")
	r, _ := account(t, boss, panel.Reseller, "bayili", core.Limits{Disk: 10240, Domains: 10, Customers: 5, RAM: 2048, CPU: -1, Procs: -1, IOPS: 500, IO: 50, Traffic: 1000})
	x, plan := account(t, r, panel.Customer, "altta", core.Limits{Disk: 4096, Domains: 2, RAM: 512, CPU: -1, Procs: -1, IOPS: 500, IO: 50, Traffic: 100})
	if err := p.SetExtra(ctx, r, x.ID, core.Limits{Disk: 6144}); err != nil {
		t.Errorf("all that is there: %v", err)
	}
	for what, in := range map[string]core.Limits{"more disk than there is": {Disk: 6145}, "a right they do not have": {Shell: true}, "faster than they are": {IOPS: 1}} {
		if n := code(p.SetExtra(ctx, r, x.ID, in)); n != 409 {
			t.Errorf("%s: %d", what, n)
		}
		if n := code(p.SetExtra(ctx, boss, x.ID, in)); n != 409 {
			t.Errorf("%s, by the administrator: %d", what, n)
		}
	}
	plan.Limits.Disk++
	if _, err := p.SavePlan(ctx, r, plan); code(err) != 409 {
		t.Errorf("a larger package forgets the extra: %v", err)
	}
	if l := again(t, x).Limits; l.Disk != 10240 {
		t.Errorf("it is %d now", l.Disk)
	}
	if n := code(p.SetExtra(ctx, r, r.ID, core.Limits{Disk: 1})); n != 403 {
		t.Errorf("a reseller for themself: %d", n)
	}
	// With more for the reseller there is more to give.
	if err := p.SetExtra(ctx, boss, r.ID, core.Limits{Disk: 1024, Customers: 1}); err != nil {
		t.Fatal(err)
	}
	if l := again(t, r).Limits; l.Customers != 6 {
		t.Errorf("customers: %d", l.Customers)
	}
	if err := p.SetExtra(ctx, r, x.ID, core.Limits{Disk: 7168}); err != nil {
		t.Errorf("what the administrator added: %v", err)
	}
}
