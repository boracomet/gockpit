package panel_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand/live"
)

var here *live.Live

func TestMain(m *testing.M) {
	var err error
	if here, err = live.Start(context.Background(), 8443); err != nil {
		panic(err)
	}
	code := m.Run()
	here.Stop()
	os.Exit(code)
}

const server = "203.0.113.80" // the address of the stand-in

func person(t *testing.T, account string) *panel.User {
	t.Helper()
	root, err := here.Panel.Root(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{panel.Customer, panel.Admin} {
		all, err := here.Panel.People(t.Context(), root, role)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range all {
			if u.Account == account {
				return &u
			}
		}
	}
	t.Fatal(account)
	return nil
}

func do(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// wait follows a task to its end and returns its log.
func wait(t *testing.T, u *panel.User, id int64) (string, error) {
	t.Helper()
	for id > 0 {
		x, err := here.Panel.Task(t.Context(), u, id)
		do(t, err)
		if x.State == "failed" {
			return x.Log, errors.New(x.Error.EN)
		} else if x.State == "done" {
			return x.Log, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return "", nil
}

func add(t *testing.T, u *panel.User, domain string) panel.Site {
	t.Helper()
	m, err := here.Panel.AddSite(t.Context(), u, panel.NewSite{Domain: domain, Kind: core.KindStatic})
	do(t, err)
	if log, err := wait(t, u, m.Task); err != nil {
		t.Fatal(log, err)
	}
	s, err := here.Panel.Site(t.Context(), u, m.ID)
	do(t, err)
	t.Cleanup(func() { _ = here.Panel.RemoveSite(context.Background(), u, s.ID, s.Domain, true, true) })
	return s
}

func set(t *testing.T, u *panel.User, id int64, f func(*panel.CloudSwitches)) error {
	t.Helper()
	task, err := here.Panel.SetSiteCloud(t.Context(), u, id, func(in *panel.CloudSwitches) error { f(in); return nil })
	if err != nil {
		return err
	}
	_, err = wait(t, u, task)
	return err
}

func leads(t *testing.T, name string, want ...string) {
	t.Helper()
	if got := here.Cloud.Find(name); !slices.Equal(got, want) {
		t.Errorf("%s leads to %q, not to %q", name, got, want)
	}
}

func rules() (out []string) {
	here.Cloud.Look(func() {
		for _, r := range here.Cloud.Zones[0].Rules {
			out = append(out, r["ref"].(string)+": "+r["expression"].(string))
		}
	})
	return out
}

func TestTokenIsKeptClosed(t *testing.T) {
	d := person(t, "defne")
	var kept string
	do(t, here.Panel.DB.QueryRowContext(t.Context(), `SELECT token FROM cloudflare WHERE user = ?`, d.ID).Scan(&kept))
	if kept == "" || strings.Contains(kept, cftest.Token) {
		t.Error("the token stands in the open")
	}
	c, err := here.Panel.Cloud(t.Context(), d)
	do(t, err)
	if raw, _ := json.Marshal(c); strings.Contains(string(raw), cftest.Token) || !c.On || c.Account != "Kahve Ltd" {
		t.Errorf("%s", raw)
	}
	k := person(t, "kaan")
	if c, err := here.Panel.Cloud(t.Context(), k); err != nil || c.On {
		t.Errorf("somebody else sees the account: %v", err)
	}
	if _, err := here.Panel.CloudZone(t.Context(), k, "kahve.example"); err == nil {
		t.Error("somebody else sees the domain")
	}
	if err := here.Panel.LinkCloud(t.Context(), k, "a-token-that-cloudflare-does-not-know"); core.AsError(err).Field != "token" {
		t.Errorf("a wrong token: %v", err)
	}
	if c, _ := here.Panel.Cloud(t.Context(), k); c.On {
		t.Error("a wrong token was kept")
	}
}

func TestNamesFollow(t *testing.T) {
	d := person(t, "defne")
	here.Cloud.Record("kahve.example", "A", "eski.kahve.example", "192.0.2.77", false)
	here.Cloud.Record("kahve.example", "MX", "yeni.kahve.example", "mx.example", false)
	s := add(t, d, "yeni.kahve.example")
	leads(t, "yeni.kahve.example", "A "+server+" orange", "MX mx.example grey")

	names := func(aliases ...string) {
		t.Helper()
		task, err := here.Panel.EditSite(t.Context(), d, s.ID, func(x *panel.Site) error { x.Aliases = aliases; return nil })
		do(t, err)
		_, _ = wait(t, d, task) // the certificate of a name that leads elsewhere may fail
	}
	names("eski.kahve.example", "iki.kahve.example", "disarda.example")
	leads(t, "eski.kahve.example", "A 192.0.2.77 grey") // somebody else made it
	leads(t, "iki.kahve.example", "A "+server+" orange")
	names("eski.kahve.example")
	leads(t, "iki.kahve.example")

	task, err := here.Panel.PointSite(t.Context(), d, s.ID)
	do(t, err)
	if log, err := wait(t, d, task); err != nil {
		t.Fatal(log, err)
	}
	leads(t, "eski.kahve.example", "A "+server+" orange")

	do(t, here.Panel.SetCloud(t.Context(), d, true, false))
	names("eski.kahve.example", "uc.kahve.example")
	leads(t, "uc.kahve.example", "A "+server+" grey")
	do(t, here.Panel.SetCloud(t.Context(), d, false, true))
	names("eski.kahve.example", "uc.kahve.example", "dort.kahve.example")
	leads(t, "dort.kahve.example")
	do(t, here.Panel.SetCloud(t.Context(), d, true, true))

	do(t, here.Panel.RemoveSite(t.Context(), d, s.ID, s.Domain, true, true))
	leads(t, "uc.kahve.example")
	leads(t, "yeni.kahve.example", "MX mx.example grey")
}

func TestEdge(t *testing.T) {
	d := person(t, "defne")
	s := add(t, d, "hizli.kahve.example")
	do(t, set(t, d, s.ID, func(in *panel.CloudSwitches) { in.Static, in.Browser = true, 86400 }))
	if r := rules(); len(r) != 1 || !strings.HasPrefix(r[0], "gockpit_files_86400: ") || !strings.Contains(r[0], `"hizli.kahve.example"`) || strings.Contains(r[0], `"kahve.example"`) {
		t.Errorf("%q", r)
	}
	do(t, set(t, d, s.ID, func(in *panel.CloudSwitches) { in.Pages = true }))
	if r := rules(); len(r) != 2 || !strings.Contains(r[1], "wordpress_logged_in") {
		t.Errorf("%q", r)
	}
	purged := func() (n int) {
		here.Cloud.Look(func() { n = len(here.Cloud.Zones[0].Purged) })
		return n
	}
	before := purged()
	do(t, here.Panel.PurgeSite(t.Context(), d, s.ID))
	if purged() != before+1 {
		t.Error("the button does not clear the copies at Cloudflare")
	}
	here.Cloud.Look(func() {
		last := here.Cloud.Zones[0].Purged[len(here.Cloud.Zones[0].Purged)-1]
		if raw, _ := json.Marshal(last); string(raw) != `{"hosts":["hizli.kahve.example"]}` {
			t.Errorf("more was cleared than this site: %s", raw)
		}
	})
	if err := set(t, d, s.ID, func(in *panel.CloudSwitches) { in.Browser = 77 }); core.AsError(err).Field != "browser" {
		t.Errorf("%v", err)
	}
	// Without the right nothing changes, here neither.
	here.Cloud.Look(func() { here.Cloud.Lacks["cache"] = true })
	err := set(t, d, s.ID, func(in *panel.CloudSwitches) { in.Static = false })
	here.Cloud.Look(func() { here.Cloud.Lacks["cache"] = false })
	if core.AsError(err).Code != "cloudflare_right" {
		t.Errorf("%v", err)
	}
	if x, _ := here.Panel.Site(t.Context(), d, s.ID); !x.Cloud.Static {
		t.Error("the panel believes in something that Cloudflare refused")
	}
	do(t, here.Panel.RemoveSite(t.Context(), d, s.ID, s.Domain, true, true))
	if r := rules(); len(r) != 0 {
		t.Errorf("left behind: %q", r)
	}
}

func TestOnlyThrough(t *testing.T) {
	d := person(t, "defne")
	s := add(t, d, "kapali.kahve.example")
	z, err := here.Panel.CloudZone(t.Context(), d, "kahve.example")
	do(t, err)
	at := slices.IndexFunc(z.Records, func(r cloudflare.Record) bool { return r.Name == s.Domain })
	if at < 0 {
		t.Fatal("no record")
	}
	do(t, here.Panel.OrangeRecord(t.Context(), d, z.ID, z.Records[at].ID, false))
	only := func(in *panel.CloudSwitches) { in.Only = true }
	if err := set(t, d, s.ID, only); err == nil {
		t.Error("the site is locked although visitors come straight")
	}
	do(t, here.Panel.OrangeRecord(t.Context(), d, z.ID, z.Records[at].ID, true))
	do(t, set(t, d, s.ID, only))
	calls := here.Engine.Calls("site.apply")
	var last core.Site
	do(t, json.Unmarshal(calls[len(calls)-1].In, &last))
	if !last.OnlyCloud || last.Domain != s.Domain {
		t.Errorf("the engine was told %v for %s", last.OnlyCloud, last.Domain)
	}
}

func TestTunnel(t *testing.T) {
	d := person(t, "defne")
	s := add(t, d, "tunel.kahve.example")
	on := func(yes bool) error {
		return set(t, d, s.ID, func(in *panel.CloudSwitches) { in.Tunnel = yes })
	}
	do(t, on(true))
	id, names := "", ""
	here.Cloud.Look(func() {
		for id = range here.Cloud.Tunnels {
			raw, _ := json.Marshal(here.Cloud.Ingress[id])
			names = string(raw)
		}
	})
	leads(t, s.Domain, "CNAME "+id+".cfargotunnel.com orange")
	if !strings.Contains(names, `"hostname":"tunel.kahve.example"`) || !strings.Contains(names, "unix:/run/gockpit-tunnel-defne/web.sock") || !strings.Contains(names, "http_status:404") {
		t.Error(names)
	}
	puts := here.Engine.Calls("tunnel.put")
	if len(puts) == 0 || !strings.Contains(string(puts[len(puts)-1].In), `"account":"defne"`) {
		t.Error("the server got no key")
	}
	if err := here.Panel.UnlinkCloud(t.Context(), d); err == nil {
		t.Error("the account goes although a site needs it")
	}
	do(t, on(false))
	leads(t, s.Domain, "A "+server+" orange")
	here.Cloud.Look(func() {
		if len(here.Cloud.Tunnels) != 0 {
			t.Error("an empty tunnel stays")
		}
	})

	// When Cloudflare refuses, the site stays as it was.
	here.Cloud.Look(func() { here.Cloud.Lacks["tunnel"] = true })
	err := on(true)
	here.Cloud.Look(func() { here.Cloud.Lacks["tunnel"] = false })
	if err == nil {
		t.Error("a tunnel without the right to make one")
	}
	leads(t, s.Domain, "A "+server+" orange")
	if x, _ := here.Panel.Site(t.Context(), d, s.ID); x.Cloud.Tunnel {
		t.Error("the panel believes in a tunnel that is not there")
	}
}

func TestSiteWithoutName(t *testing.T) {
	k := person(t, "kaan")
	s := add(t, k, "")
	if !s.Nameless() || !strings.HasPrefix(s.Domain, "kaan-") || s.Cert != "self" || s.ForceHTTPS {
		t.Errorf("%+v", s.Site)
	}
	task, err := here.Panel.TestAddress(t.Context(), k, s.ID, 30)
	do(t, err)
	log, err := wait(t, k, task)
	if err != nil || !strings.Contains(log, "trycloudflare.com") {
		t.Error(log, err)
	}
	for _, n := range []int{0, 4, 1441, -5} {
		if _, err := here.Panel.TestAddress(t.Context(), k, s.ID, n); err == nil {
			t.Errorf("%d minutes", n)
		}
	}
	if _, err := here.Panel.TestAddress(t.Context(), person(t, "defne"), s.ID, 30); err == nil {
		t.Error("somebody else opens it")
	}
	task, err = here.Panel.EditSite(t.Context(), k, s.ID, func(x *panel.Site) error { x.Domain = "kaan-gercek.example"; return nil })
	do(t, err)
	_, _ = wait(t, k, task) // the name leads nowhere, so there is no certificate
	if x, _ := here.Panel.Site(t.Context(), k, s.ID); x.Nameless() || x.Cert != "acme" {
		t.Errorf("%s has %s", x.Domain, x.Cert)
	}
}

// A customer may not send visitors to addresses inside the server or its network, not with one target and not with many.
func TestTargetsStayOutside(t *testing.T) {
	k := person(t, "kaan")
	m, err := here.Panel.AddSite(t.Context(), k, panel.NewSite{Domain: "yuk.example", Kind: core.KindProxy, Proxy: "http://203.0.113.10:3000"})
	do(t, err)
	_, _ = wait(t, k, m.Task)
	change := func(to ...string) error {
		_, err := here.Panel.EditSite(t.Context(), k, m.ID, func(x *panel.Site) error { x.Targets = to; return nil })
		return err
	}
	do(t, change("http://203.0.113.10:3000 2", "http://203.0.113.11:3000"))
	for _, bad := range []string{"http://127.0.0.1:6379", "http://localhost:8443", "http://10.0.0.5", "http://169.254.169.254", "http://[::1]:80"} {
		if change("http://203.0.113.10:3000", bad) == nil {
			t.Errorf("%s is taken as a target", bad)
		}
	}
}

// A certificate for *.name is proven by a word in the DNS at Cloudflare.
func TestStarCertificate(t *testing.T) {
	d := person(t, "defne")
	ca := newCA(t)
	do(t, here.Panel.SetSetting(t.Context(), "acme_directory", ca.URL+"/dir"))
	t.Cleanup(func() { _ = here.Panel.SetSetting(context.Background(), "acme_directory", "http://127.0.0.1:9/") })
	s := add(t, d, "yildiz.kahve.example")
	task, err := here.Panel.EditSite(t.Context(), d, s.ID, func(x *panel.Site) error { x.Aliases = []string{"*.yildiz.kahve.example"}; return nil })
	do(t, err)
	if log, err := wait(t, d, task); err != nil {
		t.Fatal(log, err)
	}
	if x, _ := here.Panel.Site(t.Context(), d, s.ID); x.CertUntil == 0 || x.CertError != nil {
		t.Fatalf("no certificate: %v", x.CertError)
	}
	puts := here.Engine.Calls("cert.put")
	var in struct{ Cert string }
	do(t, json.Unmarshal(puts[len(puts)-1].In, &in))
	b, _ := pem.Decode([]byte(in.Cert))
	c, err := x509.ParseCertificate(b.Bytes)
	do(t, err)
	if !slices.Contains(c.DNSNames, "*.yildiz.kahve.example") || !slices.Contains(c.DNSNames, "yildiz.kahve.example") {
		t.Error(c.DNSNames)
	}
	leads(t, "_acme-challenge.yildiz.kahve.example") // the word is gone again
	leads(t, "*.yildiz.kahve.example", "A "+server+" orange")
}

// newCA is a certificate authority that believes a name when its word stands at the stand-in for Cloudflare.
func newCA(t *testing.T) *httptest.Server {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	do(t, err)
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, IsCA: true, BasicConstraintsValid: true, NotAfter: time.Now().Add(time.Hour)}
	var names []string
	seen, order, chain := map[string]bool{}, "pending", ""
	mux := http.NewServeMux()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Replay-Nonce", core.Secret(12))
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	say := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	body := func(r *http.Request, v any) {
		var in struct{ Payload string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		raw, _ := base64.RawURLEncoding.DecodeString(in.Payload)
		_ = json.Unmarshal(raw, v)
	}
	show := func() map[string]any {
		z := []string{}
		for _, n := range names {
			z = append(z, s.URL+"/authz/"+strings.Replace(n, "*", "star", 1))
		}
		out := map[string]any{"status": order, "authorizations": z, "finalize": s.URL + "/finalize"}
		if chain != "" {
			out["certificate"] = s.URL + "/cert"
		}
		return out
	}
	mux.HandleFunc("/dir", func(w http.ResponseWriter, _ *http.Request) {
		say(w, 200, map[string]string{"newNonce": s.URL + "/nonce", "newAccount": s.URL + "/account", "newOrder": s.URL + "/new", "revokeCert": s.URL + "/revoke", "keyChange": s.URL + "/change"})
	})
	mux.HandleFunc("/nonce", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/account", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", s.URL+"/account/1")
		say(w, 201, map[string]string{"status": "valid"})
	})
	mux.HandleFunc("/new", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Identifiers []struct{ Value string } }
		body(r, &in)
		names, order, chain = nil, "pending", ""
		clear(seen)
		for _, i := range in.Identifiers {
			names = append(names, i.Value)
		}
		w.Header().Set("Location", s.URL+"/order")
		say(w, 201, show())
	})
	mux.HandleFunc("/order", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", s.URL+"/order")
		if len(seen) == len(names) && order == "pending" {
			order = "ready"
		}
		say(w, 200, show())
	})
	challenge := func(n string) map[string]any {
		return map[string]any{"type": "dns-01", "url": s.URL + "/challenge/" + n, "token": "word-of-" + n, "status": "pending"}
	}
	mux.HandleFunc("/authz/{name}", func(w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("name")
		plain, star := strings.CutPrefix(n, "star.")
		state := "pending"
		if seen[n] {
			state = "valid"
		}
		say(w, 200, map[string]any{"status": state, "identifier": map[string]string{"type": "dns", "value": plain}, "wildcard": star, "challenges": []any{challenge(n)}})
	})
	mux.HandleFunc("/challenge/{name}", func(w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("name")
		if len(here.Cloud.Find("_acme-challenge."+strings.TrimPrefix(n, "star."))) == 1 {
			seen[n] = true
		}
		say(w, 200, challenge(n))
	})
	mux.HandleFunc("/finalize", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ CSR string }
		body(r, &in)
		raw, _ := base64.RawURLEncoding.DecodeString(in.CSR)
		csr, err := x509.ParseCertificateRequest(raw)
		if err != nil {
			say(w, 400, map[string]string{"detail": err.Error()})
			return
		}
		der, _ := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: csr.DNSNames, NotAfter: time.Now().Add(90 * 24 * time.Hour)}, root, csr.PublicKey, key)
		chain, order = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), "valid"
		w.Header().Set("Location", s.URL+"/order")
		say(w, 200, show())
	})
	mux.HandleFunc("/cert", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		_, _ = w.Write([]byte(chain))
	})
	return s
}
