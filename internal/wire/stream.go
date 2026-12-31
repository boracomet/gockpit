package wire

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// A Stream stays open in both directions: a terminal needs that. It begins as an ordinary request to the engine, over
// the same socket or the same pinned TLS, and then carries small packets: one letter, four bytes of length, the content.
type Stream struct {
	c    io.ReadWriteCloser
	r    *bufio.Reader
	mu   sync.Mutex // one packet at a time goes out
	head [5]byte
	buf  []byte
	once sync.Once
}

// The kinds of packets.
const (
	Open = 'o' // what to open, and back: it is open
	Data = 'd' // keys one way, the screen the other
	Size = 's' // the window has another size
	Ping = 'p' // still there
	End  = 'e' // over, with the reason
)

const (
	protocol   = "gockpit-stream"
	mostPacket = 64 << 10
	pingEvery  = 20 * time.Second
	silence    = time.Minute // whoever says nothing for this long is gone
)

func newStream(c io.ReadWriteCloser, r *bufio.Reader) *Stream {
	if r == nil {
		r = bufio.NewReaderSize(c, 4<<10)
	}
	return &Stream{c: c, r: r}
}

// Read waits for the next packet. What it returns is only good until the next call.
func (s *Stream) Read() (kind byte, b []byte, err error) {
	for {
		// A line that broke somewhere on the way never says so itself.
		t := time.AfterFunc(silence, func() { _ = s.Close() })
		if _, err = io.ReadFull(s.r, s.head[:]); err == nil {
			n := binary.BigEndian.Uint32(s.head[1:])
			if n > mostPacket {
				t.Stop()
				return 0, nil, fmt.Errorf("a packet of %d bytes", n)
			}
			if cap(s.buf) < int(n) {
				s.buf = make([]byte, max(int(n), 4<<10))
			}
			s.buf = s.buf[:n]
			_, err = io.ReadFull(s.r, s.buf)
		}
		t.Stop()
		if err != nil {
			return 0, nil, err
		}
		if s.head[0] != Ping {
			return s.head[0], s.buf, nil
		}
	}
}

func (s *Stream) Write(kind byte, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		n := min(len(b), mostPacket)
		p := make([]byte, 5, 5+n)
		p[0] = kind
		binary.BigEndian.PutUint32(p[1:], uint32(n))
		if _, err := s.c.Write(append(p, b[:n]...)); err != nil {
			return err
		}
		if b = b[n:]; len(b) == 0 {
			return nil
		}
	}
}

func (s *Stream) Say(kind byte, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.Write(kind, b)
}

// Keep tells the other side now and then that this one is still there, until ctx ends or the line breaks.
func (s *Stream) Keep(ctx context.Context) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.Write(Ping, nil) != nil {
				return
			}
		}
	}
}

func (s *Stream) Close() (err error) {
	s.once.Do(func() { err = s.c.Close() })
	return err
}

var errOld = &core.Error{Status: 501, Code: "unknown_op", Msg: core.T("This server runs an older version. Update it first.", "Bu sunucuda eski bir sürüm çalışıyor. Önce güncelleyin.")}

// Stream opens an operation that goes on in both directions and waits until the engine says that it runs.
func (c *Client) Stream(ctx context.Context, op string, in any) (*Stream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/"+op, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", protocol)
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errAway.With(err)
	}
	rw, ok := res.Body.(io.ReadWriteCloser)
	if res.StatusCode != http.StatusSwitchingProtocols || !ok {
		_ = res.Body.Close()
		return nil, errOld.With(fmt.Errorf("%s answered %d", op, res.StatusCode))
	}
	s := newStream(rw, nil)
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer stop()
	kind, b, err := byte(0), []byte(nil), s.Say(Open, in)
	if err == nil {
		kind, b, err = s.Read()
	}
	switch {
	case ctx.Err() != nil:
		_ = s.Close()
		return nil, ctx.Err()
	case err != nil:
		_ = s.Close()
		return nil, errAway.With(err)
	case kind == Open:
		return s, nil
	}
	_ = s.Close()
	return nil, EndError(b)
}

// EndError is why the other side ended. It is nil when everything went as it should.
func EndError(b []byte) error {
	var l Line
	if err := json.Unmarshal(b, &l); err != nil {
		return errAway.With(err)
	}
	if l.Err == nil {
		return nil
	}
	return l.Err
}

// Accept turns a request into a Stream and reads what the other side wants to open.
func Accept(w http.ResponseWriter, r *http.Request, in any) (*Stream, error) {
	if r.Header.Get("Upgrade") != protocol {
		w.WriteHeader(http.StatusUpgradeRequired)
		return nil, errors.New("not a stream")
	}
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+protocol+"\r\n\r\n"); err != nil {
		_ = c.Close()
		return nil, err
	}
	s := newStream(c, rw.Reader)
	kind, b, err := s.Read()
	if err == nil && kind != Open {
		err = errors.New("the first packet does not say what to open")
	}
	if err == nil {
		err = json.Unmarshal(b, in)
	}
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}
