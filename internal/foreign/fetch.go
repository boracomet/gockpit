package foreign

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
)

// From is another server whose files are fetched. Whoever answers there is a stranger: names, sizes and links count for
// nothing until they were looked at.
type From struct {
	Kind     string `json:"kind"` // sftp, ftps or ftp
	Host     string `json:"host"`
	User     string `json:"user"`
	Password string `json:"password"`
	Key      string `json:"key"`
	Path     string `json:"path"`
	Guard    bool   `json:"guard"` // only servers on the open internet
}

// Clean checks what a person typed.
func (f *From) Clean() (err error) {
	def := "21"
	switch f.Kind {
	case "sftp":
		def = "22"
	case "ftp", "ftps":
		f.Key = ""
	default:
		return core.Bad("kind", core.T("Choose SFTP or FTP.", "SFTP ya da FTP seçin."))
	}
	f.Host = strings.TrimSpace(f.Host)
	if _, _, err := net.SplitHostPort(f.Host); err != nil {
		f.Host = net.JoinHostPort(strings.Trim(f.Host, "[]"), def)
	}
	if f.Host, err = bridge.Address(f.Host); err != nil {
		return err
	}
	if f.User = strings.TrimSpace(f.User); f.User == "" || len(f.User) > 200 || strings.ContainsAny(f.User+f.Password, "\r\n\x00") {
		return core.Bad("user", core.T("Write the user name you sign in with there.", "Oradaki kullanıcı adınızı yazın."))
	}
	if f.Password == "" && f.Key == "" {
		return core.Bad("password", core.T("Write the password you sign in with there.", "Oradaki parolanızı yazın."))
	}
	if f.Path = path.Clean(strings.TrimSpace(f.Path)); strings.ContainsAny(f.Path, "\r\n\x00") || len(f.Path) > 1000 {
		return core.Bad("path", core.T("Write the folder of the website, such as public_html.", "Sitenin klasörünü yazın, örneğin public_html."))
	}
	return nil
}

type item struct {
	name string // below the folder
	kind fs.FileMode
	at   time.Time
	mode fs.FileMode
	link string
}

type remote interface {
	list(dir string) ([]item, error)
	read(name string, f func(io.Reader) error) error
	link(name string) string
	Close() error
}

var (
	errLogin = core.Bad("password", core.T("The server does not accept this user name and password.", "Sunucu bu kullanıcı adını ve parolayı kabul etmiyor."))
	errAway  = core.Bad("host", core.T("This server does not answer. Check its address and the way to reach it.", "Bu sunucu yanıt vermiyor. Adresini ve bağlantı türünü kontrol edin."))
	errGuard = core.Bad("host", core.T("Write the address of a server on the internet.", "İnternetteki bir sunucunun adresini yazın."))
)

type sftpRemote struct {
	line *ssh.Client
	c    *sftp.Client
}

func (r *sftpRemote) list(dir string) (out []item, err error) {
	all, err := r.c.ReadDir(dir)
	for _, i := range all {
		out = append(out, item{name: i.Name(), kind: i.Mode().Type(), mode: i.Mode(), at: i.ModTime()})
	}
	return out, err
}

func (r *sftpRemote) read(name string, f func(io.Reader) error) error {
	in, err := r.c.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(f(in), in.Close())
}

func (r *sftpRemote) link(name string) string { to, _ := r.c.ReadLink(name); return to }

func (r *sftpRemote) Close() error { return errors.Join(r.c.Close(), r.line.Close()) }

type ftpRemote struct{ c *ftp.ServerConn }

func (r *ftpRemote) list(dir string) (out []item, err error) {
	all, err := r.c.List(dir)
	for _, e := range all {
		i := item{name: e.Name, at: e.Time, mode: 0o644, link: e.Target}
		switch e.Type {
		case ftp.EntryTypeFolder:
			i.kind = fs.ModeDir
		case ftp.EntryTypeLink:
			i.kind = fs.ModeSymlink
		}
		out = append(out, i)
	}
	return out, err
}

func (r *ftpRemote) read(name string, f func(io.Reader) error) error {
	in, err := r.c.Retr(name)
	if err != nil {
		return err
	}
	return errors.Join(f(in), in.Close())
}

func (r *ftpRemote) link(string) string { return "" }

func (r *ftpRemote) Close() error { return r.c.Quit() }

// visit opens a connection. key is what the SSH server has to show.
func (f *From) visit(ctx context.Context, key string) (remote, error) {
	fault := func(err error) error {
		if errors.Is(err, bridge.ErrInside) {
			return errGuard
		}
		if s := err.Error(); strings.Contains(s, "unable to authenticate") || strings.HasPrefix(s, "530") || strings.Contains(s, "no key found") {
			return errLogin.With(err)
		}
		if ce := (*tls.CertificateVerificationError)(nil); errors.As(err, &ce) {
			return core.Bad("kind", core.T("The certificate of this server is not right for this name. Use the name of the server its owner gives you.", "Bu sunucunun sertifikası bu ada uymuyor. Sunucu sahibinin verdiği sunucu adını kullanın.")).With(err)
		}
		return errAway.With(err)
	}
	if f.Kind == "sftp" {
		line, err := bridge.Login(ctx, func(ctx context.Context, address string) (net.Conn, error) {
			return bridge.Dialer(f.Guard).DialContext(ctx, "tcp", address)
		}, f.Host, f.User, f.Password, f.Key, key)
		if err != nil {
			return nil, fault(err)
		}
		c, err := sftp.NewClient(line)
		if err != nil {
			_ = line.Close()
			return nil, fault(err)
		}
		return &sftpRemote{line, c}, nil
	}
	d := *bridge.Dialer(f.Guard)
	how := []ftp.DialOption{ftp.DialWithContext(ctx), ftp.DialWithDialer(d), ftp.DialWithForceListHidden(true)}
	if f.Kind == "ftps" {
		host, _, _ := net.SplitHostPort(f.Host)
		how = append(how, ftp.DialWithExplicitTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(8)}))
	}
	c, err := ftp.Dial(f.Host, how...)
	if err != nil {
		return nil, fault(err)
	}
	if err := c.Login(f.User, f.Password); err != nil {
		_ = c.Quit()
		return nil, fault(err)
	}
	return &ftpRemote{c}, nil
}

