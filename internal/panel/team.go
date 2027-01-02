package panel

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// The team of an account: people who sign in with an e-mail address and a password of their own and then work in the
// account of somebody else. Each one is a user whose boss is that person. They have nothing themselves, no package and no
// folder on a server.

// Rights are what somebody of a team may do.
type Rights struct {
	Role  string   `json:"role"`            // one of Roles
	Parts []string `json:"parts,omitempty"` // with the role "own"
	Look  bool     `json:"look,omitempty"`  // changes nothing
	Only  bool     `json:"only,omitempty"`  // nothing but Sites, even when none of them is left
	Sites []int64  `json:"sites,omitempty"`
}

// Role is a ready set of rights.
type Role struct {
	Key   string    `json:"key"`
	Title core.Text `json:"title"`
	Note  core.Text `json:"note"`
	For   string    `json:"for,omitempty"` // only in the team of such a person
	Parts []string  `json:"parts,omitempty"`
}

const (
	RoleAll       = "all"
	RoleSites     = "sites"
	RoleMail      = "mail"
	RoleDatabases = "databases"
	RoleCustomers = "customers"
	RoleLook      = "look"
	RoleOwn       = "own"
)

var Roles = []Role{
	{Key: RoleAll, Title: core.T("Everything", "Her şey"), Note: core.T("All you can do yourself, except sign-in, packages and this page", "Sizin yapabildiğiniz her şey; giriş ayarları, paketler ve bu sayfa hariç")},
	{Key: RoleSites, Title: core.T("Websites and files", "Web siteleri ve dosyalar"), Note: core.T("Websites with their files, backups, schedule and visitors", "Siteler, dosyaları, yedekleri, zamanlaması ve ziyaretçileri"),
		Parts: []string{PartSites, PartFiles, PartTerminal, PartGit, PartBackups, PartCron, PartStats, PartAI}},
	{Key: RoleMail, Title: core.T("E-mail only", "Yalnızca e-posta"), Note: core.T("Mailboxes and forwards", "Posta kutuları ve yönlendirmeler"), Parts: []string{PartMail, PartAI}},
	{Key: RoleDatabases, Title: core.T("Databases only", "Yalnızca veritabanları"), Note: core.T("Databases and what is in them", "Veritabanları ve içindekiler"), Parts: []string{PartDatabases, PartAI}},
	{Key: RoleCustomers, Title: core.T("Customers and websites", "Müşteriler ve siteler"), Note: core.T("Everything except the server itself", "Sunucunun kendisi dışında her şey"), For: Admin,
		Parts: []string{PartCustomers, PartSites, PartFiles, PartTerminal, PartGit, PartBackups, PartCron, PartStats, PartDatabases, PartMail, PartDNS, PartCloud, PartFTP, PartSSH, PartAI}},
	{Key: RoleLook, Title: core.T("Only looking", "Yalnızca bakma"), Note: core.T("Sees everything and changes nothing", "Her şeyi görür, hiçbir şeyi değiştirmez")},
	{Key: RoleOwn, Title: core.T("Your own choice", "Kendi seçiminiz"), Note: core.T("Tick what this person may do", "Bu kişinin yapabileceklerini işaretleyin")},
}

// RolesFor are the ones that make sense in the team of u.
func RolesFor(u *User) []Role {
	return slices.DeleteFunc(slices.Clone(Roles), func(r Role) bool { return r.For != "" && r.For != u.Role })
}

// PartsFor are the parts u can pass on.
func PartsFor(u *User) []Part {
	return slices.DeleteFunc(slices.Clone(Parts), func(p Part) bool { return p.Key == PartAI || !u.May(p.Key) })
}

func roleOf(key string) (Role, bool) {
	i := slices.IndexFunc(Roles, func(r Role) bool { return r.Key == key })
	if i < 0 {
		return Role{}, false
	}
	return Roles[i], true
}

