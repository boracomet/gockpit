package bridge

import (
	"crypto/ed25519"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/net/http2"
	"golang.org/x/net/webdav"
)

// line is a pair of pipes, as between restic and the program it starts.
type line struct {
	io.Reader
	io.WriteCloser
	net.Conn
}

func (l line) Read(b []byte) (int, error)  { return l.Reader.Read(b) }
func (l line) Write(b []byte) (int, error) { return l.WriteCloser.Write(b) }
func (l line) Close() error                { return l.WriteCloser.Close() }

func TestWebDAV(t *testing.T) {
	store := &webdav.Handler{FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "ali" || p != "parola" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		store.ServeHTTP(w, r)
	}))
	defer s.Close()
	t.Setenv("BRIDGE_HOST", s.URL+"/yedek/evim/ali")
	t.Setenv("BRIDGE_USER", "ali")
	t.Setenv("BRIDGE_PASSWORD", "parola")

	in, to := io.Pipe()
	from, out := io.Pipe()
	end := make(chan error, 1)
	go func() { end <- runDAV(in, out) }()
	a, _ := net.Pipe()
	c := &http.Client{Transport: &http2.Transport{AllowHTTP: true, DialTLS: func(string, string, *tls.Config) (net.Conn, error) { return line{from, to, a}, nil }}}
	do := func(method, path, body string, header ...string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, "http://x"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if len(header) == 2 {
			req.Header.Set(header[0], header[1])
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	want := func(what string, code int, body string, wantCode int, wantBody string) {
		t.Helper()
		if code != wantCode || !strings.Contains(body, wantBody) {
			t.Errorf("%s: %d %q instead of %d %q", what, code, body, wantCode, wantBody)
		}
	}
	name := strings.Repeat("ab", 32)
	code, body := do("HEAD", "/config", "")
	want("a new place", code, body, 404, "")
	code, body = do("POST", "/?create=true", "")
	want("create", code, body, 200, "")
	code, body = do("POST", "/config", "settings")
	want("config", code, body, 200, "")
	code, body = do("GET", "/config", "")
	want("config again", code, body, 200, "settings")
	code, body = do("POST", "/data/"+name, "0123456789")
	want("data", code, body, 200, "")
	code, body = do("GET", "/data/"+name, "", "Range", "bytes=2-4")
	want("a part", code, body, 206, "234")
	code, body = do("GET", "/data/", "")
	want("the list", code, body, 200, `{"name":"`+name+`","size":10}`)
	code, body = do("GET", "/locks/", "")
	want("an empty list", code, body, 200, "[]")
	code, body = do("DELETE", "/data/"+name, "")
	want("delete", code, body, 200, "")
	code, body = do("GET", "/data/"+name, "")
	want("gone", code, body, 404, "")
	for _, bad := range []string{"/other/x", "/data/../../x", "/data/a/b"} {
		if code, _ := do("GET", bad, ""); code < 300 {
			t.Errorf("%s answers %d", bad, code)
		}
	}
	_ = to.Close()
	if err := <-end; err != nil {
		t.Error(err)
	}
}

// echo is an SSH server whose "sftp" sends back what it gets.
func echo(t *testing.T) (address, key string) {
	return sshd(t, func(c io.ReadWriteCloser) { _, _ = io.Copy(c, c); _ = c.Close() })
}

// sshd is an SSH server that gives whoever asks for SFTP to serve.
func sshd(t *testing.T, serve func(io.ReadWriteCloser)) (address, key string) {
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	host, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	conf := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == "ali" && string(p) == "parola" {
			return nil, nil
		}
		return nil, io.EOF
	}}
	conf.AddHostKey(host)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, conf)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for n := range chans {
					ch, in, _ := n.Accept()
					go func() {
						for r := range in {
							ok := r.Type == "subsystem" && strings.HasSuffix(string(r.Payload), "sftp")
							_ = r.Reply(ok, nil)
							if ok {
								go serve(ch)
							}
						}
					}()
				}
			}()
		}
	}()
	return l.Addr().String(), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey())))
}

func TestSFTP(t *testing.T) {
	address, key := echo(t)
	got, print, err := HostKey(t.Context(), address, false)
	if err != nil || got != key || !strings.HasPrefix(print, "SHA256:") {
		t.Fatalf("the key is %q %q %v", got, print, err)
	}
	_, other := echo(t)
	run := func(password, key string) (string, error) {
		t.Setenv("BRIDGE_HOST", address)
		t.Setenv("BRIDGE_USER", "ali")
		t.Setenv("BRIDGE_PASSWORD", password)
		t.Setenv("BRIDGE_HOST_KEY", key)
		var out strings.Builder
		err := runSFTP(strings.NewReader("hello"), &out)
		return out.String(), err
	}
	if got, err := run("parola", key); err != nil || got != "hello" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := run("yanlis", key); err == nil {
		t.Error("a wrong password goes through")
	}
	if _, err := run("parola", other); err == nil {
		t.Error("another server is trusted")
	}
	if _, err := run("parola", ""); err == nil {
		t.Error("a server without a known key is trusted")
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{"yedek.example.com": "yedek.example.com:22", "192.0.2.1:2222": "192.0.2.1:2222", "[2001:db8::1]:23": "[2001:db8::1]:23", "2001:db8::1": "[2001:db8::1]:22"} {
		if got, err := Address(in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-oX", "a b", "example.com:0", "example.com:99999", "a/b"} {
		if got, err := Address(in); err == nil {
			t.Errorf("%q becomes %q", in, got)
		}
	}
}
