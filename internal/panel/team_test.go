package panel_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// joins puts somebody into the team of an owner and answers with them at work.
func joins(t *testing.T, owner *panel.User, in panel.SaveMate) (*panel.User, panel.User) {
	t.Helper()
	p := here.Panel
	in.Password = stand.Password
	m, err := p.SaveMate(t.Context(), owner, in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.RemoveMate(context.Background(), owner, m.ID) })
	u, err := p.Acting(t.Context(), &m)
	if err != nil {
		t.Fatal(err)
	}
	return u, m
}

func code(err error) int {
	if err == nil {
		return 200
	}
	return core.AsError(err).Status
}

// A letter with a link for a new password opens an account. Somebody who looks after e-mail or domains must not be able to
// read the one of the owner or of anybody else.
func TestLettersOfOthers(t *testing.T) {
	p, ctx, defne := here.Panel, t.Context(), who(t, "defne@kahve.example")
	mails, m := joins(t, defne, panel.SaveMate{Email: "yardim@kahve.example", Role: panel.RoleOwn, Parts: []string{panel.PartMail, panel.PartDNS, panel.PartCloud}})
	domains, err := p.MailDomains(ctx, mails)
	if err != nil || len(domains) != 1 {
		t.Fatal(err)
	}
	d := domains[0].ID
	box := func(name string) error {
		return p.SaveMailbox(ctx, mails, d, panel.SaveBox{Name: name, Password: stand.Password, Quota: 100})
	}
	if err := box("satis"); err != nil {
		t.Errorf("a mailbox for nobody in the panel: %v", err)
	}
	if err := box("yardim"); err != nil { // their own address
		t.Errorf("their own mailbox: %v", err)
	}
	if n := code(box("Defne")); n != 409 {
		t.Errorf("the mailbox of the owner: %d", n)
	}
	if n := code(p.AddAlias(ctx, mails, d, "defne", "me@evil.example")); n != 409 {
		t.Errorf("a forward of the letters of the owner: %d", n)
	}
	// The owner has it, then nobody of the team gives it another password or deletes it.
	if err := p.SaveMailbox(ctx, defne, d, panel.SaveBox{Name: "defne", Password: stand.Password, Quota: 100}); err != nil {
		t.Fatal(err)
	}
	domains, _ = p.MailDomains(ctx, defne)
	for _, b := range domains[0].Boxes {
		if strings.HasPrefix(b.Address, "defne@") {
			if n := code(p.SaveMailbox(ctx, mails, d, panel.SaveBox{ID: b.ID, Password: "Baska-Parola-2026", Quota: 100})); n != 409 {
				t.Errorf("a new password for it: %d", n)
			}
			if n := code(p.RemoveMailbox(ctx, mails, d, b.ID)); n != 409 {
				t.Errorf("without it: %d", n)
			}
			_ = p.RemoveMailbox(ctx, defne, d, b.ID)
		}
	}
	if n := code(p.RemoveMailDomain(ctx, mails, d, "kahve.example")); n != 409 {
		t.Errorf("without the domain: %d", n)
	}
	if n := code(func() error { _, err := p.AddMailDomain(ctx, mails, 0, "tasarim.example"); return err }()); n != 409 {
		t.Errorf("the domain of somebody else who signs in here: %d", n)
	}
	// The same through DNS, here and at Cloudflare
	zones, err := p.Zones(ctx, mails)
	if err != nil || len(zones) == 0 {
		t.Fatal(err)
	}
	z := zones[0].ID
	if err := p.SaveRecord(ctx, mails, z, core.Record{Name: "blog2", Type: "A", Value: "192.0.2.7", TTL: 300}); err != nil {
		t.Errorf("an ordinary record: %v", err)
	}
	for _, r := range []core.Record{{Name: "@", Type: "MX", Value: "mx.evil.example", Prio: 1, TTL: 300}, {Name: "kahve", Type: "NS", Value: "ns.evil.example", TTL: 300}} {
		if n := code(p.SaveRecord(ctx, mails, z, r)); n != 409 {
			t.Errorf("%s %s: %d", r.Type, r.Name, n)
		}
	}
	for _, c := range []struct {
		why           string
		before, after []core.Record
		moves         bool
	}{
		{"another web server", []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}, {Name: "@", Type: "A", Value: "192.0.2.1"}}, []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}, {Name: "@", Type: "A", Value: "192.0.2.2"}}, false},
		{"without an MX", []core.Record{{Name: "@", Type: "A", Value: "192.0.2.1"}}, []core.Record{{Name: "@", Type: "A", Value: "192.0.2.2"}}, true},
		{"the server the MX names", []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}, {Name: "mail", Type: "A", Value: "192.0.2.1"}}, []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}, {Name: "mail", Type: "A", Value: "192.0.2.2"}}, true},
		{"a star for it", []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}}, []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}, {Name: "*", Type: "A", Value: "192.0.2.2"}}, true},
		{"the MX goes", []core.Record{{Name: "@", Type: "MX", Value: "mail.a.example."}, {Name: "@", Type: "A", Value: "192.0.2.1"}}, []core.Record{{Name: "@", Type: "A", Value: "192.0.2.1"}}, true},
		{"a text", nil, []core.Record{{Name: "@", Type: "TXT", Value: "x"}}, false},
	} {
		if got := panel.MailMoves("a.example", []string{"a.example"}, c.before, c.after); got != c.moves {
			t.Errorf("%s: %v", c.why, got)
		}
	}
	if n := code(p.RemoveZone(ctx, mails, z, "kahve.example")); n != 409 {
		t.Errorf("without the zone: %d", n)
	}
	if err := p.SaveCloudRecord(ctx, mails, "kahve.example", panel.CloudRecord{Name: "deneme", Type: "A", Value: "192.0.2.7"}); err != nil {
		t.Errorf("an ordinary record at Cloudflare: %v", err)
	}
	if n := code(p.SaveCloudRecord(ctx, mails, "kahve.example", panel.CloudRecord{Name: "@", Type: "MX", Value: "mx.evil.example", Prio: 1})); n != 409 {
		t.Errorf("the way of the letters at Cloudflare: %d", n)
	}
	// Forgot leads to the member alone.
	token := here.Panel.Link(t, m.ID)
	u, err := p.Reset(ctx, token, "Uye-Parolasi-2026", "192.0.2.8")
	if err != nil || u.ID != m.ID {
		t.Fatalf("%+v %v", u, err)
	}
	v := panel.Visit{IP: "192.0.2.8", Agent: "test", Entrance: p.EntranceAt(ctx, "main.example", true)}
	if _, err := p.SignIn(ctx, v, panel.Login{Email: defne.Email, Password: "Uye-Parolasi-2026"}); err == nil {
		t.Error("the new password of the member opens the account of the owner")
	}
}