func (r Rights) has(part string) bool {
	p, ok := partOf(part)
	if !ok || r.Only && p.Wide {
		return false
	}
	switch r.Role {
	case RoleAll, RoleLook:
		return true
	case RoleOwn: // an app password never gives more than its person has, so nobody has to be kept from making one
		return part == PartAI || slices.Contains(r.Parts, part)
	}
	x, _ := roleOf(r.Role)
	return slices.Contains(x.Parts, part)
}

// Looks tells whether somebody changes nothing.
func (r Rights) Looks() bool { return r.Look || r.Role == RoleLook }

// whole tells whether somebody sees everything the owner of the account sees.
func (r Rights) whole() bool { return !r.Only && (r.Role == RoleAll || r.Role == RoleLook) }

// Title is the name of the role.
func (r Rights) Title() core.Text { x, _ := roleOf(r.Role); return x.Title }

// Self is the person who sits at the keyboard, also when they work in the account of somebody else.
func (u *User) Self() *User {
	if u.Mate != nil && u.By == nil {
		return u.Mate
	}
	return u
}

// seat is the place of somebody in the panel. People of a team sit where the owner of the account sits.
func (u *User) seat() (id int64, role string, parent int64) {
	if u.Boss != 0 {
		return u.Boss, u.boss.role, u.boss.parent
	}
	return u.ID, u.Role, u.Parent
}

// OfAdmin tells whether somebody is an administrator or works for one. What guards administrators guards their team too.
func (u *User) OfAdmin() bool {
	_, role, _ := u.seat()
	return role == Admin
}

// runs tells whether somebody has the servers or all customers in their hands: an administrator, or somebody of the team of
// one who may change things there.
func (u *User) runs() bool {
	return u.OfAdmin() && (u.Boss == 0 || !u.Rights.Looks() && (u.Rights.has(PartServer) || u.Rights.has(PartCustomers)))
}

// Acting is the account somebody works in: their own one, or for somebody of a team the one of the owner, with the rights
// the owner gave. What m says about this visit goes along.
func (p *Panel) Acting(ctx context.Context, m *User) (*User, error) {
	if m.Boss == 0 {
		return m, nil
	}
	u, err := p.user(ctx, p.DB, m.Boss)
	if err != nil {
		return nil, err
	}
	u.Mate = m
	u.IP, u.Session, u.Via, u.Root, u.Locale, u.Skin = m.IP, m.Session, m.Via, m.Root, m.Locale, m.Skin
	u.ReadOnly = m.ReadOnly || m.Rights.Looks()
	return &u, nil
}

// As finds somebody by number or e-mail address, for the command line of the server. People of a team are there too.
func (p *Panel) As(ctx context.Context, who string) (User, error) {
	if id, err := strconv.ParseInt(who, 10, 64); err == nil {
		return p.user(ctx, p.DB, id)
	}
	return scanUser(p.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, strings.ToLower(strings.TrimSpace(who))).Scan)
}

// only narrows a question down to the websites somebody looks after. col holds the number of a site.
func (u *User) only(col string) string {
	if u.Mate == nil || !u.Mate.Rights.Only {
		return ""
	}
	in := []string{"-1"}
	for _, id := range u.Mate.Rights.Sites {
		in = append(in, itoa(id))
	}
	return " AND " + col + " IN (" + strings.Join(in, ",") + ")"
}

// Everything tells whether somebody has every part an account of a customer has. The server is not one of them.
func (u *User) Everything() bool {
	return u.Mate == nil || !slices.ContainsFunc(Parts, func(p Part) bool {
		return p.Key != PartServer && p.Key != PartCustomers && !u.Mate.Rights.has(p.Key)
	})
}

// Single tells whether somebody looks after single websites and not after the account.
func (u *User) Single() bool { return u.only("") != "" }

// sees tells whether a site is there for somebody.
func (u *User) sees(site int64) bool {
	return u.Mate == nil || !u.Mate.Rights.Only || slices.Contains(u.Mate.Rights.Sites, site)
}

