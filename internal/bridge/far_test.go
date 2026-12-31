package bridge

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pkg/sftp"

	"github.com/boracomet/gockpit/internal/wire"
)

func look(t *testing.T, f Far) (dir, link bool, page string) {
	t.Helper()
	all, err := f.List("site")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		dir = dir || x.Name == "img" && x.Mode.IsDir()
		link = link || x.Name == "old" && x.Mode&fs.ModeSymlink != 0 && x.Target == "/etc/passwd"
	}
	r, err := f.Open("site/index.html")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	if err != nil || r.Close() != nil {
		t.Fatal(err)
	}
	if _, err := f.Open("site/missing"); err == nil {
		t.Error("a missing file opens")
	}
	return dir, link, string(raw)
}

func TestFarSFTP(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(home+"/site/img", 0o755); err != nil {
		t.Fatal(err)
	}
	page := strings.Repeat("merhaba ", 100_000) // more than one part
	if err := os.WriteFile(filepath.Join(home, "site/index.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", home+"/site/old"); err != nil {
		t.Fatal(err)
	}
	address, _ := sshd(t, func(c io.ReadWriteCloser) {
		s, err := sftp.NewServer(c, sftp.WithServerWorkingDirectory(home))
		if err == nil {
			_ = s.Serve()
		}
		_ = c.Close()
	})
	l := Login{Kind: "sftp", Host: address, User: "ali", Password: "parola", Private: true}
	f, print, err := l.Connect(t.Context())
	if err != nil || !strings.HasPrefix(print, "SHA256:") {
		t.Fatal(print, err)
	}
	defer f.Close()
	if dir, link, got := look(t, f); !dir || !link || got != page {
		t.Errorf("dir %v link %v and %d bytes", dir, link, len(got))
	}
	l.Password = "yanlis"
	if _, _, err := l.Connect(t.Context()); err == nil {
		t.Error("a wrong password goes through")
	}
	l.Private = false
	if _, _, err := l.Connect(t.Context()); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Errorf("a server in the own network may be reached: %v", err)
	}
}

// ftpd speaks just enough FTP for one client at a time. With conf it also speaks TLS, and then nothing goes in the clear.
func ftpd(t *testing.T, conf *tls.Config) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	serve := func(c net.Conn) {
		defer c.Close()
		say := func(s string) { fmt.Fprintf(c, "%s\r\n", s) }
		say("220 ready")
		safe := conf == nil
		var data net.Listener
		send := func(s string) {
			say("150 here it comes")
			if d, err := data.Accept(); err == nil {
				if conf != nil {
					d = tls.Server(d, conf)
				}
				_, _ = io.WriteString(d, s)
				_ = d.Close()
			}
			_ = data.Close()
			say("226 done")
		}
		for in := bufio.NewScanner(c); in.Scan(); {
			word, rest, _ := strings.Cut(in.Text(), " ")
			if word = strings.ToUpper(word); !safe && word != "AUTH" {
				say("530 not in the clear")
				continue
			}
			switch word {
			case "AUTH":
				say("234 go on")
				c, safe = tls.Server(c, conf), true
				in = bufio.NewScanner(c)
			case "PBSZ", "PROT":
				say("200 fine")
			case "USER":
				say("331 password")
			case "PASS":
				if rest != "parola" {
					say("530 no")
					continue
				}
				say("230 welcome")
			case "TYPE":
				say("200 fine")
			case "EPSV":
				if data, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
					return
				}
				say(fmt.Sprintf("229 Entering (|||%d|)", data.Addr().(*net.TCPAddr).Port))
			case "LIST":
				send("drwxr-xr-x 2 u g 4096 Jan 02 2025 img\r\nlrwxrwxrwx 1 u g 11 Jan 02 2025 old -> /etc/passwd\r\n-rw-r--r-- 1 u g 7 Jan 02 2025 index.html\r\n")
			case "RETR":
				if !strings.HasSuffix(rest, "index.html") {
					say("550 not there")
					continue
				}
				send("merhaba")
			case "QUIT":
				say("221 bye")
				return
			default:
				say("502 unknown")
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return l.Addr().String()
}

func TestFarFTPS(t *testing.T) {
	cert, key, err := wire.SelfSigned([]string{"files.example"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	l := Login{Kind: "ftps", Host: ftpd(t, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}), User: "ali", Password: "parola", Private: true}
	f, _, err := l.Connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if dir, link, got := look(t, f); !dir || !link || got != "merhaba" {
		t.Errorf("dir %v link %v %q", dir, link, got)
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
}

// A list that never ends must not fill the memory; a file may be as long as it likes.
func TestEndless(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		for x := make([]byte, 1<<20); ; {
			if _, err := b.Write(x); err != nil {
				return
			}
		}
	}()
	p := &patient{a, newTalk()}
	if n, err := io.Copy(io.Discard, p); !errors.Is(err, errEndless) || n > mostTalk {
		t.Errorf("%d bytes, %v", n, err)
	}
	p.talk = nil
	if n, err := io.CopyN(io.Discard, p, 2*mostTalk); err != nil {
		t.Errorf("%d bytes of a file, %v", n, err)
	}
}

func TestFarFTP(t *testing.T) {
	l := Login{Kind: "ftp", Host: ftpd(t, nil), User: "ali", Password: "parola", Private: true}
	f, _, err := l.Connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if dir, link, got := look(t, f); !dir || !link || got != "merhaba" {
		t.Errorf("dir %v link %v %q", dir, link, got)
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
	l.Password = "yanlis"
	if _, _, err := l.Connect(t.Context()); err == nil {
		t.Error("a wrong password goes through")
	}
	l.User = "ali\r\nDELE x"
	if _, _, err := l.Connect(t.Context()); err == nil {
		t.Error("a user name with a line break goes through")
	}
}
