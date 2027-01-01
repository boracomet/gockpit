package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

const (
	Admin    = "admin"
	Reseller = "reseller"
	Customer = "customer"
)

// User is a person with an account: an administrator, a reseller or a customer. Somebody of a team is one too, see team.go.
type User struct {
	ID        int64       `json:"id"`
	Role      string      `json:"role"`
	Parent    int64       `json:"parent,omitempty"`
	Email     string      `json:"email"`
	Name      string      `json:"name"`
	Locale    string      `json:"locale"`
	Skin      string      `json:"skin"`
	Plan      int64       `json:"plan,omitempty"`
	Limits    core.Limits `json:"limits"`         // the package and Extra together
	Extra     core.Limits `json:"extra,omitzero"` // only this account, on top of its package
	Off       []string    `json:"off,omitempty"`  // parts of the panel their package leaves out, or that of their reseller
	Server    int64       `json:"server"`
	Account   string      `json:"account"`
	Suspended bool        `json:"suspended"`
	Over      bool        `json:"over,omitempty"` // the traffic of the month is used up, so the websites are paused
	Quiet     bool        `json:"quiet"`          // wants no letters about ordinary things
	TwoFactor bool        `json:"two_factor"`     // a password alone is not enough: one of the next two is there
	Phone     bool        `json:"authenticator"`  // codes of an authenticator app
	Passkeys  int         `json:"passkeys"`
	Note      string      `json:"note,omitempty"`
	Created   int64       `json:"created"`
	Shell     string      `json:"shell,omitempty"` // the command line of this one person: on, off, or as the package says

	Boss   int64  `json:"-"` // for somebody of a team: the owner of the account they work in
	Rights Rights `json:"-"` // and what they may do there
	Mate   *User  `json:"-"` // who of the team works in this account right now, see Acting

	By       *User  `json:"-"` // who looks at the panel as this person
	IP       string `json:"-"`
	Session  string `json:"-"`
	ReadOnly bool   `json:"-"`
	Root     bool   `json:"-"` // came over the socket that only root of the server can open
	Via      string `json:"-"` // the app password a program came with, empty for the person themself
	Scope    string `json:"-"` // what that app password is for: orders, or empty for everything
	Open     string `json:"-"` // a month in which the traffic does not count
	Here     bool   `json:"-"` // root on the server of the panel itself
	password string
	totp     string
	ready    bool
	boss     struct {
		role   string
		parent int64
	}
	packed bool // what the package says about the command line
}

// Staff tells whether somebody looks after others. Not everybody in the team of a reseller does.
func (u *User) Staff() bool { return u.May(PartCustomers) }

const userCols = `id, role, COALESCE(parent,0), email, name, locale, skin, COALESCE(plan,0), limits, extra, server, account, suspended, totp_on, note, created, password, totp, ready, quiet, over, open, (SELECT count(*) FROM passkeys k WHERE k.user = users.id),
	COALESCE((SELECT r.limits FROM users r WHERE r.id = users.parent AND r.role = 'reseller'), ''), COALESCE(boss,0), rights, COALESCE((SELECT b.role FROM users b WHERE b.id = users.boss), ''), COALESCE((SELECT b.parent FROM users b WHERE b.id = users.boss), 0), COALESCE((SELECT b.suspended FROM users b WHERE b.id = users.boss), 0), shell`

