package panel

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // reads
	_ "image/jpeg"              // reads

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// What a reseller decides about the panel of their customers

type ResellerSet struct {
	MayAdd bool   `json:"may_add"` // addresses, without asking
	Duty   bool   `json:"duty"`    // customers need a second step
	Name   string `json:"name"`    // stands beside the logo; empty: the name of the reseller
	Logo   string `json:"logo"`    // changes with the picture, "" when there is none
}

func (p *Panel) Reseller(ctx context.Context, id int64) (r ResellerSet) {
	_ = p.DB.QueryRowContext(ctx, `SELECT may_add, duty, name, stamp FROM resellers WHERE user = ?`, id).Scan(&r.MayAdd, &r.Duty, &r.Name, &r.Logo)
	return r
}

// setReseller changes one column. col never comes from a request.
func (p *Panel) setReseller(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id int64, col string, v any) error {
	_, err := q.ExecContext(ctx, `INSERT INTO resellers (user, `+col+`) VALUES (?1, ?2) ON CONFLICT (user) DO UPDATE SET `+col+` = ?2`, id, v)
	return err
}

// ResellerOf finds the reseller whose panel u changes: their own one, or for an administrator the one they name.
func (p *Panel) ResellerOf(ctx context.Context, u *User, id int64) (User, error) {
	if !u.Staff() {
		return User{}, core.ErrDenied
	}
	r, err := p.Person(ctx, u, id)
	if err == nil && r.Role != Reseller {
		err = core.ErrNotFound
	}
	return r, err
}

// LetAdd lets a reseller give the panel names of their own, or takes that away. Names they have stay.
func (p *Panel) LetAdd(ctx context.Context, u *User, id int64, on bool) error {
	if err := own(u); err != nil {
		return err
	}
	r, err := p.ResellerOf(ctx, u, id)
	if err != nil {
		return err
	}
	if u.Role != Admin {
		return core.ErrDenied
	}
	p.Audit(ctx, u, "address.let", r.Email+onOff(on))
	return p.setReseller(ctx, p.DB, r.ID, "may_add", on)
}

func onOff(on bool) string {
	if on {
		return " +"
	}
	return " −"
}

func (p *Panel) SetBrand(ctx context.Context, u *User, id int64, name string) error {
	if err := own(u); err != nil {
		return err
	}
	r, err := p.ResellerOf(ctx, u, id)
	if err != nil {
		return err
	}
	if name, err = core.Line("name", name, 60); err != nil {
		return err
	}
	p.Audit(ctx, u, "brand.name", name)
	return p.setReseller(ctx, p.DB, r.ID, "name", name)
}

const (
	MostLogo   = 1 << 20 // bytes somebody may send
	logoPixels = 4_000_000
	logoWide   = 480 // twice what is shown, for sharp screens
	logoHigh   = 128
)

// SetLogo keeps a picture for the pages of a reseller. It is read and then written again by us, so that nothing but the
// picture itself reaches anybody.
func (p *Panel) SetLogo(ctx context.Context, u *User, id int64, raw []byte) error {
	if err := own(u); err != nil {
		return err
	}
	r, err := p.ResellerOf(ctx, u, id)
	if err != nil {
		return err
	}
	bad := core.Bad("logo", core.T("Choose a PNG, JPEG or WebP picture, at most 1 MB and 2000 × 2000 dots.", "En fazla 1 MB ve 2000 × 2000 nokta olan bir PNG, JPEG ya da WebP resmi seçin."))
	if len(raw) == 0 || len(raw) > MostLogo {
		return bad
	}
	c, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || kind != "png" && kind != "jpeg" && kind != "webp" || c.Width < 1 || c.Height < 1 || c.Width > logoPixels || c.Height > logoPixels || c.Width*c.Height > logoPixels {
		return bad
	}
	p.pictures.Lock() // a large one takes 16 MB for a moment, so one after the other
	defer p.pictures.Unlock()
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return bad.With(err)
	}
	w, h := c.Width, c.Height
	if w > logoWide {
		w, h = logoWide, max(h*logoWide/w, 1)
	}
	if h > logoHigh {
		w, h = max(w*logoHigh/h, 1), logoHigh
	}
	small := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, small); err != nil {
		return err
	}
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		return errors.Join(p.setReseller(ctx, tx, r.ID, "logo", base64.StdEncoding.EncodeToString(out.Bytes())), p.setReseller(ctx, tx, r.ID, "stamp", core.Secret(6)))
	}); err != nil {
		return err
	}
	p.Audit(ctx, u, "brand.logo", r.Email)
	return nil
}

