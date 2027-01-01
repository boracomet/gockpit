package engine

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/wire"
)

// Socket is where the panel on the same machine finds the engine.
var Socket = filepath.Join(brand.Run, "engine.sock")

// RemoteConfig says which panel may use this engine over the network.
type RemoteConfig struct {
	Listen string `json:"listen"` // :8444
	Panel  string `json:"panel"`  // the fingerprint of its certificate
}

var remoteFile = filepath.Join(brand.Etc, "remote.json")

// Serve runs the engine until ctx ends.
func Serve(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("the engine has to run as root")
	}
	e := New()
	gid := 0
	if g, err := user.LookupGroup(brand.Bin); err == nil {
		gid, _ = strconv.Atoi(g.Gid)
	}
	if err := errors.Join(os.MkdirAll(brand.Run, 0o755), os.MkdirAll(brand.Etc, 0o755)); err != nil {
		return err
	}
	if err := endApps(ctx); err != nil {
		slog.Error("work on programs from before goes on", "err", err)
	}
	_ = os.Remove(Socket)
	old := unix.Umask(0o117)
	l, err := net.Listen("unix", Socket)
	unix.Umask(old)
	if err != nil {
		return err
	}
	if err := os.Chown(Socket, 0, gid); err != nil {
		return err
	}
	sweepTerms(ctx)
	sweepWork(ctx)
	e.raiseDoor(ctx)
	go e.Refresh(ctx)
	go e.refreshMail(ctx)
	go e.keepCube(ctx)
	go e.keepMail(ctx)
	go e.Count(ctx)
	go e.Watch(ctx)
	go e.Follow(ctx)
	go e.Pictures(ctx)
	go e.Schedule(ctx)
	go e.Guard(ctx)
	go e.freshLists(ctx)
	go e.ownNights(ctx)
	go e.scanEvery(ctx)
	go e.keepNets(ctx)
	go e.freshLands(ctx)
	go e.ownNews(ctx)
	visited := make(chan struct{})
	go func() { e.watchVisits(ctx); close(visited) }()
	go e.Sweep(ctx)
	errs := make(chan error, 2)
	servers := []*http.Server{{Handler: e.Handler(), ReadHeaderTimeout: 10 * time.Second}}
	go func() { errs <- servers[0].Serve(peers{l}) }()
	if raw, err := os.ReadFile(remoteFile); err == nil {
		var c RemoteConfig
		if err := json.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("%s: %w", remoteFile, err)
		}
		cert, err := wire.Certificate(brand.Etc+"/engine.crt", brand.Etc+"/engine.key", []string{brand.Bin + "-engine"}, 20)
		if err != nil {
			return err
		}
		conf := wire.Pinned(c.Panel, nil)
		conf.Certificates, conf.ClientAuth = []tls.Certificate{cert}, tls.RequireAnyClientCert
		tl, err := tls.Listen("tcp", c.Listen, conf)
		if err != nil {
			return err
		}
		s := &http.Server{Handler: e.Handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug)}
		servers = append(servers, s)
		go func() { errs <- s.Serve(tl) }()
		slog.Info("engine listens for its panel", "at", c.Listen)
	}
	slog.Info("engine ready", "socket", Socket, "version", brand.Version)
	select {
	case err = <-errs:
	case <-ctx.Done():
		err = nil
	}
	e.terms.end()
	for _, s := range servers {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = s.Shutdown(stop)
		cancel()
	}
	if ctx.Err() != nil {
		<-visited
	}
	return err
}

// peers lets in only root and the user of the panel, whatever the rights of the socket say.
type peers struct{ net.Listener }

func (p peers) Accept() (net.Conn, error) {
	for {
		c, err := p.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if uid, err := PeerUID(c); err == nil && (uid == 0 || uid == panelUID()) {
			return c, nil
		}
		_ = c.Close()
	}
}

func panelUID() int {
	if u, err := user.Lookup(brand.Bin); err == nil {
		n, err := strconv.Atoi(u.Uid)
		if err == nil {
			return n
		}
	}
	return 0
}

// PeerUID asks the kernel who is on the other end of a socket.
func PeerUID(c net.Conn) (uid int, err error) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) { cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return int(cred.Uid), nil
}

// Join tells a panel about this machine and lets only that panel in.
func Join(ctx context.Context, panel, token, pin, address string, port int) error {
	if err := os.MkdirAll(brand.Etc, 0o755); err != nil { // a new server has no folder of ours yet
		return err
	}
	cert, err := wire.Certificate(brand.Etc+"/engine.crt", brand.Etc+"/engine.key", []string{brand.Bin + "-engine"}, 20)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	answer, err := wire.Join(ctx, panel, pin, wire.JoinRequest{Token: token, Pin: wire.Pin(cert.Certificate[0]), Address: address, Port: port, Hostname: host})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(RemoteConfig{Listen: ":" + strconv.Itoa(port), Panel: answer.Panel})
	if err != nil {
		return err
	}
	_, err = write(remoteFile, string(raw), 0o600)
	return err
}
