package panel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// A link from a letter signs nobody in. It only lets its reader choose a new password, once.

const (
	resetLife  = time.Hour
	inviteLife = 7 * 24 * time.Hour
)

var (
	ruleForgot   = auth.Rule{Name: "forgot", Free: 3, First: 5 * time.Minute, Max: 6 * time.Hour, Forget: 24 * time.Hour}
	errOldLink   = &core.Error{Status: 410, Code: "old_link", Msg: core.T("This link was used already or is too old. Ask for a new one.", "Bu bağlantı kullanılmış ya da süresi dolmuş. Yenisini isteyin.")}
	errNoPost    = &core.Error{Status: 409, Code: "no_mail", Msg: core.T("The panel cannot send e-mail yet. Set it up under Settings first.", "Panel henüz e-posta gönderemiyor. Önce Ayarlar'dan kurun.")}
	chooseButton = core.T("Choose a password", "Parola belirle")
)

func (p *Panel) resetLink(ctx context.Context, user int64, life time.Duration) (string, error) {
	t := core.Secret(32)
	_, err := p.DB.ExecContext(ctx, `INSERT INTO resets (hash, user, until) VALUES (?,?,?)`, auth.HashToken(t), user, p.now()+int64(life.Seconds()))
	return "/reset/" + t, err
}

// Forgot sends a link for a new password. The answer is the same whether somebody has this address or not, and whether
// they belong to the address of the panel they ask at.
func (p *Panel) Forgot(ctx context.Context, at Entrance, email, ip string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	for _, who := range []string{"net:" + auth.Network(ip), email} {
		if wait := p.limit.Take(ruleForgot, who); wait > 0 {
			return tooMany(wait)
		}
	}
	if !p.CanPost(ctx) {
		return core.Conflict(core.Tf("This panel cannot send e-mail. Ask the person who runs it; on the server %s password sets a new one.", "Bu panel e-posta gönderemiyor. Paneli yöneten kişiye sorun; sunucuda %s password yeni parola belirler.", brand.Bin))
	}
	u, err := scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, email).Scan)
	if errors.Is(err, core.ErrNotFound) || err == nil && (u.Suspended || !at.Welcomes(&u)) {
		return nil
	}
	if err != nil {
		return err
	}
	path, err := p.resetLink(ctx, u.ID, resetLife)
	if err != nil {
		return err
	}
	u.IP = ip
	p.Audit(ctx, &u, "account.forgot", "")
	return p.Tell(ctx, &u, Letter{Must: true, Subject: core.T("Choose a new password", "Yeni parola belirleyin"), Path: path, Button: chooseButton, Lines: []core.Text{
		core.Tf("Somebody at %s asked for a new password for this account. The link works for one hour and only once.", "%s adresinden biri bu hesap için yeni parola istedi. Bağlantı bir saat ve yalnızca bir kez çalışır.", ip),
		core.T("If it was not you, do nothing: your password stays as it is.", "Bunu siz istemediyseniz bir şey yapmayın: parolanız olduğu gibi kalır."),
	}})
}

// ResetFor finds who a link belongs to, without using it up.
func (p *Panel) ResetFor(ctx context.Context, token string) (u User, err error) {
	var id int64
	err = p.DB.QueryRowContext(ctx, `SELECT user FROM resets WHERE hash = ? AND until > ?`, auth.HashToken(token), p.now()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return u, errOldLink
	}
	if err != nil {
		return u, err
	}
	if u, err = p.user(ctx, p.DB, id); err == nil && u.Suspended {
		err = errOldLink
	}
	return u, err
}

// Reset uses a link up. Two-step sign-in stays on: a stolen mailbox alone does not open the panel.
func (p *Panel) Reset(ctx context.Context, token, next, ip string) (User, error) {
	if wait := p.limit.Take(ruleNet, "reset:"+auth.Network(ip)); wait > 0 {
		return User{}, tooMany(wait)
	}
	u, err := p.ResetFor(ctx, token)
	if err != nil {
		return u, err
	}
	if err := p.checkPassword(next, u.Email, u.Name); err != nil {
		return u, err
	}
	hash, err := p.hasher.Hash(ctx, next)
	if err != nil {
		return u, err
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM resets WHERE hash = ?`, auth.HashToken(token))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errOldLink
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM resets WHERE user = ?`, u.ID); err != nil {
			return err
		}
		return changePassword(ctx, tx, u.ID, hash, "", p.now())
	})
	if err != nil {
		return u, err
	}
	p.CheckTerms(ctx)
	u.IP = ip
	p.limit.Reset(ruleNet, "reset:"+auth.Network(ip))
	p.limit.Reset(rulePerson, u.Email)
	p.Audit(ctx, &u, "account.reset", "")
	p.changedLetter(ctx, &u)
	return u, nil
}

