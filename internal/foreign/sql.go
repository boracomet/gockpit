package foreign

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"regexp"
)

var (
	reCollate = regexp.MustCompile(`utf8mb4_(?:[a-z]{2,3}(?:_[a-z]+)?_)?0900_a[is]_c[is](?:_ks)?`)
	reServer  = regexp.MustCompile(`(?i)^(?:/\*!\d+ )?\s*(?:USE\s|CREATE\s+DATABASE\b|DROP\s+DATABASE\b|CREATE\s+USER\b|GRANT\s|FLUSH\s+PRIVILEGES|SET\s+(?:@@(?:GLOBAL|SESSION)\.|GLOBAL\s|PASSWORD\b))`)
	reData    = regexp.MustCompile(`(?i)^\s*(?:INSERT|REPLACE)\s`)
)

// cleanSQL prepares a dump for its new home: lines about other databases, users and the whole server go, and so do words
// only MySQL 8 knows. The dump is run by a user who may do nothing outside its own database, so this is not what keeps
// the server safe. It lets an honest dump through.
func cleanSQL(w io.Writer, r io.Reader) error {
	b := bufio.NewReaderSize(r, 256<<10)
	fresh, skip, data := true, false, false // a statement begins here; it is left out; it holds data
	line := true
	last := byte(0) // what the line ended with
	comment := false
	for {
		part, err := b.ReadSlice('\n')
		if len(part) > 0 {
			if line {
				t := bytes.TrimSpace(part)
				comment = len(t) == 0 || bytes.HasPrefix(t, []byte("--")) || bytes.HasPrefix(t, []byte("#"))
				if fresh && !comment {
					skip, data = reServer.Match(t), reData.Match(t)
					fresh = false
				}
				if bytes.HasPrefix(bytes.ToUpper(t[:min(len(t), 9)]), []byte("DELIMITER")) {
					comment, skip = true, false
					fresh = true
				}
			}
			if t := bytes.TrimRight(part, " \t\r\n"); len(t) > 0 {
				last = t[len(t)-1]
			}
			if !skip || comment {
				out := part
				if !data && !comment {
					out = reCollate.ReplaceAll(part, []byte("utf8mb4_unicode_ci"))
					out = bytes.ReplaceAll(out, []byte("utf8mb4_0900_bin"), []byte("utf8mb4_bin"))
				}
				if _, err := w.Write(out); err != nil {
					return err
				}
			}
			line = part[len(part)-1] == '\n'
			if line && !comment && last == ';' {
				fresh, skip, data = true, false, false
			}
		}
		switch {
		case err == io.EOF:
			return nil
		case err != nil && !errors.Is(err, bufio.ErrBufferFull):
			return errBroken.With(err)
		}
	}
}
