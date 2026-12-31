package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/imap"
)

// Bringing the letters of a mailbox over from another provider. Nothing is changed there, and what is here already is not
// brought twice, so it can be done again: once before the domain moves and once after.

// Fetched is what came over.
type Fetched struct {
	Folders int   `json:"folders"`
	Letters int   `json:"letters"`
	Known   int   `json:"known"`  // were here already
	Failed  int   `json:"failed"` // this server did not take them
	Bytes   int64 `json:"bytes"`
}

const mostFetches = 4 // at the same time

var fetching = struct {
	sync.Mutex
	who map[string]bool
}{who: map[string]bool{}}

// Folders that every mailbox has go into the one that is here, whatever the other provider calls them.
var folderWords = map[string]string{
	"sent": "Sent", "sent items": "Sent", "sent messages": "Sent", "sent mail": "Sent", "sent-mail": "Sent", "gönderilmiş öğeler": "Sent", "gönderilmiş postalar": "Sent", "gönderilenler": "Sent", "gönderilmiş": "Sent", "giden": "Sent",
	"drafts": "Drafts", "draft": "Drafts", "taslaklar": "Drafts", "taslak": "Drafts",
	"trash": "Trash", "deleted items": "Trash", "deleted messages": "Trash", "deleted": "Trash", "bin": "Trash", "çöp kutusu": "Trash", "çöp": "Trash", "silinmiş öğeler": "Trash", "silinenler": "Trash",
	"junk": "Junk", "spam": "Junk", "junk e-mail": "Junk", "junk email": "Junk", "bulk mail": "Junk", "bulk": "Junk", "gereksiz": "Junk", "gereksiz e-posta": "Junk", "önemsiz": "Junk", "önemsiz e-posta": "Junk", "istenmeyen": "Junk",
	"archive": "Archive", "archives": "Archive", "arşiv": "Archive",
}

// way is one folder there and where its letters go here.
type way struct {
	from string
	to   string
	rest bool // only what is in no other folder: "All Mail" of Gmail
}

// waysFor plans it. The inbox comes first, the rest at the end.
func waysFor(all []imap.Folder, bins bool) (out []way) {
	for _, f := range all {
		if f.Has(`\noselect`) || f.Has(`\nonexistent`) || f.Has(`\flagged`) || f.Has(`\important`) {
			continue
		}
		w := way{from: f.Name}
		parts := []string{f.Name}
		if f.Delim != "" {
			parts = strings.Split(f.Name, f.Delim)
		}
		if len(parts) > 1 && (strings.EqualFold(parts[0], "INBOX") || parts[0] == "[Gmail]" || parts[0] == "[Google Mail]") {
			parts = parts[1:]
		}
		switch {
		case strings.EqualFold(f.Name, "INBOX"):
			w.to = "INBOX"
		case f.Has(`\sent`):
			w.to = "Sent"
		case f.Has(`\drafts`):
			w.to = "Drafts"
		case f.Has(`\trash`):
			w.to = "Trash"
		case f.Has(`\junk`):
			w.to = "Junk"
		case f.Has(`\all`):
			w.to, w.rest = "Archive", true
		case f.Has(`\archive`):
			w.to = "Archive"
		case len(parts) == 1:
			w.to = folderWords[strings.ToLower(strings.TrimSpace(imap.Plain(parts[0])))]
		}
		if (w.to == "Trash" || w.to == "Junk") && !bins {
			continue
		}
		if w.to == "" {
			for i, p := range parts {
				p = strings.Map(func(r rune) rune {
					if r < ' ' || r == 0x7f || strings.ContainsRune(`./\*%"`, r) {
						return '_'
					}
					return r
				}, strings.TrimSpace(p))
				if parts[i] = cmp.Or(p, "_"); parts[i][0] == '~' {
					parts[i] = "_" + parts[i]
				}
			}
			if w.to = strings.Join(parts, "/"); strings.EqualFold(w.to, "INBOX") {
				w.to = "INBOX_"
			}
		}
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b way) int {
		rank := func(w way) int {
			switch {
			case w.to == "INBOX":
				return 0
			case w.rest:
				return 2
			}
			return 1
		}
		return cmp.Compare(rank(a), rank(b))
	})
	return out
}

type letterMark [16]byte

// markOf knows a letter again. Most carry a number of their own.
func markOf(l imap.Letter) (m letterMark) {
	s := l.ID
	if len(s) < 5 {
		at, _ := time.Parse("_2-Jan-2006 15:04:05 -0700", l.Date)
		s = strconv.FormatInt(at.Unix(), 10) + " " + strconv.FormatInt(l.Size, 10)
	}
	h := sha256.Sum256([]byte(s))
	copy(m[:], h[:])
	return m
}

