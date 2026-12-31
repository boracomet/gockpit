package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

var side *httptest.Server // where the tools answer

// at leads an address of a tool to the test server, whatever host and port stand in it.
func dataAt(t *testing.T, to string) string {
	t.Helper()
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "https" || u.Port() != strconv.Itoa(core.ToolPort(8443)) {
		t.Fatalf("not the address of a tool: %q", to)
	}
	return side.URL + u.Path
}

func (p person) ticket(id int64) string {
	p.Helper()
	var d struct {
		OK   bool
		Data struct{ URL string }
	}
	if code := p.json("POST", "/databases/"+strconv.FormatInt(id, 10)+"/open", "", &d); code != 200 || !d.OK {
		p.Fatalf("cannot open database %d: %d", id, code)
	}
	return dataAt(p.T, d.Data.URL)
}

// look asks without following.
func (p person) look(method, to string, change func(*http.Request)) (*http.Response, string) {
	p.Helper()
	req, _ := http.NewRequest(method, to, nil)
	if change != nil {
		change(req)
	}
	c := *p.Client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	_, body := p.read(res, err)
	return res, body
}

func TestVisits(t *testing.T) {
	defne, bora := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	var mine struct{ Databases []struct{ ID int64 } }
	if defne.json("GET", "/databases", "", &mine); len(mine.Databases) == 0 {
		t.Fatal("no database in the sample")
	}
	id := mine.Databases[0].ID

	// The page for browsers leads there without a redirect and without telling where it came from.
	res, err := defne.PostForm(site.URL+"/databases/"+strconv.FormatInt(id, 10)+"/open", nil)
	if _, body := defne.read(res, err); res.StatusCode != 200 || !strings.Contains(res.Header.Get("Refresh"), "/enter/") || res.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(body, "/enter/") {
		t.Fatalf("the page before a tool: %d %v", res.StatusCode, res.Header)
	}

	// Somebody else's ticket opens nothing, and it is used up afterwards.
	ticket := defne.ticket(id)
	for _, p := range []person{bora, defne} {
		if res, _ := p.look("GET", ticket, nil); res.StatusCode != http.StatusGone {
			t.Fatalf("a ticket in the wrong hands gave %d", res.StatusCode)
		}
	}

	ticket = defne.ticket(id)
	res, _ = defne.look("GET", ticket, nil)
	home := res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !regexp.MustCompile(`^/v/[A-Za-z0-9]+/$`).MatchString(home) {
		t.Fatalf("a ticket gave %d to %q", res.StatusCode, home)
	}
	if k := res.Cookies(); len(k) != 1 || k[0].Path != home || !k[0].HttpOnly || !k[0].Secure || k[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("the cookie of a visit: %v", k)
	}
	if res, _ := defne.look("GET", ticket, nil); res.StatusCode != http.StatusGone {
		t.Fatal("a ticket worked twice")
	}

	res, body := defne.look("GET", side.URL+home+"index.php?a=%2F&b", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer x")
		r.AddCookie(&http.Cookie{Name: "pma", Value: "2"})
	})
	if res.StatusCode != 200 || !strings.Contains(body, "/index.php base="+home) || !strings.Contains(body, "query=a=%2F&b") || !strings.Contains(body, "pma=2") {
		t.Fatalf("the tool: %d %s", res.StatusCode, body)
	}
	if strings.Contains(body, "__Host-") || strings.Contains(body, "__Secure-visit") || !strings.Contains(body, "auth=[]") {
		t.Fatalf("the tool sees what is not for it: %s", body)
	}
	if k := res.Cookies(); len(k) != 1 || k[0].Name != "tool_sid" || k[0].Path != home || k[0].Domain != "" || !k[0].Secure {
		t.Fatalf("cookies of the tool: %v", k)
	}
	for k, want := range map[string]string{"Strict-Transport-Security": "", "Access-Control-Allow-Origin": "", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "SAMEORIGIN", "Cache-Control": "no-store"} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s is %q", k, got)
		}
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "form-action 'self'") {
		t.Error("the tool may send forms anywhere")
	}

	// Without the cookie, from another site, by another person: nothing.
	if res, _ := bora.look("GET", side.URL+home, nil); res.StatusCode != http.StatusGone {
		t.Errorf("a stranger got %d", res.StatusCode)
	}
	if res, _ := defne.look("POST", side.URL+home, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); res.StatusCode != http.StatusGone {
		t.Errorf("another site got %d", res.StatusCode)
	}
	if res, _ := defne.look("GET", side.URL+"/databases", nil); res.StatusCode != http.StatusGone {
		t.Errorf("the panel answers at the port of the tools: %d", res.StatusCode)
	}
	if res, _ := defne.look("POST", side.URL+home, nil); res.StatusCode != 200 {
		t.Errorf("a form of the tool itself got %d", res.StatusCode)
	}

	// The end: by the tool, by the engine, by signing out.
	if res, _ := defne.look("GET", side.URL+home+".end", nil); res.StatusCode != http.StatusGone || len(here.Engine.Calls("visit.close")) == 0 {
		t.Errorf("the end of a visit: %d", res.StatusCode)
	}
	for _, end := range []func(home string){
		func(home string) { defne.look("GET", side.URL+home+"gone", nil) },
		func(string) { defne.post("/logout", nil) },
	} {
		res, _ := defne.look("GET", defne.ticket(id), nil)
		home := res.Header.Get("Location")
		if res, _ := defne.look("GET", side.URL+home, nil); res.StatusCode != 200 {
			t.Fatalf("a new visit gave %d", res.StatusCode)
		}
		end(home)
		if res, _ := defne.look("GET", side.URL+home, nil); res.StatusCode != http.StatusGone {
			t.Errorf("a visit goes on after its end: %d", res.StatusCode)
		}
	}
}
