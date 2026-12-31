package web_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/wire"
)

// guest is a browser at one of the names of the panel, which all lead to the same encrypted server.
type guest struct {
	*testing.T
	*http.Client
	base  string
	token string // an app password instead of a session
}

var (
	secure *httptest.Server
	many   int
)

// address is another one each time, so that the brakes against guessing do not stop the tests.
func address() string {
	many++
	return fmt.Sprintf("10.%d.%d.7", many/250, many%250)
}

// from puts the address of a guest where the panel looks for it.
type from struct {
	http.RoundTripper
	ip string
}

func (f from) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Test-From", f.ip)
	return f.RoundTripper.RoundTrip(r)
}

func at(t *testing.T, name string) guest {
	t.Helper()
	if secure == nil {
		secure = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = r.Header.Get("X-Test-From") + ":1"
			here.Web.Handler().ServeHTTP(w, r)
		}))
	}
	jar, _ := cookiejar.New(nil)
	dial := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); strings.HasSuffix(host, ".example") {
			addr = secure.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	t.Cleanup(dial.CloseIdleConnections)
	return guest{t, &http.Client{Jar: jar, Transport: from{dial, address()}}, "https://" + name + ":8443", ""}
}

func (g guest) call(method, path, in string, out any) (int, string) {
	g.Helper()
	req, _ := http.NewRequest(method, g.base+path, strings.NewReader(in))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	res, err := g.Do(req)
	if err != nil {
		g.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			g.Fatalf("%s: %v in %s", path, err, raw)
		}
	}
	return res.StatusCode, string(raw)
}