func scanUser(scan func(...any) error) (u User, err error) {
	var limits, extra, above, rights string
	var paused bool
	if err = scan(&u.ID, &u.Role, &u.Parent, &u.Email, &u.Name, &u.Locale, &u.Skin, &u.Plan, &limits, &extra, &u.Server, &u.Account, &u.Suspended, &u.Phone, &u.Note, &u.Created, &u.password, &u.totp, &u.ready, &u.Quiet, &u.Over, &u.Open, &u.Passkeys, &above, &u.Boss, &rights, &u.boss.role, &u.boss.parent, &paused, &u.Shell); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return u, err
	}
	u.TwoFactor = u.Phone || u.Passkeys > 0
	if u.Boss != 0 {
		u.Suspended = u.Suspended || paused // the team waits with the owner
		if err := json.Unmarshal([]byte(rights), &u.Rights); err != nil {
			return u, err
		}
	}
	if err := json.Unmarshal([]byte(extra), &u.Extra); err != nil {
		return u, err
	}
	if err := readLimits(limits, &u.Limits); err != nil {
		return u, err
	}
	if u.packed = u.Limits.Shell; u.Shell != "" {
		u.Limits.Shell = u.Shell == "on"
	}
	u.Off = u.Limits.Off
	if strings.Contains(above, `"off":[`) { // what a reseller does not have, their customers do not have either
		var r core.Limits
		if err := json.Unmarshal([]byte(above), &r); err != nil {
			return u, err
		}
		for _, k := range r.Off {
			if !slices.Contains(u.Off, k) {
				u.Off = append(slices.Clip(u.Off), k)
			}
		}
	}
	u.Limits = without(u.Limits, u.Off)
	return u, nil
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (p *Panel) user(ctx context.Context, q querier, id int64) (User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id).Scan)
}

// Person returns somebody u may manage, or u. Everybody else does not exist for them.
func (p *Panel) Person(ctx context.Context, u *User, id int64) (User, error) {
	if id == 0 || id == u.ID {
		return p.user(ctx, p.DB, u.ID)
	}
	t, err := p.user(ctx, p.DB, id)
	if err != nil {
		return t, err
	}
	if t.Boss == 0 && u.Staff() && (u.Role == Admin || t.Parent == u.ID) {
		return t, nil
	}
	return User{}, core.ErrNotFound
}

