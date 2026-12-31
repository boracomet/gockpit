package wire_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// serve answers on a socket, as the engine does.
func serve(t *testing.T, h http.HandlerFunc) *wire.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "e.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &httptest.Server{Listener: l, Config: &http.Server{Handler: h}} //nolint:gosec // a test
	s.Start()
	t.Cleanup(s.Close)
	return wire.Local(path)
}

func TestStream(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/echo" {
			http.NotFound(w, r)
			return
		}
		var in struct{ Name string }
		s, err := wire.Accept(w, r, &in)
		if err != nil {
			return
		}
		defer s.Close()
		if in.Name == "" {
			_ = s.Say(wire.End, wire.Line{Done: true, Err: core.ErrNotFound})
			return
		}
		_ = s.Write(wire.Open, nil)
		for {
			kind, b, err := s.Read()
			if err != nil {
				return
			}
			if kind == wire.End {
				_ = s.Say(wire.End, wire.Line{Done: true})
				return
			}
			if s.Write(wire.Ping, nil) != nil || s.Write(kind, b) != nil {
				return
			}
		}
	})
	s, err := c.Stream(t.Context(), "echo", map[string]string{"name": "x"})
	if err != nil {
		t.Fatal(err)
	}
	long := bytes.Repeat([]byte("0123456789"), 20_000) // more than one packet
	go func() { _ = s.Write(wire.Data, long) }()
	got := []byte{}
	for len(got) < len(long) {
		kind, b, err := s.Read()
		if err != nil || kind != wire.Data {
			t.Fatalf("%c %v", kind, err)
		}
		got = append(got, b...)
	}
	if !bytes.Equal(got, long) {
		t.Error("it came back in another order")
	}
	_ = s.Write(wire.End, nil)
	kind, b, err := s.Read()
	if err != nil || kind != wire.End || wire.EndError(b) != nil {
		t.Errorf("no clean end: %c %s %v", kind, b, err)
	}
	_ = s.Close()

	if _, err := c.Stream(t.Context(), "echo", map[string]string{}); core.AsError(err).Code != core.ErrNotFound.Code {
		t.Errorf("the reason is lost: %v", err)
	}
	if _, err := c.Stream(t.Context(), "other", nil); core.AsError(err).Code != "unknown_op" {
		t.Errorf("an older engine: %v", err)
	}
}

// A line that breaks off, or packets that are too long or make no sense, end the stream and nothing else.
func TestStreamBroken(t *testing.T) {
	told := make(chan error, 1)
	path := filepath.Join(t.TempDir(), "e.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:gosec // a test
		var in json.RawMessage
		s, err := wire.Accept(w, r, &in)
		if err == nil {
			_, _, err = s.Read()
			_ = s.Close()
		}
		told <- err
	})}}
	s.Start()
	defer s.Close()
	const ask = "GET /v1/x HTTP/1.1\r\nHost: engine\r\nConnection: Upgrade\r\nUpgrade: gockpit-stream\r\n\r\n"
	for name, raw := range map[string]string{
		"no stream":         "GET /v1/x HTTP/1.1\r\nHost: engine\r\n\r\n",
		"nothing":           ask,
		"half a head":       ask + "o\x00\x00",
		"half a packet":     ask + "o\x00\x00\x00\x09{}",
		"no json":           ask + "o\x00\x00\x00\x02{x",
		"another beginning": ask + "d\x00\x00\x00\x02{}",
		"too long":          ask + "o\xff\xff\xff\xff" + strings.Repeat("x", 100),
		"too long later":    ask + "o\x00\x00\x00\x02{}" + "d\x00\x01\x00\x01",
	} {
		c, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(c, raw)
		_ = c.(*net.UnixConn).CloseWrite()
		if err := <-told; err == nil {
			t.Errorf("%s: taken", name)
		}
		_ = c.Close()
	}
}
