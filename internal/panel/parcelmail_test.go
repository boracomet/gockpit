package panel_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

const outWord = "geheim-fuer-den-relais"

// lastMail is what a server knows about mail.
func lastMail(t *testing.T, e *stand.Engine) core.MailState {
	t.Helper()
	var m core.MailState
	if all := e.Calls("mail.apply"); len(all) > 0 {
		if err := json.Unmarshal(all[len(all)-1].In, &m); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (x *two) domain() (d core.MailDomain) {
	x.Helper()
	for _, d := range lastMail(x.T, x.Engine).Domains {
		if d.Name == "kahve.example" {
			return d
		}
	}
	x.Fatal("the server does not know the domain")
	return d
}

func (x *two) box(e *stand.Engine, address string) core.Mailbox {
	x.Helper()
	for _, b := range lastMail(x.T, e).Boxes {
		if b.Address == address {
			return b
		}
	}
	x.Fatal("no mailbox " + address)
	return core.Mailbox{}
}

// rules gives the mail of defne everything that can be set.
func (x *two) rules() (defne *panel.User, domain, box int64) {
	x.Helper()
	ctx, p := x.Context(), x.Panel
	d, err := p.Person(ctx, x.boss, x.defne)
	if err != nil {
		x.Fatal(err)
	}
	if err := p.DB.QueryRow(`SELECT d.id, b.id FROM mail_domains d JOIN mailboxes b ON b.domain = d.id WHERE b.address = 'info@kahve.example'`).Scan(&domain, &box); err != nil {
		x.Fatal(err)
	}
	b, err := p.MailBox(ctx, &d, domain, box)
	if err != nil {
		x.Fatal(err)
	}
	for _, err := range []error{
		p.DomainSpam(ctx, &d, domain, core.SpamRules{Strength: "strict", Block: []string{"@reklam.example"}}),
		p.DomainOut(ctx, &d, domain, core.MailOut{Host: "relay.example", Port: 587, User: "kahve", Password: outWord}),
		p.DomainCopy(ctx, &d, domain, "arsiv@baska.example"),
		p.AddFilter(ctx, b, core.MailFilter{In: "subject", Has: "fatura", Do: "move", To: "Fatura"}),
	} {
		if err != nil {
			x.Fatal(err)
		}
	}
	if _, err := p.SaveList(ctx, &d, domain, "", core.MailList{Name: "haberler", Title: "Haberler", Owners: []string{"defne@posta.example"}}); err != nil {
		x.Fatal(err)
	}
	return &d, domain, box
}

func (x *two) backup() (v panel.Vault, s panel.Snap) {
	x.Helper()
	v, err := x.Panel.VaultFor(x.Context(), x.boss, x.defne)
	if err != nil {
		x.Fatal(err)
	}
	before, err := x.Panel.Snaps(x.Context(), x.boss, &v, 0)
	if err != nil {
		x.Fatal(err)
	}
	if task := x.end(x.Panel.MakeBackup(x.Context(), x.boss, x.defne, 0)); task.State != "done" {
		x.Fatal(task.Log)
	}
	all, err := x.Panel.Snaps(x.Context(), x.boss, &v, 0)
	if err != nil {
		x.Fatal(err)
	}
	for _, s := range all {
		if !slices.Contains(before, s) {
			return v, s
		}
	}
	x.Fatal("no new backup")
	return v, s
}

func (x *two) restore(u *panel.User, v panel.Vault, s panel.Snap, k panel.Pick) panel.Task {
	x.Helper()
	return x.end(x.Panel.Restore(x.Context(), u, v.ID, s.Place, s.ID, k))
}

// Settings of mail come back out of a backup, and the password for another server lies in it only sealed.
func TestBackupMailSettings(t *testing.T) {
	x := startTwo(t)
	ctx, p := t.Context(), x.Panel
	defne, domain, box := x.rules()
	v, s := x.backup()
	saved := x.Engine.Calls("vault.save")
	if raw := string(saved[len(saved)-1].In); strings.Contains(raw, outWord) || !strings.Contains(raw, "relay.example") || !strings.Contains(raw, "fatura") {
		t.Fatal("the backup holds a readable password, or no settings")
	}
	in, err := p.Look(ctx, x.boss, v.ID, s.Place, s.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range in.Parcel.Mail {
		if m.Settings.Ways.Out.Password != "" {
			t.Error("the password is shown")
		}
	}

	// Everything is deleted, and somebody makes the domain again.
	if err := p.RemoveMailDomain(ctx, defne, domain, "kahve.example"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"baska.example", "kahve.example"} { // so it gets another number
		if _, err := p.AddMailDomain(ctx, defne, x.defne, name); err != nil {
			t.Fatal(err)
		}
	}
	if task := x.restore(x.boss, v, s, panel.Pick{All: true}); task.State != "done" {
		t.Fatal(task.Log)
	}
	d := x.domain()
	if d.ID == domain {
		t.Fatal("the domain has the old number, so this test shows nothing")
	}
	if d.Spam.Strength != "strict" || d.Ways.Out.Password != outWord || d.Ways.Copy != "arsiv@baska.example" || len(d.Lists) != 1 || d.Lists[0].Name != "haberler" {
		t.Errorf("settings: %+v", d)
	}
	if b := x.box(x.Engine, "info@kahve.example"); len(b.Rules.Filters) != 1 {
		t.Errorf("rules: %+v", b)
	}
	all := x.Engine.Calls("vault.notes")
	if len(all) != 1 || !strings.Contains(string(all[0].In), `"lists":["haberler@kahve.example"]`) || !strings.Contains(string(all[0].In), "info@kahve.example") {
		t.Errorf("calendars and lists: %v", all)
	}

	// One mailbox brings its own rules and leaves those of the domain alone.
	if err := p.DB.QueryRow(`SELECT id FROM mailboxes WHERE address = 'info@kahve.example'`).Scan(&box); err != nil {
		t.Fatal(err)
	}
	b, err := p.MailBox(ctx, defne, d.ID, box)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveFilter(ctx, b, 0, "fatura"); err != nil {
		t.Fatal(err)
	}
	if err := p.DomainSpam(ctx, defne, d.ID, core.SpamRules{Strength: "gentle"}); err != nil {
		t.Fatal(err)
	}
	if task := x.restore(x.boss, v, s, panel.Pick{Boxes: []string{"info@kahve.example"}}); task.State != "done" {
		t.Fatal(task.Log)
	}
	if b := x.box(x.Engine, "info@kahve.example"); len(b.Rules.Filters) != 1 || x.domain().Spam.Strength != "gentle" {
		t.Errorf("one mailbox: %+v %+v", b, x.domain())
	}

	// A list whose address is a mailbox by now would stop the mail of the server.
	if err := p.RemoveList(ctx, defne, d.ID, "haberler"); err != nil {
		t.Fatal(err)
	}
	if err := p.SaveMailbox(ctx, defne, d.ID, panel.SaveBox{Name: "haberler", Password: "gercekten-uzun-parola-71"}); err != nil {
		t.Fatal(err)
	}
	if task := x.restore(x.boss, v, s, panel.Pick{All: true}); task.State != "failed" || !strings.Contains(task.Log, "haberler") {
		t.Error("nobody hears about the list:", task.Log)
	}
	if d := x.domain(); len(d.Lists) != 0 || d.Spam.Strength != "strict" {
		t.Errorf("the rest did not come: %+v", d)
	}
}

// An older backup says nothing about settings, so what is set stays.
func TestBackupMailOld(t *testing.T) {
	x := startTwo(t)
	x.rules()
	v, s := x.backup()
	x.Engine.On("vault.parcel", func(json.RawMessage) (any, error) {
		return core.Parcel{Format: 1, Account: "defne", Mail: []core.ParcelMail{{Domain: "kahve.example", Boxes: []core.Mailbox{{Address: "info@kahve.example", Hash: "$6$sample$sample", Quota: 7}}}}}, nil
	})
	if task := x.restore(x.boss, v, s, panel.Pick{All: true}); task.State != "done" {
		t.Fatal(task.Log)
	}
	if d := x.domain(); d.Spam.Strength != "strict" || d.Ways.Out.Password != outWord || len(d.Lists) != 1 {
		t.Errorf("settings went: %+v", d)
	}
	if b := x.box(x.Engine, "info@kahve.example"); len(b.Rules.Filters) != 1 || b.Quota != 7 {
		t.Errorf("rules went: %+v", b)
	}
}

// What a member of the team may not change by hand does not change by a backup either.
func TestBackupMailTeam(t *testing.T) {
	x := startTwo(t)
	ctx, p := t.Context(), x.Panel
	defne, domain, _ := x.rules()
	m, err := p.SaveMate(ctx, defne, panel.SaveMate{Email: "sag@kol.example", Role: panel.RoleAll, Password: stand.Password})
	if err != nil {
		t.Fatal(err)
	}
	mate, err := p.Acting(ctx, &m)
	if err != nil {
		t.Fatal(err)
	}
	v, s := x.backup()
	for _, err := range []error{
		p.DomainCopy(ctx, defne, domain, ""),
		p.DomainSpam(ctx, defne, domain, core.SpamRules{}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	// Somebody signs in with an address of this domain.
	if _, err := p.DB.Exec(`UPDATE users SET email = 'info@kahve.example' WHERE id = ?`, x.defne); err != nil {
		t.Fatal(err)
	}
	quota := x.box(x.Engine, "info@kahve.example").Quota
	if _, err := p.DB.Exec(`UPDATE mailboxes SET quota = quota + 5 WHERE address = 'info@kahve.example'`); err != nil {
		t.Fatal(err)
	}
	task := x.restore(mate, v, s, panel.Pick{All: true})
	if task.State != "failed" {
		t.Error("nobody hears that something stayed:", task.Log)
	}
	if b := x.box(x.Engine, "info@kahve.example"); b.Quota != quota+5 {
		t.Error("the mailbox somebody signs in with changed")
	}
	if d := x.domain(); d.Ways.Copy != "" || d.Spam.Strength != "strict" {
		t.Errorf("a copy of all mail began, or the rest did not come: %+v\n%s", d, task.Log)
	}
}

// A move carries calendars, lists and webmail. The pages of mail on the old server close for the last round and lead to the
// new server afterwards.
func TestMoveTakesMail(t *testing.T) {
	x := startTwo(t)
	p := x.Panel
	x.rules()
	var doors []string
	shut := 0
	x.Engine.On("mail.apply", func(raw json.RawMessage) (any, error) {
		var m core.MailState
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		for _, d := range m.Domains {
			if d.Name == "kahve.example" {
				doors = append(doors, d.Door)
				if d.Door == core.DoorShut {
					shut = len(x.other.Calls("vault.notes"))
				}
			}
		}
		return nil, nil
	})
	if task := x.end(p.Move(t.Context(), x.boss, x.defne, x.id)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	all := x.other.Calls("vault.notes")
	if shut != 1 || len(all) != 2 || !strings.Contains(string(all[1].In), "haberler@kahve.example") {
		t.Errorf("shut after %d rounds of %d", shut, len(all))
	}
	if len(doors) < 2 || doors[len(doors)-1] != "https://198.51.100.20" {
		t.Error("the pages on the old server:", doors)
	}
	m := lastMail(t, x.other)
	if len(m.Domains) != 1 || m.Domains[0].Door != "" || len(m.Domains[0].Behind) == 0 || m.Domains[0].Ways.Out.Password != outWord || len(m.Domains[0].Lists) != 1 {
		t.Errorf("mail on the new server: %+v", m.Domains)
	}

	// Somebody leaves the list by a letter to the old server, and somebody else joins there.
	x.Engine.Say("mail.list_people", core.ListPeople{Changed: 200, Members: []core.ListMember{{Address: "a@x.example", Since: 1}, {Address: "new@x.example", Since: 150}}})
	x.other.Say("mail.list_people", core.ListPeople{Members: []core.ListMember{{Address: "a@x.example", Since: 1}, {Address: "left@x.example", Since: 1}, {Address: "here@x.example", Since: 140}}})
	p.FollowMoves()
	last := x.other.Calls("mail.list_people")
	var c core.ListChange
	if len(last) == 0 {
		t.Fatal("the lists did not follow")
	}
	if err := json.Unmarshal(last[len(last)-1].In, &c); err != nil || strings.Join(c.Add, " ") != "new@x.example" || strings.Join(c.Remove, " ") != "left@x.example" {
		t.Errorf("%+v %v", c, err)
	}

	if task := x.end(p.ClearMove(t.Context(), x.boss, x.defne, true)); task.State != "done" {
		t.Fatalf("%s %+v", task.Log, task.Error)
	}
	if m := lastMail(t, x.other); len(m.Domains[0].Behind) > 0 {
		t.Error("the new server still believes the old one")
	}
}
