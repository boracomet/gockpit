package bridge

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOutside(t *testing.T) {
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "52.219.170.1", "2606:4700::1111", "2a01:4f8::1", "64:ff9b::808:808", "::ffff:1.1.1.1"} {
		if !Outside(netip.MustParseAddr(s)) {
			t.Errorf("%s counts as inside", s)
		}
	}
	for _, s := range []string{"127.0.0.1", "127.9.9.9", "0.0.0.0", "0.1.2.3", "10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", "169.254.169.254", "100.64.0.1", "100.100.100.200", "192.0.0.192", "198.18.0.1", "224.0.0.1", "255.255.255.255", "240.0.0.1", "168.63.129.16",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::7f00:1", "64:ff9b::a00:1", "64:ff9b::7f00:1", "64:ff9b:1::1", "2002:a00:1::1", "2001:0:1::1", "fc00::1", "fd00:ec2::254", "fe80::1", "fe80::1%eth0", "fec0::1", "ff02::1"} {
		if Outside(netip.MustParseAddr(s)) {
			t.Errorf("%s counts as outside", s)
		}
	}
	// The own addresses of this computer, whatever they are.
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if a, ok := netip.AddrFromSlice(x.(*net.IPNet).IP); ok && Outside(a) {
			t.Errorf("the own address %s counts as outside", a)
		}
	}
}

// The door lets nobody to a service of this server, by number or by name, and says so.
func TestDoor(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var visits atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			visits.Add(1)
			_ = c.Close()
		}
	}()
	refused := make(chan bool, 10)
	file := filepath.Join(t.TempDir(), "door")
	if len(file) > 100 { // the system allows no longer names for sockets
		t.Skip("the folder for tests has too long a name")
	}
	d, err := OpenDoor(t.Context(), file, func() { refused <- true })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	t.Setenv(doorEnv, file)
	_, port, _ := net.SplitHostPort(l.Addr().String())
	for _, host := range []string{"127.0.0.1", "localhost", "[::ffff:127.0.0.1]"} {
		if c, err := connect(t.Context(), host+":"+port); err == nil {
			_ = c.Close()
			t.Errorf("%s was reached", host)
		} else if !strings.Contains(err.Error(), ErrInside.Error()) {
			t.Errorf("%s: %v", host, err)
		}
	}
	select {
	case <-refused:
	case <-time.After(5 * time.Second):
		t.Error("nobody was told")
	}
	if !d.Refused() || visits.Load() != 0 {
		t.Errorf("refused %v, visits %d", d.Refused(), visits.Load())
	}
	// Only connections, no requests in the name of somebody else.
	c, err := net.Dial("unix", file)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = io.WriteString(c, "GET http://127.0.0.1:"+port+"/ HTTP/1.1\r\nHost: x\r\n\r\n")
	if b, _ := io.ReadAll(c); !strings.HasPrefix(string(b), "HTTP/1.1 405") {
		t.Errorf("the door says %q", b)
	}
	if _, _, err := HostKey(t.Context(), l.Addr().String(), true); !errors.Is(err, ErrInside) {
		t.Errorf("the key of an address inside: %v", err)
	}
	if err := Reachable(t.Context(), "localhost"); !errors.Is(err, ErrInside) {
		t.Errorf("localhost: %v", err)
	}
}