func (p *Panel) DropLogo(ctx context.Context, u *User, id int64) error {
	if err := own(u); err != nil {
		return err
	}
	r, err := p.ResellerOf(ctx, u, id)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "brand.no_logo", r.Email)
	return store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		return errors.Join(p.setReseller(ctx, tx, r.ID, "logo", ""), p.setReseller(ctx, tx, r.ID, "stamp", ""))
	})
}

// Logo is the picture itself, a PNG.
func (p *Panel) Logo(ctx context.Context, reseller int64) ([]byte, error) {
	text := ""
	if err := p.DB.QueryRowContext(ctx, `SELECT logo FROM resellers WHERE user = ?`, reseller).Scan(&text); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if text == "" {
		return nil, core.ErrNotFound
	}
	return base64.StdEncoding.DecodeString(text)
}

// The second step as a duty

var errDuty = core.Conflict(core.T("Your provider wants a second step for this account. Set up another one first, then this one can go.", "Sağlayıcınız bu hesap için ikinci adım istiyor. Önce bir başkasını kurun, sonra bunu kaldırabilirsiniz."))

// Duties are who needs a second step: nobody, "staff" (administrators and resellers) or "all".
var Duties = []string{"", "staff", "all"}

func (p *Panel) Duty(ctx context.Context) string { return p.Setting(ctx, "second_step") }

// SetDuty is for administrators, for the whole panel.
func (p *Panel) SetDuty(ctx context.Context, u *User, who string) error {
	if err := own(u); err != nil {
		return err
	}
	if u.Role != Admin {
		return core.ErrDenied
	}
	if who != "" && who != "staff" && who != "all" {
		return core.Bad("duty", core.T("Choose who needs a second step.", "Kimlerin ikinci adım kullanacağını seçin."))
	}
	p.Audit(ctx, u, "duty.set", map[string]string{"": "−", "staff": "staff", "all": "all"}[who])
	return p.SetSetting(ctx, "second_step", who)
}

// SetCustomerDuty is for resellers, for their own customers.
func (p *Panel) SetCustomerDuty(ctx context.Context, u *User, id int64, on bool) error {
	if err := own(u); err != nil {
		return err
	}
	r, err := p.ResellerOf(ctx, u, id)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "duty.customers", r.Email+onOff(on))
	return p.setReseller(ctx, p.DB, r.ID, "duty", on)
}

// demanded tells whether somebody has to have a second step.
func (p *Panel) demanded(ctx context.Context, u *User) bool {
	_, role, parent := u.seat()
	switch p.Duty(ctx) {
	case "all":
		return true
	case "staff":
		if role != Customer {
			return true
		}
	}
	return role == Customer && parent != 0 && p.Reseller(ctx, parent).Duty
}

// Owes tells whether somebody has to set up a second step before anything else. Programs with a token, the command line of
// the server and people who look at the panel as somebody else are not held up.
func (p *Panel) Owes(ctx context.Context, u *User) bool {
	return u.Session != "" && u.By == nil && !u.TwoFactor && p.demanded(ctx, u)
}

// DropSecond helps somebody who lost their phone and their codes. Whoever may do it can also give them a new password.
func (p *Panel) DropSecond(ctx context.Context, u *User, id int64) error {
	if err := own(u); err != nil {
		return err
	}
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return err
	}
	if !u.Staff() || t.ID == u.ID || t.Role == Admin {
		return core.ErrDenied
	}
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return dropSecond(ctx, tx, t.ID) }); err != nil {
		return err
	}
	p.Audit(ctx, u, "person.second_off", t.Email)
	t.IP = u.IP
	p.offLetter(ctx, &t)
	return nil
}

