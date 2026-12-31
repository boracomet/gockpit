package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Issuer is somebody who can say who a person is. In the program that is always Google: there is no setting for it. Tests
// bring one of their own.
type Issuer struct {
	Names             []string // as they stand in "iss"
	Auth, Token, Keys string   // where people go, where codes are changed and where the public keys are
	HTTP              *http.Client
	Now               func() time.Time

	mu    sync.Mutex
	keys  map[string]*rsa.PublicKey
	until time.Time // when the keys are asked for again
	asked time.Time
}

func NewGoogle(now func() time.Time) *Issuer {
	return &Issuer{Names: []string{"https://accounts.google.com", "accounts.google.com"}, Auth: "https://accounts.google.com/o/oauth2/v2/auth", Token: "https://oauth2.googleapis.com/token", Keys: "https://www.googleapis.com/oauth2/v3/certs", Now: now,
		HTTP: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 8 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 2, ForceAttemptHTTP2: true}}}
}

// Somebody is a person as Google knows them.
type Somebody struct {
	Sub      string // stays the same for ever
	Email    string
	Verified bool
	Domain   string // whose mail Google itself runs for a company, "" for others
}

// Sure tells whether Google answers for the address now, and not only knows that it was right once.
func (s Somebody) Sure() bool {
	_, at, _ := strings.Cut(s.Email, "@")
	return s.Verified && (at == "gmail.com" || at == "googlemail.com" || at != "" && strings.EqualFold(at, s.Domain))
}

var (
	ErrClient  = errors.New("google: the client ID or the secret is not accepted")
	ErrOldCode = errors.New("google: the code is too old or was used already")
)

// Go is where a person is sent to. Only the hash of proof travels with them.
func (i *Issuer) Go(client, back, state, nonce, proof string) string {
	sum := sha256.Sum256([]byte(proof))
	return i.Auth + "?" + url.Values{"client_id": {client}, "redirect_uri": {back}, "response_type": {"code"}, "scope": {"openid email"}, "state": {state}, "nonce": {nonce},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "prompt": {"select_account"}}.Encode()
}

// Ask changes the code a person came back with into who they are.
func (i *Issuer) Ask(ctx context.Context, client, secret, back, code, proof, nonce string) (Somebody, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "client_secret": {secret}, "redirect_uri": {back}, "code": {code}, "code_verifier": {proof}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return Somebody{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		Token string `json:"id_token"`
		Error string `json:"error"`
	}
	status, _, err := i.fetch(req, 64<<10, &out)
	if err != nil {
		return Somebody{}, err
	}
	switch {
	case out.Error == "invalid_client" || out.Error == "unauthorized_client" || out.Error == "redirect_uri_mismatch":
		return Somebody{}, ErrClient
	case out.Error == "invalid_grant":
		return Somebody{}, ErrOldCode
	case status != http.StatusOK || out.Token == "":
		return Somebody{}, fmt.Errorf("google: status %d, %.60q", status, out.Error)
	}
	return i.read(ctx, out.Token, client, nonce)
}

func (i *Issuer) fetch(req *http.Request, most int64, out any) (int, http.Header, error) {
	req.Header.Set("Accept", "application/json")
	res, err := i.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err != nil {
		return 0, nil, err
	}
	if int64(len(raw)) > most {
		return 0, nil, errors.New("google: the answer is too long")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return 0, nil, fmt.Errorf("google: status %d and no JSON", res.StatusCode)
	}
	return res.StatusCode, res.Header, nil
}

// one is a text, or a list with one text in it.
type one string

func (o *one) UnmarshalJSON(b []byte) error {
	var l []string
	if json.Unmarshal(b, (*string)(o)) == nil {
		return nil
	}
	if err := json.Unmarshal(b, &l); err != nil || len(l) != 1 {
		return errors.New("google: for several programs")
	}
	*o = one(l[0])
	return nil
}

// read checks a signed statement (a JWT) and takes it apart.
func (i *Issuer) read(ctx context.Context, token, client, nonce string) (s Somebody, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return s, errors.New("google: not a signed statement")
	}
	var raw [3][]byte
	for n, x := range parts {
		if raw[n], err = base64.RawURLEncoding.DecodeString(x); err != nil {
			return s, err
		}
	}
	var head struct {
		Alg, Kid string
	}
	if err := json.Unmarshal(raw[0], &head); err != nil {
		return s, err
	}
	if head.Alg != "RS256" { // never the one the statement would like to have
		return s, fmt.Errorf("google: signed with %.20q", head.Alg)
	}
	key, err := i.key(ctx, head.Kid)
	if err != nil {
		return s, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], raw[2]); err != nil {
		return s, errors.New("google: the signature is wrong")
	}
	var c struct {
		Iss      string  `json:"iss"`
		Aud      one     `json:"aud"`
		Azp      string  `json:"azp"`
		Exp      float64 `json:"exp"`
		Iat      float64 `json:"iat"`
		Nonce    string  `json:"nonce"`
		Sub      string  `json:"sub"`
		Email    string  `json:"email"`
		Verified any     `json:"email_verified"`
		Domain   string  `json:"hd"`
	}
	if err := json.Unmarshal(raw[1], &c); err != nil {
		return s, err
	}
	now := float64(i.Now().Unix())
	switch {
	case !slices.Contains(i.Names, c.Iss):
		return s, errors.New("google: from somebody else")
	case string(c.Aud) != client || c.Azp != "" && c.Azp != client:
		return s, errors.New("google: for another program")
	case c.Exp <= now-30 || c.Iat > now+300:
		return s, errors.New("google: too old, or from the future")
	case nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1:
		return s, errors.New("google: it answers another question")
	case c.Sub == "" || len(c.Sub) > 255:
		return s, errors.New("google: it names nobody")
	}
	return Somebody{Sub: c.Sub, Email: strings.ToLower(c.Email), Verified: c.Verified == true || c.Verified == "true", Domain: c.Domain}, nil
}

// key finds a public key. Google changes its keys every few days and says how long a list is good for.
func (i *Issuer) key(ctx context.Context, id string) (*rsa.PublicKey, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := i.Now()
	k := i.keys[id]
	if k != nil && now.Before(i.until) {
		return k, nil
	}
	if now.Sub(i.asked) < 30*time.Second && now.Before(i.until) {
		return nil, errors.New("google: signed with an unknown key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, i.Keys, nil)
	if err != nil {
		return nil, err
	}
	var list struct {
		Keys []struct{ Kty, Kid, Alg, N, E string } `json:"keys"`
	}
	status, head, err := i.fetch(req, 128<<10, &list)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("google: status %d for the keys", status)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, x := range list.Keys[:min(len(list.Keys), 20)] {
		n, err1 := base64.RawURLEncoding.DecodeString(x.N)
		e, err2 := base64.RawURLEncoding.DecodeString(x.E)
		if x.Kty != "RSA" || err1 != nil || err2 != nil || len(n) < 256 || len(n) > 1024 || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[x.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	life := 10 * time.Minute
	for part := range strings.SplitSeq(head.Get("Cache-Control"), ",") {
		var s int
		if _, err := fmt.Sscanf(strings.TrimSpace(part), "max-age=%d", &s); err == nil {
			life = min(max(time.Duration(s)*time.Second, life), 24*time.Hour)
		}
	}
	i.keys, i.asked, i.until = keys, now, now.Add(life)
	if k = keys[id]; k == nil {
		return nil, errors.New("google: signed with an unknown key")
	}
	return k, nil
}