// People lists whom u manages. role "" means all.
func (p *Panel) People(ctx context.Context, u *User, role string) ([]User, error) {
	if !u.Staff() {
		return nil, core.ErrDenied
	}
	where, args := "parent = ?", []any{u.ID}
	if u.Role == Admin {
		where, args = "boss IS NULL", nil
	}
	if role != "" {
		where, args = where+" AND role = ?", append(args, role)
	}
	return store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE `+where+` ORDER BY role, name, email`, args...)
}

// NewPerson is what the form for a new account sends.
type NewPerson struct {
	Role     string `json:"role" form:"role"`
	Email    string `json:"email" form:"email"`
	Name     string `json:"name" form:"name"`
	Account  string `json:"account" form:"account"`
	Password string `json:"password" form:"password"`
	Plan     int64  `json:"plan" form:"plan"`
	Server   int64  `json:"server" form:"server"`
	Parent   int64  `json:"parent" form:"parent"`
	Locale   string `json:"locale" form:"locale"`
	Invite   bool   `json:"invite" form:"invite"` // they choose the password themselves, with a link from a letter
}

var unlimited = core.Limits{Domains: -1, Disk: -1, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1, Traffic: -1, Databases: -1, Mailboxes: -1, FTP: -1, Cron: -1, Backups: -1, Targets: -1, Customers: -1, Apps: true, Shell: true, Addresses: true}

func (p *Panel) checkPassword(password, email, name string) error {
	if v := auth.Judge(password, email, name); !v.OK {
		return core.Bad("password", v.Problems[0])
	}
	return nil
}

// AddPerson makes an account. u is nil only for the very first administrator.
func (p *Panel) AddPerson(ctx context.Context, u *User, in NewPerson) (n User, err error) {
	if in.Role == "" {
		in.Role = Customer
	}
	if u != nil && (!u.Staff() || (u.Role == Reseller || u.Mate != nil) && in.Role != Customer) || in.Role != Admin && in.Role != Reseller && in.Role != Customer {
		return n, core.ErrDenied
	}
	if in.Role == Admin {
		if err := byHand(u); err != nil {
			return n, err
		}
	}
	if in.Invite && !p.CanPost(ctx) {
		return n, errNoPost
	}
	if in.Email, err = core.Email("email", in.Email); err != nil {
		return n, err
	}
	if in.Name, err = core.Line("name", in.Name, 200); err != nil {
		return n, err
	}
	if in.Account == "" {
		in.Account = accountFrom(in.Name, in.Email)
		for i, taken := 2, 1; taken > 0; i++ { // the next free one
			try := in.Account
			if i > 2 {
				try += strconv.Itoa(i - 1)
			}
			if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM users WHERE account = ?1) + (SELECT count(*) FROM vaults WHERE account = ?1)`, try).Scan(&taken); err != nil {
				return n, err
			}
			if taken == 0 {
				in.Account = try
			}
		}
	}
	in.Account = strings.ToLower(strings.TrimSpace(in.Account))
	if err := core.AccountName(in.Account); err != nil {
		return n, core.Bad("account", core.AsError(err).Msg)
	}
	if reserved[in.Account] {
		return n, core.Bad("account", core.T("The server uses this name itself. Choose another one.", "Bu adı sunucunun kendisi kullanıyor. Başka bir ad seçin."))
	}
	if v, err := scanVault(p.DB.QueryRowContext(ctx, vaultCols+`account = ?`, in.Account).Scan); err == nil && v.User == 0 {
		return n, core.Bad("account", core.T("Backups of an earlier account with this name are still here. Bring it back, delete its backups, or choose another name.", "Bu adlı eski bir hesabın yedekleri hâlâ burada. Hesabı geri getirin, yedeklerini silin ya da başka bir ad seçin."))
	}
	if err := p.checkPassword(in.Password, in.Email, in.Name); err != nil {
		return n, err
	}
	hash, err := p.hasher.Hash(ctx, in.Password)
	if err != nil {
		return n, err
	}
	limits, plan := unlimited, any(nil)
	if in.Role == Reseller || in.Role == Customer {
		pl, err := p.Plan(ctx, u, in.Plan)
		if err != nil || pl.Role != in.Role {
			return n, core.Bad("plan", core.T("Choose a package.", "Bir paket seçin."))
		}
		limits, plan = pl.Limits, pl.ID
	}
	if in.Locale == "" && u != nil {
		in.Locale = u.Locale
	}
	if in.Locale != "tr" {
		in.Locale = "en"
	}
	var parent any
	if in.Server == 0 {
		in.Server = 1
	}
	if u != nil {
		parent = u.ID
		if u.Role == Reseller {
			in.Server = u.Server
		} else if in.Parent != 0 && in.Role == Customer {
			r, err := p.user(ctx, p.DB, in.Parent)
			if err != nil || r.Role == Customer {
				return n, core.ErrNotFound
			}
			parent = r.ID
			if r.Role == Reseller {
				in.Server = r.Server
			}
		}
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if id, ok := parent.(int64); ok && in.Role == Customer {
			if err := p.promise(ctx, tx, id, 0, limits); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(limits)
		if err != nil {
			return err
		}
		id, err := store.Next(ctx, p.DB, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO users (id, role, parent, email, name, password, changed, locale, plan, limits, server, account, created) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, in.Role, parent, in.Email, in.Name, hash, p.now(), in.Locale, plan, string(raw), in.Server, in.Account, p.now())
		if err != nil {
			switch {
			case strings.Contains(err.Error(), "users.email"):
				return core.Bad("email", core.T("Somebody already uses this address.", "Bu adresi zaten biri kullanıyor."))
			case strings.Contains(err.Error(), "users.account"):
				return core.Bad("account", core.T("This user name is taken.", "Bu kullanıcı adı alınmış."))
			case strings.Contains(err.Error(), "FOREIGN KEY"):
				return core.Bad("server", core.T("Choose a server.", "Bir sunucu seçin."))
			}
			return err
		}
		n, err = p.user(ctx, tx, id)
		return err
	})
	if err != nil || u == nil {
		return n, err
	}
	p.Audit(ctx, u, "person.add", in.Role+" "+in.Email)
	if in.Invite {
		err = p.invite(ctx, &n)
	}
	return n, err
}

