package engine

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The other side is the one of Go's own library.
func TestFCGI(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	long := strings.Repeat("äöü0", 60_000)
	go func() {
		_ = fcgi.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Seen", r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-One"))
			w.Header().Add("Set-Cookie", "a=1")
			w.Header().Add("Set-Cookie", "b=2")
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write(b)
		}))
	}()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	w := httptest.NewRecorder()
	if err := dbPost(c, long, w); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusTeapot || w.Body.String() != long || w.Header().Get("X-Seen") != "POST /v/a/index.php?x=1 yes" || len(w.Header()["Set-Cookie"]) != 2 || w.Header().Get("Status") != "" {
		t.Errorf("%d %v, %d bytes", w.Code, w.Header(), w.Body.Len())
	}
}

func dbPost(c net.Conn, body string, w http.ResponseWriter) error {
	return fcgiCall(c, map[string]string{"REQUEST_METHOD": "POST", "SERVER_PROTOCOL": "HTTP/1.1", "REQUEST_URI": "/v/a/index.php?x=1", "HTTP_HOST": "x", "HTTP_X_ONE": "yes", "CONTENT_LENGTH": strconv.Itoa(len(body)), "LONG": strings.Repeat("x", 70_000)}, strings.NewReader(body), w)
}

// A program that answers nonsense must not end in a panic or in an endless answer.
func TestFCGINonsense(t *testing.T) {
	record := func(kind byte, text string) string {
		head := []byte{1, kind, 0, 1, 0, 0, 0, 0}
		binary.BigEndian.PutUint16(head[4:], uint16(len(text)))
		return string(head) + text
	}
	for name, answer := range map[string]string{
		"nothing": "", "no record": "HTTP/1.1 200 OK\r\n\r\n", "no head": record(6, "hello"), "end at once": record(3, "\x00\x00\x00\x00\x00\x00\x00\x00"),
		"bad status": record(6, "Status: 99999\r\n\r\n"), "endless head": strings.Repeat(record(6, "X: "+strings.Repeat("y", 60_000)+"\r\n"), 4), "short": "\x01\x06\x00\x01\xff\xff\x00\x00abc",
	} {
		a, b := net.Pipe()
		go func() {
			go func() { _, _ = io.Copy(io.Discard, b) }()
			w := bufio.NewWriter(b)
			_, _ = w.WriteString(answer)
			_ = w.Flush()
			_ = b.Close()
		}()
		w := httptest.NewRecorder()
		if err := fcgiCall(a, map[string]string{"REQUEST_METHOD": "GET"}, strings.NewReader(""), w); err == nil {
			t.Errorf("%s was taken: %d %q", name, w.Code, w.Body)
		}
		_ = a.Close()
	}
}