// Show leaves out what a site keeps for the people who look after its settings: those can hold passwords.
func (u *User) Show(s Site) Site {
	if !u.May(PartGit) {
		s.Git = core.Git{}
	}
	if u.May(PartSites) {
		return s
	}
	out := Site{User: s.User, Owner: s.Owner, Server: s.Server, Commit: s.Commit, Backup: s.Backup, Created: s.Created}
	out.ID, out.Domain, out.Aliases, out.Kind, out.Dir, out.Cert, out.Git, out.Suspended, out.Over = s.ID, s.Domain, s.Aliases, s.Kind, s.Dir, s.Cert, s.Git, s.Suspended, s.Over
	return out
}

// onlyNames does the same for mail domains: those a website of theirs is known by.
func (u *User) onlyNames(col string) string {
	if u.only("") == "" {
		return ""
	}
	return " AND " + col + " IN (SELECT n.name FROM names n JOIN sites s ON s.id = n.site WHERE s.user = " + itoa(u.ID) + u.only("s.id") + ")"
}

// onlyZones leaves out the domains that also hold names of other websites.
func (u *User) onlyZones() string {
	if u.only("") == "" {
		return ""
	}
	return u.onlyNames("zones.name") + " AND NOT EXISTS (SELECT 1 FROM names n JOIN sites s ON s.id = n.site WHERE (n.name = zones.name OR length(n.name) > length(zones.name) AND substr(n.name, length(n.name) - length(zones.name)) = '.' || zones.name) AND NOT (1 = 1" + u.only("s.id") + "))"
}

var (
	errTeam = core.Conflict(core.T("Only the owner of this account can do this.", "Bunu yalnızca hesabın sahibi yapabilir."))
	ErrPart = &core.Error{Status: 403, Code: "not_yours", Msg: core.T("This is not part of what you do here. The owner of the account can change that.", "Bu, buradaki görevinizin dışında. Hesabın sahibi bunu değiştirebilir.")}
	ErrOff  = &core.Error{Status: 403, Code: "not_in_package", Msg: core.T("The package of this account does not have this part.", "Bu hesabın paketinde bu bölüm yok.")}
)

