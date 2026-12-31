package web_test

import (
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
