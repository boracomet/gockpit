package web_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/builder"
	"github.com/boracomet/gockpit/internal/panel"
)

func TestBuilder(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	var done struct {
		Data panel.Site
		Task int64
	}
	if code := p.json("POST", "/sites", `{"domain":"kurulan.example","kind":"static"}`, &done); code != 200 {
		t.Fatal(code)
	}
	p.finish(done.Task)
	b := "/sites/" + jsonID(done.Data.ID) + "/build"
	defer func() { // her package has room for a few sites only, and other tests make some too
		if code := p.json("POST", strings.TrimSuffix(b, "/build")+"/remove", `{"confirm":"kurulan.example","files":true}`, nil); code != 200 {
			t.Error(code)
		}
	}()
	home := "sites/kurulan.example"
	send := func(path string, v url.Values, want int) string {
		t.Helper()
		code, body := p.form(b+path, v)
		if code != want {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		return body
	}
	var v struct {
		Extra panel.Build
	}
	look := func() *builder.Site {
		t.Helper()
		v.Extra = panel.Build{}
		if code := p.json("GET", b, "", &v); code != 200 {
			t.Fatal(code)
		}
		return v.Extra.Site
	}
	file := func(name string) (int, string) {
		return p.get("/files/get?path=" + url.QueryEscape(home+"/"+name))
	}
	if look() != nil {
		t.Fatal("there is something before anybody began")
	}
	if code, body := p.get(b); code != 200 || !strings.Contains(body, `name="start"`) {
		t.Fatal(code, body)
	}
	send("/start", url.Values{"start": {"restaurant"}, "name": {"Kahve & Kek"}}, 200)
	send("/start", url.Values{"start": {"soon"}}, 409)
	if s := look(); s == nil || len(s.Pages) != 3 || !v.Extra.Open || s.Online != 0 {
		t.Fatalf("%+v", v.Extra)
	}
	if code, _ := file("public/menu.html"); code == 200 {
		t.Fatal("visitors see it already")
	}

	// A part is changed as the window does it: the entries have numbers, and an empty one goes away.
	send("/part", url.Values{"page": {"menu"}, "at": {"1"}, "kind": {"prices"}, "title": {"Sıcaklar <b>"}, "_tint": {"1"}, "tint": {"on"}, "item1_title": {"Türk kahvesi"}, "item1_price": {"90 ₺"}, "item2_title": {""}, "item4_title": {"Çay"}}, 200)
	s := look()
	if x := s.Pages[1].Parts[0]; x.Title != "Sıcaklar <b>" || !x.Tint || len(x.Items) != 2 || x.Items[1].Title != "Çay" {
		t.Fatalf("%+v", x)
	}
	send("/part", url.Values{"page": {"index"}, "at": {"1"}, "kind": {"top"}, "title": {"x"}, "button": {"Bas"}, "link": {"javascript:alert(1)"}}, 422)
	send("/part", url.Values{"page": {"index"}, "at": {"9"}, "kind": {"top"}}, 404)
	send("/part", url.Values{"page": {"yok"}, "kind": {"top"}}, 422)
	for _, k := range builder.Kinds { // every kind can be added empty-handed
		send("/part", url.Values{"page": {"contact"}, "kind": {k.Name}}, 200)
	}
	if n := len(look().Pages[2].Parts); n != 1+len(builder.Kinds) {
		t.Fatal(n)
	}
	// The last of them is the shop. Delivery is paid in the same currency.
	last := strconv.Itoa(1 + len(builder.Kinds))
	shop := url.Values{"page": {"contact"}, "at": {last}, "kind": {"shop"}, "title": {"Sipariş"}, "item1_title": {"Kahve"}, "item1_price": {"90 ₺"}, "carry": {"30 $"}}
	send("/part", shop, 422)
	shop.Set("carry", "30 ₺")
	shop.Set("free", "500 ₺")
	send("/part", shop, 200)
	if x := look().Pages[2].Parts[len(builder.Kinds)]; x.Carry != "30 ₺" || x.Free != "500 ₺" {
		t.Fatalf("%+v", x)
	}
	if _, body := p.get(b + "?page=contact"); !strings.Contains(body, `value="500 ₺"`) {
		t.Error("the window does not show what delivery costs")
	}
	// Somebody counts, two are ordered, and saving the window without touching the number does not count anew.
	good := func() builder.Item { return look().Pages[2].Parts[len(builder.Kinds)].Items[0] }
	shop.Set("item1_stock", "7")
	send("/part", shop, 200)
	first := good()
	req, _ := http.NewRequest("PUT", site.URL+"/files/put?path="+url.QueryEscape(home+"/.messages/stock.json"), strings.NewReader(`{"`+first.Lot+`:7":2}`))
	if code, body := p.read(p.Do(req)); code != 200 {
		t.Fatal(code, body)
	}
	if look(); len(v.Extra.Left) != 1 || v.Extra.Left[0].Left != "5" {
		t.Fatalf("%+v", v.Extra.Left)
	}
	shop.Set("item1_stock", "5")
	shop.Set("item1_had", "5")
	shop.Set("item1_lot", first.Lot)
	if send("/part", shop, 200); good() != first {
		t.Fatalf("%+v %+v", good(), first)
	}
	shop.Set("item1_stock", "9")
	if send("/part", shop, 200); good().Stock != "9" || good().Lot == first.Lot {
		t.Fatalf("%+v %+v", good(), first)
	}
	send("/do/up", url.Values{"page": {"contact"}, "at": {"2"}}, 200)
	send("/do/copy", url.Values{"page": {"contact"}, "at": {"1"}}, 200)
	send("/do/remove", url.Values{"page": {"contact"}, "at": {"3"}}, 200)
	if x := look().Pages[2].Parts; x[0].Kind != "top" || x[1].Kind != "top" || x[2].Kind != "text" {
		t.Fatalf("%+v", x)
	}

	before := look().Pages[2].Parts
	send("/do/move", url.Values{"page": {"contact"}, "at": {"1"}, "to": {"4"}}, 200)
	if x := look().Pages[2].Parts; len(x) != len(before) || x[3].Kind != before[0].Kind || x[0].Kind != before[1].Kind || x[2].Kind != before[3].Kind {
		t.Fatalf("%+v", x)
	}
	send("/do/move", url.Values{"page": {"contact"}, "at": {"4"}, "to": {"1"}}, 200)
	if x := look().Pages[2].Parts; x[0].Kind != before[0].Kind || x[3].Kind != before[3].Kind {
		t.Fatalf("%+v", x)
	}
	send("/do/move", url.Values{"page": {"contact"}, "at": {"1"}, "to": {"99"}}, 404)

	// Pages: the button on the first page follows when its page gets another address.
	if body := send("/page", url.Values{"new": {"on"}, "title": {"Çalışma Saatleri"}}, 200); !strings.Contains(body, "page=calisma-saatleri") {
		t.Fatal(body)
	}
	send("/page", url.Values{"new": {"on"}, "title": {"Çalışma saatleri"}}, 422)
	send("/page", url.Values{"page": {"menu"}, "title": {"Liste"}, "slug": {"liste"}}, 200)
	if s = look(); s.Pages[0].Parts[0].Link != "liste.html" {
		t.Fatalf("the button leads to %s", s.Pages[0].Parts[0].Link)
	}
	send("/do/page-remove", url.Values{"page": {"index"}}, 409)
	send("/do/page-up", url.Values{"page": {"calisma-saatleri"}}, 200)
	send("/look", url.Values{"name": {"Kahve"}, "look": {"night"}, "font": {"book"}, "foot": {"© Kahve"}, "lang": {"tr"}}, 200)
	send("/look", url.Values{"look": {"x"}}, 422)

	// A picture, and how the preview shows it
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	req, _ = http.NewRequest("PUT", site.URL+"/files/put?path="+url.QueryEscape(home+"/public/pictures/fincan 1.png"), &pic)
	if code, body := p.read(p.Do(req)); code != 200 {
		t.Fatal(code, body)
	}
	if look(); len(v.Extra.Pictures) != 1 {
		t.Fatal(v.Extra.Pictures)
	}
	send("/part", url.Values{"page": {"index"}, "at": {"1"}, "kind": {"top"}, "title": {"Merhaba"}, "picture": {"fincan 1.png"}}, 200)
	get := func(path string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", site.URL+b+"/see/"+path, nil)
		res, err := p.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res
	}
	if res := get("pictures/fincan%201.png"); res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || res.ContentLength < 50 {
		t.Fatal(res.StatusCode, res.Header)
	}
	if code, body := p.get(b + "/see/index.html"); code != 200 || !strings.Contains(body, `src="pictures/fincan%201.png"`) || !strings.Contains(body, "Merhaba") {
		t.Fatal(code, body)
	}
	res := get("liste.html")
	if c := res.Header.Get("Content-Security-Policy"); res.StatusCode != 200 || !strings.Contains(c, "default-src 'none'") || strings.Contains(c, "script-src") {
		t.Fatal(res.StatusCode, c)
	}
	for _, path := range []string{"yok.html", "pictures/yok.png", "pictures/..%2f..%2f.builder.json", "..%2f..%2f.builder.json"} {
		if res := get(path); res.StatusCode != 404 {
			t.Errorf("%s: %d", path, res.StatusCode)
		}
	}
	if code, body := p.get(b + "?page=liste"); code != 200 || !strings.Contains(body, "Sıcaklar &lt;b&gt;") || !strings.Contains(body, "see/liste.html") {
		t.Fatal(code, body)
	}

	// Online. What somebody made by hand stays until they say otherwise, and a page that went away goes away there too.
	if code := p.json("POST", "/files/write", `{"path":"`+home+`/public/index.html","text":"<h1>elle</h1>"}`, nil); code != 200 {
		t.Fatal(code)
	}
	// One of the parts is a form, and a website of plain files cannot take words in.
	send("/part", url.Values{"page": {"contact"}, "at": {"1"}, "kind": {"form"}, "title": {"Yazın"}, "to": {"kein"}}, 422)
	send("/publish", url.Values{}, 409)
	var on struct{ Task int64 }
	if code := p.json("POST", b+"/do/php", `{}`, &on); code != 200 || on.Task == 0 {
		t.Fatal(code, on)
	}
	p.finish(on.Task)
	box := strings.TrimSuffix(b, "/build") + "/messages"
	var letters struct {
		Extra struct{ Messages []builder.Message }
	}
	const name = "1798770000-0123456789abcdef"
	for n, text := range map[string]string{name: `{"at":1798770000,"name":"<i>Ada</i>","email":"ada@ornek.example","text":"Merhaba <script>","more":[{"title":"Tel","text":"555"}]}`, "1798770001-0123456789abcdef": `{broken`, "fremd": `{"name":"x"}`} {
		req, _ := http.NewRequest("PUT", site.URL+"/files/put?path="+url.QueryEscape(home+"/.messages/"+n+".json"), strings.NewReader(text))
		if code, body := p.read(p.Do(req)); code != 200 {
			t.Fatal(code, body)
		}
	}
	if code := p.json("GET", box, "", &letters); code != 200 || len(letters.Extra.Messages) != 1 || letters.Extra.Messages[0].ID != name {
		t.Fatal(code, letters)
	}
	if _, body := p.get(box); strings.Contains(body, "<i>Ada") || strings.Contains(body, "Merhaba <script>") || !strings.Contains(body, "555") {
		t.Error("the page with the messages")
	}
	if code := p.json("POST", box+"/..%2F..%2Fx/remove", `{}`, nil); code == 200 {
		t.Error("any file can be removed")
	}
	if code := p.json("POST", box+"/"+name+"/remove", `{}`, nil); code != 200 {
		t.Error(code)
	}
	letters.Extra.Messages = nil
	if p.json("GET", box, "", &letters); len(letters.Extra.Messages) != 0 {
		t.Error("it is still there")
	}

	if body := send("/publish", nil, 409); !strings.Contains(body, "index.html") {
		t.Fatal(body)
	}
	if _, body := file("public/index.html"); !strings.Contains(body, "elle") {
		t.Fatal(body)
	}
	send("/publish", url.Values{"replace": {"on"}}, 200)
	if code, body := file("public/index.html"); code != 200 || !strings.Contains(body, "Merhaba") {
		t.Fatal(code, body)
	}
	if code, body := file("public/style.css"); code != 200 || !strings.Contains(body, "color-scheme: dark") {
		t.Fatal(code)
	}
	if s = look(); v.Extra.Open || s.Online == 0 {
		t.Fatal("it does not know that it is online")
	}
	send("/do/page-remove", url.Values{"page": {"liste"}}, 200)
	if s = look(); !v.Extra.Open || s.Pages[0].Parts[0].Link == "liste.html" {
		t.Fatal("a button leads to a page that is gone")
	}
	send("/publish", nil, 200)
	if code, _ := file("public/liste.html"); code == 200 {
		t.Fatal("the page is still online")
	}

	// A whole website at once, as programs do it
	if code := p.json("POST", b, `{"site":{"name":"Tek","pages":[{"title":"Bir","parts":[{"kind":"text","title":"Selam","text":"a\n\n- b"}]}]},"publish":true}`, nil); code != 200 {
		t.Fatal(code)
	}
	if _, body := file("public/index.html"); !strings.Contains(body, "Selam") || !strings.Contains(body, `<li>b</li>`) {
		t.Fatal(body)
	}
	if code := p.json("POST", b, `{"site":{"name":"Tek","pages":[{"title":"Bir","parts":[{"kind":"script"}]}]}}`, nil); code != 422 {
		t.Fatal(code)
	}
	send("/do/drop", nil, 200)
	if look() != nil {
		t.Fatal("it is still there")
	}
	if code, _ := file("public/index.html"); code != 200 {
		t.Fatal("the pages that were online are gone")
	}

	// Others stay outside, and a site with a program of its own has no builder.
	kaan := enter(t, "kaan@yazilim.example")
	for _, path := range []string{b, b + "/see/index.html"} {
		if code, _ := kaan.get(path); code == 200 {
			t.Errorf("Kaan sees %s", path)
		}
	}
	for path, in := range map[string]string{"": `{"site":{"name":"x"}}`, "/start": `{"start":"soon"}`, "/look": `{}`, "/page": `{}`, "/part": `{}`, "/do/drop": `{}`, "/publish": `{}`} {
		if code := kaan.json("POST", b+path, in, nil); code < 400 {
			t.Errorf("Kaan changes %s: %d", path, code)
		}
	}
	var all []panel.Site
	p.json("GET", "/sites", "", &all)
	for _, x := range all {
		if x.Kind == "node" {
			if code := p.json("POST", "/sites/"+jsonID(x.ID)+"/build/start", `{"start":"soon"}`, nil); code != 409 {
				t.Errorf("%s: %d", x.Domain, code)
			}
		}
	}
}
