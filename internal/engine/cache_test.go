package engine

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestCacheRoom(t *testing.T) {
	for ram, want := range map[int]int{-1: cacheMost, 0: cacheMost, 20: cacheLeast, 512: 256, 64 << 10: cacheMost} {
		if got := cacheRoom(core.Account{RAM: ram}); got != want {
			t.Errorf("an account with %d MB may give %d, want %d", ram, got, want)
		}
	}
}

// Whatever changes here: a private one must not be reachable over a port, and keeps nothing on the disk.
func TestCachePrograms(t *testing.T) {
	for _, k := range core.CacheKinds {
		p, ok := cachePrograms[k.Name]
		if !ok {
			t.Fatalf("%s has no program", k.Name)
		}
		args, socket := p.args(cacheSocket(k.Name, "ali"), 64), cacheSocket(k.Name, "ali")
		if !strings.Contains(args, socket) || len(socket) > 100 {
			t.Errorf("%s does not answer at %s: %s", k.Name, socket, args)
		}
		if k.Name == "redis" && (!strings.Contains(args, "--port 0 ") || !strings.Contains(args, `--save "" `) || !strings.Contains(args, "--unixsocketperm 600 ")) {
			t.Errorf("Redis is too open: %s", args)
		}
	}
	on, off := wpCacheLines(&core.Site{Account: "ali", Domain: "a.example", Public: "public"}, true), wpCacheLines(&core.Site{Account: "ali", Domain: "a.example", Public: "public"}, false)
	if !strings.Contains(on, "WP_REDIS_PREFIX 'a.example:'") || strings.Contains(off, "config set") {
		t.Errorf("what WordPress is told: %s / %s", on, off)
	}
}
