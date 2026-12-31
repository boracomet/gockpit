package lists

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

const (
	mostBytes = 10 << 20
	batch     = 100
	sentLife  = 14 * 24 * time.Hour // so long a letter that comes back is still known
)

// Post hands a letter to the mail server. With verp every receiver gets it from an address of their own, so that a letter
// that comes back tells whom it was for. Refused are receivers the server does not want at all.
type Post func(from string, to []string, verp bool, raw []byte) (refused []string, err error)

// Never is a refusal that trying again does not change.
type Never struct{ Why string }

func (n *Never) Error() string { return n.Why }

// Deliver does what a letter to one of the addresses of a list asks for, and says in a few words what that was. After an
// error the mail server brings the same letter again.
func Deliver(home, sender, to string, in io.Reader, post Post) (string, error) {
	to = strings.ToLower(to)
	if sender = strings.ToLower(sender); sender == "mailer-daemon" { // how Postfix writes "nobody"
		sender = ""
	}
	local, domain, _ := strings.Cut(to, "@")
	local, extra, _ := strings.Cut(local, "+")
	word := ""
	for _, w := range core.ListWords {
		if rest, ok := strings.CutSuffix(local, "-"+w); ok {
			local, word = rest, w
		}
	}
	l, err := Open(home, local+"@"+domain)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(in, mostBytes+1))
	if err != nil {
		return "", err
	}
	large := len(raw) > mostBytes
	if large {
		_, _ = io.Copy(io.Discard, in)
	}
	m, err := read(raw)
	if err != nil {
		return "dropped: " + err.Error(), nil
	}
	if word == "bounce" {
		return l.back(sender, extra, m)
	}
	_, from := m.from()
	sure := m.proven(l.Host, sender, from)
	switch {
	case from == "" || sender == "":
		return "dropped: no sender", nil
	case m.robot():
		return "dropped: written by a program", nil
	case strings.EqualFold(m.get("x-spam"), "yes"):
		return "dropped: spam", nil
	case slices.Contains(core.ListNames(l.Name, l.Domain), from) || m.has("x-loop", l.address("")):
		return "dropped: from the list itself", nil
	}
	switch word {
	case "join":
		return l.join(from, sure, post)
	case "leave":
		return l.leave(from, sure, post)
	case "confirm":
		return l.confirm(from, sure, m, post)
	case "owner":
		return "", core.ErrNotFound // Postfix sends these on by itself
	}
	return l.write(from, sure, large, m, post)
}

func (l *letter) has(name, value string) bool {
	return slices.ContainsFunc(l.head, func(f field) bool {
		_, v, _ := strings.Cut(f.raw, ":")
		return f.name == name && strings.EqualFold(strings.TrimSpace(v), value)
	})
}

// tell sends a letter of the list itself.
func (l *List) tell(post Post, to, answer, subject, body string) error {
	refused, err := post(l.address("bounce"), []string{to}, false, l.note(to, l.address(answer), subject, body+"\n\n-- \n"+l.Title+"\n"+l.address("")+"\n"))
	if err == nil && len(refused) > 0 {
		err = &Never{"the mail server does not take " + to}
	}
	return err
}

// question asks somebody whether they really want this. The letter of a stranger never does anything by itself.
func (l *List) question(post Post, kind, to string, letter []byte, body string) (string, error) {
	token, err := l.newAsk(kind, to, letter)
	if err != nil {
		return "", err
	}
	if token == "" {
		return "asked a short while ago", nil
	}
	body += l.say("\n\nTo say yes, answer this letter and send it. Leave the subject as it is.\nIf this was not you, do nothing. The question ends in seven days.",
		"\n\nEvet demek için bu e-postayı yanıtlayıp gönderin. Konuyu değiştirmeyin.\nBu siz değilseniz hiçbir şey yapmayın. Soru yedi gün sonra kapanır.")
	if err := l.tell(post, to, "confirm", fmt.Sprintf(l.say("Please confirm: %s [%s]", "Lütfen onaylayın: %s [%s]"), l.Title, token), body); err != nil {
		l.forget(token) // else the second try would find it asked already
		return "", err
	}
	return "asked " + to + " to confirm", nil
}

