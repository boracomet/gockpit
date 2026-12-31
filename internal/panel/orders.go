package panel

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// A shop sells hosting and says what was ordered. The number of the order is the only thing it has to remember: asked
// twice, the panel answers twice about the same account and makes nothing a second time.

// NewOrder is what a shop sends.
type NewOrder struct {
	Number   string `json:"order"`
	Shop     string `json:"shop"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	Package  string `json:"package"` // its name or its number
	Short    string `json:"short"`   // wish for the short name; the next free one is taken
	Password string `json:"password"`
	Locale   string `json:"locale"`
	Server   string `json:"server"` // its name, only for administrators
	Domain   string `json:"domain"` // a website is made with it
	WWW      bool   `json:"www"`
	Kind     string `json:"kind"`
	App      string `json:"app"` // and a program of the shop of the panel in it
	Title    string `json:"title"`
	Invite   bool   `json:"invite"` // the panel writes the letter itself, with a link for the password
}

// Order is one line of the list.
type Order struct {
	Number   string     `json:"order"`
	Shop     string     `json:"shop"`
	State    string     `json:"state"` // working, ready, failed, paused or gone
	Error    *core.Text `json:"error,omitempty"`
	User     int64      `json:"account_id,omitempty"`
	Email    string     `json:"email,omitempty"`
	Name     string     `json:"name,omitempty"`
	Account  string     `json:"short,omitempty"`
	Package  string     `json:"package,omitempty"`
	Domain   string     `json:"domain,omitempty"`
	App      string     `json:"app,omitempty"`
	Disk     int64      `json:"disk"` // MB in use
	DiskMost int        `json:"disk_limit"`
	Traffic  int64      `json:"traffic"` // MB this month
	Most     int        `json:"traffic_limit"`
	Created  int64      `json:"created"`
	id, site int64
	paper    string
	busy     bool // its website is being made, paused or not
}

// Delivery is everything a customer has to know.
type Delivery struct {
	Order
	Panel       string   `json:"panel"`
	Login       string   `json:"login"`
	Password    string   `json:"password,omitempty"` // for a day, and only as long as it is still the right one
	Site        string   `json:"site,omitempty"`
	AppTitle    string   `json:"app_title,omitempty"`
	AppUser     string   `json:"app_login,omitempty"`
	AppPassword string   `json:"app_password,omitempty"`
	AppEnter    bool     `json:"app_enter"` // order_link can open it
	NameServers []string `json:"nameservers"`
	Addresses   []string `json:"addresses"` // where A and AAAA records lead
	Letter      Paper    `json:"letter"`
}

// Paper is the letter for the customer, for shops that send their own.
type Paper struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

type orderPaper struct {
	Password string `json:"password"`
	Mark     string `json:"mark"`
	User     string `json:"user"`
	App      string `json:"app"`
}

const (
	// ScopeOrders is an app password for a shop: orders and nothing else.
	ScopeOrders = "orders"
	paperLife   = 24 * 3600
)

var (
	reOrder  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	errOrder = core.Bad("order", core.T("An order number has letters, numbers and . _ : - and at least one number, 64 signs at most.", "Sipariş numarası harf, rakam ve . _ : - içerir; en az bir rakam olmalı, en çok 64 karakter."))
	errGone  = core.Conflict(core.T("The account of this order was deleted.", "Bu siparişin hesabı silinmiş."))
	errBusy  = core.Conflict(core.T("This order is still being set up.", "Bu sipariş hâlâ kuruluyor."))
)

func orderNumber(s string) (string, error) {
	if s = strings.TrimSpace(s); !reOrder.MatchString(s) || !strings.ContainsAny(s, "0123456789") {
		return "", errOrder
	}
	return s, nil
}

// seller is whose order book it is: that of a reseller, or the one all administrators share.
func seller(u *User) (int64, error) {
	switch {
	case !u.Staff():
		return 0, core.ErrDenied
	case u.Role == Reseller:
		return u.ID, nil
	}
	return 0, nil
}

func (p *Panel) sellerTurn(owner int64) func() { return p.turn("orders:" + itoa(owner)) }

const orderCols = `SELECT o.id, o.number, o.shop, o.site, o.app, o.paper, o.created, coalesce(o.user, 0), coalesce(u.email, ''), coalesce(u.name, ''), coalesce(u.account, ''), coalesce(u.suspended, 0), coalesce(u.limits, ''),
	coalesce((SELECT name FROM plans WHERE id = u.plan), ''), coalesce((SELECT domain FROM sites WHERE id = o.site), ''), coalesce(t.state, ''), coalesce(t.error, ''),
	coalesce((SELECT sum(disk) FROM usage WHERE user = o.user), 0), coalesce((SELECT sum(bytes) FROM traffic WHERE user = o.user AND day >= ?), 0)
	FROM orders o LEFT JOIN users u ON u.id = o.user LEFT JOIN tasks t ON t.id = o.task WHERE coalesce(o.owner, 0) = ?`

func scanOrder(scan func(...any) error) (o Order, err error) {
	var paused bool
	var limits, state, bad string
	if err = scan(&o.id, &o.Number, &o.Shop, &o.site, &o.App, &o.paper, &o.Created, &o.User, &o.Email, &o.Name, &o.Account, &paused, &limits, &o.Package, &o.Domain, &state, &bad, &o.Disk, &o.Traffic); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return o, err
	}
	o.Disk, o.Traffic = o.Disk>>20, o.Traffic>>20
	if o.Domain != "" {
		o.Domain = core.ShowDomain(o.Domain)
	}
	var l core.Limits
	if limits != "" {
		if err := json.Unmarshal([]byte(limits), &l); err != nil {
			return o, err
		}
	}
	o.DiskMost, o.Most, o.busy = l.Disk, l.Traffic, state == "running"
	switch {
	case o.User == 0:
		o.State = "gone"
	case paused:
		o.State = "paused"
	case state == "running":
		o.State = "working"
	case state == "failed":
		o.State, o.Error = "failed", new(core.Text)
		if json.Unmarshal([]byte(bad), o.Error) != nil {
			o.Error = &core.ErrServer.Msg
		}
	default:
		o.State = "ready"
	}
	return o, nil
}

// Orders are those of u's shop, the newest first.
func (p *Panel) Orders(ctx context.Context, u *User) ([]Order, error) {
	owner, err := seller(u)
	if err != nil {
		return nil, err
	}
	p.burnPapers(ctx)
	return store.Query(ctx, p.DB, scanOrder, orderCols+` ORDER BY o.id DESC`, p.month()+"-01", owner)
}

func (p *Panel) orderOf(ctx context.Context, u *User, number string) (o Order, err error) {
	owner, err := seller(u)
	if err != nil {
		return o, err
	}
	if number, err = orderNumber(number); err != nil {
		return o, err
	}
	return scanOrder(p.DB.QueryRowContext(ctx, orderCols+` AND o.number = ?`, p.month()+"-01", owner, number).Scan)
}

// live is an order whose account is there.
func (p *Panel) live(ctx context.Context, u *User, number string) (Order, error) {
	o, err := p.orderOf(ctx, u, number)
	if err == nil && o.User == 0 {
		err = errGone
	}
	return o, err
}

// burnPapers forgets the passwords of orders that are older than a day.
func (p *Panel) burnPapers(ctx context.Context) {
	if _, err := p.DB.ExecContext(ctx, `UPDATE orders SET paper = '' WHERE paper <> '' AND created < ?`, p.now()-paperLife); err != nil {
		slog.Error("passwords of orders not forgotten", "err", err)
	}
}

// Delivery says how things stand with an order and what its customer has to know.
func (p *Panel) Delivery(ctx context.Context, u *User, number string) (d Delivery, err error) {
	p.burnPapers(ctx)
	o, err := p.orderOf(ctx, u, number)
	if err != nil {
		return d, err
	}
	d = Delivery{Order: o, NameServers: p.NameServers(ctx), Addresses: []string{}}
	if d.NameServers == nil {
		d.NameServers = []string{}
	}
	if o.User == 0 {
		return d, nil
	}
	t, err := p.Person(ctx, u, o.User)
	if err != nil {
		return d, err
	}
	home, _ := p.leadTo(ctx, t.ID)
	d.Panel, d.Login = p.Scheme+"://"+home, t.Email
	if ips, err := p.reachable(ctx, t.Server); err == nil {
		d.Addresses = ips
	}
	var secret orderPaper
	if o.paper != "" {
		raw, err := p.Box.Open("order", o.paper)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &secret)
		}
		if err != nil {
			return d, err
		}
	}
	if secret.Mark == passwordMark(&t) {
		d.Password = secret.Password
	}
	if o.Domain != "" && !strings.HasSuffix(o.Domain, core.NoName) {
		d.Site = "https://" + o.Domain
	}
	if a, ok := AppByName(o.App); ok {
		d.AppTitle, d.AppUser, d.AppPassword = a.Title, secret.User, secret.App
		if i, err := p.orderApp(ctx, u, &o); err == nil {
			d.AppEnter, d.AppUser = a.Enter && i.State == "ready", cmp.Or(i.Admin, d.AppUser)
		}
	}
	d.Letter = p.orderLetter(&d, &t)
	return d, nil
}

func (p *Panel) orderApp(ctx context.Context, u *User, o *Order) (i Installed, err error) {
	if o.site == 0 || o.App == "" {
		return i, core.ErrNotFound
	}
	all, err := p.Apps(ctx, u, o.site)
	if err != nil {
		return i, err
	}
	for _, i := range all {
		if i.App == o.App && i.Path == "" {
			return i, nil
		}
	}
	return i, core.ErrNotFound
}

func (p *Panel) orderLetter(d *Delivery, t *User) Paper {
	say := func(en, tr string, args ...any) string { return core.Tf(en, tr, args...).In(t.Locale) }
	b := []string{}
	add := func(s string) { b = append(b, s) }
	if t.Name != "" {
		add(say("Hello %s,", "Merhaba %s,", t.Name) + "\n")
	}
	add(say("your hosting is ready.", "barındırma hesabınız hazır.") + "\n")
	add(say("Panel: %s", "Panel: %s", d.Panel))
	add(say("E-mail: %s", "E-posta: %s", d.Login))
	if d.Password != "" {
		add(say("Password: %s", "Parola: %s", d.Password))
	}
	if d.Site != "" {
		add("\n" + say("Website: %s", "Web sitesi: %s", d.Site))
	}
	if d.AppTitle != "" && d.AppUser != "" {
		add(say("%s, user name: %s", "%s, kullanıcı adı: %s", d.AppTitle, d.AppUser))
		if d.AppPassword != "" {
			add(say("%s, password: %s", "%s, parola: %s", d.AppTitle, d.AppPassword))
		}
	}
	if d.Site != "" && len(d.NameServers) > 0 {
		add("\n" + say("Enter these name servers where you bought the domain: %s", "Alan adını aldığınız yerde şu ad sunucularını yazın: %s", strings.Join(d.NameServers, ", ")))
	}
	if d.Site != "" && len(d.Addresses) > 0 {
		if len(d.NameServers) > 0 {
			add(say("If you keep your own name servers, point the domain to: %s", "Kendi ad sunucularınızda kalacaksanız alan adını şuraya yönlendirin: %s", strings.Join(d.Addresses, ", ")))
		} else {
			add("\n" + say("Point the domain to: %s", "Alan adını şuraya yönlendirin: %s", strings.Join(d.Addresses, ", ")))
		}
	}
	if d.Password != "" {
		add("\n" + say("Please change the password after you signed in.", "Girişten sonra lütfen parolayı değiştirin."))
	}
	return Paper{Subject: say("Your hosting is ready", "Barındırma hesabınız hazır"), Text: strings.Join(b, "\n") + "\n"}
}

// Order makes what was ordered. For a number that is there already it only makes what is still missing.
func (p *Panel) Order(ctx context.Context, u *User, in NewOrder) (d Delivery, err error) {
	owner, err := seller(u)
	if err != nil {
		return d, err
	}
	if in.Number, err = orderNumber(in.Number); err != nil {
		return d, err
	}
	if in.Shop, err = core.Line("shop", cmp.Or(in.Shop, u.Via), 100); err != nil {
		return d, err
	}
	defer p.sellerTurn(owner)()
	o, err := p.orderOf(ctx, u, in.Number)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return d, err
	}
	if o.busy {
		return p.Delivery(ctx, u, in.Number)
	}
	if _, ok := p.leaving.Load(o.User); ok {
		return d, core.Conflict(core.T("The account of this order is being deleted. Try again in a minute.", "Bu siparişin hesabı siliniyor. Bir dakika sonra yeniden deneyin."))
	}
	if in.App != "" {
		if _, ok := AppByName(in.App); !ok {
			return d, core.Bad("app", core.T("There is no such program.", "Böyle bir program yok."))
		}
	}
	if in.Domain = strings.TrimSpace(in.Domain); in.Domain != "" {
		if in.Domain, err = core.Domain("domain", in.Domain); err != nil {
			return d, err
		}
	}
	if o.User == 0 {
		if o, err = p.orderAccount(ctx, u, owner, &in); err != nil {
			return d, err
		}
	}
	if (in.Domain != "" || in.App != "") && (o.site == 0 || o.State == "failed") {
		if err := p.orderSite(ctx, u, &o, &in); err != nil {
			return d, err
		}
	}
	return p.Delivery(ctx, u, in.Number)
}

func (p *Panel) orderAccount(ctx context.Context, u *User, owner int64, in *NewOrder) (o Order, err error) {
	plans, err := p.Plans(ctx, u)
	if err != nil {
		return o, err
	}
	var plan *Plan
	for i, x := range plans {
		if x.Role != Admin && (strings.EqualFold(x.Name, strings.TrimSpace(in.Package)) || itoa(x.ID) == in.Package) {
			plan = &plans[i]
			break
		}
	}
	if plan == nil {
		return o, core.Bad("package", core.T("There is no package with this name.", "Bu adda bir paket yok."))
	}
	n := NewPerson{Role: plan.Role, Email: in.Email, Name: in.Name, Plan: plan.ID, Password: in.Password, Locale: in.Locale, Invite: in.Invite}
	if n.Email, err = core.Email("email", n.Email); err != nil {
		return o, err
	}
	if n.Password == "" {
		n.Password = core.Password()
	}
	if in.Server != "" && u.Role == Admin {
		all, err := p.Servers(ctx)
		if err != nil {
			return o, err
		}
		for _, x := range all {
			if strings.EqualFold(x.Name, in.Server) || itoa(x.ID) == in.Server {
				n.Server = x.ID
			}
		}
		if n.Server == 0 {
			return o, core.Bad("server", core.T("There is no server with this name.", "Bu adda bir sunucu yok."))
		}
	}
	label, _, _ := strings.Cut(strings.TrimPrefix(in.Domain, "www."), ".")
	local, host, _ := strings.Cut(n.Email, "@")
	if n.Account, err = p.freeAccount(ctx, accountFrom("", cmp.Or(in.Short, label, local)+"@x")); err != nil {
		return o, err
	}
	var taken int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE email = ?`, n.Email).Scan(&taken); err != nil {
		return o, err
	}
	if taken > 0 { // one more order of the same person: its own account, and letters still arrive
		n.Email = local + "+" + n.Account + "@" + host
	}
	made, err := p.AddPerson(ctx, u, n)
	if made.ID == 0 {
		return o, err
	}
	bad := err // the letter of the panel did not go out, the account is there
	secret := orderPaper{Password: n.Password, Mark: passwordMark(&made)}
	if in.Invite {
		secret = orderPaper{}
	}
	sealed, err := p.sealPaper(secret)
	if err != nil {
		return o, err
	}
	var by any
	if owner != 0 {
		by = owner
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM orders WHERE coalesce(owner, 0) = ? AND number = ? AND user IS NULL`, owner, in.Number); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO orders (owner, number, shop, user, app, paper, created) VALUES (?,?,?,?,?,?,?)`, by, in.Number, in.Shop, made.ID, in.App, sealed, p.now())
		return err
	})
	if err != nil {
		return o, err
	}
	p.Audit(ctx, u, "order.add", in.Number+" "+made.Email)
	if bad != nil {
		return o, bad
	}
	return p.orderOf(ctx, u, in.Number)
}

