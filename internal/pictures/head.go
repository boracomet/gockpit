package pictures

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

// head is what the first bytes of a picture say about it.
type head struct {
	png     bool
	wide    int64
	high    int64
	colours bool // a PNG with a small list of colours: a drawing or a logo, seldom a photo
	odd     bool // moving, turned by a note in the file, or in the colours of a printer: the copy could look different
}

var errPicture = errors.New("not a picture")

// readHead reads no more than it needs, and believes nothing about lengths.
func readHead(f io.Reader) (h head, err error) {
	r := bufio.NewReaderSize(io.LimitReader(f, 4<<20), 4096)
	b, err := r.Peek(8)
	switch {
	case err != nil:
		return h, errPicture
	case string(b) == "\x89PNG\r\n\x1a\n":
		_, _ = r.Discard(8)
		h.png = true
		err = h.readPNG(r)
	case b[0] == 0xff && b[1] == 0xd8:
		_, _ = r.Discard(2)
		err = h.readJPEG(r)
	default:
		err = errPicture
	}
	if err == nil && (h.wide < 1 || h.high < 1) {
		err = errPicture
	}
	return h, err
}

func (h *head) readPNG(r *bufio.Reader) error {
	for first := true; ; first = false {
		var c [8]byte
		if _, err := io.ReadFull(r, c[:]); err != nil {
			return errPicture
		}
		n, kind := int64(binary.BigEndian.Uint32(c[:4])), string(c[4:])
		switch {
		case first:
			var d [13]byte
			if kind != "IHDR" || n != 13 {
				return errPicture
			}
			if _, err := io.ReadFull(r, d[:]); err != nil {
				return errPicture
			}
			h.wide, h.high, h.colours = int64(binary.BigEndian.Uint32(d[:4])), int64(binary.BigEndian.Uint32(d[4:8])), d[9] == 3
			n = 0
		case kind == "acTL":
			h.odd = true
			return nil
		case kind == "IDAT":
			return nil
		}
		if _, err := io.CopyN(io.Discard, r, n+4); err != nil {
			return errPicture
		}
	}
}

func (h *head) readJPEG(r *bufio.Reader) error {
	for {
		c, err := r.ReadByte()
		if err != nil || c != 0xff {
			return errPicture
		}
		for c == 0xff { // may be repeated to fill up
			if c, err = r.ReadByte(); err != nil {
				return errPicture
			}
		}
		if c == 0x01 || c >= 0xd0 && c <= 0xd7 {
			continue
		}
		if c == 0xd9 || c == 0xda || c == 0 { // the end, or the picture itself before its size
			return errPicture
		}
		var l [2]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return errPicture
		}
		n := int64(binary.BigEndian.Uint16(l[:])) - 2
		if n < 0 {
			return errPicture
		}
		switch {
		case c >= 0xc0 && c <= 0xcf && c != 0xc4 && c != 0xc8 && c != 0xcc:
			var d [6]byte
			if n < 6 {
				return errPicture
			}
			if _, err := io.ReadFull(r, d[:]); err != nil {
				return errPicture
			}
			h.high, h.wide = int64(binary.BigEndian.Uint16(d[1:3])), int64(binary.BigEndian.Uint16(d[3:5]))
			h.odd = h.odd || d[5] != 1 && d[5] != 3
			return nil
		case c == 0xe1:
			d := make([]byte, n)
			if _, err := io.ReadFull(r, d); err != nil {
				return errPicture
			}
			h.odd = h.odd || turned(d)
			continue
		}
		if _, err := io.CopyN(io.Discard, r, n); err != nil {
			return errPicture
		}
	}
}

// turned reads from the notes of a camera whether the picture has to be turned before it is shown.
func turned(d []byte) bool {
	if len(d) < 14 || string(d[:6]) != "Exif\x00\x00" {
		return false
	}
	d = d[6:]
	var o binary.ByteOrder = binary.LittleEndian
	if string(d[:2]) == "MM" {
		o = binary.BigEndian
	}
	at := uint64(o.Uint32(d[4:8]))
	if at+2 > uint64(len(d)) {
		return false
	}
	n := uint64(o.Uint16(d[at:]))
	for i := range n {
		e := at + 2 + i*12
		if e+12 > uint64(len(d)) {
			return false
		}
		if o.Uint16(d[e:]) == 0x0112 {
			v := o.Uint16(d[e+8:])
			return v > 1 && v <= 8
		}
	}
	return false
}