func (l *List) join(from string, sure bool, post Post) (string, error) {
	all, err := l.members()
	if err != nil {
		return "", err
	}
	if i := find(all, from); i >= 0 && !all[i].Paused {
		if sure {
			return "on the list already", l.tell(post, from, "owner", l.say("You are on the list already", "Zaten listedesiniz"), fmt.Sprintf(l.say("%s is on the list already.", "%s zaten listede."), from))
		}
		return "on the list already", nil
	}
	if l.Closed {
		if sure {
			return "the list is closed", l.tell(post, from, "owner", l.say("This list is closed", "Bu liste kapalı"), fmt.Sprintf(l.say("Nobody can join %s by letter. Write to %s.", "%s listesine e-postayla katılınamaz. %s adresine yazın."), l.Title, l.address("owner")))
		}
		return "the list is closed", nil
	}
	return l.question(post, "join", from, nil, fmt.Sprintf(l.say("Somebody, probably you, wants letters of the list \"%s\" to come to %s.", "Birisi, büyük olasılıkla siz, \"%s\" listesinin e-postalarının %s adresine gelmesini istiyor."), l.Title, from))
}

func (l *List) leave(from string, sure bool, post Post) (string, error) {
	all, err := l.members()
	if err != nil {
		return "", err
	}
	if find(all, from) < 0 {
		if sure {
			return "not on the list", l.tell(post, from, "owner", l.say("You are not on the list", "Listede değilsiniz"), fmt.Sprintf(l.say("%s is not on the list. Perhaps the letters come to another address of yours: write from that one.", "%s listede yok. E-postalar belki başka bir adresinize geliyordur: o adresten yazın."), from))
		}
		return "not on the list", nil
	}
	if sure {
		return l.left(from, post)
	}
	return l.question(post, "leave", from, nil, fmt.Sprintf(l.say("Somebody, probably you, wants no more letters of the list \"%s\" to come to %s.", "Birisi, büyük olasılıkla siz, \"%s\" listesinin e-postalarının %s adresine artık gelmemesini istiyor."), l.Title, from))
}

func (l *List) left(address string, post Post) (string, error) {
	if _, err := l.People(core.ListChange{Address: l.address(""), Remove: []string{address}}); err != nil {
		return "", err
	}
	return address + " left", soft(l.tell(post, address, "owner", l.say("You have left the list", "Listeden ayrıldınız"), fmt.Sprintf(l.say("No more letters of \"%s\" come to %s.", "\"%s\" listesinin e-postaları artık %s adresine gelmeyecek."), l.Title, address)))
}

// soft forgets an error of a letter that only tells what is done already.
func soft(error) error { return nil }

var reQuestion = regexp.MustCompile(`\[([0-9a-f]{32})\]`)