func dropSecond(ctx context.Context, tx *sql.Tx, id int64) error {
	for _, q := range []string{`UPDATE users SET totp = '', totp_on = 0 WHERE id = ?`, `DELETE FROM passkeys WHERE user = ?`, `DELETE FROM recovery WHERE user = ?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

func (p *Panel) offLetter(ctx context.Context, u *User) {
	p.tell(ctx, u, Letter{Must: true, Subject: core.T("Two-step sign-in was turned off", "İki adımlı giriş kapatıldı"), Path: "/account", Button: core.T("Open my account", "Hesabımı aç"), Lines: []core.Text{
		core.Tf("It was turned off from %s. If it was not you, change your password now and turn it on again.", "%s adresinden kapatıldı. Bunu siz yapmadıysanız parolanızı hemen değiştirin ve yeniden açın.", u.IP),
	}})
}

// Recovery codes

// newCodes makes a fresh set. The old one is worth nothing from then on.
func newCodes(ctx context.Context, tx *sql.Tx, user int64) ([]string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery WHERE user = ?`, user); err != nil {
		return nil, err
	}
	codes := auth.NewRecoveryCodes()
	for _, c := range codes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery (user, hash) VALUES (?, ?)`, user, auth.HashRecovery(itoa(user), c)); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

// tidyCodes takes the codes away when no second step is left, and tells so.
func tidyCodes(ctx context.Context, tx *sql.Tx, user int64) (last bool, err error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT totp_on + (SELECT count(*) FROM passkeys k WHERE k.user = users.id) FROM users WHERE id = ?`, user).Scan(&n); err != nil || n > 0 {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM recovery WHERE user = ?`, user)
	return true, err
}

func (p *Panel) CodesLeft(ctx context.Context, u *User) (n int) {
	_ = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM recovery WHERE user = ? AND used = 0`, u.ID).Scan(&n)
	return n
}

// NewCodes gives somebody ten new recovery codes.
func (p *Panel) NewCodes(ctx context.Context, u *User, password string) (codes []string, err error) {
	if err := p.Reauth(ctx, u, "password", password); err != nil {
		return nil, err
	}
	if !u.TwoFactor {
		return nil, core.Conflict(core.T("Turn on the second step first. The codes come with it.", "Önce ikinci adımı açın. Kodlar onunla gelir."))
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) (err error) { codes, err = newCodes(ctx, tx, u.ID); return err })
	if err == nil {
		p.Audit(ctx, u, "account.codes", "")
	}
	return codes, err
}

// Sign-in with Google

// GoogleSet is what one address of the panel has at Google. The secret never leaves the panel again.
type GoogleSet struct {
	Client string `json:"client"`
	On     bool   `json:"on"`
	ByMail bool   `json:"by_mail"` // customers may come in the first time because Google knows their address
	Back   string `json:"back"`    // what Google has to be told, "" as long as the panel has no name
	secret string
}

const googleBack = "/login/google/back"

func scopeGoogle(address int64) string { return "google:" + itoa(address) }

// origin is how browsers write an address, "" when it has no name yet.
func (p *Panel) origin(ctx context.Context, address int64) string {
	name := ""
	if address == 0 {
		name = p.Setting(ctx, "hostname:1")
	} else {
		_ = p.DB.QueryRowContext(ctx, `SELECT name FROM addresses WHERE id = ?`, address).Scan(&name)
	}
	if name == "" {
		return ""
	}
	return p.Scheme + "://" + net.JoinHostPort(name, strconv.Itoa(p.Port))
}

func (p *Panel) google(ctx context.Context, address int64) (g GoogleSet) {
	err := p.DB.QueryRowContext(ctx, `SELECT client, secret, by_mail FROM google WHERE address = ?`, address).Scan(&g.Client, &g.secret, &g.ByMail)
	if g.On = err == nil; g.On {
		if g.secret, err = p.Box.Open(scopeGoogle(address), g.secret); err != nil {
			slog.Error("the secret for Google cannot be read", "address", address, "err", err)
			g.On = false
		}
	}
	if o := p.origin(ctx, address); o != "" {
		g.Back = o + googleBack
	}
	return g
}

