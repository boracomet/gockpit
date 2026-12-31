package panel

import (
	"bytes"

	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// Everybody can name places where the panel sends its messages: a chat, or an address of their own. What leads there is
// sealed and never shown again.

// Topic is a kind of message somebody can choose.
type Topic struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
	Role  string    `json:"-"` // only for administrators, for those who sell, or for everybody
	Mail  bool      `json:"-"` // comes by e-mail only when it is chosen; about the others the panel writes anyway
}

var Topics = []Topic{
	{"site", core.T("A site is down, and when it is back", "Bir site kapanınca ve yeniden açılınca"), "", true},
	{"certificate", core.T("A certificate ends soon", "Bir sertifikanın süresi dolmak üzereyken"), "", false},
	{"package", core.T("The disk space or the traffic of a package is nearly used up", "Bir paketin disk alanı ya da trafiği dolmak üzereyken"), "", false},
	{"backup", core.T("A backup did not work", "Bir yedek alınamayınca"), "", true},
	{"app", core.T("A program could not be updated by itself", "Bir program kendiliğinden güncellenemeyince"), "", false},
	{"virus", core.T("The virus scan found something", "Virüs taraması bir şey bulunca"), "", false},
	{"login", core.T("Somebody signs in to my account from a new place", "Hesabıma yeni bir yerden giriş yapılınca"), "", false},
	{"order", core.T("An order of my shop is ready, or could not be set up", "Mağazamın bir siparişi hazır olunca ya da kurulamayınca"), Reseller, false},
	{"disk", core.T("The disk of a server is nearly full", "Bir sunucunun diski dolmak üzereyken"), Admin, false},
	{"load", core.T("A server runs out of memory, or has too much to do", "Bir sunucunun belleği dolunca ya da işi çok yoğunlaşınca"), Admin, false},
	{"service", core.T("A service was started again, or stopped", "Bir servis yeniden başlatılınca ya da durunca"), Admin, true},
}

// TopicsFor are the kinds a person can get.
func TopicsFor(u *User) []Topic {
	return slices.DeleteFunc(slices.Clone(Topics), func(t Topic) bool {
		return t.Role == Admin && u.Role != Admin || t.Role == Reseller && u.Role == Customer
	})
}

// Place is where messages go.
type Place struct {
	ID      int64      `json:"id"`
	Kind    string     `json:"kind"` // mail, telegram, slack, discord or address
	Name    string     `json:"name"`
	Wants   []string   `json:"wants"`
	Others  bool       `json:"others"`          // also about the sites of customers
	Sent    int64      `json:"sent,omitempty"`  // the last one that arrived
	Error   *core.Text `json:"error,omitempty"` // why the last one did not
	Created int64      `json:"created"`
	user    int64
	address string // sealed
}

func (l *Place) Has(topic string) bool { return slices.Contains(l.Wants, topic) }

// goal is the sealed part of a place.
type goal struct {
	URL    string `json:"url,omitempty"`
	Token  string `json:"token,omitempty"`
	Chat   string `json:"chat,omitempty"`
	Secret string `json:"secret,omitempty"`
}

const (
	mostPlaces = 10
	mostNews   = 30 // messages in an hour to one place
	placeCols  = `l.id, l.user, l.kind, l.name, l.address, l.wants, l.others, l.sent, l.error, l.created`
)

func scanPlace(scan func(...any) error) (l Place, err error) {
	var wants, bad string
	if err = scan(&l.ID, &l.user, &l.Kind, &l.Name, &l.address, &wants, &l.Others, &l.Sent, &bad, &l.Created); errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	l.Wants, l.Error = strings.Fields(wants), decodeText(bad)
	return l, err
}

// mailPlace is how letters go out as long as nobody chose something else.
func mailPlace(u *User) Place {
	return Place{Kind: "mail", Name: u.Email, Wants: []string{"site", "backup", "service"}, user: u.ID}
}

// Places are those of u alone. The first one is always their e-mail address.
func (p *Panel) Places(ctx context.Context, u *User) ([]Place, error) {
	all, err := store.Query(ctx, p.DB, scanPlace, `SELECT `+placeCols+` FROM places l WHERE l.user = ? ORDER BY l.id`, u.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(l Place) bool { return l.Kind == "mail" })
	mail := mailPlace(u)
	if i >= 0 {
		mail = all[i]
		mail.Name = u.Email
		all = slices.Delete(all, i, i+1)
	}
	return append([]Place{mail}, all...), nil
}