var reserved = map[string]bool{"root": true, "admin": true, "www": true, "mail": true, "mysql": true, "postgres": true, "postfix": true, "dovecot": true, "nginx": true, "apache": true, "redis": true, "bind": true, "named": true,
	"ftp": true, "sshd": true, "nobody": true, "daemon": true, "sys": true, "games": true, "man": true, "news": true, "uucp": true, "proxy": true, "backup": true, "list": true, "irc": true, "gockpit": true, "vmail": true, "ubuntu": true, "debian": true, "test": true, "information": true, "performance": true}

func accountFrom(name, email string) string {
	local, _, _ := strings.Cut(email, "@")
	for _, s := range []string{local, name, "user"} {
		var b strings.Builder
		for _, r := range strings.NewReplacer("ı", "i", "ş", "s", "ğ", "g", "ü", "u", "ö", "o", "ç", "c").Replace(strings.ToLower(s)) {
			if r >= 'a' && r <= 'z' || b.Len() > 0 && r >= '0' && r <= '9' {
				b.WriteRune(r)
			}
		}
		if s = b.String(); len(s) >= 3 {
			s = s[:min(len(s), 11)]
			if reserved[s] {
				s += core.Secret(2)[:3]
			}
			return s
		}
	}
	return "user" + core.Secret(5)[:6]
}

// promise makes sure that a reseller does not hand out more than they have. except is a customer whose old share does
// not count because it is about to change.
func (p *Panel) promise(ctx context.Context, q querier, parent, except int64, add core.Limits) error {
	r, err := p.user(ctx, q, parent)
	if err != nil {
		return err
	}
	if r.Role != Reseller {
		return nil
	}
	add = without(add, slices.Concat(add.Off, r.Off))
	kids, err := store.Query(ctx, q, scanUser, `SELECT `+userCols+` FROM users WHERE parent = ? AND id <> ?`, parent, except)
	if err != nil {
		return err
	}
	if m := r.Limits.Customers; m >= 0 && except == 0 && len(kids)+1 > m {
		return core.Conflict(core.Tf("This reseller package allows %d customers, and all are taken.", "Bu bayi paketi %d müşteriye izin veriyor ve hepsi dolu.", m))
	}
	if add.Apps && !r.Limits.Apps || add.Shell && !r.Limits.Shell {
		return core.Conflict(core.T("This package gives something the reseller does not have.", "Bu paket, bayinin sahip olmadığı bir hak veriyor."))
	}
	if r.Limits.Oversell {
		return nil
	}
	for _, f := range Fields {
		if f.Key == "customers" || f.Key == "cpu" || f.Key == "procs" || f.Key == "backups" || f.Key == "cron" {
			continue
		}
		most := f.Of(r.Limits)
		if most < 0 {
			continue
		}
		if f.Key == "iops" || f.Key == "io" { // nobody uses all of it all the time, so these are not added up
			if n := f.Of(add); n < 0 || n > most {
				return core.Conflict(core.Text{EN: f.Title.EN + ": the reseller has " + f.Show(most, "en") + ", so a customer cannot get more.", TR: f.Title.TR + ": bayinin sınırı " + f.Show(most, "tr") + ", müşteriye bundan fazlası verilemez."})
			}
			continue
		}
		sum := f.Of(add)
		if sum < 0 {
			return core.Conflict(core.Text{EN: f.Title.EN + ": this package has no limit, but the reseller has one.", TR: f.Title.TR + ": bu pakette sınır yok ama bayinin sınırı var."})
		}
		for _, k := range kids {
			sum += max(f.Of(k.Limits), 0)
		}
		if sum > most {
			return core.Conflict(core.Text{EN: f.Title.EN + ": " + f.Show(sum, "en") + " would be given away, but the reseller only has " + f.Show(most, "en") + ".",
				TR: f.Title.TR + ": toplam " + f.Show(sum, "tr") + " verilmiş olur, ama bayinin hakkı " + f.Show(most, "tr") + "."})
		}
	}
	return nil
}