// GoogleAt tells whether the page at an address offers Google. At another name of the same server the way back would fail.
func (p *Panel) GoogleAt(ctx context.Context, at Entrance) bool {
	g := p.google(ctx, at.ID)
	return g.On && g.Back == at.Origin+googleBack
}

// GoogleOn tells whether an address has settings for Google.
func (p *Panel) GoogleOn(ctx context.Context, address int64) bool { return p.google(ctx, address).On }

// GoogleOf is for the people who set it up: administrators for the panel itself (0), resellers for their addresses.
func (p *Panel) GoogleOf(ctx context.Context, u *User, address int64) (GoogleSet, error) {
	if err := p.mayGoogle(ctx, u, address); err != nil {
		return GoogleSet{}, err
	}
	return p.google(ctx, address), nil
}

func (p *Panel) mayGoogle(ctx context.Context, u *User, address int64) error {
	if address != 0 {
		_, err := p.Address(ctx, u, address)
		return err
	}
	if u.Role != Admin {
		return core.ErrNotFound
	}
	return nil
}

func (p *Panel) SetGoogle(ctx context.Context, u *User, address int64, client, secret string, byMail bool) error {
	if err := own(u); err != nil {
		return err
	}
	if err := p.mayGoogle(ctx, u, address); err != nil {
		return err
	}
	if p.origin(ctx, address) == "" {
		return core.Conflict(core.T("Google sends people back to a name. First give the server one under Settings.", "Google insanları bir ada geri gönderir. Önce Ayarlar bölümünden sunucuya bir ad verin."))
	}
	client, secret = strings.TrimSpace(client), strings.TrimSpace(secret)
	if !strings.HasSuffix(client, ".apps.googleusercontent.com") || len(client) > 200 || strings.ContainsAny(client, " \t\r\n\"'<>&") {
		return core.Bad("client", core.T("A client ID ends in .apps.googleusercontent.com.", "İstemci kimliği .apps.googleusercontent.com ile biter."))
	}
	old := p.google(ctx, address)
	if secret == "" && old.Client == client {
		secret = old.secret
	}
	if len(secret) < 8 || len(secret) > 200 || strings.ContainsAny(secret, " \t\r\n") {
		return core.Bad("secret", core.T("Copy the client secret from Google.", "İstemci gizli anahtarını Google'dan kopyalayın."))
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO google (address, client, secret, by_mail) VALUES (?1,?2,?3,?4) ON CONFLICT (address) DO UPDATE SET client = ?2, secret = ?3, by_mail = ?4`,
		address, client, p.Box.Seal(scopeGoogle(address), secret), byMail && address != 0); err != nil {
		return err
	}
	p.Audit(ctx, u, "google.set", p.entranceName(ctx, address))
	return nil
}

func (p *Panel) entranceName(ctx context.Context, address int64) string {
	_, name, _ := strings.Cut(p.origin(ctx, address), "://")
	name, _, _ = strings.Cut(name, ":")
	return core.ShowDomain(name)
}

// StopGoogle switches the button off. Who connected an account stays connected, for the day it comes back.
func (p *Panel) StopGoogle(ctx context.Context, u *User, address int64) error {
	if err := own(u); err != nil {
		return err
	}
	if err := p.mayGoogle(ctx, u, address); err != nil {
		return err
	}
	p.Audit(ctx, u, "google.off", p.entranceName(ctx, address))
	_, err := p.DB.ExecContext(ctx, `DELETE FROM google WHERE address = ?`, address)
	return err
}

// GoogleLink is the Google account somebody signs in with.
type GoogleLink struct {
	Email   string `json:"email"`
	Created int64  `json:"created"`
}

func (p *Panel) GoogleLinkOf(ctx context.Context, u *User) *GoogleLink {
	var g GoogleLink
	if p.DB.QueryRowContext(ctx, `SELECT email, created FROM google_people WHERE user = ?`, u.ID).Scan(&g.Email, &g.Created) != nil {
		return nil
	}
	return &g
}

// A ticket is what the browser keeps while somebody is on the way. It is sealed, so nobody can read or change it.
type ticket struct {
	Entrance int64
	State    string // comes back from Google
	Nonce    string // …inside the signed statement
	Proof    string // PKCE: only who sent the person off can change the code
	User     int64  // who connects an account, or whose second step is still missing
	Mark     string // their session, or their account at Google
	Next     string
	Until    int64
	Second   bool   // the first step is done
	How      string // …with a password or with Google, as the activity log calls it
}

const ticketLife = 10 * time.Minute

func (p *Panel) sealTicket(t ticket) (string, error) {
	t.Until = p.now() + int64(ticketLife.Seconds())
	raw, err := json.Marshal(t)
	return p.Box.Seal("ticket", string(raw)), err
}

func (p *Panel) openTicket(s string, second bool) (t ticket, ok bool) {
	raw, err := p.Box.Open("ticket", s)
	return t, err == nil && raw != "" && json.Unmarshal([]byte(raw), &t) == nil && t.Second == second && t.Until > p.now()
}

var (
	errNoGoogle  = &core.Error{Status: 401, Code: "google_unknown", Msg: core.T("This Google account is not connected to an account here. Sign in with your password once and connect it under My account.", "Bu Google hesabı buradaki bir hesaba bağlı değil. Bir kez parolanızla giriş yapıp Hesabım sayfasından bağlayın.")}
	errHalf      = &core.Error{Status: 401, Code: "too_late", Msg: core.T("This took too long. Please sign in again.", "Bu işlem çok uzun sürdü. Lütfen yeniden giriş yapın.")}
	errGoogleOff = &core.Error{Status: 404, Code: "google_off", Msg: core.T("Sign-in with Google is not switched on here.", "Burada Google ile giriş açık değil.")}
	errGoogleOld = &core.Error{Status: 401, Code: "google_old", Msg: core.T("This took too long or was opened twice. Please try once more.", "Bu işlem çok uzun sürdü ya da iki kez açıldı. Lütfen bir kez daha deneyin.")}
	errGoogleNo  = &core.Error{Status: 401, Code: "google_no", Msg: core.T("Google did not sign you in. Nothing was changed.", "Google girişi tamamlanmadı. Hiçbir şey değişmedi.")}
	errGoogleSet = &core.Error{Status: 502, Code: "google_setup", Msg: core.T("Google does not accept the settings of this address. Please tell the person who runs it.", "Google bu adresin ayarlarını kabul etmiyor. Lütfen adresi yöneten kişiye haber verin.")}
	errGoogleGo  = &core.Error{Status: 502, Code: "google_away", Msg: core.T("Google could not be asked. Please try again in a moment.", "Google'a ulaşılamadı. Lütfen biraz sonra yeniden deneyin.")}
)

func (p *Panel) sendOff(ctx context.Context, v Visit, t ticket) (to, sealed string, err error) {
	if wait := p.limit.Take(ruleAsk, auth.Network(v.IP)); wait > 0 {
		return "", "", tooMany(wait)
	}
	if !p.GoogleAt(ctx, v.Entrance) {
		return "", "", errGoogleOff
	}
	g := p.google(ctx, v.Entrance.ID)
	t.Entrance, t.State, t.Nonce, t.Proof = v.Entrance.ID, random(24), random(24), random(48)
	if sealed, err = p.sealTicket(t); err != nil {
		return "", "", err
	}
	return p.Google.Go(g.Client, g.Back, t.State, t.Nonce, t.Proof), sealed, nil
}

// StartGoogle sends somebody to Google to sign in. What it returns second belongs into a cookie.
func (p *Panel) StartGoogle(ctx context.Context, v Visit, next string) (to, sealed string, err error) {
	return p.sendOff(ctx, v, ticket{Next: next})
}

// ConnectGoogle sends somebody who is signed in to Google, to choose the account they will sign in with.
func (p *Panel) ConnectGoogle(ctx context.Context, u *User, v Visit, password string) (to, sealed string, err error) {
	if err := p.Reauth(ctx, u, "password", password); err != nil {
		return "", "", err
	}
	return p.sendOff(ctx, v, ticket{User: u.ID, Mark: u.Session, Next: "/account"})
}

func (p *Panel) DropGoogle(ctx context.Context, u *User, password string) error {
	if err := p.Reauth(ctx, u, "password", password); err != nil {
		return err
	}
	p.Audit(ctx, u, "google.disconnect", "")
	_, err := p.DB.ExecContext(ctx, `DELETE FROM google_people WHERE user = ?`, u.ID)
	return err
}

// Arrival is how it went at Google: a session, or a ticket for the second step, or a connected account.
type Arrival struct {
	Token     string
	Half      string
	Next      string
	Connected bool
}

// BackFromGoogle finishes what StartGoogle or ConnectGoogle began. u is who is signed in right now, or nil.
func (p *Panel) BackFromGoogle(ctx context.Context, u *User, v Visit, sealed, state, code, bad string) (a Arrival, err error) {
	net := auth.Network(v.IP)
	if wait := p.limit.Take(ruleNet, net); wait > 0 {
		return a, tooMany(wait)
	}
	t, ok := p.openTicket(sealed, false)
	if !ok || t.Entrance != v.Entrance.ID || subtle.ConstantTimeCompare([]byte(t.State), []byte(state)) != 1 {
		return a, errGoogleOld
	}
	if bad != "" || code == "" {
		p.limit.Refund(ruleNet, net)
		return a, errGoogleNo
	}
	if t.User != 0 && (u == nil || u.ID != t.User || u.Session != t.Mark || u.By != nil) {
		return a, errGoogleOld
	}
	g := p.google(ctx, t.Entrance)
	if !g.On || g.Back == "" {
		return a, errGoogleOff
	}
	who, err := p.Google.Ask(ctx, g.Client, g.secret, g.Back, code, t.Proof, t.Nonce)
	switch {
	case errors.Is(err, auth.ErrClient):
		slog.Warn("Google refuses the settings of an address", "address", p.entranceName(ctx, t.Entrance))
		return a, errGoogleSet
	case errors.Is(err, auth.ErrOldCode):
		return a, errGoogleOld.With(err)
	case err != nil:
		slog.Warn("sign-in with Google failed", "err", err)
		p.wrong(ctx, v.IP)
		return a, errGoogleGo.With(err)
	}
	a.Next = t.Next
	if t.User != 0 {
		a.Connected = true
		p.limit.Reset(ruleNet, net)
		return a, p.connect(ctx, u, who)
	}
	n, err := p.byGoogle(ctx, v, g, who)
	if err != nil {
		p.wrong(ctx, v.IP)
		return a, err
	}
	p.limit.Reset(ruleNet, net)
	if n.TwoFactor {
		a.Half, err = p.sealTicket(ticket{Entrance: t.Entrance, User: n.ID, Mark: who.Sub, Next: t.Next, Second: true, How: "login.google"})
		return a, err
	}
	a.Token, err = p.enter(ctx, &n, v, "login.google")
	return a, err
}

// connect remembers which account of Google belongs to somebody.
func (p *Panel) connect(ctx context.Context, u *User, who auth.Somebody) error {
	err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		var other int64
		err := tx.QueryRowContext(ctx, `SELECT user FROM google_people WHERE sub = ?`, who.Sub).Scan(&other)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && other != u.ID {
			return core.Conflict(core.T("This Google account already opens another account here. Choose a different one.", "Bu Google hesabı burada zaten başka bir hesabı açıyor. Farklı bir hesap seçin."))
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO google_people (user, sub, email, created) VALUES (?1,?2,?3,?4) ON CONFLICT (user) DO UPDATE SET sub = ?2, email = ?3, created = ?4`, u.ID, who.Sub, who.Email, p.now())
		return err
	})
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "google.connect", who.Email)
	p.tell(ctx, u, Letter{Must: true, Subject: core.T("A Google account was connected", "Bir Google hesabı bağlandı"), Path: "/account", Button: core.T("Open my account", "Hesabımı aç"), Lines: []core.Text{
		core.Tf("%s now opens your account here. It was connected from %s.", "%s artık buradaki hesabınızı açıyor. %s adresinden bağlandı.", who.Email, u.IP),
		core.T("If it was not you, disconnect it and change your password now.", "Bunu siz yapmadıysanız bağlantıyı kaldırın ve parolanızı hemen değiştirin."),
	}})
	return nil
}