func (p *Panel) changedLetter(ctx context.Context, u *User) {
	p.tell(ctx, u, Letter{Must: true, Subject: core.T("Your password was changed", "Parolanız değiştirildi"), Path: "/forgot", Button: core.T("It was not me", "Bunu ben yapmadım"), Lines: []core.Text{
		core.Tf("It was changed from %s. If it was you, all is well.", "Değişiklik %s adresinden yapıldı. Bunu siz yaptıysanız sorun yok.", u.IP),
	}})
}

// invite asks a new person to choose the first password.
func (p *Panel) invite(ctx context.Context, n *User) error {
	path, err := p.resetLink(ctx, n.ID, inviteLife)
	if err != nil {
		return err
	}
	return p.Tell(ctx, n, Letter{Must: true, Subject: core.T("Your hosting account is ready", "Hosting hesabınız hazır"), Path: path, Button: chooseButton, Lines: []core.Text{
		core.Tf("You sign in with %s. Choose your password first; the link works for seven days.", "%s adresiyle giriş yaparsınız. Önce parolanızı belirleyin; bağlantı yedi gün çalışır.", n.Email),
	}})
}

// Invite writes the first letter to somebody once more.
func (p *Panel) Invite(ctx context.Context, u *User, id int64) error {
	n, err := p.Person(ctx, u, id)
	if err != nil {
		return err
	}
	if n.Role == Admin {
		if err := byHand(u); err != nil {
			return err
		}
	}
	if !p.CanPost(ctx) {
		return errNoPost
	}
	p.Audit(ctx, u, "person.invite", n.Email)
	return p.invite(ctx, &n)
}

// newPlace writes to somebody who signs in from a network they were not seen in for 90 days.
func (p *Panel) newPlace(ctx context.Context, u *User, agent string) {
	id, _, _ := u.seat()
	who := "email NOT IN (SELECT email FROM users WHERE boss = ?1) AND ?3 <> ''"
	if u.Boss != 0 {
		who = "email = ?3"
	}
	ips, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) },
		`SELECT DISTINCT ip FROM audit WHERE user = ?1 AND `+who+` AND action IN ('login', 'login.google', 'login.passkey', 'login.link') AND at > ?2`, id, p.now()-90*86400, u.Email)
	if err != nil || len(ips) == 0 { // nobody is surprised by the very first time
		return
	}
	here := auth.Network(u.IP)
	for _, ip := range ips {
		if auth.Network(ip) == here {
			return
		}
	}
	l := Letter{Must: true, Mark: "place:" + here + ":" + p.day(), Subject: core.T("Somebody signed in from a new place", "Yeni bir yerden giriş yapıldı"), Path: "/account", Button: core.T("Look at my sign-ins", "Girişlerime bak"), Lines: []core.Text{
		core.Tf("Address: %s. Program: %s.", "Adres: %s. Program: %s.", u.IP, agent[:min(len(agent), 200)]),
		core.T("If it was you, all is well. If not, change your password now and turn on two-step sign-in.", "Bunu siz yaptıysanız sorun yok. Değilse parolanızı hemen değiştirin ve iki adımlı girişi açın."),
	}}
	p.tell(ctx, u, l)
	p.give(ctx, u, true, report{Letter: l, topic: "login", state: "warn"})
}

// watch looks for what somebody should know before it hurts.
func (p *Panel) watch(ctx context.Context) {
	p.watchVPN(ctx)
	p.watchDisk(ctx)
	p.watchCerts(ctx)
	p.watchAddresses(ctx)
	for _, s := range must(p.Servers(ctx)) {
		if s.Joined && ctx.Err() == nil {
			p.watchServer(ctx, s)
			p.WatchScans(ctx, s)
		}
	}
}