func (p *Panel) sealPaper(x orderPaper) (string, error) {
	raw, err := json.Marshal(x)
	if err != nil {
		return "", err
	}
	return p.Box.Seal("order", string(raw)), nil
}

// freeAccount is this short name, or the next one with a number that nobody has.
func (p *Panel) freeAccount(ctx context.Context, name string) (string, error) {
	for i := 1; ; i++ {
		try := name
		if i > 1 {
			end := itoa(int64(i))
			try = name[:min(len(name), 16-len(end))] + end
		}
		if core.AccountName(try) != nil || reserved[try] {
			if i > 99 {
				return "", core.Bad("short", core.T("Choose another short name.", "Başka bir kısa ad seçin."))
			}
			continue
		}
		var taken int
		if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM users WHERE account = ?1) + (SELECT count(*) FROM vaults WHERE account = ?1)`, try).Scan(&taken); err != nil || taken == 0 {
			return try, err
		}
	}
}

// orderSite starts the website of an order, and the program in it.
func (p *Panel) orderSite(ctx context.Context, u *User, o *Order, in *NewOrder) error {
	t, err := p.Person(ctx, u, o.User)
	if err != nil {
		return err
	}
	if t.Role != Customer {
		return core.Bad("domain", core.T("Only the package of a customer can come with a website.", "Yalnızca müşteri paketi bir siteyle gelebilir."))
	}
	if o.site != 0 && o.Domain != "" { // the website is there, its program is not
		if in.App == "" {
			_, err := p.DB.ExecContext(ctx, `UPDATE orders SET task = 0 WHERE id = ?`, o.id)
			return err
		}
		if _, err := p.orderApp(ctx, u, o); err == nil {
			_, err := p.DB.ExecContext(ctx, `UPDATE orders SET task = 0 WHERE id = ?`, o.id)
			return err
		}
		m, err := p.AddApp(ctx, u, NewApp{App: in.App, Site: o.site, Title: in.Title, Email: t.Email, Language: t.Locale, after: func(ctx context.Context, err error) { p.tellSeller(ctx, u, o.Number, o.Domain, err) }})
		if err != nil {
			return err
		}
		return p.keepOrder(ctx, o, in.App, m.Site, m.Task, m.Admin, m.Password)
	}
	made, work, err := p.newSite(ctx, u, NewSite{User: t.ID, Domain: in.Domain, WWW: in.WWW, Kind: core.Kind(cmp.Or(in.Kind, string(core.KindPHP))), App: in.App, Title: in.Title, Email: t.Email})
	if err != nil {
		return err
	}
	number := o.Number
	made.Task, err = p.Start(ctx, u, core.Tf("Order %s: %s", "Sipariş %s: %s", number, made.name), "/orders/"+number, func(ctx context.Context, log func(string)) error {
		err := work(ctx, log)
		p.tellSeller(ctx, u, number, made.name, err)
		return err
	})
	if err != nil {
		return err
	}
	return p.keepOrder(ctx, o, in.App, made.ID, made.Task, made.Admin, made.Password)
}

func (p *Panel) keepOrder(ctx context.Context, o *Order, app string, site, task int64, user, password string) error {
	var secret orderPaper
	if raw, err := p.Box.Open("order", o.paper); err == nil && o.paper != "" {
		_ = json.Unmarshal([]byte(raw), &secret)
	}
	secret.User, secret.App = user, password
	sealed, err := p.sealPaper(secret)
	if err != nil {
		return err
	}
	_, err = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE orders SET app = ?, site = ?, task = ?, paper = ?, created = CASE WHEN paper = '' THEN ? ELSE created END WHERE id = ?`, app, site, task, sealed, p.now(), o.id)
	return err
}