// ChangePerson is what the form on the page of a customer sends.
type ChangePerson struct {
	Email    string `json:"email" form:"email"`
	Name     string `json:"name" form:"name"`
	Plan     int64  `json:"plan" form:"plan"`
	Password string `json:"password" form:"password"`
	Note     string `json:"note" form:"note"`
}

func (p *Panel) EditPerson(ctx context.Context, u *User, id int64, in ChangePerson) error {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return err
	}
	if t.ID == u.ID || u.Mate != nil && t.Role != Customer {
		return core.ErrDenied // the own account has its own page
	}
	if u.Mate != nil && (!strings.EqualFold(strings.TrimSpace(in.Email), t.Email) || in.Password != "" || in.Plan != 0 && in.Plan != t.Plan) {
		return errTeam // how a customer signs in and what they get stays with the owner
	}
	if t.Role == Admin {
		if err := byHand(u); err != nil {
			return err
		}
	}
	if in.Email, err = core.Email("email", in.Email); err != nil {
		return err
	}
	if in.Name, err = core.Line("name", in.Name, 200); err != nil {
		return err
	}
	if len(in.Note) > 5000 {
		return core.Bad("note", core.T("This text is too long.", "Bu metin çok uzun."))
	}
	hash := ""
	if in.Password != "" {
		if err := p.checkPassword(in.Password, in.Email, in.Name); err != nil {
			return err
		}
		if hash, err = p.hasher.Hash(ctx, in.Password); err != nil {
			return err
		}
	}
	var plan *core.Limits
	if t.Role != Admin && in.Plan != 0 {
		pl, err := p.Plan(ctx, u, in.Plan)
		if err != nil || pl.Role != t.Role {
			return core.Bad("plan", core.T("Choose a package.", "Bir paket seçin."))
		}
		plan = &pl.Limits
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if plan != nil {
			now, err := p.user(ctx, tx, t.ID)
			if err != nil {
				return err
			}
			limits := with(*plan, now.Extra)
			if t.Role == Customer && in.Plan != t.Plan {
				if err := p.promise(ctx, tx, t.Parent, t.ID, limits); err != nil {
					return err
				}
			}
			raw, err := json.Marshal(limits)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET limits = ?, plan = ? WHERE id = ?`, string(raw), in.Plan, t.ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET email = ?, name = ?, note = ? WHERE id = ?`, in.Email, in.Name, in.Note, t.ID); err != nil {
			if strings.Contains(err.Error(), "users.email") {
				return core.Bad("email", core.T("Somebody already uses this address.", "Bu adresi zaten biri kullanıyor."))
			}
			return err
		}
		if hash != "" {
			return changePassword(ctx, tx, t.ID, hash, "", p.now())
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "person.edit", in.Email)
	return p.refit(ctx, u, &t)
}

// refit brings the server in line with new limits of somebody. t is how they were before.
func (p *Panel) refit(ctx context.Context, u, t *User) error {
	now, err := p.user(ctx, p.DB, t.ID)
	if err != nil {
		return err
	}
	p.CheckTerms(ctx)
	if err := p.applyAccount(ctx, t.ID, ""); err != nil {
		return err
	}
	if !slices.Equal(slices.Sorted(slices.Values(t.Off)), slices.Sorted(slices.Values(now.Off))) {
		if now.Role == Reseller { // it goes for all their customers
			_, err = p.Start(ctx, u, core.Tf("New limits for the customers of %s", "%s müşterileri için yeni sınırlar", now.Email), "/customers", func(ctx context.Context, log func(string)) error {
				return p.refitAll(ctx, []User{now}, log)
			})
		} else {
			err = p.pushFTP(ctx, now.Server)
		}
	}
	p.meter(ctx)
	return err
}