func (l *List) confirm(from string, sure bool, m *letter, post Post) (string, error) {
	f := reQuestion.FindStringSubmatch(strings.ReplaceAll(m.subject(), " ", ""))
	if f == nil {
		return "no question in the subject", nil
	}
	asks, err := l.asks()
	if err != nil {
		return "", err
	}
	a, ok := asks[f[1]]
	if !ok {
		if sure {
			return "the question is closed", soft(l.tell(post, from, "owner", l.say("This question is closed", "Bu soru kapandı"), l.say("It was answered already or is older than seven days. Begin again if you still want it.", "Daha önce yanıtlandı ya da yedi günden eski. Hâlâ istiyorsanız yeniden başlayın.")))
		}
		return "the question is closed", nil
	}
	var said string
	switch a.Kind {
	case "join":
		if _, err := l.People(core.ListChange{Address: l.address(""), Add: []string{a.Address}}); err != nil {
			var e *core.Error
			if errors.As(err, &e) {
				l.forget(f[1])
				return "the list is full", soft(l.tell(post, a.Address, "owner", l.say("The list is full", "Liste dolu"), l.say(e.Msg.In("en"), e.Msg.In("tr"))))
			}
			return "", err
		}
		body := fmt.Sprintf(l.say("Letters of \"%s\" now come to %s.", "\"%s\" listesinin e-postaları artık %s adresine geliyor."), l.Title, a.Address)
		if l.Talk {
			body += fmt.Sprintf(l.say("\n\nWrite to everybody: %s", "\n\nHerkese yazmak için: %s"), l.address(""))
		}
		body += fmt.Sprintf(l.say("\nTo leave, send any letter to: %s", "\nAyrılmak için herhangi bir e-posta gönderin: %s"), l.address("leave"))
		said = a.Address + " joined"
		_ = soft(l.tell(post, a.Address, "owner", l.say("Welcome to the list", "Listeye hoş geldiniz"), body))
	case "leave":
		if said, err = l.left(a.Address, post); err != nil {
			return "", err
		}
	case "write":
		raw, err := os.ReadFile(filepath.Join(l.dir, asksDir, f[1]+".eml"))
		if err != nil {
			return "", err
		}
		m, err := read(raw)
		if err != nil {
			l.forget(f[1])
			return "dropped: " + err.Error(), nil
		}
		if said, err = l.spread(m, post); err != nil {
			return "", err
		}
	}
	l.forget(f[1])
	return said, nil
}

// write is a letter for everybody.
func (l *List) write(from string, sure, large bool, m *letter, post Post) (string, error) {
	if l.Talk && m.bulk() {
		return "dropped: from another list", nil
	}
	may := slices.Contains(l.Writers, from) || slices.Contains(l.Owners, from)
	if !may && l.Talk {
		all, err := l.members()
		if err != nil {
			return "", err
		}
		may = find(all, from) >= 0
	}
	no := func(said, why string) (string, error) {
		if !sure {
			return said, nil // the sender may be forged, and then somebody else would get the answer
		}
		return said, l.tell(post, from, "owner", l.say("Your letter did not go out", "E-postanız gönderilmedi"), fmt.Sprintf(l.say("Subject: %s\n\n%s", "Konu: %s\n\n%s"), core.Clip(m.subject(), 200), why))
	}
	switch {
	case !may && l.Talk && !l.Closed:
		return no("refused: not on the list", fmt.Sprintf(l.say("Only people on the list can write to it. To join, send any letter to: %s", "Listeye yalnızca üyeleri yazabilir. Katılmak için herhangi bir e-posta gönderin: %s"), l.address("join")))
	case !may && l.Talk:
		return no("refused: not on the list", l.say("Only people on the list can write to it.", "Listeye yalnızca üyeleri yazabilir."))
	case !may:
		return no("refused: may not write", l.say("Only a few people write to this list, and this address is not one of them.", "Bu listeye yalnızca birkaç kişi yazar, bu adres onlardan biri değil."))
	case large:
		return no("refused: too large", l.say("It is larger than 10 MB. Send a link instead of the file.", "10 MB'den büyük. Dosya yerine bağlantısını gönderin."))
	case !sure:
		return l.question(post, "write", from, m.bytes(), fmt.Sprintf(l.say("A letter in your name waits to go to everybody on \"%s\".\nSubject: %s", "Sizin adınıza bir e-posta \"%s\" listesindeki herkese gitmeyi bekliyor.\nKonu: %s"), l.Title, core.Clip(m.subject(), 200)))
	}
	return l.spread(m, post)
}

// sent is a letter on its way to everybody.
type sent struct {
	At    int64    `json:"at"`
	To    []string `json:"to,omitempty"` // who still has to get it
	Count int      `json:"count"`
}

// key gives letters a number that nobody else can guess and that is the same when the letter is brought again.
func (l *List) key(raw []byte) (string, error) {
	path := filepath.Join(l.dir, "key")
	k, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		k = []byte(random(32))
		err = l.putRaw("key", k)
	}
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, k)
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))[:12], nil
}

