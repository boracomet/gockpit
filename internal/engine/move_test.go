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

// Behind an old server the address of a visitor is what that server says, and only then. Cloudflare may stand in front of both.
func TestBehind(t *testing.T) {
	list := []lsData{{S: &core.Site{Behind: []string{"192.0.2.5", "2001:db8::5"}}}, {S: &core.Site{Behind: []string{"192.0.2.5/32", "192.0.2.4"}}}, {S: &core.Site{}}}
	if got := strings.Join(behind(list), " "); got != "192.0.2.4 192.0.2.5" {
		t.Errorf("old servers: %q", got)
	}
	texts := func(s *core.Site) (nginx, apache string) {
		nginx, err := nginxText(s)
		if err != nil {
			t.Fatal(err)
		}
		apache, err = render(apacheSite, map[string]any{"S": s, "Log": "/l", "Etc": "/e", "Certs": "/c", "Root": "/r", "To": strings.TrimSuffix(s.Proxy, "/"), "Time": 1, "TLS": false, "X": extrasOf(s), "G": gateOf(s), "Trust": believed()})
		if err != nil {
			t.Fatal(err)
		}
		return nginx, apache
	}
	for _, on := range []bool{false, true} {
		s := &core.Site{ID: 1, Domain: "a.test", Kind: core.KindStatic, OnlyCloud: true}
		if on {
			s.Behind = []string{"192.0.2.5"}
		}
		nginx, apache := texts(s)
		for _, want := range []string{"set_real_ip_from 192.0.2.5;", "set_real_ip_from 104.16.0.0/13;", "real_ip_header X-Forwarded-For;", "if ($realip_remote_addr = 192.0.2.5) { set $panel_direct 1; }"} {
			if strings.Contains(nginx, want) != on {
				t.Errorf("nginx, behind %v: %s", on, want)
			}
		}
		for _, want := range []string{"RemoteIPInternalProxy 192.0.2.5\n", "RemoteIPTrustedProxy 104.16.0.0/13\n", "RemoteIPHeader X-Forwarded-For\n", `RewriteCond expr "! %{CONN_REMOTE_ADDR} -ipmatch '192.0.2.5'"`} {
			if strings.Contains(apache, want) != on {
				t.Errorf("Apache, behind %v: %s", on, want)
			}
		}
	}
	// Apache reads the visitor out of that line first, and only then takes it away.
	_, apache := texts(&core.Site{ID: 1, Domain: "a.test", Kind: core.KindProxy, Proxy: "http://127.0.0.1:1", Behind: []string{"192.0.2.5"}})
	if strings.Contains(apache, "unset X-Forwarded-For early") || !strings.Contains(apache, "unset X-Forwarded-For\n") {
		t.Error("the visitor is forgotten before anybody asks")
	}
	// The sign on the old server says who the visitor is and passes on nothing the visitor claims.
	for _, sign := range []bool{false, true} {
		nginx, apache := texts(&core.Site{ID: 1, Domain: "a.test", Kind: core.KindProxy, Proxy: "https://192.0.2.6", Sign: sign})
		if strings.Contains(nginx, `proxy_set_header CF-Connecting-IP "";`) != sign || strings.Contains(apache, "RequestHeader unset CF-Connecting-IP") != sign {
			t.Errorf("sign %v:\n%s\n%s", sign, nginx, apache)
		}
	}
}
