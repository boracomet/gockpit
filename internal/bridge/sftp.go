// Package bridge lets the backup program reach places it does not know itself. It runs as a small program of its own
// that speaks over standard input and output: SFTP with a password, and WebDAV.
package bridge

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/boracomet/gockpit/internal/core"
)

// Run is the program. What it needs to know comes from its environment, which nobody else can read. Behind the first word
// restic adds the name of the collection; only a room looks at what follows.
func Run(args []string) error {
	switch strings.Join(args[:min(1, len(args))], "") {
	case "sftp":
		return sftp(os.Stdin, os.Stdout)
	case "webdav":
		return runDAV(os.Stdin, os.Stdout)
	case "room":
		return room(args[1:])
	}
	return errors.New("unknown bridge")
}

// Address checks a name or an address with or without a port: "backup.example.com" becomes "backup.example.com:22".
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	bad := core.Bad("host", core.T("Write a server such as backup.example.com or backup.example.com:2222.", "backup.example.com ya da backup.example.com:2222 gibi bir sunucu yazın."))
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = strings.Trim(s, "[]"), "22"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", bad
	}
	if _, err := netip.ParseAddr(host); err != nil && host != "localhost" {
		if host, err = core.Domain("host", host); err != nil {
			return "", bad
		}
	}
	return net.JoinHostPort(host, port), nil
}

var errHostKey = errors.New("the host key is not the one we know")

// HostKey asks an SSH server for its key, the way the first visit with ssh does. guard: the address comes from a customer.
func HostKey(ctx context.Context, address string, guard bool) (key, print string, err error) {
	c, err := Dialer(guard).DialContext(ctx, "tcp", address)
	if err != nil {
		return "", "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	seen := errors.New("seen")
	_, _, _, err = ssh.NewClientConn(c, address, &ssh.ClientConfig{User: "backup", HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		key, print = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))), ssh.FingerprintSHA256(k)
		return seen
	}})
	if key == "" {
		return "", "", err
	}
	return key, print, nil
}

func dial(address, user, password, key, hostKey string) (*ssh.Client, error) {
	return Login(context.Background(), connect, address, user, password, key, hostKey)
}

// Login signs in to an SSH server that has to show the key we know. to makes the connection.
func Login(ctx context.Context, to func(context.Context, string) (net.Conn, error), address, user, password, key, hostKey string) (*ssh.Client, error) {
	want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(hostKey))
	if err != nil {
		return nil, fmt.Errorf("no host key: %w", err)
	}
	c := &ssh.ClientConfig{User: user, Timeout: 20 * time.Second, HostKeyAlgorithms: algorithms(want.Type()), HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		if string(k.Marshal()) != string(want.Marshal()) {
			return errHostKey
		}
		return nil
	}}
	if key != "" {
		s, err := ssh.ParsePrivateKey([]byte(key))
		var locked *ssh.PassphraseMissingError
		if errors.As(err, &locked) {
			s, err = ssh.ParsePrivateKeyWithPassphrase([]byte(key), []byte(password))
		}
		if err != nil {
			return nil, err
		}
		c.Auth = append(c.Auth, ssh.PublicKeys(s))
	}
	if password != "" {
		c.Auth = append(c.Auth, ssh.Password(password), ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = password
			}
			return answers, nil
		}))
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	line, err := to(ctx, address)
	if err != nil {
		return nil, err
	}
	_ = line.SetDeadline(time.Now().Add(30 * time.Second)) // a server that says nothing
	conn, chans, reqs, err := ssh.NewClientConn(line, address, c)
	if err != nil {
		_ = line.Close()
		return nil, err
	}
	return ssh.NewClient(conn, chans, reqs), line.SetDeadline(time.Time{})
}

// algorithms asks for the kind of key we know, because a server usually has several.
func algorithms(kind string) []string {
	if kind == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{kind}
}

func sftp(in io.Reader, out io.Writer) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("BRIDGE_KEY"))
	if err != nil {
		return err
	}
	c, err := dial(os.Getenv("BRIDGE_HOST"), os.Getenv("BRIDGE_USER"), os.Getenv("BRIDGE_PASSWORD"), string(key), os.Getenv("BRIDGE_HOST_KEY"))
	if err != nil {
		return err
	}
	defer c.Close()
	s, err := c.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	to, err := s.StdinPipe()
	if err != nil {
		return err
	}
	from, err := s.StdoutPipe()
	if err != nil {
		return err
	}
	if err := s.RequestSubsystem("sftp"); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(to, in)
		_ = to.Close()
	}()
	go func() { // a line that is dead without a word would hold everything up
		for range time.Tick(30 * time.Second) {
			answer := make(chan error, 1)
			go func() { _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); answer <- err }()
			select {
			case err := <-answer:
				if err != nil {
					return
				}
			case <-time.After(60 * time.Second):
				_ = c.Close()
				return
			}
		}
	}()
	_, err = io.Copy(out, from)
	return err
}
