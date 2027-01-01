package web_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
)

func TestExtensions(t *testing.T) {
	bora, kaan, defne := enter(t, "bora@panel.example"), enter(t, "ege@ajans.example"), enter(t, "defne@kahve.example")
	type secret struct {
		Show []struct{ Value string } `json:"show"`
		Data struct{ ID int64 }       `json:"data"`
	}
	type list struct{ Extensions []panel.Extension }
	if _, body := defne.get("/"); strings.Contains(body, `href="/extensions"`) {
		t.Error("a menu entry that leads to nothing")
	}
	const in = `{"name":"Fatura","url":"https://fatura.example/gir?a=1&b=2","who":"reseller"}`
	for _, p := range []string{`{"name":"","url":"https://x.example"}`, `{"name":"x","url":"http://x.example"}`, `{"name":"x","url":"javascript:alert(1)"}`, `{"name":"x","url":"https://u:p@x.example"}`, `{"name":"x","url":"https://x.example?ticket=1"}`, `{"name":"x","url":"https://x.example","who":"root"}`} {
		if code := bora.json("POST", "/extensions", p, nil); code != 422 {
			t.Errorf("%s: %d", p, code)
		}
	}
	if code := kaan.json("POST", "/extensions", in, nil); code == 200 {
		t.Error("a reseller adds an extension")
	}
	var made, fresh secret
	if code := bora.json("POST", "/extensions", in, &made); code != 200 || len(made.Show) != 1 {
		t.Fatalf("%d %+v", code, made)
	}
	at := "/extensions/" + jsonID(made.Data.ID)
	defer bora.json("POST", at+"/remove", `{}`, nil)

	// Who sees it, and who does not.
	var l list
	if kaan.json("GET", "/extensions", "", &l); len(l.Extensions) != 1 || l.Extensions[0].URL != "" {
		t.Errorf("the reseller: %+v", l)
	}
	l = list{}
	if defne.json("GET", "/extensions", "", &l); len(l.Extensions) != 0 {
		t.Errorf("the customer: %+v", l)
	}
	if code := defne.json("GET", at+"/open", "", nil); code != 404 {
		t.Errorf("the customer opens it: %d", code)
	}
	for _, do := range []string{"", "/secret", "/remove"} {
		if code := kaan.json("POST", at+do, `{"name":"y"}`, nil); code == 200 {
			t.Errorf("a reseller: %s", do)
		}
	}
	if _, body := bora.get("/extensions"); !strings.Contains(body, "fatura.example") || strings.Contains(body, made.Show[0].Value) {
		t.Error("the page of the administrator")
	}

	ticket := func(key string) (panel.Ticket, bool) {
		t.Helper()
		var o struct{ URL string }
		if code := kaan.json("GET", at+"/open", "", &o); code != 200 {
			t.Fatal(code)
		}
		a, err := url.Parse(o.URL)
		if err != nil || a.Host != "fatura.example" || a.Query().Get("a") != "1" || a.Query().Get("b") != "2" {
			t.Fatalf("%v %s", err, o.URL)
		}
		body, sign, _ := strings.Cut(a.Query().Get("ticket"), ".")
		m := hmac.New(sha256.New, []byte(key))
		m.Write([]byte(body))
		raw, err := base64.RawURLEncoding.DecodeString(body)
		if err != nil || strings.Contains(string(raw), "@") {
			t.Errorf("%v %s", err, raw)
		}
		var k panel.Ticket
		if err := json.Unmarshal(raw, &k); err != nil {
			t.Error(err)
		}
		return k, hex.EncodeToString(m.Sum(nil)) == sign
	}
	one, ok := ticket(made.Show[0].Value)
	two, _ := ticket(made.Show[0].Value)
	if !ok || one.Role != "reseller" || one.User == 0 || one.Extension != made.Data.ID || one.Once == two.Once || one.Until == 0 {
		t.Errorf("%v %+v %+v", ok, one, two)
	}
	if code := bora.json("POST", at+"/secret", `{}`, &fresh); code != 200 || len(fresh.Show) != 1 {
		t.Fatal(code)
	}
	if _, ok := ticket(made.Show[0].Value); ok {
		t.Error("the old secret still signs")
	}
	if _, ok := ticket(fresh.Show[0].Value); !ok {
		t.Error("the new secret does not sign")
	}

	// A change keeps what was not sent, and a switched off one is gone for the others.
	if code := bora.json("POST", at, `{"off":true}`, nil); code != 200 {
		t.Error(code)
	}
	l = list{}
	if bora.json("GET", "/extensions", "", &l); len(l.Extensions) != 1 || l.Extensions[0].Name != "Fatura" || !l.Extensions[0].Off {
		t.Errorf("%+v", l)
	}
	if code := kaan.json("GET", at+"/open", "", nil); code != 404 {
		t.Errorf("open although it is off: %d", code)
	}
	if code := bora.json("GET", at+"/open", "", nil); code != 409 {
		t.Errorf("open although it is off: %d", code)
	}

	// Somebody who looks at the panel as another person, or a program, gets no ticket in their name.
	u := somebody(t, "ege@ajans.example")
	u.Via = "a program"
	if _, _, err := here.Panel.OpenExtension(t.Context(), u, made.Data.ID, 0); err == nil {
		t.Error("a ticket for a program")
	}
	u.Via, u.By = "", somebody(t, "bora@panel.example")
	if _, _, err := here.Panel.OpenExtension(t.Context(), u, made.Data.ID, 0); err == nil {
		t.Error("a ticket for somebody else")
	}
}

