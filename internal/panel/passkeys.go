package panel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// Passkeys let people in with the lock of their phone or computer. The device checks who holds it, so a passkey counts as
// both steps. It belongs to the one name it was made at.

// Passkey is one of them as its owner sees it.
type Passkey struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Host    string `json:"host"` // where it works
	Created int64  `json:"created"`
	Used    int64  `json:"used"`
}

const (
	mostPasskeys = 20
	questionLife = 5 * time.Minute
	mostOpen     = 4096 // questions nobody answered yet, about 200 bytes each
)

var (
	ruleAsk    = auth.Rule{Name: "ask", Free: 30, First: 2 * time.Second, Max: 5 * time.Minute, Forget: 10 * time.Minute}
	errPasskey = &core.Error{Status: 401, Code: "wrong_passkey", Msg: core.T("This passkey does not open an account here. Sign in with your password.", "Bu geçiş anahtarı burada bir hesap açmıyor. Parolanızla giriş yapın.")}
	errMade    = &core.Error{Status: 422, Code: "wrong_passkey", Msg: core.T("The passkey could not be saved. Please start again.", "Geçiş anahtarı kaydedilemedi. Lütfen yeniden başlayın.")}
	// errNoName says why there are no passkeys at an address of numbers.
	errNoName = core.Conflict(core.T("Browsers keep passkeys only for a name, and this page is open at a number. The administrator gives the server a name under Settings.", "Tarayıcılar geçiş anahtarını yalnızca bir ad için saklar; bu sayfa ise bir sayı adresinde açık. Yönetici, Ayarlar bölümünden sunucuya bir ad verir."))
)

// question is one the panel asked and waits for an answer to. It is good for one answer.
type question struct {
	user   int64  // who adds a passkey, 0 when somebody signs in
	handle string // the name of that person on their device
	host   string
	root   string // the session that wants to be root, see AskRoot: such an answer is good for nothing else
	until  time.Time
}

func random(n int) string {
	raw := make([]byte, n)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (p *Panel) askNew(q question) string {
	c := random(32)
	now := p.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.questions) >= mostOpen {
		oldest := ""
		for k, q := range p.questions {
			if q.until.Before(now) {
				delete(p.questions, k)
			} else if oldest == "" || q.until.Before(p.questions[oldest].until) {
				oldest = k
			}
		}
		if len(p.questions) >= mostOpen {
			delete(p.questions, oldest)
		}
	}
	q.until = now.Add(questionLife)
	p.questions[c] = q
	return c
}

// answered takes a question off the list, so that nobody answers it twice. It has to be the one that want describes.
func (p *Panel) answered(client string, want question) (challenge, handle string, ok bool) {
	c := auth.Challenge(client)
	p.mu.Lock()
	defer p.mu.Unlock()
	q, ok := p.questions[c]
	delete(p.questions, c)
	return c, q.handle, ok && q.user == want.user && q.host == want.host && q.root == want.root && p.Now().Before(q.until)
}

func (p *Panel) forgetQuestions() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, q := range p.questions {
		if q.until.Before(p.Now()) {
			delete(p.questions, k)
		}
	}
}

// CanPasskey tells whether browsers offer passkeys at this address: they want a name.
func (at Entrance) CanPasskey() bool {
	_, err := netip.ParseAddr(at.Host)
	return err != nil && at.Host != "" && (at.Host == "localhost" || strings.Contains(at.Host, "."))
}

// PasskeyQuestion is what a browser needs to use a passkey, or with User to make one.
type PasskeyQuestion struct {
	Challenge  string        `json:"challenge"`
	Host       string        `json:"host"`
	Timeout    int64         `json:"timeout"`
	Name       string        `json:"name,omitempty"` // of the panel
	Algorithms []int64       `json:"algorithms,omitempty"`
	User       *PasskeyOwner `json:"user,omitempty"`
	Have       []string      `json:"have,omitempty"` // those of this person at this address
}

type PasskeyOwner struct {
	ID    string `json:"id"` // says nothing about the person
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (p *Panel) Passkeys(ctx context.Context, u *User) ([]Passkey, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (k Passkey, err error) {
		return k, scan(&k.ID, &k.Name, &k.Host, &k.Created, &k.Used)
	}, `SELECT id, name, host, created, used FROM passkeys WHERE user = ? ORDER BY id`, u.ID)
}

