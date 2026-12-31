package engine

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/wire"
)

// A small FastCGI client: one question, one answer, then the connection ends. PHP runs as a customer, so whatever comes
// back is only read as what it should be, never trusted.

const (
	fcgiBegin, fcgiEnd, fcgiParams, fcgiIn, fcgiOut, fcgiErr = 1, 3, 4, 5, 6, 7

	fcgiMost = 65528 // of one record, a multiple of eight, so nothing has to be filled up
)

func fcgiRecord(w io.Writer, kind byte, b []byte) error {
	head := [8]byte{1, kind, 0, 1}
	binary.BigEndian.PutUint16(head[4:], uint16(len(b)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

// fcgiStream sends everything of r and then the empty record that ends a stream.
func fcgiStream(w io.Writer, kind byte, r io.Reader) error {
	buf := make([]byte, fcgiMost)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if err := fcgiRecord(w, kind, buf[:n]); err != nil {
				return err
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return fcgiRecord(w, kind, nil)
		}
		if err != nil {
			return err
		}
	}
}

func fcgiPairs(params map[string]string) string {
	var b strings.Builder
	size := func(n int) {
		if n < 128 {
			b.WriteByte(byte(n))
			return
		}
		var x [4]byte
		binary.BigEndian.PutUint32(x[:], uint32(n)|1<<31)
		b.Write(x[:])
	}
	for _, k := range sortedKeys(params) {
		size(len(k))
		size(len(params[k]))
		b.WriteString(k + params[k])
	}
	return b.String()
}

// fcgiAnswer gives the output of the program and passes what it complains about to the log.
type fcgiAnswer struct {
	r    *bufio.Reader
	left int // of the record that is being read
	fill int
	done bool
}

func (a *fcgiAnswer) Read(p []byte) (int, error) {
	for a.left == 0 {
		if a.done {
			return 0, io.EOF
		}
		if _, err := a.r.Discard(a.fill); err != nil {
			return 0, err
		}
		a.fill = 0
		var head [8]byte
		if _, err := io.ReadFull(a.r, head[:]); err != nil {
			return 0, errors.Join(io.ErrUnexpectedEOF, err)
		}
		n, fill := int(binary.BigEndian.Uint16(head[4:])), int(head[6])
		switch head[1] {
		case fcgiOut:
			a.left, a.fill = n, fill
		case fcgiErr:
			b := make([]byte, n)
			if _, err := io.ReadFull(a.r, b); err != nil {
				return 0, err
			}
			a.fill = fill
			slog.Info("a tool said", "text", strings.TrimSpace(string(b[:min(n, 400)])))
		case fcgiEnd:
			a.done = true
		default:
			return 0, fmt.Errorf("record of kind %d", head[1])
		}
	}
	n, err := a.r.Read(p[:min(len(p), a.left)])
	a.left -= n
	return n, err
}

// fcgiCall asks a PHP process for a page and writes its answer. An error means that nothing was written yet.
func fcgiCall(c net.Conn, params map[string]string, body io.Reader, w http.ResponseWriter) error {
	out := bufio.NewWriterSize(c, 64<<10)
	if err := errors.Join(fcgiRecord(out, fcgiBegin, []byte{0, 1, 0, 0, 0, 0, 0, 0}), fcgiStream(out, fcgiParams, strings.NewReader(fcgiPairs(params)))); err != nil {
		return err
	}
	go func() { // PHP may answer before it has read everything
		if fcgiStream(out, fcgiIn, body) == nil {
			_ = out.Flush()
		}
	}()
	in := bufio.NewReader(&fcgiAnswer{r: bufio.NewReaderSize(c, 64<<10)})
	most := &io.LimitedReader{R: in, N: 64 << 10}
	lines := bufio.NewReaderSize(most, 4<<10)
	head, err := textproto.NewReader(lines).ReadMIMEHeader()
	if err != nil {
		return fmt.Errorf("no answer from PHP: %w", err)
	}
	status := http.StatusOK
	if s := head.Get("Status"); s != "" {
		if status, err = strconv.Atoi(strings.Fields(s + " x")[0]); err != nil || status < 200 || status > 599 {
			return fmt.Errorf("status %q", s)
		}
	} else if head.Get("Location") != "" {
		status = http.StatusFound
	}
	head.Del("Status")
	for k, v := range head {
		switch k {
		case "Connection", "Transfer-Encoding", "Keep-Alive", "Upgrade", "Trailer", "Content-Length", "X-Powered-By", wire.Refused:
		default:
			w.Header()[k] = v
		}
	}
	w.WriteHeader(status)
	flush, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	rest := io.MultiReader(io.LimitReader(lines, int64(lines.Buffered())), in)
	for {
		n, err := rest.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return nil
			}
			if n < len(buf) && flush != nil {
				flush.Flush()
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			panic(http.ErrAbortHandler) // half a page has to look like half a page
		}
	}
}