// Mate is somebody of a team, for the page about it.
type Mate struct {
	ID        int64  `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	Rights    Rights `json:"rights"`
	Paused    bool   `json:"paused"`
	TwoFactor bool   `json:"two_factor"`
	Created   int64  `json:"created"`
	Seen      int64  `json:"seen"` // the last visit, 0 when they never came
}

const mostMates = 50

// ruleTeam keeps an account from sending invitations to the whole world.
var ruleTeam = auth.Rule{Name: "team", Free: 25, First: time.Minute, Max: time.Hour, Forget: 24 * time.Hour}

func (p *Panel) slowTeam(u *User) error {
	if u.Root {
		return nil
	}
	if wait := p.limit.Take(ruleTeam, itoa(u.ID)); wait > 0 {
		return tooMany(wait)
	}
	return nil
}

// Team lists who else works in the account of u, or of somebody u looks after.
func (p *Panel) Team(ctx context.Context, u *User, id int64) ([]Mate, error) {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return nil, err
	}
	return store.Query(ctx, p.DB, func(scan func(...any) error) (m Mate, err error) {
		var rights string
		var did int64
		if err := scan(&m.ID, &m.Email, &m.Name, &rights, &m.Paused, &m.TwoFactor, &m.Created, &m.Seen, &did); err != nil {
			return m, err
		}
		m.Seen = max(m.Seen, did)
		return m, json.Unmarshal([]byte(rights), &m.Rights)
	}, `SELECT id, email, name, rights, suspended, totp_on = 1 OR EXISTS (SELECT 1 FROM passkeys k WHERE k.user = users.id), created,
		COALESCE((SELECT max(seen) FROM sessions s WHERE s.user = users.id), 0), COALESCE((SELECT max(at) FROM audit a WHERE a.user = ?1 AND a.email = users.email), 0) FROM users WHERE boss = ?1 ORDER BY name, email`, t.ID)
}

// SaveMate is what the form for somebody of a team sends.
type SaveMate struct {
	ID       int64    `json:"id"`
	Email    string   `json:"email"`
	Name     string   `json:"name"`
	Password string   `json:"password"`
	Invite   bool     `json:"invite"` // they choose the password themselves, with a link from a letter
	Locale   string   `json:"locale"`
	Role     string   `json:"role"`
	Parts    []string `json:"parts"`
	Look     bool     `json:"look"`
	Only     bool     `json:"only"`
	Sites    []int64  `json:"sites"`
}

// leads refuses everybody but the owner of the account, in person.
func leads(u *User) error {
	if u.Mate != nil || u.Boss != 0 {
		return errTeam
	}
	return own(u)
}

// mate finds somebody of the own team.
func (p *Panel) mate(ctx context.Context, u *User, id int64) (User, error) {
	if err := leads(u); err != nil {
		return User{}, err
	}
	m, err := p.user(ctx, p.DB, id)
	if err == nil && (m.Boss == 0 || m.Boss != u.ID) {
		return User{}, core.ErrNotFound
	}
	return m, err
}

// rightsOf checks what a form says somebody may do. Nobody gets more than u has.
func (p *Panel) rightsOf(ctx context.Context, u *User, in SaveMate) (r Rights, err error) {
	if in.Role == "" {
		return r, core.Bad("role", core.T("Choose what this person may do.", "Bu kişinin ne yapabileceğini seçin."))
	}
	x, ok := roleOf(in.Role)
	if !ok || x.For != "" && x.For != u.Role {
		return r, core.Bad("role", core.T("Choose what this person may do.", "Bu kişinin ne yapabileceğini seçin."))
	}
	r = Rights{Role: in.Role, Look: in.Look && in.Role != RoleLook, Only: in.Only}
	if in.Role == RoleOwn {
		for _, k := range in.Parts {
			if _, ok := partOf(k); !ok || !u.May(k) {
				return r, core.Bad("parts", core.Tf("There is no part %q you could pass on.", "Verebileceğiniz %q diye bir bölüm yok.", k))
			}
			if !slices.Contains(r.Parts, k) {
				r.Parts = append(r.Parts, k)
			}
		}
		if len(r.Parts) == 0 {
			return r, core.Bad("parts", core.T("Tick at least one part.", "En az bir bölüm işaretleyin."))
		}
	}
	if !in.Only {
		return r, nil
	}
	if in.Role == RoleCustomers {
		return r, core.Bad("sites", core.T("Somebody who looks after customers sees all their websites.", "Müşterilere bakan biri onların bütün sitelerini görür."))
	}
	mine, err := p.Sites(ctx, u, u.ID)
	if err != nil {
		return r, err
	}
	for _, id := range in.Sites {
		if !slices.ContainsFunc(mine, func(s Site) bool { return s.ID == id }) {
			return r, core.Bad("sites", core.T("One of these websites is not in this account.", "Bu sitelerden biri bu hesapta değil."))
		}
		if !slices.Contains(r.Sites, id) {
			r.Sites = append(r.Sites, id)
		}
	}
	if len(r.Sites) == 0 {
		return r, core.Bad("sites", core.T("Choose at least one website.", "En az bir site seçin."))
	}
	if in.Role == RoleOwn && !slices.ContainsFunc(r.Parts, r.has) {
		return r, core.Bad("parts", core.T("None of these parts belongs to a single website.", "Bu bölümlerin hiçbiri tek bir siteye ait değil."))
	}
	return r, nil
}

// SaveMate adds somebody to the team of u, or changes what they may do.
func (p *Panel) SaveMate(ctx context.Context, u *User, in SaveMate) (m User, err error) {
	if err := leads(u); err != nil {
		return m, err
	}
	if in.ID != 0 {
		if m, err = p.mate(ctx, u, in.ID); err != nil {
			return m, err
		}
	}
	if in.Email, err = core.Email("email", in.Email); err != nil {
		return m, err
	}
	if in.Name, err = core.Line("name", in.Name, 200); err != nil {
		return m, err
	}
	r, err := p.rightsOf(ctx, u, in)
	if err != nil {
		return m, err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return m, err
	}
	if in.ID == 0 {
		if err := p.slowTeam(u); err != nil {
			return m, err
		}
		if in.Invite {
			if !p.CanPost(ctx) {
				return m, errNoPost
			}
			in.Password = core.Password()
		}
	}
	hash := ""
	if in.Password != "" || in.ID == 0 {
		if err := p.checkPassword(in.Password, in.Email, in.Name); err != nil {
			return m, err
		}
		if hash, err = p.hasher.Hash(ctx, in.Password); err != nil {
			return m, err
		}
	}
	taken := func(err error) error {
		if strings.Contains(err.Error(), "users.email") {
			return core.Bad("email", core.T("Somebody already uses this address. Everybody needs one of their own.", "Bu adresi zaten biri kullanıyor. Herkesin kendi adresi olmalı."))
		}
		return err
	}
	if in.ID != 0 {
		if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET email = ?, name = ?, rights = ? WHERE id = ?`, in.Email, in.Name, string(raw), m.ID); err != nil {
				return taken(err)
			}
			if in.Email != m.Email { // letters to the old address no longer open the account
				if _, err := tx.ExecContext(ctx, `DELETE FROM resets WHERE user = ?`, m.ID); err != nil {
					return err
				}
			}
			if hash != "" {
				return changePassword(ctx, tx, m.ID, hash, "", p.now())
			}
			return nil
		}); err != nil {
			return m, err
		}
		p.Audit(ctx, u, "team.edit", in.Email+": "+r.Title().EN)
		p.CheckTerms(ctx)
		return p.user(ctx, p.DB, m.ID)
	}
	in.Locale = cmp.Or(core.Locale(in.Locale), u.Locale)
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		n := 0
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE boss = ?`, u.ID).Scan(&n); err != nil {
			return err
		}
		if n >= mostMates {
			return core.Conflict(core.Tf("A team can have %d people.", "Bir ekipte en fazla %d kişi olabilir.", mostMates))
		}
		// The name of an account has to be there and is never used: nothing on a server belongs to this person.
		id, err := store.Next(ctx, p.DB, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO users (id, role, boss, rights, email, name, password, changed, locale, limits, server, account, created) VALUES (?,?,?,?,?,?,?,?,?,'{}',?,?,?)`,
			id, Customer, u.ID, string(raw), in.Email, in.Name, hash, p.now(), in.Locale, u.Server, "~"+core.Secret(12), p.now())
		if err != nil {
			return taken(err)
		}
		m, err = p.user(ctx, tx, id)
		return err
	})
	if err != nil {
		return m, err
	}
	p.Audit(ctx, u, "team.add", m.Email+": "+r.Title().EN)
	// Whoever gets hold of an open window could let themselves in for good, so the owner hears of it.
	p.tell(ctx, u, Letter{Must: true, Subject: core.T("Somebody can now work in your account", "Artık hesabınızda biri daha çalışabiliyor"), Path: "/team", Button: core.T("Look at the team", "Ekibe bak"), Lines: []core.Text{
		core.Tf("%s was added to your team. If this was not you, take them off it and choose a new password.", "%s ekibinize eklendi. Bunu siz yapmadıysanız ekipten çıkarın ve yeni bir parola belirleyin.", m.Email),
	}})
	if in.Invite {
		err = p.inviteMate(ctx, u, &m)
	}
	return m, err
}

