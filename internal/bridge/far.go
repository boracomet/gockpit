package bridge

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"io/fs"
	"math"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/boracomet/gockpit/internal/core"
)

// Far is another server whose files are copied. What it answers is not to be trusted.
type Far interface {
	List(dir string) ([]FarFile, error)
	Open(name string) (io.ReadCloser, error)
	Close() error
}

type FarFile struct {
	Name   string
	Mode   fs.FileMode
	Time   time.Time
	Target string // of a link
}

// Login is how to get in.
type Login struct {
	Kind     string `json:"kind"` // sftp, ftps or ftp
	Host     string `json:"host"` // with or without a port
	User     string `json:"user"`
	Password string `json:"password"`
	Key      string `json:"key"`     // a private key, for SFTP
	Private  bool   `json:"private"` // may also be a server in the own network
}

var errPrivate = core.Bad("host", core.T("This server is in a private network. Only an administrator may copy from there.", "Bu sunucu özel bir ağda. Oradan yalnızca yönetici kopyalayabilir."))

// Connect opens a connection. print is the fingerprint of an SSH server.
func (l Login) Connect(ctx context.Context) (f Far, print string, err error) {
	port := map[string]string{"sftp": "22", "ftps": "21", "ftp": "21"}[l.Kind]
	if port == "" {
		return nil, "", core.Bad("kind", core.T("Choose SFTP or FTP.", "SFTP ya da FTP seçin."))
	}
	address := strings.TrimSpace(l.Host)
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(strings.Trim(address, "[]"), port)
	}
	if address, err = Address(address); err != nil {
		return nil, "", err
	}
	if l.User == "" || strings.ContainsAny(l.User+l.Password, "\r\n\x00") {
		return nil, "", core.Bad("user", core.T("Write the user name.", "Kullanıcı adını yazın."))
	}
	defer func() {
		if errors.Is(err, ErrInside) {
			err = errPrivate
		}
	}()
	d := Dialer(!l.Private)
	if l.Kind == "sftp" {
		return l.sftp(ctx, d, address)
	}
	host, _, _ := net.SplitHostPort(address)
	// Many hosts show a certificate of another name. Whoever listens in has to be active to read along.
	conf := &tls.Config{ServerName: host, InsecureSkipVerify: true, ClientSessionCache: tls.NewLRUClientSessionCache(8)} //nolint:gosec // see above
	x, first := &ftpFar{talk: newTalk()}, true
	o := []ftp.DialOption{ftp.DialWithContext(ctx), ftp.DialWithDialFunc(func(network, to string) (net.Conn, error) {
		raw, err := d.DialContext(ctx, network, to)
		if err != nil {
			return nil, err
		}
		c := &patient{raw, x.talk}
		if first { // the library itself turns TLS on for this one, and for no other
			first = false
			return c, nil
		}
		if x.file {
			c.talk = nil
		}
		if l.Kind == "ftps" {
			return tls.Client(c, conf), nil
		}
		return c, nil
	})}
	if l.Kind == "ftps" {
		o = append(o, ftp.DialWithExplicitTLS(conf))
	}
	if x.c, err = ftp.Dial(address, o...); err != nil {
		return nil, "", err
	}
	if err := x.c.Login(l.User, l.Password); err != nil {
		_ = x.c.Quit()
		return nil, "", errLogin.With(err)
	}
	return x, "", nil
}

var errLogin = core.Bad("password", core.T("The other server does not accept the user name or password.", "Öteki sunucu kullanıcı adını ya da parolayı kabul etmiyor."))

// talk is what a server may still say before the next question. Answers and lists stay in memory as a whole, so a server
// that never stops could fill it.
type talk struct{ left atomic.Int64 }

const mostTalk = 32 << 20

var errEndless = core.Conflict(core.T("The other server sends a list that does not end.", "Öteki sunucunun gönderdiği liste bitmiyor."))

func newTalk() *talk {
	t := &talk{}
	t.left.Store(mostTalk)
	return t
}

// patient gives up on a connection that says nothing for two minutes, and with talk on one that says too much.
type patient struct {
	net.Conn
	talk *talk
}

