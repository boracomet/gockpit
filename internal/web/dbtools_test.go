package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// AI programs reach the private Redis too, and one that may only look cannot switch it.
func TestFastMemoryForPrograms(t *testing.T) {
	h := hire(t, "defne@kahve.example", "change")
	if text := h.must("set_fast_memory", map[string]any{"name": "redis", "memory": 64}); !strings.Contains(text, "done") {
		t.Errorf("not switched on: %s", text)
	}
	if text := h.must("show_fast_memory", nil); !strings.Contains(text, "redis.sock") {
		t.Errorf("nobody learns where it is: %s", text)
	}
	if text := h.must("set_fast_memory", map[string]any{"name": "redis", "memory": 0}); !strings.Contains(text, "done") {
		t.Errorf("not switched off: %s", text)
	}
	look := hire(t, "defne@kahve.example", "look")
	if _, r := look.ask("tools/call", map[string]any{"name": "set_fast_memory", "arguments": map[string]any{"name": "redis", "memory": 64}}, nil); r.Error == nil {
		t.Error("a program that may only look can switch it on")
	}
	for _, kind := range []string{"mysql", "mongodb"} {
		if text := h.must("make_database", map[string]any{"name": "yz" + kind, "engine": kind}); !strings.Contains(text, "yz"+kind) {
			t.Errorf("no %s: %s", kind, text)
		}
	}
}

// The address for a tool goes to the person: without a browser that is signed in as the same one, it opens nothing.
func TestOpenDatabaseForPrograms(t *testing.T) {
	boss := hire(t, "bora@panel.example", "change")
	boss.must("choose_database_tools", map[string]any{"mariadb": "adminer"})
	t.Cleanup(func() { boss.must("choose_database_tools", map[string]any{"mariadb": "phpmyadmin"}) })
	h := hire(t, "defne@kahve.example", "change")
	var out struct{ Data struct{ URL, Tool string } }
	if text := h.must("open_database", map[string]any{"database": "defne_wp"}); json.Unmarshal([]byte(text), &out) != nil || out.Data.Tool != "adminer" || !strings.Contains(out.Data.URL, "/enter/") {
		t.Fatalf("no address: %s", text)
	}
	r := httptest.NewRequest("GET", out.Data.URL, nil)
	r.Header.Set("Authorization", "Bearer "+h.password)
	w := httptest.NewRecorder()
	here.Tools.ServeHTTP(w, r)
	if w.Code < 400 || len(w.Result().Cookies()) != 0 {
		t.Errorf("an app password alone opens the tool: %d", w.Code)
	}
	if _, r := h.ask("tools/call", map[string]any{"name": "choose_database_tools", "arguments": map[string]any{"mariadb": "adminer"}}, nil); r.Error == nil {
		t.Error("a customer chooses the tools")
	}
}

// Where the panel keeps its own data is chosen by root on the server, never by somebody who is signed in, and never by a
// program with an app password. Whoever adds a way for people has to keep programs out with byHand, as for administrators.
func TestOwnDataStaysWithRoot(t *testing.T) {
	seen := 0
	for _, dir := range []string{".", "../tui", "../api"} {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			seen++
			for _, step := range []string{"Move(", "ChoosePlace(", "FinishMove(", "UndoMove(", "KeepAside(", "BringBack("} {
				if strings.Contains(string(raw), "panel."+step) {
					t.Errorf("%s leads to panel.%s", f, step)
				}
			}
		}
	}
	if seen < 20 {
		t.Fatalf("only %d files were read", seen)
	}
}

// A program with an app password may ask for a ticket, but only a browser in which its owner is signed in can use it.
func TestProgramsOpenNoTool(t *testing.T) {
	defne := session(t, "defne@kahve.example")
	program := caller{T: t, from: outside, head: map[string]string{"Authorization": "Bearer " + appPassword(defne), "Accept": "application/json"}}
	var mine struct{ Databases []struct{ ID int64 } }
	if err := json.Unmarshal([]byte(program.want(200, "GET", "/databases", "")), &mine); err != nil || len(mine.Databases) == 0 {
		t.Fatal("no database in the sample")
	}
	var d struct{ Data struct{ URL string } }
	if err := json.Unmarshal([]byte(program.want(200, "POST", "/databases/"+strconv.FormatInt(mine.Databases[0].ID, 10)+"/open", "{}")), &d); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(d.Data.URL)
	if err != nil || !strings.HasPrefix(u.Path, "/enter/") {
		t.Fatalf("not a ticket: %q", d.Data.URL)
	}
	r := httptest.NewRequest("GET", "https://panel.example:8445"+u.Path, nil)
	r.RemoteAddr = outside
	r.Header.Set("Authorization", program.head["Authorization"])
	w := httptest.NewRecorder()
	here.Tools.ServeHTTP(w, r)
	if w.Code != http.StatusGone || len(w.Result().Cookies()) != 0 {
		t.Errorf("a program went in with an app password: %d", w.Code)
	}
}
