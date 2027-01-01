package panel

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

const sessionLife = 72 * time.Hour // without a visit

var (
	ruleNet     = auth.Rule{Name: "net", Free: 10, First: 2 * time.Second, Max: 15 * time.Minute, Forget: time.Hour}
	rulePerson  = auth.Rule{Name: "person", Free: 5, First: 2 * time.Second, Max: 10 * time.Minute, Forget: time.Hour}
	ruleCode    = auth.Rule{Name: "code", Free: 5, First: 5 * time.Second, Max: 30 * time.Minute, Forget: 6 * time.Hour}
	errWrong    = &core.Error{Status: 401, Code: "wrong_login", Field: "password", Msg: core.T("The e-mail address or the password is not right.", "E-posta adresi ya da parola yanlış.")}
	errPaused   = &core.Error{Status: 403, Code: "paused", Msg: core.T("This account is paused. Please contact your provider.", "Bu hesap duraklatılmış. Lütfen hizmet sağlayıcınıza ulaşın.")}
	errNeedCode = &core.Error{Status: 401, Code: "code_needed", Field: "code", Msg: core.T("Enter the six digits from your authenticator app.", "Doğrulama uygulamanızdaki altı haneyi yazın.")}
	errCode     = &core.Error{Status: 401, Code: "wrong_code", Field: "code", Msg: core.T("This code is not right or was used already.", "Bu kod yanlış ya da daha önce kullanılmış.")}
)

func tooMany(wait time.Duration) error {
	e := *core.ErrTooMany
	s := int(wait.Seconds()) + 1
	e.Msg = core.Tf("Too many attempts. Please wait %d seconds.", "Çok fazla deneme yapıldı. Lütfen %d saniye bekleyin.", s)
	return &e
}

// Login is what the sign-in page sends. Code is a number of the authenticator app or a recovery code; Key is a passkey
// as the second step.
type Login struct {
	Email, Password, Code string
	Key                   *auth.Shown
	Next                  string // the page they wanted to see
}

// NeedSecond asks for the second step and says what the person has.
type NeedSecond struct {
	Why     *core.Error
	Phone   bool   // an authenticator app
	Passkey bool   // one that works at this address
	Half    string // remembers that the first step went well, see FinishHalf
}

func (n *NeedSecond) Error() string { return n.Why.Error() }
func (n *NeedSecond) Unwrap() error { return n.Why }

func (p *Panel) need(ctx context.Context, u *User, at Entrance) *NeedSecond {
	n := &NeedSecond{Why: errNeedCode, Phone: u.Phone}
	if u.Passkeys == 0 {
		return n
	}
	all, _ := p.Passkeys(ctx, u)
	n.Passkey = at.CanPasskey() && slices.ContainsFunc(all, func(k Passkey) bool { return k.Host == at.Host })
	if u.Phone || len(all) == 0 {
		return n
	}
	e := *errNeedCode
	if e.Msg = core.T("Now use your passkey, or one of your recovery codes.", "Şimdi geçiş anahtarınızı ya da kurtarma kodlarınızdan birini kullanın."); !n.Passkey {
		e.Msg = core.Tf("Your passkey works at %s. Sign in there, or use one of your recovery codes.", "Geçiş anahtarınız %s adresinde çalışır. Oradan giriş yapın ya da bir kurtarma kodu kullanın.", all[0].Host)
	}
	n.Why = &e
	return n
}

