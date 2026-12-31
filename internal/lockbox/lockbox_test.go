package lockbox

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestLockbox(t *testing.T) {
	for _, n := range []int{0, 1, piece - 1, piece, piece + 1, 3 * piece} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel() // making a key out of a password is slow on purpose
			plain := bytes.Repeat([]byte("squirrel"), n/8+1)[:n]
			var b bytes.Buffer
			w, err := NewWriter(&b, "a long password")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(plain); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			file := b.Bytes()
			read := func(file []byte, password string) ([]byte, error) {
				r, err := NewReader(bytes.NewReader(file), password)
				if err != nil {
					return nil, err
				}
				return io.ReadAll(r)
			}
			if got, err := read(file, "a long password"); err != nil || !bytes.Equal(got, plain) {
				t.Errorf("%d bytes: %v, equal %v", n, err, bytes.Equal(got, plain))
			}
			if _, err := read(file, "another password"); !errors.Is(err, ErrPassword) {
				t.Errorf("%d bytes, wrong password: %v", n, err)
			}
			if _, err := read(file[:len(file)-1], "a long password"); !errors.Is(err, ErrPassword) {
				t.Errorf("%d bytes, one missing: %v", n, err)
			}
			if n > piece { // the last piece is gone, what is left ends cleanly between two pieces
				if _, err := read(file[:len(magic)+32+piece+16], "a long password"); !errors.Is(err, ErrPassword) {
					t.Errorf("%d bytes, cut: %v", n, err)
				}
			}
			file[len(file)-1] ^= 1
			if _, err := read(file, "a long password"); !errors.Is(err, ErrPassword) {
				t.Errorf("%d bytes, changed: %v", n, err)
			}
		})
	}
	if _, err := NewReader(bytes.NewReader([]byte("something else entirely, long enough to be read as a head")), "x"); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}
