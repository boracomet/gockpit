package visit

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// ask lets a server play the only machine that may be asked.
func ask(t *testing.T, q Question, h http.HandlerFunc) (s core.Seen, ports []string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	defer srv.Close()
	if q.Names == nil {
		q.Names = []string{"kahve.example", "www.kahve.example"}
	}
	s = Page(t.Context(), func(ctx context.Context, port string) (net.Conn, error) {
		ports = append(ports, port)
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}, q)
	return s, ports
}

func TestPage(t *testing.T) {
	hello := func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "kahve.example" || r.UserAgent() != Agent || r.TLS.ServerName != "kahve.example" {
			w.WriteHeader(400)
		}
		_, _ = io.WriteString(w, "<h1>Merhaba "+r.URL.Path+"</h1>")
	}
	if s, _ := ask(t, Question{Path: "/menu", Word: "Merhaba /menu"}, hello); s.Why != "" || s.Code != 200 || !s.Word || s.Trusted || s.MS < 0 {
		t.Errorf("%+v", s)
	}
	if s, _ := ask(t, Question{Path: "/", Word: "Fatal"}, hello); s.Word {
		t.Error("a word is found that is not there")
	}
}

// Redirects are followed inside the site only, and whatever they say, the connection goes to the same machine.
func TestRedirects(t *testing.T) {
	for to, want := range map[string]int{
		"/there":                             200,
		"https://www.kahve.example/there":    200,
		"https://KAHVE.example:443/there":    200,
		"https://other.example/there":        302,
		"https://127.0.0.1/there":            302,
		"https://kahve.example:8443/there":   302,
		"http://169.254.169.254/there":       302,
		"https://a@kahve.example/there":      302,
		"https://kahve.example.evil.example": 302,
		"ftp://kahve.example/there":          302,
		"/loop":                              302,
	} {
		n := 0
		s, _ := ask(t, Question{Path: "/"}, func(w http.ResponseWriter, r *http.Request) {
			n++
			if r.URL.Path == "/there" {
				return
			}
			w.Header().Set("Location", to)
			w.WriteHeader(302)
		})
		if s.Code != want || n > hops+1 {
			t.Errorf("%s: %+v after %d", to, s, n)
		}
	}
}

func TestBounds(t *testing.T) {
	var sent atomic.Int64
	s, _ := ask(t, Question{Path: "/", Word: "end"}, func(w http.ResponseWriter, r *http.Request) {
		block := []byte(strings.Repeat("x", 64<<10))
		for range 1000 {
			n, err := w.Write(block)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, "end")
	})
	if s.Code != 200 || s.Word || sent.Load() > 32<<20 {
		t.Errorf("%+v after %d bytes", s, sent.Load())
	}
	ctx, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	begin := time.Now()
	s = Page(ctx, func(context.Context, string) (net.Conn, error) { a, _ := net.Pipe(); return a, nil }, Question{Names: []string{"a.example"}, Path: "/"})
	if s.Why != "late" || time.Since(begin) > 3*time.Second {
		t.Errorf("%+v after %s", s, time.Since(begin))
	}
	s = Page(t.Context(), func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:1")
	}, Question{Names: []string{"a.example"}, Path: "/"})
	if s.Why != "refused" {
		t.Errorf("%+v", s)
	}
}

// A path of a customer stays a path.
func TestStrangePaths(t *testing.T) {
	for _, p := range []string{"@127.0.0.1/", ".evil.example/", ":8443/", "/\r\nHost: x", "//evil.example/", "/a b", "", "x"} {
		if v, err := core.WatchPath("path", p); err == nil && v != "/" && !strings.HasPrefix(v, "/") {
			t.Errorf("%q becomes %q", p, v)
		}
		s := Page(t.Context(), func(context.Context, string) (net.Conn, error) { return nil, io.EOF }, Question{Names: []string{"a.example"}, Path: p})
		if s.Why == "" {
			t.Errorf("%q: %+v", p, s)
		}
	}
	if Host([]string{"*.a.example"}) != "www.a.example" || Host([]string{"*.a.example", "b.example"}) != "b.example" || Host(nil) != "" {
		t.Error("a star is asked")
	}
}