// Inside the panel an extension is locked into a frame, and at a website its ticket says which.
func TestExtensionInside(t *testing.T) {
	bora, defne := enter(t, "bora@panel.example"), enter(t, "defne@kahve.example")
	var made struct{ Data struct{ ID int64 } }
	if code := bora.json("POST", "/extensions", `{"name":"x","url":"https://x.example","place":"everywhere"}`, nil); code != 422 {
		t.Error(code)
	}
	if code := bora.json("POST", "/extensions", `{"name":"Sayaç","url":"https://sayac.example:8443/gir","place":"page"}`, &made); code != 200 {
		t.Fatal(code)
	}
	at := "/extensions/" + jsonID(made.Data.ID)
	defer bora.json("POST", at+"/remove", `{}`, nil)
	look := func(path string) (string, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", site.URL+path, nil)
		req.Header.Set("Accept", "text/html")
		res, err := defne.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatal(path, res.StatusCode)
		}
		return res.Header.Get("Content-Security-Policy"), string(b)
	}
	csp, body := look(at)
	if !strings.HasSuffix(csp, "; frame-src https://sayac.example:8443") || !strings.Contains(body, `<iframe src="https://sayac.example:8443/gir?ticket=`) || !strings.Contains(body, "sandbox=") || strings.Contains(body, "allow-top-navigation") {
		t.Error(csp, body)
	}
	if csp, _ := look("/extensions"); strings.Contains(csp, "frame-src") {
		t.Error("every page lets the frame in")
	}
	if code := defne.json("GET", "/sites/1"+at, "", nil); code != 404 {
		t.Errorf("at a website although it is not for them: %d", code)
	}

	bora.json("POST", at, `{"place":"site"}`, nil)
	if _, body := look("/sites/1/settings"); !strings.Contains(body, `href="/sites/1`+at+`"`) {
		t.Error("no tab at the website")
	}
	if code := defne.json("GET", at, "", nil); code != 422 {
		t.Errorf("without a website: %d", code)
	}
	if code := defne.json("GET", "/sites/3"+at, "", nil); code != 404 {
		t.Errorf("at the website of somebody else: %d", code)
	}
	if code := defne.json("GET", at+"/open?site=3", "", nil); code != 404 {
		t.Errorf("at the website of somebody else: %d", code)
	}
	var f struct{ Extra struct{ URL string } }
	if code := defne.json("GET", "/sites/1"+at, "", &f); code != 200 {
		t.Fatal(code)
	}
	_, ticket, _ := strings.Cut(f.Extra.URL, "ticket=")
	raw, _, _ := strings.Cut(ticket, ".")
	b, _ := base64.RawURLEncoding.DecodeString(raw)
	var k panel.Ticket
	if json.Unmarshal(b, &k) != nil || k.Site != 1 || k.Domain != "kahve.example" || k.Role != "customer" {
		t.Errorf("%s", b)
	}

	// At the address of the panel it could reach into the page around it.
	here, _ := url.Parse(site.URL)
	bora.json("POST", at, `{"place":"page","url":"https://`+here.Hostname()+`:9999/"}`, nil)
	if code := defne.json("GET", at, "", nil); code != 409 {
		t.Errorf("the panel inside itself: %d", code)
	}
	bora.json("POST", at, `{"off":true,"place":"site"}`, nil)
	if _, body := look("/sites/1/settings"); strings.Contains(body, at) {
		t.Error("a tab although it is off")
	}
}
