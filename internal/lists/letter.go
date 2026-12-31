package lists

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/encoding/charmap"

	"github.com/boracomet/gockpit/internal/core"
)

// letter is a mail whose head can be changed without touching the rest.
type letter struct {
	head []field
	body []byte
}

type field struct {
	name string // in small letters
	raw  string // the whole field as it came, with its line ends
}

var errLetter = errors.New("not a letter")

func read(raw []byte) (*letter, error) {
	l := &letter{}
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	for len(raw) > 0 {
		line, rest, _ := bytes.Cut(raw, []byte("\n"))
		if raw = rest; len(line) == 0 {
			l.body = raw
			return l, nil
		}
		s := string(line) + "\r\n"
		if line[0] == ' ' || line[0] == '\t' {
			if len(l.head) == 0 {
				return nil, errLetter
			}
			l.head[len(l.head)-1].raw += s
			continue
		}
		name, _, ok := strings.Cut(string(line), ":")
		if !ok || strings.HasPrefix(name, "From ") {
			if len(l.head) == 0 {
				continue // the first line of an old mail folder
			}
			return nil, errLetter
		}
		if l.head = append(l.head, field{strings.ToLower(strings.TrimSpace(name)), s}); len(l.head) > 1000 {
			return nil, errLetter
		}
	}
	return l, nil
}

// get returns the first field with this name in one line.
func (l *letter) get(name string) string {
	for _, f := range l.head {
		if f.name == name {
			_, v, _ := strings.Cut(f.raw, ":")
			return strings.TrimSpace(strings.NewReplacer("\r\n", "", "\t", " ").Replace(v))
		}
	}
	return ""
}

func (l *letter) count(name string) (n int) {
	for _, f := range l.head {
		if f.name == name {
			n++
		}
	}
	return n
}

func (l *letter) bytes() []byte {
	var b bytes.Buffer
	for _, f := range l.head {
		b.WriteString(f.raw)
	}
	b.WriteString("\r\n")
	b.Write(bytes.ReplaceAll(l.body, []byte("\n"), []byte("\r\n")))
	return b.Bytes()
}

var words = mime.WordDecoder{CharsetReader: func(charset string, in io.Reader) (io.Reader, error) {
	for _, c := range []struct {
		names string
		table *charmap.Charmap
	}{{"iso-8859-9 latin5", charmap.ISO8859_9}, {"windows-1254 cp1254", charmap.Windows1254}, {"windows-1252 cp1252", charmap.Windows1252}, {"iso-8859-15", charmap.ISO8859_15}, {"iso-8859-2", charmap.ISO8859_2}, {"windows-1251", charmap.Windows1251}} {
		if slices.Contains(strings.Fields(c.names), strings.ToLower(charset)) {
			return c.table.NewDecoder().Reader(in), nil
		}
	}
	return charmap.ISO8859_1.NewDecoder().Reader(in), nil // better a wrong letter in a name than no name
}}

// from returns who wrote it. There has to be exactly one.
func (l *letter) from() (name, address string) {
	if l.count("from") != 1 {
		return "", ""
	}
	all, err := (&mail.AddressParser{WordDecoder: &words}).ParseList(l.get("from"))
	if err != nil || len(all) != 1 {
		return "", ""
	}
	if address, err = core.Email("from", all[0].Address); err != nil {
		return "", ""
	}
	return core.Clip(all[0].Name, 60), address
}

func (l *letter) subject() string {
	s, err := words.DecodeHeader(l.get("subject"))
	if err != nil {
		return l.get("subject")
	}
	return s
}

// robot says whether a program answered here, so that programs do not write to each other for ever.
func (l *letter) robot() bool {
	if a := strings.ToLower(l.get("auto-submitted")); a != "" && !strings.HasPrefix(a, "no") {
		return true
	}
	switch strings.ToLower(l.get("precedence")) {
	case "junk", "auto_reply":
		return true
	}
	return l.count("x-autoreply")+l.count("x-autorespond") > 0
}

func (l *letter) bulk() bool {
	p := strings.ToLower(l.get("precedence"))
	return p == "bulk" || p == "list" || l.count("list-id") > 0
}

// The mail server notes at the top what it found out about the sender. Notes of other servers do not count.
var (
	reFact   = regexp.MustCompile(`^([a-z]+)=([a-z]+)$`)
	reSafe   = regexp.MustCompile(`^[A-Za-z0-9.@_+=-]*$`)
	reQuoted = regexp.MustCompile(`^[A-Za-z0-9.@_+=/:-]$`)
)

