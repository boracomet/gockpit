package web_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// call uses the plain API with an app password and without cookies.
func (h helper) call(method, path, body string, head map[string]string) (int, map[string]any) {
	h.Helper()
	req, _ := http.NewRequest(method, site.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.password)
	for k, v := range head {
		if req.Header.Del(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	code, raw := h.read((&http.Client{}).Do(req))
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	return code, out
}

func TestAPI(t *testing.T) {
	boss, guest := hire(t, "bora@panel.example", "change"), hire(t, "defne@kahve.example", "look")

	// The description holds what the account has, and nothing else.
	paths := func(h helper) map[string]any {
		code, d := h.call("GET", "/api", "", nil)
		p, _ := d["paths"].(map[string]any)
		if code != 200 || d["openapi"] != "3.1.0" || len(p) < 10 {
			t.Fatalf("description: %d %v", code, d["openapi"])
		}
		return p
	}
	if p := paths(boss); p["/api/make_account"] == nil || p["/api/show_server"] == nil {
		t.Error("the administrator misses something")
	}
	if p := paths(guest); p["/api/make_account"] != nil || p["/api/make_site"] != nil || p["/api/list_sites"] == nil {
		t.Error("a customer who only looks gets the wrong list")
	}

	var plans []struct{ Name, Role string }
	if err := json.Unmarshal([]byte(boss.must("list_packages", nil)), &plans); err != nil {
		t.Fatal(err)
	}
	plan := ""
	for _, p := range plans {
		if p.Role == "customer" {
			plan = p.Name
		}
	}
	code, d := boss.call("POST", "/api/make_account", `{"email":"api@kahve.example","name":"Api","short":"apiuser","package":"`+plan+`"}`, nil)
	if code != 200 || d["show"] == nil {
		t.Fatalf("make_account: %d %v", code, d)
	}
	if code, d := boss.call("POST", "/api/change_account", `{"account":"apiuser","name":"Yeni"}`, nil); code != 200 {
		t.Errorf("change_account: %d %v", code, d)
	}
	code, d = boss.call("POST", "/api/show_account", `{"account":"apiuser"}`, nil)
	if x, _ := d["person"].(map[string]any); code != 200 || x["name"] != "Yeni" || x["email"] != "api@kahve.example" {
		t.Errorf("show_account: %d %v", code, d["person"])
	}
	if code, d := boss.call("POST", "/api/remove_account", `{"account":"apiuser","confirm":"apiuser"}`, nil); code != 200 {
		t.Errorf("remove_account: %d %v", code, d)
	}

	for name, x := range map[string]struct {
		h      helper
		method string
		path   string
		body   string
		head   map[string]string
		want   int
	}{
		"no password":                 {boss, "POST", "/api/overview", `{}`, map[string]string{"Authorization": ""}, 401},
		"a wrong password":            {boss, "POST", "/api/overview", `{}`, map[string]string{"Authorization": "Bearer gp_no"}, 401},
		"another website":             {boss, "POST", "/api/overview", `{}`, map[string]string{"Origin": "https://evil.example"}, 403},
		"nothing sent":                {boss, "POST", "/api/overview", ``, nil, 200},
		"a list instead of fields":    {boss, "POST", "/api/overview", `[1]`, nil, 422},
		"a field nobody knows":        {boss, "POST", "/api/overview", `{"x":1}`, nil, 422},
		"a missing field":             {boss, "POST", "/api/show_site", `{}`, nil, 422},
		"something nobody knows":      {boss, "POST", "/api/dance", `{}`, nil, 404},
		"a customer makes an account": {guest, "POST", "/api/make_account", `{"email":"x@y.example"}`, nil, 404},
		"only looking, and changes":   {guest, "POST", "/api/make_site", `{"domain":"x.example"}`, nil, 404},
	} {
		if code, d := x.h.call(x.method, x.path, x.body, x.head); code != x.want {
			t.Errorf("%s: %d, want %d: %v", name, code, x.want, d)
		}
	}
	// Who is signed in with a browser may read the description, and cannot use anything.
	if code, _ := boss.get("/api"); code != 200 {
		t.Errorf("the description in a browser: %d", code)
	}
	if code, _ := boss.read(boss.Post(site.URL+"/api/overview", "application/json", strings.NewReader(`{}`))); code != 401 {
		t.Errorf("a browser gets in: %d", code)
	}
}
