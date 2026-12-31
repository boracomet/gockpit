// Package relay stands between cloudflared and the web server of this machine. It runs as a user of its own and is the
// only program that may say who a visitor really is: it speaks to the web server from an address nobody else may use.
package relay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Address is where the relay speaks from. The web servers believe it, and the firewall keeps everybody else off it.
const Address = "127.77.0.1"

// most is how much of a page or a form is held in memory to put the right address in. Larger ones pass as they are.
const most = 10 << 20

// Options say what passes through.
type Options struct {
	Front string   // the web server, 127.0.0.1:443
	From  string   // the address to speak from, "" for any
	Names []string // the names of the one site a test address shows; empty: every name passes as it is
}

// Handler passes visitors on to the web server.
func Handler(o Options) http.Handler {
	d := &net.Dialer{Timeout: 5 * time.Second}
	if o.From != "" {
		d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(o.From)}
	}
	p := &httputil.ReverseProxy{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "tcp", o.Front) },
			// It is the same machine, and a site that nobody can reach yet has no trusted certificate.
			TLSClientConfig:    &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
			DisableCompression: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute,
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Warn("the web server does not answer", "err", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	// Cloudflare puts the visitor into this line itself. The other one is for LiteSpeed.
	visitor := func(h http.Header) {
		h.Del("X-Real-Ip")
		if ip := net.ParseIP(h.Get("CF-Connecting-IP")); ip != nil {
			h.Set("X-Forwarded-For", ip.String())
		}
	}
	names := []string{}
	for _, n := range o.Names {
		if !strings.HasPrefix(n, "*") {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		p.Rewrite = func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "https", bare(r.In.Host), r.In.Host
			visitor(r.Out.Header)
		}
		return p
	}
	links := linksOf(names)
	p.Rewrite = func(r *httputil.ProxyRequest) {
		r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "https", names[0], names[0]
		visitor(r.Out.Header)
		r.Out.Header.Set("Accept-Encoding", "identity")
		// What a visitor sends back carries the test address. It must never end up in the texts of the site.
		at := bare(r.In.Host)
		for _, h := range []string{"Origin", "Referer"} {
			if v := r.Out.Header.Get(h); v != "" {
				r.Out.Header.Set(h, strings.ReplaceAll(v, at, names[0]))
			}
		}
		r.Out.URL.RawQuery = strings.ReplaceAll(r.Out.URL.RawQuery, at, names[0])
		if r.Out.Body != nil && r.Out.Body != http.NoBody && r.Out.Header.Get("Upgrade") == "" {
			body, n := change(r.Out.Body, r.Out.ContentLength, func(b []byte) []byte { return bytes.ReplaceAll(b, []byte(at), []byte(names[0])) })
			r.Out.Body, r.Out.ContentLength = body, n
		}
	}
	p.ModifyResponse = func(r *http.Response) error {
		host := bare(r.Request.Context().Value(hostKey{}).(string))
		for k, all := range r.Header {
			for i, v := range all {
				if k == "Set-Cookie" {
					v = reCookieDomain.ReplaceAllString(v, "")
				}
				all[i] = string(links.swap([]byte(v), host))
			}
		}
		r.Header.Del("Strict-Transport-Security")
		r.Header.Set("X-Robots-Tag", "noindex, nofollow") // a test address does not belong into search engines
		if readable(r.Header.Get("Content-Type")) && r.StatusCode != http.StatusPartialContent && r.StatusCode != http.StatusSwitchingProtocols && r.Header.Get("Content-Encoding") == "" && r.Request.Method != http.MethodHead {
			body, n := change(r.Body, r.ContentLength, func(b []byte) []byte { return links.swap(b, host) })
			r.Body, r.ContentLength = body, n
			if r.Header.Del("Content-Length"); n >= 0 {
				r.Header.Set("Content-Length", strconv.FormatInt(n, 10))
			}
		}
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), hostKey{}, r.Host)))
	})
}

type hostKey struct{}

var reCookieDomain = regexp.MustCompile(`(?i);\s*domain=[^;]*`)

