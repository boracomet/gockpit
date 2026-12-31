package web_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func picture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 200, 50))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var (
	title  = regexp.MustCompile(`<title>[^<]* · ([^<]*)</title>`)
	colour = regexp.MustCompile(`href="(/brand/colour/[0-9a-f]{6}\?[^"]+)"`)
	logo   = regexp.MustCompile(`<img class="brand" src="(/brand/logo\?[^"]+)"`)
)

// Name, logo and colour of a reseller and of the whole panel: who sees which, before and after signing in, in every
// arrangement of the pages.
func TestBrands(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	boss, ege := somebody(t, "bora@panel.example"), somebody(t, "ege@ajans.example")
	t.Cleanup(func() {
		for _, x := range []struct {
			u  *panel.User
			id int64
		}{{boss, 0}, {ege, ege.ID}} {
			_, _, _ = p.SetBrand(ctx, x.u, x.id, ""), p.SetColour(ctx, x.u, x.id, ""), p.DropLogo(ctx, x.u, x.id)
		}
	})
	is := func(what, body, name, hex string, picture, squirrel bool) {
		t.Helper()
		if m := title.FindStringSubmatch(body); m == nil || m[1] != name {
			t.Errorf("%s: the name is %q, not %q", what, m, name)
		}
		if m := colour.FindStringSubmatch(body); (m == nil) != (hex == "") || m != nil && !strings.HasPrefix(m[1], "/brand/colour/"+hex+"?") {
			t.Errorf("%s: the colour is %q, not %q", what, m, hex)
		}
		if logo.MatchString(body) != picture || strings.Contains(body, `class="logo"`) != squirrel {
			t.Errorf("%s: own logo %v, ours %v", what, logo.MatchString(body), strings.Contains(body, `class="logo"`))
		}
		if strings.Contains(body, "style=") || strings.Contains(body, "<style") {
			t.Errorf("%s: a style inside the page", what)
		}
	}
	selin, defne, egeHere, admin := enter(t, "selin@butik.example"), enter(t, "defne@kahve.example"), enter(t, "ege@ajans.example"), enter(t, "bora@panel.example")
	stranger := person{t, http.DefaultClient}
	page := func(q person, path string) string {
		t.Helper()
		code, body := q.get(path)
		if code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		return body
	}
	reseller := func() string { _, _, b := at(t, "panel.ajans.example").page("/login"); return b }

	is("nobody chose anything, a customer of the reseller", page(selin, "/"), "Gockpit", "", false, true)
	is("the address of the reseller", reseller(), "Ege Ajans", "", false, false)

	// The reseller chooses, on the page.
	if code, body := egeHere.post("/signin/brand", url.Values{"name": {"Ege Barındırma"}, "_own": {"1"}, "own": {"on"}, "colour": {"#ffcc00"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if err := p.SetLogo(ctx, ege, ege.ID, picture(t)); err != nil {
		t.Fatal(err)
	}
	for _, skin := range []string{"cpanel", "plesk", ""} {
		selin.post("/account/look", url.Values{"skin": {skin}, "locale": {"tr"}})
		is("their customer, "+skin, page(selin, "/"), "Ege Barındırma", "ffcc00", true, false)
	}
	is("the reseller", page(egeHere, "/sites"), "Ege Barındırma", "ffcc00", true, false)
	is("their address", reseller(), "Ege Barındırma", "ffcc00", true, false)
	is("a customer of somebody else", page(defne, "/"), "Gockpit", "", false, true)
	is("the administrator", page(admin, "/"), "Gockpit", "", false, true)
	is("the sign-in page of the panel", page(stranger, "/login"), "Gockpit", "", false, true)
	if code, body := selin.get(logo.FindStringSubmatch(page(selin, "/"))[1]); code != 200 || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("the logo at the address of the panel: %d", code)
	}
	member, _ := mate(t, "selin@butik.example", panel.SaveMate{Email: "yardim@butik.example", Role: panel.RoleAll})
	is("the team of their customer", page(enter(t, member.Email), "/"), "Ege Barındırma", "ffcc00", true, false)

	// The administrator chooses for everybody else.
	if code := admin.json("POST", "/signin/brand", `{"name":"Bizim Panel","colour":"7a1fa2"}`, nil); code != 200 {
		t.Fatal(code)
	}
	is("the sign-in page of the panel", page(stranger, "/login"), "Bizim Panel", "7a1fa2", false, false)
	is("a customer of the administrator", page(defne, "/"), "Bizim Panel", "7a1fa2", false, false)
	is("a customer of the reseller", page(selin, "/"), "Ege Barındırma", "ffcc00", true, false)
	if code := admin.json("POST", "/signin/brand", `{"colour":""}`, nil); code != 200 { // what is left out stays
		t.Fatal(code)
	}
	is("without the colour", page(defne, "/"), "Bizim Panel", "", false, false)
	req, _ := http.NewRequest("PUT", site.URL+"/signin/logo?user=0", bytes.NewReader(picture(t)))
	req.Header.Set("Origin", site.URL)
	if code, body := admin.read(admin.Do(req)); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	is("with a logo", page(defne, "/"), "Bizim Panel", "", true, false)
	if code, body := admin.get("/signin/logo?user=0"); code != 200 || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("the logo on the page of the administrator: %d", code)
	}
	if body := page(admin, "/signin"); !strings.Contains(body, `value="Bizim Panel"`) {
		t.Error("the page of the administrator does not have the name")
	}

	// Nobody else.
	for who, q := range map[string]person{"a customer": selin, "the team": enter(t, member.Email)} {
		if code := q.json("POST", "/signin/brand", `{"name":"x","colour":"#000000"}`, nil); code != 403 {
			t.Errorf("%s changes it: %d", who, code)
		}
	}
	// A reseller changes their own, whatever they write.
	if code := egeHere.json("POST", "/signin/brand", `{"user":0,"name":"Ege 2"}`, nil); code != 200 || p.Mine(ctx, 0).Name != "Bizim Panel" || p.Mine(ctx, ege.ID).Name != "Ege 2" {
		t.Errorf("a reseller changed the name of the panel: %d", code)
	}
	for _, c := range []string{"red", "#12345", "#1234567", "#12345g", "url(x)", "#fff;}"} {
		if code := egeHere.json("POST", "/signin/brand", `{"colour":"`+c+`"}`, nil); code != 422 {
			t.Errorf("%q is a colour: %d", c, code)
		}
	}
	if u := *ege; true {
		u.Via = "a program"
		if err := p.SetColour(ctx, &u, ege.ID, "#000000"); err == nil {
			t.Error("a program changes the colour")
		}
	}
	h := hire(t, "bora@panel.example", "change")
	if text := h.must("show_sign_in", nil); !strings.Contains(text, "Bizim Panel") {
		t.Errorf("an AI program does not see the name: %.300s", text)
	}
}

// The style sheet of a colour comes from the colour alone, and can be read whatever it is.
func TestColourSheet(t *testing.T) {
	c := person{t, http.DefaultClient}
	for _, x := range []string{"ffff00", "000000", "ffffff", "3a6ea5"} {
		res, err := http.Get(site.URL + "/brand/colour/" + x + "?1")
		if err != nil {
			t.Fatal(err)
		}
		code, body := c.read(res, nil)
		if code != 200 || res.Header.Get("Content-Type") != "text/css; charset=utf-8" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v", x, code, res.Header)
		}
		m := regexp.MustCompile(`--fill: light-dark\((#\w{6}), (#\w{6})\);`).FindStringSubmatch(body)
		if m == nil || core.Contrast(m[1], "#ffffff") < 4.5 || core.Contrast(m[2], "#18222f") < 4.5 {
			t.Errorf("%s: %q", x, m)
		}
	}
	for _, x := range []string{"red", "fff", "3a6ea5%7D", "..%2f..", "3a6ea5;"} {
		if code, _ := c.get("/brand/colour/" + x); code != 404 {
			t.Errorf("%s: %d", x, code)
		}
	}
}

