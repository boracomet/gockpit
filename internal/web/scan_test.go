package web_test

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestScan(t *testing.T) {
	defne, kaan, boss := enter(t, "defne@kahve.example"), enter(t, "kaan@yazilim.example"), enter(t, "bora@panel.example")
	code, body := defne.get("/scan")
	if code != 200 || !strings.Contains(body, "Php.Webshell.Generic-9") || !strings.Contains(body, "cache.php") || strings.Contains(body, "/scan/nights") {
		t.Fatalf("%d %s", code, body)
	}
	if code, body = boss.get("/scan"); code != 200 || !strings.Contains(body, "/scan/nights") {
		t.Errorf("the administrator sees no switch for the nights: %d", code)
	}
	if code, body = defne.post("/scan/lock", url.Values{"path": {"sites/kahve.example/public/x.php"}}); code != 200 {
		t.Errorf("lock: %d %s", code, body)
	}
	if c := here.Engine.Calls("scan.do"); len(c) != 1 || !strings.Contains(string(c[0].In), `"what":"lock"`) || !strings.Contains(string(c[0].In), `"paths":["sites/kahve.example/public/x.php"]`) {
		t.Errorf("asked the engine for %+v", c)
	}
	if code, _ = defne.post("/scan/burn", url.Values{"path": {"x"}}); code != 404 {
		t.Errorf("a word nobody knows: %d", code)
	}
	if code, _ = defne.post("/scan/nights", url.Values{"on": {"true"}}); code < 400 {
		t.Errorf("a customer switches the nights: %d", code)
	}
	var id int64
	if err := here.Panel.DB.QueryRowContext(context.Background(), `SELECT id FROM users WHERE email = 'defne@kahve.example'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	q := "?user=" + strconv.FormatInt(id, 10)
	if code, body = kaan.get("/scan" + q); code != 404 && code != 403 {
		t.Errorf("a stranger sees the findings: %d", code)
	}
	if code, _ = kaan.post("/scan/lock"+q, url.Values{"path": {"sites/kahve.example/public/x.php"}}); code != 404 && code != 403 {
		t.Errorf("a stranger locks files up: %d", code)
	}
}

// The letter about findings goes to the owner of the files, once.
func TestScanLetter(t *testing.T) {
	ctx := context.Background()
	here.Engine.Say("scan.news", []map[string]any{{"account": "defne", "found": []map[string]string{{"path": "sites/kahve.example/public/kotu.php", "name": "Php.Test-1"}}}})
	defer here.Engine.Say("scan.news", []any{})
	count := func() (n int) {
		t.Helper()
		if err := here.Panel.DB.QueryRowContext(ctx, `SELECT count(*) FROM letters WHERE mark LIKE 'virus:%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	servers, err := here.Panel.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defne := enter(t, "defne@kahve.example")
	var place int64
	if code := defne.json("POST", "/notices", `{"kind":"address","name":"tarama","url":"https://tarama.example/x","wants":["virus"]}`, nil); code != 200 {
		t.Fatalf("no place for messages: %d", code)
	}
	if err := here.Panel.DB.QueryRowContext(ctx, `SELECT id FROM places WHERE name = 'tarama'`).Scan(&place); err != nil {
		t.Fatal(err)
	}
	here.Panel.WatchScans(ctx, servers[0])
	here.Panel.WatchScans(ctx, servers[0])
	if n := count(); n != 1 {
		t.Errorf("%d letters", n)
	}
	var n int
	if err := here.Panel.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE place = ?`, place).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d messages for the place (%v)", n, err)
	}
	if code := defne.json("POST", fmt.Sprintf("/notices/%d/remove", place), "{}", nil); code != 200 {
		t.Errorf("the place stays: %d", code)
	}
}
