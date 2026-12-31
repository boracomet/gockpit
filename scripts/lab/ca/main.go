// ca gives certificates in a lab server, as Let's Encrypt does outside: it speaks ACME and fetches the word from the web server.
// It believes every signature, so it is good for nothing else. The certificate behind it goes into the file it is given.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const at = "http://127.0.0.1:14000"

type order struct {
	names []string
	valid map[string]bool
	cert  []byte
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("ca FILE")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Lab"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, key.Public(), key)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[1], pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		log.Fatal(err)
	}
	var mu sync.Mutex
	orders := []*order{}
	show := func(n int) map[string]any {
		o := orders[n]
		ids, zs := []any{}, []string{}
		for i, name := range o.names {
			ids = append(ids, map[string]string{"type": "dns", "value": name})
			zs = append(zs, fmt.Sprintf("%s/authz/%d/%d", at, n, i))
		}
		out := map[string]any{"status": "pending", "identifiers": ids, "authorizations": zs, "finalize": fmt.Sprintf("%s/finalize/%d", at, n)}
		if len(o.valid) == len(o.names) {
			out["status"] = "ready"
		}
		if o.cert != nil {
			out["status"], out["certificate"] = "valid", fmt.Sprintf("%s/cert/%d", at, n)
		}
		return out
	}
	log.Fatal(http.ListenAndServe("127.0.0.1:14000", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Replay-Nonce", base64.RawURLEncoding.EncodeToString([]byte(rand.Text())))
		w.Header().Set("Content-Type", "application/json")
		var body struct{ Payload string }
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
		payload, _ := base64.RawURLEncoding.DecodeString(body.Payload)
		say := func(code int, v any) { w.WriteHeader(code); _ = json.NewEncoder(w).Encode(v) }
		what, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		var n, i int
		_, _ = fmt.Sscanf(rest, "%d/%d", &n, &i)
		if rest != "" && (n >= len(orders) || i >= len(orders[n].names)) {
			say(404, map[string]string{"type": "urn:ietf:params:acme:error:malformed", "detail": "no such order"})
			return
		}
		challenge := func() map[string]any {
			c := map[string]any{"type": "http-01", "url": fmt.Sprintf("%s/try/%d/%d", at, n, i), "token": fmt.Sprintf("lab-%d-%d", n, i), "status": "pending"}
			if orders[n].valid[orders[n].names[i]] {
				c["status"] = "valid"
			}
			return c
		}
		switch what {
		case "directory":
			say(200, map[string]string{"newNonce": at + "/nonce", "newAccount": at + "/account", "newOrder": at + "/new", "revokeCert": at + "/revoke", "keyChange": at + "/key"})
		case "nonce":
		case "account":
			w.Header().Set("Location", at+"/account")
			say(201, map[string]string{"status": "valid"})
		case "new":
			var in struct{ Identifiers []struct{ Value string } }
			_ = json.Unmarshal(payload, &in)
			o := &order{valid: map[string]bool{}}
			for _, x := range in.Identifiers {
				o.names = append(o.names, x.Value)
			}
			orders = append(orders, o)
			w.Header().Set("Location", fmt.Sprintf("%s/order/%d", at, len(orders)-1))
			say(201, show(len(orders)-1))
		case "order":
			w.Header().Set("Location", fmt.Sprintf("%s/order/%d", at, n))
			say(200, show(n))
		case "authz":
			c := challenge()
			say(200, map[string]any{"status": c["status"], "identifier": map[string]string{"type": "dns", "value": orders[n].names[i]}, "challenges": []any{c}})
		case "try":
			name, token := orders[n].names[i], fmt.Sprintf("lab-%d-%d", n, i)
			res, err := http.Get("http://" + name + "/.well-known/acme-challenge/" + token)
			if err == nil {
				got, _ := io.ReadAll(io.LimitReader(res.Body, 500))
				_ = res.Body.Close()
				if strings.HasPrefix(string(got), token+".") {
					orders[n].valid[name] = true
				}
			}
			say(200, challenge())
		case "finalize":
			var in struct{ CSR string }
			_ = json.Unmarshal(payload, &in)
			raw, _ := base64.RawURLEncoding.DecodeString(in.CSR)
			csr, err := x509.ParseCertificateRequest(raw)
			if err != nil || len(orders[n].valid) != len(orders[n].names) {
				say(403, map[string]string{"type": "urn:ietf:params:acme:error:orderNotReady", "detail": "not ready"})
				return
			}
			leaf := &x509.Certificate{SerialNumber: big.NewInt(int64(n + 2)), Subject: pkix.Name{CommonName: orders[n].names[0]}, DNSNames: orders[n].names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, 90), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
			if orders[n].cert, err = x509.CreateCertificate(rand.Reader, leaf, ca, csr.PublicKey, key); err != nil {
				log.Print(err)
			}
			w.Header().Set("Location", fmt.Sprintf("%s/order/%d", at, n))
			say(200, show(n))
		case "cert":
			w.Header().Set("Content-Type", "application/pem-certificate-chain")
			for _, x := range [][]byte{orders[n].cert, der} {
				_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: x})
			}
		default:
			say(404, map[string]string{"type": "urn:ietf:params:acme:error:malformed", "detail": "not here"})
		}
	})))
}