// SignIn checks somebody and opens a session. Whoever does not belong to the address they came to is unknown there.
func (p *Panel) SignIn(ctx context.Context, v Visit, in Login) (string, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	net := auth.Network(v.IP)
	for _, x := range []struct {
		r   auth.Rule
		who string
	}{{ruleNet, net}, {rulePerson, email}} {
		if wait := p.limit.Take(x.r, x.who); wait > 0 {
			return "", tooMany(wait)
		}
	}
	u, err := scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, email).Scan)
	if err == nil && u.OfAdmin() && Outside(ctx) { // nobody learns here whether the password was right
		p.keptOut(ctx, &u, v)
		err = core.ErrNotFound
	}
	if errors.Is(err, core.ErrNotFound) || err == nil && !v.Entrance.Welcomes(&u) {
		if err := p.hasher.Waste(ctx, in.Password); err != nil {
			return "", err
		}
		p.wrong(ctx, v.IP)
		return "", wrongLogin(ctx)
	}
	if err != nil {
		return "", err
	}
	u.IP = v.IP
	ok, stale, err := p.hasher.Verify(ctx, in.Password, u.password)
	if err != nil {
		return "", err
	}
	if !ok {
		p.wrong(ctx, v.IP)
		p.Audit(ctx, &u, "login.wrong", "")
		return "", wrongLogin(ctx)
	}
	if stale {
		if h, err := p.hasher.Hash(ctx, in.Password); err == nil {
			if _, err := p.DB.ExecContext(ctx, `UPDATE users SET password = ? WHERE id = ?`, h, u.ID); err == nil {
				u.password = h
			}
		}
	}
	if u.Suspended {
		return "", errPaused
	}
	if u.TwoFactor {
		if in.Code == "" && in.Key == nil {
			p.limit.Refund(ruleNet, net)
			p.limit.Refund(rulePerson, email)
			n := p.need(ctx, &u, v.Entrance)
			if n.Half, err = p.sealTicket(ticket{Entrance: v.Entrance.ID, User: u.ID, Mark: passwordMark(&u), Next: in.Next, Second: true, How: "login"}); err != nil {
				return "", err
			}
			return "", n
		}
		if err := p.second(ctx, &u, v, in.Code, in.Key); err != nil {
			return "", err
		}
	}
	p.limit.Reset(rulePerson, email)
	p.limit.Reset(ruleNet, net)
	return p.enter(ctx, &u, v, "login")
}