func (p *patient) Read(b []byte) (int, error) {
	_ = p.SetReadDeadline(time.Now().Add(2 * time.Minute))
	n, err := p.Conn.Read(b)
	if p.talk != nil && p.talk.left.Add(-int64(n)) < 0 {
		return 0, errEndless
	}
	return n, err
}

func (p *patient) Write(b []byte) (int, error) {
	_ = p.SetWriteDeadline(time.Now().Add(2 * time.Minute))
	return p.Conn.Write(b)
}

func (l Login) sftp(ctx context.Context, d *net.Dialer, address string) (Far, string, error) {
	print := ""
	conf, err := login(l.User, l.Password, l.Key, func(_ string, _ net.Addr, k ssh.PublicKey) error {
		print = ssh.FingerprintSHA256(k)
		return nil
	})
	if err != nil {
		return nil, "", core.Bad("key", core.T("This private key cannot be read.", "Bu özel anahtar okunamıyor.")).With(err)
	}
	raw, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, "", err
	}
	say := newTalk()
	c, chans, reqs, err := ssh.NewClientConn(&patient{raw, say}, address, conf)
	if err != nil {
		_ = raw.Close()
		if strings.Contains(err.Error(), "unable to authenticate") {
			err = errLogin.With(err)
		}
		return nil, print, err
	}
	conn := ssh.NewClient(c, chans, reqs)
	s, err := sftp.NewClient(conn, sftp.UseConcurrentReads(true))
	if err != nil {
		_ = conn.Close()
		return nil, print, core.Conflict(core.T("The other server lets nobody copy files over SFTP.", "Öteki sunucu SFTP ile dosya kopyalatmıyor.")).With(err)
	}
	return sftpFar{s, conn, say}, print, nil
}

type sftpFar struct {
	*sftp.Client
	conn *ssh.Client
	talk *talk
}

func (f sftpFar) List(dir string) ([]FarFile, error) {
	f.talk.left.Store(mostTalk)
	all, err := f.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]FarFile, 0, len(all))
	for _, x := range all {
		one := FarFile{Name: x.Name(), Mode: x.Mode(), Time: x.ModTime()}
		if one.Mode&fs.ModeSymlink != 0 {
			one.Target, _ = f.ReadLink(strings.TrimSuffix(dir, "/") + "/" + one.Name)
		}
		out = append(out, one)
	}
	return out, nil
}

// Open asks for many parts of a file at once, so that a long way does not make it slow.
func (f sftpFar) Open(name string) (io.ReadCloser, error) {
	f.talk.left.Store(math.MaxInt64) // a file does not stay in memory
	x, err := f.Client.Open(name)
	if err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	go func() {
		_, err := x.WriteTo(w)
		_ = x.Close()
		w.CloseWithError(err)
	}()
	return r, nil
}

func (f sftpFar) Close() error { return errors.Join(f.Client.Close(), f.conn.Close()) }

type ftpFar struct {
	c    *ftp.ServerConn
	talk *talk
	file bool // the next connection brings a file
}

func (f *ftpFar) List(dir string) ([]FarFile, error) {
	f.talk.left.Store(mostTalk)
	all, err := f.c.List(dir)
	if err != nil {
		return nil, err
	}
	out := make([]FarFile, 0, len(all))
	for _, x := range all {
		if x.Name == "." || x.Name == ".." {
			continue
		}
		one := FarFile{Name: x.Name, Mode: 0o644, Time: x.Time, Target: x.Target}
		switch x.Type {
		case ftp.EntryTypeFolder:
			one.Mode = fs.ModeDir | 0o755
		case ftp.EntryTypeLink:
			one.Mode = fs.ModeSymlink | 0o777
		}
		out = append(out, one)
	}
	return out, nil
}

func (f *ftpFar) Open(name string) (io.ReadCloser, error) {
	f.talk.left.Store(mostTalk)
	f.file = true
	defer func() { f.file = false }()
	return f.c.Retr(name)
}

func (f *ftpFar) Close() error { return f.c.Quit() }