// proven says whether the letter really comes from the address in its From.
func (l *letter) proven(host, sender, from string) bool {
	if from == "" || !reSafe.MatchString(sender) || !reSafe.MatchString(from) {
		return false
	}
	_, domain, _ := strings.Cut(from, "@")
	for _, f := range l.head {
		v, ok := ownNote(f.raw, host)
		if !ok {
			continue
		}
		text, ok := plain(v)
		if !ok {
			return false
		}
		parts := strings.Split(text, ";")
		for _, p := range parts[1:] {
			words := strings.Fields(strings.ToLower(p))
			if len(words) == 0 {
				continue
			}
			m := reFact.FindStringSubmatch(words[0])
			facts := map[string]string{}
			for _, w := range words[1:] {
				k, v, _ := strings.Cut(w, "=")
				if _, twice := facts[k]; twice {
					m = nil
				}
				facts[k] = v
			}
			if m == nil || m[2] != "pass" {
				continue
			}
			switch m[1] {
			case "dmarc":
				if facts["header.from"] == domain {
					return true
				}
			case "dkim":
				if d := facts["header.d"]; strings.Contains(d, ".") && (d == domain || strings.HasSuffix(domain, "."+d)) {
					return true
				}
			case "spf":
				if strings.EqualFold(facts["smtp.mailfrom"], sender) && strings.HasSuffix(strings.ToLower(sender), "@"+domain) {
					return true
				}
			case "auth":
				if strings.EqualFold(sender, from) {
					return true
				}
			}
		}
		return false // only the first note is the one of this server
	}
	return false
}

// ownNote returns what this server noted. It is as strict as the pattern with which Postfix takes such notes out of letters
// that bring them along (ownNotes in internal/engine/maillists.go): what is written any other way is not from here.
func ownNote(raw, host string) (string, bool) {
	const name = "authentication-results:"
	if len(raw) < len(name) || !strings.EqualFold(raw[:len(name)], name) {
		return "", false
	}
	raw = strings.TrimLeft(raw[len(name):], " \t\r\n")
	if len(raw) < len(host) || !strings.EqualFold(raw[:len(host)], host) {
		return "", false
	}
	raw = strings.TrimLeft(raw[len(host):], " \t\r\n")
	return raw, strings.HasPrefix(raw, ";")
}

// plain takes the comments and the quotes out of a field. The spam filter quotes what has a sign like / in it, as every
// other signature does. ok is false for anything that could hide something: between quotes stands only what means the same
// without them, and a space there becomes a line, so that it stays one word.
func plain(s string) (string, bool) {
	var b strings.Builder
	deep, quoted := 0, false
	for _, r := range s {
		switch {
		case r == '\\':
			return "", false
		case r == '"':
			quoted = !quoted
		case quoted:
			if r == ' ' {
				r = '_'
			}
			if !reQuoted.MatchString(string(r)) {
				return "", false
			}
			if deep == 0 {
				b.WriteRune(r)
			}
		case r == '(':
			deep++
		case r == ')':
			if deep--; deep < 0 {
				return "", false
			}
		case deep == 0:
			b.WriteRune(r)
		}
	}
	return b.String(), deep == 0 && !quoted
}

// away are fields that say something about the way so far, or would lead answers and receipts past the list.
var away = []string{
	"return-path", "delivered-to", "x-original-to", "envelope-to", "received", "authentication-results", "dkim-signature", "domainkey-signature", "received-spf", "arc-seal",
	"arc-message-signature", "arc-authentication-results", "from", "sender", "reply-to", "bcc", "resent-from", "resent-to", "resent-sender", "errors-to", "return-receipt-to",
	"disposition-notification-to", "x-confirm-reading-to", "precedence", "x-spam", "x-spam-level", "x-spam-status", "x-spam-flag", "x-spam-score", "x-spamd-bar", "x-spamd-result",
	"x-rspamd-server", "x-rspamd-queue-id", "x-loop", "mail-followup-to", "mail-reply-to", "x-original-sender",
}

func text(name, value string) field {
	value = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, value)
	return field{strings.ToLower(name), name + ": " + value + "\r\n"}
}

// id is what programs know the list by.
func (l *List) id() string { return l.Name + "." + l.Domain }

func (l *List) marks() []field {
	post := "<mailto:" + l.address("") + ">"
	if !l.Talk {
		post = "NO"
	}
	out := []field{
		text("List-Id", mime.QEncoding.Encode("utf-8", l.Title)+" <"+l.id()+">"), text("List-Post", post), text("List-Unsubscribe", "<mailto:"+l.address("leave")+"?subject=leave>"),
		text("List-Owner", "<mailto:"+l.address("owner")+">"), text("X-Loop", l.address("")),
	}
	if !l.Closed {
		out = append(out, text("List-Subscribe", "<mailto:"+l.address("join")+"?subject=join>"))
	}
	return out
}

