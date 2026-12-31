// A stand-in for a registry of images and, at the same time, the only program in its images. The checks of containers
// need no images of others with it, and they can ask the program from inside what it reaches.
//
//	crate registry FOLDER   answers at imaj.lab.test: 5443 for everybody, 5444 with a password. FOLDER gets the certificate
//	crate                   the program in the image: a web server at $LISTEN
//
// GET https://imaj.lab.test:5443/lab?name=site/app:1&to=v2 lets a name lead to another image.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	if len(os.Args) > 2 && os.Args[1] == "registry" {
		log.Fatal(registry(os.Args[2]))
	}
	if len(os.Args) > 1 && os.Args[1] == "sleep" {
		time.Sleep(time.Hour)
	}
	log.Fatal(program())
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

// The registry

type image struct {
	manifest []byte
	digest   string
}

func registry(dir string) error {
	key := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().Unix()), Subject: pkix.Name{CommonName: "imaj.lab.test"}, DNSNames: []string{"imaj.lab.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der := must(x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key))
	if err := os.WriteFile(filepath.Join(dir, "imaj.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}

	blobs, images := map[string][]byte{}, map[string]image{}
	put := func(b []byte) string {
		d := fmt.Sprintf("sha256:%x", sha256.Sum256(b))
		blobs[d] = b
		return d
	}
	self := must(os.ReadFile(must(os.Executable())))
	var plain, packed bytes.Buffer
	w := tar.NewWriter(&plain)
	for _, f := range []struct {
		name string
		mode int64
		uid  int
		body []byte
	}{{"crate", 0o755, 0, self}, {"etc/", 0o755, 0, nil}, {"etc/passwd", 0o644, 0, []byte("root:x:0:0::/:/crate\napp:x:1000:1000::/:/crate\n")}, {"tmp/", 0o1777, 0, nil}, {"inside/", 0o755, 0, nil}, {"inside/owned", 0o600, 70, []byte("seventy\n")}} {
		h := &tar.Header{Name: f.name, Mode: f.mode, Uid: f.uid, Gid: f.uid, Size: int64(len(f.body)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(f.name, "/") {
			h.Typeflag = tar.TypeDir
		}
		if err := w.WriteHeader(h); err != nil {
			return err
		}
		_ = must(w.Write(f.body))
	}
	_ = w.Close()
	z := gzip.NewWriter(&packed)
	_ = must(z.Write(plain.Bytes()))
	_ = z.Close()
	layer := put(packed.Bytes())
	for name, own := range map[string]map[string]any{
		"v1": {"Env": []string{"VERSION=1", "LISTEN=:8080"}, "ExposedPorts": map[string]any{"8080/tcp": map[string]any{}}, "Volumes": map[string]any{"/data": map[string]any{}}},
		"v2": {"Env": []string{"VERSION=2", "LISTEN=:8080"}, "ExposedPorts": map[string]any{"8080/tcp": map[string]any{}}, "Volumes": map[string]any{"/data": map[string]any{}}},
		"v3": {"Env": []string{"VERSION=3", "LISTEN=:8080"}, "ExposedPorts": map[string]any{"8080/tcp": map[string]any{}}, "User": "1000"},
		// It ends at once, it never answers, and it answers at another port than it says.
		"ends": {"Env": []string{"VERSION=ends"}, "ExposedPorts": map[string]any{"8080/tcp": map[string]any{}}},
		"mute": {"Env": []string{"VERSION=mute", "LISTEN=127.0.0.1:8080"}, "ExposedPorts": map[string]any{"8080/tcp": map[string]any{}}},
		"bare": {"Env": []string{"VERSION=bare", "LISTEN=:7000"}},
	} {
		own["Entrypoint"] = []string{"/crate"}
		config := must(json.Marshal(map[string]any{"architecture": runtime.GOARCH, "os": "linux", "created": "2026-01-01T00:00:00Z", "config": own,
			"rootfs": map[string]any{"type": "layers", "diff_ids": []string{fmt.Sprintf("sha256:%x", sha256.Sum256(plain.Bytes()))}}, "history": []any{map[string]string{"created_by": name}}}))
		m := must(json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
			"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": put(config), "size": len(config)},
			"layers": []any{map[string]any{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": layer, "size": packed.Len()}}}))
		images[name] = image{m, put(m)}
	}

	var mu sync.Mutex
	names := map[string]string{}
	answer := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/lab" {
			names[r.FormValue("name")] = r.FormValue("to")
			fmt.Fprintln(w, images[r.FormValue("to")].digest)
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, "/v2/")
		if !ok || rest == "" {
			return
		}
		if i := strings.LastIndex(rest, "/manifests/"); i > 0 {
			name, at := rest[:i], rest[i+len("/manifests/"):]
			m := images[names[name+":"+at]]
			if strings.HasPrefix(at, "sha256:") {
				m = image{blobs[at], at}
			}
			if m.manifest == nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}`)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", m.digest)
			w.Header().Set("Content-Length", strconv.Itoa(len(m.manifest)))
			if r.Method != http.MethodHead {
				_, _ = w.Write(m.manifest)
			}
			return
		}
		if i := strings.LastIndex(rest, "/blobs/"); i > 0 && blobs[rest[i+len("/blobs/"):]] != nil {
			_, _ = w.Write(blobs[rest[i+len("/blobs/"):]])
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	serve := func(at string, h http.HandlerFunc) error {
		s := &http.Server{Addr: at, Handler: h, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}}
		return s.ListenAndServeTLS("", "")
	}
	go func() {
		log.Fatal(serve("127.0.0.1:5444", func(w http.ResponseWriter, r *http.Request) {
			if u, p, _ := r.BasicAuth(); u != "ayse" || p != "Kayit-Parola-2026" {
				w.Header().Set("WWW-Authenticate", `Basic realm="lab"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			answer(w, r)
		}))
	}()
	return serve("127.0.0.1:5443", answer)
}

// The program

func program() error {
	v := os.Getenv("VERSION")
	fmt.Println("version", v, "starts")
	fmt.Fprintln(os.Stderr, "this comes from stderr")
	if v == "ends" {
		fmt.Println("this version is broken")
		os.Exit(3)
	}
	say := func(w http.ResponseWriter, v any, err error) {
		if err != nil {
			v = "error: " + err.Error()
		}
		fmt.Fprintln(w, v)
	}
	var kept [][]byte
	for path, do := range map[string]func(w http.ResponseWriter, r *http.Request){
		"/":     func(w http.ResponseWriter, r *http.Request) { say(w, "version "+v+" for "+r.Host, nil) },
		"/env":  func(w http.ResponseWriter, r *http.Request) { say(w, os.Getenv(r.FormValue("k")), nil) },
		"/args": func(w http.ResponseWriter, r *http.Request) { say(w, strings.Join(os.Args[1:], "|"), nil) },
		"/id": func(w http.ResponseWriter, r *http.Request) {
			b, err := os.ReadFile("/proc/self/status")
			host, _ := os.Hostname()
			say(w, "uid "+strconv.Itoa(os.Getuid())+" host "+host+"\n"+string(b), err)
		},
		"/read": func(w http.ResponseWriter, r *http.Request) {
			b, err := os.ReadFile(r.FormValue("p"))
			say(w, string(b), err)
		},
		"/list": func(w http.ResponseWriter, r *http.Request) {
			all, err := os.ReadDir(r.FormValue("p"))
			out := []string{}
			for _, f := range all {
				out = append(out, f.Name())
			}
			say(w, "["+strings.Join(out, " ")+"]", err)
		},
		"/write": func(w http.ResponseWriter, r *http.Request) {
			err := os.WriteFile(r.FormValue("p"), []byte(r.FormValue("v")+"\n"), 0o600)
			if n, bad := strconv.Atoi(r.FormValue("uid")); err == nil && bad == nil {
				err = os.Chown(r.FormValue("p"), n, n)
			}
			say(w, "written", err)
		},
		"/fill": func(w http.ResponseWriter, r *http.Request) {
			f, err := os.Create(r.FormValue("p"))
			n, _ := strconv.Atoi(r.FormValue("mb"))
			for i := 0; i < n && err == nil; i++ {
				_, err = f.Write(make([]byte, 1<<20))
			}
			if err == nil {
				err = f.Sync()
			}
			say(w, "filled", err)
		},
		"/dial": func(w http.ResponseWriter, r *http.Request) {
			c, err := net.DialTimeout(r.FormValue("n"), r.FormValue("a"), 3*time.Second)
			if err != nil {
				say(w, nil, err)
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			_, _ = c.Write([]byte(r.FormValue("say") + "\r\n"))
			b := make([]byte, 200)
			n, err := c.Read(b)
			say(w, fmt.Sprintf("open: %q %v", b[:n], err), nil)
		},
		"/name": func(w http.ResponseWriter, r *http.Request) {
			a, err := net.LookupHost(r.FormValue("h"))
			say(w, a, err)
		},
		"/eat": func(w http.ResponseWriter, r *http.Request) {
			n, _ := strconv.Atoi(r.FormValue("mb"))
			for range n {
				b := make([]byte, 1<<20)
				for i := 0; i < len(b); i += 512 {
					b[i] = 1
				}
				kept = append(kept, b)
			}
			say(w, "eaten", nil)
		},
		"/more": func(w http.ResponseWriter, r *http.Request) {
			n, _ := strconv.Atoi(r.FormValue("n"))
			done := 0
			for range n {
				if err := exec.Command("/crate", "sleep").Start(); err != nil {
					break
				}
				done++
			}
			say(w, "started "+strconv.Itoa(done), nil)
		},
		"/end": func(w http.ResponseWriter, r *http.Request) { os.Exit(7) },
	} {
		http.HandleFunc(path, do)
	}
	return http.ListenAndServe(os.Getenv("LISTEN"), nil)
}