func (p *Panel) watchDisk(ctx context.Context) {
	type full struct {
		user, disk int64
	}
	for _, x := range must(store.Query(ctx, p.DB, func(scan func(...any) error) (x full, err error) { return x, scan(&x.user, &x.disk) }, `SELECT user, disk FROM usage`)) {
		u, err := p.user(ctx, p.DB, x.user)
		if err != nil || u.Suspended || u.Limits.Disk <= 0 {
			continue
		}
		mb := x.disk >> 20
		part := mb * 100 / int64(u.Limits.Disk)
		var l Letter
		switch {
		case part >= 100:
			l = Letter{Must: true, Mark: "disk100:" + p.week(), Subject: core.T("Your disk space is used up", "Disk alanınız doldu"), Path: "/account/usage", Button: core.T("See what uses it", "Ne kapladığını gör"), Lines: []core.Text{
				core.Tf("%d of %d MB are in use. Uploads, e-mail and databases may stop working until something is deleted.", "%d / %d MB kullanılıyor. Bir şeyler silinene kadar yüklemeler, e-posta ve veritabanları çalışmayabilir.", mb, u.Limits.Disk),
			}}
		case part >= 85:
			l = Letter{Mark: "disk85:" + p.Now().UTC().Format("2006-01"), Subject: core.T("Your disk space is nearly used up", "Disk alanınız dolmak üzere"), Path: "/account/usage", Button: core.T("See what uses it", "Ne kapladığını gör"), Lines: []core.Text{
				core.Tf("%d of %d MB are in use.", "%d / %d MB kullanılıyor.", mb, u.Limits.Disk),
			}}
		default:
			continue
		}
		p.tell(ctx, &u, l)
		// Somebody else may read this one, so it says whose space it is.
		l.Lines = append(l.Lines, core.Tf("Account: %s.", "Hesap: %s.", u.Email))
		l.Mark += ":" + itoa(u.ID)
		p.about(ctx, u.ID, report{Letter: l, topic: "package", state: "warn"})
	}
}

