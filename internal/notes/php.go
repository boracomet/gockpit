package notes

import (
	"strconv"
	"strings"
)

// plainPHP tells whether a text in the format of PHP's serialize holds only lists, words and numbers. Webmail reads its
// settings with unserialize, which would also build objects.
func plainPHP(s string) bool {
	if s == "" {
		return true
	}
	rest, ok := plainValue(s, 0)
	return ok && rest == ""
}

func plainValue(s string, depth int) (rest string, ok bool) {
	if depth > 50 || len(s) < 2 {
		return "", false
	}
	switch kind := s[:2]; kind {
	case "N;":
		return s[2:], true
	case "b:", "i:", "d:":
		v, rest, ok := strings.Cut(s[2:], ";")
		return rest, ok && v != "" && len(v) < 40 && strings.Trim(v, "0123456789+-.eEINFA") == ""
	case "s:", "a:":
		v, rest, ok := strings.Cut(s[2:], ":")
		n, err := strconv.Atoi(v)
		if !ok || err != nil || n < 0 || n > len(rest) {
			return "", false
		}
		if kind == "s:" {
			if len(rest) < n+3 || rest[0] != '"' || rest[n+1:n+3] != `";` {
				return "", false
			}
			return rest[n+3:], true
		}
		if rest, ok = strings.CutPrefix(rest, "{"); !ok {
			return "", false
		}
		for range 2 * n {
			if rest, ok = plainValue(rest, depth+1); !ok {
				return "", false
			}
		}
		return strings.CutPrefix(rest, "}")
	}
	return "", false
}