func (p *Panel) inviteMate(ctx context.Context, u *User, m *User) error {
	path, err := p.resetLink(ctx, m.ID, inviteLife)
	if err != nil {
		return err
	}
	return p.Tell(ctx, m, Letter{Must: true, Subject: core.Tf("%s lets you work in their hosting account", "%s sizi hosting hesabının ekibine aldı", u.Email), Path: path, Button: chooseButton, Lines: []core.Text{
		core.Tf("You sign in with %s. Choose your password first; the link works for seven days.", "%s adresiyle giriş yaparsınız. Önce parolanızı belirleyin; bağlantı yedi gün çalışır.", m.Email),
	}})
}

// InviteMate writes the first letter once more.
func (p *Panel) InviteMate(ctx context.Context, u *User, id int64) error {
	m, err := p.mate(ctx, u, id)
	if err != nil {
		return err
	}
	if !p.CanPost(ctx) {
		return errNoPost
	}
	if err := p.slowTeam(u); err != nil {
		return err
	}
	p.Audit(ctx, u, "team.invite", m.Email)
	return p.inviteMate(ctx, u, &m)
}

// PauseMate keeps somebody of the team out until they are let in again.
func (p *Panel) PauseMate(ctx context.Context, u *User, id int64, on bool) error {
	m, err := p.mate(ctx, u, id)
	if err != nil {
		return err
	}
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET suspended = ? WHERE id = ?`, on, m.ID); err != nil || !on {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user = ?1 OR by = ?1`, m.ID)
		return err
	}); err != nil {
		return err
	}
	p.Audit(ctx, u, map[bool]string{true: "team.pause", false: "team.resume"}[on], m.Email)
	p.CheckTerms(ctx)
	return nil
}

