package web_test

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/web"
)

func TestMailLists(t *testing.T) {
	defne := enter(t, "defne@kahve.example")
	_, at := box(defne)
	lists := at[:strings.Index(at, "/boxes/")] + "/lists"
	if code, body := defne.get(lists); code != 200 || !strings.Contains(body, `name="owners"`) || !strings.Contains(body, "defne@kahve.example") {
		t.Fatal(code, body)
	}
	var d web.Done
	if code := defne.json("POST", lists, `{"name":"Haber","title":"Kahve haberleri","kind":"news","owners":"defne@kahve.example"}`, &d); code != 200 || d.Go != lists+"/haber" {
		t.Fatal(code, d)
	}
	for in, want := range map[string]int{
		`{"name":"haber","owners":"a@b.example"}`:       422,
		`{"name":"info","owners":"a@b.example"}`:        422, // a mailbox
		`{"name":"x-join","owners":"a@b.example"}`:      422,
		`{"name":"yeni","owners":""}`:                   422,
		`{"name":"yeni","owners":"yeni@kahve.example"}`: 422,
	} {
		if code := defne.json("POST", lists, in, nil); code != want {
			t.Errorf("%s: %d", in, code)
		}
	}
	if code := defne.json("POST", strings.TrimSuffix(lists, "/lists")+"/boxes", `{"name":"haber-owner","password":"Uzun-Parola-2026"}`, nil); code != 422 {
		t.Error("a mailbox took an address of a list:", code)
	}
	state := func() core.MailList {
		t.Helper()
		for _, x := range stateOf(t).Domains {
			if x.Name == "kahve.example" && len(x.Lists) > 0 {
				return x.Lists[0]
			}
		}
		return core.MailList{}
	}
	if l := state(); l.Name != "haber" || l.Talk || l.Closed {
		t.Errorf("%+v", l)
	}
	if code := defne.json("POST", lists+"/haber", `{"tag":true,"join":false}`, nil); code != 200 {
		t.Error(code)
	}
	if l := state(); !l.Tag || !l.Closed || l.Title != "Kahve haberleri" || len(l.Owners) != 1 {
		t.Errorf("%+v", l)
	}
	if code, body := defne.get(lists + "/haber"); code != 200 || !strings.Contains(body, "haber-leave@kahve.example") || strings.Contains(body, "haber-join@") || !strings.Contains(body, "ayse@posta.example") {
		t.Error(code, body)
	}
	if code := defne.json("POST", lists+"/haber/people", `{"add":"a@b.example; c@d.example"}`, &d); code != 200 {
		t.Error(code, d)
	}
	if code := defne.json("POST", lists+"/haber/people", `{"add":"not an address"}`, nil); code != 422 {
		t.Error(code)
	}
	for _, who := range []string{"ege@ajans.example", "kaan@yazilim.example"} {
		other := enter(t, who)
		for _, p := range []string{lists, lists + "/haber", lists + "/haber/people", lists + "/haber/remove"} {
			if code := other.json("POST", p, `{"name":"x","owners":"a@b.example"}`, nil); code != 404 {
				t.Errorf("%s at %s: %d", who, p, code)
			}
		}
	}
	if code := defne.json("POST", lists+"/haber/remove", `{}`, nil); code != 200 {
		t.Error(code)
	}
	if code, _ := defne.get(lists + "/haber"); code != 404 {
		t.Error(code)
	}
}
