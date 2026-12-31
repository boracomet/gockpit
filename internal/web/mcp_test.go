package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/web"
)

// helper is an AI program with an app password.
type helper struct {
	person
	password string
	old      bool // speaks the protocol of 2025
}

type reply struct {
	Result struct {
		Type      string `json:"resultType"`
		Version   string `json:"protocolVersion"`
		Supported []string
		Guide     string `json:"instructions"`
		TTL       int    `json:"ttlMs"`
		Scope     string `json:"cacheScope"`
		Tools     []struct {
			Name   string `json:"name"`
			About  string `json:"description"`
			Schema struct {
				Type  string                    `json:"type"`
				Props map[string]map[string]any `json:"properties"`
				Need  []string                  `json:"required"`
			} `json:"inputSchema"`
			Notes struct {
				Look   bool `json:"readOnlyHint"`
				Danger bool `json:"destructiveHint"`
			} `json:"annotations"`
		} `json:"tools"`
		Content []struct{ Type, Text string } `json:"content"`
		Bad     bool                          `json:"isError"`
	} `json:"result"`
	Error *struct {
		Code int             `json:"code"`
		Msg  string          `json:"message"`
		Data json.RawMessage `json:"data"`
	} `json:"error"`
}

// ask sends one message. head changes or, when empty, takes away single headers.
func (h helper) ask(method string, params map[string]any, head map[string]string) (int, reply) {
	h.Helper()
	if params == nil {
		params = map[string]any{}
	}
	req, _ := http.NewRequest("POST", site.URL+"/mcp", nil)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+h.password)
	if h.old {
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	} else {
		if _, ok := params["_meta"]; !ok {
			params["_meta"] = map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}, "io.modelcontextprotocol/clientInfo": map[string]any{"name": "test", "version": "1"}}
		}
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)
		if n, ok := params["name"].(string); ok && method == "tools/call" {
			req.Header.Set("Mcp-Name", n)
		}
	}
	for k, v := range head {
		if req.Header.Del(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	req.Body, req.ContentLength = http.NoBody, 0
	req2, _ := http.NewRequest("POST", req.URL.String(), strings.NewReader(string(raw)))
	req2.Header = req.Header
	code, body := h.read((&http.Client{}).Do(req2)) // no cookies
	var out reply
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		h.Fatalf("%s: %v in %.300s", method, err, body)
	}
	return code, out
}

// use calls a tool and returns its text.
func (h helper) use(name string, args map[string]any) (string, bool) {
	h.Helper()
	code, r := h.ask("tools/call", map[string]any{"name": name, "arguments": args}, nil)
	if code != 200 || r.Error != nil || len(r.Result.Content) != 1 {
		h.Fatalf("%s: %d %+v", name, code, r.Error)
	}
	return r.Result.Content[0].Text, !r.Result.Bad
}

func (h helper) must(name string, args map[string]any) string {
	h.Helper()
	text, ok := h.use(name, args)
	if !ok {
		h.Fatalf("%s: %s", name, text)
	}
	return text
}

func (h helper) not(name string, args map[string]any, why string) {
	h.Helper()
	if text, ok := h.use(name, args); ok || !strings.Contains(text, why) {
		h.Errorf("%s %v: want %q, got %v %s", name, args, why, ok, text)
	}
}

var password = regexp.MustCompile(`gp_[A-Za-z0-9]+`)

func hire(t *testing.T, email, may string) helper {
	t.Helper()
	p := enter(t, email)
	if code, _ := p.post("/account/look", url.Values{"name": {"Deneme"}, "locale": {"en"}, "skin": {""}}); code != 200 {
		t.Fatal("no English")
	}
	t.Cleanup(func() { p.post("/account/look", url.Values{"name": {"Deneme"}, "locale": {"tr"}, "skin": {""}}) })
	var d web.Done
	if code := p.json("POST", "/ai", `{"program":"other","name":"Helper","may":"`+may+`"}`, &d); code != 200 || len(d.Show) != 3 {
		t.Fatalf("%s gets no app password: %d %+v", email, code, d)
	}
	return helper{person: p, password: password.FindString(d.Show[1].Value)}
}