// passwordMark changes with the password, so that a new one also ends what began with the old one.
func passwordMark(u *User) string {
	sum := sha256.Sum256([]byte("half:" + u.password))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// second checks the second step: a passkey of the same person, or a code.
func (p *Panel) second(ctx context.Context, u *User, v Visit, code string, key *auth.Shown) error {
	if key != nil {
		id, err := p.usePasskey(ctx, v, *key, question{})
		if err == nil && id != u.ID {
			err = errPasskey
		}
		if err != nil {
			p.wrong(ctx, v.IP)
		}
		return err
	}
	if code == "" {
		return p.need(ctx, u, v.Entrance)
	}
	if wait := p.limit.Take(ruleCode, u.Email); wait > 0 {
		return tooMany(wait)
	}
	if err := p.useCode(ctx, u, code); err != nil {
		p.wrong(ctx, v.IP)
		return err
	}
	p.limit.Reset(ruleCode, u.Email)
	return nil
}

// lets tells whether somebody may sign in where they are: an address of a reseller is for their people, and administrators
// need the VPN while the door is closed. Every way to sign in asks here, and tells a stranger and an administrator the same.
func (p *Panel) lets(ctx context.Context, u *User, v Visit) bool {
	if u.OfAdmin() && Outside(ctx) {
		p.keptOut(ctx, u, v)
		return false
	}
	return v.Entrance.Welcomes(u)
}

func (p *Panel) keptOut(ctx context.Context, u *User, v Visit) {
	who := *u
	who.IP = v.IP
	p.Audit(ctx, &who, "login.wrong", "vpn")
}

// enter opens the session of somebody who showed who they are. how is the entry of the activity log.
func (p *Panel) enter(ctx context.Context, u *User, v Visit, how string) (string, error) {
	if u.OfAdmin() && Outside(ctx) { // whatever way they came
		return "", wrongLogin(ctx)
	}
	u.IP = v.IP
	token, err := p.newSession(ctx, u.ID, 0, "", v.IP, v.Agent)
	if err == nil {
		p.newPlace(ctx, u, v.Agent)
		where := ""
		if v.Entrance.Owner != 0 {
			where = v.Entrance.Host
		}
		p.Audit(ctx, u, how, where)
	}
	return token, err
}

// wrong counts failed sign-ins. Whoever goes on after many of them is kept away from the whole server for a while.
var strikes sync.Map

func (p *Panel) wrong(ctx context.Context, ip string) {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.IsLoopback() || a.IsPrivate() || !a.IsValid() {
		return
	}
	type count struct {
		n     int
		since time.Time
	}
	v, _ := strikes.LoadOrStore(ip, &count{since: time.Now()})
	c := v.(*count)
	p.mu.Lock()
	if time.Since(c.since) > time.Hour {
		*c = count{since: time.Now()}
	}
	c.n++
	hit := c.n == 20
	p.mu.Unlock()
	if hit {
		if e, err := p.Engine(ctx, 1); err == nil {
			_ = e.Call(context.WithoutCancel(ctx), "firewall.ban", map[string]string{"ip": ip}, nil, nil)
		}
		strikes.Delete(ip)
	}
}

func (p *Panel) newSession(ctx context.Context, user, by int64, parent, ip, agent string) (string, error) {
	token := core.Secret(32)
	var who any
	if by != 0 {
		who = by
	}
	_, err := p.DB.ExecContext(ctx, `INSERT INTO sessions (hash, user, by, parent_hash, created, seen, ip, agent) VALUES (?,?,?,?,?,?,?,?)`, auth.HashToken(token), user, who, parent, p.now(), p.now(), ip, agent[:min(len(agent), 300)])
	return token, err
}

// BySession finds who belongs to a cookie.
func (p *Panel) BySession(ctx context.Context, token, ip string) (*User, error) {
	if len(token) < 20 {
		return nil, core.ErrLogin
	}
	u, seen, err := p.session(ctx, auth.HashToken(token), ip)
	if err != nil {
		return nil, err
	}
	if p.now()-seen > 60 {
		_, _ = p.DB.ExecContext(ctx, `UPDATE sessions SET seen = ?, ip = ? WHERE hash = ?`, p.now(), ip, u.Session)
	}
	return u, nil
}

// session finds who is signed in with it and when they were there last.
func (p *Panel) session(ctx context.Context, hash, ip string) (*User, int64, error) {
	var id, by, seen int64
	err := p.DB.QueryRowContext(ctx, `SELECT user, COALESCE(by, 0), seen FROM sessions WHERE hash = ?`, hash).Scan(&id, &by, &seen)
	if errors.Is(err, sql.ErrNoRows) || err == nil && p.now()-seen > int64(sessionLife.Seconds()) {
		return nil, 0, core.ErrLogin
	}
	if err != nil {
		return nil, 0, err
	}
	u, err := p.user(ctx, p.DB, id)
	if err != nil {
		return nil, 0, err
	}
	if by != 0 {
		b, err := p.user(ctx, p.DB, by)
		if err != nil || b.Suspended {
			return nil, 0, core.ErrLogin
		}
		if b.Boss != 0 { // somebody of a team brings along what they may do, and only as long as they may
			boss, err := p.Acting(ctx, &b)
			if err != nil {
				return nil, 0, core.ErrLogin
			}
			if _, err := p.Person(ctx, boss, u.ID); err != nil || !boss.Staff() {
				return nil, 0, core.ErrLogin
			}
			u.Mate, u.ReadOnly = &b, boss.ReadOnly
		}
		u.By = &b
	}
	if u.Suspended && u.By == nil {
		return nil, 0, core.ErrLogin
	}
	u.Session, u.IP = hash, ip
	in, err := p.Acting(ctx, &u)
	return in, seen, err
}

// SignOut ends a session. Somebody who looked at the panel as a customer gets the own session back.
func (p *Panel) SignOut(ctx context.Context, u *User) error {
	if u.By == nil {
		p.Audit(ctx, u.Self(), "logout", "")
	}
	_, err := p.DB.ExecContext(ctx, `DELETE FROM sessions WHERE hash = ? OR parent_hash = ?`, u.Session, u.Session)
	p.CheckTerms(ctx)
	return err
}

// LoginAs opens the panel as somebody u manages. The activity list keeps both names.
func (p *Panel) LoginAs(ctx context.Context, u *User, id int64, agent string) (string, error) {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return "", err
	}
	if u.By != nil || u.Via != "" || !u.Staff() || t.ID == u.ID || t.Role == Admin {
		return "", core.ErrDenied
	}
	p.Audit(ctx, u, "login.as", t.Email)
	return p.newSession(ctx, t.ID, u.Self().ID, u.Session, u.IP, agent)
}