func (g guest) page(path string) (int, string, string) {
	g.Helper()
	res, err := g.Get(g.base + path)
	if err != nil {
		g.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.Path, string(raw)
}

func (g guest) form(path string, v url.Values) (int, string, string) {
	g.Helper()
	res, err := g.PostForm(g.base+path, v)
	if err != nil {
		g.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.Path, string(raw)
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

// somebody finds a person of the sample, or makes one.
func somebody(t *testing.T, email string) *panel.User {
	t.Helper()
	p, ctx := here.Panel, context.Background()
	root, err := p.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if email == root.Email {
		root.Session, root.IP = "test", "192.0.2.77"
		return root
	}
	all, err := p.People(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if x.Email == email {
			u, err := p.Person(ctx, root, x.ID)
			if err != nil {
				t.Fatal(err)
			}
			u.Session, u.IP = "test", "192.0.2.77"
			return &u
		}
	}
	t.Fatalf("nobody is called %s", email)
	return nil
}

func made(t *testing.T, by *panel.User, role, email string) *panel.User {
	t.Helper()
	p, ctx := here.Panel, context.Background()
	plans, err := p.Plans(ctx, by)
	if err != nil {
		t.Fatal(err)
	}
	if by.Role == panel.Reseller && len(plans) == 0 {
		if _, err := p.SavePlan(ctx, by, panel.Plan{Name: "Small", Limits: stand.Small}); err != nil {
			t.Fatal(err)
		}
		plans, _ = p.Plans(ctx, by)
	}
	in := panel.NewPerson{Role: role, Email: email, Name: "Somebody", Password: stand.Password, Locale: "en"}
	for _, pl := range plans {
		if pl.Role == role && (by.Role != panel.Reseller || reflect.DeepEqual(pl.Limits, stand.Small)) {
			in.Plan = pl.ID
		}
	}
	if _, err := p.AddPerson(ctx, by, in); err != nil {
		t.Fatal(err)
	}
	return somebody(t, email)
}

func visit(host string) panel.Visit {
	return panel.Visit{IP: address(), Agent: "test", Entrance: here.Panel.EntranceAt(context.Background(), host+":8443", true)}
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return core.AsError(err).Code
}

// withKey gives somebody a passkey at an address.
func withKey(t *testing.T, u *panel.User, v panel.Visit, d *stand.Device) []string {
	t.Helper()
	q, err := here.Panel.StartPasskey(context.Background(), u, v.Entrance, stand.Password)
	if err != nil {
		t.Fatal(err)
	}
	d.Origin = v.Entrance.Origin
	codes, err := here.Panel.AddPasskey(context.Background(), u, v.Entrance, "phone", d.Make(q))
	if err != nil {
		t.Fatal(err, errors.Unwrap(core.AsError(err)))
	}
	return codes
}

func TestPasskeys(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss := somebody(t, "bora@panel.example")
	v := visit("main.example")
	in := func(d *stand.Device) (string, error) {
		v := visit("main.example")
		q, err := p.AskPasskey(ctx, v, "")
		if err != nil {
			t.Fatal(err)
		}
		return p.PasskeyIn(ctx, v, d.Use(q))
	}
	for i, alg := range []int64{-7, -8, -257} {
		u := made(t, boss, panel.Customer, fmt.Sprintf("key%d@example.com", i))
		d := &stand.Device{Alg: alg}
		if codes := withKey(t, u, v, d); len(codes) != 10 {
			t.Errorf("%d recovery codes come with the first passkey", len(codes))
		}
		token, err := in(d)
		if err != nil {
			t.Fatalf("a passkey with %d does not open the panel: %v", alg, err)
		}
		if me, err := p.BySession(ctx, token, "10.0.0.1"); err != nil || me.ID != u.ID || !me.TwoFactor || me.Phone || me.Passkeys != 1 {
			t.Errorf("it opens the panel for somebody else: %+v %v", me, err)
		}
	}

	u := made(t, boss, panel.Customer, "keys@example.com")
	bad := map[string]func(d *stand.Device){
		"another origin":        func(d *stand.Device) { d.Origin = "https://main.example.evil.example:8443" },
		"without encryption":    func(d *stand.Device) { d.Origin = "http://main.example:8443" },
		"another port":          func(d *stand.Device) { d.Origin = "https://main.example" },
		"another name":          func(d *stand.Device) { d.Host = "evil.example" },
		"inside another page":   func(d *stand.Device) { d.Cross = true },
		"nobody touched it":     func(d *stand.Device) { d.Flags = 4 },
		"nobody was checked":    func(d *stand.Device) { d.Flags = 1 },
		"flags that disagree":   func(d *stand.Device) { d.Flags = 1 | 4 | 16 },
		"another kind of reply": func(d *stand.Device) { d.Kind = "payment.get" },
	}
	for name, spoil := range bad {
		d := &stand.Device{Origin: v.Entrance.Origin}
		spoil(d)
		q, err := p.StartPasskey(ctx, u, v.Entrance, stand.Password)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.AddPasskey(ctx, u, v.Entrance, "x", d.Make(q)); err == nil {
			t.Errorf("a new passkey is taken: %s", name)
		}
	}
	good := &stand.Device{}
	withKey(t, u, v, good)
	for name, spoil := range bad {
		d := *good
		spoil(&d)
		if _, err := in(&d); code(err) != "wrong_passkey" {
			t.Errorf("a passkey opens the panel: %s: %v", name, err)
		}
	}

	// One question, one answer
	q, _ := p.StartPasskey(ctx, u, v.Entrance, stand.Password)
	d := &stand.Device{Origin: v.Entrance.Origin}
	m := d.Make(q)
	if _, err := p.AddPasskey(ctx, somebody(t, "key0@example.com"), v.Entrance, "x", m); err == nil {
		t.Error("the question of one person is answered by another one")
	}
	if _, err := p.AddPasskey(ctx, u, v.Entrance, "x", m); err == nil {
		t.Error("a question is good for two tries")
	}
	ask, _ := p.AskPasskey(ctx, v, "")
	shown := good.Use(ask)
	if _, err := p.PasskeyIn(ctx, v, shown); err != nil {
		t.Errorf("the passkey does not work: %v", err)
	}
	if _, err := p.PasskeyIn(ctx, v, shown); err == nil {
		t.Error("an answer works twice")
	}
	other := good.Use(panel.PasskeyQuestion{Challenge: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), Host: v.Entrance.Host})
	if _, err := p.PasskeyIn(ctx, v, other); err == nil {
		t.Error("an answer to a question nobody asked works")
	}
	ask, _ = p.AskPasskey(ctx, v, "")
	shown = good.Use(ask)
	here.Later.Store(int64(6 * time.Minute))
	_, err := p.PasskeyIn(ctx, v, shown)
	here.Later.Store(0)
	if err == nil {
		t.Error("an answer after six minutes works")
	}
	ask, _ = p.AskPasskey(ctx, v, "")
	shown = good.Use(ask)
	raw, _ := base64.RawURLEncoding.DecodeString(shown.Data)
	raw[36] += 7
	shown.Data = base64.RawURLEncoding.EncodeToString(raw)
	if _, err := p.PasskeyIn(ctx, v, shown); err == nil {
		t.Error("data that was changed after signing works")
	}

	// A copy counts backwards
	if _, err := in(good); err != nil {
		t.Error(err)
	}
	copied := *good
	copied.Count -= 3
	if _, err := in(&copied); code(err) != "wrong_passkey" {
		t.Errorf("a copied passkey works: %v", err)
	}
	if list, _ := p.Activity(ctx, u, 5); len(list) == 0 || list[0].Action != "login.copied" {
		t.Error("the activity log says nothing about the copy")
	}

	// At another name it is unknown, even if a device signs for it
	w := visit("other.example")
	ask, _ = p.AskPasskey(ctx, w, "")
	there := *good
	there.Origin = w.Entrance.Origin
	if _, err := p.PasskeyIn(ctx, w, there.Use(ask)); code(err) != "wrong_passkey" {
		t.Errorf("a passkey works at another name: %v", err)
	}
	// Numbers have no passkeys
	if _, err := p.AskPasskey(ctx, visit("192.0.2.4"), ""); err == nil {
		t.Error("a passkey is asked for at a number")
	}
	if _, err := p.StartPasskey(ctx, u, visit("192.0.2.4").Entrance, stand.Password); err == nil {
		t.Error("a passkey is made at a number")
	}

	// Removing asks for the password
	list, _ := p.Passkeys(ctx, u)
	if err := p.RemovePasskey(ctx, u, list[0].ID, "wrong-password-1"); err == nil {
		t.Error("a passkey is removed without the password")
	}
	if err := p.RemovePasskey(ctx, somebody(t, "key1@example.com"), list[0].ID, stand.Password); code(err) != "not_found" {
		t.Errorf("the passkey of somebody else: %v", err)
	}
	if err := p.RemovePasskey(ctx, u, list[0].ID, stand.Password); err != nil {
		t.Fatal(err)
	}
	if _, err := in(good); err == nil {
		t.Error("a passkey that was removed still works")
	}
	if u = somebody(t, u.Email); u.TwoFactor || p.CodesLeft(ctx, u) != 0 {
		t.Error("the second step or its codes stayed after the last passkey went")
	}
}

func TestSecondStep(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss := somebody(t, "bora@panel.example")
	v := visit("main.example")
	u, other := made(t, boss, panel.Customer, "two@example.com"), made(t, boss, panel.Customer, "three@example.com")
	mine, theirs := &stand.Device{}, &stand.Device{}
	codes := withKey(t, u, v, mine)
	withKey(t, other, v, theirs)
	half := func(v panel.Visit) *panel.NeedSecond {
		t.Helper()
		_, err := p.SignIn(ctx, v, panel.Login{Email: u.Email, Password: stand.Password, Next: "/mail"})
		var n *panel.NeedSecond
		if !errors.As(err, &n) || n.Half == "" || code(err) != "code_needed" {
			t.Fatalf("the second step is not asked for: %v", err)
		}
		return n
	}
	n := half(v)
	if n.Phone || !n.Passkey {
		t.Errorf("wrong ways are offered: %+v", n)
	}
	q, err := p.AskPasskey(ctx, v, n.Half)
	if err != nil || len(q.Have) != 1 || q.Have[0] != mine.ID() {
		t.Fatalf("the wrong passkeys are asked for: %+v %v", q, err)
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half, "", ptr(theirs.Use(q))); err == nil {
		t.Error("the passkey of somebody else is a second step")
	}
	q, _ = p.AskPasskey(ctx, v, n.Half)
	if token, next, err := p.FinishHalf(ctx, v, n.Half, "", ptr(mine.Use(q))); err != nil || token == "" || next != "/mail" {
		t.Errorf("the second step does not work: %q %v", next, err)
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half, "", nil); err == nil {
		t.Error("no second step is a second step")
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half, "nonsense", nil); code(err) != "wrong_code" {
		t.Errorf("a wrong code: %v", err)
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half, codes[0], nil); err != nil {
		t.Errorf("a recovery code does not work: %v", err)
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half, codes[0], nil); err == nil {
		t.Error("a recovery code works twice")
	}
	if _, _, err := p.FinishHalf(ctx, visit("panel.ajans.example"), n.Half, codes[1], nil); code(err) != "too_late" {
		t.Errorf("a ticket works at another address: %v", err)
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half+"x", codes[1], nil); code(err) != "too_late" {
		t.Errorf("a changed ticket works: %v", err)
	}
	// At another name the passkey cannot be used, and the page says so
	far := half(visit("other.example"))
	if far.Passkey || !strings.Contains(far.Why.Msg.EN, "main.example") {
		t.Errorf("at another name: %+v", far)
	}
	// New codes end the old ones
	u = somebody(t, u.Email)
	fresh, err := p.NewCodes(ctx, u, stand.Password)
	if err != nil || len(fresh) != 10 {
		t.Fatal(err)
	}
	if _, err := p.NewCodes(ctx, u, "wrong-password-1"); err == nil {
		t.Error("new codes come without the password")
	}
	if _, _, err := p.FinishHalf(ctx, v, half(v).Half, codes[1], nil); err == nil {
		t.Error("an old recovery code still works")
	}
	if _, _, err := p.FinishHalf(ctx, v, half(v).Half, fresh[1], nil); err != nil {
		t.Errorf("a new recovery code does not work: %v", err)
	}
	// A new password ends what began with the old one, and so does time
	n = half(v)
	if err := p.ResetPassword(ctx, u.Email, "another-password-7", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.FinishHalf(ctx, v, n.Half, fresh[2], nil); code(err) != "too_late" {
		t.Errorf("a ticket survives a new password: %v", err)
	}
	if err := p.ResetPassword(ctx, u.Email, stand.Password, false); err != nil {
		t.Fatal(err)
	}
	n = half(v)
	here.Later.Store(int64(11 * time.Minute))
	_, _, err = p.FinishHalf(ctx, v, n.Half, fresh[2], nil)
	here.Later.Store(0)
	if code(err) != "too_late" {
		t.Errorf("a ticket works after eleven minutes: %v", err)
	}
	// Whoever is root on the server can take it all away
	if err := p.ResetPassword(ctx, u.Email, stand.Password, true); err != nil {
		t.Fatal(err)
	}
	if u = somebody(t, u.Email); u.TwoFactor || p.CodesLeft(ctx, u) != 0 {
		t.Error("the second step is still there")
	}
}

func ptr[T any](v T) *T { return &v }

// google puts a pretend Google behind an address of the panel, or behind the panel itself (0).
func google(t *testing.T, address int64, byMail bool) *stand.Google {
	t.Helper()
	p, ctx := here.Panel, context.Background()
	g := stand.NewGoogle()
	s := httptest.NewServer(g)
	g.URL = s.URL
	old := p.Google
	p.Google = g.Issuer()
	boss := somebody(t, "bora@panel.example")
	if address == 0 {
		if err := p.SetSetting(ctx, "hostname:1", "main.example"); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.SetGoogle(ctx, boss, address, g.Client, g.Secret, byMail); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Google = old
		_ = p.StopGoogle(ctx, boss, address)
		_ = p.SetSetting(ctx, "hostname:1", "")
		s.Close()
	})
	return g
}

func addressOf(t *testing.T, name string) panel.Address {
	t.Helper()
	all, err := here.Panel.Addresses(context.Background(), somebody(t, "bora@panel.example"))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no address %s", name)
	return panel.Address{}
}

func who(email string, more ...any) map[string]any {
	_, domain, _ := strings.Cut(email, "@")
	m := map[string]any{"sub": "sub of " + email, "email": email, "email_verified": true, "hd": domain}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i].(string)] = more[i+1]
	}
	return m
}