func (p *Panel) place(ctx context.Context, u *User, id int64) (Place, error) {
	return scanPlace(p.DB.QueryRowContext(ctx, `SELECT `+placeCols+` FROM places l WHERE l.id = ? AND l.user = ?`, id, u.ID).Scan)
}

// NewPlace is what the form sends. Fields that stay empty keep what they were.
type NewPlace struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Token  string   `json:"token"` // of a Telegram bot
	Chat   string   `json:"chat"`
	URL    string   `json:"url"`
	Wants  []string `json:"wants"`
	Others bool     `json:"others"`
}

var (
	reBot     = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{30,80}$`)
	reChat    = regexp.MustCompile(`^(-?[0-9]{3,20}|@[A-Za-z0-9_]{4,40})$`)
	reSlack   = regexp.MustCompile(`^/(services|workflows|triggers)/[A-Za-z0-9/_-]{10,300}$`)
	reDiscord = regexp.MustCompile(`^/api/(v[0-9]{1,2}/)?webhooks/[0-9]{5,30}/[A-Za-z0-9_-]{20,200}$`)
)

func (in *NewPlace) goal() (g goal, err error) {
	in.Token, in.Chat, in.URL = strings.TrimSpace(in.Token), strings.TrimSpace(in.Chat), strings.TrimSpace(in.URL)
	if in.Kind == "telegram" {
		if in.Token = strings.TrimPrefix(in.Token, "bot"); !reBot.MatchString(in.Token) {
			return g, core.Bad("token", core.T("The token looks like 123456789:AbC… and comes from @BotFather.", "Anahtar 123456789:AbC… biçimindedir ve @BotFather'dan gelir."))
		}
		if !reChat.MatchString(in.Chat) {
			return g, core.Bad("chat", core.T("The chat ID is a number such as 123456789; groups have a minus in front.", "Sohbet numarası 123456789 gibi bir sayıdır; grupların başında eksi vardır."))
		}
		return goal{Token: in.Token, Chat: in.Chat}, nil
	}
	if len(in.URL) > 1000 {
		return g, core.Bad("url", core.T("This address is too long.", "Bu adres çok uzun."))
	}
	a, err := url.Parse(in.URL)
	if err != nil || a.Scheme != "https" || a.Host == "" || a.User != nil || a.Fragment != "" || strings.ContainsAny(in.URL, " \"<>\\") {
		return g, core.Bad("url", core.T("Write a full address that starts with https://.", "https:// ile başlayan tam bir adres yazın."))
	}
	switch in.Kind {
	case "slack":
		if a.Host != "hooks.slack.com" || !reSlack.MatchString(a.Path) || a.RawQuery != "" {
			return g, core.Bad("url", core.T("An address of Slack starts with https://hooks.slack.com/services/.", "Slack adresi https://hooks.slack.com/services/ ile başlar."))
		}
	case "discord":
		if !slices.Contains([]string{"discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com"}, a.Host) || !reDiscord.MatchString(a.Path) || a.RawQuery != "" {
			return g, core.Bad("url", core.T("An address of Discord starts with https://discord.com/api/webhooks/.", "Discord adresi https://discord.com/api/webhooks/ ile başlar."))
		}
	case "address":
		if n, _ := strconv.Atoi(a.Port()); a.Port() != "" && n != 443 && (n < 1024 || n > 65535) {
			return g, core.Bad("url", core.T("Only port 443 and ports from 1024 on can be used.", "Yalnızca 443 ve 1024'ten sonraki portlar kullanılabilir."))
		}
		if ip, err := netip.ParseAddr(a.Hostname()); err == nil && !reach(ip.Unmap()) || strings.EqualFold(a.Hostname(), "localhost") {
			return g, core.Bad("url", errInner.Msg)
		}
	default:
		return g, core.Bad("kind", core.T("Choose Telegram, Slack, Discord or an address of your own.", "Telegram, Slack, Discord ya da kendi adresinizi seçin."))
	}
	return goal{URL: in.URL}, nil
}

func (in *NewPlace) wants(u *User) (string, error) {
	var out []string
	for _, t := range TopicsFor(u) {
		if slices.Contains(in.Wants, t.Name) {
			out = append(out, t.Name)
		}
	}
	if len(out) == 0 && in.Kind != "mail" {
		return "", core.Bad("wants", core.T("Choose at least one kind of message.", "En az bir ileti türü seçin."))
	}
	return strings.Join(out, " "), nil
}

var placeNames = map[string]core.Text{"telegram": core.T("Telegram", "Telegram"), "slack": core.T("Slack", "Slack"), "discord": core.T("Discord", "Discord"), "address": core.T("My address", "Adresim")}

func (p *Panel) sealGoal(g goal) string {
	raw, _ := json.Marshal(g)
	return p.Box.Seal("place", string(raw))
}

func (p *Panel) openGoal(sealed string) (g goal, err error) {
	raw, err := p.Box.Open("place", sealed)
	if err != nil {
		return g, err
	}
	return g, json.Unmarshal([]byte(raw), &g)
}

// AddPlace takes a new place in. secret is what an own address checks the messages with; it is shown this one time.
func (p *Panel) AddPlace(ctx context.Context, u *User, in NewPlace) (id int64, secret string, err error) {
	g, err := in.goal()
	if err != nil {
		return 0, "", err
	}
	wants, err := in.wants(u)
	if err != nil {
		return 0, "", err
	}
	if in.Name, err = core.Line("name", in.Name, 60); err != nil {
		return 0, "", err
	}
	if in.Name == "" {
		in.Name = placeNames[in.Kind].In(u.Locale)
	}
	if in.Kind == "address" {
		secret = core.Secret(25)
		g.Secret = secret
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM places WHERE user = ? AND kind <> 'mail'`, u.ID).Scan(&n); err != nil {
			return err
		}
		if n >= mostPlaces {
			return core.Conflict(core.Tf("You have %d places already. Remove one first.", "Zaten %d yeriniz var. Önce birini kaldırın.", n))
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO places (user, kind, name, address, wants, others, created) VALUES (?,?,?,?,?,?,?)`, u.ID, in.Kind, in.Name, p.sealGoal(g), wants, in.Others && u.Staff(), p.now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, "", err
	}
	p.Audit(ctx, u, "place.add", in.Kind)
	return id, secret, nil
}

// SetPlace changes the name of a place and what goes there. Where it leads cannot change: that is a new place. The
// e-mail address has the number 0.
func (p *Panel) SetPlace(ctx context.Context, u *User, id int64, in NewPlace) error {
	in.Kind = "mail"
	if id != 0 {
		l, err := p.place(ctx, u, id)
		if err != nil {
			return err
		}
		if in.Kind = l.Kind; strings.TrimSpace(in.Name) == "" {
			in.Name = l.Name
		}
	}
	wants, err := in.wants(u)
	if err != nil {
		return err
	}
	if in.Name, err = core.Line("name", in.Name, 60); err != nil {
		return err
	}
	others := in.Others && u.Staff()
	if in.Kind == "mail" {
		err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `UPDATE places SET wants = ?, others = ? WHERE user = ? AND kind = 'mail'`, wants, others, u.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				return nil
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO places (user, kind, name, wants, others, created) VALUES (?, 'mail', '', ?, ?, ?)`, u.ID, wants, others, p.now())
			return err
		})
	} else {
		_, err = p.DB.ExecContext(ctx, `UPDATE places SET name = ?, wants = ?, others = ? WHERE id = ? AND user = ?`, in.Name, wants, others, id, u.ID)
	}
	if err == nil {
		p.Audit(ctx, u, "place.set", in.Kind)
	}
	return err
}