// RemoveMate takes somebody off the team. Their sign-in, app passwords and open sessions go with them.
func (p *Panel) RemoveMate(ctx context.Context, u *User, id int64) error {
	m, err := p.mate(ctx, u, id)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ? AND boss = ?`, m.ID, u.ID); err != nil {
		return err
	}
	p.Audit(ctx, u, "team.remove", m.Email)
	p.CheckTerms(ctx)
	return nil
}

// A letter with a link for a new password opens an account. Whoever looks after e-mail or DNS in a team could read the one
// of somebody else, so the ways such a letter takes are not for them.

var errMailKey = core.Conflict(core.T("Somebody signs in to this panel with this address, so only the owner of the account can change it.", "Birisi bu panele bu adresle giriş yapıyor, bu yüzden onu yalnızca hesabın sahibi değiştirebilir."))

var errMailProgram = core.Conflict(core.T("Somebody signs in to this panel with this address. A program with an app password cannot change it, do it on this page yourself.", "Birisi bu panele bu adresle giriş yapıyor. Uygulama parolasıyla bağlanan bir program onu değiştiremez, bunu panelde kendiniz yapın."))

// key is what somebody hears who may not touch such an address, and whose own address is not meant: a member of a team may
// change the one they sign in with, a program that found an app password none at all.
func (u *User) key() (self int64, no error) {
	switch {
	case u.Via != "":
		return 0, errMailProgram
	case u.Mate != nil:
		return u.Mate.ID, errMailKey
	}
	return 0, nil
}

// opens refuses changes to an address that somebody outside the account signs in with, so that a letter with a link for a
// new password cannot be caught by another account. "@domain" means what catches all others there. owner is the account the
// address belongs to: a member of a team or a program may take none that anybody else here signs in with, a customer or a
// reseller none that another account signs in with, and a panel admin looks after everyone.
func (p *Panel) opens(ctx context.Context, u *User, owner int64, address string) error {
	if u.Role == Admin {
		return nil
	}
	self, no := u.key()
	address = strings.ToLower(address)
	same, n := "email", 0
	if strings.HasPrefix(address, "@") {
		same = "substr(email, length(email) - " + strconv.Itoa(len(address)-1) + ")"
	}
	var err error
	if no != nil { // a team member (self) or a program: none that anybody else here signs in with
		err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id <> ?1 AND `+same+` = ?2`, self, address).Scan(&n)
	} else { // a customer or a reseller: none that an account other than owner signs in with
		no = errMailKey
		err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id <> ?1 AND COALESCE(boss,0) <> ?1 AND `+same+` = ?2`, owner, address).Scan(&n)
	}
	if err == nil && n > 0 {
		err = no
	}
	return err
}

// sendsAs refuses the same people another way for the letters of a domain that the panel itself writes from: links for a new
// password would take it too. Only a panel admin may own that domain.
func (p *Panel) sendsAs(ctx context.Context, u *User, domain string) error {
	if u.Role == Admin {
		return nil
	}
	_, from, _ := strings.Cut(p.Post(ctx).From, "@")
	if !strings.EqualFold(cmp.Or(from, p.Hostname(ctx, 1)), domain) {
		return nil
	}
	if _, no := u.key(); no != nil {
		return no
	}
	return errMailKey
}

// notYours is the answer to a change that signedIn found, or the error it met.
func notYours(u *User, err error) error {
	if _, no := u.key(); err == nil && no != nil {
		return no
	}
	return cmp.Or(err, error(errMailKey))
}

// signedIn are the domains of a zone in which somebody else has the address they sign in with.
func (p *Panel) signedIn(ctx context.Context, u *User, owner int64, zone string) ([]string, error) {
	if u.Role == Admin {
		return nil, nil
	}
	self, no := u.key()
	where, arg := `id <> ?1`, self
	if no == nil { // a customer or a reseller: the addresses of accounts other than owner
		where, arg = `id <> ?1 AND COALESCE(boss,0) <> ?1`, owner
	}
	all, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT email FROM users WHERE `+where+` AND email LIKE '%' || ?2`, arg, zone)
	out := []string{}
	for _, a := range all {
		if _, d, _ := strings.Cut(a, "@"); (d == zone || strings.HasSuffix(d, "."+zone)) && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out, err
}

