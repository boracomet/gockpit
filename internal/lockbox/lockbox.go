// Package lockbox encrypts a file with a password a person wrote down.
//
// The file begins with a line that says what it is, 16 random bytes for the password and 16 for the pieces. Every
// 64 KB are sealed on their own with XChaCha20-Poly1305, with their number in the nonce and a mark on the last one, so
// that pieces cannot be swapped, left out or cut off without being noticed.
package lockbox

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	magic = "panel lockbox 1\n"
	piece = 64 << 10
)

// ErrPassword means a wrong password or a damaged file. The two look the same from outside.
var ErrPassword = errors.New("the password is wrong or the file is damaged")

// ErrFormat means that the file is something else.
var ErrFormat = errors.New("this is not such a file")

func open(password string, salt, start []byte) (cipher.AEAD, []byte, error) {
	a, err := chacha20poly1305.NewX(argon2.IDKey([]byte(password), salt, 3, 64<<10, 2, chacha20poly1305.KeySize))
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	copy(nonce, start)
	return a, nonce, err
}

// number writes which piece this is into the last bytes of the nonce.
func number(nonce []byte, n uint32, last bool) {
	binary.BigEndian.PutUint32(nonce[16:], n)
	nonce[20] = 0
	if last {
		nonce[20] = 1
	}
}

type writer struct {
	w     io.Writer
	a     cipher.AEAD
	nonce []byte
	buf   []byte
	n     uint32
}

// NewWriter encrypts what is written to it. Only Close makes the file whole.
func NewWriter(w io.Writer, password string) (io.WriteCloser, error) {
	random := make([]byte, 32)
	_, _ = rand.Read(random)
	a, nonce, err := open(password, random[:16], random[16:])
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append([]byte(magic), random...)); err != nil {
		return nil, err
	}
	return &writer{w: w, a: a, nonce: nonce}, nil
}

func (w *writer) seal(b []byte, last bool) error {
	number(w.nonce, w.n, last)
	w.n++
	_, err := w.w.Write(w.a.Seal(nil, w.nonce, b, nil))
	return err
}

func (w *writer) Write(b []byte) (int, error) {
	w.buf = append(w.buf, b...)
	for len(w.buf) > piece { // one piece always waits, because it could be the last
		if err := w.seal(w.buf[:piece], false); err != nil {
			return 0, err
		}
		w.buf = append(w.buf[:0], w.buf[piece:]...)
	}
	return len(b), nil
}

func (w *writer) Close() error { return w.seal(w.buf, true) }

type reader struct {
	r     io.Reader
	a     cipher.AEAD
	nonce []byte
	next  []byte // read, but not known yet whether it is the last
	plain []byte
	n     uint32
	done  bool
}

// NewReader decrypts. It gives out nothing that was not checked first.
func NewReader(r io.Reader, password string) (io.Reader, error) {
	head := make([]byte, len(magic)+32)
	if _, err := io.ReadFull(r, head); err != nil || string(head[:len(magic)]) != magic {
		return nil, ErrFormat
	}
	a, nonce, err := open(password, head[len(magic):len(magic)+16], head[len(magic)+16:])
	if err != nil {
		return nil, err
	}
	x := &reader{r: r, a: a, nonce: nonce}
	if x.next, err = x.piece(); err != nil {
		return nil, err
	}
	if len(x.next) == 0 {
		return nil, ErrPassword
	}
	return x, x.turn() // a wrong password shows here
}

func (x *reader) piece() ([]byte, error) {
	b := make([]byte, piece+chacha20poly1305.Overhead)
	n, err := io.ReadFull(x.r, b)
	if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return b[:n], err
}

func (x *reader) turn() error {
	after, err := x.piece()
	if err != nil {
		return err
	}
	number(x.nonce, x.n, len(after) == 0)
	x.n++
	if x.plain, err = x.a.Open(nil, x.nonce, x.next, nil); err != nil {
		return ErrPassword
	}
	x.next, x.done = after, len(after) == 0
	return nil
}

func (x *reader) Read(b []byte) (int, error) {
	for len(x.plain) == 0 {
		if x.done {
			return 0, io.EOF
		}
		if err := x.turn(); err != nil {
			return 0, err
		}
	}
	n := copy(b, x.plain)
	x.plain = x.plain[n:]
	return n, nil
}

// Password makes one that can be written down: no letters that look alike, 120 random bits.
func Password() string {
	const letters = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 0, 29)
	for one := make([]byte, 1); len(b) < 29; {
		if len(b)%5 == 4 {
			b = append(b, '-')
			continue
		}
		if _, _ = rand.Read(one); int(one[0]) < len(letters)*8 {
			b = append(b, letters[int(one[0])%len(letters)])
		}
	}
	return string(b)
}

// Name belongs to a password without giving it away. A new server finds the backups with it.
func Name(password string) string {
	return "panel-" + hex.EncodeToString(argon2.IDKey([]byte(password), []byte("panel backup name"), 3, 64<<10, 2, 6))
}
