package web_test

import (
	"html"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

func TestLoadPage(t *testing.T) {
	p := enter(t, "bora@panel.example")
	for _, days := range []string{"", "?days=1", "?days=365", "?days=-4", "?days=x"} {
		code, body := p.get("/servers/1/load" + days)
		if code != 200 || strings.Count(body, `class="chart course"`) != 4 || !strings.Contains(body, `<title>`) || strings.Contains(body, "NaN") || strings.Contains(body, "ZgotmplZ") {
			t.Errorf("%s: %d, %d charts", days, code, strings.Count(body, `class="chart course"`))
		}
	}
	_, body := p.get("/servers/1/load?days=30")
	if body = html.UnescapeString(body); !strings.Contains(body, "yaklaşık 140 günde dolar") || !strings.Contains(body, `days=30" aria-current="page"`) {
		t.Error("the page does not say when the disk is full")
	}
	defer p.json("POST", "/servers/1/levels", `{"disk":90,"memory":95,"cpu":0}`, nil)
	if code := p.json("POST", "/servers/1/levels", `{"cpu":85}`, nil); code != 200 {
		t.Fatal(code)
	}
	var v struct {
		Levels  panel.Levels
		History engine.History
	}
	p.json("GET", "/servers/1/load", "", &v)
	if v.Levels != (panel.Levels{Disk: 90, Memory: 95, CPU: 85}) || len(v.History.List) == 0 { // what was left out stays
		t.Errorf("%+v, %d", v.Levels, len(v.History.List))
	}
	if code := p.json("POST", "/servers/1/levels", `{"cpu":100}`, nil); code != 422 {
		t.Errorf("more than there is: %d", code)
	}
	// A server with an older version does not know the question.
	old := here.Engine.Answers["sys.history"]
	defer here.Engine.On("sys.history", old)
	here.Engine.Say("sys.history", engine.History{List: []engine.Sample{}})
	if code, body := p.get("/servers/1/load"); code != 200 || strings.Contains(body, "chart course") {
		t.Errorf("without a history: %d", code)
	}
	defne := enter(t, "defne@kahve.example")
	if code := defne.json("GET", "/servers/1/load", "", nil); code != 404 && code != 403 {
		t.Errorf("a customer looks at the server: %d", code)
	}
	if code := defne.json("POST", "/servers/1/levels", `{"cpu":85}`, nil); code != 404 && code != 403 {
		t.Errorf("a customer changes levels: %d", code)
	}
	if code := defne.json("POST", "/doctor/aside", `{"id":"advice:root"}`, nil); code != 404 && code != 403 {
		t.Errorf("a customer puts advice aside: %d", code)
	}
}

func TestAdviceOnPage(t *testing.T) {
	p := enter(t, "bora@panel.example")
	type page struct {
		Findings, Aside []core.Finding
		Wrong           int
	}
	look := func() (v page, ids string) {
		p.json("GET", "/doctor", "", &v)
		for _, f := range v.Findings {
			if f.ID == core.Advice+"restart" && f.Link != "/servers/1" {
				t.Errorf("the link leads to %s", f.Link)
			}
			ids += f.ID + " "
		}
		return v, ids
	}
	before, ids := look()
	if !strings.Contains(ids, "advice:root") || !strings.Contains(ids, "advice:second") {
		t.Fatalf("%s", ids)
	}
	if code := p.json("POST", "/doctor/aside", `{"id":"advice:second"}`, nil); code != 200 {
		t.Fatal(code)
	}
	after, ids := look()
	if strings.Contains(ids, "advice:second") || len(after.Aside) != 1 || after.Wrong != before.Wrong-1 {
		t.Errorf("%s %+v %d", ids, after.Aside, after.Wrong)
	}
	if _, body := p.get("/doctor"); !strings.Contains(html.UnescapeString(body), "Kenara konan 1 öneri") || !strings.Contains(body, `name="back" value="on"`) {
		t.Error("the page hides it for good")
	}
	if code := p.json("POST", "/doctor/aside", `{"id":"service:redis-server"}`, nil); code != 422 {
		t.Errorf("something broken is put aside: %d", code)
	}
	p.json("POST", "/doctor/aside", `{"id":"advice:second","back":true}`, nil)
	if v, _ := look(); len(v.Aside) != 0 || v.Wrong != before.Wrong {
		t.Errorf("it did not come back: %+v", v.Aside)
	}
}