// refitAll does the same for many, and for the customers of resellers among them.
func (p *Panel) refitAll(ctx context.Context, people []User, log func(string)) error {
	var bad error
	servers := map[int64]bool{}
	for _, x := range people {
		all := []User{x}
		if x.Role == Reseller {
			kids, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE parent = ? ORDER BY id`, x.ID)
			bad = errors.Join(bad, err)
			all = append(all, kids...)
		}
		for _, k := range all {
			log(k.Email)
			bad = errors.Join(bad, p.applyAccount(ctx, k.ID, ""))
			servers[k.Server] = true
		}
	}
	for s := range servers {
		bad = errors.Join(bad, p.pushFTP(ctx, s))
	}
	p.meter(ctx)
	return bad
}

// SetShell switches the command line on or off for one person, whatever the package says.
func (p *Panel) SetShell(ctx context.Context, u *User, id int64, on bool) error {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return err
	}
	if t.ID == u.ID || t.Role == Admin {
		return core.ErrDenied
	}
	if u.Mate != nil {
		return errTeam
	}
	if on && slices.Contains(t.Off, PartSSH) {
		return core.Conflict(core.T("The package of this account leaves out SFTP and SSH, so there is no command line either.", "Bu hesabın paketinde SFTP ve SSH yok, bu yüzden komut satırı da açılamaz."))
	}
	if on && !u.Limits.Shell {
		return core.Conflict(core.T("Your own package has no command line, so you cannot give it to a customer.", "Kendi paketinizde komut satırı yok, bu yüzden müşteriye veremezsiniz."))
	}
	word := ""
	if on != t.packed {
		word = map[bool]string{true: "on", false: "off"}[on]
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE users SET shell = ? WHERE id = ?`, word, t.ID); err != nil {
		return err
	}
	p.Audit(ctx, u, map[bool]string{true: "person.shell_on", false: "person.shell_off"}[on], t.Email)
	p.CheckTerms(ctx)
	return p.applyAccount(ctx, t.ID, "")
}

// Suspend pauses somebody with all their sites, and a reseller with all their customers.
func (p *Panel) Suspend(ctx context.Context, u *User, id int64, on bool) (int64, error) {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if t.ID == u.ID || t.Role == Admin || u.Mate != nil && t.Role != Customer {
		return 0, core.ErrDenied
	}
	all := []User{t}
	if t.Role == Reseller {
		kids, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE parent = ?`, t.ID)
		if err != nil {
			return 0, err
		}
		all = append(all, kids...)
	} else if !on && t.Parent != 0 {
		if par, err := p.user(ctx, p.DB, t.Parent); err == nil && par.Suspended {
			return 0, core.Conflict(core.T("The reseller is paused. Resume the reseller first.", "Bayi duraklatılmış. Önce bayiyi devam ettirin."))
		}
	}
	for _, x := range all {
		if _, err := p.DB.ExecContext(ctx, `UPDATE users SET suspended = ? WHERE id = ?`, on, x.ID); err != nil {
			return 0, err
		}
		if on {
			if _, err := p.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user = ?1 OR user IN (SELECT id FROM users WHERE boss = ?1)`, x.ID); err != nil {
				return 0, err
			}
		}
	}
	p.CheckTerms(ctx)
	action, title := "person.resume", core.Tf("Resume %s", "%s devam ettiriliyor", t.Email)
	if on {
		action, title = "person.suspend", core.Tf("Pause %s", "%s duraklatılıyor", t.Email)
	}
	p.Audit(ctx, u, action, t.Email)
	return p.Start(ctx, u, title, personLink(t.ID), func(ctx context.Context, log func(string)) error {
		var bad error
		for _, x := range all {
			log(x.Email)
			bad = errors.Join(bad, p.applyAccount(ctx, x.ID, ""), p.applyAll(ctx, x.ID, log))
		}
		return bad
	})
}