// Sessions

type Session struct {
	ID    string `json:"id"`
	Seen  int64  `json:"seen"`
	IP    string `json:"ip"`
	Agent string `json:"agent"`
	Here  bool   `json:"here"`
}

func (p *Panel) Sessions(ctx context.Context, u *User) ([]Session, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (s Session, err error) {
		var hash string
		err = scan(&hash, &s.Seen, &s.IP, &s.Agent)
		s.ID, s.Here = hash[:min(len(hash), 16)], hash == u.Session
		return s, err
	}, `SELECT hash, seen, ip, agent FROM sessions WHERE user = ? AND by IS NULL AND seen > ? ORDER BY seen DESC`, u.ID, p.now()-int64(sessionLife.Seconds()))
}

// EndSessions signs out one device, or with "" all other ones.
func (p *Panel) EndSessions(ctx context.Context, u *User, id string) error {
	_, err := p.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user = ?1 AND hash <> ?2 AND (?3 = '' OR substr(hash, 1, 16) = ?3)`, u.ID, u.Session, id)
	p.CheckTerms(ctx)
	return err
}

// own refuses changes to the login of somebody one only looks after.
func own(u *User) error {
	if u.By != nil {
		return core.Conflict(core.T("You are signed in as somebody else. Only they can change this.", "Başka biri olarak giriş yaptınız. Bunu yalnızca kendisi değiştirebilir."))
	}
	if u.Via != "" { // whoever finds an app password must not be able to turn it into more
		return core.Conflict(core.T("A program with an app password cannot change how you sign in.", "Uygulama parolasıyla bağlanan bir program giriş bilgilerinizi değiştiremez."))
	}
	if u.Mate != nil {
		return errTeam
	}
	return nil
}

// byHand keeps programs with an app password away from everything that would make them more than they are: administrators,
// the mail server that carries links for new passwords, and the name those links lead to.
func byHand(u *User) error {
	if u != nil && u.Via != "" {
		return errProgram
	}
	return nil
}

func changePassword(ctx context.Context, tx *sql.Tx, id int64, hash, keep string, now int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password = ?, changed = ? WHERE id = ?`, hash, now, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user = ? AND hash <> ?`, id, keep)
	return err
}

// Reauth asks for the password again before something important.
func (p *Panel) Reauth(ctx context.Context, u *User, field, password string) error {
	if err := own(u); err != nil {
		return err
	}
	if u.Root { // who is root on the server can set any password anyway
		return nil
	}
	if wait := p.limit.Take(rulePerson, u.Email); wait > 0 {
		return tooMany(wait)
	}
	ok, _, err := p.hasher.Verify(ctx, password, u.password)
	if err != nil {
		return err
	}
	if !ok {
		return core.Bad(field, core.T("Your password is not right.", "Parolanız yanlış."))
	}
	p.limit.Reset(rulePerson, u.Email)
	return nil
}

func (p *Panel) ChangePassword(ctx context.Context, u *User, old, next string) error {
	if err := p.Reauth(ctx, u, "old", old); err != nil {
		return err
	}
	if err := p.checkPassword(next, u.Email, u.Name); err != nil {
		return err
	}
	hash, err := p.hasher.Hash(ctx, next)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "account.password", "")
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return changePassword(ctx, tx, u.ID, hash, u.Session, p.now()) }); err != nil {
		return err
	}
	p.CheckTerms(ctx)
	p.changedLetter(ctx, u)
	return nil
}

// ResetPassword is for the command line of the server, where root may do everything. With dropCode only the new password
// opens the account: the second step, passkeys and Google are gone.
func (p *Panel) ResetPassword(ctx context.Context, email, next string, dropCode bool) error {
	u, err := scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, strings.ToLower(email)).Scan)
	if err != nil {
		return err
	}
	if err := p.checkPassword(next, u.Email, u.Name); err != nil {
		return err
	}
	hash, err := p.hasher.Hash(ctx, next)
	if err != nil {
		return err
	}
	defer p.CheckTerms(ctx)
	return store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if dropCode {
			if err := dropSecond(ctx, tx, u.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM google_people WHERE user = ?`, u.ID); err != nil {
				return err
			}
		}
		return changePassword(ctx, tx, u.ID, hash, "", p.now())
	})
}

