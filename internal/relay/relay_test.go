package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// front is a web server with one site that shows what reached it.
func front(t *testing.T) string {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/move":
			w.Header().Set("Location", "https://example.com/next?to=https%3A%2F%2Fexample.com%2Fx")
			w.Header().Add("Set-Cookie", "a=b; Path=/; Domain=example.com; Secure")
			w.Header().Set("Strict-Transport-Security", "max-age=1")
			w.WriteHeader(302)
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<a href="http://example.com/a">a</a> <a href="https://example.com.tr/">b</a> <a href="//www.example.com">c</a> "https:\/\/example.com\/x" https://notexample.com example.com <a href="https://example.com">`)
		case "/picture":
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, "https://example.com")
		default:
			w.Header().Set("Content-Type", "application/octet-stream") // passes as it is
			_, _ = io.WriteString(w, strings.Join([]string{r.Host, r.TLS.ServerName, r.Header.Get("X-Forwarded-For"), r.Header.Get("CF-Connecting-IP"), r.Header.Get("X-Real-Ip"), r.Header.Get("Origin"), r.URL.RawQuery, string(b)}, "|"))
		}
	}))
	t.Cleanup(s.Close)
	return s.Listener.Addr().String()
}

func ask(t *testing.T, h http.Handler, method, path, body string, head ...string) (*http.Response, string) {
	r := httptest.NewRequest(method, "http://quick-test.trycloudflare.com"+path, strings.NewReader(body))
	for i := 0; i < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	res := w.Result()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

func TestTestAddress(t *testing.T) {
	h := Handler(Options{Front: front(t), Names: []string{"example.com", "www.example.com", "*.example.com"}})
	res, _ := ask(t, h, "GET", "/move", "")
	if got := res.Header.Get("Location"); got != "https://quick-test.trycloudflare.com/next?to=https%3A%2F%2Fquick-test.trycloudflare.com%2Fx" {
		t.Error("location", got)
	}
	if got := res.Header.Get("Set-Cookie"); got != "a=b; Path=/; Secure" {
		t.Error("cookie", got)
	}
	if res.Header.Get("Strict-Transport-Security") != "" || res.Header.Get("X-Robots-Tag") == "" {
		t.Error("headers", res.Header)
	}
	_, got := ask(t, h, "GET", "/page", "")
	want := `<a href="https://quick-test.trycloudflare.com/a">a</a> <a href="https://example.com.tr/">b</a> <a href="//quick-test.trycloudflare.com">c</a> "https:\/\/quick-test.trycloudflare.com\/x" https://notexample.com example.com <a href="https://quick-test.trycloudflare.com">`
	if got != want {
		t.Errorf("page\n%s\n%s", got, want)
	}
	if _, got = ask(t, h, "GET", "/picture", ""); got != "https://example.com" {
		t.Error("a picture was changed", got)
	}
	// What a visitor claims about himself is dropped; only the line of Cloudflare counts.
	_, got = ask(t, h, "POST", "/?back=https://quick-test.trycloudflare.com/x", "u=https://quick-test.trycloudflare.com/", "CF-Connecting-IP", "203.0.113.9", "X-Forwarded-For", "10.0.0.1", "X-Real-IP", "10.0.0.2", "Origin", "https://quick-test.trycloudflare.com")
	if got != "example.com|example.com|203.0.113.9|203.0.113.9||https://example.com|back=https://example.com/x|u=https://example.com/" {
		t.Error("request", got)
	}
	big := strings.Repeat("x", most) + "https://example.com"
	b, n := change(io.NopCloser(strings.NewReader(big)), -1, func([]byte) []byte { t.Error("too large to change"); return nil })
	if all, _ := io.ReadAll(b); string(all) != big || n != -1 {
		t.Error("a large page got lost")
	}
}

func TestEveryName(t *testing.T) {
	h := Handler(Options{Front: front(t)})
	if _, got := ask(t, h, "GET", "/", "", "CF-Connecting-IP", "2001:db8::1"); got != "quick-test.trycloudflare.com|quick-test.trycloudflare.com|2001:db8::1|2001:db8::1||||" {
		t.Error(got)
	}
}

func TestListen(t *testing.T) {
	quick := "INF Requesting new quick Tunnel on trycloudflare.com...\nhttps://api.trycloudflare.com/tunnel\nINF |  https://nice-blue-cat.trycloudflare.com  |\n"
	for _, c := range []struct {
		say   string
		quick bool
		want  string
		there bool
	}{
		{quick + "INF Registered tunnel connection connIndex=0\n", true, "https://nice-blue-cat.trycloudflare.com", true},
		{quick, true, "", false},
		{"INF Registered tunnel connection connIndex=0\n", false, "", true},
		{"ERR failed\n", false, "", false},
	} {
		dir := t.TempDir()
		listen(strings.NewReader(c.say), dir, c.quick)
		b, err := os.ReadFile(filepath.Join(dir, Found))
		if string(b) != c.want || (err == nil) != c.there {
			t.Errorf("%q: %q %v", c.say, b, err)
		}
	}
}
