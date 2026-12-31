package panel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// open makes a panel with an administrator, a reseller and a customer of theirs. There is no engine.
func open(t *testing.T) (p *Panel, boss, reseller, customer, other *User) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	p, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); _ = p.DB.Close() })
	for i, u := range []struct {
		role, email string
		parent      any
	}{{Admin, "a@x.example", nil}, {Reseller, "r@x.example", 1}, {Customer, "c@x.example", 2}, {Customer, "o@x.example", 1}} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO users (id, role, parent, email, password, limits, server, account, ready, created) VALUES (?,?,?,?,'','{}',1,?,1,0)`, i+1, u.role, u.parent, u.email, "u"+itoa(int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	get := func(id int64) *User {
		u, err := p.user(ctx, p.DB, id)
		if err != nil {
			t.Fatal(err)
		}
		return &u
	}
	return p, get(1), get(2), get(3), get(4)
}

type got struct {
	path string
	head http.Header
	body []byte
}

// receiver is a server that takes messages and answers with the codes in turn, the last one for ever.
func receiver(t *testing.T, codes ...int) (*httptest.Server, func() []got) {
	t.Helper()
	var mu sync.Mutex
	var all []got
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		code := codes[min(len(all), len(codes)-1)]
		all = append(all, got{r.URL.Path, r.Header.Clone(), raw})
		if code == 302 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(code)
		if strings.HasPrefix(r.URL.Path, "/bot") {
			_, _ = io.WriteString(w, `{"ok":false,"description":"Bad Request: chat not found"}`)
		}
	}))
	t.Cleanup(s.Close)
	oldReach, oldTelegram, tr := reach, telegram, awayClient.Transport.(*http.Transport)
	oldTLS := tr.TLSClientConfig
	reach = func(a netip.Addr) bool { return true }
	telegram = s.URL
	tr.TLSClientConfig = &tls.Config{RootCAs: s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	t.Cleanup(func() { reach, telegram, tr.TLSClientConfig = oldReach, oldTelegram, oldTLS })
	return s, func() []got { mu.Lock(); defer mu.Unlock(); return append([]got{}, all...) }
}

func TestSignedMessage(t *testing.T) {
	p, _, _, c, _ := open(t)
	s, all := receiver(t, 204)
	id, secret, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + "/hook", Wants: []string{"site"}})
	if err != nil || secret == "" {
		t.Fatal(id, secret, err)
	}
	p.about(t.Context(), c.ID, report{topic: "site", state: "down", sites: []string{"kahve.example"}, Letter: Letter{Subject: core.T("down", "kapalı"), Path: "/sites/1/watch"}})
	p.about(t.Context(), c.ID, report{topic: "certificate", Letter: Letter{Subject: core.T("not wanted", "istenmedi")}})
	p.passOn(t.Context())
	p.passOn(t.Context())
	if len(all()) != 1 {
		t.Fatalf("%d messages came", len(all()))
	}
	m := all()[0]
	head := m.head.Get("X-Gockpit-Signature")
	at, sum, ok := strings.Cut(strings.TrimPrefix(head, "t="), ",v1=")
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(at + "." + string(m.body)))
	if !ok || sum != hex.EncodeToString(h.Sum(nil)) {
		t.Errorf("the signature %q does not fit", head)
	}
	var n News
	if err := json.Unmarshal(m.body, &n); err != nil || n.Kind != "site" || n.State != "down" || n.Title != "down" || len(n.Sites) != 1 || !strings.HasPrefix(n.Link, "https://") || n.ID == "" {
		t.Errorf("%s: %v", m.body, err)
	}
	if m.head.Get("X-Gockpit-Event") != "site" || m.head.Get("Content-Type") != "application/json" {
		t.Error("heads are missing")
	}
	// Neither the address nor the secret can be read anywhere afterwards.
	places, _ := p.Places(t.Context(), c)
	raw, _ := json.Marshal(places)
	var sealed string
	_ = p.DB.QueryRow(`SELECT address FROM places WHERE id = ?`, id).Scan(&sealed)
	for _, x := range []string{string(raw), sealed} {
		if strings.Contains(x, secret) || strings.Contains(x, "/hook") {
			t.Errorf("the secret stands in %s", x)
		}
	}
	// A new secret ends the old one.
	next, err := p.NewSecret(t.Context(), c, id)
	if err != nil || next == secret {
		t.Fatal(next, err)
	}
	if err := p.TryPlace(t.Context(), c, id); err != nil {
		t.Fatal(err)
	}
	last := all()[1]
	at, sum, _ = strings.Cut(strings.TrimPrefix(last.head.Get("X-Gockpit-Signature"), "t="), ",v1=")
	h = hmac.New(sha256.New, []byte(next))
	h.Write([]byte(at + "." + string(last.body)))
	if sum != hex.EncodeToString(h.Sum(nil)) {
		t.Error("the new secret does not sign")
	}
}

func TestTriesWithPauses(t *testing.T) {
	p, _, _, c, _ := open(t)
	now := time.Unix(1_800_000_000, 0)
	p.Now = func() time.Time { return now }
	s, all := receiver(t, 500, 503, 200)
	if _, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + "/x", Wants: []string{"site"}}); err != nil {
		t.Fatal(err)
	}
	r := report{topic: "site", state: "down", Letter: Letter{Subject: core.T("a", "a")}}
	p.about(t.Context(), c.ID, r)
	for i, step := range []struct {
		wait time.Duration
		want int
	}{{0, 1}, {59 * time.Second, 1}, {time.Second, 2}, {time.Minute, 2}, {4 * time.Minute, 3}, {24 * time.Hour, 3}} {
		now = now.Add(step.wait)
		p.passOn(t.Context())
		if n := len(all()); n != step.want {
			t.Fatalf("step %d: %d tries, want %d", i, n, step.want)
		}
	}
	places, _ := p.Places(t.Context(), c)
	if places[1].Error != nil || places[1].Sent == 0 {
		t.Errorf("%+v", places[1])
	}
}

func TestGivesUp(t *testing.T) {
	p, _, _, c, _ := open(t)
	now := time.Unix(1_800_000_000, 0)
	p.Now = func() time.Time { return now }
	s, all := receiver(t, 500)
	if _, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + "/x", Wants: []string{"site"}}); err != nil {
		t.Fatal(err)
	}
	p.about(t.Context(), c.ID, report{topic: "site", Letter: Letter{Subject: core.T("a", "a")}})
	for range 20 {
		p.passOn(t.Context())
		now = now.Add(2 * time.Hour)
	}
	if n := len(all()); n != 1+len(newsWaits) {
		t.Errorf("%d tries", n)
	}
}

// A chat that says no is asked once, and what it said can be read.
func TestTelegram(t *testing.T) {
	p, _, _, c, _ := open(t)
	_, all := receiver(t, 400)
	token := "123456789:" + strings.Repeat("a", 35)
	id, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "telegram", Token: token, Chat: "-100123", Wants: []string{"site"}})
	if err != nil {
		t.Fatal(err)
	}
	p.about(t.Context(), c.ID, report{topic: "site", state: "down", Letter: Letter{Subject: core.T("x is <down>", "x")}})
	p.Now = func() time.Time { return time.Now().Add(3 * time.Hour) }
	p.passOn(t.Context())
	p.passOn(t.Context())
	if len(all()) != 1 || all()[0].path != "/bot"+token+"/sendMessage" || !strings.Contains(string(all()[0].body), `"-100123"`) {
		t.Errorf("%d messages, %+v", len(all()), all())
	}
	err = p.TryPlace(t.Context(), c, id)
	if err == nil || !strings.Contains(core.AsError(err).Msg.TR, "chat not found") || strings.Contains(err.Error(), token) {
		t.Errorf("%v", err)
	}
	places, _ := p.Places(t.Context(), c)
	if places[1].Error == nil || strings.Contains(places[1].Error.EN, token) {
		t.Errorf("%+v", places[1])
	}
}

func TestNoRedirect(t *testing.T) {
	p, _, _, c, _ := open(t)
	s, all := receiver(t, 302)
	id, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + "/x", Wants: []string{"site"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.TryPlace(t.Context(), c, id); err == nil {
		t.Error("a redirect counts as arrived")
	}
	if len(all()) != 1 {
		t.Errorf("the redirect was followed: %d", len(all()))
	}
}

// Nothing goes to an inner address, whether it stands there or a name leads to it.
func TestNoInnerAddress(t *testing.T) {
	p, _, _, c, _ := open(t)
	s, all := receiver(t, 200)
	port := s.URL[strings.LastIndex(s.URL, ":"):]
	reach = public
	for _, at := range []string{"https://127.0.0.1" + port, "https://10.0.0.7/x", "https://192.168.1.1/", "https://169.254.169.254/latest", "https://[::1]/", "https://[fe80::1]/", "https://[fd00::1]/", "https://[::ffff:127.0.0.1]/", "https://100.64.0.1/", "https://0.0.0.0/", "https://localhost" + port,
		"http://example.com/", "https://example.com:22/", "https://a:b@example.com/", "ftp://example.com/", "gopher://x", "", "https://"} {
		if _, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: at, Wants: []string{"site"}}); err == nil {
			t.Errorf("%s is taken", at)
		}
	}
	// "localhost." is a name like any other for the form. What it leads to is only known when the connection is made.
	for _, at := range []string{"https://localhost." + port + "/x", "https://2130706433" + port + "/x", "https://127.1" + port + "/x", "https://0x7f000001" + port + "/x"} {
		id, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: at, Wants: []string{"site"}})
		if err != nil {
			continue
		}
		if err := p.TryPlace(t.Context(), c, id); err == nil {
			t.Errorf("%s was reached", at)
		}
		if strings.Contains(at, "localhost.") {
			err := deliverTo(t.Context(), "address", at, []byte("{}"), http.Header{})
			if !errors.Is(err, errInner) {
				t.Errorf("%s: %v", at, err)
			}
		}
		if err := p.RemovePlace(t.Context(), c, id); err != nil {
			t.Error(err)
		}
	}
	if len(all()) != 0 {
		t.Errorf("%d messages came to an inner address", len(all()))
	}
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.169.254", "::1", "fe80::1", "fc00::1", "fec0::1", "100.64.1.1", "0.0.0.0", "::", "224.0.0.1", "255.255.255.255", "64:ff9b::a00:1", "2002:a00:1::", "2001::1"} {
		if public(netip.MustParseAddr(a).Unmap()) {
			t.Errorf("%s counts as public", a)
		}
	}
	for _, a := range []string{"1.1.1.1", "2606:4700::1111"} {
		if !public(netip.MustParseAddr(a)) {
			t.Errorf("%s does not count as public", a)
		}
	}
}

func TestOnlyRealChats(t *testing.T) {
	p, _, _, c, _ := open(t)
	for _, in := range []NewPlace{
		{Kind: "slack", URL: "https://hooks.slack.com.evil.example/services/T000/B000/xxxxxxxx"},
		{Kind: "slack", URL: "https://hooks.slack.com/api/T000/B000/xxxxxxxxxx"},
		{Kind: "slack", URL: "https://hooks.slack.com:444/services/T000/B000/xxxxxxxx"},
		{Kind: "discord", URL: "https://discord.com/channels/1/2"},
		{Kind: "discord", URL: "https://evil.example/api/webhooks/123456/" + strings.Repeat("a", 30)},
		{Kind: "telegram", Token: "abc", Chat: "1234"},
		{Kind: "telegram", Token: "123456789:" + strings.Repeat("a", 35), Chat: "../x"},
		{Kind: "telegram", Token: "123456789:" + strings.Repeat("a", 30) + "/../x", Chat: "1234"},
		{Kind: "mail"}, {Kind: "pigeon", URL: "https://example.com/"},
	} {
		in.Wants = []string{"site"}
		if _, _, err := p.AddPlace(t.Context(), c, in); err == nil {
			t.Errorf("%+v is taken", in)
		}
	}
	for _, in := range []NewPlace{{Kind: "slack", URL: "https://hooks.slack.com/services/T000/B000/xxxxxxxx"}, {Kind: "discord", URL: "https://discord.com/api/webhooks/123456/" + strings.Repeat("a", 30)}} {
		in.Wants = []string{"site"}
		if _, _, err := p.AddPlace(t.Context(), c, in); err != nil {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

func TestLimitsOfPlaces(t *testing.T) {
	p, _, _, c, _ := open(t)
	s, all := receiver(t, 200)
	for i := range mostPlaces + 2 {
		_, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + "/x", Wants: []string{"site"}})
		if (err == nil) != (i < mostPlaces) {
			t.Errorf("place %d: %v", i, err)
		}
	}
	if _, err := p.DB.Exec(`DELETE FROM places WHERE id > 1`); err != nil {
		t.Fatal(err)
	}
	for range mostNews + 10 {
		p.about(t.Context(), c.ID, report{topic: "site", Letter: Letter{Subject: core.T("a", "a")}})
	}
	p.passOn(t.Context())
	if n := len(all()); n != mostNews {
		t.Errorf("%d messages in an hour", n)
	}
}

// Who hears of what: a customer only of their own, a reseller also of their customers' where they asked for it, and never
// of somebody else's.
func TestWhoHears(t *testing.T) {
	p, boss, reseller, c, other := open(t)
	s, all := receiver(t, 200)
	for _, x := range []struct {
		u      *User
		path   string
		others bool
	}{{boss, "/boss", true}, {boss, "/boss-own", false}, {reseller, "/reseller", true}, {reseller, "/reseller-own", false}, {c, "/customer", true}, {other, "/other", true}} {
		if _, _, err := p.AddPlace(t.Context(), x.u, NewPlace{Kind: "address", URL: s.URL + x.path, Wants: []string{"site", "service", "disk"}, Others: x.others}); err != nil {
			t.Fatal(err)
		}
	}
	heard := func(tell func()) string {
		before := len(all())
		tell()
		p.passOn(t.Context())
		out := map[string]bool{}
		for _, m := range all()[before:] {
			out[m.path] = true
		}
		s := ""
		for _, x := range []string{"/boss", "/boss-own", "/reseller", "/reseller-own", "/customer", "/other"} {
			if out[x] {
				s += x
			}
		}
		return s
	}
	r := report{topic: "site", Letter: Letter{Subject: core.T("a", "a")}}
	for _, x := range []struct {
		owner int64
		want  string
	}{{c.ID, "/boss/reseller/customer"}, {other.ID, "/boss/other"}, {reseller.ID, "/boss/reseller/reseller-own"}, {boss.ID, "/boss/boss-own"}} {
		if got := heard(func() { p.about(t.Context(), x.owner, r) }); got != x.want {
			t.Errorf("about user %d hears %s, want %s", x.owner, got, x.want)
		}
	}
	for _, topic := range []string{"service", "disk"} {
		if got := heard(func() { p.aboutServer(t.Context(), report{topic: topic, Letter: r.Letter}) }); got != "/boss/boss-own" {
			t.Errorf("about the server hears %s", got)
		}
	}
	// Kinds that are not for a person are not kept, and what belongs to somebody else is not found.
	places, _ := p.Places(t.Context(), c)
	if places[1].Has("service") || places[1].Has("disk") || places[1].Others {
		t.Errorf("%+v", places[1])
	}
	at := places[1].ID
	if err := p.SetPlace(t.Context(), other, at, NewPlace{Wants: []string{"site"}}); err == nil {
		t.Error("somebody else changes a place")
	}
	if err := p.RemovePlace(t.Context(), boss, at); err == nil {
		t.Error("the administrator removes a place of a customer")
	}
	if err := p.TryPlace(t.Context(), reseller, at); err == nil {
		t.Error("somebody else uses a place")
	}
	if _, err := p.NewSecret(t.Context(), other, at); err == nil {
		t.Error("somebody else gets a secret")
	}
}

// One round in which many sites go down is one message.
func TestOneMessageForManySites(t *testing.T) {
	p, _, _, c, _ := open(t)
	s, all := receiver(t, 200)
	if _, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + "/x", Wants: []string{"site"}}); err != nil {
		t.Fatal(err)
	}
	news := []event{}
	for _, d := range []string{"a.example", "b.example", "c.example"} {
		news = append(news, event{Site{Site: core.Site{ID: int64(len(news) + 1), Domain: d}, User: c.ID}, Watch{State: Down, Why: "refused"}, "down"})
	}
	p.siteNews(t.Context(), news)
	p.passOn(t.Context())
	var n News
	if len(all()) != 1 || json.Unmarshal(all()[0].body, &n) != nil || len(n.Sites) != 3 || !strings.HasPrefix(n.Title, "3 ") {
		t.Errorf("%d messages: %+v", len(all()), n)
	}
}

func TestTrafficReachesPlaces(t *testing.T) {
	p, _, _, c, _ := open(t)
	s, all := receiver(t, 200)
	for path, wants := range map[string][]string{"/package": {"package"}, "/site": {"site"}} {
		if _, _, err := p.AddPlace(t.Context(), c, NewPlace{Kind: "address", URL: s.URL + path, Wants: wants}); err != nil {
			t.Fatal(err)
		}
	}
	c.Limits.Traffic = 100
	for range 3 { // it is measured again and again
		p.tellTraffic(t.Context(), c, "2026-12", 85<<20, false)
	}
	p.passOn(t.Context())
	if l := all(); len(l) != 1 || l[0].path != "/package" || !strings.Contains(string(l[0].body), "85") || !strings.Contains(string(l[0].body), c.Email) {
		t.Errorf("%d messages: %+v", len(l), l)
	}
}

// Behind the VPN the address outside opens nothing for an administrator. Customers go on using it.
func TestLinksBehindTheVPN(t *testing.T) {
	p, boss, _, c, _ := open(t)
	s, all := receiver(t, 200)
	for _, u := range []*User{boss, c} {
		if _, _, err := p.AddPlace(t.Context(), u, NewPlace{Kind: "address", URL: s.URL + "/" + u.Role, Wants: []string{"site"}}); err != nil {
			t.Fatal(err)
		}
	}
	p.vpn.Store(&core.VPN{Range: "10.71.12.0/24", Here: "10.71.12.1", Door: core.DoorAdmins})
	for _, u := range []*User{boss, c} {
		p.give(t.Context(), u, true, report{Letter: Letter{Path: "/sites/1", Subject: core.T("Down", "Kapalı")}, topic: "site"})
	}
	p.passOn(t.Context())
	l := all()
	if len(l) != 2 {
		t.Fatalf("%d messages", len(l))
	}
	for _, m := range l {
		if inside := strings.Contains(string(m.body), "https://10.71.12.1:8443/sites/1"); inside != (m.path == "/"+Admin) {
			t.Errorf("%s: %s", m.path, m.body)
		}
	}
}

func TestDueSites(t *testing.T) {
	p, _, _, c, other := open(t)
	for i, u := range []*User{c, other} {
		if _, err := p.DB.ExecContext(t.Context(), `INSERT INTO sites (user, server, domain, spec, created) VALUES (?, 1, ?, '{}', 0)`, u.ID, "s"+itoa(int64(i))+".example"); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.newWatches(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(t.Context(), `UPDATE watches SET due = 0`); err != nil {
		t.Fatal(err)
	}
	for set, want := range map[string]int{`suspended = 0, over = 0`: 2, `suspended = 0, over = 1`: 1, `suspended = 1, over = 0`: 1} {
		if _, err := p.DB.ExecContext(t.Context(), `UPDATE users SET `+set+` WHERE id = ?`, c.ID); err != nil {
			t.Fatal(err)
		}
		if due, err := p.dueSites(t.Context()); err != nil || len(due) != want {
			t.Errorf("%s: %d sites are due, want %d (%v)", set, len(due), want, err)
		}
	}
	// While an account moves, its sites are paused for the last round. Nobody gets a message about that.
	if _, err := p.DB.ExecContext(t.Context(), `UPDATE users SET suspended = 0, over = 0; INSERT INTO moves (user, source, target, at, state) VALUES (?, 1, 1, 0, 'going')`, c.ID); err != nil {
		t.Fatal(err)
	}
	for state, want := range map[string]int{"going": 2, "away": 1, "moved": 2} {
		if _, err := p.DB.ExecContext(t.Context(), `UPDATE moves SET state = ?`, state); err != nil {
			t.Fatal(err)
		}
		if due, err := p.dueSites(t.Context()); err != nil || len(due) != want {
			t.Errorf("move %s: %d sites are due, want %d (%v)", state, len(due), want, err)
		}
	}
}

// A backup that fails again and again reaches the people who asked for that, and nobody hears of a place that is not theirs.
func TestFailedBackupIsTold(t *testing.T) {
	p, boss, reseller, c, other := open(t)
	s, all := receiver(t, 200)
	for _, x := range []struct {
		u    *User
		path string
	}{{boss, "/boss"}, {reseller, "/reseller"}, {c, "/customer"}, {other, "/other"}} {
		if _, _, err := p.AddPlace(t.Context(), x.u, NewPlace{Kind: "address", URL: s.URL + x.path, Wants: []string{"backup"}}); err != nil {
			t.Fatal(err)
		}
	}
	own, err := p.DB.Exec(`INSERT INTO depots (owner, name, kind, created) VALUES (?, 'Kendi yerim', 's3', 0)`, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := own.LastInsertId()
	v, err := p.vaultOf(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		place Depot
		want  string
	}{{Depot{ID: 1, Kind: "local"}, "/boss /customer"}, {Depot{ID: id, Owner: c.ID, Name: "Kendi yerim", Kind: "s3"}, "/customer"}} {
		before := len(all())
		for range 5 {
			p.noteCopy(t.Context(), &v, &x.place, errors.New("no"))
		}
		p.passOn(t.Context())
		heard := []string{}
		for _, m := range all()[before:] {
			heard = append(heard, m.path)
		}
		slices.Sort(heard)
		if got := strings.Join(heard, " "); got != x.want {
			t.Errorf("place %d: %s hear of it, want %s", x.place.ID, got, x.want)
		}
	}
}