// keepFlags leaves the flags that mean something here.
func keepFlags(all []string) (out []string) {
	for _, f := range all {
		for _, k := range []string{`\Seen`, `\Answered`, `\Flagged`, `\Draft`, `$Forwarded`} {
			if strings.EqualFold(f, k) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// carrier brings letters from one mailbox into another.
type carrier struct {
	there, here func(context.Context) (*imap.Client, error)
	log         func(string)
	pause       time.Duration // before it connects again
	bins        bool
	got         Fetched
	seen        map[letterMark]bool // in all folders so far
	said        time.Time
}

var errBoxFull = errors.New("the mailbox is full")

func (c *carrier) run(ctx context.Context) error {
	c.seen = map[letterMark]bool{}
	var todo []way
	planned, at, tries := false, 0, 0
	for {
		before := c.got.Letters
		err := func() error {
			from, err := c.there(ctx)
			if err != nil {
				return err
			}
			defer from.Close()
			into, err := c.here(ctx)
			if err != nil {
				return err
			}
			defer into.Close()
			defer context.AfterFunc(ctx, func() { from.Close(); into.Close() })()
			if !planned {
				all, err := from.Folders()
				if err != nil {
					return err
				}
				todo, planned = waysFor(all, c.bins), true
			}
			for ; at < len(todo); at++ {
				if err := c.folder(from, into, todo[at]); err != nil {
					return err
				}
				tries = 0
			}
			return nil
		}()
		if err == nil || ctx.Err() != nil {
			return errors.Join(ctx.Err())
		}
		var clear *core.Error
		if errors.As(err, &clear) || errors.Is(err, errBoxFull) {
			return err
		}
		if c.got.Letters > before {
			tries = 0
		}
		if tries++; tries > 5 {
			return err
		}
		c.log("… " + core.Clip(err.Error(), 200))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.pause << tries):
		}
	}
}

func (c *carrier) say(name string, at, of int, now bool) {
	if now || time.Since(c.said) > 3*time.Second {
		c.said = time.Now()
		c.log(fmt.Sprintf("› %s  %d / %d", name, at, of))
	}
}

const atOnce = 500 // letters that are looked at together

func (c *carrier) folder(from, into *imap.Client, w way) error {
	name := core.Clip(imap.Plain(w.from), 100)
	n, err := from.Open(w.from, false)
	if no := (*imap.Refused)(nil); errors.As(err, &no) { // this one does not open, others may
		c.log("› " + name + ": " + no.Said)
		return nil
	}
	if err != nil || n == 0 {
		return err
	}
	if w.to != "INBOX" {
		if err := into.Make(w.to); err != nil {
			if no := (*imap.Refused)(nil); errors.As(err, &no) {
				c.log("› " + name + ": " + no.Said)
				c.got.Failed += n
				return nil
			}
			return err
		}
	}
	have, err := into.Open(w.to, true)
	if err != nil {
		return err
	}
	known := map[letterMark]bool{}
	for i := 1; i <= have; i += atOnce {
		all, err := into.Letters(i, min(i+atOnce-1, have))
		if err != nil {
			return err
		}
		for _, l := range all {
			known[markOf(l)] = true
		}
	}
	for i := 1; i <= n; i += atOnce {
		all, err := from.Letters(i, min(i+atOnce-1, n))
		if err != nil {
			return err
		}
		for k, l := range all {
			c.say(name, i+k, n, false)
			m := markOf(l)
			if slices.ContainsFunc(l.Flags, func(f string) bool { return strings.EqualFold(f, `\Deleted`) }) || w.rest && c.seen[m] {
				continue
			}
			c.seen[m] = true
			if known[m] {
				c.got.Known++
				continue
			}
			l.Flags = keepFlags(l.Flags)
			var no *imap.Refused
			err := from.Letter(l.UID, func(size int64, r io.Reader) error {
				err := into.Put(w.to, l, size, r)
				if errors.As(err, &no) {
					return nil // the rest of it is read and thrown away
				}
				if err == nil {
					c.got.Letters++
					c.got.Bytes += size
				}
				return err
			})
			switch {
			case no != nil && (strings.Contains(strings.ToUpper(no.Said), "QUOTA")):
				return errBoxFull
			case no != nil:
				c.got.Failed++
			case errors.Is(err, imap.ErrGone):
			case err != nil:
				return err
			}
			known[m] = true
		}
	}
	c.got.Folders++
	c.say(name, n, n, true)
	return nil
}

func (e *Engine) fetchMail(ctx context.Context, in core.MailFetch, log func(string)) (Fetched, error) {
	if err := in.Check(); err != nil {
		return Fetched{}, err
	}
	m, err := mailState()
	if err != nil {
		return Fetched{}, err
	}
	i := slices.IndexFunc(m.Boxes, func(b core.Mailbox) bool { return b.Address == in.Address })
	if i < 0 {
		return Fetched{}, core.ErrNotFound
	}
	if m.Boxes[i].Off {
		return Fetched{}, core.Conflict(core.T("This mailbox is off. Turn it on first.", "Bu posta kutusu kapalı. Önce açın."))
	}
	fetching.Lock()
	busy, many := fetching.who[in.Address], len(fetching.who) >= mostFetches
	if !busy && !many {
		fetching.who[in.Address] = true
	}
	fetching.Unlock()
	if busy {
		return Fetched{}, core.Conflict(core.T("Letters are being brought into this mailbox already.", "Bu posta kutusuna zaten posta getiriliyor."))
	}
	if many {
		return Fetched{}, core.Conflict(core.Tf("%d mailboxes are being filled at the moment. Wait until one is ready.", "Şu anda %d posta kutusu dolduruluyor. Birinin bitmesini bekleyin.", mostFetches))
	}
	defer func() {
		fetching.Lock()
		defer fetching.Unlock()
		delete(fetching.who, in.Address)
	}()
	c := &carrier{log: log, pause: time.Second, bins: in.All}
	c.there = func(ctx context.Context) (*imap.Client, error) {
		raw, err := reach(ctx, "host", in.Host, in.Port, in.Inside)
		if err != nil {
			if why := errors.Unwrap(err); why != nil && c.got.Letters+c.got.Known > 0 {
				return nil, why // it was there a moment ago, so it is worth another try
			}
			return nil, err
		}
		x, err := imap.New(ctx, raw, &tls.Config{ServerName: in.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: in.AnyCert}, in.Port == 993) //nolint:gosec // only when a person said so
		if err != nil {
			raw.Close()
			var bad *tls.CertificateVerificationError
			if errors.As(err, &bad) {
				return nil, notProven("host", in.Host, bad.Err)
			}
			return nil, err
		}
		if err := x.Login(in.User, in.Password); err != nil {
			x.Close()
			if no := (*imap.Refused)(nil); errors.As(err, &no) && c.got.Letters+c.got.Known == 0 {
				return nil, core.Bad("password", core.Tf("The old server does not take this user name or password. It says: %s", "Eski sunucu bu kullanıcı adını ya da parolayı kabul etmiyor. Dediği: %s", no.Said))
			}
			return nil, err
		}
		return x, nil
	}
	c.here = func(ctx context.Context) (*imap.Client, error) {
		m, err := mailState()
		if err != nil {
			return nil, err
		}
		e.mu.Lock()
		password, err := e.dayPassword(m, in.Address)
		e.mu.Unlock()
		if err != nil {
			return nil, err
		}
		raw, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", "127.0.0.1:143")
		if err != nil {
			return nil, err
		}
		x, err := imap.New(ctx, raw, nil, false)
		if err == nil {
			err = x.Login(in.Address, password)
		}
		if err != nil {
			raw.Close()
			return nil, err
		}
		return x, nil
	}
	err = c.run(ctx)
	var known *core.Error
	switch {
	case errors.Is(err, errBoxFull):
		err = core.Conflict(core.T("The mailbox is full. Make it larger, then start again: it goes on where it stopped.", "Posta kutusu doldu. Büyütün, sonra yeniden başlatın: kaldığı yerden sürer."))
	case err != nil && ctx.Err() == nil && !errors.As(err, &known):
		err = core.Conflict(core.Tf("The old server broke off: %s. Start again, it goes on where it stopped.", "Eski sunucu bağlantıyı kesti: %s. Yeniden başlatın, kaldığı yerden sürer.", core.Clip(err.Error(), 200))).With(err)
	}
	return c.got, err
}

// emptyMail deletes letters of a mailbox, never the mailbox itself.
func emptyMail(ctx context.Context, address, what string, days int) error {
	m, err := mailState()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(m.Boxes, func(b core.Mailbox) bool { return b.Address == address })
	if i < 0 {
		return core.ErrNotFound
	}
	if m.Boxes[i].Off {
		return core.Conflict(core.T("This mailbox is off. Turn it on first.", "Bu posta kutusu kapalı. Önce açın."))
	}
	var from []string
	which := []string{"all"}
	switch what {
	case "all":
		from = []string{"*"}
	case "spam":
		from = []string{"Junk", "Trash"}
	case "old":
		if days < 1 || days > 36500 {
			return core.Bad("days", core.T("Write a number of days.", "Bir gün sayısı yazın."))
		}
		from, which = []string{"*"}, []string{"before", strconv.Itoa(days) + "d"}
	default:
		return core.Bad("what", core.T("Choose one from the list.", "Listeden birini seçin."))
	}
	for _, f := range from {
		if err := run(ctx, "doveadm", append([]string{"expunge", "-u", address, "mailbox", f}, which...)...); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) fetchOps() {
	add(e, "mail.fetch", func(ctx context.Context, in core.MailFetch, log func(string)) (any, error) {
		return e.fetchMail(ctx, in, log)
	})
	add(e, "mail.empty", func(ctx context.Context, in struct {
		Address, What string
		Days          int
	}, _ func(string)) (any, error) {
		return nil, emptyMail(ctx, in.Address, in.What, in.Days)
	})
}