// byGoogle finds the person behind a Google account. It never makes one. Everybody who is not welcome at this address
// gets the same answer as somebody nobody knows.
func (p *Panel) byGoogle(ctx context.Context, v Visit, g GoogleSet, who auth.Somebody) (User, error) {
	var id int64
	err := p.DB.QueryRowContext(ctx, `SELECT user FROM google_people WHERE sub = ?`, who.Sub).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return User{}, err
	}
	if err == nil {
		u, err := p.user(ctx, p.DB, id)
		switch {
		case err != nil:
			return u, err
		case !p.lets(ctx, &u, v):
			return u, behind(ctx, errNoGoogle)
		case u.Suspended:
			return u, errPaused
		}
		u.IP = v.IP
		return u, nil
	}
	// The first time, a reseller can let the address speak for own customers, but only when Google answers for it now.
	if !g.ByMail || v.Entrance.Owner == 0 || !who.Sure() {
		return User{}, behind(ctx, errNoGoogle)
	}
	u, err := scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ? AND role = 'customer' AND parent = ?`, who.Email, v.Entrance.Owner).Scan)
	if errors.Is(err, core.ErrNotFound) || err == nil && p.GoogleLinkOf(ctx, &u) != nil {
		return u, behind(ctx, errNoGoogle)
	}
	if err != nil {
		return u, err
	}
	if u.Suspended {
		return u, errPaused
	}
	u.IP = v.IP
	return u, p.connect(ctx, &u, who)
}

// Half tells what somebody can do as the second step after a password or Google.
func (p *Panel) Half(ctx context.Context, v Visit, sealed string) (*NeedSecond, error) {
	_, u, err := p.halfOf(ctx, v, sealed)
	if err != nil {
		return nil, err
	}
	return p.need(ctx, &u, v.Entrance), nil
}

func (p *Panel) halfOf(ctx context.Context, v Visit, sealed string) (t ticket, u User, err error) {
	t, ok := p.openTicket(sealed, true)
	if !ok || t.Entrance != v.Entrance.ID {
		return t, u, behind(ctx, errHalf)
	}
	if u, err = p.user(ctx, p.DB, t.User); err != nil {
		return t, u, behind(ctx, errHalf)
	}
	mark := passwordMark(&u)
	if t.How == "login.google" {
		mark = ""
		_ = p.DB.QueryRowContext(ctx, `SELECT sub FROM google_people WHERE user = ?`, u.ID).Scan(&mark)
	}
	if mark != t.Mark || u.Suspended || !p.lets(ctx, &u, v) {
		return t, u, behind(ctx, errHalf)
	}
	u.IP = v.IP
	return t, u, nil
}

// FinishHalf is the second step after a password or Google.
func (p *Panel) FinishHalf(ctx context.Context, v Visit, sealed, code string, key *auth.Shown) (token, next string, err error) {
	t, u, err := p.halfOf(ctx, v, sealed)
	if err != nil {
		return "", "", err
	}
	if u.TwoFactor {
		if err := p.second(ctx, &u, v, code, key); err != nil {
			return "", "", err
		}
	}
	p.limit.Reset(rulePerson, u.Email)
	p.limit.Reset(ruleNet, auth.Network(v.IP))
	token, err = p.enter(ctx, &u, v, t.How)
	return token, t.Next, err
}
