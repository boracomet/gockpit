package foreign

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/boracomet/gockpit/internal/core"
)

// sftpServer is a small SFTP server on this machine that shows one folder.
func sftpServer(t *testing.T, dir string) string {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	c := &ssh.ServerConfig{PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if m.User() == "deniz" && string(p) == "test" {
			return nil, nil
		}
		return nil, errors.New("no")
	}}
	c.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			line, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(line, c)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for n := range chans {
					ch, in, err := n.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range in {
							_ = r.Reply(r.Type == "subsystem", nil)
						}
					}()
					s, err := sftp.NewServer(ch, sftp.ReadOnly(), sftp.WithServerWorkingDirectory(dir))
					if err != nil {
						return
					}
					go func() { _ = s.Serve(); _ = ch.Close() }()
				}
			}()
		}
	}()
	return l.Addr().String()
}

func TestFetch(t *testing.T) {
	there := t.TempDir()
	for name, text := range map[string]string{"public_html/index.php": "<?php", "public_html/wp-content/a.txt": "a", "public_html/.env": "DB_NAME=x\nDB_USER=y\nDB_PASSWORD=z\n", "secret": "s"} {
		p := filepath.Join(there, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Symlink("../secret", filepath.Join(there, "public_html/out")), os.Symlink("index.php", filepath.Join(there, "public_html/in"))); err != nil {
		t.Fatal(err)
	}
	host := sftpServer(t, there)
	f := From{Kind: "sftp", Host: host, User: "deniz", Password: "test", Path: "public_html"}
	dir := t.TempDir()
	was, lost, err := Fetch(context.Background(), dir, f, 1<<20, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(was, "/public_html") || lost != 1 {
		t.Error(was, lost)
	}
	found, err := Read(dir, Options{Most: 1 << 20, Domain: "a.example", Was: was, Lost: lost}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Moved) != 1 || found.Moved[0].From != was || found.Moved[0].To != "public" {
		t.Errorf("%+v", found.Moved)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "files/home/sites/a.example/public/wp-content/a.txt")); err != nil || string(b) != "a" {
		t.Error(string(b), err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "files/home/sites/a.example/public/out")); err == nil {
		t.Error("a link that leads out came along")
	}

	f.Guard = true
	if _, _, err := Fetch(context.Background(), t.TempDir(), f, 1<<20, func(string) {}); !errors.Is(err, errGuard) {
		t.Error("a customer reached the inside:", err)
	}
	f.Guard, f.Password = false, "wrong"
	if _, _, err := Fetch(context.Background(), t.TempDir(), f, 1<<20, func(string) {}); err == nil || core.AsError(err).Msg != errLogin.Msg {
		t.Error(err)
	}
	f.Password = "test"
	if _, _, err := Fetch(context.Background(), t.TempDir(), f, 10, func(string) {}); !errors.Is(err, errTooBig) {
		t.Error("more than fits:", err)
	}
	f.Path = "nowhere"
	if _, _, err := Fetch(context.Background(), t.TempDir(), f, 10, func(string) {}); err == nil {
		t.Error("no such folder")
	}
	for _, bad := range []From{{}, {Kind: "smb", Host: "a.example", User: "x", Password: "y"}, {Kind: "ftp", Host: "a b", User: "x", Password: "y"}, {Kind: "ftp", Host: "a.example", User: "x\r\nDELE y", Password: "y"}, {Kind: "ftp", Host: "a.example", User: "x"}, {Kind: "ftp", Host: "a.example", User: "x", Password: "y", Path: "a\r\nDELE b"}} {
		if err := bad.Clean(); err == nil {
			t.Errorf("%+v", bad)
		}
	}
}
