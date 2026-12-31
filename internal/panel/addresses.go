package panel

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// A reseller can have addresses of the panel that carry their own name. Only they, the people below them and
// administrators sign in there. Every address has its own certificate, and a signpost at the ordinary port, see
// core.Signposts.

// Entrance is the address of the panel somebody came to. The panel's own one has no number and no owner.
type Entrance struct {
	ID     int64  `json:"id"`
	Owner  int64  `json:"-"`
	Name   string `json:"name"` // what stands beside the logo
	Logo   string `json:"-"`    // changes with the picture, "" when there is none
	Host   string `json:"-"`    // without the port
	Origin string `json:"-"`    // https://host:port, as browsers write it
}

// Visit is one request as the sign-in sees it.
type Visit struct {
	IP, Agent string
	Entrance  Entrance
}

// EntranceAt finds out where a request came to. host is what the browser says, secure whether it came encrypted.
func (p *Panel) EntranceAt(ctx context.Context, host string, secure bool) Entrance {
	host = strings.ToLower(host)
	at := Entrance{Name: brand.Name, Host: host, Origin: "http://" + host}
	if secure {
		at.Origin = "https://" + host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		at.Host = h
	}
	at.Host = strings.Trim(at.Host, "[]")
	var name, own, stamp string
	err := p.DB.QueryRowContext(ctx, `SELECT a.id, a.user, u.name, COALESCE(r.name, ''), COALESCE(r.stamp, '') FROM addresses a JOIN users u ON u.id = a.user LEFT JOIN resellers r ON r.user = a.user WHERE a.name = ?`,
		strings.TrimSuffix(at.Host, ".")).Scan(&at.ID, &at.Owner, &name, &own, &stamp)
	if err != nil {
		return at
	}
	if at.Logo, at.Name = stamp, own; own == "" {
		at.Name = name
	}
	return at
}

// Welcomes tells whether somebody may sign in here.
func (at Entrance) Welcomes(u *User) bool {
	return at.Owner == 0 || u.Role == Admin || u.ID == at.Owner || u.Parent == at.Owner
}

// Address is a name of the panel that belongs to a reseller.
type Address struct {
	ID        int64      `json:"id"`
	User      int64      `json:"user"`
	Owner     string     `json:"owner"`
	Name      string     `json:"name"`
	CertUntil int64      `json:"cert_until"`
	CertError *core.Text `json:"cert_error,omitempty"`
	Created   int64      `json:"created"`
	tried     int64
	signpost  string
}

func (a Address) Title() string { return core.ShowDomain(a.Name) }

const addressCols = `a.id, a.user, u.email, a.name, a.cert_until, a.cert_error, a.created, a.cert_try, a.signpost FROM addresses a JOIN users u ON u.id = a.user`

func scanAddress(scan func(...any) error) (a Address, err error) {
	bad := ""
	err = scan(&a.ID, &a.User, &a.Owner, &a.Name, &a.CertUntil, &bad, &a.Created, &a.tried, &a.signpost)
	if errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	a.CertError = decodeText(bad)
	return a, err
}

// Addresses lists the names u may see: an administrator all of them, a reseller the own ones.
func (p *Panel) Addresses(ctx context.Context, u *User) ([]Address, error) {
	if !u.Staff() {
		return nil, core.ErrDenied
	}
	if u.Role == Admin {
		return store.Query(ctx, p.DB, scanAddress, `SELECT `+addressCols+` ORDER BY a.name`)
	}
	return store.Query(ctx, p.DB, scanAddress, `SELECT `+addressCols+` WHERE a.user = ? ORDER BY a.name`, u.ID)
}

func (p *Panel) Address(ctx context.Context, u *User, id int64) (Address, error) {
	a, err := scanAddress(p.DB.QueryRowContext(ctx, `SELECT `+addressCols+` WHERE a.id = ?`, id).Scan)
	if err == nil && u.Role != Admin && (u.Role != Reseller || a.User != u.ID) {
		return Address{}, core.ErrNotFound
	}
	return a, err
}

func (p *Panel) At(a Address) string {
	return p.Scheme + "://" + net.JoinHostPort(a.Name, strconv.Itoa(p.Port))
}

// MayAdd tells whether a reseller may give the panel names without asking: their package says so, or an administrator.
func (p *Panel) MayAdd(ctx context.Context, u *User) bool {
	return u.Role == Admin || u.Role == Reseller && (u.Limits.Addresses || p.Reseller(ctx, u.ID).MayAdd)
}

