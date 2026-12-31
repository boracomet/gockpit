package stand

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
)

// Google pretends to be Google, for tests and for cmd/preview. The program itself has no way to ask it anything: the
// address of the real one is written down in auth.NewGoogle.
type Google struct {
	URL, Client, Secret string
	Now                 func() time.Time
	Who                 map[string]any             // who signs in next; nil shows a page to choose from
	Change              func(claims, head jsonMap) // spoils a statement
	Sign                *rsa.PrivateKey            // nil signs with the right key
	Asked               url.Values                 // what the panel sent for the last code
	mu                  sync.Mutex
	key                 *rsa.PrivateKey
	codes               map[string]order
}

type jsonMap = map[string]any

type order struct {
	who                      jsonMap
	client, back, nonce, sum string
}

func NewGoogle() *Google {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return &Google{Client: "1234-panel.apps.googleusercontent.com", Secret: "sample-secret-not-real", Now: time.Now, key: k, codes: map[string]order{}}
}

// Issuer is what the panel asks instead of the real one.
func (g *Google) Issuer() *auth.Issuer {
	i := auth.NewGoogle(g.Now)
	i.Names, i.Auth, i.Token, i.Keys = []string{g.URL}, g.URL+"/auth", g.URL+"/token", g.URL+"/keys"
	return i
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func b64json(v any) string {
	raw, _ := json.Marshal(v)
	return b64(raw)
}

var choose = template.Must(template.New("").Parse(`<!doctype html><meta name="viewport" content="width=device-width"><title>Not Google</title><h1>This only pretends to be Google</h1>{{range .}}<p><a href="{{.To}}">{{.Email}}</a></p>{{end}}`))

func (g *Google) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fail := func(what string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(jsonMap{"error": what})
	}
	switch r.URL.Path {
	case "/auth":
		q := r.URL.Query()
		if q.Get("client_id") != g.Client || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("nonce") == "" {
			fail("invalid_request")
			return
		}
		who := g.Who
		if e := q.Get("as"); e != "" {
			_, domain, _ := strings.Cut(e, "@")
			who = jsonMap{"sub": "sub-" + e, "email": e, "email_verified": true, "hd": domain}
		}
		if who == nil {
			var list []struct{ To, Email string }
			for _, e := range []string{"bora@panel.example", "ege@ajans.example", "selin@butik.example", "stranger@example.com"} {
				q.Set("as", e)
				list = append(list, struct{ To, Email string }{"/auth?" + q.Encode(), e})
			}
			_ = choose.Execute(w, list)
			return
		}
		raw := make([]byte, 16)
		_, _ = rand.Read(raw)
		code := b64(raw)
		g.codes[code] = order{who, q.Get("client_id"), q.Get("redirect_uri"), q.Get("nonce"), q.Get("code_challenge")}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"state": {q.Get("state")}, "code": {code}}.Encode(), http.StatusFound)
	case "/token":
		_ = r.ParseForm()
		g.Asked = r.PostForm
		o, ok := g.codes[r.PostForm.Get("code")]
		delete(g.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		switch {
		case r.PostForm.Get("client_id") != g.Client || r.PostForm.Get("client_secret") != g.Secret:
			fail("invalid_client")
			return
		case !ok || o.back != r.PostForm.Get("redirect_uri") || o.client != g.Client || o.sum != b64(sum[:]):
			fail("invalid_grant")
			return
		}
		now := g.Now().Unix()
		claims, head := jsonMap{"iss": g.URL, "aud": o.client, "azp": o.client, "iat": now, "exp": now + 3600, "nonce": o.nonce}, jsonMap{"alg": "RS256", "kid": "one", "typ": "JWT"}
		for k, v := range o.who {
			claims[k] = v
		}
		if g.Change != nil {
			g.Change(claims, head)
		}
		key := g.key
		if g.Sign != nil {
			key = g.Sign
		}
		text := b64json(head) + "." + b64json(claims)
		digest := sha256.Sum256([]byte(text))
		sign, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			fail("server_error")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jsonMap{"id_token": text + "." + b64(sign), "access_token": "unused", "token_type": "Bearer"})
	case "/keys":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_ = json.NewEncoder(w).Encode(jsonMap{"keys": []jsonMap{{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "one", "n": b64(g.key.N.Bytes()), "e": b64(big.NewInt(int64(g.key.E)).Bytes())}}})
	default:
		http.NotFound(w, r)
	}
}
