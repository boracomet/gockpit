// Package gockpit sells hosting from a program of your own. Copy this file into it; it needs nothing but Go 1.21.
//
//	shop := gockpit.Shop{Host: "panel.example.com", Password: os.Getenv("GOCKPIT")}
//	made, err := shop.Make(ctx, gockpit.Order{Number: "A-1001", Email: "ada@example.com", Package: "Starter", Domain: "example.com"})
//	to, err := shop.Link(ctx, "A-1001", "") // one click, without a password
package gockpit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Shop is the way to one panel.
type Shop struct {
	Host     string
	Port     int    // 8443 when left out
	Password string // the app password
	Pin      string // the fingerprint of the panel's key, sha256//…, only for a panel whose certificate nobody signed

	once sync.Once
	http *http.Client
}

// Error is something the panel said no to. Field names the value that is not right.
type Error struct {
	Text   string
	Field  string
	Status int
}

func (e *Error) Error() string { return e.Text }

// Order is what somebody bought.
type Order struct {
	Number   string `json:"order"`
	Email    string `json:"email"`
	Package  string `json:"package"`
	Name     string `json:"name,omitempty"`
	Domain   string `json:"domain,omitempty"` // a website is made for it
	WWW      bool   `json:"www,omitempty"`
	Kind     string `json:"kind,omitempty"` // php, static, node or python
	App      string `json:"app,omitempty"`  // a program to install, such as wordpress
	Title    string `json:"title,omitempty"`
	Short    string `json:"short,omitempty"`
	Password string `json:"password,omitempty"`
	Locale   string `json:"locale,omitempty"` // en or tr
	Server   string `json:"server,omitempty"`
	Invite   bool   `json:"invite,omitempty"` // the panel writes to the customer itself
	Shop     string `json:"shop,omitempty"`
}

// State is how an order stands, and everything its customer has to know.
type State struct {
	Order        string            `json:"order"`
	State        string            `json:"state"` // working, ready, failed, paused or gone
	Error        map[string]string `json:"error"` // by language
	Email        string            `json:"email"`
	Short        string            `json:"short"`
	Package      string            `json:"package"`
	Domain       string            `json:"domain"`
	Disk         int64             `json:"disk"` // MB
	DiskLimit    int64             `json:"disk_limit"`
	Traffic      int64             `json:"traffic"`
	TrafficLimit int64             `json:"traffic_limit"`
	Panel        string            `json:"panel"`
	Login        string            `json:"login"`
	Password     string            `json:"password"`
	Site         string            `json:"site"`
	AppLogin     string            `json:"app_login"`
	AppPassword  string            `json:"app_password"`
	NameServers  []string          `json:"nameservers"`
	Addresses    []string          `json:"addresses"`
	Letter       struct {
		Subject string `json:"subject"`
		Text    string `json:"text"`
	} `json:"letter"`
}

// Make sets up an order. The same number again answers with the same account and makes nothing twice.
func (s *Shop) Make(ctx context.Context, o Order) (State, error) {
	var out struct {
		Data State `json:"data"`
	}
	err := s.Call(ctx, "make_order", o, &out)
	return out.Data, err
}

func (s *Shop) Show(ctx context.Context, order string) (o State, err error) {
	return o, s.Call(ctx, "show_order", map[string]any{"order": order}, &o)
}

// All are all orders with their disk space and traffic.
func (s *Shop) All(ctx context.Context) (all []State, err error) {
	return all, s.Call(ctx, "list_orders", nil, &all)
}

// Wait returns when the website of an order is ready or ctx ends.
func (s *Shop) Wait(ctx context.Context, order string) (State, error) {
	for {
		o, err := s.Show(ctx, order)
		if err != nil || o.State != "working" {
			return o, err
		}
		select {
		case <-ctx.Done():
			return o, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// Change changes package, password, email or name.
func (s *Shop) Change(ctx context.Context, order string, fields map[string]string) error {
	in := map[string]any{"order": order}
	for k, v := range fields {
		in[k] = v
	}
	return s.Call(ctx, "change_order", in, nil)
}

// More gives extras on top of the package, such as disk: 5120. 0 takes one back.
func (s *Shop) More(ctx context.Context, order string, extras map[string]int) error {
	in := map[string]any{"order": order}
	for k, v := range extras {
		in[k] = v
	}
	return s.Call(ctx, "give_order_more", in, nil)
}

func (s *Shop) Pause(ctx context.Context, order string) error {
	return s.Call(ctx, "pause_order", map[string]any{"order": order, "on": true}, nil)
}

func (s *Shop) Resume(ctx context.Context, order string) error {
	return s.Call(ctx, "pause_order", map[string]any{"order": order, "on": false}, nil)
}

// Remove deletes the account of an order. Its backups stay in the panel.
func (s *Shop) Remove(ctx context.Context, order string) error {
	return s.Call(ctx, "remove_order", map[string]any{"order": order, "confirm": order}, nil)
}

// Link is an address that signs in once, within two minutes. Make it when somebody clicks. open is panel, sites, files,
// databases, mail, dns, backups, apps, usage, or app for the installed program.
func (s *Shop) Link(ctx context.Context, order, open string) (string, error) {
	if open == "" {
		open = "panel"
	}
	var out struct {
		Data struct {
			Link string `json:"link"`
		} `json:"data"`
	}
	err := s.Call(ctx, "order_link", map[string]any{"order": order, "open": open}, &out)
	return out.Data.Link, err
}

// Call uses any tool of the panel by its name. GET /api on the panel lists them.
func (s *Shop) Call(ctx context.Context, name string, in, out any) error {
	s.once.Do(func() {
		t := &http.Transport{TLSHandshakeTimeout: 10 * time.Second}
		if s.Pin != "" { // the key itself is checked, whoever signed the certificate
			t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(c tls.ConnectionState) error {
				if len(c.PeerCertificates) == 0 || pinOf(c.PeerCertificates[0]) != s.Pin {
					return errors.New("this is not the panel: its key has another fingerprint")
				}
				return nil
			}}
		}
		s.http = &http.Client{Transport: t, Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	})
	if in == nil {
		in = struct{}{}
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	port := s.Port
	if port == 0 {
		port = 8443
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+net.JoinHostPort(s.Host, strconv.Itoa(port))+"/api/"+url.PathEscape(name), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.Password)
	res, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("the panel does not answer: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return err
	}
	var bad struct {
		Error struct{ Text, Field string }
		Work  struct{ Error string }
	}
	if res.StatusCode != http.StatusOK {
		_ = json.Unmarshal(raw, &bad)
		if bad.Error.Text == "" {
			bad.Error.Text = "the panel answered with status " + res.Status
		}
		return &Error{Text: bad.Error.Text, Field: bad.Error.Field, Status: res.StatusCode}
	}
	if len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &bad) == nil && bad.Work.Error != "" {
		return &Error{Text: bad.Work.Error}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func pinOf(c *x509.Certificate) string {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

// Genuine tells whether a message really comes from the panel: header is X-Gockpit-Signature, body what was sent and
// secret what "Notifications" showed when the address was added.
func Genuine(header string, body []byte, secret string) bool {
	at, sign, ok := strings.Cut(strings.TrimPrefix(header, "t="), ",v1=")
	n, err := strconv.ParseInt(at, 10, 64)
	if !ok || err != nil || time.Since(time.Unix(n, 0)).Abs() > 5*time.Minute {
		return false
	}
	want, err := hex.DecodeString(sign)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(at + "."))
	m.Write(body)
	return hmac.Equal(m.Sum(nil), want)
}