func (p *Panel) RemovePlace(ctx context.Context, u *User, id int64) error {
	l, err := p.place(ctx, u, id)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM places WHERE id = ? AND user = ?`, id, u.ID); err != nil {
		return err
	}
	p.Audit(ctx, u, "place.remove", l.Kind)
	return nil
}

// NewSecret gives an own address a new secret. The old one ends at once.
func (p *Panel) NewSecret(ctx context.Context, u *User, id int64) (string, error) {
	l, err := p.place(ctx, u, id)
	if err != nil {
		return "", err
	}
	g, err := p.openGoal(l.address)
	if err != nil {
		return "", err
	}
	if l.Kind != "address" {
		return "", core.ErrNotFound
	}
	g.Secret = core.Secret(25)
	_, err = p.DB.ExecContext(ctx, `UPDATE places SET address = ? WHERE id = ?`, p.sealGoal(g), id)
	p.Audit(ctx, u, "place.secret", l.Kind)
	return g.Secret, err
}

var ruleTry = auth.Rule{Name: "try", Free: 6, First: 20 * time.Second, Max: 10 * time.Minute, Forget: time.Hour}

// TryPlace sends a message at once and says what came back.
func (p *Panel) TryPlace(ctx context.Context, u *User, id int64) error {
	if wait := p.limit.Take(ruleTry, itoa(u.ID)); wait > 0 {
		return tooMany(wait)
	}
	if id == 0 {
		return p.TryPost(ctx, u)
	}
	l, err := p.place(ctx, u, id)
	if err != nil {
		return err
	}
	n := News{ID: core.Secret(10), Kind: "try", State: "info", Title: core.T("It works", "Çalışıyor").In(u.Locale), Text: core.Tf("The messages of %s arrive here.", "%s iletileri buraya geliyor.", p.BrandOf(ctx, u).Name).In(u.Locale), At: p.now()}
	if err := p.carry(ctx, &l, &n); err != nil {
		p.placeState(ctx, l.ID, err)
		why := said(err)
		return (&core.Error{Status: 502, Code: "place", Msg: core.Text{EN: "It did not arrive: " + why.EN, TR: "Ulaşmadı: " + why.TR}}).With(err)
	}
	p.placeState(ctx, l.ID, nil)
	return nil
}

func (p *Panel) placeState(ctx context.Context, id int64, err error) {
	ctx = context.WithoutCancel(ctx)
	if err == nil {
		_, _ = p.DB.ExecContext(ctx, `UPDATE places SET sent = ?, error = '' WHERE id = ?`, p.now(), id)
		return
	}
	_, _ = p.DB.ExecContext(ctx, `UPDATE places SET error = ? WHERE id = ?`, encodeText(said(err)), id)
}

// What is sent

// News is one message on its way. An own address gets it as it is here.
type News struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`  // one of the topics, or try
	State  string   `json:"state"` // down, back, warn, info, ready or failed
	Title  string   `json:"title"`
	Text   string   `json:"text"`
	Sites  []string `json:"sites,omitempty"`
	Server string   `json:"server,omitempty"`
	Order  string   `json:"order,omitempty"`
	Link   string   `json:"link,omitempty"`
	At     int64    `json:"at"`
}