const mostAddresses = 10 // for one reseller

// AddAddress gives the panel a name that belongs to a reseller.
func (p *Panel) AddAddress(ctx context.Context, u *User, reseller int64, name string) (Address, int64, error) {
	if err := own(u); err != nil {
		return Address{}, 0, err
	}
	var a Address
	r, err := p.Person(ctx, u, reseller)
	if err != nil {
		return a, 0, err
	}
	if r.Role != Reseller {
		return a, 0, core.Bad("user", core.T("Choose the reseller this address is for.", "Bu adresin ait olduğu bayiyi seçin."))
	}
	if !p.MayAdd(ctx, u) {
		return a, 0, core.Conflict(core.T("Your administrator adds addresses. Tell them the name you would like.", "Adresleri yöneticiniz ekler. İstediğiniz adı ona yazın."))
	}
	if name, err = core.Domain("name", name); err != nil {
		return a, 0, err
	}
	if strings.Contains(name, "*") {
		return a, 0, core.Bad("name", core.T("Write one whole name, such as panel.example.com.", "panel.ornek.com gibi tam bir ad yazın."))
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM addresses WHERE user = ?`, r.ID).Scan(&n); err != nil {
			return err
		}
		if n >= mostAddresses {
			return core.Conflict(core.Tf("A reseller can have %d addresses at most.", "Bir bayinin en fazla %d adresi olabilir.", mostAddresses))
		}
		if err := p.freeAddress(ctx, tx, u, &r, name); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO addresses (user, name, created) VALUES (?,?,?)`, r.ID, name, p.now())
		if err != nil {
			return err
		}
		a.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return a, 0, err
	}
	if a, err = p.Address(ctx, u, a.ID); err != nil {
		return a, 0, err
	}
	p.Audit(ctx, u, "address.add", a.Title())
	task, err := p.CheckAddress(ctx, u, a.ID)
	return a, task, err
}

