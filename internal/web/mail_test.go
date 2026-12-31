package web_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The letters of a mailbox and of a domain go with them, and a new owner of the name starts empty.
func TestMailGoesWithTheMailbox(t *testing.T) {
	p := enter(t, "bora@panel.example")
	cleared := func() string {
		out := ""
		for _, c := range here.Engine.Calls("mail.clear") {
			out += string(c.In) + "\n"
		}
		return out
	}
	if code, body := p.post("/mail", url.Values{"domain": {"mektup.example"}, "user": {"1"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	find := func() (d panel.MailDomain) {
		var v struct {
			Domains []panel.MailDomain `json:"domains"`
		}
		p.json("GET", "/mail", "", &v)
		for _, x := range v.Domains {
			if x.Name == "mektup.example" {
				d = x
			}
		}
		return d
	}
	at := "/mail/" + strconv.FormatInt(find().ID, 10)
	if code, body := p.post(at+"/boxes", url.Values{"name": {"nil"}, "password": {"Mektup-Kutusu-2026"}, "quota": {"100"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	boxes := find().Boxes
	if len(boxes) != 1 {
		t.Fatalf("mailbox not made: %+v", boxes)
	}
	before := strings.Count(cleared(), "nil@mektup.example")
	if code, body := p.post(at+"/boxes/"+strconv.FormatInt(boxes[0].ID, 10)+"/remove", nil); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if n := strings.Count(cleared(), "nil@mektup.example"); before != 1 || n != 2 {
		t.Errorf("cleared %d times before and %d times after: %s", before, n, cleared())
	}
	if code, body := p.post(at+"/remove", url.Values{"confirm": {"mektup.example"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if n := strings.Count(cleared(), `"domains":["mektup.example"]`); n != 2 {
		t.Errorf("the domain was cleared %d times: %s", n, cleared())
	}
}

// Mail or DNS of a domain that somebody else brings here later must not lock the sites below it.
func TestSiteBelowForeignDomain(t *testing.T) {
	defne, boss := enter(t, "defne@kahve.example"), enter(t, "bora@panel.example")
	if code, body := defne.post("/sites", url.Values{"kind": {"static"}, "domain": {"dukkan.carsi.example"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var id int64
	for range 100 {
		var sites []struct {
			ID     int64  `json:"id"`
			Domain string `json:"domain"`
		}
		defne.json("GET", "/sites", "", &sites)
		for _, s := range sites {
			if s.Domain == "dukkan.carsi.example" {
				id = s.ID
			}
		}
		if id != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, body := boss.post("/mail", url.Values{"domain": {"carsi.example"}, "user": {"1"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	at := "/sites/" + strconv.FormatInt(id, 10)
	if code := defne.json("POST", at, `{"cache":true}`, nil); code != 200 {
		t.Errorf("own site cannot be changed: %d", code)
	}
	if code := defne.json("POST", at, `{"aliases":["yeni.carsi.example"]}`, nil); code < 400 {
		t.Error("took a new name below a domain of somebody else")
	}
}

// The rare settings of a site: what one form sends must not empty the lists of another one.
func TestRareSettings(t *testing.T) {
	p := enter(t, "bora@panel.example")
	var sites []core.Site
	p.json("GET", "/sites", "", &sites)
	at := ""
	for _, s := range sites {
		if s.Kind == core.KindPHP {
			at = "/sites/" + strconv.FormatInt(s.ID, 10)
			break
		}
	}
	look := func() (s core.Site) {
		var v struct {
			S core.Site `json:"site"`
		}
		p.json("GET", at, "", &v)
		return v.S
	}
	if code, body := p.post(at, url.Values{"pages": {"404=/404.html\r\n500=/500.html"}, "php.ini": {"session.gc_maxlifetime=7200"}, "php.without": {"imagick"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if code, body := p.post(at+"/folders", url.Values{"path": {"/yonetim/"}, "name": {"nil"}, "password": {"Klasor-Parola-2026"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if code, body := p.post(at, url.Values{"hotlink": {"on"}, "friends": {"*.google.com"}, "no_robots": {"on"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	s := look()
	if len(s.Pages) != 2 || s.PHP.Ini["session.gc_maxlifetime"] != "7200" || len(s.PHP.Without) != 1 || len(s.Folders) != 1 || s.Folders[0].Path != "/yonetim" || !s.Hotlink || !s.NoRobots {
		t.Errorf("got %+v", s)
	}
	if code, _ := p.post(at, url.Values{"pages": {"404=/404.html"}, "php.ini": {""}}); code != 200 {
		t.Error("cannot take lines away")
	}
	if s = look(); len(s.Pages) != 1 || len(s.PHP.Ini) != 0 {
		t.Errorf("lines stayed: %v %v", s.Pages, s.PHP.Ini)
	}
	if code := p.json("POST", at, `{"php":{"ini":{"extension":"/home/x.so"}}}`, nil); code < 400 {
		t.Error("a site can load its own extension")
	}
	if code, _ := p.post(at+"/folders", url.Values{"path": {"/yonetim"}, "name": {"nil"}, "remove": {"1"}}); code != 200 || len(look().Folders) != 0 {
		t.Error("the folder still asks for a password")
	}
}