// report is a letter and what the other places need to know about it.
type report struct {
	Letter
	topic, state string
	sites        []string
	server       string
	order        string
	at           int64
	letter       bool // also goes by e-mail to those who want it. The older letters are written anyway
}

func (p *Panel) queue(ctx context.Context, l *Place, u *User, r *report) {
	var recent int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE place = ? AND created > ?`, l.ID, p.now()-3600).Scan(&recent); err != nil || recent >= mostNews {
		slog.Warn("message left out", "place", l.ID, "in this hour", recent, "err", err)
		return
	}
	lines := []string{}
	for _, t := range r.Lines {
		lines = append(lines, t.In(u.Locale))
	}
	n := News{ID: core.Secret(10), Kind: r.topic, State: r.state, Title: r.Subject.In(u.Locale), Text: strings.Join(lines, "\n"), Sites: r.sites, Server: r.server, Order: r.order, Link: r.Path, At: r.at}
	if n.At == 0 {
		n.At = p.now()
	}
	raw, err := json.Marshal(n)
	if err == nil {
		_, err = p.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO messages (place, mark, body, due, created) VALUES (?1,?2,?3,?4,?4) ON CONFLICT DO NOTHING`, l.ID, r.Mark, p.Box.Seal("message", string(raw)), p.now())
	}
	if err != nil {
		slog.Error("message not written", "place", l.ID, "err", err)
		return
	}
	select {
	case p.post <- struct{}{}:
	default:
	}
}

