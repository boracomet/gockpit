package panel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/wire"
)

// ShellPlace is where a terminal opens: one website, everything of one person, or a whole server as root.
type ShellPlace struct{ Site, Person, Server int64 }

const (
	termsEach = 4                // for one person at the same time
	termsAll  = 40               // for everybody together
	termIdle  = 30 * time.Minute // nothing typed and nothing shown
	termAlone = 4 * time.Hour    // nothing typed, whatever a program shows
	termLook  = 5 * time.Second  // how often it is checked whether they may stay
	wordLife  = time.Minute      // from the password to the terminal as root
)

var (
	errNoShell   = &core.Error{Status: 403, Code: "no_terminal", Msg: core.T("The terminal is not switched on for this account. Your provider can switch it on.", "Bu hesapta terminal açık değil. Hizmet sağlayıcınız açabilir.")}
	errPerson    = &core.Error{Status: 403, Code: "denied", Msg: core.T("Only a person who is signed in can open a terminal. An app password cannot.", "Terminali yalnızca giriş yapmış bir kişi açabilir. Uygulama parolası açamaz.")}
	errAgain     = &core.Error{Status: 403, Code: "password_needed", Msg: core.T("Enter your password again to open a terminal as root.", "Root terminali açmak için parolanızı yeniden girin.")}
	errNoKeyHere = core.Conflict(core.T("None of your passkeys works at this address. Enter your password.", "Geçiş anahtarlarınızın hiçbiri bu adreste çalışmıyor. Parolanızı girin."))
	errKeyRoot   = &core.Error{Status: 422, Code: "wrong_passkey", Msg: core.T("The passkey was not accepted. Try again or enter your password.", "Geçiş anahtarı kabul edilmedi. Yeniden deneyin ya da parolanızı girin.")}
	errMany      = core.Conflict(core.Tf("You already have %d open terminals. Close one first.", "Zaten %d açık terminaliniz var. Önce birini kapatın.", termsEach))
	errFullUp    = core.Conflict(core.T("Too many terminals are open right now. Please try again later.", "Şu anda çok fazla terminal açık. Lütfen daha sonra deneyin."))

	whyIdle  = core.T("Closed, because nothing happened here for a while.", "Bir süredir hiçbir şey olmadığı için kapandı.")
	whyRight = core.T("Closed, because you are no longer signed in or may no longer use the terminal.", "Oturumunuz bittiği ya da terminal izniniz kalmadığı için kapandı.")
	whyMove  = core.T("Closed, because the account is moving to another server. Open it again in a few minutes.", "Hesap başka bir sunucuya taşındığı için kapandı. Birkaç dakika sonra yeniden açın.")
	whyStop  = core.T("Closed, because the panel is restarting.", "Panel yeniden başladığı için kapandı.")
)

// Term is a terminal somebody has open.
type Term struct {
	*wire.Stream
	Title string

	p     *Panel
	u     User
	at    ShellPlace
	began time.Time
	typed atomic.Int64
	shown atomic.Int64
	once  sync.Once
	over  chan struct{}
	why   core.Text
}

// Over is closed when the panel ends the terminal by itself. Why says the reason then.
func (t *Term) Over() <-chan struct{} { return t.over }

func (t *Term) Why() core.Text {
	select {
	case <-t.over:
		return t.why
	default:
		return core.Text{}
	}
}

func (t *Term) end(why core.Text) { t.once.Do(func() { t.why = why; close(t.over) }) }

// Typed and Shown note that the terminal is in use.
func (t *Term) Typed() { t.typed.Store(t.p.now()) }
func (t *Term) Shown() { t.shown.Store(t.p.now()) }

// Close ends the terminal with everything that runs in it.
func (t *Term) Close() {
	defer t.p.running.Done()
	_ = t.Stream.Close()
	t.p.terms.drop(t)
	d := t.p.Now().Sub(t.began).Round(time.Second)
	t.p.Audit(t.p.life, &t.u, "terminal.close", fmt.Sprintf("%s · %d:%02d:%02d", t.Title, int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60))
}

type terms struct {
	mu    sync.Mutex
	open  map[*Term]struct{}
	words map[string]word
}

// word lets somebody who just gave the password open one terminal as root.
type word struct {
	session string
	server  int64
	until   int64
}

