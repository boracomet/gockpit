package panel_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/wire"
)

func who(t *testing.T, email string) *panel.User {
	t.Helper()
	root, err := here.Panel.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if email == root.Email {
		return root
	}
	all, err := here.Panel.People(context.Background(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if x.Email == email {
			u, err := here.Panel.Person(context.Background(), root, x.ID)
			if err != nil {
				t.Fatal(err)
			}
			return &u
		}
	}
	t.Fatalf("nobody is called %s", email)
	return nil
}

func pair(t *testing.T, names []string) (cert, key string) {
	t.Helper()
	c, k, err := wire.SelfSigned(names, 1)
	if err != nil {
		t.Fatal(err)
	}
	return string(c), string(k)
}

func TestAddressNames(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	p.Pretend(t, func(string) bool { return false }, func([]string) (string, string, error) { return "", "", errors.New("no") })
	boss, ege, defne := who(t, "bora@panel.example"), who(t, "ege@ajans.example"), who(t, "defne@kahve.example")
	add := func(u *panel.User, for_ int64, name string) error {
		_, _, err := p.AddAddress(ctx, u, for_, name)
		return err
	}

	if err := add(defne, defne.ID, "panel.defne.example"); err == nil {
		t.Error("a customer adds an address")
	}
	if err := add(ege, ege.ID, "a.ajans.example"); err == nil {
		t.Error("a reseller without the right adds an address")
	}
	if err := p.LetAdd(ctx, ege, ege.ID, true); err == nil {
		t.Error("a reseller gives themselves the right")
	}
	if err := p.LetAdd(ctx, boss, ege.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := add(ege, ege.ID, "a.ajans.example"); err != nil {
		t.Errorf("a reseller with the right cannot add an address: %v", err)
	}
	if err := add(boss, defne.ID, "panel.defne.example"); err == nil {
		t.Error("a customer gets an address")
	}
	before := p.Setting(ctx, "hostname:1")
	defer func() { _ = p.SetSetting(ctx, "hostname:1", before) }()
	if err := p.SetSetting(ctx, "hostname:1", "main.example"); err != nil {
		t.Fatal(err)
	}
	for name, why := range map[string]string{
		"kahve.example":            "a website of somebody else",
		"www.kahve.example":        "another name of that website",
		"panel.kahve.example":      "below the domain of somebody else",
		"a.b.kahve.example":        "far below it",
		"api.kahve.example":        "a website of somebody else",
		"main.example":             "the panel itself",
		"panel.ajans.example":      "an address there is already",
		"PANEL.ajans.example.":     "the same in capitals",
		"*.ajans.example":          "many names at once",
		"localhost":                "no name of the internet",
		"192.0.2.5":                "a number",
		"a b.example":              "nonsense",
		"panel-blog.example":       "a website of the administrator",
		"admin.panel-blog.example": "below the domain of the administrator",
		"mail.kahve.example":       "the mail server of somebody else",
	} {
		if err := add(ege, ege.ID, name); err == nil {
			t.Errorf("a reseller gets %s: %s", name, why)
		}
	}
	// An administrator may hand out a name below the domain of the company, but not one of a customer
	if err := add(boss, ege.ID, "ege.panel-blog.example"); err != nil {
		t.Errorf("the administrator cannot give a name of the company away: %v", err)
	}
	if err := add(boss, ege.ID, "panel.kahve.example"); err == nil {
		t.Error("the administrator takes a name away from a customer")
	}

	// The other direction
	site := func(u *panel.User, name string) error {
		_, err := p.AddSite(ctx, u, panel.NewSite{User: u.ID, Domain: name, Kind: core.KindStatic})
		return err
	}
	selin, kaan := who(t, "selin@butik.example"), who(t, "kaan@yazilim.example")
	for name, u := range map[string]*panel.User{"a.ajans.example": kaan, "x.a.ajans.example": kaan, "panel.ajans.example": selin} {
		if err := site(u, name); err == nil {
			t.Errorf("a website takes the address %s", name)
		}
	}
	if err := site(kaan, "*.ajans.example"); err == nil {
		t.Error("a website takes all names around an address")
	}
	if err := site(kaan, "frei.example"); err != nil {
		t.Errorf("an ordinary name is refused: %v", err)
	}
	if _, err := p.SetHostname(ctx, boss, 1, "panel.ajans.example"); err == nil {
		t.Error("a server takes the address of a reseller")
	}
	for i := range 20 {
		if err := add(ege, ege.ID, "n"+string(rune('a'+i))+".ajans.example"); err != nil {
			if all, _ := p.Addresses(ctx, ege); len(all) != 10 {
				t.Errorf("it ends at %d addresses: %v", len(all), err)
			}
			break
		}
	}
	p.Wait(10 * time.Second)
	all, _ := p.Addresses(ctx, ege)
	for _, a := range all {
		if a.Name != "panel.ajans.example" {
			if err := p.RemoveAddress(ctx, ege, a.ID); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestAddressLife(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss, ege := who(t, "bora@panel.example"), who(t, "ege@ajans.example")
	leads, orders, refuse := false, 0, false
	const name = "giris.ege.com.tr"
	p.Pretend(t, func(string) bool { return leads }, func(names []string) (string, string, error) {
		if names[0] == name { // others of the sample are due at some time too
			orders++
		}
		if refuse {
			return "", "", errors.New("refused")
		}
		c, k := pair(t, names)
		return c, k, nil
	})
	e, err := p.Engine(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	var usual json.RawMessage
	if err := e.Call(ctx, "sys.info", struct{}{}, &usual, nil); err != nil {
		t.Fatal(err)
	}
	defer here.Engine.Say("sys.info", usual)
	var info engine.Info
	info.IPs = []string{"10.0.0.4", "203.0.113.9"}
	here.Engine.Say("sys.info", info)
	a, _, err := p.AddAddress(ctx, boss, ege.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	state := func() panel.Address {
		t.Helper()
		p.Wait(10 * time.Second)
		x, err := p.Address(ctx, ege, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	says := func(why string, parts ...string) {
		t.Helper()
		x := state()
		if x.CertError == nil {
			t.Fatalf("%s: nothing is said", why)
		}
		for _, s := range parts {
			if !strings.Contains(x.CertError.EN, s) {
				t.Errorf("%s: %q does not say %q", why, x.CertError.EN, s)
			}
		}
	}
	says("no record", "no DNS record yet", "type A, name giris, value 203.0.113.9")
	if r := p.Record(ctx, name); r.Name != "giris" || r.Type != "A" || r.Value != "203.0.113.9" {
		t.Errorf("the record: %+v", r)
	}
	if r := p.Record(ctx, "ege.com.tr"); r.Name != "@" {
		t.Errorf("the record of a whole domain: %+v", r)
	}
	look := func(ips ...string) {
		p.Lookup = func(context.Context, string) (out []netip.Addr, err error) {
			for _, s := range ips {
				out = append(out, netip.MustParseAddr(s))
			}
			return out, nil
		}
		if _, err := p.CheckAddress(ctx, ege, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { p.Lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, nil } }()
	look("198.51.100.7")
	says("elsewhere", "leads to 198.51.100.7", "203.0.113.9")
	look("203.0.113.9", "2001:db8::1")
	says("one too many", "also leads to 2001:db8::1", "Remove")
	look("203.0.113.9")
	says("a closed port", "port 80")
	if orders != 0 {
		t.Errorf("a certificate was asked for %d times although the name does not lead here", orders)
	}
	if x := state(); x.CertUntil != 0 {
		t.Error("there is a certificate already")
	}

	// It leads here now
	leads = true
	before := len(here.Engine.Calls(""))
	p.RenewAddresses(ctx) // the clock is not up yet
	if orders != 0 {
		t.Error("it is tried again at once")
	}
	p.Now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	defer func() { p.Now = time.Now }()
	p.RenewAddresses(ctx)
	x := state()
	if orders != 1 || x.CertError != nil || x.CertUntil < time.Now().Unix() {
		t.Fatalf("no certificate: %d %+v", orders, x)
	}
	for _, f := range []string{".crt", ".key"} {
		if st, err := os.Stat(filepath.Join(p.Dir, "addresses", name+f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, st, err)
		}
	}
	var post core.Site
	put := false
	for _, c := range here.Engine.Calls("")[before:] {
		if c.Op == "site.apply" {
			_ = json.Unmarshal(c.In, &post)
		}
		put = put || c.Op == "cert.put"
	}
	if post.ID != core.Signposts+a.ID || post.Domain != name || len(post.Redirects) != 1 || post.Redirects[0].To != "https://"+name+":8443/*" || !put {
		t.Errorf("the signpost: %+v, certificate %v", post, put)
	}
	p.RenewAddresses(ctx)
	if orders != 1 {
		t.Error("a fresh certificate is renewed")
	}
	if _, err := p.CheckAddress(ctx, ege, a.ID); err != nil {
		t.Fatal(err)
	}
	if y := state(); orders != 1 || y.CertUntil != x.CertUntil || y.CertError != nil {
		t.Errorf("the button orders another certificate: %d %+v", orders, y)
	}

	// Near the end it is renewed, and when that fails the old one stays
	refuse = true
	p.Now = func() time.Time { return time.Unix(x.CertUntil, 0).AddDate(0, 0, -20) }
	p.RenewAddresses(ctx)
	if y := state(); orders != 2 || y.CertUntil != x.CertUntil || y.CertError == nil {
		t.Errorf("after a failure: %d %+v", orders, y)
	}
	p.RenewAddresses(ctx)
	if orders != 2 {
		t.Error("a failure is repeated at once")
	}
	refuse = false
	p.Now = func() time.Time { return time.Unix(x.CertUntil, 0).AddDate(0, 0, -19) }
	p.RenewAddresses(ctx)
	if y := state(); orders != 3 || y.CertError != nil {
		t.Errorf("the next day: %d %+v", orders, y)
	}
	p.Now = time.Now

	// Going away takes everything along
	if err := p.SetGoogle(ctx, ege, a.ID, "1-x.apps.googleusercontent.com", "sample-secret", false); err != nil {
		t.Fatal(err)
	}
	before = len(here.Engine.Calls("site.remove"))
	if err := p.RemoveAddress(ctx, who(t, "defne@kahve.example"), a.ID); err == nil {
		t.Error("a customer removes the address")
	}
	if err := p.RemoveAddress(ctx, ege, a.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(here.Engine.Calls("site.remove")) - before; n != 1 {
		t.Errorf("the signpost stays: %d", n)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "addresses", name+".key")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the key stays")
	}
	if p.GoogleOn(ctx, a.ID) {
		t.Error("the settings for Google stay")
	}
}

// An address that goes away while its certificate is on the way leaves nothing behind.
func TestAddressGoneMeanwhile(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss, ege := who(t, "bora@panel.example"), who(t, "ege@ajans.example")
	id := make(chan int64, 1)
	p.Pretend(t, func(string) bool { return true }, func(names []string) (string, string, error) {
		if names[0] == "kurz.ege.com.tr" {
			if err := p.RemoveAddress(ctx, boss, <-id); err != nil {
				t.Error(err)
			}
		}
		c, k := pair(t, names)
		return c, k, nil
	})
	a, _, err := p.AddAddress(ctx, boss, ege.ID, "kurz.ege.com.tr")
	if err != nil {
		t.Fatal(err)
	}
	before := len(here.Engine.Calls("site.apply"))
	id <- a.ID
	p.Wait(10 * time.Second)
	if n := len(here.Engine.Calls("site.apply")) - before; n != 0 {
		t.Error("the signpost of an address that is gone was put up")
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "addresses", a.Name+".key")); !errors.Is(err, os.ErrNotExist) {
		t.Error("its key stays")
	}
}

// The doctor misses a way to the panel that is gone on the server and sets it up again, and it tells of a certificate that
// could not be renewed.
func TestDoctorAndAddresses(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss, ege := who(t, "bora@panel.example"), who(t, "ege@ajans.example")
	orders := 0
	p.Pretend(t, func(string) bool { return true }, func(names []string) (string, string, error) {
		if names[0] == "yol.ege.com.tr" {
			orders++
		}
		c, k := pair(t, names)
		return c, k, nil
	})
	a, task, err := p.AddAddress(ctx, boss, ege.ID, "yol.ege.com.tr")
	do(t, err)
	_, err = wait(t, boss, task)
	do(t, err)
	defer func() { do(t, p.RemoveAddress(ctx, boss, a.ID)) }()
	usual := here.Engine.Answers["doctor.look"]
	defer func() { here.Engine.On("doctor.look", usual) }()
	here.Engine.Say("doctor.look", []core.Finding{})
	name := fmt.Sprintf("address:%d", a.ID)
	look := func() *core.Finding {
		t.Helper()
		all, err := p.Doctor(ctx, boss, 1)
		do(t, err)
		for _, f := range all {
			if f.ID == name {
				return &f
			}
		}
		return nil
	}
	if f := look(); f != nil {
		t.Errorf("nothing is wrong with it: %+v", f)
	}
	asked := here.Engine.Calls("doctor.look")
	if in := string(asked[len(asked)-1].In); !strings.Contains(in, fmt.Sprint(core.Signposts+a.ID)) {
		t.Errorf("the engine would call it a leftover: %s", in)
	}

	here.Engine.Say("doctor.look", []core.Finding{{ID: fmt.Sprintf("%s%d", core.LostSite, core.Signposts+a.ID), Site: core.Signposts + a.ID, State: core.Sick}})
	if f := look(); f == nil || f.State != core.Sick || f.Fix == nil || f.Alone || f.Link != fmt.Sprintf("/signin/%d", a.ID) || !strings.Contains(f.Title.EN, a.Name) {
		t.Fatalf("a way that is gone: %+v", f)
	}
	before := len(here.Engine.Calls("site.apply"))
	id, err := p.Repair(ctx, boss, 1, []string{name})
	do(t, err)
	_, err = wait(t, boss, id)
	do(t, err)
	if all := here.Engine.Calls("site.apply"); len(all) != before+1 || !strings.Contains(string(all[before].In), a.Name) || orders != 1 {
		t.Errorf("%d sites were set up with %d certificates", len(all)-before, orders)
	}

	here.Engine.Say("doctor.look", []core.Finding{})
	_, err = p.DB.ExecContext(ctx, `UPDATE addresses SET cert_error = ? WHERE id = ?`, "no answer\nyanıt yok", a.ID)
	do(t, err)
	if f := look(); f == nil || f.State != core.Warn || !f.Alone || f.Why.EN != "no answer" {
		t.Errorf("a certificate that could not be renewed: %+v", f)
	}
}

// The right to add addresses can also come with a package. When the reseller goes, the addresses go too.
func TestAddressPackage(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	p.Pretend(t, func(string) bool { return true }, func(names []string) (string, string, error) {
		c, k := pair(t, names)
		return c, k, nil
	})
	boss := who(t, "bora@panel.example")
	l := stand.Small
	l.Customers, l.Addresses = 5, true
	plan, err := p.SavePlan(ctx, boss, panel.Plan{Name: "With an address", Role: panel.Reseller, Limits: l})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddPerson(ctx, boss, panel.NewPerson{Role: panel.Reseller, Email: "ada@web.example", Name: "Ada", Account: "ada", Password: stand.Password, Plan: plan}); err != nil {
		t.Fatal(err)
	}
	ada := who(t, "ada@web.example")
	a, _, err := p.AddAddress(ctx, ada, ada.ID, "panel.ada.example")
	if err != nil {
		t.Fatalf("the package does not give the right: %v", err)
	}
	p.Wait(10 * time.Second)
	ege := who(t, "ege@ajans.example")
	for what, err := range map[string]error{
		"add for them": func() error { _, _, err := p.AddAddress(ctx, ege, ada.ID, "x.ada.example"); return err }(),
		"see it":       func() error { _, err := p.Address(ctx, ege, a.ID); return err }(),
		"check it":     func() error { _, err := p.CheckAddress(ctx, ege, a.ID); return err }(),
		"remove it":    p.RemoveAddress(ctx, ege, a.ID),
		"set Google":   p.SetGoogle(ctx, ege, a.ID, "1-x.apps.googleusercontent.com", "sample-secret", true),
		"see Google":   func() error { _, err := p.GoogleOf(ctx, ege, a.ID); return err }(),
		"the panel":    p.SetGoogle(ctx, ege, 0, "1-x.apps.googleusercontent.com", "sample-secret", true),
		"their name":   p.SetBrand(ctx, ege, ada.ID, "x"),
		"their logo":   p.DropLogo(ctx, ege, ada.ID),
		"their duty":   p.SetCustomerDuty(ctx, ege, ada.ID, true),
	} {
		if err == nil {
			t.Errorf("another reseller may: %s", what)
		}
	}
	if _, err := p.RemovePerson(ctx, boss, ada.ID, ada.Account, false); err != nil {
		t.Fatal(err)
	}
	p.Wait(10 * time.Second)
	if _, err := p.Address(ctx, boss, a.ID); err == nil {
		t.Error("the address outlives the reseller")
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "addresses", "panel.ada.example.crt")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the certificate outlives the reseller")
	}
}

// Whoever finds an app password must not be able to turn it into a way in: a program changes nothing about signing in, not
// even when it knows the password. The same goes for somebody who only looks after the account.
func TestSignInIsForThePerson(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss, ege, defne, selin := who(t, "bora@panel.example"), who(t, "ege@ajans.example"), who(t, "defne@kahve.example"), who(t, "selin@butik.example")
	all, err := p.Addresses(ctx, ege)
	if err != nil || len(all) == 0 {
		t.Fatal(err)
	}
	id, before := all[0].ID, p.Reseller(ctx, ege.ID)
	v := panel.Visit{IP: "192.0.2.9", Agent: "test", Entrance: p.EntranceAt(ctx, "panel.ajans.example:8443", true)}
	token := func(u *panel.User) *panel.User {
		t.Helper()
		secret, err := p.AddToken(ctx, u, "AI", false)
		if err != nil {
			t.Fatal(err)
		}
		x, err := p.ByToken(ctx, secret, "192.0.2.9")
		if err != nil || x.Via == "" {
			t.Fatalf("the app password: %+v %v", x, err)
		}
		return x
	}
	as := func(u *panel.User) *panel.User { x := *u; x.By = boss; return &x }
	for how, u := range map[string]func(*panel.User) *panel.User{"a program": token, "somebody signed in as them": as} {
		person, reseller := u(defne), u(ege)
		for what, err := range map[string]error{
			"start a passkey":    func() error { _, err := p.StartPasskey(ctx, person, v.Entrance, stand.Password); return err }(),
			"add a passkey":      func() error { _, err := p.AddPasskey(ctx, person, v.Entrance, "x", auth.Made{}); return err }(),
			"rename a passkey":   p.RenamePasskey(ctx, person, 1, "x"),
			"remove a passkey":   p.RemovePasskey(ctx, person, 1, stand.Password),
			"make new codes":     func() error { _, err := p.NewCodes(ctx, person, stand.Password); return err }(),
			"start an app":       func() error { _, err := p.StartTOTP(ctx, person, "x"); return err }(),
			"stop the app":       p.StopTOTP(ctx, person, stand.Password),
			"connect Google":     func() error { _, _, err := p.ConnectGoogle(ctx, person, v, stand.Password); return err }(),
			"disconnect Google":  p.DropGoogle(ctx, person, stand.Password),
			"add an address":     func() error { _, _, err := p.AddAddress(ctx, reseller, ege.ID, "p.ajans.example"); return err }(),
			"check an address":   func() error { _, err := p.CheckAddress(ctx, reseller, id); return err }(),
			"remove an address":  p.RemoveAddress(ctx, reseller, id),
			"set up Google":      p.SetGoogle(ctx, reseller, id, "1-x.apps.googleusercontent.com", "sample-secret", true),
			"switch Google off":  p.StopGoogle(ctx, reseller, id),
			"change the name":    p.SetBrand(ctx, reseller, ege.ID, "x"),
			"change the logo":    p.SetLogo(ctx, reseller, ege.ID, []byte("x")),
			"drop the logo":      p.DropLogo(ctx, reseller, ege.ID),
			"change the duty":    p.SetCustomerDuty(ctx, reseller, ege.ID, true),
			"drop a second step": p.DropSecond(ctx, reseller, selin.ID),
		} {
			if err == nil || core.AsError(err).Status != 409 {
				t.Errorf("%s may %s: %v", how, what, err)
			}
		}
	}
	program := token(boss)
	for what, err := range map[string]error{"let a reseller add addresses": p.LetAdd(ctx, program, ege.ID, true), "change the duty of everybody": p.SetDuty(ctx, program, "all"), "set up Google for the panel": p.SetGoogle(ctx, program, 0, "1-x.apps.googleusercontent.com", "sample-secret", false)} {
		if err == nil || core.AsError(err).Status != 409 {
			t.Errorf("a program of the administrator may %s: %v", what, err)
		}
	}
	if after := p.Reseller(ctx, ege.ID); after != before || p.Duty(ctx) != "" {
		t.Errorf("something changed: %+v %q", after, p.Duty(ctx))
	}
}