// give hands a report to one person: to their places, and by e-mail. own is false for what concerns a customer of theirs.
func (p *Panel) give(ctx context.Context, u *User, own bool, r report) {
	places, err := p.Places(ctx, u)
	if err != nil {
		slog.Error("places not read", "user", u.ID, "err", err)
		return
	}
	for i := range places {
		l := &places[i]
		if !l.Has(r.topic) || !own && !l.Others {
			continue
		}
		if l.Kind != "mail" {
			p.queue(ctx, l, u, &r)
		} else if r.letter {
			p.tell(ctx, u, r.Letter)
		}
	}
}

// about tells the owner of something, their reseller and the administrators. The last two only where they asked for it.
func (p *Panel) about(ctx context.Context, owner int64, r report) {
	for _, a := range p.audience(ctx, owner) {
		p.give(ctx, &a.User, a.own, r)
	}
}

// aboutServer tells the administrators.
func (p *Panel) aboutServer(ctx context.Context, r report) {
	for _, u := range must(store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE role = 'admin' AND suspended = 0`)) {
		p.give(ctx, &u, true, r)
	}
}

type listener struct {
	User
	own bool
}

func (p *Panel) audience(ctx context.Context, owner int64) []listener {
	var out []listener
	for _, u := range must(store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE suspended = 0 AND (id = ?1 OR id = (SELECT parent FROM users WHERE id = ?1) OR role = 'admin') ORDER BY id`, owner)) {
		if u.ID == owner || u.Role == Admin || u.Role == Reseller {
			out = append(out, listener{u, u.ID == owner})
		}
	}
	return out
}

// Sites

type event struct {
	Site
	W    Watch
	what string // down or back
}

// WhyText says in words what is wrong with a site.
func WhyText(w *Watch) core.Text {
	switch w.Why {
	case "refused":
		return core.T("The web server takes no connection.", "Web sunucusu bağlantı kabul etmiyor.")
	case "late":
		return core.T("No answer came within 10 seconds.", "10 saniye içinde yanıt gelmedi.")
	case "broken":
		return core.T("The connection broke off.", "Bağlantı yarıda kesildi.")
	case "outside":
		return core.T("The site answers on the server, but not by its name from outside.", "Site sunucunun içinde yanıt veriyor ama dışarıdan adıyla açılmıyor.")
	case "word":
		return core.Tf("The page does not show “%s”.", "Sayfada “%s” yazmıyor.", w.Word)
	case "code":
		return core.Tf("It answers with error %d.", "%d hatasıyla yanıt veriyor.", w.Code)
	}
	return core.Text{}
}

// siteNews tells people what changed in one round. Whoever is concerned by several sites gets one message about all.
func (p *Panel) siteNews(ctx context.Context, news []event) {
	type key struct {
		user int64
		own  bool
		what string
	}
	people, lists := map[int64]User{}, map[key][]event{}
	for _, e := range news {
		for _, a := range p.audience(ctx, e.User) {
			people[a.ID] = a.User
			k := key{a.ID, a.own, e.what}
			lists[k] = append(lists[k], e)
		}
	}
	for k, list := range lists {
		u := people[k.user]
		p.give(ctx, &u, k.own, siteReport(list, k.what))
	}
}

func siteReport(list []event, what string) report {
	e := &list[0]
	r := report{topic: "site", state: what, letter: true, at: e.W.Since}
	for _, x := range list {
		r.sites = append(r.sites, x.Domain)
	}
	r.Letter = Letter{Path: siteLink(e.ID) + "/watch", Button: core.T("Look at the site", "Siteye bak")}
	if n := len(list); n > 1 {
		r.Path, r.Button = "/sites", core.T("Look at the sites", "Sitelere bak")
		names := make([]string, 0, 11)
		for _, x := range list[:min(n, 10)] {
			names = append(names, x.Title())
		}
		if n > 10 {
			names = append(names, "…")
		}
		r.Subject = core.Tf("%d sites are down", "%d site kapalı", n)
		if what == "back" {
			r.Subject = core.Tf("%d sites are back", "%d site yeniden açıldı", n)
		}
		r.Lines = []core.Text{{EN: strings.Join(names, ", "), TR: strings.Join(names, ", ")}}
		return r
	}
	if what == "back" {
		r.Subject = core.Tf("%s is back", "%s yeniden açıldı", e.Title())
		r.Lines = []core.Text{core.T("It answers as it should again.", "Yeniden olması gerektiği gibi yanıt veriyor.")}
		return r
	}
	r.Subject = core.Tf("%s is down", "%s kapalı", e.Title())
	if e.W.State == Wrong {
		r.Subject = core.Tf("%s does not answer as it should", "%s olması gerektiği gibi yanıt vermiyor", e.Title())
	}
	r.Lines = []core.Text{WhyText(&e.W), core.T("The panel looked twice. It writes again as soon as the site is back.", "Panel iki kez baktı. Site geri gelince yeniden yazar.")}
	return r
}