// mailMoves tells whether a change of a zone could lead letters to one of these domains somewhere else.
func mailMoves(zone string, domains []string, before, after []core.Record) bool {
	short := func(name string) string {
		name = strings.TrimSuffix(strings.ToLower(name), ".")
		if name == zone || name == "" {
			return "@"
		}
		return strings.TrimSuffix(name, "."+zone)
	}
	ways := map[string]bool{}
	for _, d := range domains { // without an MX record the letters go to the name itself
		ways[short(d)] = !slices.ContainsFunc(before, func(r core.Record) bool { return r.Type == "MX" && short(r.Name) == short(d) })
	}
	for _, r := range slices.Concat(before, after) {
		if r.Type == "MX" {
			ways[short(r.Value)] = true
		}
	}
	lead := func(all []core.Record) (out []string) {
		for _, r := range all {
			name := short(r.Name)
			switch r.Type {
			case "MX", "NS", "DS":
			case "A", "AAAA", "CNAME", "ALIAS":
				if !ways[name] && !strings.HasPrefix(name, "*") {
					continue
				}
			default:
				continue
			}
			out = append(out, r.Type+" "+name+" "+strings.TrimSuffix(strings.ToLower(r.Value), ".")+" "+strconv.Itoa(r.Prio))
		}
		slices.Sort(out)
		return out
	}
	return !slices.Equal(lead(before), lead(after))
}

// within are the folders of the websites somebody looks after. The server then keeps them inside those, whatever links
// are in there. nil means the whole home folder.
func (p *Panel) within(ctx context.Context, u *User) ([]string, error) {
	if u.only("") == "" {
		return nil, nil
	}
	sites, err := p.Sites(ctx, u, u.ID)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, s := range sites {
		if s.Dir != "" {
			out = append(out, "sites/"+s.Dir)
		}
	}
	if len(out) == 0 {
		return nil, core.Conflict(core.T("There is no website for you here yet.", "Burada sizin için henüz bir web sitesi yok."))
	}
	return out, nil
}