// freeAddress makes sure that a name takes nothing away from anybody: no website, no mail server, no other address, and
// nothing below the domain of somebody else. An administrator may also hand out names below the domain of the company.
func (p *Panel) freeAddress(ctx context.Context, q querier, u, r *User, name string) error {
	taken := func(what core.Text) error { return core.Bad("name", what) }
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM settings WHERE key LIKE 'hostname:%' AND value = ?`, name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return taken(core.T("A server already has this name.", "Bu ad zaten bir sunucunun adı."))
	}
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM addresses WHERE name = ?`, name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return taken(core.T("The panel already has this address.", "Panelin zaten böyle bir adresi var."))
	}
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM names WHERE name = ?`, name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return taken(core.Tf("A website has this name. Take one of its own, such as panel.%s.", "Bu ad bir web sitesinin. Ayrı bir ad seçin, örneğin panel.%s.", core.ShowDomain(name)))
	}
	for at := name; strings.Contains(at, "."); _, at, _ = strings.Cut(at, ".") {
		owners, err := store.Query(ctx, q, func(scan func(...any) error) (id int64, err error) { return id, scan(&id) },
			`SELECT s.user FROM names n JOIN sites s ON s.id = n.site WHERE n.name = ?1 OR n.name = ?2 UNION SELECT user FROM mail_domains WHERE name = ?1 UNION SELECT user FROM zones WHERE name = ?1 UNION SELECT user FROM addresses WHERE name = ?1`, at, "*."+at)
		if err != nil {
			return err
		}
		for _, id := range owners {
			if id == r.ID {
				continue
			}
			if o, err := p.user(ctx, q, id); err != nil || o.Role != Admin || u.Role != Admin {
				return taken(core.Tf("%s belongs to somebody else on this panel.", "%s bu panelde başka birine ait.", core.ShowDomain(at)))
			}
		}
	}
	return nil
}

// keepAddresses is the other direction: nobody else takes a name away from an address of the panel.
func (p *Panel) keepAddresses(ctx context.Context, q querier, t *User, name string) error {
	mine, wild := strings.CutPrefix(name, "*.")
	for at := mine; strings.Contains(at, "."); _, at, _ = strings.Cut(at, ".") {
		var owner int64
		err := q.QueryRowContext(ctx, `SELECT user FROM addresses WHERE name = ?`, at).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if at == name || owner != t.ID {
			return core.Bad("domain", core.Tf("%s is an address of this panel.", "%s bu panelin bir adresi.", core.ShowDomain(at)))
		}
	}
	if !wild {
		return nil
	}
	all, err := store.Query(ctx, q, scanAddress, `SELECT `+addressCols+` WHERE a.user <> ?`, t.ID)
	if err != nil {
		return err
	}
	for _, a := range all {
		if strings.HasSuffix(a.Name, "."+mine) {
			return core.Bad("domain", core.Tf("%s is an address of this panel.", "%s bu panelin bir adresi.", a.Title()))
		}
	}
	return nil
}

// CheckAddress looks whether the name leads here and gets its certificate. It is the button, and the first thing that
// happens to a new address.
func (p *Panel) CheckAddress(ctx context.Context, u *User, id int64) (int64, error) {
	if err := own(u); err != nil {
		return 0, err
	}
	a, err := p.Address(ctx, u, id)
	if err != nil {
		return 0, err
	}
	return p.Start(ctx, u, core.Tf("Get %s ready", "%s hazırlanıyor", a.Title()), addressLink(id), func(ctx context.Context, log func(string)) error {
		log("› " + a.Title())
		return p.certifyAddress(ctx, a)
	})
}

func addressLink(id int64) string { return "/signin/" + itoa(id) }

// RemoveAddress takes a name away. Passkeys that were made there stop working, so its people need another way in.
func (p *Panel) RemoveAddress(ctx context.Context, u *User, id int64) error {
	if err := own(u); err != nil {
		return err
	}
	a, err := p.Address(ctx, u, id)
	if err != nil {
		return err
	}
	if err := p.dropAddress(ctx, a); err != nil {
		return err
	}
	p.Audit(ctx, u, "address.remove", a.Title())
	return nil
}

func (p *Panel) dropAddress(ctx context.Context, a Address) error {
	defer p.lock(1)() // a certificate may be on its way, see putSignpost
	if err := p.DB.QueryRowContext(ctx, `SELECT signpost FROM addresses WHERE id = ?`, a.ID).Scan(&a.signpost); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if a.signpost != "" {
		c, err := p.Engine(ctx, 1)
		if err != nil {
			return err
		}
		err = c.Call(ctx, "site.remove", map[string]any{"id": core.Signposts + a.ID, "files": true}, nil, nil)
		if err != nil && core.AsError(err).Code != "not_found" {
			return err
		}
	}
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM google WHERE address = ?`, a.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM addresses WHERE id = ?`, a.ID)
		return err
	}); err != nil {
		return err
	}
	for _, f := range []string{".crt", ".key"} {
		if err := os.Remove(p.certFile(a.Name) + f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// certFile is where the certificate of an address lies, without its ending. The web part of the panel looks there.
func (p *Panel) certFile(name string) string { return filepath.Join(p.Dir, "addresses", name) }

// certifyAddress gets a certificate for an address and puts up its signpost. A certificate that is good for a while is kept:
// there are only a few for each name in a week.
func (p *Panel) certifyAddress(ctx context.Context, a Address) (err error) {
	defer func() {
		err = readableACME(err)
		bad := ""
		if err != nil {
			bad = encodeText(core.AsError(err).Msg)
		}
		_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE addresses SET cert_try = ?, cert_error = ? WHERE id = ?`, p.now(), bad, a.ID)
	}()
	if err := p.leadsHere(ctx, a.Name); err != nil {
		return err
	}
	cert, key := p.addressCert(a)
	if cert == "" {
		if cert, key, err = p.orderCert(ctx, a.User, 1, []string{a.Name}, func(string) {}); err != nil {
			return err
		}
	}
	return p.putSignpost(ctx, a, cert, key)
}

// addressCert is what an address has already, "" when it is time for a new one.
func (p *Panel) addressCert(a Address) (cert, key string) {
	c, err := os.ReadFile(p.certFile(a.Name) + ".crt")
	k, bad := os.ReadFile(p.certFile(a.Name) + ".key")
	if until, old := expiry(string(c)); err != nil || bad != nil || old != nil || until.Unix() < p.now()+30*86400 {
		return "", ""
	}
	return string(c), string(k)
}

