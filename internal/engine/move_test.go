package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// The collection of backups goes from server to server file by file. Neither a name nor damaged content gets anywhere else.
func TestVaultFiles(t *testing.T) {
	old := vaultDir
	vaultDir = t.TempDir()
	t.Cleanup(func() { vaultDir = old })
	e := &Engine{}
	put := func(name, file string, body []byte) int {
		w := httptest.NewRecorder()
		q := url.Values{"name": {name}, "file": {file}}
		e.movePut(w, httptest.NewRequest(http.MethodPut, "/move.file?"+q.Encode(), bytes.NewReader(body)))
		return w.Code
	}
	get := func(name, file string) (int, string) {
		w := httptest.NewRecorder()
		q := url.Values{"name": {name}, "file": {file}}
		e.moveGet(w, httptest.NewRequest(http.MethodGet, "/move.file?"+q.Encode(), nil))
		return w.Code, w.Body.String()
	}
	body := []byte("sealed")
	sum := sha256.Sum256(body)
	good := "data/" + hex.EncodeToString(sum[:1]) + "/" + hex.EncodeToString(sum[:])
	if code := put("ali", good, body); code != http.StatusOK {
		t.Fatalf("a good file was refused: %d", code)
	}
	if code, got := get("ali", good); code != http.StatusOK || got != "sealed" {
		t.Errorf("it came back as %d %q", code, got)
	}
	if code := put("ali", good, []byte("other")); code == http.StatusOK {
		t.Error("damaged content was taken")
	}
	if _, got := get("ali", good); got != "sealed" {
		t.Errorf("damaged content is there now: %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(vaultDir, "ali", "data", "*", ".new-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"ali", "../secret"}, {"..", good}, {"", good}, {"ali/../veli", good}, {"ali", "locks/" + strings.Repeat("a", 64)}, {"ali", "data/aa/../../../secret"}, {"ali", "config/x"}, {"ali", good + "\n"}} {
		if code := put(x[0], x[1], body); code == http.StatusOK {
			t.Errorf("%q was written", x)
		}
		if code, _ := get(x[0], x[1]); code == http.StatusOK {
			t.Errorf("%q was read", x)
		}
	}
}

// Behind an old server the address of a visitor is what that server says, and only then.
func TestPassing(t *testing.T) {
	list := []lsData{{S: &core.Site{Behind: []string{"192.0.2.5", "2001:db8::5"}}}, {S: &core.Site{Behind: []string{"192.0.2.5/32", "192.0.2.4"}}}, {S: &core.Site{}}}
	if got := strings.Join(passing(list), " "); got != "192.0.2.4 192.0.2.5" {
		t.Errorf("old servers: %q", got)
	}
	for _, on := range []bool{false, true} {
		s := &core.Site{ID: 1, Domain: "a.test", Kind: core.KindStatic}
		if on {
			s.Behind = []string{"192.0.2.5"}
		}
		text, err := render(apacheSite, map[string]any{"S": s, "Log": "/l", "Etc": "/e", "Certs": "/c", "Root": "/r", "To": "", "Time": 1, "TLS": false, "X": extrasOf(s), "G": gateOf(s), "W": rulesOf(s)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "RemoteIPInternalProxy 192.0.2.5") != on {
			t.Errorf("behind %v:\n%s", on, text)
		}
	}
}

// Who comes over the old server may come in where only visitors of Cloudflare are let in, and their address is believed too.
func TestBehindWithCloudflare(t *testing.T) {
	s := &core.Site{ID: 1, Account: "ali", Dir: "a.test", Domain: "a.test", Kind: core.KindStatic, OnlyCloud: true}
	for _, on := range []bool{false, true} {
		if on {
			s.Behind = []string{"192.0.2.5/32"}
		}
		text, err := nginxText(s)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, `if ($realip_remote_addr = "192.0.2.5") { set $panel_direct 1; }`) != on || strings.Contains(text, "set_real_ip_from 192.0.2.5/32;") != on {
			t.Errorf("behind %v:\n%s", on, text)
		}
		if known := believed(); on && len(known) > 0 && !strings.Contains(text, "set_real_ip_from "+known[0]+";") {
			t.Error("the addresses of Cloudflare are forgotten")
		}
	}
	text, err := render(apacheSite, map[string]any{"S": s, "Log": "/l", "Etc": "/e", "Certs": "/c", "Root": "/r", "To": "", "Time": 1, "TLS": false, "X": extrasOf(s), "G": gateOf(s), "W": rulesOf(s), "Old": oldOnes(s), "Known": []string{"203.0.113.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "RewriteCond %{CONN_REMOTE_ADDR} !=192.0.2.5\n") || !strings.Contains(text, "RemoteIPInternalProxy 192.0.2.5/32 203.0.113.0/24") {
		t.Errorf("Apache:\n%s", text)
	}
}

// Apache reads the visitor out of the line of the old server first, and only then takes it away. The sign on the old server
// passes on nothing that a visitor claims.
func TestSign(t *testing.T) {
	apache := func(s *core.Site) string {
		text, err := render(apacheSite, map[string]any{"S": s, "Log": "/l", "Etc": "/e", "Certs": "/c", "Root": "/r", "To": s.Proxy, "Time": 1, "TLS": false, "X": extrasOf(s), "G": gateOf(s), "W": rulesOf(s)})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, old := range []bool{false, true} {
		s := &core.Site{ID: 1, Domain: "a.test", Kind: core.KindProxy, Proxy: "http://127.0.0.1:1"}
		if old {
			s.Behind = []string{"192.0.2.5"}
		}
		if text := apache(s); strings.Contains(text, "unset X-Forwarded-For early\n") == old || strings.Contains(text, "unset X-Forwarded-For\n") != old {
			t.Errorf("behind %v:\n%s", old, text)
		}
	}
	for _, sign := range []bool{false, true} {
		s := &core.Site{ID: 1, Account: "ali", Dir: "a.test", Domain: "a.test", Kind: core.KindProxy, Proxy: "https://192.0.2.6", Sign: sign}
		nginx, err := nginxText(s)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(nginx, `proxy_set_header CF-Connecting-IP "";`) != sign || strings.Contains(apache(s), "RequestHeader unset CF-Connecting-IP\n") != sign {
			t.Errorf("sign %v:\n%s", sign, nginx)
		}
	}
}
