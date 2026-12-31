package web

import (
	"bufio"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The door of the panel: who comes in when it stands behind a VPN. Everything about it is decided in this file. The rules of
// the firewall stand in front of it and only make it narrower.

// strangers are the addresses that programs of others call, each with a secret of its own, and what the page needs that sends
// people away.
var strangers = []string{"/static/*path", "/brand/logo", "/brand/colour/:hex", "/hook/:secret", "/join", "/join/" + brand.Bin}

// door is the first thing a request meets. It marks those from outside, and sends them away when everybody needs the VPN.
func (s *Server) door(c *gin.Context) {
	ctx := c.Request.Context()
	d := s.P.Door()
	if d == core.DoorOpen || s.through(c) {
		return
	}
	c.Request = c.Request.WithContext(panel.FromOutside(ctx))
	if d == core.DoorAll && !slices.Contains(strangers, c.FullPath()) {
		s.fail(c, panel.ErrOutside)
		c.Abort()
	}
}

// toolDoor is the same for the second port, where phpMyAdmin and Adminer answer. No program of others has business there.
// Administrators from outside are found out with the first look at who is signed in, see visitor.
func (s *Server) toolDoor(c *gin.Context) {
	d := s.P.Door()
	if d == core.DoorOpen || s.through(c) {
		return
	}
	c.Request = c.Request.WithContext(panel.FromOutside(c.Request.Context()))
	if d == core.DoorAll {
		c.Abort() // first: headers goes on with whatever is left to do
		s.headers(c)
		s.toolError(c, panel.ErrOutside)
	}
}

// pass keeps administrators out who come from outside, whoever acts for one, and everybody from the pages that are only for
// administrators. u is nil as long as nobody knows who it is.
func (s *Server) pass(c *gin.Context, role string, u *panel.User) error {
	boss := isBoss(u)
	if panel.Outside(c.Request.Context()) {
		if boss || role == panel.Admin {
			return panel.ErrOutside
		}
		return nil
	}
	if boss && s.P.VPN().Holds(vpnFrom(c)) {
		s.P.Came()
	}
	return nil
}

func isBoss(u *panel.User) bool {
	return u != nil && (u.OfAdmin() || u.By != nil && u.By.OfAdmin())
}

// left says whether the door closed behind somebody whose request is still open, such as a terminal.
func (s *Server) left(c *gin.Context, u *panel.User) bool {
	d := s.P.Door()
	return d != core.DoorOpen && (d == core.DoorAll || isBoss(u)) && !s.through(c)
}

// vpnFrom is where a request comes from, nothing for the command line. Only the connection itself counts: what a request says
// about its way here, such as X-Forwarded-For, can be made up.
func vpnFrom(c *gin.Context) netip.Addr {
	if c.Request.Context().Value(rootKey{}) != nil {
		return netip.Addr{}
	}
	at, _ := netip.ParseAddrPort(c.Request.RemoteAddr)
	return at.Addr().Unmap().WithZone("")
}

// through says whether a request came over the VPN, or from root on this computer. Programs of customers run on this
// computer too, and could use any of its addresses.
func (s *Server) through(c *gin.Context) bool {
	if c.Request.Context().Value(rootKey{}) != nil {
		return true
	}
	at, err := netip.ParseAddrPort(c.Request.RemoteAddr)
	if err != nil {
		return false
	}
	a := at.Addr().Unmap().WithZone("")
	if a.IsLoopback() || ownAddress(a) {
		to, ok := c.Request.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		return ok && byRoot(netip.AddrPortFrom(a, at.Port()), to.AddrPort())
	}
	return s.P.VPN().Holds(a)
}

func ownAddress(a netip.Addr) bool {
	all, err := net.InterfaceAddrs()
	return err != nil || slices.ContainsFunc(all, func(x net.Addr) bool {
		p, err := netip.ParsePrefix(x.String())
		return err == nil && p.Addr().Unmap() == a
	})
}

// byRoot asks the kernel whose connection this is.
func byRoot(from, to netip.AddrPort) bool {
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(table)
		if err != nil {
			continue
		}
		owner := ""
		for l := bufio.NewScanner(f); owner == "" && l.Scan(); {
			owner = ownerIn(l.Text(), from, to)
		}
		_ = f.Close()
		if owner != "" {
			return owner == "0"
		}
	}
	return false
}

// ownerIn reads one line of the kernel's list: number, own address, other address, state, …, user, …, inode. A connection
// that its program has closed already belongs to nobody, and the kernel shows that as root.
func ownerIn(line string, from, to netip.AddrPort) string {
	f := strings.Fields(line)
	if len(f) < 10 || f[3] != "01" || f[9] == "0" || kernelAddr(f[1]) != from || kernelAddr(f[2]) != netip.AddrPortFrom(to.Addr().Unmap(), to.Port()) {
		return ""
	}
	return f[7]
}

// kernelAddr reads 0100007F:20FB. Every four bytes stand backwards.
func kernelAddr(s string) (out netip.AddrPort) {
	host, port, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	n, bad := strconv.ParseUint(port, 16, 16)
	if err != nil || bad != nil || len(b)%4 != 0 {
		return out
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	a, ok := netip.AddrFromSlice(b)
	if !ok {
		return out
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(n))
}

// outer is the address for programs that call the panel from outside. Whoever looks at it over the VPN sees another one.
func (s *Server) outer(c *gin.Context) string {
	at := s.address(c)
	host, _, err := net.SplitHostPort(at)
	if err != nil {
		host = at
	}
	if v := s.P.VPN(); host != "" && (host == v.Here || host == v.FaceAt) {
		return s.P.Home(c.Request.Context())
	}
	return at
}