// An ordinary customer, acting in person, must not take a mail domain whose letters would reach an address that another
// account — a fellow customer or the administrator — signs in to the panel with, or they could read its link for a new
// password and take the account over.
func TestCustomerCannotTakeAnothersSignin(t *testing.T) {
	p, ctx, defne := here.Panel, t.Context(), who(t, "defne@kahve.example")
	for _, name := range []string{"yazilim.example" /* kaan signs in here */, "panel.example" /* the administrator */} {
		if n := code(func() error { _, err := p.AddMailDomain(ctx, defne, defne.ID, name); return err }()); n != 409 {
			t.Errorf("a customer took %s, a sign-in domain of another account: %d", name, n)
		}
	}
	// A domain nobody signs in under is hers to take.
	id, err := p.AddMailDomain(ctx, defne, defne.ID, "serbest.example")
	if err != nil {
		t.Fatalf("an ordinary domain was refused: %v", err)
	}
	t.Cleanup(func() { _ = p.RemoveMailDomain(context.Background(), defne, id, "serbest.example") })
}

// Only the owner, in person, says who is in the team.
func TestOnlyTheOwnerLeads(t *testing.T) {
	p, ctx, defne, boss := here.Panel, t.Context(), who(t, "defne@kahve.example"), who(t, "bora@panel.example")
	mate, m := joins(t, defne, panel.SaveMate{Email: "sag@kol.example", Role: panel.RoleAll})
	secret, err := p.AddToken(ctx, defne, "AI", false)
	if err != nil {
		t.Fatal(err)
	}
	program, err := p.ByToken(ctx, secret, "192.0.2.9")
	if err != nil {
		t.Fatal(err)
	}
	as := *defne
	as.By = boss
	for name, u := range map[string]*panel.User{"a member": mate, "a member about themself": &m, "a program": program, "the administrator in her account": &as, "another customer": who(t, "kaan@yazilim.example"), "the administrator": boss} {
		for what, err := range map[string]error{
			"change": func() error {
				_, err := p.SaveMate(ctx, u, panel.SaveMate{ID: m.ID, Email: m.Email, Role: panel.RoleMail})
				return err
			}(),
			"pause": p.PauseMate(ctx, u, m.ID, true), "remove": p.RemoveMate(ctx, u, m.ID), "invite": p.InviteMate(ctx, u, m.ID),
		} {
			if err == nil {
				t.Errorf("%s may %s", name, what)
			}
		}
		if _, err := p.SaveMate(ctx, u, panel.SaveMate{Email: "yeni@kol.example", Role: panel.RoleAll, Password: stand.Password}); err == nil && u.ID != boss.ID && u.Email != "kaan@yazilim.example" {
			t.Errorf("%s lets somebody in", name)
		}
	}
	// What is about signing in and money stays away from a member, whichever way they come.
	for what, err := range map[string]error{
		"password": p.ChangePassword(ctx, mate, stand.Password, "Baska-Parola-2026"), "token": func() error { _, err := p.AddToken(ctx, mate, "x", false); return err }(),
		"app": func() error { _, err := p.StartTOTP(ctx, mate, "x"); return err }(), "package": func() error { _, err := p.SavePlan(ctx, mate, panel.Plan{Name: "x", Role: panel.Customer}); return err }(),
	} {
		if err == nil {
			t.Errorf("a member changes the %s of the owner", what)
		}
	}
	for _, x := range []struct {
		why string
		in  panel.SaveMate
	}{
		{"no role", panel.SaveMate{Email: "a@kol.example"}}, {"a role of an administrator", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleCustomers}},
		{"a part she lacks", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleOwn, Parts: []string{panel.PartServer}}}, {"no part", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleOwn}},
		{"a site of somebody else", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleSites, Only: true, Sites: []int64{3}}}, {"no site", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleSites, Only: true}},
		{"nothing left", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleOwn, Parts: []string{panel.PartSSH}, Only: true, Sites: []int64{1}}},
		{"an address that is taken", panel.SaveMate{Email: "Bora@Panel.example", Role: panel.RoleAll}}, {"a weak password", panel.SaveMate{Email: "a@kol.example", Role: panel.RoleAll, Password: "12345678"}},
	} {
		if x.in.Password == "" {
			x.in.Password = stand.Password
		}
		if u, err := p.SaveMate(ctx, defne, x.in); err == nil {
			t.Errorf("%s: %+v", x.why, u)
		}
	}
	// Nobody finds them as a customer.
	if _, err := p.Person(ctx, boss, m.ID); err == nil {
		t.Error("somebody of a team is an account of its own")
	}
	people, _ := p.People(ctx, boss, "")
	if slices.ContainsFunc(people, func(u panel.User) bool { return u.ID == m.ID }) {
		t.Error("somebody of a team stands among the accounts")
	}
}