// Letters look like the panel their reader knows.
func TestBrandInLetters(t *testing.T) {
	p, ctx := here.Panel, context.Background()
	port, in := postbox(t)
	if err := p.SetPost(ctx, nil, panel.Post{Host: "127.0.0.1", Port: port, From: "panel@example.com"}); err != nil {
		t.Fatal(err)
	}
	boss, ege := somebody(t, "bora@panel.example"), somebody(t, "ege@ajans.example")
	t.Cleanup(func() {
		_ = p.SetPost(ctx, nil, panel.Post{})
		_, _, _ = p.SetBrand(ctx, ege, ege.ID, ""), p.SetColour(ctx, ege, ege.ID, ""), p.DropLogo(ctx, ege, ege.ID)
		_, _ = p.SetBrand(ctx, boss, 0, ""), p.SetColour(ctx, boss, 0, "")
	})
	for i, err := range []error{p.SetBrand(ctx, ege, ege.ID, "Ege <Panel>"), p.SetColour(ctx, ege, ege.ID, "#ffcc00"), p.SetLogo(ctx, ege, ege.ID, picture(t)), p.SetBrand(ctx, boss, 0, "Bizim Panel")} {
		if err != nil {
			t.Fatal(i, err)
		}
	}
	for i, c := range []struct {
		email, name, colour string
		logo                bool
	}{{"selin@butik.example", "Ege <Panel>", core.ShadesOf("#ffcc00").Fill[0], true}, {"defne@kahve.example", "Bizim Panel", "#3a6ea5", false}} {
		u := somebody(t, c.email)
		subject := fmt.Sprintf("Look %d", i)
		if err := p.Tell(ctx, u, panel.Letter{Must: true, Mark: subject, Subject: core.T(subject, subject), Lines: []core.Text{core.T("A line", "Bir satır")}, Path: "/sites", Button: core.T("Open", "Aç")}); err != nil {
			t.Fatal(err)
		}
		l := wait(t, in, subject)
		if l.from != c.name || !strings.Contains(l.html, strings.ReplaceAll(strings.ReplaceAll(c.name, "<", "&lt;"), ">", "&gt;")) || strings.Count(l.html, c.colour) != 2 || strings.HasPrefix(l.logo, "\x89PNG") != c.logo || strings.Contains(l.html, "cid:logo") != c.logo || !strings.Contains(l.plain, "Bir satır") || strings.Contains(l.html, "ZgotmplZ") {
			t.Errorf("%s: from %q, %d bytes of logo, %s", c.email, l.from, len(l.logo), l.html)
		}
	}
}