// putSignpost puts the certificate in its place and sends whoever opens https://name/ on to the port of the panel. The
// signpost is an ordinary site that consists of one redirect, in the account of the first administrator: that works the same
// way with every web server.
func (p *Panel) putSignpost(ctx context.Context, a Address, cert, key string) error {
	root, err := p.Root(ctx)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, 1)
	if err != nil {
		return err
	}
	s := core.Site{ID: core.Signposts + a.ID, Account: root.Account, Domain: a.Name, Kind: core.KindStatic, Cert: "acme", Redirects: []core.Redirect{{From: "/*", To: p.At(a) + "/*", Code: 302}}}
	if err := s.Clean(); err != nil {
		return err
	}
	until, err := expiry(cert)
	if err != nil {
		return err
	}
	defer p.lock(1)()
	if _, err := p.Address(ctx, root, a.ID); err != nil { // it was taken away in the meantime
		return err
	}
	if err := os.MkdirAll(filepath.Join(p.Dir, "addresses"), 0o700); err != nil {
		return err
	}
	if err := errors.Join(putFile(p.certFile(a.Name)+".key", key), putFile(p.certFile(a.Name)+".crt", cert)); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE addresses SET cert_until = ? WHERE id = ?`, until.Unix(), a.ID); err != nil {
		return err
	}
	if !root.ready {
		if _, err := p.DB.ExecContext(ctx, `UPDATE users SET ready = 1 WHERE id = ?`, root.ID); err != nil {
			return err
		}
	}
	if err := p.Away(ctx, root.ID); err != nil { // it is paused, and the next try finds the certificate
		return err
	}
	if root.Server != 1 { // the account has moved, and here it holds nothing but signposts
		err = c.Call(ctx, "account.apply", core.Account{Name: root.Account, Suspended: true}, nil, nil)
	} else {
		err = p.applyAccount(ctx, root.ID, "")
	}
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE addresses SET signpost = ? WHERE id = ?`, root.Account, a.ID); err != nil {
		return err
	}
	if err := c.Call(ctx, "site.apply", s, nil, nil); err != nil {
		return err
	}
	return c.Call(ctx, "cert.put", map[string]any{"id": s.ID, "cert": cert, "key": key}, nil, nil)
}

