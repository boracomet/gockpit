package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
)

// summer passes bytes on, adds them up to a SHA-256 and says now and then how far it is.
type summer struct {
	io.Writer
	h      hash.Hash
	n, all int64
	next   int64
	log    func(string)
}

func newSummer(w io.Writer, all int64, log func(string)) *summer {
	return &summer{Writer: w, h: sha256.New(), all: all, next: 10, log: log}
}

func (s *summer) Write(b []byte) (int, error) {
	n, err := s.Writer.Write(b)
	s.h.Write(b[:n])
	s.n += int64(n)
	if s.all > 20<<20 && s.log != nil && s.n*100/s.all >= s.next {
		s.log(fmt.Sprintf("%d %% (%d MB)", s.next, s.all>>20))
		s.next += 10
	}
	return n, err
}

func (s *summer) sum() string { return hex.EncodeToString(s.h.Sum(nil)) }