// RemovePerson deletes somebody with everything they have. name has to be typed as a confirmation. Their backups stay
// unless backups is set, so that the account can come back.
func (p *Panel) RemovePerson(ctx context.Context, u *User, id int64, name string, backups bool) (int64, error) {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if t.ID == u.ID || u.Mate != nil && t.Role != Customer {
		return 0, core.ErrDenied
	}
	if t.Role == Admin {
		if err := byHand(u); err != nil {
			return 0, err
		}
	}
	if name != t.Account {
		return 0, core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", t.Account))
	}
	var kids int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE parent = ?`, t.ID).Scan(&kids); err != nil {
		return 0, err
	}
	if kids > 0 {
		return 0, core.Conflict(core.Tf("This reseller still has %d customers. Delete or move them first.", "Bu bayinin hâlâ %d müşterisi var. Önce onları silin ya da taşıyın.", kids))
	}
	// Asked twice, the same work answers twice.
	defer p.turn("leaving")()
	if task, ok := p.leaving.Load(t.ID); ok {
		return task.(int64), nil
	}
	p.Audit(ctx, u, "person.remove", t.Email)
	set := make(chan struct{})
	defer close(set)
	task, err := p.Start(ctx, u, core.Tf("Delete %s", "%s siliniyor", t.Email), "/customers", func(ctx context.Context, log func(string)) error {
		<-set
		defer p.leaving.Delete(t.ID)
		defer p.CheckTerms(ctx)
		c, err := p.Engine(ctx, t.Server)
		if err != nil {
			return err
		}
		if m, err := p.moveOf(ctx, t.ID); err == nil {
			if m.State == "going" || m.State == "away" {
				return core.Conflict(core.T("This account is moving right now.", "Bu hesap şu anda taşınıyor."))
			}
			if err := p.setMove(ctx, &m, "clearing"); err != nil {
				return err
			}
			for _, server := range []int64{m.Source, m.Target} { // the copy that is not used
				if server != t.Server {
					if err := p.dropCopy(ctx, server, &t, &m.rest, log); err != nil {
						return err
					}
				}
			}
		}
		if t.Role == Reseller {
			all, err := p.Addresses(ctx, &t)
			if err != nil {
				return err
			}
			for _, a := range all {
				log(a.Title())
				if err := p.dropAddress(ctx, a); err != nil {
					return err
				}
			}
		}
		defer p.lock(t.Server)()
		dbs, err := p.databases(ctx, "user = ?", t.ID)
		if err != nil {
			return err
		}
		for _, d := range dbs {
			log(d.Name)
			if err := c.Call(ctx, "db.drop", d.wire(t.Account), nil, log); err != nil {
				return err
			}
		}
		p.leaveAll(ctx, t.ID)
		if t.ready {
			if err := c.Call(ctx, "account.remove", map[string]string{"name": t.Account}, nil, log); err != nil && core.AsError(err).Code != "not_found" {
				return err
			}
		}
		if err := p.dropPosts(ctx, &t, log); err != nil {
			return err
		}
		names, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT name FROM mail_domains WHERE user = ?`, t.ID)
		if err != nil {
			return err
		}
		if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key IN (SELECT 'registry:' || id FROM sites WHERE user = ?)`, t.ID); err != nil {
				return err
			}
			for _, table := range []string{"databases", "jobs", "mailboxes", "mail_aliases", "mail_domains", "zones", "ftp", "sites"} {
				if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user = ?`, t.ID); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, templateKey(t.ID)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE vaults SET gone = ? WHERE user = ?`, p.now(), t.ID); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, t.ID)
			return err
		}); err != nil {
			return err
		}
		err = p.pushMail(ctx, t.Server)
		if err == nil {
			err = p.clearMail(ctx, t.Server, nil, names)
		}
		err = errors.Join(err, p.pushDNS(ctx, t.Server), p.pushFTP(ctx, t.Server))
		if v, e := scanVault(p.DB.QueryRowContext(ctx, vaultCols+`account = ? AND user IS NULL`, t.Account).Scan); e == nil {
			var snaps int
			_ = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM snaps WHERE vault = ?`, v.ID).Scan(&snaps)
			if backups || snaps == 0 {
				err = errors.Join(err, p.eraseVault(ctx, u, &v, log))
			}
		}
		return err
	})
	if err == nil {
		p.leaving.Store(t.ID, task)
	}
	return task, err
}

