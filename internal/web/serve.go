package web

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// certs hands out the certificate of the panel. The file changes when a new one arrives, so it looks again now and then.
type certs struct {
	mu        sync.Mutex
	crt, key  string
	at, check time.Time
	now       *tls.Certificate
}

func (c *certs) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now != nil && time.Since(c.check) < 5*time.Second {
		return c.now, nil
	}
	c.check = time.Now()
	st, err := os.Stat(c.crt)
	if err != nil {
		return c.now, err
	}
	if c.now != nil && st.ModTime().Equal(c.at) {
		return c.now, nil
	}
	cert, err := tls.LoadX509KeyPair(c.crt, c.key)
	if err != nil {
		if c.now != nil {
			return c.now, nil // the second file is on its way
		}
		return nil, err
	}
	c.now, c.at = &cert, st.ModTime()
	return c.now, nil
}

// pin and keyPin let a new server know that it talks to this panel and to nobody else.
func (s *Server) pin() string {
	if c, err := s.certs.get(); err == nil {
		return wire.Pin(c.Certificate[0])
	}
	return ""
}

func (s *Server) keyPin() string {
	c, err := s.certs.get()
	if err != nil {
		return ""
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(x.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// Serve answers browsers on the port of the panel and the command line on the socket until ctx ends.
func (s *Server) Serve(ctx context.Context, socket string) error {
	host, _ := os.Hostname()
	names := []string{host, "localhost"}
	if _, err := wire.Certificate(s.certs.crt, s.certs.key, names, 10); err != nil {
		return err
	}
	if _, err := s.certs.get(); err != nil {
		return err
	}
	l, err := net.Listen("tcp", ":"+strconv.Itoa(s.Port))
	if err != nil {
		return err
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ul, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	// The folder belongs to the panel alone, so apart from it only root gets here.
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	quiet := slog.NewLogLogger(slog.DiscardHandler, slog.LevelInfo) // broken handshakes of robots
	open := &http.Server{Handler: s.router, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return s.certs.get() }}}
	side := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet, TLSConfig: open.TLSConfig.Clone()}
	local := &http.Server{Handler: s.Local(), ReadHeaderTimeout: 10 * time.Second}
	errs := make(chan error, 3)
	if tl, err := net.Listen("tcp", ":"+strconv.Itoa(core.ToolPort(s.Port))); err != nil {
		slog.Error("the tools for databases have no port", "err", err) // everything else works without them
	} else {
		side.Handler = s.Tools(core.ToolPort(s.Port))
		go func() { errs <- side.ServeTLS(helpful{tl}, "", "") }()
	}
	go func() { errs <- open.ServeTLS(helpful{l}, "", "") }()
	go func() { errs <- local.Serve(ul) }()
	slog.Info(brand.Name+" is ready", "address", "https://"+host+":"+strconv.Itoa(s.Port))
	select {
	case err = <-errs:
	case <-ctx.Done():
	}
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = open.Shutdown(end)
	_ = side.Close()
	_ = local.Shutdown(end)
	return err
}

func panelCerts(dir string) *certs {
	return &certs{crt: filepath.Join(dir, "panel.crt"), key: filepath.Join(dir, "panel.key")}
}