// StartPasskey asks for the password and then lets the browser make a passkey.
func (p *Panel) StartPasskey(ctx context.Context, u *User, at Entrance, password string) (q PasskeyQuestion, err error) {
	if err := own(u); err != nil {
		return q, err
	}
	if !at.CanPasskey() {
		return q, errNoName
	}
	if err := p.Reauth(ctx, u, "password", password); err != nil {
		return q, err
	}
	type row struct{ host, credential, handle string }
	have, err := store.Query(ctx, p.DB, func(scan func(...any) error) (r row, err error) {
		return r, scan(&r.host, &r.credential, &r.handle)
	}, `SELECT host, credential, handle FROM passkeys WHERE user = ?`, u.ID)
	if err != nil {
		return q, err
	}
	if len(have) >= mostPasskeys {
		return q, core.Conflict(core.Tf("You have %d passkeys. Remove one you no longer use.", "%d geçiş anahtarınız var. Artık kullanmadığınız birini kaldırın.", len(have)))
	}
	handle := random(24)
	if len(have) > 0 { // one person has one name everywhere
		handle = have[0].handle
	}
	q = PasskeyQuestion{Challenge: p.askNew(question{user: u.ID, handle: handle, host: at.Host}), Host: at.Host, Timeout: questionLife.Milliseconds(), Name: at.Name, Algorithms: auth.Algorithms, User: &PasskeyOwner{ID: handle, Email: u.Email, Name: u.Name}}
	for _, r := range have {
		if r.host == at.Host {
			q.Have = append(q.Have, r.credential)
		}
	}
	return q, nil
}

// AddPasskey keeps a new passkey. Whoever had no second step before also gets recovery codes, which are returned.
func (p *Panel) AddPasskey(ctx context.Context, u *User, at Entrance, name string, m auth.Made) (codes []string, err error) {
	if err := own(u); err != nil {
		return nil, err
	}
	if name, err = core.Line("name", name, 100); err != nil {
		return nil, err
	}
	if name == "" {
		name = at.Host
	}
	c, handle, ok := p.answered(m.Client, question{user: u.ID, host: at.Host})
	if !ok {
		return nil, errMade
	}
	k, err := m.Check(c, at.Origin, at.Host)
	if err != nil {
		return nil, errMade.With(err)
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM passkeys WHERE credential = ?`, k.ID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return errMade
		}
		now, err := p.user(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		if now.Passkeys >= mostPasskeys {
			return errMade
		}
		if !now.TwoFactor {
			if codes, err = newCodes(ctx, tx, u.ID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO passkeys (user, host, credential, key, handle, count, name, created) VALUES (?,?,?,?,?,?,?,?)`,
			u.ID, at.Host, k.ID, base64.StdEncoding.EncodeToString(k.Key), handle, int64(k.Count), name, p.now())
		return err
	})
	if err != nil {
		return nil, err
	}
	p.Audit(ctx, u, "passkey.add", name)
	p.tell(ctx, u, Letter{Must: true, Subject: core.T("A passkey was added to your account", "Hesabınıza geçiş anahtarı eklendi"), Path: "/account", Button: core.T("Open my account", "Hesabımı aç"), Lines: []core.Text{
		core.Tf("It is called %q and was added from %s. It opens your account without the password.", "Adı %q, %s adresinden eklendi. Hesabınızı parola olmadan açar.", name, u.IP),
		core.T("If it was not you, remove it and change your password now.", "Bunu siz yapmadıysanız anahtarı kaldırın ve parolanızı hemen değiştirin."),
	}})
	return codes, nil
}

func (p *Panel) RenamePasskey(ctx context.Context, u *User, id int64, name string) error {
	if err := own(u); err != nil {
		return err
	}
	name, err := core.Line("name", name, 100)
	if err != nil || name == "" {
		return core.Bad("name", core.T("Give the passkey a name.", "Geçiş anahtarına bir ad verin."))
	}
	res, err := p.DB.ExecContext(ctx, `UPDATE passkeys SET name = ? WHERE id = ? AND user = ?`, name, id, u.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.ErrNotFound
	}
	return nil
}

