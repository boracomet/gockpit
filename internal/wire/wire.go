// Package wire carries calls from the panel to an engine: over a socket on the same machine, or over TLS where both
// sides know the exact certificate of the other one.
package wire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Line is one line of an answer. The last one has Done set.
type Line struct {
	Log  string          `json:"log,omitempty"`
	Done bool            `json:"done,omitempty"`
	Out  json.RawMessage `json:"out,omitempty"`
	Err  *core.Error     `json:"err,omitempty"`
}

// Client talks to one engine.
type Client struct {
	base string
	http *http.Client
	most int64 // how long an answer may be, 0 = the other side is trusted
}

// Local reaches the engine on this machine.
func Local(socket string) *Client {
	return &Client{base: "http://engine", http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns: 8, IdleConnTimeout: time.Minute,
	}}}
}

// Bound reaches a program that belongs to somebody else: its answers have to begin in time and may not be endless.
func Bound(socket string, wait time.Duration, most int64) *Client {
	c := Local(socket)
	t := c.http.Transport.(*http.Transport)
	t.ResponseHeaderTimeout, t.DisableKeepAlives, t.MaxResponseHeaderBytes = wait, true, 64<<10
	c.most = most
	return c
}

// Remote reaches the engine of another machine. pin is the fingerprint of its certificate.
func Remote(addr, pin string, own tls.Certificate) *Client {
	return &Client{base: "https://" + addr, http: &http.Client{Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     Pinned(pin, &own),
		TLSHandshakeTimeout: 8 * time.Second,
		MaxIdleConns:        8, IdleConnTimeout: time.Minute,
	}}}
}

// Pinned accepts exactly one certificate and no other, whoever signed it.
func Pinned(pin string, own *tls.Certificate) *tls.Config {
	c := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // the check below is stricter than the one that is skipped
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) == 0 || !SamePin(Pin(s.PeerCertificates[0].Raw), pin) {
				return errors.New("the certificate of the other side is not the one we know")
			}
			return nil
		},
	}
	if own != nil {
		c.Certificates = []tls.Certificate{*own}
	}
	return c
}

func Pin(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func SamePin(a, b string) bool {
	return len(a) == 64 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

var errAway = &core.Error{Status: 503, Code: "engine_away", Msg: core.T("This server does not answer right now. Check that it is on and that its engine runs.", "Bu sunucu şu anda yanıt vermiyor. Açık olduğunu ve motorunun çalıştığını kontrol edin.")}

func (c *Client) send(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errAway.With(err)
	}
	return res, nil
}

// Call runs an operation. log, when there is one, gets every line while the work goes on.
func (c *Client) Call(ctx context.Context, op string, in, out any, log func(string)) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	res, err := c.send(ctx, http.MethodPost, "/v1/"+op, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var from io.Reader = res.Body
	if c.most > 0 {
		from = io.LimitReader(from, c.most)
	}
	r := bufio.NewReaderSize(from, 64<<10)
	for {
		raw, err := r.ReadBytes('\n')
		if len(raw) > 0 {
			var l Line
			if err := json.Unmarshal(raw, &l); err != nil {
				return errAway.With(fmt.Errorf("%s answered %d: %.200q", op, res.StatusCode, raw))
			}
			if l.Log != "" && log != nil {
				log(l.Log)
			}
			if l.Err != nil {
				return l.Err
			}
			if l.Done {
				if out != nil && len(l.Out) > 0 {
					return json.Unmarshal(l.Out, out)
				}
				return nil
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errAway.With(fmt.Errorf("%s ended early: %w", op, err))
		}
	}
}

// Get streams a file from the engine, Put sends one there.
func (c *Client) Get(ctx context.Context, op string, q url.Values) (io.ReadCloser, http.Header, error) {
	res, err := c.send(ctx, http.MethodGet, "/v1/"+op+"?"+q.Encode(), nil)
	if err != nil {
		return nil, nil, err
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		return nil, nil, answerError(res)
	}
	return res.Body, res.Header, nil
}

func (c *Client) Put(ctx context.Context, op string, q url.Values, body io.Reader) error {
	return c.Send(ctx, op, q, body, nil)
}

// Send is a Put that is answered.
func (c *Client) Send(ctx context.Context, op string, q url.Values, body io.Reader, out any) error {
	res, err := c.send(ctx, http.MethodPut, "/v1/"+op+"?"+q.Encode(), body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return answerError(res)
	}
	if out == nil {
		return nil
	}
	var l Line
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&l); err != nil {
		return errAway.With(err)
	}
	return json.Unmarshal(l.Out, out)
}

func answerError(res *http.Response) error {
	var l Line
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&l); err != nil || l.Err == nil {
		return errAway.With(fmt.Errorf("answered %d", res.StatusCode))
	}
	return l.Err
}

// Certificate loads a certificate or makes a new one that signs itself.
func Certificate(certFile, keyFile string, names []string, years int) (tls.Certificate, error) {
	if c, err := tls.LoadX509KeyPair(certFile, keyFile); err == nil {
		return c, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	certPEM, keyPEM, err := SelfSigned(names, years)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(certFile, certPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

func SelfSigned(names []string, years int) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	t := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(years, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			t.IPAddresses = append(t.IPAddresses, ip)
		} else {
			t.DNSNames = append(t.DNSNames, n)
		}
	}
	if len(names) > 0 && len(names[0]) <= 64 {
		t.Subject = pkix.Name{CommonName: names[0]}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), nil
}
