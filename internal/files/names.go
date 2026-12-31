package files

import (
	"cmp"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/boracomet/gockpit/internal/core"
)

// Names on a disk are bytes. They may hold line breaks, or be no text at all, and still somebody has to see and delete
// them. Show turns a name into text that travels through JSON, forms and addresses and finds its file again: each byte
// that is not plain text becomes one sign of an area of Unicode that nobody uses.
const veil = 0x10FE00

func veiled(r rune) bool { return r >= veil && r <= veil+0xFF }

// Show is a name, or a path, as it travels. Spaces around a name are veiled too: a form cuts them off.
func Show(name string) string {
	odd := func(r rune) bool { return r < 32 || r == 127 || r == '\\' || veiled(r) }
	if utf8.ValidString(name) && !strings.ContainsFunc(name, odd) && !loosely(name) {
		return name
	}
	var b strings.Builder
	for i, part := range strings.Split(name, "/") {
		if i > 0 {
			b.WriteByte('/')
		}
		left := len(part) - len(strings.TrimLeftFunc(part, unicode.IsSpace))
		right := len(strings.TrimRightFunc(part, unicode.IsSpace))
		for at := 0; at < len(part); {
			r, n := utf8.DecodeRuneInString(part[at:])
			if r == utf8.RuneError && n <= 1 || odd(r) || at < left || at >= right {
				for _, c := range []byte(part[at : at+n]) {
					b.WriteRune(veil + rune(c))
				}
			} else {
				b.WriteString(part[at : at+n])
			}
			at += n
		}
	}
	return b.String()
}

// loosely tells whether a part of a path begins or ends with a space.
func loosely(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.TrimSpace(part) != part {
			return true
		}
	}
	return false
}

// unveil is the way back, to the bytes on the disk.
func unveil(s string) string {
	if !strings.ContainsFunc(s, veiled) {
		return s
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if veiled(r) {
			b = append(b, byte(r-veil))
		} else {
			b = utf8.AppendRune(b, r)
		}
	}
	return string(b)
}

// Look is the name for the eyes of a person: signs that would break a line or turn the direction of the text, so that a
// program looks like a picture, are drawn instead of done.
func Look(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == veil+'\\':
			return '\\'
		case r == veil+127:
			return '␡'
		case r == veil+' ':
			return '␣'
		case r >= veil && r < veil+32:
			return '␀' + r - veil
		case veiled(r), r >= 0x80 && r < 0xA0, r >= 0x200B && r <= 0x200F, r >= 0x2028 && r <= 0x202E, r >= 0x2060 && r <= 0x206F, r == 0xFEFF:
			return '�'
		}
		return r
	}, name)
}

// Rel cleans a path that came from outside. The result stays in the way of writing that Show uses.
func Rel(field, s string) (string, error) {
	p, err := core.Rel(field, s)
	if err == nil && strings.ContainsAny(unveil(p), "\x00") {
		err = core.Bad(field, core.T("This path has characters that cannot be used.", "Bu yolda kullanılamayan karakterler var."))
	}
	if err == nil && p != path.Clean(p) {
		err = core.ErrNotFound
	}
	return p, err
}

// Real is where a path from outside is on the disk. A veiled "/" or ".." would be a way around the cleaning, so the
// bytes are looked at once more.
func Real(field, s string) (string, error) {
	p, err := Rel(field, s)
	if err != nil {
		return "", err
	}
	raw := unveil(p)
	if strings.Count(raw, "/") != strings.Count(p, "/") || raw != path.Clean(raw) || raw == ".." || strings.HasPrefix(raw, "../") {
		return "", core.Bad(field, core.T("This path has characters that cannot be used.", "Bu yolda kullanılamayan karakterler var."))
	}
	return raw, nil
}

// free finds a name nobody has yet: photo.jpg, photo (2).jpg …
func free(name string, taken func(string) bool) string {
	if !taken(name) {
		return name
	}
	dir, base := path.Split(name)
	stem, end := cut(base)
	for i := 2; ; i++ {
		if n := dir + stem + " (" + itoa(i) + ")" + end; !taken(n) {
			return n
		}
	}
}

// cut splits a name before its ending. ".tar.gz" is one ending, and ".htaccess" has none.
func cut(base string) (stem, end string) {
	end = path.Ext(base)
	if t := path.Ext(strings.TrimSuffix(base, end)); strings.EqualFold(t, ".tar") {
		end = base[len(base)-len(t)-len(end):]
	}
	if stem = strings.TrimSuffix(base, end); stem == "" {
		return base, ""
	}
	return stem, end
}

// loose makes a text comparable: big and small letters and the two kinds of i are the same.
func loose(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 'İ' || r == 'ı' || r == 'I' {
			return 'i'
		}
		return r
	}, strings.ToLower(strings.ReplaceAll(s, "İ", "i")))
}

// before is the order of a folder: folders first, then by name, whatever the case of the letters.
func before(a, b File) int {
	if a.Dir != b.Dir {
		if a.Dir {
			return -1
		}
		return 1
	}
	return cmp.Or(natural(loose(a.Name), loose(b.Name)), strings.Compare(a.Name, b.Name))
}

// natural puts picture 9 before picture 10.
func natural(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for len(a) > 0 && len(b) > 0 {
		if digit(a[0]) && digit(b[0]) {
			i, j := 0, 0
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if c := cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y)); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}
