package web

import (
	"bufio"
	"net"
	"net/http"
	"time"
)

// helpful sends a browser that forgot the s in https to the right address instead of showing it an error.
type helpful struct{ net.Listener }

func (l helpful) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &peek{Conn: c, r: bufio.NewReader(c)}, nil
}

type peek struct {
	net.Conn
	r    *bufio.Reader
	seen bool
}

func (p *peek) Read(b []byte) (int, error) {
	if !p.seen {
		p.seen = true
		first, err := p.r.Peek(1)
		if err != nil {
			return 0, err
		}
		if first[0] >= 'A' && first[0] <= 'Z' { // plain HTTP; a TLS greeting starts with 22
			_ = p.SetDeadline(time.Now().Add(3 * time.Second))
			if q, err := http.ReadRequest(p.r); err == nil && validHost(q.Host) {
				_, _ = p.Write([]byte("HTTP/1.1 308 Permanent Redirect\r\nLocation: https://" + q.Host + "/\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
			}
			return 0, net.ErrClosed
		}
	}
	return p.r.Read(b)
}

func validHost(h string) bool {
	if h == "" || len(h) > 260 {
		return false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == ':' || r == '[' || r == ']') {
			return false
		}
	}
	return true
}
