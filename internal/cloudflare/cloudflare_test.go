package cloudflare_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
)

func start(t *testing.T, names ...string) (*cftest.API, *cloudflare.Client) {
	a := cftest.New(names...)
	s := httptest.NewServer(a)
	t.Cleanup(s.Close)
	return a, &cloudflare.Client{Base: s.URL + "/client/v4", Token: cftest.Token}
}

func TestToken(t *testing.T) {
	a, c := start(t, "a.example")
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	wrong := &cloudflare.Client{Base: c.Base, Token: "something-else-that-nobody-knows"}
	if err := wrong.Check(t.Context()); core.AsError(err).Code != "cloudflare_token" {
		t.Errorf("a wrong token: %v", err)
	}
	a.Lacks = map[string]bool{"dns": true, "tunnel": true}
	z, err := c.Zones(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	can := c.Can(t.Context(), z[0])
	for right, want := range map[string]bool{cloudflare.RightZone: true, cloudflare.RightDNS: false, cloudflare.RightTunnel: false, cloudflare.RightSettings: true, cloudflare.RightCache: true} {
		if can[right] != want {
			t.Errorf("%s: %v", right, can[right])
		}
	}
	if _, tried := can[cloudflare.RightPurge]; tried {
		t.Error("the right to purge cannot be tried without purging")
	}
	if _, err := c.Records(t.Context(), z[0].ID); core.AsError(err).Code != "cloudflare_right" || !strings.Contains(core.AsError(err).Msg.TR, cloudflare.RightDNS) {
		t.Errorf("a missing right is not named: %v", err)
	}
	if l := cloudflare.TokenLink("Panel"); !strings.HasPrefix(l, "https://dash.cloudflare.com/profile/api-tokens?") || strings.Contains(l, " ") {
		t.Error(l)
	}
}

func TestManyZones(t *testing.T) {
	names := []string{}
	for i := range 120 {
		names = append(names, "d"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('a'+i/26))+".example")
	}
	_, c := start(t, names...)
	if z, err := c.Zones(t.Context()); err != nil || len(z) != 120 {
		t.Fatalf("%d, %v", len(z), err)
	}
}

func TestRecords(t *testing.T) {
	a, c := start(t, "xn--kpek-5qa.example")
	z, err := c.Zones(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.SaveRecord(t.Context(), z[0].ID, cloudflare.Record{Type: "A", Name: "www.xn--kpek-5qa.example", Content: "203.0.113.5", TTL: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Orange(t.Context(), z[0].ID, r.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := a.Find("www.xn--kpek-5qa.example"); len(got) != 1 || got[0] != "A 203.0.113.5 orange" {
		t.Error(got)
	}
	if _, err := c.SaveRecord(t.Context(), z[0].ID, cloudflare.Record{Type: "CNAME", Name: "www.xn--kpek-5qa.example", Content: "b.example", TTL: 1}); err == nil || !strings.Contains(core.AsError(err).Msg.EN, "already exists") {
		t.Errorf("the reason of Cloudflare is not told: %v", err)
	}
	// An identifier from outside stays one part of the path.
	for _, bad := range []string{"..", "../settings/ssl", ""} {
		_ = c.RemoveRecord(t.Context(), z[0].ID, bad)
		if last := a.Calls[len(a.Calls)-1]; !strings.HasPrefix(last, "DELETE /zones/"+z[0].ID+"/dns_records/") || strings.Contains(last, "..") || strings.HasSuffix(last, "/") {
			t.Errorf("%q asks for %s", bad, last)
		}
	}
}

func TestCacheRules(t *testing.T) {
	a, c := start(t, "a.example")
	z, _ := c.Zones(t.Context())
	rule := func(mark, what string) cloudflare.Rule {
		return cloudflare.Rule{Ref: mark, Description: "x", Expression: what, Action: "set_cache_settings", Enabled: true, Parameters: map[string]any{"cache": true}}
	}
	put := func(want ...cloudflare.Rule) {
		t.Helper()
		if err := c.CacheRules(t.Context(), z[0].ID, "us_", want); err != nil {
			t.Fatal(err)
		}
	}
	shows := func(want ...string) {
		t.Helper()
		got := []string{}
		for _, r := range a.Zones[0].Rules {
			got = append(got, r["ref"].(string)+"="+r["expression"].(string))
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	put()
	if a.Zones[0].Rules != nil {
		t.Error("nothing was wanted and something was made")
	}
	put(rule("us_1", "one"))
	a.Zones[0].Rules = append(a.Zones[0].Rules, map[string]any{"id": "theirs", "ref": "theirs", "expression": "own", "action": "set_cache_settings", "enabled": true})
	put(rule("us_1", "two"), rule("us_2", "three"))
	shows("us_1=two", "theirs=own", "us_2=three")
	before := len(a.Calls)
	put(rule("us_1", "two"), rule("us_2", "three"))
	if n := len(a.Calls) - before; n != 1 {
		t.Errorf("%d calls although nothing changed", n)
	}
	put()
	shows("theirs=own")
	for range 9 {
		a.Zones[0].Rules = append(a.Zones[0].Rules, a.Zones[0].Rules[0])
	}
	if err := c.CacheRules(t.Context(), z[0].ID, "us_", []cloudflare.Rule{rule("us_1", "one")}); err == nil {
		t.Error("the limit of the package is not told")
	}
}

func TestSilence(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>busy</html>")) }))
	defer s.Close()
	c := &cloudflare.Client{Base: s.URL, Token: cftest.Token}
	if _, err := c.Zones(t.Context()); err == nil {
		t.Error("a page that is no answer counts as one")
	}
	c.Base = "http://127.0.0.1:1"
	if _, err := c.Zones(t.Context()); core.AsError(err).Code != "cloudflare" {
		t.Errorf("%v", err)
	}
}