// Look is what people choose about their own panel.
type Look struct {
	Name   string `json:"name" form:"name"`
	Locale string `json:"locale" form:"locale"`
	Skin   string `json:"skin" form:"skin"`
	News   bool   `json:"news" form:"news"` // letters about ordinary things too
}

// Skins are the layouts of the panel. "" is our own one.
var Skins = []string{"", "cpanel", "plesk"}

func (p *Panel) SetLook(ctx context.Context, u *User, l Look) error {
	name, err := core.Line("name", l.Name, 200)
	if err != nil {
		return err
	}
	l.Locale = cmp.Or(core.Locale(l.Locale), "en")
	if l.Skin != "cpanel" && l.Skin != "plesk" {
		l.Skin = ""
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE users SET name = ?, locale = ?, skin = ?, quiet = ? WHERE id = ?`, name, l.Locale, l.Skin, !l.News, u.ID)
	return err
}

// Two-factor sign-in

type TOTP struct {
	Secret string `json:"secret"`
	QR     string `json:"qr"`
}

func scopeTOTP(id int64) string { return "users:" + strconv.FormatInt(id, 10) + ":totp" }

// StartTOTP makes a secret for an authenticator app. name is what the app shows above the numbers.
func (p *Panel) StartTOTP(ctx context.Context, u *User, name string) (t TOTP, err error) {
	if err := own(u); err != nil {
		return t, err
	}
	if u.Phone {
		return t, core.Conflict(core.T("An authenticator app is connected already.", "Zaten bağlı bir doğrulama uygulaması var."))
	}
	t.Secret = auth.NewTOTPSecret()
	if t.QR, err = auth.QRDataURI(auth.TOTPURI(name, u.Email, t.Secret)); err != nil {
		return t, err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE users SET totp = ?, totp_step = 0 WHERE id = ? AND totp_on = 0`, p.Box.Seal(scopeTOTP(u.ID), t.Secret), u.ID)
	return t, err
}

// ConfirmTOTP turns the second step on once a code was right, and returns the recovery codes.
func (p *Panel) ConfirmTOTP(ctx context.Context, u *User, code string) ([]string, error) {
	if err := own(u); err != nil {
		return nil, err
	}
	if u.Phone || u.totp == "" {
		return nil, core.ErrNotFound
	}
	secret, err := p.Box.Open(scopeTOTP(u.ID), u.totp)
	if err != nil {
		return nil, err
	}
	step, ok := auth.MatchTOTP(secret, auth.CleanCode(code), p.Now())
	if !ok {
		e := *errCode
		e.Status = 422
		return nil, &e
	}
	var codes []string
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) (err error) {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_on = 1, totp_step = ? WHERE id = ?`, step, u.ID); err != nil {
			return err
		}
		codes, err = newCodes(ctx, tx, u.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	p.Audit(ctx, u, "account.2fa_on", "")
	return codes, nil
}

func (p *Panel) StopTOTP(ctx context.Context, u *User, password string) error {
	if err := p.Reauth(ctx, u, "password", password); err != nil {
		return err
	}
	if u.Passkeys == 0 && p.demanded(ctx, u) {
		return errDuty
	}
	last := false
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) (err error) {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp = '', totp_on = 0 WHERE id = ?`, u.ID); err != nil {
			return err
		}
		last, err = tidyCodes(ctx, tx, u.ID)
		return err
	}); err != nil {
		return err
	}
	p.Audit(ctx, u, "account.2fa_off", "")
	if last {
		p.offLetter(ctx, u)
	}
	return nil
}