// watchCerts speaks up when the end is near and renewing did not work. The panel begins to renew 30 days before.
func (p *Panel) watchCerts(ctx context.Context) {
	now := p.now()
	for _, s := range must(store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE u.suspended = 0 AND s.cert_until > 0 AND s.cert_until < ?`, now+14*86400)) {
		u, err := p.user(ctx, p.DB, s.User)
		if err != nil {
			continue
		}
		left := max(s.CertUntil-now, 0) / 86400
		l := Letter{Mark: "cert:" + itoa(s.ID) + ":" + p.week(), Subject: core.Tf("The certificate of %s ends soon", "%s sertifikasının süresi doluyor", s.Domain), Path: "/sites/" + itoa(s.ID) + "/ssl", Button: core.T("Open the certificate", "Sertifikayı aç"), Lines: []core.Text{
			oneOr(left, core.T("One day is left. After that browsers warn everybody who visits the site.", "Bir gün kaldı. Sonrasında tarayıcılar siteyi açan herkesi uyarır."), core.Tf("%d days are left. After that browsers warn everybody who visits the site.", "%d gün kaldı. Sonrasında tarayıcılar siteyi açan herkesi uyarır.", left)),
		}}
		if s.CertError != nil {
			l.Lines = append(l.Lines, core.Tf("Renewing did not work: %s", "Yenilenemedi: %s", *s.CertError))
		}
		p.tell(ctx, &u, l)
		p.about(ctx, u.ID, report{Letter: l, topic: "certificate", state: "warn", sites: []string{s.Domain}})
	}
}

// watchAddresses does the same for the addresses of resellers.
func (p *Panel) watchAddresses(ctx context.Context) {
	now := p.now()
	for _, a := range must(store.Query(ctx, p.DB, scanAddress, `SELECT `+addressCols+` WHERE u.suspended = 0 AND a.cert_until > 0 AND a.cert_until < ?`, now+14*86400)) {
		u, err := p.user(ctx, p.DB, a.User)
		if err != nil {
			continue
		}
		l := Letter{Must: true, Mark: "address:" + itoa(a.ID) + ":" + p.week(), Subject: core.Tf("The certificate of %s ends soon", "%s sertifikasının süresi doluyor", a.Title()), Path: addressLink(a.ID), Button: core.T("Open the address", "Adresi aç"), Lines: []core.Text{
			oneOr(max(a.CertUntil-now, 0)/86400, core.T("One day is left. After that browsers warn everybody who signs in there.", "Bir gün kaldı. Sonrasında tarayıcılar oradan giriş yapan herkesi uyarır."), core.Tf("%d days are left. After that browsers warn everybody who signs in there.", "%d gün kaldı. Sonrasında tarayıcılar oradan giriş yapan herkesi uyarır.", max(a.CertUntil-now, 0)/86400)),
		}}
		if a.CertError != nil {
			l.Lines = append(l.Lines, core.Tf("Renewing did not work: %s", "Yenilenemedi: %s", *a.CertError))
		}
		p.tell(ctx, &u, l)
		p.give(ctx, &u, true, report{Letter: l, topic: "certificate", state: "warn"})
	}
}

func (p *Panel) watchServer(ctx context.Context, s Server) {
	c, err := p.Engine(ctx, s.ID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var list []engine.ServiceState
	key := itoa(s.ID)
	if err := c.Call(ctx, "sys.services", struct{}{}, &list, nil); err != nil {
		// One missed answer is no news. Three in a row are a quarter of an hour.
		if p.missed(s.ID, 1) == 3 {
			p.warnAdmins(context.WithoutCancel(ctx), "service", s.Name, Letter{Must: true, Mark: "away:" + key + ":" + p.day(), Subject: core.Tf("The server %s does not answer", "%s sunucusu yanıt vermiyor", s.Name), Path: "/servers/" + key, Button: core.T("Open the server", "Sunucuyu aç"), Lines: []core.Text{
				core.T("The panel asked it three times in fifteen minutes. Its websites may be down too.", "Panel on beş dakika içinde üç kez sordu. Web siteleri de kapalı olabilir."),
			}})
		}
		return
	}
	p.missed(s.ID, 0)
	p.watchMail(ctx, s)
	for _, v := range list {
		if v.State == "failed" && v.Name != engine.VPNName { // that one has a letter of its own
			p.warnAdmins(ctx, "service", s.Name, Letter{Must: true, Mark: "service:" + key + ":" + v.Name + ":" + p.day(), Subject: core.Tf("%s stopped on %s", "%s, %s sunucusunda durdu", v.Title, s.Name), Path: "/servers/" + key, Button: core.T("Open the server", "Sunucuyu aç"), Lines: []core.Text{
				core.T("It ended with an error and did not come back by itself. You can start it again on the page of the server.", "Bir hatayla kapandı ve kendiliğinden açılmadı. Sunucunun sayfasından yeniden başlatabilirsiniz."),
			}})
		}
	}
	var up engine.Updates
	err = c.Call(ctx, "updates.list", map[string]bool{"fresh": false}, &up, nil)
	if v := up.Self; err == nil && v.Last != nil && !v.Last.OK && v.New == v.Last.To {
		p.tellAdmins(ctx, Letter{Must: true, Mark: "version-bad:" + key + ":" + v.New, Subject: core.Tf("Version %s could not be installed on %s", "%s sürümü kurulamadı: %s", v.New, s.Name), Path: "/servers/" + key + "/updates", Button: core.T("Look at it", "Göz at"), Lines: []core.Text{
			v.Last.Text, core.T("The version you had runs as before.", "Önceki sürüm eskisi gibi çalışıyor."),
		}})
	} else if err == nil && v.New != "" && !v.Auto {
		p.tellAdmins(ctx, Letter{Must: v.Safety, Mark: "version:" + key + ":" + v.New, Subject: core.Tf("%s %s is ready for %s", "%s %s hazır: %s", brand.Name, v.New, s.Name), Path: "/servers/" + key + "/updates", Button: core.T("Look at it", "Göz at"), Lines: []core.Text{v.Notes}})
	}
	if err == nil && !up.Auto {
		n := 0
		for _, x := range up.List {
			if x.Safety {
				n++
			}
		}
		if n > 0 {
			p.tellAdmins(ctx, Letter{Mark: "updates:" + key + ":" + p.week(), Subject: core.Tf("%d security updates wait on %s", "%d güvenlik güncellemesi bekliyor: %s", n, s.Name), Path: "/servers/" + key + "/updates", Button: core.T("Look at the updates", "Güncellemelere bak"), Lines: []core.Text{
				core.T("They close known holes. You can also let them install themselves at night.", "Bilinen açıkları kapatırlar. Gece kendiliğinden kurulmalarını da seçebilirsiniz."),
			}})
		}
	}
	var m struct {
		Minute []engine.Sample `json:"hour"`
	}
	if c.Call(ctx, "sys.metrics", struct{}{}, &m, nil) != nil || len(m.Minute) == 0 {
		return
	}
	p.watchLoad(ctx, &s, m.Minute)
}

// warnAdmins writes a letter to the administrators and tells their other places.
func (p *Panel) warnAdmins(ctx context.Context, topic, server string, l Letter) {
	p.tellAdmins(ctx, l)
	p.aboutServer(ctx, report{Letter: l, topic: topic, state: "warn", server: server})
}

// missed counts answers a server did not give. 0 begins anew.
func (p *Panel) missed(server int64, add int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.away == nil {
		p.away = map[int64]int{}
	}
	if add == 0 {
		delete(p.away, server)
	} else {
		p.away[server] += add
	}
	return p.away[server]
}

// oneOr keeps "1 days" out of a sentence.
func oneOr[N int | int64](n N, one, more core.Text) core.Text {
	if n == 1 {
		return one
	}
	return more
}