// tellSeller sends the news of an order to the places the seller chose, such as an address of their shop.
func (p *Panel) tellSeller(ctx context.Context, u *User, number, site string, bad error) {
	r := report{topic: "order", state: "ready", order: number, sites: []string{site}, Letter: Letter{Mark: fmt.Sprintf("order:%s:%d", number, p.now()), Path: "/orders/" + number, Button: core.T("Look at the order", "Siparişe bak"),
		Subject: core.Tf("Order %s is ready", "%s numaralı sipariş hazır", number), Lines: []core.Text{core.Tf("%s is set up.", "%s kuruldu.", site)}}}
	if bad != nil {
		r.state, r.Subject, r.Lines = "failed", core.Tf("Order %s could not be set up", "%s numaralı sipariş kurulamadı", number), []core.Text{core.AsError(bad).Msg}
	}
	if u.Role == Admin {
		p.aboutServer(ctx, r)
	} else if own, err := p.user(ctx, p.DB, u.ID); err == nil {
		p.give(ctx, &own, true, r)
	}
}

// AdoptOrder gives an account that is there already the number of an order, so that a shop can go on with it.
func (p *Panel) AdoptOrder(ctx context.Context, u *User, number string, user int64) error {
	owner, err := seller(u)
	if err != nil {
		return err
	}
	if u.Scope != "" { // it would get hold of accounts it never sold
		return core.ErrDenied
	}
	if number, err = orderNumber(number); err != nil {
		return err
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return err
	}
	if t.ID == u.ID || t.Role == Admin || t.Boss != 0 {
		return core.ErrDenied
	}
	var by any
	if owner != 0 {
		by = owner
	}
	defer p.sellerTurn(owner)()
	res, err := p.DB.ExecContext(ctx, `INSERT INTO orders (owner, number, shop, user, created) SELECT ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM orders WHERE user = ? OR coalesce(owner, 0) = ? AND number = ?)`, by, number, u.Via, t.ID, p.now(), t.ID, owner, number)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.Conflict(core.T("This number or this account belongs to an order already.", "Bu numara ya da bu hesap zaten bir siparişe ait."))
	}
	p.Audit(ctx, u, "order.adopt", number+" "+t.Email)
	return nil
}