// useCode accepts every code once.
func (p *Panel) useCode(ctx context.Context, u *User, code string) error {
	code = auth.CleanCode(code)
	secret := ""
	if u.Phone { // a secret that was never confirmed counts for nothing
		var err error
		if secret, err = p.Box.Open(scopeTOTP(u.ID), u.totp); err != nil {
			return err
		}
	}
	if step, ok := auth.MatchTOTP(secret, code, p.Now()); ok && u.Phone {
		res, err := p.DB.ExecContext(ctx, `UPDATE users SET totp_step = ?1 WHERE id = ?2 AND totp_step < ?1`, step, u.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return nil
		}
		return errCode
	}
	res, err := p.DB.ExecContext(ctx, `UPDATE recovery SET used = ? WHERE user = ? AND hash = ? AND used = 0`, p.now(), u.ID, auth.HashRecovery(strconv.FormatInt(u.ID, 10), code))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errCode
	}
	return nil
}

// Tokens for programs

type Token struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	ReadOnly bool   `json:"readonly"`
	Scope    string `json:"scope,omitempty"` // orders: a shop, for which the rest of the panel is not there
	Created  int64  `json:"created"`
	Used     int64  `json:"used"`
}

func (p *Panel) Tokens(ctx context.Context, u *User) ([]Token, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (t Token, err error) {
		return t, scan(&t.ID, &t.Name, &t.ReadOnly, &t.Scope, &t.Created, &t.Used)
	}, `SELECT id, name, readonly, scope, created, used FROM tokens WHERE user = ? ORDER BY id`, u.ID)
}

func (p *Panel) AddToken(ctx context.Context, u *User, name string, readonly bool) (string, error) {
	return p.addToken(ctx, u, name, readonly, "")
}

func (p *Panel) addToken(ctx context.Context, u *User, name string, readonly bool, scope string) (string, error) {
	if err := own(u); err != nil {
		return "", err
	}
	name, err := core.Line("name", name, 100)
	if err != nil || name == "" {
		return "", core.Bad("name", core.T("Give the token a name.", "Anahtara bir ad verin."))
	}
	token := "gp_" + core.Secret(30)
	_, err = p.DB.ExecContext(ctx, `INSERT INTO tokens (user, name, hash, readonly, scope, created) VALUES (?,?,?,?,?,?)`, u.ID, name, auth.HashToken(token), readonly, scope, p.now())
	p.Audit(ctx, u, "token.add", name)
	return token, err
}

func (p *Panel) RemoveToken(ctx context.Context, u *User, id int64) error {
	var name string
	if err := p.DB.QueryRowContext(ctx, `DELETE FROM tokens WHERE id = ? AND user = ? RETURNING name`, id, u.ID).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.ErrNotFound
		}
		return err
	}
	p.Audit(ctx, u, "token.remove", name)
	return nil
}

func (p *Panel) ByToken(ctx context.Context, token, ip string) (*User, error) {
	// Nobody guesses 30 random letters, so only wrong ones are counted. A shop that pauses many accounts at once, or that
	// shares its address with a program whose password is an old one, is never held up.
	var id, user, used int64
	var readonly bool
	var name, scope string
	err := p.DB.QueryRowContext(ctx, `SELECT id, user, name, readonly, scope, used FROM tokens WHERE hash = ?`, auth.HashToken(token)).Scan(&id, &user, &name, &readonly, &scope, &used)
	if errors.Is(err, sql.ErrNoRows) {
		if wait := p.limit.Take(ruleNet, "token "+auth.Network(ip)); wait > 0 {
			return nil, tooMany(wait)
		}
		return nil, core.ErrLogin
	}
	if err != nil {
		return nil, err
	}
	u, err := p.user(ctx, p.DB, user)
	if err != nil {
		return nil, err
	}
	if u.Suspended {
		return nil, errPaused
	}
	u.IP, u.ReadOnly, u.Via, u.Scope = ip, readonly, name, scope
	if p.now()-used > 60 {
		_, _ = p.DB.ExecContext(ctx, `UPDATE tokens SET used = ? WHERE id = ?`, p.now(), id)
	}
	return p.Acting(ctx, &u)
}

// Root is the first administrator. The command line on the server acts as them.
func (p *Panel) Root(ctx context.Context) (*User, error) {
	u, err := scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE role = 'admin' ORDER BY id LIMIT 1`).Scan)
	if err != nil {
		return nil, err
	}
	u.IP = "terminal"
	return &u, nil
}

// Empty tells whether nobody has an account yet.
func (p *Panel) Empty(ctx context.Context) bool {
	var n int
	return p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n) == nil && n == 0
}
