package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"io"
	"math/bits"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Which country an address belongs to. The list is made every day from public registries and is in the public domain
// (github.com/sapics/ip-location-db, "user-country"). It lies on the disk and is read only when somebody needs it.

const (
	landSource = "https://github.com/sapics/ip-location-db/releases/download/"
	landHead   = "LANDS1\n"
	landAge    = 14 * 24 * time.Hour
)

var landFile = brand.Opt + "/countries/list"

// lands are records of where a range begins and whose it is, "\0\0" for nobody. IPv4: 4+2 bytes, IPv6: the first 48 bits
// and 2 bytes, because nobody gets less than a /48 or cares who does.
type lands struct{ v4, v6 []byte }

const (
	rec4 = 6
	rec6 = 8
)

// parseLands refuses a list with less than so many lines for IPv4, half of them for IPv6 and countries.
func parseLands(v4, v6 io.Reader, least, countries int) (*lands, error) {
	l := &lands{}
	n4, n6 := 0, 0
	codes := map[string]bool{}
	read := func(r io.Reader, n *int, take func(from, to netip.Addr, code string) error) error {
		c := csv.NewReader(bufio.NewReaderSize(r, 1<<16))
		c.FieldsPerRecord, c.ReuseRecord = 3, true
		for {
			f, err := c.Read()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			from, err := netip.ParseAddr(f[0])
			if err != nil {
				return err
			}
			to, err := netip.ParseAddr(f[1])
			if err != nil {
				return err
			}
			if len(f[2]) != 2 || f[2][0] < 'A' || f[2][0] > 'Z' || f[2][1] < 'A' || f[2][1] > 'Z' || to.Less(from) || from.Is4() != to.Is4() {
				return errors.New("the list of countries has a strange line")
			}
			codes[f[2]] = true
			*n++
			if err := take(from, to, f[2]); err != nil {
				return err
			}
		}
	}
	// add puts [from, to) behind what is there. Neighbours of one country become one range.
	add := func(all *[]byte, last *uint64, size int, from, to uint64, code string) error {
		put := func(at uint64, code string) {
			b := *all
			if n := len(b); n >= size && string(b[n-2:]) == code {
				return
			}
			var x [8]byte
			binary.BigEndian.PutUint64(x[:], at)
			*all = append(append(b, x[8-(size-2):]...), code...)
		}
		if from < *last {
			return errors.New("the list of countries is not in order")
		}
		if from > *last {
			put(*last, "\x00\x00")
		}
		put(from, code)
		*last = to
		return nil
	}
	var end4, end6 uint64
	err := read(v4, &n4, func(a, b netip.Addr, code string) error {
		if !a.Is4() {
			return errors.New("not an IPv4 address")
		}
		x, y := a.As4(), b.As4()
		return add(&l.v4, &end4, rec4, uint64(binary.BigEndian.Uint32(x[:])), uint64(binary.BigEndian.Uint32(y[:]))+1, code)
	})
	if err != nil {
		return nil, err
	}
	// The first address of a /48 decides about all of it.
	up := func(a netip.Addr, next bool) uint64 {
		x := a.As16()
		n := binary.BigEndian.Uint64(x[:8]) >> 16
		if next || x[6] != 0 || x[7] != 0 || binary.BigEndian.Uint64(x[8:]) != 0 {
			n++
		}
		return n
	}
	err = read(v6, &n6, func(a, b netip.Addr, code string) error {
		if !a.Is6() {
			return errors.New("not an IPv6 address")
		}
		if from, to := max(up(a, false), end6), up(b, true); from < to {
			return add(&l.v6, &end6, rec6, from, to, code)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if end4 < 1<<32 {
		_ = add(&l.v4, &end4, rec4, end4, end4, "\x00\x00")
	}
	if end6 < 1<<48 {
		_ = add(&l.v6, &end6, rec6, end6, end6, "\x00\x00")
	}
	if n4 < least || n6 < least/2 || len(codes) < countries {
		return nil, errors.New("the list of countries is not complete")
	}
	return l, nil
}

func (l *lands) bytes() []byte {
	out := make([]byte, 0, len(landHead)+4+len(l.v4)+len(l.v6))
	out = append(out, landHead...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(l.v4)))
	return append(append(out, l.v4...), l.v6...)
}

func readLands() (*lands, error) {
	b, err := os.ReadFile(landFile)
	if err != nil {
		return nil, err
	}
	rest, ok := bytes.CutPrefix(b, []byte(landHead))
	if !ok || len(rest) < 4 {
		return nil, errors.New("the list of countries is damaged")
	}
	n := int(binary.BigEndian.Uint32(rest))
	if rest = rest[4:]; n > len(rest) || n%rec4 != 0 || (len(rest)-n)%rec6 != 0 {
		return nil, errors.New("the list of countries is damaged")
	}
	return &lands{v4: rest[:n], v6: rest[n:]}, nil
}

func number(b []byte) (n uint64) {
	for _, c := range b {
		n = n<<8 | uint64(c)
	}
	return n
}

// of is the country of an address, "" when nobody knows it.
func (l *lands) of(a netip.Addr) string {
	a = a.Unmap()
	if atHome(a) {
		return core.AtHome
	}
	all, size, key := l.v4, rec4, uint64(0)
	if a.Is4() {
		x := a.As4()
		key = number(x[:])
	} else {
		x := a.As16()
		all, size, key = l.v6, rec6, number(x[:6])
	}
	i := sort.Search(len(all)/size, func(i int) bool { return number(all[i*size:i*size+size-2]) > key }) - 1
	if i < 0 || all[i*size+size-1] == 0 {
		return ""
	}
	return string(all[i*size+size-2 : i*size+size])
}

// nets calls each for every network of these countries, in order.
func (l *lands) nets(codes map[string]bool, each func(p netip.Prefix, code string)) {
	walk := func(all []byte, size, width int, prefix func(at uint64, len int) netip.Prefix) {
		for i := 0; i < len(all); i += size {
			code := string(all[i+size-2 : i+size])
			if !codes[code] {
				continue
			}
			at, end := number(all[i:i+size-2]), uint64(1)<<width
			if i+size < len(all) {
				end = number(all[i+size : i+2*size-2])
			}
			for at < end {
				free := width
				if at != 0 {
					free = min(bits.TrailingZeros64(at), width)
				}
				free = min(free, bits.Len64(end-at)-1)
				each(prefix(at, width-free), code)
				at += 1 << free
			}
		}
	}
	walk(l.v4, rec4, 32, func(at uint64, n int) netip.Prefix {
		var x [4]byte
		binary.BigEndian.PutUint32(x[:], uint32(at))
		return netip.PrefixFrom(netip.AddrFrom4(x), n)
	})
	walk(l.v6, rec6, 48, func(at uint64, n int) netip.Prefix {
		var x [16]byte
		binary.BigEndian.PutUint64(x[:8], at<<16)
		return netip.PrefixFrom(netip.AddrFrom16(x), n)
	})
}

// home are networks that never come from outside.
var homeNets = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("fe80::/10"),
}

func atHome(a netip.Addr) bool {
	for _, p := range ownNets() {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ownNets are the private networks and the addresses of this machine: WordPress for one calls itself by its own name.
func ownNets() []netip.Prefix {
	out := append([]netip.Prefix{}, homeNets...)
	for _, a := range ownAddresses() {
		if !privateAddress(a) {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out
}

func privateAddress(a netip.Addr) bool {
	for _, p := range homeNets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func landsAge() time.Duration {
	st, err := os.Stat(landFile)
	if err != nil {
		return 1 << 62
	}
	return time.Since(st.ModTime())
}

// fetchLands gets a new list. The old one stays when anything about the new one is wrong.
func (e *Engine) fetchLands(ctx context.Context) error {
	defer debug.FreeOSMemory()
	dir := filepath.Dir(landFile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var parts [2]*os.File
	for i, name := range []string{"user-country-ipv4.csv", "user-country-ipv6.csv"} {
		to := filepath.Join(dir, name)
		defer os.Remove(to)
		if err := fetchChecked(ctx, landSource+"latest/"+name, landSource+"checksum/"+name+".sha256", name, to, 0o600); err != nil {
			return err
		}
		f, err := os.Open(to)
		if err != nil {
			return err
		}
		defer f.Close()
		parts[i] = f
	}
	l, err := parseLands(parts[0], parts[1], 100_000, 200)
	if err != nil {
		return (&core.Error{Status: 502, Code: "lands", Msg: core.T("The list of countries could not be read. Try again tomorrow.", "Ülke listesi okunamadı. Yarın yeniden deneyin.")}).With(err)
	}
	if _, err = write(landFile, string(l.bytes()), 0o644); err == nil {
		now := time.Now()
		err = os.Chtimes(landFile, now, now)
	}
	return err
}

// freshLands gets a new list now and then, as long as a site asks for countries.
func (e *Engine) freshLands(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
		if codes, err := landsUsed(nil); err == nil && len(codes) > 0 && landsAge() > landAge && e.fetchLands(ctx) == nil {
			_ = e.landsAgain(ctx)
		}
	}
}