// ChangeOrder is what a shop changes later. What stays empty stays as it is.
type ChangeOrder struct {
	Package  string `json:"package"`
	Password string `json:"password"`
	Email    string `json:"email"`
	Name     string `json:"name"`
}

func (p *Panel) EditOrder(ctx context.Context, u *User, number string, in ChangeOrder) error {
	o, err := p.live(ctx, u, number)
	if err != nil {
		return err
	}
	t, err := p.Person(ctx, u, o.User)
	if err != nil {
		return err
	}
	c := ChangePerson{Email: cmp.Or(in.Email, t.Email), Name: cmp.Or(in.Name, t.Name), Note: t.Note, Password: in.Password}
	if in.Package != "" {
		plans, err := p.Plans(ctx, u)
		if err != nil {
			return err
		}
		for _, x := range plans {
			if x.Role == t.Role && (strings.EqualFold(x.Name, strings.TrimSpace(in.Package)) || itoa(x.ID) == in.Package) {
				c.Plan = x.ID
				break
			}
		}
		if c.Plan == 0 {
			return core.Bad("package", core.T("There is no package with this name.", "Bu adda bir paket yok."))
		}
	}
	return p.EditPerson(ctx, u, t.ID, c)
}

// ExtraOrder gives the account of an order more than its package has.
func (p *Panel) ExtraOrder(ctx context.Context, u *User, number string, change func(*core.Limits) error) error {
	o, err := p.live(ctx, u, number)
	if err != nil {
		return err
	}
	t, err := p.Person(ctx, u, o.User)
	if err != nil {
		return err
	}
	x := t.Extra
	if err := change(&x); err != nil {
		return err
	}
	return p.SetExtra(ctx, u, t.ID, x)
}