func TestGoogle(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	g := google(t, 0, true) // by mail is never on for the panel itself
	boss := somebody(t, "bora@panel.example")
	u := made(t, boss, panel.Customer, "gina@example.com")

	// Nobody comes in without connecting first, not even with the same address
	b := at(t, "main.example")
	if _, _, body := b.page("/login"); !strings.Contains(body, `href="/login/google?next=`) {
		t.Error("the sign-in page does not offer Google")
	}
	if _, _, body := at(t, "elsewhere.example").page("/login"); strings.Contains(body, `/login/google`) {
		t.Error("another name of the server offers Google, where the way back would fail")
	}
	g.Who = who("gina@example.com")
	if status, path, body := b.page("/login/google"); status != 401 || path != "/login/google/back" || !strings.Contains(body, "not connected") {
		t.Errorf("an account that is not connected: %d %s", status, path)
	}

	// Connecting asks for the password
	if c, _ := b.call("POST", "/login", js(map[string]string{"email": u.Email, "password": stand.Password}), nil); c != 200 {
		t.Fatalf("sign-in: %d", c)
	}
	if c, _ := b.call("POST", "/account/google", `{"password":"wrong-password-1"}`, nil); c < 400 {
		t.Error("Google is connected without the password")
	}
	var done struct {
		Go string `json:"go"`
	}
	if c, body := b.call("POST", "/account/google", js(map[string]string{"password": stand.Password}), &done); c != 200 || !strings.HasPrefix(done.Go, g.URL+"/auth?") {
		t.Fatalf("connecting: %d %s", c, body)
	}
	res, err := b.Get(done.Go)
	if err != nil || res.Request.URL.Path != "/account" {
		t.Fatalf("after Google: %v %v", res.Request.URL, err)
	}
	if l := p.GoogleLinkOf(ctx, u); l == nil || l.Email != "gina@example.com" {
		t.Fatalf("not connected: %+v", l)
	}
	if g.Asked.Get("code_verifier") == "" || g.Asked.Get("redirect_uri") != "https://main.example:8443/login/google/back" {
		t.Errorf("the code is changed without a proof: %v", g.Asked)
	}

	// Now it opens the panel, and next is kept on this panel
	b = at(t, "main.example")
	if status, path, _ := b.page("/login/google?next=/mail"); status != 200 || path != "/mail" {
		t.Errorf("Google does not open the panel: %d %s", status, path)
	}
	b = at(t, "main.example")
	if _, path, _ := b.page("/login/google?next=" + url.QueryEscape("//evil.example/x")); path != "/" {
		t.Errorf("Google leads to %s", path)
	}

	// Somebody else cannot take the same Google account
	other := made(t, boss, panel.Customer, "hans@example.com")
	b = at(t, "main.example")
	b.call("POST", "/login", js(map[string]string{"email": other.Email, "password": stand.Password}), nil)
	b.call("POST", "/account/google", js(map[string]string{"password": stand.Password}), &done)
	if res, _ := b.Get(done.Go); res.StatusCode != 409 {
		t.Errorf("one Google account opens two accounts: %d", res.StatusCode)
	}

	// The second step is still asked for
	d := &stand.Device{}
	codes := withKey(t, u, visit("main.example"), d)
	b = at(t, "main.example")
	if _, path, body := b.page("/login/google?next=/mail"); path != "/login/second" || !strings.Contains(body, "data-passkey") {
		t.Fatalf("no second step after Google: %s", path)
	}
	if status, _, _ := b.page("/mail"); status != 200 {
		t.Errorf("%d", status)
	}
	if _, path, _ := b.page("/mail"); path != "/login" {
		t.Errorf("half a sign-in opens %s", path)
	}
	if _, path, _ := b.form("/login/second", url.Values{"code": {codes[0]}}); path != "/mail" {
		t.Errorf("the second step leads to %s", path)
	}

	// What can go wrong on the way
	stranger, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	set := func(k string, v any) func(c, h map[string]any) {
		return func(c, _ map[string]any) { c[k] = v }
	}
	for name, spoil := range map[string]func(c, h map[string]any){
		"another issuer":       set("iss", "https://accounts.google.com.evil.example"),
		"for another program":  set("aud", "other.apps.googleusercontent.com"),
		"for several programs": set("aud", []string{g.Client, "other.apps.googleusercontent.com"}),
		"asked by another one": set("azp", "other.apps.googleusercontent.com"),
		"another nonce":        set("nonce", "x"),
		"no nonce":             set("nonce", nil),
		"too old":              set("exp", time.Now().Add(-time.Hour).Unix()),
		"from the future":      set("iat", time.Now().Add(time.Hour).Unix()),
		"nobody":               set("sub", ""),
		"no signature":         func(_, h map[string]any) { h["alg"] = "none" },
		"another way to sign":  func(_, h map[string]any) { h["alg"] = "HS256" },
		"an unknown key":       func(_, h map[string]any) { h["kid"] = "two" },
	} {
		g.Change = spoil
		b := at(t, "main.example")
		if status, path, _ := b.page("/login/google"); path != "/login/google/back" || status < 400 {
			t.Errorf("%s: %d %s", name, status, path)
		}
	}
	g.Change = nil
	g.Sign = stranger
	if status, path, _ := at(t, "main.example").page("/login/google"); status < 400 {
		t.Errorf("signed by somebody else: %d %s", status, path)
	}
	g.Sign = nil

	// The state belongs to one browser and is good for one try
	v := visit("main.example")
	to, ticket, err := p.StartGoogle(ctx, v, "/")
	if err != nil {
		t.Fatal(err)
	}
	stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	follow := func(to string) url.Values {
		res, err := stop.Get(to)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := res.Location()
		return u.Query()
	}
	q := follow(to)
	_, second, _ := p.StartGoogle(ctx, v, "/")
	try := func(v panel.Visit, ticket, state, answer string) string {
		_, err := p.BackFromGoogle(ctx, nil, v, ticket, state, answer, "")
		return code(err)
	}
	if c := try(v, second, q.Get("state"), q.Get("code")); c != "google_old" {
		t.Errorf("the state of another try: %q", c)
	}
	if c := try(v, ticket, "x", q.Get("code")); c != "google_old" {
		t.Errorf("a wrong state: %q", c)
	}
	if c := try(v, "", q.Get("state"), q.Get("code")); c != "google_old" {
		t.Errorf("no cookie: %q", c)
	}
	if c := try(visit("panel.ajans.example"), ticket, q.Get("state"), q.Get("code")); c != "google_old" {
		t.Errorf("at another address: %q", c)
	}
	if a, err := p.BackFromGoogle(ctx, nil, v, ticket, q.Get("state"), q.Get("code"), ""); err != nil || a.Half == "" {
		t.Errorf("the right way: %+v %v", a, err)
	}
	if c := try(v, ticket, q.Get("state"), q.Get("code")); c != "google_old" {
		t.Errorf("the same code twice: %q", c)
	}
	// A ticket for connecting is worth nothing without the session it began in
	to, ticket, err = p.ConnectGoogle(ctx, u, v, stand.Password)
	if err != nil {
		t.Fatal(err)
	}
	q = follow(to)
	if c := try(v, ticket, q.Get("state"), q.Get("code")); c != "google_old" {
		t.Errorf("connecting without a session: %q", c)
	}
	if _, err := p.BackFromGoogle(ctx, other, v, ticket, q.Get("state"), q.Get("code"), ""); code(err) != "google_old" {
		t.Errorf("connecting for somebody else: %v", err)
	}

	// Disconnecting asks for the password
	if err := p.DropGoogle(ctx, u, "wrong-password-1"); err == nil {
		t.Error("Google is disconnected without the password")
	}
	if err := p.DropGoogle(ctx, u, stand.Password); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := at(t, "main.example").page("/login/google"); status != 401 {
		t.Errorf("Google still opens the account: %d", status)
	}
	// The secret stays inside
	if _, body := bossAt(t).call("GET", "/signin/0", "", nil); strings.Contains(body, g.Secret) || !strings.Contains(body, g.Client) {
		t.Errorf("the page shows the secret or no client: %s", body)
	}
	if status, _, body := bossAt(t).page("/signin/0"); status != 200 || strings.Contains(body, g.Secret) {
		t.Error("the page shows the secret")
	}
}