func TestMCPWords(t *testing.T) {
	h := hire(t, "defne@kahve.example", "look")
	code, r := h.ask("server/discover", nil, nil)
	if code != 200 || r.Result.Type != "complete" || r.Result.Scope != "private" || r.Result.TTL == 0 || !strings.Contains(r.Result.Guide, "only look") {
		t.Errorf("discover: %d %+v", code, r.Result)
	}
	for name, x := range map[string]struct {
		method string
		params map[string]any
		head   map[string]string
		status int
		code   int
	}{
		"another method in the header": {"tools/list", nil, map[string]string{"Mcp-Method": "tools/call"}, 400, -32020},
		"no method in the header":      {"tools/list", nil, map[string]string{"Mcp-Method": ""}, 400, -32020},
		"no version in the header":     {"tools/list", nil, map[string]string{"MCP-Protocol-Version": ""}, 400, -32020},
		"another tool in the header":   {"tools/call", map[string]any{"name": "overview"}, map[string]string{"Mcp-Name": "remove_site"}, 400, -32020},
		"a version nobody knows":       {"tools/list", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2030-01-01"}}, map[string]string{"MCP-Protocol-Version": "2030-01-01"}, 400, -32022},
		"nothing about the program":    {"tools/list", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28"}}, nil, 400, -32602},
		"a method nobody knows":        {"tools/dance", nil, nil, 404, -32601},
		"the old greeting, new words":  {"initialize", nil, nil, 404, -32601},
		"a tool nobody knows":          {"tools/call", map[string]any{"name": "dance"}, nil, 200, -32602},
	} {
		if code, r := h.ask(x.method, x.params, x.head); code != x.status || r.Error == nil || r.Error.Code != x.code {
			t.Errorf("%s: %d %+v", name, code, r.Error)
		}
	}
	if code, r := h.ask("tools/call", map[string]any{"name": "overview"}, map[string]string{"Mcp-Name": "=?base64?b3ZlcnZpZXc=?="}); code != 200 || r.Error != nil {
		t.Errorf("a name in base64: %d %+v", code, r.Error)
	}

	h.old = true
	for asked, want := range map[string]string{"2025-06-18": "2025-06-18", "2025-03-26": "2025-03-26", "2024-11-05": "2025-11-25"} {
		if code, r := h.ask("initialize", map[string]any{"protocolVersion": asked, "capabilities": map[string]any{}}, map[string]string{"MCP-Protocol-Version": ""}); code != 200 || r.Result.Version != want || r.Result.Type != "" {
			t.Errorf("the old greeting in %s: %d %+v", asked, code, r.Result)
		}
	}
	if code, r := h.ask("ping", nil, nil); code != 200 || r.Error != nil {
		t.Errorf("ping: %d %+v", code, r.Error)
	}
	if code, r := h.ask("tools/list", nil, nil); code != 200 || len(r.Result.Tools) < 20 || r.Result.TTL != 0 {
		t.Errorf("tools in the old words: %d %d", code, len(r.Result.Tools))
	}

	send := func(body string, head map[string]string) (int, string) {
		req, _ := http.NewRequest("POST", site.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+h.password)
		for k, v := range head {
			if req.Header.Del(k); v != "" {
				req.Header.Set(k, v)
			}
		}
		return h.read((&http.Client{}).Do(req))
	}
	if code, body := send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); code != 202 || body != "" {
		t.Errorf("a message without a question: %d %s", code, body)
	}
	if code, body := send(`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/x"},{"jsonrpc":"2.0","id":"b","method":"ping"}]`, nil); code != 200 || strings.Count(body, `"result"`) != 2 {
		t.Errorf("several at once: %d %s", code, body)
	}
	if code, _ := send(`{`, nil); code != 400 {
		t.Errorf("no JSON: %d", code)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for name, head := range map[string]map[string]string{"no password": {"Authorization": ""}, "a wrong password": {"Authorization": "Bearer gp_nothing"}, "another website": {"Origin": "https://evil.example"}} {
		if code, _ := send(ping, head); code != 401 && code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// Whoever is signed in with a browser has no tools: another website could use them.
	if code, _ := h.read(h.Post(site.URL+"/mcp", "application/json", strings.NewReader(ping))); code != 401 {
		t.Errorf("a browser gets in: %d", code)
	}
	if code, _ := h.get("/mcp"); code != 405 {
		t.Errorf("GET: %d", code)
	}
}

// Every tool that only looks has to work for everybody who gets it, and nobody gets one that is refused.
func TestMCPLooking(t *testing.T) {
	things := map[string]any{"path": "/access", "server": 1, "who": "info"}
	for _, who := range []string{"bora@panel.example", "ege@ajans.example", "defne@kahve.example"} {
		h := hire(t, who, "look")
		var sites []struct{ Domain string }
		if err := json.Unmarshal([]byte(h.must("list_sites", nil)), &sites); err != nil {
			t.Fatal(err)
		}
		first := func(tool, key, name string) any {
			var all []map[string]any
			text := h.must(tool, nil)
			if key != "" {
				var m map[string]json.RawMessage
				_ = json.Unmarshal([]byte(text), &m)
				text = string(m[key])
			}
			_ = json.Unmarshal([]byte(text), &all)
			if len(all) == 0 {
				return nil
			}
			return all[0][name]
		}
		_, r := h.ask("tools/list", nil, nil)
		tried := 0
		for _, x := range r.Result.Tools {
			if !x.Notes.Look {
				t.Errorf("%s may only look and gets %s", who, x.Name)
				continue
			}
			args := map[string]any{}
			for _, n := range x.Schema.Need {
				args[n] = things[n]
				switch {
				case n == "site" && len(sites) > 0:
					args[n] = sites[0].Domain
				case n == "database":
					args[n] = first("list_databases", "", "name")
				case n == "domain" && (strings.Contains(x.Name, "mail") || x.Name == "find_letters"):
					args[n] = first("list_mail", "", "name")
				case n == "domain" && x.Name == "show_cloudflare_domain":
					args[n] = nil // nobody has linked an account
				case n == "domain":
					args[n] = first("list_domains", "zones", "name")
				case n == "account":
					args[n] = first("list_accounts", "", "email")
				case n == "path" && x.Name == "read_file" && len(sites) > 0:
					args[n] = "sites/" + sites[0].Domain + "/public/index.php"
				case n == "path" && x.Name == "folder_size":
					args[n] = "sites"
				case n == "path" && x.Name == "look_into_archive":
					args[n] = "sites/kahve.example/public/yedek.zip"
				case n == "id" && (strings.HasSuffix(x.Name, "_app") || strings.Contains(x.Name, "wordpress")):
					args[n] = first("list_apps", "", "id")
				case n == "id":
					args[n] = first("list_work", "", "id")
				}
			}
			if someNil(args) {
				continue // this person has none of these
			}
			if x.Name == "find_files" {
				args["name"] = "e"
			}
			text, ok := h.use(x.Name, args)
			files := strings.Contains(x.Name, "file") || slices.Contains([]string{"folder_size", "list_bin", "look_into_archive"}, x.Name)
			if !ok && x.Name != "read_file" && x.Name != "look_into_archive" && (!files && x.Name != "show_scan" || len(sites) > 0) { // not every site has these files, and without a site there are none
				t.Errorf("%s: %s %v: %s", who, x.Name, args, text)
			}
			if text == "" || text == "null" {
				t.Errorf("%s: %s says nothing", who, x.Name)
			}
			tried++
		}
		t.Logf("%s: %d of %d tools", who, tried, len(r.Result.Tools))
	}
}

func someNil(m map[string]any) bool {
	for _, v := range m {
		if v == nil {
			return true
		}
	}
	return false
}

func TestMCPWatch(t *testing.T) {
	h := hire(t, "defne@kahve.example", "change")
	h.must("set_watch", map[string]any{"site": "kahve.example", "every": 5, "word": "Kahve"})
	if s := h.must("show_watch", map[string]any{"site": "kahve.example"}); !strings.Contains(s, `"every":5`) || !strings.Contains(s, `"word":"Kahve"`) || !strings.Contains(s, `"path":"/"`) {
		t.Errorf("show_watch: %s", s)
	}
	h.must("set_watch", map[string]any{"site": "kahve.example", "every": 15, "word": ""})
	h.not("set_watch", map[string]any{"site": "kahve.example", "every": 2}, "")
	h.must("look_at_site", map[string]any{"site": "kahve.example"})
	h.must("check_site", map[string]any{"site": "kahve.example"})
	h.must("repair_site", map[string]any{"site": "kahve.example"})
	h.not("add_place", map[string]any{"kind": "address", "url": "https://127.0.0.1/x", "wants": []string{"site"}}, "")
	h.not("add_place", map[string]any{"kind": "pigeon"}, "Choose one")
	if s := h.must("add_place", map[string]any{"kind": "address", "url": "https://yapay.example/x", "name": "yapay", "wants": []string{"site"}}); !strings.Contains(s, "ecret") {
		t.Errorf("add_place: %s", s)
	}
	var l struct {
		Places []struct {
			ID   int64
			Kind string
			Name string
		}
	}
	text := h.must("list_places", nil)
	if err := json.Unmarshal([]byte(text), &l); err != nil || strings.Contains(text, "yapay.example/x") {
		t.Fatal(err, text)
	}
	for _, x := range l.Places {
		if x.Name == "yapay" {
			h.must("change_place", map[string]any{"id": x.ID, "wants": []string{"site", "backup"}})
			h.must("remove_place", map[string]any{"id": x.ID})
			h.not("remove_place", map[string]any{"id": x.ID}, "")
			return
		}
	}
	t.Error("the new place is not in the list")
}

func TestMCPBorders(t *testing.T) {
	h := hire(t, "defne@kahve.example", "change")
	_, r := h.ask("tools/list", nil, nil)
	for _, x := range r.Result.Tools {
		if strings.Contains(x.Name, "server") && x.Name != "read_server_rules" && x.Name != "look_at_old_server" || strings.Contains(x.Name, "account") {
			t.Errorf("a customer gets %s", x.Name)
		}
		if _, ok := x.Schema.Props["account"]; ok {
			t.Errorf("a customer is asked for an account by %s", x.Name)
		}
		if strings.HasPrefix(x.Name, "remove_") && !x.Notes.Danger {
			t.Errorf("%s does not say that it deletes", x.Name)
		}
	}
	for _, name := range []string{"make_account", "install_program", "ban_address"} {
		if _, r := h.ask("tools/call", map[string]any{"name": name, "arguments": map[string]any{}}, nil); r.Error == nil {
			t.Errorf("a customer can use %s", name)
		}
	}
	var others []struct {
		ID     int64
		Domain string
		Owner  string
	}
	boss := enter(t, "bora@panel.example")
	boss.json("GET", "/sites", "", &others)
	tried := false
	for _, s := range others {
		if s.Owner == "defne@kahve.example" {
			continue
		}
		tried = true
		h.not("show_site", map[string]any{"site": s.Domain}, "There is no")
		h.not("show_site", map[string]any{"site": s.ID}, "not")
		h.not("read_page", map[string]any{"path": "/sites/" + jsonID(s.ID)}, "not")
		break
	}
	if !tried {
		t.Fatal("nobody else has a site")
	}
	h.not("list_files", map[string]any{"account": "bora@panel.example"}, "")
	h.not("read_page", map[string]any{"path": "/security"}, "")
	h.not("read_page", map[string]any{"path": "https://evil.example/"}, "begins with /")
	h.not("read_page", map[string]any{"path": "//evil.example/"}, "begins with /")
	h.not("show_site", map[string]any{}, "missing")
	h.not("show_site", map[string]any{"site": "kahve.example", "more": 1}, "no field")
	h.not("remove_backup", map[string]any{"vault": 1, "place": 1, "backup": "../../../remove"}, "not possible")

	// An app password must not turn into more than it is, not even at the pages themselves.
	call := func(path, body string) int {
		req, _ := http.NewRequest("POST", site.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+h.password)
		req.Header.Set("Content-Type", "application/json")
		code, _ := h.read((&http.Client{}).Do(req))
		return code
	}
	for path, body := range map[string]string{"/ai": `{"program":"other","may":"change"}`, "/account/tokens": `{"name":"x"}`, "/account/password": `{"old":"x","password":"y"}`, "/account/2fa/start": `{}`} {
		if code := call(path, body); code < 400 {
			t.Errorf("an app password can use %s: %d", path, code)
		}
	}
	look := hire(t, "defne@kahve.example", "look")
	if _, r := look.ask("tools/call", map[string]any{"name": "site_do", "arguments": map[string]any{"site": "kahve.example", "what": "restart"}}, nil); r.Error == nil {
		t.Error("a program that may only look can restart a site")
	}

	// Removed is removed.
	var page struct {
		Programs []struct{ ID int64 }
	}
	h.json("GET", "/ai", "", &page)
	for _, x := range page.Programs {
		h.post("/account/tokens/"+jsonID(x.ID)+"/remove", nil)
	}
	req, _ := http.NewRequest("POST", site.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+h.password)
	if code, _ := h.read((&http.Client{}).Do(req)); code != 401 {
		t.Errorf("a removed program still gets in: %d", code)
	}
}

func TestMCPWork(t *testing.T) {
	h := hire(t, "defne@kahve.example", "change")
	made := h.must("make_site", map[string]any{"domain": "yapay.example", "kind": "static"})
	if !strings.Contains(made, `"state":"done"`) {
		t.Errorf("the answer does not say that the site is ready: %s", made)
	}
	if text := h.must("change_site", map[string]any{"site": "yapay.example", "aliases": []string{"zeka.example"}, "no_robots": true}); !strings.Contains(text, `"ok":true`) {
		t.Error(text)
	}
	if text := h.must("show_site", map[string]any{"site": "zeka.example"}); !strings.Contains(text, `"no_robots":true`) {
		t.Errorf("the change is not there: %.300s", text)
	}
	h.must("add_address_rule", map[string]any{"site": "yapay.example", "how": "same", "path": "/eski", "code": 301, "to": "/yeni", "note": "moved"})
	if text := h.must("show_address_rules", map[string]any{"site": "yapay.example", "as": "nginx"}); !strings.Contains(text, "/yeni") {
		t.Errorf("the rule is not there: %.300s", text)
	}
	if text := h.must("test_address", map[string]any{"site": "yapay.example", "minutes": 5}); !strings.Contains(text, "trycloudflare.com") {
		t.Errorf("no test address: %s", text)
	}
	h.must("end_test_address", map[string]any{"site": "yapay.example"})
	h.must("lock_countries", map[string]any{"site": "yapay.example", "mode": "only", "countries": []string{"TR"}})
	if text := h.must("show_gate", map[string]any{"site": "yapay.example"}); !strings.Contains(text, `"lands":["TR"]`) {
		t.Errorf("the lock is not there: %.300s", text)
	}
	h.must("set_mail_spam", map[string]any{"domain": "kahve.example", "strength": "strict", "block": []string{"@kotu.example"}})
	if text := h.must("show_mail", map[string]any{"domain": "kahve.example"}); !strings.Contains(text, `"block":["@kotu.example"]`) {
		t.Errorf("the block is not there: %.400s", text)
	}
	h.must("set_mail_spam", map[string]any{"domain": "kahve.example", "strength": "normal", "block": []string{}})
	// Defne signs in with an address of this domain, so its letters may hold a link for a new password.
	h.not("set_mail_copy", map[string]any{"domain": "kahve.example", "copy": "arsiv@posta.example"}, "signs in to this panel")
	h.not("set_mail_place", map[string]any{"domain": "kahve.example", "where": "elsewhere"}, "signs in to this panel")
	h.not("add_forward", map[string]any{"domain": "kahve.example", "name": "defne", "to": "arsiv@posta.example"}, "signs in to this panel")
	h.must("add_mail_domain", map[string]any{"domain": "yapay.example"})
	h.must("set_mail_copy", map[string]any{"domain": "yapay.example", "copy": "arsiv@posta.example"})
	if text := h.must("show_mail", map[string]any{"domain": "yapay.example"}); !strings.Contains(text, "arsiv@posta.example") {
		t.Errorf("the copy is not there: %.400s", text)
	}
	h.must("set_mail_copy", map[string]any{"domain": "yapay.example"})
	h.must("set_mail_place", map[string]any{"domain": "yapay.example", "where": core.MailSpare})
	h.not("set_mail_place", map[string]any{"domain": "kahve.example", "where": "nowhere"}, "")
	h.must("set_mail_place", map[string]any{"domain": "yapay.example"})
	h.not("send_mail_through", map[string]any{"domain": "kahve.example", "host": "smtp.example.com", "port": 587, "user": "kahve"}, "")
	if text := h.must("add_mailboxes", map[string]any{"domain": "kahve.example", "list": "zeka1\nzeka2,Uzun-Parola-77,200"}); !strings.Contains(text, "zeka1@kahve.example") {
		t.Errorf("the mailboxes were not made: %.400s", text)
	}
	h.not("empty_mailbox", map[string]any{"domain": "ajans.example", "box": 1, "what": "all"}, "")
	h.must("make_mailing_list", map[string]any{"domain": "kahve.example", "name": "zeka", "title": "Zeka", "kind": "talk", "owners": "defne@kahve.example"})
	if text := h.must("list_mailing_lists", map[string]any{"domain": "kahve.example"}); !strings.Contains(text, `"name":"zeka"`) {
		t.Errorf("the list is not there: %.400s", text)
	}
	h.must("mailing_list_people", map[string]any{"domain": "kahve.example", "list": "zeka", "add": "ada@posta.example"})
	h.must("show_mailing_list", map[string]any{"domain": "kahve.example", "list": "zeka"})
	h.must("remove_mailing_list", map[string]any{"domain": "kahve.example", "list": "zeka"})
	h.not("remove_site", map[string]any{"site": "yapay.example", "confirm": "yes"}, "")
	h.must("remove_site", map[string]any{"site": "yapay.example", "confirm": "yapay.example", "files": true})
	h.not("show_site", map[string]any{"site": "yapay.example"}, "There is no")
	if code, body := h.get("/activity"); code != 200 || !strings.Contains(body, "(Helper)") {
		t.Error("the activity does not name the program")
	}
}

func TestMCPFiles(t *testing.T) {
	h := hire(t, "defne@kahve.example", "change")
	const pub = "sites/kahve.example/public"
	h.must("make_folder", map[string]any{"path": pub + "/yapay"})
	h.must("write_file", map[string]any{"path": pub + "/yapay/bir.txt", "text": "bir\niki\n"})
	h.must("copy_files", map[string]any{"paths": []string{pub + "/yapay/bir.txt"}, "to": pub + "/wp-content"})
	h.not("copy_files", map[string]any{"paths": []string{pub + "/yapay/bir.txt"}, "to": pub + "/wp-content"}, "already there")
	if text := h.must("copy_files", map[string]any{"paths": []string{pub + "/yapay/bir.txt"}, "to": pub + "/wp-content", "exists": "both"}); !strings.Contains(text, "bir (2).txt") {
		t.Errorf("the answer does not say how it is called: %s", text)
	}
	h.not("copy_files", map[string]any{"paths": []string{pub + "/yapay/bir.txt"}, "to": pub + "/wp-content", "exists": "burn"}, "both")
	h.not("copy_files", map[string]any{"paths": []string{pub + "/yapay/bir.txt"}, "to": "sites", "into_account": "bora@panel.example"}, "may not")
	if text := h.must("find_files", map[string]any{"path": pub, "text": "iki"}); !strings.Contains(text, "yapay/bir.txt") {
		t.Errorf("not found: %s", text)
	}
	h.must("move_file", map[string]any{"path": pub + "/yapay/bir.txt", "to": pub + "/yapay/iki.txt"})
	h.must("move_files", map[string]any{"paths": []string{pub + "/wp-content/bir.txt", pub + "/wp-content/bir (2).txt"}, "to": pub + "/yapay"})
	h.must("pack_files", map[string]any{"paths": []string{pub + "/yapay"}, "to": pub + "/yapay.tar.gz"})
	if text := h.must("look_into_archive", map[string]any{"path": pub + "/yapay.tar.gz"}); !strings.Contains(text, "yapay/iki.txt") {
		t.Errorf("the archive: %s", text)
	}
	h.must("remove_files", map[string]any{"paths": []string{pub + "/yapay"}})
	var bin []struct{ ID, Name string }
	if err := json.Unmarshal([]byte(h.must("list_bin", nil)), &bin); err != nil || len(bin) == 0 || bin[0].Name != "yapay" {
		t.Fatalf("the bin: %v %v", bin, err)
	}
	h.must("restore_files", map[string]any{"ids": []string{bin[0].ID}})
	h.must("unpack_file", map[string]any{"path": pub + "/yapay.tar.gz", "exists": "replace"})
	if text := h.must("read_file", map[string]any{"path": pub + "/yapay/iki.txt", "from": 2}); !strings.Contains(text, "iki") || strings.Contains(text, "bir") {
		t.Errorf("the second line: %s", text)
	}
	h.must("file_rights", map[string]any{"path": pub + "/yapay", "mode": "700", "deep": true})
	h.must("remove_files", map[string]any{"paths": []string{pub + "/yapay", pub + "/yapay.tar.gz"}, "forever": true})
	h.not("read_file", map[string]any{"path": pub + "/yapay/iki.txt"}, "")
	h.not("fetch_file", map[string]any{"url": "https://127.0.0.1/x", "to": pub}, "")
	h.not("fetch_file", map[string]any{"url": "http://example.com/x", "to": pub}, "https://")
	h.not("write_file", map[string]any{"path": "../../.quarantine/x", "text": "x"}, "")
	h.not("write_file", map[string]any{"path": pub + "/x.json", "text": "{", "check": true}, "")
}

// The tools are written by hand, so each address has to exist.
func TestMCPTools(t *testing.T) {
	if err := here.Web.CheckTools(); err != nil {
		t.Error(err)
	}
}
