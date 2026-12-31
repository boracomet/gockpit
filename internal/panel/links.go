package panel

import (
	"cmp"
	"context"
	"sync"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
)

// A link that opens an account once, for a program such as a shop where the customer has signed in already. It stands for
// the password and for nothing else: a second step is still asked for, and what needs the password later still needs it.

const linkLife = 2 * 60 // seconds

type links struct {
	mu   sync.Mutex
	open map[string]link // by the hash of the word in them
}

type link struct {
	user  int64
	mark  string // of the password: with another one the link is over
	until int64
	next  string // the page it leads to
}

// ErrLink answers a link that no longer opens anything.
var ErrLink = &core.Error{Status: 401, Code: "link_old", Msg: core.T("This link was used already or is too old. Sign in here, or go back and open it once more.", "Bu bağlantı kullanılmış ya da süresi dolmuş. Buradan giriş yapın ya da geri dönüp yeniden açın.")}

// SignInLink makes one for a customer or a reseller u looks after.
func (p *Panel) SignInLink(ctx context.Context, u *User, id int64) (string, error) {
	return p.signInLink(ctx, u, id, "/")
}

func (p *Panel) signInLink(ctx context.Context, u *User, id int64, next string) (string, error) {
	if u.Mate != nil {
		return "", errTeam // it opens a session that no longer says who of the team is behind it
	}
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return "", err
	}
	if u.By != nil || !u.Staff() || t.ID == u.ID || t.Role == Admin {
		return "", core.ErrDenied
	}
	if t.Suspended {
		return "", errPaused
	}
	word := core.Secret(32)
	l := &p.links
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open == nil {
		l.open = map[string]link{}
	}
	for k, x := range l.open {
		if x.until <= p.now() || x.user == t.ID { // the newest one counts
			delete(l.open, k)
		}
	}
	l.open[auth.HashToken(word)] = link{t.ID, passwordMark(&t), p.now() + linkLife, next}
	p.Audit(ctx, u, "login.link_made", t.Email)
	home, _ := p.leadTo(ctx, t.ID)
	return p.Scheme + "://" + home + "/login/link?word=" + word, nil
}

// LinkFor says whom a link opens and where it leads, without using it up.
func (p *Panel) LinkFor(word string) (user int64, next string) {
	p.links.mu.Lock()
	defer p.links.mu.Unlock()
	if x := p.links.open[auth.HashToken(word)]; x.until > p.now() {
		return x.user, cmp.Or(x.next, "/")
	}
	return 0, ""
}

// ByLink signs in with a link. It works once, whatever comes of it.
func (p *Panel) ByLink(ctx context.Context, v Visit, word string) (a Arrival, err error) {
	if wait := p.limit.Take(ruleNet, auth.Network(v.IP)); wait > 0 {
		return a, tooMany(wait)
	}
	h := auth.HashToken(word)
	p.links.mu.Lock()
	x := p.links.open[h]
	delete(p.links.open, h)
	p.links.mu.Unlock()
	if x.until <= p.now() {
		p.wrong(ctx, v.IP)
		return a, behind(ctx, ErrLink)
	}
	u, err := p.user(ctx, p.DB, x.user)
	switch {
	case err != nil:
		return a, behind(ctx, ErrLink)
	case u.Role == Admin || passwordMark(&u) != x.mark || !p.lets(ctx, &u, v):
		return a, behind(ctx, ErrLink)
	case u.Suspended:
		return a, errPaused
	}
	p.limit.Reset(ruleNet, auth.Network(v.IP))
	if u.TwoFactor {
		a.Half, err = p.sealTicket(ticket{Entrance: v.Entrance.ID, User: u.ID, Mark: x.mark, Next: x.next, Second: true, How: "login.link"})
		return a, err
	}
	a.Next = x.next
	a.Token, err = p.enter(ctx, &u, v, "login.link")
	return a, err
}

// Called is how somebody is called where more than one person could be meant.
func (p *Panel) Called(ctx context.Context, id int64) string {
	u, err := p.user(ctx, p.DB, id)
	if err != nil {
		return ""
	}
	return cmp.Or(u.Name, u.Email)
}