func (p *Panel) PauseOrder(ctx context.Context, u *User, number string, on bool) (int64, error) {
	o, err := p.live(ctx, u, number)
	if err != nil {
		return 0, err
	}
	if t, err := p.Person(ctx, u, o.User); err != nil || t.Suspended == on {
		return 0, err // shops say it more than once
	}
	return p.Suspend(ctx, u, o.User, on)
}

// RemoveOrder deletes the account of an order. Its backups stay. confirm is the number once more.
func (p *Panel) RemoveOrder(ctx context.Context, u *User, number, confirm string) (int64, error) {
	o, err := p.orderOf(ctx, u, number)
	if err != nil || o.User == 0 {
		return 0, err
	}
	if confirm != o.Number {
		return 0, core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", o.Number))
	}
	if o.busy {
		return 0, errBusy
	}
	p.Audit(ctx, u, "order.remove", o.Number+" "+o.Email)
	return p.RemovePerson(ctx, u, o.User, o.Account, false)
}

// Doors are the pages a link of an order can lead to.
var Doors = map[string]string{"": "/", "panel": "/", "sites": "/sites", "files": "/files", "databases": "/databases", "mail": "/mail", "dns": "/dns", "backups": "/backups", "apps": "/apps/mine", "usage": "/account/usage"}

// OrderLink opens the account of an order once: a page of the panel, or with "app" the administration of its program.
func (p *Panel) OrderLink(ctx context.Context, u *User, number, open string) (string, error) {
	o, err := p.live(ctx, u, number)
	if err != nil {
		return "", err
	}
	if open == "app" {
		i, err := p.orderApp(ctx, u, &o)
		if err != nil {
			return "", err
		}
		return p.AppLogin(ctx, u, i.ID)
	}
	next, ok := Doors[open]
	if !ok {
		return "", core.Bad("open", core.T("A link cannot lead to this page.", "Bağlantı bu sayfaya götüremez."))
	}
	return p.signInLink(ctx, u, o.User, next)
}

// AddShop makes the app password for a shop. It opens the orders and nothing else.
func (p *Panel) AddShop(ctx context.Context, u *User, name string) (string, error) {
	if _, err := seller(u); err != nil {
		return "", err
	}
	return p.addToken(ctx, u, name, false, ScopeOrders)
}

// turn lets one after the other do what has this name.
func (p *Panel) turn(name string) func() {
	m, _ := p.locks.LoadOrStore(name, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}