// Sending

// reach says which addresses a message may go to. Only tests change it.
var reach = core.Public

var errInner = &core.Error{Status: 422, Code: "inner", Field: "url", Msg: core.T("This address lies inside a private network. Messages only go out to the internet.", "Bu adres özel bir ağın içinde. İletiler yalnızca internete gider.")}

// refusal is an answer that says no. Trying again only helps when final is false.
type refusal struct {
	code  int
	said  string
	final bool
}

func (r *refusal) Error() string {
	return strings.TrimSpace(fmt.Sprintf("answer %d %s", r.code, r.said))
}

// said makes an error short enough to show. It never holds the address, which may be a secret.
func said(err error) core.Text {
	var r *refusal
	var e *core.Error
	var dns *net.DNSError
	var bad *tls.CertificateVerificationError
	var n net.Error
	switch {
	case errors.As(err, &r):
		if r.said != "" {
			return core.Text{EN: r.said, TR: r.said}
		}
		if r.code >= 300 && r.code < 400 {
			return core.T("It wants to send the message on to another address.", "İletiyi başka bir adrese yönlendirmek istiyor.")
		}
		return core.Tf("It answered with error %d.", "%d hatasıyla yanıt verdi.", r.code)
	case errors.As(err, &e):
		return e.Msg
	case errors.As(err, &dns):
		return core.T("This name does not exist.", "Bu ad bulunamadı.")
	case errors.As(err, &bad):
		return core.T("Its certificate is not valid.", "Sertifikası geçerli değil.")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &n) && n.Timeout():
		return core.T("No answer came in time.", "Zamanında yanıt gelmedi.")
	}
	return core.T("The connection did not work.", "Bağlantı kurulamadı.")
}

// away sends to the internet and nowhere else. The address is checked when the connection is made, after the name was
// looked up: a name that leads inside, or changes its mind in between, gets nothing.
var awayClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			a, err := netip.ParseAddrPort(address)
			if err != nil || !reach(a.Addr().Unmap()) {
				return errInner
			}
			return nil
		}}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 8 * time.Second, MaxResponseHeaderBytes: 32 << 10,
		DisableKeepAlives: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// telegram is where bots live. Tests put a server of their own here.
var telegram = "https://api.telegram.org"

// Sign is the header an own address checks: the time, and the HMAC of time, dot and body.
func Sign(secret string, at int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(m, "%d.", at)
	m.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", at, hex.EncodeToString(m.Sum(nil)))
}

