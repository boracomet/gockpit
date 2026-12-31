package release

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/brand"
)

func made(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return key, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw}))
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.1.1", "0.1.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.99", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.1.1", false}, {"0.9.9", "0.10.0", false},
		{"", "0.1.0", false}, {"0.2", "0.1.0", false}, {"0.2.0-beta", "0.1.0", false}, {"99999.0.0", "0.1.0", false}, {"0.2.0\n", "0.1.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestRelease(t *testing.T) {
	key, pub := made(t)
	strange, _ := made(t)
	program := []byte("the program")
	sum := sha256.Sum256(program)
	good := Release{Product: brand.Bin, Version: "0.2.0", Files: map[string]string{File(): hex.EncodeToString(sum[:])}}
	raw, _ := json.Marshal(good)
	other := good
	other.Product = "something-else"
	rawOther, _ := json.Marshal(other)

	var files map[string][]byte
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]; ok {
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer web.Close()
	s := Source{web.URL, pub}

	for _, c := range []struct {
		name     string
		raw, sig []byte
		ok       bool
	}{
		{"signed", raw, ed25519.Sign(key, raw), true},
		{"signed by somebody else", raw, ed25519.Sign(strange, raw), false},
		{"changed afterwards", append([]byte(" "), raw...), ed25519.Sign(key, raw), false},
		{"no signature", raw, nil, false},
		{"another product", rawOther, ed25519.Sign(key, rawOther), false},
	} {
		files = map[string][]byte{"release.json": c.raw, "release.sig": c.sig}
		r, err := s.Look(context.Background())
		if (err == nil) != c.ok || c.ok && r.Version != "0.2.0" {
			t.Errorf("%s: %+v, %v", c.name, r, err)
		}
	}

	files = map[string][]byte{File(): program}
	if got, err := s.Program(context.Background(), good); err != nil || string(got) != string(program) {
		t.Errorf("the program: %q, %v", got, err)
	}
	files[File()] = []byte("another program")
	if _, err := s.Program(context.Background(), good); err == nil {
		t.Error("a program that was not signed came through")
	}
	if _, err := s.Program(context.Background(), Release{Version: "0.2.0"}); err == nil {
		t.Error("a release without a program for this server came through")
	}
	if _, err := (Source{web.URL, "no key"}).Open(raw, ed25519.Sign(key, raw)); err == nil {
		t.Error("no key, and still believed")
	}
}

func TestFrom(t *testing.T) {
	defer func(a, b string) { ownSource, builtIn = a, b }(ownSource, builtIn)
	ownSource, builtIn = filepath.Join(t.TempDir(), "release.json"), ""
	if _, err := From(); !errors.Is(err, ErrNone) {
		t.Errorf("without a key: %v", err)
	}
	builtIn = "KEY"
	if s, err := From(); err != nil || s.Key != "KEY" || !strings.HasPrefix(s.Address, "https://") {
		t.Errorf("%+v, %v", s, err)
	}
	if err := os.WriteFile(ownSource, []byte(`{"address": "https://example.org/x", "key": "OWN"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := From(); err != nil || s != (Source{"https://example.org/x", "OWN"}) {
		t.Errorf("%+v, %v", s, err)
	}
}