// dress makes the letter one of the list. The writer stays in the name; with the address of the writer it would be taken
// for a forged one, for it does not come from their server.
func (l *List) dress(m *letter) []byte {
	name, from := m.from()
	if name == "" {
		name, _, _ = strings.Cut(from, "@")
	}
	subject := m.subject()
	head := []field{text("From", (&mail.Address{Name: name + " (" + l.Title + ")", Address: l.address("")}).String())}
	if l.Talk {
		head = append(head, text("Reply-To", "<"+l.address("")+">"))
	} else {
		head = append(head, text("Reply-To", "<"+l.address("owner")+">"))
	}
	seen := map[string]bool{}
	for _, f := range m.head {
		if slices.Contains(away, f.name) || strings.HasPrefix(f.name, "list-") {
			continue
		}
		if seen[f.name] && slices.Contains([]string{"subject", "message-id", "date", "to"}, f.name) {
			continue
		}
		seen[f.name] = true
		if f.name == "subject" && l.Tag && !strings.Contains(subject, "["+l.Title+"]") {
			_, rest, _ := strings.Cut(f.raw, ":")
			f.raw = "Subject: " + mime.QEncoding.Encode("utf-8", "["+l.Title+"]") + " " + strings.TrimLeft(rest, " \t")
		}
		head = append(head, f)
	}
	if !seen["subject"] && l.Tag {
		head = append(head, text("Subject", mime.QEncoding.Encode("utf-8", "["+l.Title+"]")))
	}
	if !seen["message-id"] {
		head = append(head, text("Message-ID", l.messageID()))
	}
	if !seen["date"] {
		head = append(head, text("Date", l.now().Format(time.RFC1123Z)))
	}
	if !seen["to"] {
		head = append(head, text("To", "<"+l.address("")+">"))
	}
	head = append(head, l.marks()...)
	head = append(head, text("Precedence", "list"))
	return (&letter{head, m.body}).bytes()
}

func (l *List) messageID() string { return "<" + random(12) + "@" + l.Domain + ">" }

// note is a letter the list writes itself. answer is where answers go.
func (l *List) note(to, answer, subject, body string) []byte {
	var b bytes.Buffer
	w := quotedprintable.NewWriter(&b)
	_, _ = io.WriteString(w, strings.ReplaceAll(body, "\n", "\r\n"))
	_ = w.Close()
	m := letter{head: []field{
		text("From", (&mail.Address{Name: l.Title, Address: answer}).String()), text("To", "<"+to+">"), text("Subject", mime.QEncoding.Encode("utf-8", subject)),
		text("Date", l.now().Format(time.RFC1123Z)), text("Message-ID", l.messageID()), text("Auto-Submitted", "auto-replied"), text("X-Loop", l.address("")),
		text("MIME-Version", "1.0"), text("Content-Type", "text/plain; charset=utf-8"), text("Content-Transfer-Encoding", "quoted-printable"),
	}}
	return append(m.bytes(), b.Bytes()...)
}

func (l *List) say(en, tr string) string {
	if l.Lang == "tr" {
		return tr
	}
	return en
}

// failed says whether this is the news that a letter could not be delivered for good.
func (l *letter) failed() bool {
	kind, params, err := mime.ParseMediaType(l.get("content-type"))
	if err != nil || kind != "multipart/report" {
		return false
	}
	parts := multipart.NewReader(bytes.NewReader(l.body), params["boundary"])
	for range 10 {
		p, err := parts.NextPart()
		if err != nil {
			return false
		}
		if k, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type")); k != "message/delivery-status" && k != "message/global-delivery-status" {
			continue
		}
		var in io.Reader = io.LimitReader(p, 64<<10)
		if strings.EqualFold(p.Header.Get("Content-Transfer-Encoding"), "base64") {
			in = base64.NewDecoder(base64.StdEncoding, in)
		}
		action, status := false, false
		for s := bufio.NewScanner(in); s.Scan(); {
			k, v, _ := strings.Cut(strings.ToLower(s.Text()), ":")
			v = strings.TrimSpace(v)
			action = action || k == "action" && strings.HasPrefix(v, "failed")
			status = status || k == "status" && strings.HasPrefix(v, "5")
		}
		return action && status
	}
	return false
}