func (l *terms) add(t *Term) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for x := range l.open {
		if x.u.Self().ID == t.u.Self().ID {
			n++
		}
	}
	if n >= termsEach {
		return errMany
	}
	if len(l.open) >= termsAll {
		return errFullUp
	}
	if l.open == nil {
		l.open = map[*Term]struct{}{}
	}
	l.open[t] = struct{}{}
	if len(l.open) == 1 {
		go t.p.watchTerms()
	}
	return nil
}

func (l *terms) drop(t *Term) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.open, t)
}

func (l *terms) all() []*Term {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]*Term, 0, len(l.open))
	for t := range l.open {
		out = append(out, t)
	}
	return out
}

// watchTerms runs while a terminal is open.
func (p *Panel) watchTerms() {
	t := time.NewTicker(termLook)
	defer t.Stop()
	for {
		select {
		case <-p.life.Done():
			for _, x := range p.terms.all() {
				x.end(whyStop)
			}
			return
		case <-t.C:
		}
		p.CheckTerms(p.life)
		p.terms.mu.Lock()
		none := len(p.terms.open) == 0
		p.terms.mu.Unlock()
		if none {
			return
		}
	}
}

// CheckTerms ends the terminals of everybody who may not have one any more. It runs now and then, and right after
// something changed that could matter: a sign-out, a pause, another package.
func (p *Panel) CheckTerms(ctx context.Context) {
	all := p.terms.all()
	if len(all) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	now := p.now()
	for _, t := range all {
		typed := max(t.typed.Load(), t.began.Unix())
		if now-max(typed, t.shown.Load()) > int64(termIdle.Seconds()) || now-typed > int64(termAlone.Seconds()) {
			t.end(whyIdle)
			continue
		}
		var no *core.Error
		if err := p.mayStay(ctx, t, typed); errors.Is(err, errAway) {
			t.end(whyMove)
		} else if errors.As(err, &no) {
			t.end(whyRight)
		} else if err != nil {
			slog.Error("terminal not checked", "err", err)
		}
	}
}

func (p *Panel) mayStay(ctx context.Context, t *Term, typed int64) error {
	var u *User
	if t.u.Session != "" {
		s, seen, err := p.session(ctx, t.u.Session, t.u.IP)
		if err != nil {
			return err
		}
		if typed-seen > 60 { // whoever types is there, even if no page is opened
			_, _ = p.DB.ExecContext(ctx, `UPDATE sessions SET seen = ? WHERE hash = ?`, typed, t.u.Session)
		}
		u = s
	} else { // the command line on the server
		s, err := p.user(ctx, p.DB, t.u.Self().ID)
		if err != nil {
			return err
		}
		if s.Suspended {
			return errPaused
		}
		s.IP = t.u.IP
		if u, err = p.Acting(ctx, &s); err != nil {
			return err
		}
		u.Here = t.u.Here
	}
	if p.Owes(ctx, u) { // a second step is demanded since then
		return core.ErrDenied
	}
	_, err := p.spot(ctx, u, t.at)
	return err
}

// spot is a place somebody may open a terminal in.
type spot struct {
	title  string
	server int64
	owner  *User // nil for a whole server
	spec   engine.Term
}

func (p *Panel) spot(ctx context.Context, u *User, at ShellPlace) (s spot, err error) {
	// Either somebody is signed in, or it is the command line on the server itself.
	if u.Via != "" || u.ReadOnly || u.Session == "" && u.IP != "terminal" {
		return s, errPerson
	}
	if at.Server != 0 {
		if u.Role != Admin || u.By != nil || u.Mate != nil { // root could give itself every right
			return s, core.ErrDenied
		}
		v, err := p.Server(ctx, at.Server)
		return spot{title: "root@" + v.Name, server: v.ID, spec: engine.Term{Root: true}}, err
	}
	if !u.May(PartTerminal) || at.Site == 0 && u.only("") != "" { // whoever looks after single websites has a terminal in those
		return s, ErrPart
	}
	var o User
	if at.Site != 0 {
		v, err := p.Site(ctx, u, at.Site)
		if err != nil {
			return s, err
		}
		if o, err = p.user(ctx, p.DB, v.User); err != nil {
			return s, err
		}
		s = spot{title: v.Title(), server: v.Server, spec: engine.Term{Site: v.ID}}
	} else {
		if o, err = p.Person(ctx, u, at.Person); err != nil {
			return s, err
		}
		s = spot{title: o.Account, server: o.Server, spec: engine.Term{Account: o.Account}}
	}
	s.owner = &o
	if err := p.Away(ctx, o.ID); err != nil {
		return s, err
	}
	if u.Role != Admin {
		if !o.Limits.Shell {
			return s, errNoShell
		}
		if o.Suspended {
			return s, errPaused
		}
	}
	return s, nil
}