// dropPosts removes the signposts an account left on the first server when it moved. Somebody else gets them, see
// renewAddresses.
func (p *Panel) dropPosts(ctx context.Context, t *User, log func(string)) error {
	var n int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM addresses WHERE signpost = ?`, t.Account).Scan(&n); err != nil || n == 0 || t.Server == 1 {
		return err
	}
	c, err := p.Engine(ctx, 1)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "account.remove", map[string]string{"name": t.Account}, nil, log); err != nil && core.AsError(err).Code != "not_found" {
		return err
	}
	return nil
}

// leadsHere says in plain words what is missing when a name does not arrive at this server.
func (p *Panel) leadsHere(ctx context.Context, name string) error {
	c, err := p.Engine(ctx, 1)
	if err != nil {
		return err
	}
	yes, _, err := p.reach(ctx, c, []string{name})
	if err != nil || len(yes) > 0 {
		return err
	}
	short := shortName(name)
	v4, v6 := p.ours(ctx)
	if len(v4) == 0 {
		return core.Conflict(core.Tf("%s does not lead to this server yet.", "%s henüz bu sunucuya gelmiyor.", core.ShowDomain(name)))
	}
	add := core.Tf("Add this record where the domain's DNS is: type A, name %s, value %s.", "Alan adının DNS'ine şu kaydı ekleyin: tür A, ad %s, değer %s.", short, v4[0])
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, _ := p.Lookup(ctx, name)
	wrong, right := []string{}, false
	for _, ip := range found {
		ip = ip.Unmap()
		if s := ip.String(); slices.Contains(v4, s) || slices.Contains(v6, s) {
			right = true
		} else {
			wrong = append(wrong, s)
		}
	}
	say := core.Text{}
	switch {
	case len(found) == 0:
		say = core.Tf("%s has no DNS record yet.", "%s için henüz DNS kaydı yok.", core.ShowDomain(name))
		say = core.T(say.EN+" "+add.EN, say.TR+" "+add.TR)
	case right && len(wrong) > 0:
		say = core.Tf("%s also leads to %s, which is not this server. Remove that DNS record.", "%s aynı zamanda bu sunucu olmayan %s adresine gidiyor. O DNS kaydını silin.", core.ShowDomain(name), strings.Join(wrong, ", "))
	case right:
		say = core.Tf("%s leads to this server, but nobody can reach port 80 from outside. Open it in the firewall of your provider.", "%s bu sunucuya geliyor ama 80 numaralı porta dışarıdan ulaşılamıyor. Sağlayıcınızın güvenlik duvarında açın.", core.ShowDomain(name))
	default:
		say = core.Tf("%s leads to %s, which is not this server.", "%s şu an bu sunucu olmayan %s adresine gidiyor.", core.ShowDomain(name), strings.Join(wrong, ", "))
		say = core.T(say.EN+" "+add.EN, say.TR+" "+add.TR)
	}
	return core.Conflict(core.T(say.EN+" The rest then follows by itself.", say.TR+" Gerisi kendiliğinden gelir."))
}

// ours are the addresses of the server the panel runs on, those of the internet first.
func (p *Panel) ours(ctx context.Context) (v4, v6 []string) {
	var i engine.Info
	if c, err := p.Engine(ctx, 1); err == nil {
		_ = c.Call(ctx, "sys.info", struct{}{}, &i, nil)
	}
	for _, s := range i.IPs {
		if a, err := netip.ParseAddr(s); err != nil {
			continue
		} else if a.Is4() {
			v4 = append(v4, s)
		} else {
			v6 = append(v6, s)
		}
	}
	home := func(a, b string) int {
		x, y := public(netip.MustParseAddr(a)), public(netip.MustParseAddr(b))
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	}
	slices.SortStableFunc(v4, home)
	slices.SortStableFunc(v6, home)
	return v4, v6
}

// shortName is what stands in front of the domain somebody owns: panel for panel.example.com.tr.
func shortName(name string) string {
	own, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return name
	}
	if own == name {
		return "@"
	}
	return strings.TrimSuffix(name, "."+own)
}

// Record is the DNS record an address needs.
func (p *Panel) Record(ctx context.Context, name string) core.Record {
	v4, _ := p.ours(ctx)
	if len(v4) == 0 {
		v4 = []string{""}
	}
	return core.Record{Name: shortName(name), Type: "A", Value: v4[0]}
}

// renewAddresses follows the same clock as the certificates of sites.
func (p *Panel) renewAddresses(ctx context.Context) {
	now := p.now()
	all, err := store.Query(ctx, p.DB, scanAddress, `SELECT `+addressCols+` WHERE u.suspended = 0`)
	if err != nil {
		slog.Error("addresses not checked", "err", err)
		return
	}
	root, err := p.Root(ctx)
	if err != nil {
		return
	}
	for _, a := range all {
		wait := int64(12 * 3600)
		switch {
		case ctx.Err() != nil:
			return
		case a.CertUntil > now+30*86400 && a.CertError == nil && a.signpost == root.Account:
			continue
		case a.CertUntil == 0 && a.Created > now-2*86400:
			wait = 600
		case a.CertUntil == 0:
			wait = 6 * 3600
		}
		if a.tried > now-wait {
			continue
		}
		if err := p.certifyAddress(ctx, a); err != nil {
			slog.Info("an address is not ready yet", "name", a.Name, "why", err)
		}
	}
}

// PanelOf is the address and the name of the panel somebody knows: customers of a reseller with a working address know that
// one. Letters lead there.
func (p *Panel) PanelOf(ctx context.Context, user int64) (host, name string) {
	var own, brandName, person string
	err := p.DB.QueryRowContext(ctx, `SELECT a.name, COALESCE(r.name, ''), b.name FROM users u JOIN addresses a ON a.user = u.parent JOIN users b ON b.id = u.parent LEFT JOIN resellers r ON r.user = u.parent WHERE u.id = ? AND a.cert_until > ? ORDER BY a.id LIMIT 1`, user, p.now()).Scan(&own, &brandName, &person)
	if err != nil {
		return p.Home(ctx), brand.Name
	}
	if brandName == "" {
		brandName = person
	}
	return net.JoinHostPort(own, strconv.Itoa(p.Port)), brandName
}

// leadTo is the same for links that are sent to somebody. Behind the VPN the address of a reseller stays the one their
// customers know; everybody else who needs the VPN is led to the address inside.
func (p *Panel) leadTo(ctx context.Context, user int64) (host, name string) {
	host, name = p.PanelOf(ctx, user)
	u, err := p.user(ctx, p.DB, user)
	if boss := err == nil && u.Role == Admin; boss || host == p.Home(ctx) {
		host = cmp.Or(p.innerHome(boss), host)
	}
	return host, name
}
