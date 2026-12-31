// Package release knows the published versions of the panel: where they lie, whether they are real and whether they are newer.
//
// A release is a folder with release.json, its signature release.sig (Ed25519) and the programs whose sums stand in it.
package release

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// builtIn is the public key of the makers. It is empty until there is a first release, see scripts/release.sh.
//
//go:embed key.pem
var builtIn string

// ownSource lets root take releases from somewhere else, with another key: {"address": "https://…", "key": "-----BEGIN PUBLIC KEY-----…"}
var ownSource = brand.Etc + "/release.json"

// Source is a folder of releases and the key they are signed with.
type Source struct {
	Address string `json:"address"`
	Key     string `json:"key"`
}

// Release is what release.json says.
type Release struct {
	Product string            `json:"product"`
	Version string            `json:"version"`
	Date    string            `json:"date"`
	Safety  bool              `json:"safety"` // closes a hole
	Notes   core.Text         `json:"notes"`
	Files   map[string]string `json:"files"` // the SHA-256 of each program
}

// ErrNone means that nobody has published anything yet.
var ErrNone = core.Conflict(core.T("There is no published version to update from yet.", "Güncelleme yapılacak yayımlanmış bir sürüm henüz yok."))

var errFake = core.Conflict(core.T("The signature of the new version is not right. Nothing was changed.", "Yeni sürümün imzası doğru değil. Hiçbir şey değiştirilmedi."))

// From is the source this server uses.
func From() (s Source, err error) {
	raw, err := os.ReadFile(ownSource)
	if errors.Is(err, os.ErrNotExist) {
		if strings.TrimSpace(builtIn) == "" {
			return s, ErrNone
		}
		return Source{brand.Home + "/releases/latest/download", builtIn}, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%s: %w", ownSource, err)
	}
	return s, nil
}

func (s Source) key() (ed25519.PublicKey, error) {
	b, _ := pem.Decode([]byte(s.Key))
	if b == nil {
		return nil, errFake
	}
	k, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	e, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errFake
	}
	return e, nil
}

var plain = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$`)

// Open checks the signature first and reads afterwards.
func (s Source) Open(raw, sig []byte) (r Release, err error) {
	k, err := s.key()
	if err != nil {
		return r, err
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(k, raw, sig) {
		return r, errFake
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, err
	}
	if r.Product != brand.Bin || !plain.MatchString(r.Version) {
		return r, errFake
	}
	return r, nil
}

// Look asks for the newest version.
func (s Source) Look(ctx context.Context) (r Release, err error) {
	raw, err := get(ctx, s.Address+"/release.json", 1<<20)
	if err != nil {
		return r, err
	}
	sig, err := get(ctx, s.Address+"/release.sig", 1<<10)
	if err != nil {
		return r, err
	}
	return s.Open(raw, sig)
}

// File is the name of the program for this kind of server.
func File() string { return brand.Bin + "-" + runtime.GOOS + "-" + runtime.GOARCH }

// Program fetches the program of a release for this server and checks its sum.
func (s Source) Program(ctx context.Context, r Release) ([]byte, error) {
	want, err := hex.DecodeString(r.Files[File()])
	if err != nil || len(want) != sha256.Size {
		return nil, core.Conflict(core.Tf("Version %s has no program for this kind of server.", "%s sürümünde bu tür sunucu için program yok.", r.Version))
	}
	raw, err := get(ctx, s.Address+"/"+File(), 300<<20)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(raw); !bytes.Equal(sum[:], want) {
		return nil, core.Conflict(core.T("The program that arrived is not the one that was signed. Nothing was changed.", "Gelen program imzalanan program değil. Hiçbir şey değiştirilmedi."))
	}
	return raw, nil
}

var client = &http.Client{Timeout: 10 * time.Minute}

func get(ctx context.Context, url string, most int64) ([]byte, error) {
	away := func(err error) error {
		return core.Conflict(core.Tf("The new version could not be fetched: %s", "Yeni sürüm alınamadı: %s", err.Error()))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, away(err)
	}
	req.Header.Set("User-Agent", "hosting-panel")
	res, err := client.Do(req)
	if err != nil {
		return nil, away(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, away(errors.New(res.Status))
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err == nil && int64(len(raw)) > most {
		err = errors.New("too large")
	}
	if err != nil {
		return nil, away(err)
	}
	return raw, nil
}

// Newer says whether version a comes after b. An older one is never offered, whoever signed it.
func Newer(a, b string) bool {
	if !plain.MatchString(a) || !plain.MatchString(b) {
		return false
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range x {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}