const hands = 4

// Fetch copies a folder of another server to where an archive would have been unpacked. It answers with the full name
// of the folder over there, when the server tells it, and with the number of things it could not take.
func Fetch(ctx context.Context, dir string, f From, most int64, log func(string)) (was string, lost int, err error) {
	if err := f.Clean(); err != nil {
		return "", 0, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	if err := errors.Join(root.RemoveAll(raw), root.MkdirAll(raw, 0o755)); err != nil {
		return "", 0, err
	}
	to, err := root.OpenRoot(raw)
	if err != nil {
		return "", 0, err
	}
	defer to.Close()
	key := ""
	if f.Kind == "sftp" {
		var print string
		if key, print, err = bridge.HostKey(ctx, f.Host, f.Guard); errors.Is(err, bridge.ErrInside) {
			return "", 0, errGuard
		} else if err != nil {
			return "", 0, errAway.With(err)
		}
		log("› SSH " + print)
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	first, err := f.visit(ctx, key)
	if err != nil {
		return "", 0, err
	}
	all := []remote{first}
	context.AfterFunc(ctx, func() { _ = first.Close() }) // also when a server stops talking
	if s, ok := first.(*sftpRemote); ok {
		was, _ = s.c.RealPath(f.Path)
	}

	// First the list, then the files, several at a time.
	left := budget{bytes: most, entries: 1_000_000}
	var todo []item
	folders := []string{"."}
	for n := 0; n < len(folders); n++ {
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		at := folders[n]
		list, err := first.list(path.Join(f.Path, at))
		if err != nil {
			if n == 0 {
				return "", 0, core.Bad("path", core.Tf("The folder %s cannot be opened there.", "%s klasörü orada açılamıyor.", f.Path)).With(err)
			}
			left.skipped++
			continue
		}
		for _, i := range list {
			if i.name == "." || i.name == ".." {
				continue
			}
			if err := left.entry(); err != nil {
				return "", 0, err
			}
			if strings.ContainsAny(i.name, "/\x00\r\n") || i.name == "" {
				left.skipped++
				continue
			}
			name := path.Join(at, i.name)
			if strings.Count(name, "/") > 100 || len(name) > 4000 {
				left.skipped++
				continue
			}
			switch {
			case i.kind.IsDir():
				if err := to.MkdirAll(name, 0o755); err != nil {
					left.skipped++
					continue
				}
				folders = append(folders, name)
			case i.kind&fs.ModeSymlink != 0:
				if i.link == "" {
					i.link = first.link(path.Join(f.Path, name))
				}
				left.link(to, name, i.link)
			case i.kind == 0:
				i.name = name
				todo = append(todo, i)
			default:
				left.skipped++
			}
		}
	}
	if len(todo) == 0 {
		return "", 0, core.Bad("path", core.Tf("The folder %s is empty there.", "%s klasörü orada boş.", f.Path))
	}
	log("0 / " + strconv.Itoa(len(todo)))
	for len(all) < min(hands, len(todo)) {
		r, err := f.visit(ctx, key)
		if err != nil {
			break // some servers let nobody in twice
		}
		all = append(all, r)
		context.AfterFunc(ctx, func() { _ = r.Close() })
	}

	var bytes, done, skipped atomic.Int64
	bytes.Store(most)
	next := make(chan item)
	errs := make(chan error, len(all))
	for _, r := range all {
		go func() {
			var last error
			for i := range next {
				if last != nil {
					continue
				}
				// Each hand may write what is left altogether; the common number is looked at after every file and while it runs.
				one := budget{bytes: bytes.Load()}
				err := r.read(path.Join(f.Path, i.name), func(in io.Reader) error {
					return one.put(to, i.name, i.mode, i.at, &spent{in, &bytes})
				})
				skipped.Add(int64(one.skipped))
				switch {
				case errors.Is(err, errTooBig) || bytes.Load() < 0:
					last = errTooBig
					stop()
				case err != nil && ctx.Err() == nil:
					skipped.Add(1)
					log("! " + i.name)
				}
				if n := done.Add(1); n%500 == 0 {
					log(strconv.FormatInt(n, 10) + " / " + strconv.Itoa(len(todo)))
				}
			}
			errs <- last
		}()
	}
	for _, i := range todo {
		select {
		case next <- i:
		case <-ctx.Done():
		}
	}
	close(next)
	for range all {
		err = errors.Join(err, <-errs)
	}
	if err != nil {
		return "", 0, err
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if lost = int(skipped.Load()) + left.skipped; lost > len(todo)/2+10 {
		return "", 0, errAway
	}
	return was, lost, nil
}

// spent takes what is read off a number that several share.
type spent struct {
	r    io.Reader
	left *atomic.Int64
}

func (s *spent) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if s.left.Add(-int64(n)) < 0 {
		return n, errTooBig
	}
	return n, err
}