// applyAccount tells the server about somebody's limits. It does nothing until they have their first site.
func (p *Panel) applyAccount(ctx context.Context, id int64, password string) error {
	defer p.inTurn(id)()
	t, err := p.user(ctx, p.DB, id)
	if err != nil {
		return err
	}
	if !t.ready && password == "" {
		return nil
	}
	return p.putAccount(ctx, &t, password)
}

func (p *Panel) putAccount(ctx context.Context, t *User, password string) error {
	done, err := p.writing(ctx, t.ID)
	if err != nil {
		if password == "" {
			return notNow(err) // the new server gets it at the end of the move
		}
		return err // a password is not kept here, so it would be lost
	}
	defer done()
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return err
	}
	a, err := p.account(ctx, t)
	if err != nil {
		return err
	}
	if a.Password = password; slices.Contains(t.Off, PartSSH) {
		a.Password = core.Secret(24) // nobody knows it, so the old one opens nothing any more
	}
	if err := c.Call(ctx, "account.apply", a, nil, nil); err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE users SET ready = 1 WHERE id = ?`, t.ID)
	return err
}

// account is what a server has to know about somebody.
func (p *Panel) account(ctx context.Context, t *User) (core.Account, error) {
	keys, err := p.Keys(ctx, t)
	if err != nil {
		return core.Account{}, err
	}
	a := core.Account{Name: t.Account, Disk: t.Limits.Disk, RAM: t.Limits.RAM, CPU: t.Limits.CPU, Procs: t.Limits.Procs, IOPS: t.Limits.IOPS, IO: t.Limits.IO, Shell: t.Limits.Shell && t.Role != Admin, Suspended: t.Suspended}
	if !slices.Contains(t.Off, PartSSH) {
		for _, k := range keys {
			a.Keys = append(a.Keys, k.Key)
		}
	}
	return a, nil
}

// Keys for SSH and SFTP

type Key struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

func (p *Panel) Keys(ctx context.Context, u *User) ([]Key, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (k Key, err error) { return k, scan(&k.ID, &k.Name, &k.Key) }, `SELECT id, name, key FROM keys WHERE user = ? ORDER BY id`, u.ID)
}

func (p *Panel) AddKey(ctx context.Context, u *User, name, key string) error {
	key, err := core.SSHKey(key)
	if err != nil {
		return err
	}
	if name, err = core.Line("name", name, 100); err != nil {
		return err
	}
	if name == "" {
		f := strings.Fields(key)
		name = f[len(f)-1][:min(len(f[len(f)-1]), 40)]
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO keys (user, name, key) VALUES (?,?,?)`, u.ID, name, key); err != nil {
		return err
	}
	p.Audit(ctx, u, "key.add", name)
	return p.applyAccount(ctx, u.ID, "")
}

func (p *Panel) RemoveKey(ctx context.Context, u *User, id int64) error {
	var name string
	if err := p.DB.QueryRowContext(ctx, `SELECT name FROM keys WHERE id = ? AND user = ?`, id, u.ID).Scan(&name); err != nil {
		return core.ErrNotFound
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM keys WHERE id = ? AND user = ?`, id, u.ID); err != nil {
		return err
	}
	p.Audit(ctx, u, "key.remove", name)
	return p.applyAccount(ctx, u.ID, "")
}

// SystemPassword sets the password for SFTP and SSH, which is not the one of the panel.
func (p *Panel) SystemPassword(ctx context.Context, u *User, password string) error {
	if err := p.checkPassword(password, u.Email, u.Account); err != nil {
		return err
	}
	p.Audit(ctx, u, "access.password", "")
	return p.applyAccount(ctx, u.ID, password)
}