func (l *List) spread(m *letter, post Post) (string, error) {
	free, err := l.lock()
	if err != nil {
		return "", err
	}
	id, err := l.key(m.bytes())
	if err == nil {
		l.tidy()
	}
	free()
	if err != nil {
		return "", err
	}
	var s sent
	if err := l.get(outDir+"/"+id+".json", &s); errors.Is(err, fs.ErrNotExist) {
		all, err := l.members()
		if err != nil {
			return "", err
		}
		s.At = l.now().Unix()
		for _, p := range all {
			if !p.Paused {
				s.To = append(s.To, p.Address)
			}
		}
		s.Count = len(s.To)
		if err := l.put(outDir+"/"+id+".json", s); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	raw := l.dress(m)
	for len(s.To) > 0 {
		now := s.To[:min(batch, len(s.To))]
		refused, err := post(l.address("bounce+"+id), now, true, raw)
		if err != nil {
			return "", err
		}
		s.To = s.To[len(now):]
		if err := l.put(outDir+"/"+id+".json", s); err != nil {
			return "", err
		}
		for _, a := range refused {
			if _, err := l.bounced(a); err != nil {
				return "", err
			}
		}
	}
	return "sent to " + fmt.Sprint(s.Count), nil
}

// tidy forgets letters that are long gone.
func (l *List) tidy() {
	files, _ := os.ReadDir(filepath.Join(l.dir, outDir))
	for _, f := range files {
		if i, err := f.Info(); err == nil && l.now().Sub(i.ModTime()) > sentLife {
			_ = os.Remove(filepath.Join(l.dir, outDir, f.Name()))
		}
	}
}

var reSent = regexp.MustCompile(`^[0-9a-f]{12}$`)

// back is a letter that came back: extra is the number of the letter and whom it was for.
func (l *List) back(sender, extra string, m *letter) (string, error) {
	id, who, _ := strings.Cut(extra, "+")
	i := strings.LastIndex(who, "=")
	if sender != "" || i < 0 || !reSent.MatchString(id) {
		return "dropped", nil
	}
	if _, err := os.Stat(filepath.Join(l.dir, outDir, id+".json")); err != nil {
		return "dropped: from no letter of this list", nil
	}
	if !m.failed() {
		return "dropped: not final", nil
	}
	who = who[:i] + "@" + who[i+1:]
	paused, err := l.bounced(who)
	if err != nil {
		return "", err
	}
	if paused {
		return who + " is paused", nil
	}
	return "noted for " + who, nil
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var mailServer = "127.0.0.1:25"

// Local returns the way to the mail server of this machine.
func Local(host string) Post {
	return func(from string, to []string, verp bool, raw []byte) (refused []string, err error) {
		defer func() {
			var e *textproto.Error
			if errors.As(err, &e) && e.Code >= 500 {
				err = &Never{e.Error()}
			}
		}()
		conn, err := net.DialTimeout("tcp", mailServer, 30*time.Second)
		if err != nil {
			return nil, err
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Minute)) // nobody may keep a letter waiting for ever
		c, err := smtp.NewClient(conn, "127.0.0.1")
		if err != nil {
			return nil, err
		}
		defer c.Close()
		if err := c.Hello(host); err != nil {
			return nil, err
		}
		line := "MAIL FROM:<" + from + "> BODY=8BITMIME"
		if verp {
			line += " XVERP=+="
		}
		n, err := c.Text.Cmd("%s", line)
		if err != nil {
			return nil, err
		}
		c.Text.StartResponse(n)
		_, _, err = c.Text.ReadResponse(250)
		c.Text.EndResponse(n)
		if err != nil {
			return nil, err
		}
		for _, t := range to {
			err := c.Rcpt(t)
			var e *textproto.Error
			if errors.As(err, &e) && e.Code >= 500 {
				refused = append(refused, t)
			} else if err != nil {
				return nil, err
			}
		}
		if len(refused) == len(to) {
			return refused, c.Quit()
		}
		w, err := c.Data()
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(raw); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		_ = c.Quit()
		return refused, nil
	}
}
