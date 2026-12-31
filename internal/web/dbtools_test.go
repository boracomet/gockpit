package web_test

import (
	"encoding/json"
	"net/http/httptest"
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
