package core

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Language is one the panel can speak. English and Turkish stand beside each other in the code; the others lie in files of
// their own, words/de.txt for one, and a sentence they do not have is shown in English.
type Language struct{ Code, Name string }

var Languages = []Language{{"en", "English"}, {"tr", "Türkçe"}, {"de", "Deutsch"}, {"es", "Español"}}

// Locale finds the language somebody means: "de-AT,de;q=0.9" and "de_DE.UTF-8" are both "de". What the panel does not speak is "".
func Locale(wish string) string {
	for _, w := range strings.Split(wish, ",") {
		w = strings.ToLower(strings.TrimSpace(w))
		if len(w) > 2 && strings.ContainsRune("-_.;@", rune(w[2])) {
			w = w[:2]
		}
		for _, l := range Languages {
			if l.Code == w {
				return w
			}
		}
	}
	return ""
}

// The files stay where they are, in the program on the disk, and are searched there: a language nobody uses costs no memory,
// and one that is used only the pieces that were read. Every line is "English<tab>translation", in the order of the bytes.
//
//go:embed words/de.txt
var german string

//go:embed words/es.txt
var spanish string

func wordsOf(locale string) string {
	switch locale {
	case "de":
		return german
	case "es":
		return spanish
	}
	return ""
}

// Escaped and Plain write line ends and tabs in a way that fits into one line of such a file, and back.
var (
	Escaped = strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`)
	Plain   = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t")
)

// Word looks a sentence up in another language.
func Word(locale, en string) (string, bool) { return find(wordsOf(locale), en) }

func find(all, en string) (string, bool) {
	if strings.ContainsAny(en, "\\\n\t") {
		en = Escaped.Replace(en)
	}
	for lo, hi := 0, len(all); lo < hi; {
		mid := lo + strings.LastIndexByte(all[lo:lo+(hi-lo)/2], '\n') + 1 // the line in the middle begins here
		end := mid + strings.IndexByte(all[mid:hi], '\n')
		if end < mid {
			end = hi
		}
		key, said, _ := strings.Cut(all[mid:end], "\t")
		switch {
		case key == en:
			return Plain.Replace(said), true
		case key < en:
			lo = end + 1
		default:
			hi = mid
		}
	}
	return "", false
}

var reVerb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0]*\d*(?:\.\d+)?(?:\[(\d+)\])?([a-zA-Z%])`)

// verbs hands every place of a format to f, with the number of what belongs there, and puts in what f says.
func verbs(format string, f func(n int, verb string) string) string {
	next := 0
	return reVerb.ReplaceAllStringFunc(format, func(v string) string {
		if strings.HasSuffix(v, "%") {
			return "%"
		}
		m := reVerb.FindStringSubmatch(v)
		if at := m[1] + m[2]; at != "" {
			next, _ = strconv.Atoi(at)
			next--
			v = strings.Replace(v, "["+at+"]", "", 1)
		}
		next++
		return f(next-1, v)
	})
}

// Places names the places of a format in a fixed order: a translation has to have the same ones.
func Places(format string) string {
	var out []string
	verbs(format, func(n int, verb string) string { out = append(out, strconv.Itoa(n)+verb); return "" })
	slices.Sort(out)
	return strings.Join(slices.Compact(out), " ")
}

// keep writes down what a sentence was made of, so that it can be said in a language that is not known yet.
func keep(en string, args []any) string {
	said := make([]any, len(args)+1)
	said[0] = en
	verbs(en, func(n int, verb string) string {
		if n >= 0 && n < len(args) && said[n+1] == nil {
			if t, ok := args[n].(Text); ok {
				said[n+1] = t
			} else {
				said[n+1] = fmt.Sprintf(verb, args[n])
			}
		}
		return ""
	})
	b, err := json.Marshal(said)
	if err != nil {
		return ""
	}
	return string(b)
}

// other says a text in a language of the files.
func (t Text) other(locale string) string {
	if s, ok := Word(locale, t.EN); ok {
		return s
	}
	if t.Of == "" {
		return t.EN
	}
	var said []json.RawMessage
	var format string
	if json.Unmarshal([]byte(t.Of), &said) != nil || len(said) == 0 || json.Unmarshal(said[0], &format) != nil {
		return t.EN
	}
	args, more := make([]string, len(said)-1), false
	for n, raw := range said[1:] {
		var inner Text
		if json.Unmarshal(raw, &args[n]) != nil && json.Unmarshal(raw, &inner) == nil {
			args[n], more = inner.In(locale), true
		}
	}
	found, ok := Word(locale, format)
	if !ok {
		if !more {
			return t.EN
		}
		found = format
	}
	return verbs(found, func(n int, _ string) string {
		if n < 0 || n >= len(args) {
			return ""
		}
		return args[n]
	})
}