// Everything at once: members work while the owner pauses and removes them.
func TestTeamAtOnce(t *testing.T) {
	p, defne := here.Panel, who(t, "defne@kahve.example")
	var all sync.WaitGroup
	for i := range 4 {
		_, m := joins(t, defne, panel.SaveMate{Email: fmt.Sprintf("n%d@kol.example", i), Role: panel.RoleAll})
		secret, err := p.AddToken(t.Context(), &m, "x", false)
		if err != nil {
			t.Fatal(err)
		}
		all.Go(func() {
			for range 20 {
				u, err := p.ByToken(t.Context(), secret, "192.0.2.9")
				if err != nil {
					continue
				}
				if _, err := p.Sites(t.Context(), u, 0); err != nil {
					t.Error(err)
				}
				p.Audit(t.Context(), u, "site.edit", "x")
			}
		})
		all.Go(func() {
			for n := range 6 {
				if err := p.PauseMate(t.Context(), defne, m.ID, n%2 == 0); err != nil {
					t.Error(err)
				}
			}
			if err := p.RemoveMate(t.Context(), defne, m.ID); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	p.Wait(10 * time.Second)
	if left, err := p.Team(t.Context(), defne, defne.ID); err != nil || len(left) != 2 {
		t.Errorf("%d are left: %v", len(left), err)
	}
}
