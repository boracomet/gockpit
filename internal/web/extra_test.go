package web_test

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
)

// Own limits of one customer, from the form, from a program, and as the customer sees them.
func TestExtraOnThePages(t *testing.T) {
	boss, kaan := enter(t, "bora@panel.example"), somebody(t, "kaan@yazilim.example")
	at := fmt.Sprintf("/customers/%d", kaan.ID)
	t.Cleanup(func() { boss.post(at+"/extra", url.Values{}) })
	now := func() panel.User { return *somebody(t, "kaan@yazilim.example") }
	if code, body := boss.post(at+"/extra", url.Values{"disk": {"5"}, "traffic": {"1,5"}, "domains": {"2"}, "cron": {""}, "_shell": {"1"}, "shell": {"on"}}); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if u := now(); u.Extra.Disk != 5120 || u.Extra.Traffic != 1536 || u.Extra.Domains != 2 || !u.Extra.Shell || u.Limits.Disk != kaan.Limits.Disk+5120 || !u.Limits.Shell {
		t.Errorf("%+v, together %+v", u.Extra, u.Limits)
	}
	for _, page := range []string{at, "/customers"} {
		if _, body := boss.get(page); !strings.Contains(html.UnescapeString(body), "Disk alanı +5 GB") {
			t.Errorf("%s does not say it", page)
		}
	}
	if _, body := enter(t, "kaan@yazilim.example").get("/account/usage"); !strings.Contains(body, "(5 GB ek)") {
		t.Error("the customer does not see it")
	}
	// A program says only what changes. The form says everything.
	if code := boss.json("POST", at+"/extra", `{"disk":1024}`, nil); code != 200 {
		t.Error(code)
	}
	if u := now(); u.Extra.Disk != 1024 || u.Extra.Domains != 2 {
		t.Errorf("%+v", u.Extra)
	}
	h := hire(t, "bora@panel.example", "change")
	h.must("give_more", map[string]any{"account": "kaan@yazilim.example", "mailboxes": 3})
	if u := now(); u.Extra.Mailboxes != 3 || u.Extra.Disk != 1024 {
		t.Errorf("%+v", u.Extra)
	}
	for _, v := range []url.Values{{"disk": {"-1"}}, {"disk": {"viel"}}, {"disk": {"NaN"}}, {"domains": {"1e12"}}} {
		if code, _ := boss.post(at+"/extra", v); code != 422 {
			t.Errorf("%v: %d", v, code)
		}
	}
	if code, _ := enter(t, "kaan@yazilim.example").post(at+"/extra", url.Values{"disk": {"9"}}); code != 403 {
		t.Errorf("the customer: %d", code)
	}
	if code, _ := boss.post(at+"/extra", url.Values{}); code != 200 || now().Extra.Disk != 0 || now().Limits.Disk != kaan.Limits.Disk {
		t.Errorf("taken back: %d %+v", code, now().Extra)
	}
}
