package bridge

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Addresses that customers typed. The program that goes there runs without a network of its own; the only way out is a
// door that the engine holds open for it, and the door looks at the address a connection really goes to. So a name that
// answers with an address inside, today or only the second time, and a redirect that leads inside, end here too.

// ErrInside is what the door says. The word travels through other programs, so it has to stay one word.
var ErrInside = errors.New("address-lies-inside")

// ErrNoRoom is what the closed room says when it has a network after all.
var ErrNoRoom = errors.New("no-closed-room")

var inside = func() (all []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/3",
		"168.63.129.16/32",                                                                      // the inside of Azure under a public number
		"::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16", "fc00::/7", "fe80::/9", "ff00::/8", // also the ways to write an IPv4 address in IPv6
	} {
		all = append(all, netip.MustParsePrefix(s))
	}
	return all
}()

// nat64 is how servers without IPv4 reach the others. The last four bytes say where it really goes.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// Outside says whether an address lies on the open internet, away from this server and its network.
func Outside(a netip.Addr) bool {
	if a = a.Unmap().WithZone(""); nat64.Contains(a) {
		b := a.As16()
		a = netip.AddrFrom4([4]byte(b[12:]))
	}
	if !a.IsGlobalUnicast() {
		return false
	}
	for _, p := range inside {
		if p.Contains(a) {
			return false
		}
	}
	own, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, x := range own {
		if n, ok := x.(*net.IPNet); ok {
			if b, ok := netip.AddrFromSlice(n.IP); ok && b.Unmap() == a {
				return false
			}
		}
	}
	return true
}

func onlyOutside(_, address string, _ syscall.RawConn) error {
	if a, err := netip.ParseAddrPort(address); err != nil || !Outside(a.Addr()) {
		return ErrInside
	}
	return nil
}

// Dialer connects to other servers. guard allows only those on the open internet.
func Dialer(guard bool) *net.Dialer {
	d := &net.Dialer{Timeout: 15 * time.Second}
	if guard {
		d.Control = onlyOutside
	}
	return d
}

// Reachable looks at a name before anything is started, so that the answer comes at once and in plain words. It proves
// nothing: the door looks again.
func Reachable(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	all, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return err
	}
	for _, a := range all {
		if Outside(a) {
			return nil
		}
	}
	return ErrInside
}

// Door is the way out for one run.
type Door struct {
	l       net.Listener
	refused atomic.Bool
	stop    context.CancelFunc
	seats   chan struct{}
}

// OpenDoor listens at a file. refused is called once when somebody wants to go inside.
func OpenDoor(ctx context.Context, file string, refused func()) (*Door, error) {
	l, err := net.Listen("unix", file)
	if err != nil {
		return nil, err
	}
	// The folder it lies in is closed for everybody. The program may run as somebody else than root.
	if err := os.Chmod(file, 0o666); err != nil {
		_ = l.Close()
		return nil, err
	}
	ctx, stop := context.WithCancel(ctx)
	d := &Door{l: l, stop: stop, seats: make(chan struct{}, 64)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			select {
			case d.seats <- struct{}{}:
				go func() {
					defer func() { <-d.seats }()
					if d.pass(ctx, c) == ErrInside && !d.refused.Swap(true) {
						refused()
					}
				}()
			default:
				_ = c.Close()
			}
		}
	}()
	return d, nil
}

func (d *Door) Refused() bool { return d.refused.Load() }

func (d *Door) Close() {
	d.stop()
	_ = d.l.Close()
}

func (d *Door) pass(ctx context.Context, c net.Conn) error {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	in := bufio.NewReaderSize(c, 4096)
	req, err := http.ReadRequest(in)
	if err != nil {
		return err
	}
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(c, "HTTP/1.1 405 only-connect\r\nContent-Length: 0\r\n\r\n")
		return errors.New("not a connect")
	}
	// A name can have several addresses. When none outside answers, one inside among them counts.
	var led atomic.Bool
	to := Dialer(true)
	to.Control = func(network, address string, c syscall.RawConn) error {
		err := onlyOutside(network, address, c)
		if err != nil {
			led.Store(true)
		}
		return err
	}
	out, err := to.DialContext(ctx, "tcp", req.Host)
	if err != nil && led.Load() {
		fmt.Fprintf(c, "HTTP/1.1 403 %s\r\nContent-Length: 0\r\n\r\n", ErrInside)
		return ErrInside
	}
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 connection refused\r\nContent-Length: 0\r\n\r\n")
		return err
	}
	defer out.Close()
	_ = c.SetDeadline(time.Time{})
	if _, err := io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n"); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _, _ = c.Close(), out.Close() })
	defer stop()
	both(c, in, out)
	return nil
}

// both copies in both directions until both ends are done.
func both(a net.Conn, fromA io.Reader, b net.Conn) {
	var wg sync.WaitGroup
	copy := func(to net.Conn, from io.Reader) {
		_, err := io.Copy(to, from)
		if half, ok := to.(interface{ CloseWrite() error }); ok && err == nil {
			_ = half.CloseWrite()
		} else {
			_, _ = a.Close(), b.Close()
		}
	}
	wg.Go(func() { copy(b, fromA) })
	wg.Go(func() { copy(a, b) })
	wg.Wait()
}

// The other side of the door, inside the closed room.

const doorEnv = "BRIDGE_DOOR"

// connect reaches a server, through the door if there is one.
func connect(ctx context.Context, address string) (net.Conn, error) {
	door := os.Getenv(doorEnv)
	if door == "" {
		return Dialer(false).DialContext(ctx, "tcp", address)
	}
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", door)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", address, address); err != nil {
		_ = c.Close()
		return nil, err
	}
	// Byte by byte, because the server may already be talking behind the empty line.
	head := make([]byte, 0, 256)
	for one := make([]byte, 1); len(head) < 1024; {
		if _, err := io.ReadFull(c, one); err != nil {
			_ = c.Close()
			return nil, err
		}
		if head = append(head, one[0]); len(head) >= 4 && string(head[len(head)-4:]) == "\r\n\r\n" {
			break
		}
	}
	if len(head) < 12 || string(head[9:12]) != "200" {
		_ = c.Close()
		return nil, errors.New(string(head[min(9, len(head)):max(9, len(head)-4)]))
	}
	return c, c.SetDeadline(time.Time{})
}

// room starts the backup program in a place without a network. Where it wants to go over HTTPS, it asks a proxy that
// listens here and passes everything on to the door.
func room(args []string) error {
	door := os.Getenv(doorEnv)
	if len(args) == 0 || door == "" {
		return errors.New("nothing to run")
	}
	// The system may refuse to make a network of its own and only write that into its log.
	all, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, i := range all {
		if i.Flags&net.FlagLoopback == 0 && i.Flags&net.FlagUp != 0 {
			return ErrNoRoom
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				out, err := net.Dial("unix", door)
				if err != nil {
					return
				}
				defer out.Close()
				both(c, c, out)
			}()
		}
	}()
	x := exec.Command(args[0], args[1:]...)
	x.Stdin, x.Stdout, x.Stderr = os.Stdin, os.Stdout, os.Stderr
	x.Env = append(os.Environ(), "HTTPS_PROXY=http://"+l.Addr().String(), "NO_PROXY=")
	err = x.Run()
	var code *exec.ExitError
	if errors.As(err, &code) && code.ExitCode() > 0 {
		os.Exit(code.ExitCode()) // the number says what went wrong
	}
	return err
}
