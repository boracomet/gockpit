// Package imap speaks as much IMAP as it takes to carry mailboxes from one server to another. Letters stream through; the
// other side is a stranger, so everything it says has a limit.
package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	patience = 2 * time.Minute // for each step, not for the whole
	mostText = 1 << 20         // of one value that is not a letter
	mostDeep = 20
)

// Refused is a clear no of the server, as opposed to a broken connection.
type Refused struct{ Said string }

func (e *Refused) Error() string { return "imap: " + e.Said }

var errStrange = errors.New("imap: the server answers something strange")

type Client struct {
	raw  net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
	n    int
	body func(size int64, r io.Reader) error // takes the letter that comes next
	text int64                               // how much text the answer to this command has brought
}

// awake moves the time limit on with every byte.
type awake struct{ net.Conn }

func (c awake) Read(b []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(patience))
	return c.Conn.Read(b)
}

func (c awake) Write(b []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(patience))
	return c.Conn.Write(b)
}

func (c *Client) over(n net.Conn) {
	c.raw = n
	c.r, c.w = bufio.NewReaderSize(awake{n}, 32<<10), bufio.NewWriterSize(awake{n}, 32<<10)
}

// New begins on a connection. With t the connection is encrypted before anything else is said, at once or by STARTTLS.
func New(ctx context.Context, n net.Conn, t *tls.Config, atOnce bool) (*Client, error) {
	c := &Client{}
	secure := func() error {
		s := tls.Client(c.raw, t)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := s.HandshakeContext(ctx); err != nil {
			return err
		}
		c.over(s)
		return nil
	}
	c.over(n)
	if t != nil && atOnce {
		if err := secure(); err != nil {
			return nil, err
		}
	}
	first, err := c.answer()
	if err != nil {
		return nil, err
	}
	if len(first) < 2 || first[0] != "*" || word(first[1]) != "OK" {
		return nil, errStrange
	}
	if t != nil && !atOnce {
		if err := c.do("STARTTLS", nil); err != nil {
			return nil, err
		}
		if c.r.Buffered() > 0 { // somebody in between has put words in
			return nil, errStrange
		}
		if err := secure(); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Close hangs up.
func (c *Client) Close() { _ = c.raw.Close() }

// Quoted writes a text the way IMAP takes it.
func Quoted(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", errors.New("imap: a line break in a name")
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`, nil
}

func (c *Client) Login(user, password string) error {
	for _, s := range []string{user, password} { // a literal takes every letter, also outside ASCII
		if strings.ContainsAny(s, "\r\n\x00") {
			return &Refused{"line break"}
		}
	}
	tag := c.tag()
	if err := c.say(fmt.Sprintf("%s LOGIN {%d}\r\n", tag, len(user))); err != nil {
		return err
	}
	for _, s := range []string{fmt.Sprintf("%s {%d}\r\n", user, len(password)), password + "\r\n"} {
		if err := c.goOn(tag); err != nil {
			return err
		}
		if err := c.say(s); err != nil {
			return err
		}
	}
	return c.until(tag, nil)
}

type Folder struct {
	Name  string // as the server writes it
	Delim string
	Flags []string // in small letters
}

func (f Folder) Has(flag string) bool {
	for _, x := range f.Flags {
		if x == flag {
			return true
		}
	}
	return false
}

func (c *Client) Folders() (out []Folder, err error) {
	each := func(a []any) error {
		if len(a) < 5 || word(a[1]) != "LIST" {
			return nil
		}
		flags, _ := a[2].([]any)
		f := Folder{Delim: str(a[3]), Name: str(a[4])}
		for _, x := range flags {
			f.Flags = append(f.Flags, strings.ToLower(str(x)))
		}
		if len(out) >= 5000 {
			return errStrange
		}
		out = append(out, f)
		return nil
	}
	err = c.do(`LIST "" "*" RETURN (SPECIAL-USE)`, each)
	if r := (*Refused)(nil); errors.As(err, &r) { // an old server does not know the second half
		out = nil
		err = c.do(`LIST "" "*"`, each)
	}
	return out, err
}

// Open goes into a folder and returns how many letters are there.
func (c *Client) Open(name string, toWrite bool) (n int, err error) {
	q, err := Quoted(name)
	if err != nil {
		return 0, err
	}
	how := "EXAMINE "
	if toWrite {
		how = "SELECT "
	}
	return n, c.do(how+q, func(a []any) error {
		if len(a) > 2 && word(a[2]) == "EXISTS" {
			n, _ = strconv.Atoi(str(a[1]))
		}
		return nil
	})
}

// Make makes a folder and shows it in mail programs. One that is there already is fine.
func (c *Client) Make(name string) error {
	q, err := Quoted(name)
	if err != nil {
		return err
	}
	err = c.do("CREATE "+q, nil)
	if r := (*Refused)(nil); errors.As(err, &r) {
		if _, err := c.Open(name, false); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return c.do("SUBSCRIBE "+q, nil)
}

type Letter struct {
	UID   string
	Size  int64
	Date  string // as the server writes it
	Flags []string
	ID    string // its Message-ID
}

// Letters tells about the letters from one place in the folder to another. The first one is 1.
func (c *Client) Letters(from, to int) (out []Letter, err error) {
	err = c.do(fmt.Sprintf("FETCH %d:%d (UID FLAGS INTERNALDATE RFC822.SIZE BODY.PEEK[HEADER.FIELDS (MESSAGE-ID)])", from, to), func(a []any) error {
		at := items(a)
		if at == nil || at["UID"] == nil || at["INTERNALDATE"] == nil {
			return nil // news about a letter, not an answer
		}
		l := Letter{UID: str(at["UID"]), Date: str(at["INTERNALDATE"])}
		if _, err := strconv.ParseUint(l.UID, 10, 32); err != nil {
			return errStrange
		}
		l.Size, _ = strconv.ParseInt(str(at["RFC822.SIZE"]), 10, 64)
		flags, _ := at["FLAGS"].([]any)
		for _, f := range flags {
			l.Flags = append(l.Flags, str(f))
		}
		for k, v := range at {
			if strings.HasPrefix(k, "BODY[HEADER") {
				_, id, _ := strings.Cut(str(v), ":")
				l.ID = strings.Join(strings.Fields(id), "")
			}
		}
		if len(out) > to-from {
			return errStrange
		}
		out = append(out, l)
		return nil
	})
	return out, err
}

// ErrGone: the letter was deleted in the meantime.
var ErrGone = errors.New("imap: the letter is gone")

// Letter hands the whole letter over.
func (c *Client) Letter(uid string, f func(size int64, r io.Reader) error) error {
	came := false
	c.body = func(size int64, r io.Reader) error {
		if came {
			return errStrange
		}
		came = true
		return f(size, r)
	}
	defer func() { c.body = nil }()
	err := c.do("UID FETCH "+uid+" (BODY.PEEK[])", func(a []any) error {
		at := items(a)
		if s, ok := at["BODY[]"].(string); ok && !came { // a tiny one comes in quotes
			came = true
			return f(int64(len(s)), strings.NewReader(s))
		}
		return nil
	})
	if err == nil && !came {
		return ErrGone
	}
	return err
}

// Put adds a letter to a folder. The error of the letter's source is returned as it is.
func (c *Client) Put(folder string, l Letter, size int64, r io.Reader) error {
	q, err := Quoted(folder)
	if err != nil {
		return err
	}
	date := ""
	if l.Date != "" {
		if _, err := time.Parse("_2-Jan-2006 15:04:05 -0700", l.Date); err == nil {
			date = ` "` + l.Date + `"`
		}
	}
	tag := c.tag()
	if err := c.say(fmt.Sprintf("%s APPEND %s (%s)%s {%d}\r\n", tag, q, strings.Join(l.Flags, " "), date, size)); err != nil {
		return err
	}
	if err := c.goOn(tag); err != nil {
		return err
	}
	if n, err := io.Copy(c.w, io.LimitReader(r, size)); err != nil {
		return err
	} else if n < size {
		return io.ErrUnexpectedEOF
	}
	if err := c.say("\r\n"); err != nil {
		return err
	}
	return c.until(tag, nil)
}

// The language itself

func (c *Client) tag() string { c.n++; return "a" + strconv.Itoa(c.n) }

func (c *Client) say(s string) error {
	if _, err := c.w.WriteString(s); err != nil {
		return err
	}
	return c.w.Flush()
}

func (c *Client) do(what string, each func([]any) error) error {
	tag := c.tag()
	if err := c.say(tag + " " + what + "\r\n"); err != nil {
		return err
	}
	return c.until(tag, each)
}

// until reads answers up to the one that ends the command.
func (c *Client) until(tag string, each func([]any) error) error {
	c.text = 0
	for {
		a, err := c.answer()
		if err != nil {
			return err
		}
		if len(a) < 2 {
			return errStrange
		}
		switch first, _ := a[0].(string); first {
		case tag:
			if word(a[1]) != "OK" {
				return &Refused{said(a[1:])}
			}
			return nil
		case "*":
			if word(a[1]) == "BYE" {
				return &Refused{said(a[1:])}
			}
			if each != nil {
				if err := each(a); err != nil {
					return err
				}
			}
		default:
			return errStrange
		}
	}
}

// goOn waits until the server wants the rest of a command.
func (c *Client) goOn(tag string) error {
	c.text = 0
	for {
		a, err := c.answer()
		if err != nil {
			return err
		}
		switch first, _ := a[0].(string); first {
		case "+":
			return nil
		case tag:
			return &Refused{said(a[1:])}
		case "*":
		default:
			return errStrange
		}
	}
}

func said(a []any) string {
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	s := strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(strings.Join(out, " "), "?"))
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}

// answer reads one answer: "*", a tag or "+", and the values behind it. Free text behind OK, NO and BAD comes in words.
func (c *Client) answer() ([]any, error) {
	var out []any
	for {
		b, err := c.r.ReadByte()
		if err != nil {
			return nil, err
		}
		switch b {
		case ' ':
			continue
		case '\r':
			if b, err = c.r.ReadByte(); err != nil {
				return nil, err
			}
			if b != '\n' {
				return nil, errStrange
			}
			fallthrough
		case '\n':
			if len(out) == 0 {
				return nil, errStrange
			}
			return out, nil
		}
		_ = c.r.UnreadByte()
		if len(out) == 1 && out[0] == "+" || len(out) == 2 && free(out[1]) {
			s, err := c.line()
			if err != nil {
				return nil, err
			}
			return append(out, s), nil
		}
		v, err := c.value(0)
		if err != nil {
			return nil, err
		}
		if out = append(out, v); len(out) > 1000 {
			return nil, errStrange
		}
	}
}

func free(v any) bool {
	switch word(v) {
	case "OK", "NO", "BAD", "BYE", "PREAUTH":
		return true
	}
	return false
}

func (c *Client) more(n int64) error {
	if c.text += n; c.text > 64<<20 {
		return errStrange
	}
	return nil
}

func (c *Client) line() (string, error) {
	var b []byte
	for {
		part, err := c.r.ReadSlice('\n')
		if b = append(b, part...); len(b) > mostText {
			return "", errStrange
		}
		if err == nil {
			return strings.TrimRight(string(b), "\r\n"), c.more(int64(len(b)))
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return "", err
		}
	}
}

// value reads a word, a text or a list.
func (c *Client) value(deep int) (any, error) {
	if deep > mostDeep {
		return nil, errStrange
	}
	b, err := c.r.ReadByte()
	if err != nil {
		return nil, err
	}
	switch b {
	case '(':
		list := []any{}
		for {
			b, err := c.r.ReadByte()
			if err != nil {
				return nil, err
			}
			if b == ')' {
				return list, nil
			}
			if b == ' ' {
				continue
			}
			_ = c.r.UnreadByte()
			// The letter itself does not go into memory when somebody waits for it.
			if n := len(list); c.body != nil && n > 0 && b == '{' && word(list[n-1]) == "BODY[]" {
				size, err := c.size()
				if err != nil {
					return nil, err
				}
				r := &io.LimitedReader{R: c.r, N: size}
				if err := c.body(size, r); err != nil {
					return nil, err
				}
				if _, err := io.Copy(io.Discard, r); err != nil {
					return nil, err
				}
				list = append(list, nil)
				continue
			}
			v, err := c.value(deep + 1)
			if err != nil {
				return nil, err
			}
			if list = append(list, v); len(list) > 10000 {
				return nil, errStrange
			}
		}
	case '"':
		var s []byte
		for {
			b, err := c.r.ReadByte()
			if err != nil {
				return nil, err
			}
			if b == '"' {
				return string(s), c.more(int64(len(s)))
			}
			if b == '\\' {
				if b, err = c.r.ReadByte(); err != nil {
					return nil, err
				}
			}
			if s = append(s, b); len(s) > mostText {
				return nil, errStrange
			}
		}
	case '{':
		_ = c.r.UnreadByte()
		size, err := c.size()
		if err != nil || size > mostText {
			return nil, errors.Join(err, errStrange)
		}
		if err := c.more(size); err != nil {
			return nil, err
		}
		s := make([]byte, size)
		_, err = io.ReadFull(c.r, s)
		return string(s), err
	}
	// A word. BODY[HEADER.FIELDS (MESSAGE-ID)] is one, with everything between its brackets.
	s, inside := []byte{b}, b == '['
	for {
		b, err := c.r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b == '\r' || b == '\n' || !inside && (b == ' ' || b == '(' || b == ')') {
			_ = c.r.UnreadByte()
			return string(s), c.more(int64(len(s)))
		}
		switch b {
		case '[':
			inside = true
		case ']':
			inside = false
		}
		if s = append(s, b); len(s) > mostText {
			return nil, errStrange
		}
	}
}

// size reads {123} and the end of the line behind it.
func (c *Client) size() (int64, error) {
	l, err := c.r.ReadSlice('\n')
	if err != nil {
		return 0, err
	}
	s, ok := strings.CutSuffix(strings.TrimRight(string(l), "\r\n"), "}")
	if s, ok = strings.CutPrefix(s, "{"); !ok {
		return 0, errStrange
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, errStrange
	}
	return n, nil
}

// items puts "* 5 FETCH (UID 7 FLAGS ())" into a map.
func items(a []any) map[string]any {
	if len(a) < 4 || word(a[2]) != "FETCH" {
		return nil
	}
	list, _ := a[3].([]any)
	out := map[string]any{}
	for i := 0; i+1 < len(list); i += 2 {
		out[word(list[i])] = list[i+1]
	}
	return out
}

func str(v any) string  { s, _ := v.(string); return s }
func word(v any) string { return strings.ToUpper(str(v)) }