var slackSafe = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// carry brings one message to its place.
func (p *Panel) carry(ctx context.Context, l *Place, n *News) error {
	g, err := p.openGoal(l.address)
	if err != nil {
		return err
	}
	mark := map[string]string{"down": "🔴 ", "back": "🟢 ", "warn": "🟠 "}[n.State]
	text := strings.TrimSpace(n.Title + "\n" + n.Text)
	home, look := p.leadTo(ctx, l.user)
	if n.Link != "" {
		n.Link = p.Scheme + "://" + home + n.Link
		text += "\n" + n.Link
	}
	if r := []rune(text); len(r) > 1800 { // Discord takes 2000 letters
		text = string(r[:1800]) + "…"
	}
	to, body, head := g.URL, any(nil), http.Header{}
	switch l.Kind {
	case "telegram":
		to = telegram + "/bot" + g.Token + "/sendMessage"
		body = map[string]any{"chat_id": g.Chat, "text": mark + text, "link_preview_options": map[string]bool{"is_disabled": true}}
	case "slack":
		body = map[string]any{"text": slackSafe.Replace(mark + text), "unfurl_links": false}
	case "discord":
		body = map[string]any{"content": mark + text, "username": look.Name, "allowed_mentions": map[string]any{"parse": []string{}}}
	case "address":
		body = n
	default:
		return core.ErrNotFound
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if l.Kind == "address" {
		head.Set("X-"+brand.Name+"-Event", n.Kind)
		head.Set("X-"+brand.Name+"-Signature", Sign(g.Secret, p.now(), raw))
	}
	return deliverTo(ctx, l.Kind, to, raw, head)
}

func deliverTo(ctx context.Context, kind, to string, raw []byte, head http.Header) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(raw))
	if err != nil {
		return errors.New("the address cannot be used")
	}
	req.Header = head
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", brand.Name+"/"+brand.Version)
	res, err := awayClient.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // it repeats the whole address, and the address is a secret
			err = u.Err
		}
		return err
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	r := &refusal{code: res.StatusCode}
	if kind == "telegram" {
		var a struct {
			Description string `json:"description"`
		}
		_ = json.Unmarshal(answer, &a)
		r.said = strings.Join(strings.Fields(strings.ToValidUTF8(a.Description[:min(len(a.Description), 200)], "")), " ")
	}
	r.final = r.code == http.StatusGone || kind != "address" && slices.Contains([]int{400, 401, 403, 404}, r.code)
	return r
}

// newsWaits say how long to wait after each failed try. Late news about a site are of little use.
var newsWaits = []time.Duration{time.Minute, 5 * time.Minute, 20 * time.Minute, time.Hour}

// passOn sends the messages that wait, a few at a time.
func (p *Panel) passOn(ctx context.Context) {
	if !p.passing.TryLock() {
		return
	}
	defer p.passing.Unlock()
	type waiting struct {
		Place
		id    int64
		tries int
		body  string
	}
	for ctx.Err() == nil {
		list, err := store.Query(ctx, p.DB, func(scan func(...any) error) (w waiting, err error) {
			w.Place, err = scanPlace(func(f ...any) error { return scan(append(f, &w.id, &w.tries, &w.body)...) })
			return w, err
		}, `SELECT `+placeCols+`, m.id, m.tries, m.body FROM messages m JOIN places l ON l.id = m.place JOIN users u ON u.id = l.user WHERE m.sent = 0 AND m.due > 0 AND m.due <= ? AND u.suspended = 0 ORDER BY m.id LIMIT 20`, p.now())
		if err != nil || len(list) == 0 {
			return
		}
		var all sync.WaitGroup
		var stuck atomic.Bool
		room := make(chan struct{}, 4)
		for _, w := range list {
			room <- struct{}{}
			all.Go(func() {
				defer func() { <-room }()
				var n News
				raw, err := p.Box.Open("message", w.body)
				if err == nil {
					err = json.Unmarshal([]byte(raw), &n)
				}
				if err == nil {
					err = p.carry(ctx, &w.Place, &n)
				}
				if ctx.Err() != nil {
					return
				}
				if err == nil {
					_, err = p.DB.ExecContext(ctx, `UPDATE messages SET sent = ?, body = '' WHERE id = ?`, p.now(), w.id)
					p.placeState(ctx, w.Place.ID, nil)
					if err != nil { // nobody should get the same message again and again
						slog.Error("message not marked as sent", "err", err)
						stuck.Store(true)
					}
					return
				}
				due := int64(0) // given up
				var r *refusal
				if w.tries < len(newsWaits) && !(errors.As(err, &r) && r.final) && !errors.Is(err, errInner) {
					due = p.now() + int64(newsWaits[w.tries].Seconds())
				}
				slog.Warn("message not sent", "message", w.id, "to", w.Kind, "try", w.tries+1, "err", err)
				if _, e := p.DB.ExecContext(ctx, `UPDATE messages SET tries = tries + 1, due = ? WHERE id = ?`, due, w.id); e != nil {
					stuck.Store(true)
				}
				p.placeState(ctx, w.Place.ID, err)
			})
		}
		all.Wait()
		if stuck.Load() {
			return
		}
	}
}
