// Package visit asks for one page of a site. Where the connection goes is decided by whoever asks, never by a name, a
// setting of a customer or a redirect: nobody can use a check to reach into a network.
package visit

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

const (
	// Patience is how long a page may take, with everything.
	Patience = 10 * time.Second
	most     = 512 << 10 // bytes of a page that are read
	hops     = 5
)

// Agent is how the checks introduce themselves. The statistics of a site leave them out.
const Agent = brand.Name + "-Watch/1.0"

// Question is what to ask for.
type Question struct {
	Names []string // of the site; the first one is asked
	Path  string
	Word  string
}

// Page asks for a page over https. dial opens a connection to a port of the one machine that may be asked, 443 or 80.
func Page(ctx context.Context, dial func(ctx context.Context, port string) (net.Conn, error), q Question) (s core.Seen) {
	ctx, cancel := context.WithTimeout(ctx, Patience)
	defer cancel()
	begin := time.Now()
	defer func() { s.MS = int(time.Since(begin).Milliseconds()) }()
	host := Host(q.Names)
	if host == "" {
		s.Why = "gone"
		return s
	}
	at, err := url.Parse("https://" + host + q.Path)
	if err != nil || at.Host != host {
		s.Why = "gone"
		return s
	}
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil || port != "443" && port != "80" {
				return nil, errors.New("only the ports of a website are asked")
			}
			return dial(ctx, port)
		},
		DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
		// Which certificate a site shows is a result here and no reason to stop.
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(c tls.ConnectionState) error {
			s.Until, s.Trusted = judge(c)
			return nil
		}},
	}
	defer t.CloseIdleConnections()
	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
		if err != nil {
			s.Why = "broken"
			return s
		}
		req.Header.Set("User-Agent", Agent)
		req.Header.Set("Accept", "text/html,*/*;q=0.8")
		res, err := t.RoundTrip(req)
		if err != nil {
			s.Why = reason(ctx, err)
			return s
		}
		s.Code = res.StatusCode
		body, err := io.ReadAll(io.LimitReader(res.Body, most))
		_ = res.Body.Close()
		if err != nil {
			s.Why = reason(ctx, err)
			return s
		}
		s.Word = q.Word == "" || bytes.Contains(body, []byte(q.Word))
		next, err := res.Location()
		if res.StatusCode < 300 || res.StatusCode > 399 || err != nil || hop == hops || !stays(next, q.Names) {
			return s
		}
		next.Fragment = ""
		at = next
	}
}

// Host is the name a site is asked by. A name with a star stands for all below it, so one of them has to do.
func Host(names []string) string {
	for _, n := range names {
		if !strings.HasPrefix(n, "*.") {
			return n
		}
	}
	if len(names) > 0 {
		return "www." + strings.TrimPrefix(names[0], "*.")
	}
	return ""
}

// stays tells whether a redirect leads to the same site. All others are not followed.
func stays(u *url.URL, names []string) bool {
	if u.User != nil || !(u.Scheme == "https" && (u.Port() == "" || u.Port() == "443") || u.Scheme == "http" && (u.Port() == "" || u.Port() == "80")) {
		return false
	}
	h := strings.ToLower(u.Hostname())
	_, above, _ := strings.Cut(h, ".")
	return slices.Contains(names, h) || slices.Contains(names, "*."+above)
}

func judge(c tls.ConnectionState) (until int64, trusted bool) {
	if len(c.PeerCertificates) == 0 {
		return 0, false
	}
	first := c.PeerCertificates[0]
	if first.Issuer.String() != first.Subject.String() {
		until = first.NotAfter.Unix()
	}
	between := x509.NewCertPool()
	for _, x := range c.PeerCertificates[1:] {
		between.AddCert(x)
	}
	_, err := first.Verify(x509.VerifyOptions{DNSName: c.ServerName, Intermediates: between})
	return until, err == nil
}

func reason(ctx context.Context, err error) string {
	var n net.Error
	switch {
	case ctx.Err() != nil, errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &n) && n.Timeout():
		return "late"
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "refused"
	}
	return "broken"
}
