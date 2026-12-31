package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/peek"
)

// Traffic is what the visitors of a site got on one day.
type Traffic struct {
	Site  int64  `json:"site"`
	Day   string `json:"day"`
	Hits  int64  `json:"hits"`
	Bytes int64  `json:"bytes"`
}

// counted is how far the log of a site is read. It lies beside the log, so both go together.
type counted struct {
	At   int64               `json:"at"`   // bytes of access.log that are counted
	Size int                 `json:"size"` // how many bytes Mark is about
	Mark uint64              `json:"mark"` // the beginning of the log. Another one means that the log was turned
	Days map[string][2]int64 `json:"days"` // requests and bytes
}

const (
	countedFile = "traffic.json"
	keepTraffic = 40 // days
)

var countLock sync.Mutex

// traffic counts what is new in the logs and tells the days from since on.
func traffic(ctx context.Context, since string) ([]Traffic, error) {
	countLock.Lock()
	defer countLock.Unlock()
	sites, err := loadAll[core.Site]("sites")
	if err != nil {
		return nil, err
	}
	out := []Traffic{}
	var bad error
	for _, s := range sites {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, err := count(siteLog(s.ID))
		if err != nil {
			bad = errors.Join(bad, err)
			continue
		}
		for day, n := range c.Days {
			if day >= since {
				out = append(out, Traffic{s.ID, day, n[0], n[1]})
			}
		}
	}
	return out, bad
}

// count reads on in the log of a site where it stopped the last time.
func count(dir string) (*counted, error) {
	c := &counted{}
	if raw, err := os.ReadFile(filepath.Join(dir, countedFile)); err == nil {
		_ = json.Unmarshal(raw, c) // a broken file begins again
	}
	if c.Days == nil {
		c.Days = map[string][2]int64{}
	}
	f, err := os.Open(filepath.Join(dir, "access.log"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil // nobody was here yet
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	before := c.At
	if info.Size() < c.At || !c.same(f) {
		// The log was turned. What came after the last look stands at the end of the one before, which is not packed yet.
		if old, err := os.Open(filepath.Join(dir, "access.log.1")); err == nil {
			if c.same(old) {
				err = c.read(old)
			}
			old.Close()
			if err != nil {
				return nil, err
			}
		}
		c.At, c.Size, before = 0, 0, -1
	}
	if err := c.read(f); err != nil {
		return nil, err
	}
	if c.At == before {
		return c, nil
	}
	first := time.Now().AddDate(0, 0, -keepTraffic).Format(time.DateOnly)
	for day := range c.Days {
		if day < first {
			delete(c.Days, day)
		}
	}
	c.Size = int(min(c.At, 256))
	if c.Mark, err = mark(f, c.Size); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	_, err = write(filepath.Join(dir, countedFile), string(raw), 0o600)
	return c, err
}

// same says whether f begins as the log did that was read the last time.
func (c *counted) same(f *os.File) bool {
	m, err := mark(f, c.Size)
	return err == nil && (c.Size == 0 || m == c.Mark)
}

func mark(f *os.File, n int) (uint64, error) {
	b := make([]byte, n)
	if _, err := f.ReadAt(b, 0); err != nil {
		return 0, err
	}
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64(), nil
}

// read counts all whole lines after At.
func (c *counted) read(f *os.File) error {
	if _, err := f.Seek(c.At, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 64<<10)
	var first []byte // the beginning of a line that is longer than the buffer
	long := int64(0)
	mine := sync.OnceValue(func() []net.Addr { a, _ := net.InterfaceAddrs(); return a })
	for {
		l, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if long == 0 {
				first = append(first[:0], l...)
			}
			long += int64(len(l))
			continue
		}
		if err == io.EOF {
			return nil // the web server is still writing this line
		}
		if err != nil {
			return err
		}
		c.At += long + int64(len(l))
		if long > 0 {
			l, long = first, 0
		}
		if v, ok := visitOf(l); ok && !ownLook(&v, mine) {
			n := c.Days[v.day]
			c.Days[v.day] = [2]int64{n[0] + 1, n[1] + v.bytes}
		}
	}
}

// ownLook says whether the panel itself looked at the site. Anybody can use its name, so the address has to be one of this server.
func ownLook(v *visit, mine func() []net.Addr) bool {
	if string(v.agent) != peek.Agent {
		return false
	}
	ip, err := netip.ParseAddr(v.ip)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || slices.ContainsFunc(mine(), func(a net.Addr) bool {
		n, err := netip.ParsePrefix(a.String())
		return err == nil && n.Addr().Unmap() == ip
	})
}

// visit is one line of an access log. The parts point into the line.
type visit struct {
	ip, day              string
	request, from, agent []byte
	status               string
	bytes                int64
}

// visitOf reads a line of an access log. Visitors choose the name, the request, the referer and the agent in it, but all web
// servers write \" or \x22 for a quote in them, so a quote without a \ always ends the part and nobody can put in a size.
func visitOf(l []byte) (v visit, ok bool) {
	at := bytes.Index(l, []byte(`] "`))
	if at < 0 {
		return v, false
	}
	open := bytes.LastIndexByte(l[:at], '[')
	if open < 0 || at-open < 20 || l[open+5] != '-' || l[open+8] != '-' || l[open+11] != 'T' {
		return v, false
	}
	ip, _, _ := bytes.Cut(l, []byte(" "))
	v.ip, v.day = string(ip), string(l[open+1:open+11])
	rest := l[at+3:]
	part := func() []byte {
		for i, b := range rest {
			if b == '"' && (i == 0 || rest[i-1] != '\\') {
				p := rest[:i]
				rest = rest[i+1:]
				return p
			}
		}
		p := rest
		rest = nil
		return p
	}
	v.request = part()
	f := bytes.Fields(part())
	if len(f) != 2 || len(f[0]) != 3 {
		return v, true // it was a visit, but nobody knows how large
	}
	v.status = string(f[0])
	if n, err := strconv.ParseInt(string(f[1]), 10, 64); err == nil && n > 0 {
		v.bytes = n
	}
	v.from = part()
	part()
	v.agent = part()
	return v, true
}