func bossAt(t *testing.T) guest {
	t.Helper()
	b := at(t, "main.example")
	if c, body := b.call("POST", "/login", js(map[string]string{"email": "bora@panel.example", "password": stand.Password}), nil); c != 200 {
		t.Fatalf("the administrator cannot sign in: %d %s", c, body)
	}
	return b
}

// The first time by e-mail address: only for own customers, and only if Google runs the mailbox.
func TestGoogleByMail(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	a := addressOf(t, "panel.ajans.example")
	boss, ege := somebody(t, "bora@panel.example"), somebody(t, "ege@ajans.example")
	made(t, ege, panel.Customer, "mia@butik.example")
	made(t, ege, panel.Customer, "leo@gmail.com")
	made(t, boss, panel.Customer, "nora@firma.example")
	in := func(g *stand.Google, claims map[string]any) string {
		g.Who = claims
		_, path, _ := at(t, "panel.ajans.example").page("/login/google")
		return path
	}
	g := google(t, a.ID, false)
	if path := in(g, who("mia@butik.example")); path == "/" {
		t.Error("an e-mail address is enough although nobody switched that on")
	}
	if err := p.SetGoogle(ctx, ege, a.ID, g.Client, "", true); err != nil {
		t.Fatal(err)
	}
	for name, claims := range map[string]map[string]any{
		"not verified":                  who("mia@butik.example", "email_verified", false),
		"a mailbox Google does not run": who("mia@butik.example", "hd", ""),
		"another company at Google":     who("mia@butik.example", "hd", "evil.example"),
		"an administrator":              who("bora@panel.example"),
		"the reseller":                  who("ege@ajans.example"),
		"a customer of somebody else":   who("nora@firma.example"),
		"nobody we know":                who("nobody@butik.example"),
	} {
		if path := in(g, claims); path != "/login/google/back" {
			t.Errorf("%s gets to %s", name, path)
		}
	}
	if path := in(g, who("Mia@butik.example")); path != "/" {
		t.Errorf("the own customer gets to %s", path)
	}
	if path := in(g, who("leo@gmail.com", "hd", "")); path != "/" {
		t.Errorf("a customer with Gmail gets to %s", path)
	}
	// From now on the number counts and not the address
	if path := in(g, who("mia@butik.example", "sub", "somebody new")); path == "/" {
		t.Error("another Google account with the same address opens the account")
	}
	if path := in(g, who("other@elsewhere.example", "sub", "sub of Mia@butik.example")); path != "/" {
		t.Error("the connected account no longer works after its address changed")
	}
	if n, _ := p.People(ctx, boss, ""); len(n) == 0 {
		t.Error("nobody left")
	} else {
		for _, x := range n {
			if x.Email == "nobody@butik.example" {
				t.Error("Google made an account")
			}
		}
	}
}