// fenced refuses paths outside of the folders somebody looks after before the server hears of them. The program there looks
// once more, and only it can see where links lead.
func fenced(op string, in files.In) error {
	if in.Within == nil {
		return nil
	}
	all := []string{in.Path}
	if op != "tree" {
		all = append(all, in.To)
	}
	if op != "restore" && op != "empty" { // these name things in the bin
		all = append(all, in.Paths...)
	}
	for _, f := range all {
		if f = path.Clean("/" + f)[1:]; f != "" && !slices.ContainsFunc(in.Within, func(d string) bool { return f == d || strings.HasPrefix(f, d+"/") }) {
			return core.Conflict(core.T("Choose files of your own websites.", "Kendi web sitelerinizin dosyalarını seçin."))
		}
	}
	return nil
}

// above tells whether a folder holds those of the websites.
func above(name string) bool {
	name = path.Clean("/" + name)[1:]
	return name == "" || name == "sites"
}

// listOwn answers for the folders above the sites: only what leads to the own ones is there.
func (p *Panel) listOwn(ctx context.Context, u, t *User, c *wire.Client, op string, in files.In, out any) error {
	within := in.Within
	in.Within = nil
	at := path.Clean("/" + in.Path)[1:]
	see := func(name string) bool {
		return at == "" && name == "sites" || at == "sites" && slices.Contains(within, "sites/"+name)
	}
	if op == "list" {
		list, ok := out.(*files.Folder)
		if !ok {
			return core.ErrNotFound
		}
		if err := c.Call(ctx, "files.list", fileCall{t.Account, in}, list, nil); err != nil {
			return err
		}
		list.Files = slices.DeleteFunc(list.Files, func(f files.File) bool { return !see(f.Name) })
		list.Can, list.More = false, false
		return nil
	}
	tree, ok := out.(*[]files.Branch)
	if !ok {
		return core.ErrNotFound
	}
	if to := path.Clean("/" + in.To)[1:]; !above(path.Join(at, to)) && !slices.ContainsFunc(within, func(d string) bool { return strings.HasPrefix(path.Join(at, to)+"/", d+"/") }) {
		in.To = ""
	}
	if err := c.Call(ctx, "files.tree", fileCall{t.Account, in}, tree, nil); err != nil {
		return err
	}
	var cut func(all []files.Branch) []files.Branch
	cut = func(all []files.Branch) []files.Branch {
		all = slices.DeleteFunc(all, func(b files.Branch) bool {
			return b.Path != "sites" && !slices.ContainsFunc(within, func(d string) bool { return b.Path == d || strings.HasPrefix(b.Path, d+"/") })
		})
		for i := range all {
			all[i].Under = cut(all[i].Under)
		}
		return all
	}
	*tree = cut(*tree)
	return nil
}

// apart keeps somebody who looks after single websites from taking a name that another website of the same account could
// be known by: one above or below its names.
func (p *Panel) apart(ctx context.Context, u *User, fresh []string) error {
	if u.only("") == "" || len(fresh) == 0 {
		return nil
	}
	all, err := store.Query(ctx, p.DB, func(scan func(...any) error) (x struct {
		site int64
		name string
	}, err error) {
		return x, scan(&x.site, &x.name)
	}, `SELECT s.id, n.name FROM names n JOIN sites s ON s.id = n.site WHERE s.user = ?1 UNION SELECT 0, name FROM zones WHERE user = ?1 UNION SELECT 0, name FROM mail_domains WHERE user = ?1`, u.ID)
	if err != nil {
		return err
	}
	mine := map[string]bool{}
	for _, x := range all {
		mine[strings.TrimPrefix(x.name, "*.")] = mine[strings.TrimPrefix(x.name, "*.")] || u.sees(x.site)
	}
	for _, f := range fresh {
		f = strings.TrimPrefix(f, "*.")
		for name, own := range mine {
			if !own && (f == name || strings.HasSuffix(f, "."+name) || strings.HasSuffix(name, "."+f)) {
				return core.Bad("domain", core.Tf("%s is not yours to use. Ask the owner of the account.", "%s adını kullanamazsınız. Hesabın sahibine sorun.", core.ShowDomain(f)))
			}
		}
	}
	return nil
}
