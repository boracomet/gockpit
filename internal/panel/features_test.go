package panel_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

var plenty = core.Limits{Disk: -1, Domains: -1, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1, Traffic: -1, Databases: -1, Mailboxes: 20, FTP: 5, Cron: 5, Backups: 7, Apps: true, Shell: true}

// A package can leave parts out. Doors like SSH and FTP close at once, everything else that is there stays.
func TestPartsLeftOut(t *testing.T) {
	p, ctx, boss := here.Panel, t.Context(), who(t, "bora@panel.example")
	x, plan := account(t, boss, panel.Customer, "eksik", plenty)
	made, err := p.AddSite(ctx, x, panel.NewSite{Domain: "eksik.example", Kind: core.KindStatic})
	if err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	if _, err := p.AddFTP(ctx, x, 0, "resim", stand.Password, "sites"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddKey(ctx, x, "laptop", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ1wm2Qv0yJZfDk1W2aZ8nq3M0v0Yb8g8oN5o0m5m3p7 laptop"); err != nil {
		t.Fatal(err)
	}
	hook, err := p.Hook(ctx, x, made.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := func(op string) (c struct {
		core.Account
		Users []core.FTPUser
	}) {
		all := here.Engine.Calls(op)
		if len(all) == 0 {
			t.Fatalf("no %s", op)
		}
		if err := json.Unmarshal(all[len(all)-1].In, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	ftp := func() bool {
		return slices.ContainsFunc(last("ftp.apply").Users, func(f core.FTPUser) bool { return f.Account == "eksik" })
	}
	if a := last("account.apply"); len(a.Keys) != 1 || !a.Shell || a.Password != "" || !ftp() {
		t.Fatalf("before: %+v, FTP %v", a, ftp())
	}
	off := func(keys ...string) {
		t.Helper()
		plan.Limits.Off = keys
		if _, err := p.SavePlan(ctx, boss, plan); err != nil {
			t.Fatal(err)
		}
		p.Wait(10 * time.Second)
		x = again(t, x)
	}
	off(panel.PartSSH, panel.PartFTP, panel.PartGit, panel.PartMail, panel.PartDatabases, panel.PartBackups, panel.PartCron)
	if a := last("account.apply"); a.Name != "eksik" || len(a.Keys) != 0 || a.Shell || len(a.Password) < 20 {
		t.Errorf("SSH is still open: %+v", a)
	}
	if ftp() {
		t.Error("FTP is still open")
	}
	if !slices.Contains(x.Off, panel.PartMail) || x.May(panel.PartMail) || !x.May(panel.PartSites) || x.Limits.Mailboxes != 0 || x.Limits.Backups != 0 {
		t.Errorf("the account: %v %+v", x.Off, x.Limits)
	}
	if _, err := p.Hooked(ctx, hook, "192.0.2.77"); code(err) != 404 {
		t.Errorf("the address for git still works: %v", err)
	}
	if _, err := p.AddSite(ctx, x, panel.NewSite{Domain: "wp.eksik.example", App: "wordpress"}); code(err) != 409 || !strings.Contains(core.AsError(err).Msg.EN, "Databases") {
		t.Errorf("a program that needs a database: %v", err)
	}
	if _, err := p.AddSite(ctx, x, panel.NewSite{Domain: "git.eksik.example", Kind: core.KindStatic, GitURL: "https://git.example/a.git"}); code(err) != 403 {
		t.Errorf("a website from git: %v", err)
	}
	if _, err := p.MakeBackup(ctx, x, x.ID, made.ID); code(err) != 409 {
		t.Errorf("a backup: %v", err)
	}
	if _, err := p.AddFTP(ctx, x, 0, "yeni", stand.Password, "sites"); code(err) != 409 {
		t.Errorf("an FTP account: %v", err)
	}
	used, _ := p.Used(ctx, x)
	for _, s := range used {
		if s.Key == "mailboxes" || s.Key == "databases" {
			t.Errorf("the page shows %s", s.Key)
		}
	}
	off()
	if a := last("account.apply"); len(a.Keys) != 1 || !a.Shell || a.Password != "" || !ftp() || x.Limits.Mailboxes != 20 || x.Limits.Cron != 5 {
		t.Errorf("not everything came back: %+v, FTP %v, %+v", a, ftp(), x.Limits)
	}
	plan.Limits.Off = []string{"sites"}
	for _, k := range []string{panel.PartSites, panel.PartServer, "quatsch"} {
		plan.Limits.Off = []string{k}
		if _, err := p.SavePlan(ctx, boss, plan); err == nil {
			t.Errorf("%s can be left out", k)
		}
	}
}

// What a reseller does not have, their customers do not have either, whatever their package says.
func TestPartsOfAReseller(t *testing.T) {
	p, ctx, boss := here.Panel, t.Context(), who(t, "bora@panel.example")
	l := plenty
	l.Customers = 5
	r, rp := account(t, boss, panel.Reseller, "bayisiz", l)
	x, xp := account(t, r, panel.Customer, "musterisi", plenty)
	if again(t, x).Off != nil {
		t.Error("something is missing from the start")
	}
	rp.Limits.Off = []string{panel.PartMail, panel.PartSSH}
	if _, err := p.SavePlan(ctx, boss, rp); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	if x = again(t, x); x.May(panel.PartMail) || x.May(panel.PartSSH) || !x.May(panel.PartDNS) || x.Limits.Mailboxes != 0 || x.Limits.Shell {
		t.Errorf("the customer: %v %+v", x.Off, x.Limits)
	}
	r = again(t, r)
	if slices.ContainsFunc(r.Offers(), func(p panel.Part) bool { return p.Key == panel.PartMail }) {
		t.Error("the reseller can hand out mail")
	}
	// Their package stays what it was, so it can be saved and given.
	xp.Limits.Off = []string{panel.PartDNS}
	if _, err := p.SavePlan(ctx, r, xp); err != nil {
		t.Errorf("the package of the reseller: %v", err)
	}
	p.Wait(10 * time.Second)
	if x = again(t, x); x.May(panel.PartMail) || x.May(panel.PartDNS) || !x.May(panel.PartCron) {
		t.Errorf("both together: %v", x.Off)
	}
	if err := p.EditPerson(ctx, r, x.ID, panel.ChangePerson{Email: x.Email, Name: "Yeni ad"}); err != nil {
		t.Fatal(err)
	}
	rp.Limits.Off = nil
	if _, err := p.SavePlan(ctx, boss, rp); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	if x = again(t, x); !x.May(panel.PartMail) || x.May(panel.PartDNS) || x.Limits.Mailboxes != 20 || !x.Limits.Shell {
		t.Errorf("after it came back: %v %+v", x.Off, x.Limits)
	}
	// The team of the owner has no more than the owner.
	xp.Limits.Off = nil
	if _, err := p.SavePlan(ctx, r, xp); err != nil {
		t.Fatal(err)
	}
	x = again(t, x)
	m, row := joins(t, x, panel.SaveMate{Email: "ekip@deneme.example", Role: panel.RoleAll})
	if !m.May(panel.PartMail) {
		t.Error("the team has no mail")
	}
	rp.Limits.Off = []string{panel.PartMail}
	if _, err := p.SavePlan(ctx, boss, rp); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	if m, err := p.Acting(ctx, &row); err != nil || m.May(panel.PartMail) || !m.May(panel.PartDNS) {
		t.Errorf("the team: %v %v", m.Off, err)
	}
}