// At the address of a reseller everybody else is unknown, whatever they try.
func TestOwnAddress(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss := somebody(t, "bora@panel.example")
	second := made(t, boss, panel.Reseller, "zeynep@web.example")
	made(t, second, panel.Customer, "kaya@web.example")
	login := func(email, password string) (int, string) {
		c, body := at(t, "panel.ajans.example").call("POST", "/login", js(map[string]string{"email": email, "password": password}), nil)
		return c, body
	}
	for _, email := range []string{"bora@panel.example", "ege@ajans.example", "selin@butik.example"} {
		if c, body := login(email, stand.Password); c != 200 {
			t.Errorf("%s cannot sign in: %d %s", email, c, body)
		}
	}
	unknown, answer := login("nobody@example.com", stand.Password)
	for _, email := range []string{"defne@kahve.example", "zeynep@web.example", "kaya@web.example"} {
		if c, body := login(email, stand.Password); c != unknown || body != answer {
			t.Errorf("%s gets another answer: %d %s", email, c, body)
		}
	}
	if c, body := login("selin@butik.example", "wrong-password-1"); c != unknown || body != answer {
		t.Errorf("a wrong password gets another answer: %d %s", c, body)
	}
	// Nor does a passkey help
	v := visit("panel.ajans.example")
	defne := somebody(t, "defne@kahve.example")
	d := &stand.Device{}
	withKey(t, defne, v, d)
	q, _ := p.AskPasskey(ctx, v, "")
	if _, err := p.PasskeyIn(ctx, v, d.Use(q)); code(err) != "wrong_passkey" {
		t.Errorf("a passkey opens the panel of a reseller for others: %v", err)
	}
	if err := p.DropSecond(ctx, boss, defne.ID); err != nil {
		t.Fatal(err)
	}
	// "Sign in as" still works there
	b := at(t, "panel.ajans.example")
	b.call("POST", "/login", js(map[string]string{"email": "ege@ajans.example", "password": stand.Password}), nil)
	selin := somebody(t, "selin@butik.example")
	if status, _, body := b.form(fmt.Sprintf("/customers/%d/enter", selin.ID), url.Values{}); status != 200 || !strings.Contains(body, "Selin") {
		t.Errorf("the reseller cannot look at the panel as the customer: %d", status)
	}

	// The page shows the name of the reseller and nothing of ours
	_, _, body := at(t, "panel.ajans.example").page("/login")
	if !strings.Contains(body, somebody(t, "ege@ajans.example").Name) || strings.Contains(body, "Gockpit") || strings.Contains(body, `class="logo"`) || strings.Contains(body, "favicon.svg") {
		t.Errorf("the page of the reseller looks like ours: %s", body)
	}
	if err := p.SetBrand(ctx, somebody(t, "ege@ajans.example"), somebody(t, "ege@ajans.example").ID, "Ege <Panel>"); err != nil {
		t.Fatal(err)
	}
	if _, _, body = at(t, "panel.ajans.example").page("/login"); !strings.Contains(body, "Ege &lt;Panel&gt;") {
		t.Error("the own name does not show")
	}
	if _, _, body = at(t, "main.example").page("/login"); strings.Contains(body, "Ege") || !strings.Contains(body, "Gockpit") {
		t.Error("the name of the reseller shows elsewhere")
	}
	_ = p.SetBrand(ctx, boss, somebody(t, "ege@ajans.example").ID, "")
}

func TestDuty(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss, ege := somebody(t, "bora@panel.example"), somebody(t, "ege@ajans.example")
	made(t, ege, panel.Customer, "olga@butik.example")
	b := at(t, "main.example")
	b.call("POST", "/login", js(map[string]string{"email": "olga@butik.example", "password": stand.Password}), nil)
	if c, _ := b.call("GET", "/sites", "", nil); c != 200 {
		t.Fatalf("%d", c)
	}
	token, err := p.AddToken(ctx, somebody(t, "olga@butik.example"), "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetCustomerDuty(ctx, ege, ege.ID, true); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.SetCustomerDuty(ctx, ege, ege.ID, false) }()
	if c, body := b.call("GET", "/sites", "", nil); c != 403 || !strings.Contains(body, "second_step_needed") {
		t.Errorf("the panel is open without the second step: %d", c)
	}
	if c, _ := b.call("POST", "/account/tokens", `{"name":"x"}`, nil); c != 403 {
		t.Errorf("a token is made without the second step: %d", c)
	}
	if _, path, body := b.page("/sites"); path != "/account/second" || !strings.Contains(body, "/account/2fa/start") {
		t.Errorf("the page leads to %s", path)
	}
	if req, _ := http.NewRequest("GET", b.base+"/sites", nil); true {
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := at(t, "main.example").Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Errorf("the token stopped working: %v", err)
		}
	}
	// The reseller themselves and customers of others are not meant
	for _, email := range []string{"ege@ajans.example", "defne@kahve.example"} {
		c := at(t, "main.example")
		c.call("POST", "/login", js(map[string]string{"email": email, "password": stand.Password}), nil)
		if n, _ := c.call("GET", "/sites", "", nil); n != 200 {
			t.Errorf("%s is held up too: %d", email, n)
		}
	}
	// "Sign in as" is not held up
	c := at(t, "main.example")
	c.call("POST", "/login", js(map[string]string{"email": "ege@ajans.example", "password": stand.Password}), nil)
	c.call("POST", fmt.Sprintf("/customers/%d/enter", somebody(t, "olga@butik.example").ID), "{}", nil)
	if n, _ := c.call("GET", "/sites", "", nil); n != 200 {
		t.Errorf("the reseller cannot look at the panel as the customer: %d", n)
	}

	var q struct {
		Data panel.PasskeyQuestion `json:"data"`
	}
	if n, body := b.call("POST", "/account/passkeys/start", js(map[string]string{"password": stand.Password}), &q); n != 200 {
		t.Fatalf("%d %s", n, body)
	}
	d := &stand.Device{Origin: b.base}
	m := d.Make(q.Data)
	var done struct {
		Show []struct{ Value string } `json:"show"`
	}
	if n, body := b.call("POST", "/account/passkeys", js(map[string]string{"name": "phone", "id": m.ID, "client": m.Client, "object": m.Object}), &done); n != 200 || len(done.Show) != 1 {
		t.Fatalf("%d %s", n, body)
	}
	if n, _ := b.call("GET", "/sites", "", nil); n != 200 {
		t.Errorf("the panel stays closed after the second step: %d", n)
	}
	// The last one cannot go as long as it is a duty
	olga := somebody(t, "olga@butik.example")
	keys, _ := p.Passkeys(ctx, olga)
	if err := p.RemovePasskey(ctx, olga, keys[0].ID, stand.Password); code(err) != "conflict" {
		t.Errorf("the last second step goes: %v", err)
	}

	// The administrator can want it from everybody, or from staff
	if err := p.SetDuty(ctx, ege, "all"); err == nil {
		t.Error("a reseller decides for the whole panel")
	}
	if err := p.SetDuty(ctx, boss, "staff"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.SetDuty(ctx, boss, "") }()
	if !p.Owes(ctx, ege) || !p.Owes(ctx, boss) || p.Owes(ctx, somebody(t, "defne@kahve.example")) {
		t.Error("the duty for staff is for the wrong people")
	}
	root, _ := p.Root(ctx)
	if p.Owes(ctx, root) {
		t.Error("the command line of the server is held up")
	}
	_ = p.SetDuty(ctx, boss, "all")
	if !p.Owes(ctx, somebody(t, "defne@kahve.example")) {
		t.Error("the duty for everybody leaves people out")
	}
}