func bare(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func readable(kind string) bool {
	kind, _, _ = strings.Cut(kind, ";")
	kind = strings.TrimSpace(kind)
	return strings.HasPrefix(kind, "text/") && kind != "text/event-stream" || strings.HasSuffix(kind, "json") || strings.HasSuffix(kind, "xml") || strings.HasSuffix(kind, "javascript")
}

// change runs f over a body that fits into memory. A larger one passes unchanged.
func change(in io.ReadCloser, size int64, f func([]byte) []byte) (io.ReadCloser, int64) {
	if size > most {
		return in, size
	}
	b, err := io.ReadAll(io.LimitReader(in, most+1))
	if err != nil || len(b) > most {
		rest := io.Reader(in)
		if err != nil {
			rest = failing{err}
		}
		return struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(b), rest), in}, size
	}
	b = f(b)
	return struct {
		io.Reader
		io.Closer
	}{bytes.NewReader(b), in}, int64(len(b))
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// links finds full addresses of the site, also as they stand in scripts (https:\/\/) and inside other addresses (%2F%2F).
type links struct{ re *regexp.Regexp }

func linksOf(names []string) links {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return links{regexp.MustCompile(`(?i)(?:https?(:|%3A))?(//|\\/\\/|%2F%2F)(?:` + strings.Join(q, "|") + `)(?::443|:80)?`)}
}

func (l links) swap(b []byte, host string) []byte {
	var out []byte
	at := 0
	for _, m := range l.re.FindAllSubmatchIndex(b, -1) {
		if longer(b[m[1]:]) {
			continue // https://example.com.tr is not https://example.com
		}
		out = append(out, b[at:m[0]]...)
		if m[2] >= 0 {
			out = append(append(out, "https"...), b[m[2]:m[3]]...)
		}
		out = append(append(out, b[m[4]:m[5]]...), host...)
		at = m[1]
	}
	if out == nil {
		return b
	}
	return append(out, b[at:]...)
}

func longer(rest []byte) bool {
	word := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
	}
	return len(rest) > 0 && (word(rest[0]) || rest[0] == '.' && len(rest) > 1 && word(rest[1]))
}

// Job is one tunnel: cloudflared and the relay it talks to.
type Job struct {
	Dir   string   // holds the socket and the file with the address
	Args  []string // cloudflared and its arguments; SOCKET stands for the path of the socket
	Quick bool     // the tunnel gets an address of its own
	Relay Options
}

// Files in the folder of a job.
const (
	Socket = "web.sock"
	Found  = "address"
)

var (
	reAddress = regexp.MustCompile(`https://([a-z0-9-]+)\.trycloudflare\.com`)
	reReady   = regexp.MustCompile(`Registered tunnel connection`)
)

// Run keeps the tunnel up until ctx ends or cloudflared gives up.
func Run(ctx context.Context, j Job) error {
	sock := filepath.Join(j.Dir, Socket)
	_ = os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	s := &http.Server{Handler: Handler(j.Relay), ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = s.Serve(l) }()
	defer s.Close()
	args := make([]string, len(j.Args))
	for i, a := range j.Args {
		args[i] = strings.ReplaceAll(a, "SOCKET", sock)
	}
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Cancel = func() error { return c.Process.Signal(os.Interrupt) }
	c.WaitDelay = 10 * time.Second
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	c.Stdout, c.Stderr = w, w
	err = c.Start()
	_ = w.Close()
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		listen(r, j.Dir, j.Quick)
	}()
	err = c.Wait()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
	if ctx.Err() != nil {
		return nil
	}
	if err == nil {
		err = errors.New("it ended by itself")
	}
	return fmt.Errorf("cloudflared: %w", err)
}

// listen passes on what cloudflared says and writes the address down as soon as visitors can use it.
func listen(r io.Reader, dir string, quick bool) {
	address, ready, told := "", false, false
	for s := bufio.NewScanner(r); s.Scan(); {
		line := s.Text()
		fmt.Fprintln(os.Stderr, line)
		if m := reAddress.FindStringSubmatch(line); m != nil && m[1] != "api" && address == "" {
			address = m[0]
		}
		ready = ready || reReady.MatchString(line)
		// A tunnel of an account has no address of its own; the file then only says that it is up.
		if ready && !told && (address != "" || !quick) {
			told = true
			if err := os.WriteFile(filepath.Join(dir, Found), []byte(address), 0o644); err != nil {
				slog.Error("the address is not written down", "err", err)
			}
		}
	}
	_, _ = io.Copy(io.Discard, r)
}