// MayTerm tells whether u may open a terminal there, and what the place is called.
func (p *Panel) MayTerm(ctx context.Context, u *User, at ShellPlace) (string, error) {
	s, err := p.spot(ctx, u, at)
	return s.title, err
}

// AskRoot lets the browser show a passkey instead of the password, for people who sign in without one. The device checks
// again who holds it, and only the session that asked can use the answer.
func (p *Panel) AskRoot(ctx context.Context, u *User, v Visit, server int64) (q PasskeyQuestion, err error) {
	if _, err := p.spot(ctx, u, ShellPlace{Server: server}); err != nil {
		return q, err
	}
	if wait := p.limit.Take(ruleAsk, auth.Network(v.IP)); wait > 0 {
		return q, tooMany(wait)
	}
	q = PasskeyQuestion{Host: v.Entrance.Host, Timeout: questionLife.Milliseconds()}
	if q.Have, err = p.keysAt(ctx, u, v.Entrance); err != nil {
		return q, err
	}
	if len(q.Have) == 0 {
		return q, errNoKeyHere
	}
	q.Challenge = p.askNew(question{user: u.ID, host: v.Entrance.Host, root: u.Session})
	return q, nil
}

// RootWays tells whether a passkey opens a terminal as root at this address, and otherwise whether somebody signs in
// without the password and so may not know it.
func (p *Panel) RootWays(ctx context.Context, u *User, at Entrance) (key, lost bool) {
	have, err := p.keysAt(ctx, u, at)
	if key = err == nil && len(have) > 0; key {
		return true, false
	}
	return false, u.Passkeys > 0 || p.GoogleLinkOf(ctx, u) != nil
}

// RootWord asks for the password or a passkey and gives out a word that opens one terminal as root, within a minute and
// only in the same session.
func (p *Panel) RootWord(ctx context.Context, u *User, v Visit, server int64, password string, key *auth.Shown) (string, error) {
	if _, err := p.spot(ctx, u, ShellPlace{Server: server}); err != nil {
		return "", err
	}
	err := error(nil)
	if key == nil {
		err = p.Reauth(ctx, u, "password", password)
	} else if _, err = p.usePasskey(ctx, v, *key, question{user: u.ID, root: u.Session}); core.AsError(err).Code == errPasskey.Code {
		err = errKeyRoot.With(err)
	}
	if err != nil {
		p.Audit(ctx, u, "terminal.wrong", "")
		return "", err
	}
	w := core.Secret(24)
	p.terms.mu.Lock()
	defer p.terms.mu.Unlock()
	for k, x := range p.terms.words {
		if x.until < p.now() {
			delete(p.terms.words, k)
		}
	}
	if p.terms.words == nil {
		p.terms.words = map[string]word{}
	}
	p.terms.words[w] = word{u.Session, server, p.now() + int64(wordLife.Seconds())}
	return w, nil
}

func (p *Panel) takeWord(u *User, server int64, w string) bool {
	p.terms.mu.Lock()
	defer p.terms.mu.Unlock()
	x, ok := p.terms.words[w]
	delete(p.terms.words, w)
	return ok && x.session == u.Session && x.server == server && x.until >= p.now()
}

// OpenTerm opens a terminal. Whoever gets one has to close it.
func (p *Panel) OpenTerm(ctx context.Context, u *User, at ShellPlace, w string, size engine.Window) (*Term, error) {
	s, err := p.spot(ctx, u, at)
	if err != nil {
		return nil, err
	}
	if at.Server != 0 && !u.Here && !p.takeWord(u, at.Server, w) {
		return nil, errAgain
	}
	c, err := p.Engine(ctx, s.server)
	if err != nil {
		return nil, err
	}
	t := &Term{Title: s.title, p: p, u: *u, at: at, began: p.Now(), over: make(chan struct{})}
	if err := p.terms.add(t); err != nil {
		return nil, err
	}
	if s.owner != nil && !s.owner.ready { // nobody has made a website there yet
		err = p.putAccount(ctx, s.owner, "")
	}
	if err == nil {
		s.spec.Window = size
		t.Stream, err = c.Stream(ctx, "term.open", s.spec)
	}
	if err != nil {
		p.terms.drop(t)
		return nil, err
	}
	p.running.Add(1)
	p.Audit(ctx, u, "terminal.open", s.title)
	p.CheckTerms(ctx) // the right may have gone while it opened
	return t, nil
}
