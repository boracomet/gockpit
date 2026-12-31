// release signs a version of the panel. Only its makers use it, through scripts/release.sh.
//
//	go run ./cmd/release key FILE                                           makes the private key, once, and shows the public one
//	go run ./cmd/release sign KEYFILE VERSION FOLDER [safety] <notes.json   writes release.json and release.sig into the folder
//	go run ./cmd/release offer FOLDER ADDRESS                               hands the folder out, to try a version before it is published
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/release"
)

func main() {
	log.SetFlags(0)
	if err := run(os.Args[1:]); err != nil {
		log.Fatal("▲ ", err)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "key":
		return makeKey(args[1])
	case len(args) >= 4 && args[0] == "sign":
		return sign(args[1], args[2], args[3], len(args) > 4 && args[4] == "safety")
	case len(args) == 3 && args[0] == "offer":
		s := http.Server{Addr: args[2], Handler: http.FileServer(http.Dir(args[1])), ReadHeaderTimeout: 10 * time.Second}
		return s.ListenAndServe()
	}
	return errors.New("release key FILE | release sign KEYFILE VERSION FOLDER [safety] <notes.json | release offer FOLDER ADDRESS")
}

// makeKey never writes over a key: servers believe only the one they know.
func makeKey(path string) error {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: raw}), f.Close()); err != nil {
		return err
	}
	return showKey(pub)
}

func showKey(pub ed25519.PublicKey) error {
	raw, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}
	return pem.Encode(os.Stdout, &pem.Block{Type: "PUBLIC KEY", Bytes: raw})
}

func sign(keyFile, version, dir string, safety bool) error {
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	b, _ := pem.Decode(raw)
	if b == nil {
		return fmt.Errorf("%s holds no key", keyFile)
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return err
	}
	key, ok := k.(ed25519.PrivateKey)
	if !ok {
		return fmt.Errorf("%s is no Ed25519 key", keyFile)
	}
	r := release.Release{Product: brand.Bin, Version: version, Date: time.Now().UTC().Format(time.DateOnly), Safety: safety, Files: map[string]string{}}
	if err := json.NewDecoder(os.Stdin).Decode(&r.Notes); err != nil {
		return fmt.Errorf("the notes: %w", err)
	}
	files, err := filepath.Glob(filepath.Join(dir, brand.Bin+"-linux-*"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no programs in %s", dir)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		r.Files[filepath.Base(f)] = hex.EncodeToString(sum[:])
	}
	out, err := json.MarshalIndent(r, "", "  ") // one sum on each line, scripts/install.sh reads it that way
	if err != nil {
		return err
	}
	sig := ed25519.Sign(key, out)
	pub, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return err
	}
	// What cannot be read back must not go out.
	if _, err := (release.Source{Key: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))}).Open(out, sig); err != nil {
		return err
	}
	return errors.Join(os.WriteFile(filepath.Join(dir, "release.json"), out, 0o644), os.WriteFile(filepath.Join(dir, "release.sig"), sig, 0o644))
}