func TestLogo(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	ege := somebody(t, "ege@ajans.example")
	img := image.NewNRGBA(image.Rect(0, 0, 1200, 300))
	for x := range 1200 {
		img.Set(x, 20, color.NRGBA{200, 40, 20, 255})
	}
	pack := func(f func(w io.Writer) error) []byte {
		var b bytes.Buffer
		if err := f(&b); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	good := pack(func(w io.Writer) error { return png.Encode(w, img) })
	huge := pack(func(w io.Writer) error { return png.Encode(w, image.NewGray(image.Rect(0, 0, 9000, 9000))) })
	for name, raw := range map[string][]byte{
		"nothing": nil, "text": []byte("<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>"), "half a picture": good[:len(good)/2],
		"a gif":     pack(func(w io.Writer) error { return gif.Encode(w, img, nil) }),
		"too large": append(bytes.Clone(good), make([]byte, panel.MostLogo)...), "too many dots": huge,
	} {
		if err := p.SetLogo(ctx, ege, ege.ID, raw); err == nil {
			t.Errorf("%s becomes a logo", name)
		}
	}
	hidden := append(bytes.Clone(good), "<script>alert(1)</script>"...)
	for name, raw := range map[string][]byte{"a jpeg": pack(func(w io.Writer) error { return jpeg.Encode(w, img, nil) }), "a png with more behind it": hidden} {
		if err := p.SetLogo(ctx, ege, ege.ID, raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := p.Logo(ctx, p.Reseller(ctx, ege.ID).Logo)
		if err != nil {
			t.Fatal(err)
		}
		c, kind, err := image.DecodeConfig(bytes.NewReader(out))
		if err != nil || kind != "png" || c.Width != 480 || c.Height != 120 || bytes.Contains(out, []byte("script")) {
			t.Errorf("%s: %s %+v %v", name, kind, c, err)
		}
	}
	// It stands on the page of the reseller, for everybody. Elsewhere only their own people see it.
	g := at(t, "panel.ajans.example")
	_, _, body := g.page("/login")
	src := regexp.MustCompile(`<img class="brand" src="([^"]+)"`).FindStringSubmatch(body)
	if src == nil {
		t.Fatal("no logo on the page")
	}
	if status, _, b := g.page(src[1]); status != 200 || !strings.HasPrefix(b, "\x89PNG") {
		t.Errorf("the logo: %d", status)
	}
	if status, _, b := at(t, "main.example").page("/login"); status != 200 || strings.Contains(b, "/brand/logo") {
		t.Errorf("the logo shows elsewhere: %d", status)
	}
	if status, _, _ := at(t, "main.example").page("/brand/logo"); status != 404 {
		t.Errorf("the panel itself has a logo: %d", status)
	}
	if err := p.DropLogo(ctx, ege, ege.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/brand/logo", src[1]} {
		if status, _, _ := g.page(path); status != 404 {
			t.Errorf("the logo is still at %s: %d", path, status)
		}
	}
}

// Letters about the ways in, and where their links lead for customers of a reseller.
func TestSignInLetters(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	port, in := postbox(t)
	if err := p.SetPost(ctx, nil, panel.Post{Host: "127.0.0.1", Port: port, From: "panel@example.com"}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.SetPost(ctx, nil, panel.Post{}) }()
	ege := somebody(t, "ege@ajans.example")
	u := made(t, ege, panel.Customer, "pia@butik.example")
	v := visit("panel.ajans.example")
	withKey(t, u, v, &stand.Device{})
	l := wait(t, in, "A passkey was added")
	if l.to != u.Email || !strings.Contains(l.plain, "https://panel.ajans.example:8443/account") || !strings.Contains(l.html, ege.Name) || strings.Contains(l.html, "Gockpit") {
		t.Errorf("the letter: %+v", l)
	}
	g := google(t, addressOf(t, "panel.ajans.example").ID, true)
	g.Who = who("pia@butik.example")
	at(t, "panel.ajans.example").page("/login/google")
	wait(t, in, "A Google account was connected")
	u = somebody(t, u.Email)
	keys, _ := p.Passkeys(ctx, u)
	if err := p.RemovePasskey(ctx, u, keys[0].ID, stand.Password); err != nil {
		t.Fatal(err)
	}
	wait(t, in, "Two-step sign-in was turned off")
	// Forgotten passwords: people of others get no letter from here, and the same answer
	_, mine := at(t, "panel.ajans.example").call("POST", "/forgot", `{"email":"pia@butik.example"}`, nil)
	if l := wait(t, in, "Choose a new password"); !strings.Contains(l.plain, "https://panel.ajans.example:8443/reset/") {
		t.Errorf("the link leads elsewhere: %s", l.plain)
	}
	_, theirs := at(t, "panel.ajans.example").call("POST", "/forgot", `{"email":"defne@kahve.example"}`, nil)
	if mine != theirs {
		t.Errorf("the answers differ: %s %s", mine, theirs)
	}
	quiet(t, in, "a person of somebody else")
}

func TestCertificates(t *testing.T) {
	p := here.Panel
	pair := func(at string, names ...string) {
		if _, err := wire.Certificate(at+".crt", at+".key", names, 1); err != nil {
			t.Fatal(err)
		}
	}
	pair(filepath.Join(p.Dir, "panel"), "main.example")
	dir := filepath.Join(p.Dir, "addresses")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pair(filepath.Join(dir, "own.example"), "own.example")
	name := func(ask string) string {
		c, err := here.Web.CertificateFor(ask)
		if err != nil {
			t.Fatal(err)
		}
		if c.Leaf == nil {
			t.Fatal("no leaf")
		}
		return c.Leaf.DNSNames[0]
	}
	for ask, want := range map[string]string{"own.example": "own.example", "OWN.example.": "own.example", "": "main.example", "unknown.example": "main.example", "../panel": "main.example", "..": "main.example", "own.example/../own.example": "main.example"} {
		if got := name(ask); got != want {
			t.Errorf("%q gets the certificate of %s", ask, got)
		}
	}
	for _, f := range []string{"own.example.crt", "own.example.key"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(5100 * time.Millisecond) // it looks at the files every five seconds
	if got := name("own.example"); got != "main.example" {
		t.Errorf("an address that was removed still has its certificate: %s", got)
	}
}

// A program with the app password of an administrator looks after customers, but it cannot make an administrator, take over
// another one, or lead the letters with new passwords to itself.
func TestProgramsAndAdministrators(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	bora := somebody(t, "bora@panel.example")
	other, err := p.AddPerson(ctx, bora, panel.NewPerson{Role: panel.Admin, Email: "ikinci@panel.example", Name: "Ikinci", Password: "Uzun-Bir-Parola-77"})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := p.AddToken(ctx, bora, "WHMCS", false)
	if err != nil {
		t.Fatal(err)
	}
	send := func(path, body string) int {
		req, _ := http.NewRequest("POST", site.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	at := "/customers/" + jsonID(other.ID)
	for path, body := range map[string]string{
		"/customers": `{"role":"admin","email":"sahte@panel.example","name":"Sahte","password":"Uzun-Bir-Parola-78"}`, at: `{"email":"sahte@panel.example","name":"Ikinci","password":"Uzun-Bir-Parola-78"}`,
		at + "/remove": `{"confirm":"` + other.Account + `"}`, at + "/invite": `{}`, "/settings/post": `{"host":"203.0.113.9","port":25,"from":"panel@evil.example"}`, "/servers/1/hostname": `{"hostname":"panel.evil.example"}`,
		"/backups/panel": `{}`, "/backups/panel/password": `{}`, "/backups/places": `{"kind":"s3","endpoint":"https://evil.example","bucket":"b","user":"u","password":"p"}`, "/backups/places/1": `{"when":"never"}`,
	} {
		if code := send(path, body); code != http.StatusForbidden {
			t.Errorf("a program with an app password at %s: %d", path, code)
		}
	}
	if now := somebody(t, "ikinci@panel.example"); now.ID != other.ID || p.Post(ctx).Host == "203.0.113.9" || p.Setting(ctx, "hostname:1") == "panel.evil.example" {
		t.Error("it was refused and happened all the same")
	}
	if code := send("/customers/"+jsonID(somebody(t, "selin@butik.example").ID), `{"email":"selin@butik.example","name":"Selin"}`); code != http.StatusOK {
		t.Errorf("a customer: %d", code) // that is what billing programs are for
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, other.ID); err != nil {
		t.Fatal(err)
	}
}

// A shop leads its customer on into the panel. The link stands for the password, once, and for nothing more.
func TestLinks(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	bora, selin := somebody(t, "bora@panel.example"), somebody(t, "selin@butik.example")
	plans, err := p.Plans(ctx, bora)
	if err != nil {
		t.Fatal(err)
	}
	plan := plans[slices.IndexFunc(plans, func(x panel.Plan) bool { return x.Role == panel.Customer })].ID
	olga, err := p.AddPerson(ctx, bora, panel.NewPerson{Role: panel.Customer, Email: "link@butik.example", Name: "Olga", Password: "Uzun-Bir-Parola-79", Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = p.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, olga.ID) }()
	made := func(u *panel.User, id int64) string {
		t.Helper()
		to, err := p.SignInLink(ctx, u, id)
		if err != nil {
			t.Fatal(err)
		}
		_, path, _ := strings.Cut(to, "/login/")
		return "/login/" + path
	}
	for name, bad := range map[string]struct {
		u  *panel.User
		id int64
	}{"an administrator": {bora, bora.ID}, "a customer for a neighbour": {&olga, selin.ID}, "a customer for themself": {&olga, olga.ID}} {
		if to, err := p.SignInLink(ctx, bad.u, bad.id); err == nil {
			t.Errorf("%s: %s", name, to)
		}
	}

	link := made(bora, olga.ID)
	b := at(t, "main.example")
	if status, path, body := b.page(link); status != 200 || path != "/" || !strings.Contains(body, "Olga") {
		t.Fatalf("%d %s", status, path)
	}
	if status, _, _ := at(t, "main.example").page(link); status != 401 {
		t.Errorf("a second time: %d", status)
	}
	old := made(bora, olga.ID)
	made(bora, olga.ID)
	if status, _, _ := at(t, "main.example").page(old); status != 401 {
		t.Errorf("an older one still works: %d", status)
	}

	// Who is signed in as somebody else is asked first, and the question does not use the link up.
	link = made(bora, selin.ID)
	status, path, body := b.page(link)
	if status != 200 || !strings.HasPrefix(path, "/login/link") || !strings.Contains(body, "Selin") || !strings.Contains(body, "Olga") {
		t.Fatalf("%d %s %s", status, path, body)
	}
	_, word, _ := strings.Cut(link, "word=")
	if status, path, body := b.form("/login/link", url.Values{"word": {word}}); status != 200 || path != "/" || !strings.Contains(body, "Selin") {
		t.Errorf("%d %s", status, path)
	}

	// The second step stays.
	if _, err := p.DB.ExecContext(ctx, `UPDATE users SET totp = 'x', totp_on = 1 WHERE id = ?`, olga.ID); err != nil {
		t.Fatal(err)
	}
	c := at(t, "main.example")
	if _, path, _ := c.page(made(bora, olga.ID)); path != "/login/second" {
		t.Errorf("without the second step: %s", path)
	}
	if _, path, _ := c.page("/sites"); !strings.HasPrefix(path, "/login") {
		t.Errorf("the link alone opened %s", path)
	}
}

// Programs with an app password change nothing about signing in, whichever address of the panel they try.
func TestProgramsAndSignIn(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	a := addressOf(t, "panel.ajans.example")
	one, owner := fmt.Sprintf("/signin/%d", a.ID), jsonID(a.User)
	selin := jsonID(somebody(t, "selin@butik.example").ID)
	bodies := map[string]string{
		"/account/2fa/start": `{}`, "/account/2fa/stop": `{"password":"` + stand.Password + `"}`, "/account/2fa/codes": `{"password":"` + stand.Password + `"}`, "/account/2fa/confirm": `{"code":"123456"}`,
		"/account/passkeys/start": `{"password":"` + stand.Password + `"}`, "/account/passkeys": `{"name":"x"}`, "/account/passkeys/:id": `{"name":"x"}`, "/account/passkeys/:id/remove": `{"password":"` + stand.Password + `"}`,
		"/account/google": `{"password":"` + stand.Password + `"}`, "/account/google/remove": `{"password":"` + stand.Password + `"}`,
		"/signin/addresses": `{"user":` + owner + `,"name":"p.ajans.example"}`, "/signin/:id/check": `{}`, "/signin/:id/remove": `{}`, "/signin/:id/google": `{"client":"1-x.apps.googleusercontent.com","secret":"sample-secret"}`, "/signin/:id/google/off": `{}`,
		"/signin/duty": `{"who":"all"}`, "/signin/customers": `{"user":` + owner + `,"on":true}`, "/signin/brand": `{"user":` + owner + `,"name":"x"}`, "/signin/logo/remove": `{"user":` + owner + `}`, "/signin/logo": "x",
		"/customers/:id/addresses": `{"on":false}`, "/customers/:id/second/remove": `{}`,
	}
	for _, r := range here.Web.Changes() { // a new one has to be thought of here
		for _, start := range []string{"/signin", "/account/2fa", "/account/passkeys", "/account/google", "/customers/:id/addresses", "/customers/:id/second"} {
			if _, ok := bodies[r]; strings.HasPrefix(r, start) && !ok {
				t.Errorf("nobody tried %s with an app password", r)
			}
		}
	}
	before, duty := js(p.Reseller(ctx, a.User)), p.Duty(ctx)
	for _, email := range []string{"bora@panel.example", "ege@ajans.example"} {
		u := somebody(t, email)
		secret, err := p.AddToken(ctx, u, "AI", false)
		if err != nil {
			t.Fatal(err)
		}
		g := at(t, "panel.ajans.example")
		for route, body := range bodies {
			path := strings.Replace(route, "/signin/:id", one, 1)
			path = strings.Replace(path, "/customers/:id/addresses", "/customers/"+owner+"/addresses", 1)
			path = strings.Replace(path, "/customers/:id", "/customers/"+selin, 1)
			path = strings.Replace(path, ":id", "1", 1)
			want := 409
			if u.Role != panel.Admin && (route == "/signin/duty" || route == "/customers/:id/addresses") {
				want = 403
			}
			g.token = secret
			method := "POST"
			if route == "/signin/logo" {
				method = "PUT"
			}
			if code, says := g.call(method, path, body, nil); code != want {
				t.Errorf("a program of %s at %s: %d %s", email, path, code, says)
			}
		}
	}
	if js(p.Reseller(ctx, a.User)) != before || p.Duty(ctx) != duty || addressOf(t, a.Name).ID != a.ID {
		t.Error("something changed")
	}
	// It may look, and a secret is not among what it sees.
	google(t, a.ID, false)
	g := at(t, "panel.ajans.example")
	g.token, _ = p.AddToken(ctx, somebody(t, "ege@ajans.example"), "AI", true)
	if code, body := g.call("GET", one, "", nil); code != 200 || !strings.Contains(body, "apps.googleusercontent.com") || strings.Contains(body, "sample-secret") {
		t.Errorf("a program that looks: %d %s", code, body)
	}
	// Nor does a package that lets resellers add addresses come from a program.
	boss := somebody(t, "bora@panel.example")
	boss.Via = "AI"
	if _, err := p.SavePlan(ctx, boss, panel.Plan{Role: panel.Reseller, Name: "x", Limits: core.Limits{Addresses: true, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1}}); core.AsError(err).Status != 409 {
		t.Errorf("a program makes such a package: %v", err)
	}
}

// An AI program gets the address of the reseller, and hears that it works there when the certificate of that address is real.
func TestAddressForPrograms(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	a := addressOf(t, "panel.ajans.example")
	if _, err := wire.Certificate(filepath.Join(p.Dir, "panel")+".crt", filepath.Join(p.Dir, "panel")+".key", []string{"main.example"}, 1); err != nil {
		t.Fatal(err)
	}
	mine := func(at guest, email string) (v struct {
		Address string
		Trusted bool
	}) {
		t.Helper()
		if code, body := at.call("POST", "/login", js(map[string]string{"email": email, "password": stand.Password}), nil); code != 200 {
			t.Fatal(email, code, body)
		}
		at.call("GET", "/ai", "", &v)
		return v
	}
	selin, ege, defne, boss := "selin@butik.example", "ege@ajans.example", "defne@kahve.example", "bora@panel.example"
	const theirs, home = "https://panel.ajans.example:8443/mcp", "https://main.example:8443/mcp"
	was := a.CertUntil
	until := func(n int64) {
		if _, err := p.DB.ExecContext(ctx, `UPDATE addresses SET cert_until = ? WHERE id = ?`, n, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	defer until(was)
	until(time.Now().Add(time.Hour).Unix())
	for email, want := range map[string]string{selin: theirs, ege: theirs, defne: home, boss: home} { // wherever they are at the moment
		if v := mine(at(t, "main.example"), email); v.Address != want || v.Trusted {
			t.Errorf("%s: %+v", email, v)
		}
	}
	file := filepath.Join(p.Dir, "addresses", a.Name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	crt, key := signed(t, a.Name)
	for end, raw := range map[string][]byte{".crt": crt, ".key": key} {
		if err := os.WriteFile(file+end, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(file + end)
	}
	if v := mine(at(t, "panel.ajans.example"), selin); v.Address != theirs || !v.Trusted {
		t.Errorf("with a certificate: %+v", v)
	}
	programs := at(t, "main.example")
	programs.token, _ = p.AddToken(ctx, somebody(t, selin), "AI", true)
	if _, body := programs.call("GET", "/api", "", nil); !strings.Contains(body, `"https://panel.ajans.example:8443"`) {
		t.Errorf("the description names another address: %.300s", body)
	}
	if v := mine(at(t, "main.example"), defne); v.Address != home || v.Trusted {
		t.Errorf("the panel has none: %+v", v)
	}
	until(1) // it ran out
	if v := mine(at(t, "main.example"), selin); v.Address != home {
		t.Errorf("an address that does not work: %+v", v)
	}
	if v := mine(at(t, "main.example"), ege); v.Address != home {
		t.Errorf("an address that does not work: %+v", v)
	}
}

// signed is a certificate somebody else vouches for.
func signed(t *testing.T, name string) (crt, key []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	office := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Office"}, NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	raw, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotAfter: time.Now().Add(time.Hour)}, office, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}