func (p *Panel) RemovePasskey(ctx context.Context, u *User, id int64, password string) error {
	if err := p.Reauth(ctx, u, "password", password); err != nil {
		return err
	}
	if u.Passkeys <= 1 && !u.Phone && p.demanded(ctx, u) {
		return errDuty
	}
	name, last := "", false
	err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT name FROM passkeys WHERE id = ? AND user = ?`, id, u.ID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return core.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM passkeys WHERE id = ?`, id); err != nil {
			return err
		}
		last, err = tidyCodes(ctx, tx, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "passkey.remove", name)
	if last {
		p.offLetter(ctx, u)
	}
	return nil
}

// AskPasskey lets a browser show the passkeys it has for this address. half is the ticket of somebody whose first step went
// well: then only their own count. Otherwise nobody has said who they are yet.
func (p *Panel) AskPasskey(ctx context.Context, v Visit, half string) (PasskeyQuestion, error) {
	if !v.Entrance.CanPasskey() {
		return PasskeyQuestion{}, errNoName
	}
	if wait := p.limit.Take(ruleAsk, auth.Network(v.IP)); wait > 0 {
		return PasskeyQuestion{}, tooMany(wait)
	}
	q := PasskeyQuestion{Host: v.Entrance.Host, Timeout: questionLife.Milliseconds()}
	if half != "" {
		_, u, err := p.halfOf(ctx, v, half)
		if err != nil {
			return q, err
		}
		if q.Have, err = p.keysAt(ctx, &u, v.Entrance); err != nil {
			return q, err
		}
	}
	q.Challenge = p.askNew(question{host: v.Entrance.Host})
	return q, nil
}

// keysAt are the passkeys of somebody that work at this address.
func (p *Panel) keysAt(ctx context.Context, u *User, at Entrance) ([]string, error) {
	if !at.CanPasskey() {
		return nil, nil
	}
	return store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT credential FROM passkeys WHERE user = ? AND host = ?`, u.ID, at.Host)
}

// usePasskey finds out whose passkey signed the answer to want. All that is wrong looks the same from outside.
func (p *Panel) usePasskey(ctx context.Context, v Visit, s auth.Shown, want question) (user int64, err error) {
	want.host = v.Entrance.Host
	c, _, ok := p.answered(s.Client, want)
	if !ok {
		return 0, errPasskey
	}
	var id, count int64
	var key, handle, host string
	k := auth.Passkey{ID: s.ID}
	err = p.DB.QueryRowContext(ctx, `SELECT id, user, host, key, handle, count FROM passkeys WHERE credential = ?`, s.ID).Scan(&id, &user, &host, &key, &handle, &count)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (host != v.Entrance.Host || want.user != 0 && user != want.user || s.Handle != "" && s.Handle != handle) {
		return 0, errPasskey
	}
	if err != nil {
		return 0, err
	}
	if k.Key, err = base64.StdEncoding.DecodeString(key); err != nil {
		return 0, err
	}
	k.Count = uint32(count)
	next, err := s.Check(k, c, v.Entrance.Origin, v.Entrance.Host)
	if errors.Is(err, auth.ErrCopied) {
		if u, err := p.user(ctx, p.DB, user); err == nil {
			u.IP = v.IP
			p.Audit(ctx, &u, "login.copied", "")
		}
	}
	if err != nil {
		slog.Info("passkey refused", "why", err)
		return 0, errPasskey.With(err)
	}
	// Two answers at once cannot both count from the same number.
	res, err := p.DB.ExecContext(ctx, `UPDATE passkeys SET count = ?, used = ? WHERE id = ? AND (count < ? OR count = 0)`, int64(next), p.now(), id, int64(next))
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, errPasskey
	}
	return user, nil
}

// PasskeyIn opens a session for whoever holds a passkey. No password and no code are needed.
func (p *Panel) PasskeyIn(ctx context.Context, v Visit, s auth.Shown) (string, error) {
	net := auth.Network(v.IP)
	if wait := p.limit.Take(ruleNet, net); wait > 0 {
		return "", tooMany(wait)
	}
	id, err := p.usePasskey(ctx, v, s, question{})
	if err != nil {
		p.wrong(ctx, v.IP)
		return "", behind(ctx, err)
	}
	u, err := p.user(ctx, p.DB, id)
	if err != nil {
		return "", err
	}
	if !p.lets(ctx, &u, v) {
		p.wrong(ctx, v.IP)
		return "", behind(ctx, errPasskey)
	}
	if u.Suspended {
		return "", errPaused
	}
	p.limit.Reset(ruleNet, net)
	return p.enter(ctx, &u, v, "login.passkey")
}
