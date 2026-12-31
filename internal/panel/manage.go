package panel

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// Install puts a program on a server.
func (p *Panel) Install(ctx context.Context, u *User, server int64, name string) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "software.install", name)
	return p.Start(ctx, u, core.Tf("Install %s", "%s kuruluyor", name), "/software?server="+itoa(server), func(ctx context.Context, log func(string)) error {
		return c.Call(ctx, "software.install", map[string]string{"name": name}, nil, log)
	})
}

// Uninstall takes a program away again. The server refuses while somebody still has something in it.
func (p *Panel) Uninstall(ctx context.Context, u *User, server int64, name string) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	var n int // nobody keeps anything in a tool, so its name is never one of these
	if err := p.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM databases WHERE server = ? AND engine = ?`, server, name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return core.Conflict(core.Tf("There are still %d databases in it. Delete them first.", "İçinde hâlâ %d veritabanı var. Önce onları silin.", n))
	}
	p.Audit(ctx, u, "software.remove", name)
	return c.Call(ctx, "software.remove", map[string]string{"name": name}, nil, nil)
}

// Updates tells which packages of a server have a newer version.
func (p *Panel) Updates(ctx context.Context, server int64, fresh bool) (u engine.Updates, err error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return u, err
	}
	return u, c.Call(ctx, "updates.list", map[string]bool{"fresh": fresh}, &u, nil)
}

func (p *Panel) InstallUpdates(ctx context.Context, u *User, server int64, safety bool) (int64, error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "updates.install", "")
	return p.Start(ctx, u, core.T("Install updates", "Güncellemeler kuruluyor"), "/servers/"+itoa(server)+"/updates", func(ctx context.Context, log func(string)) error {
		return c.Call(ctx, "updates.install", map[string]bool{"safety": safety}, nil, log)
	})
}

// AutoUpdates lets security updates install themselves every night.
func (p *Panel) AutoUpdates(ctx context.Context, u *User, server int64, on bool) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "updates.auto", map[bool]string{true: "on", false: "off"}[on])
	return c.Call(ctx, "updates.auto", map[string]bool{"on": on}, nil, nil)
}

// UpdateSelf puts the newest published version of the panel on a server.
func (p *Panel) UpdateSelf(ctx context.Context, u *User, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "updates.self", "")
	return c.Call(ctx, "updates.self", struct{}{}, nil, nil)
}

// AutoSelf lets new versions of the panel install themselves at night.
func (p *Panel) AutoSelf(ctx context.Context, u *User, server int64, on bool) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "updates.selfauto", map[bool]string{true: "on", false: "off"}[on])
	return c.Call(ctx, "updates.selfauto", map[string]bool{"on": on}, nil, nil)
}

// SetWeb changes the web server that stands in front of all sites of a server.
func (p *Panel) SetWeb(ctx context.Context, u *User, server int64, front, key string) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "web.front", front)
	return p.Start(ctx, u, core.Tf("Change the web server to %s", "Web sunucusu %s olarak değiştiriliyor", front), "/servers/"+itoa(server), func(ctx context.Context, log func(string)) error {
		defer p.lock(server)()
		return c.Call(ctx, "web.front", map[string]string{"front": front, "key": key}, nil, log)
	})
}

// SetHTTP3 switches HTTP/3 on or off for all sites of a server.
func (p *Panel) SetHTTP3(ctx context.Context, u *User, server int64, on bool) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	defer p.lock(server)()
	if err := c.Call(ctx, "web.http3", map[string]bool{"on": on}, nil, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "web.http3", map[bool]string{true: "on", false: "off"}[on])
	return nil
}

// SetHostname gives a server its public name. Mail programs see it, and its certificate carries it.
func (p *Panel) SetHostname(ctx context.Context, u *User, server int64, name string) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	if _, err := p.Server(ctx, server); err != nil {
		return 0, err
	}
	if server == 1 { // the panel itself is there
		if err := byHand(u); err != nil {
			return 0, err
		}
	}
	name, err := core.Domain("hostname", name)
	if err != nil {
		return 0, err
	}
	if strings.HasPrefix(name, "*.") {
		return 0, core.Bad("hostname", core.T("A server needs one whole name, such as server.example.com.", "Sunucunun sunucu.ornek.com gibi tam bir adı olmalı."))
	}
	var n int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM addresses WHERE name = ?`, name).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, core.Bad("hostname", core.T("This is the address of a reseller. Choose another name.", "Bu, bir bayinin adresi. Başka bir ad seçin."))
	}
	if err := p.SetSetting(ctx, "hostname:"+itoa(server), name); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "settings", name)
	return p.Start(ctx, u, core.Tf("Name the server %s", "Sunucunun adı %s oluyor", name), "/servers/"+itoa(server), func(ctx context.Context, log func(string)) error {
		if err := p.pushMail(ctx, server); err != nil {
			return err
		}
		if err := p.certifyServer(ctx, server, name); err != nil {
			log(core.AsError(err).Msg.In(u.Locale))
			log(core.T("The name is saved. The certificate follows by itself when the name leads here.", "Ad kaydedildi. Ad buraya yönlenince sertifika kendiliğinden gelir.").In(u.Locale))
		}
		return nil
	})
}

// rules are the limits for people who are not administrators: they never reach programs of this server through a site.
func (p *Panel) rules(ctx context.Context, u *User, old, s *core.Site) error {
	if u.Role == Admin && u.Mate == nil {
		return nil
	}
	if s.Nginx != old.Nginx {
		return core.ErrDenied
	}
	s.App.Port = old.App.Port
	if s.Kind != core.KindProxy {
		return nil
	}
	had := []string{}
	if old.Kind == core.KindProxy {
		had = append(had, strings.TrimSuffix(old.Proxy, "/"))
		for _, b := range old.Backs() {
			had = append(had, b.URL)
		}
	}
	all := []string{strings.TrimSuffix(s.Proxy, "/")}
	for _, b := range s.Backs() {
		all = append(all, b.URL)
	}
	for _, a := range all {
		if !slices.Contains(had, a) {
			if err := outsider(ctx, a); err != nil {
				return err
			}
		}
	}
	return nil
}

// outsider makes sure that the target of a customer's proxy is not this server or something in its own network.
func outsider(ctx context.Context, target string) error {
	bad := core.Bad("proxy", core.T("Write the address of a server on the internet. For a program on this server choose Node.js, Python or another program instead.", "İnternetteki bir sunucunun adresini yazın. Bu sunucudaki bir program için Node.js, Python ya da başka program türünü seçin."))
	t, err := url.Parse(target)
	if err != nil {
		return bad
	}
	addrs := []netip.Addr{}
	if a, err := netip.ParseAddr(t.Hostname()); err == nil {
		addrs = append(addrs, a)
	} else {
		if !strings.Contains(t.Hostname(), ".") {
			return bad
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if addrs, err = net.DefaultResolver.LookupNetIP(ctx, "ip", t.Hostname()); err != nil {
			return core.Bad("proxy", core.Tf("%s cannot be found on the internet.", "%s internette bulunamadı.", t.Hostname())).With(err)
		}
	}
	for _, a := range addrs {
		if !public(a.Unmap()) {
			return bad
		}
	}
	return nil
}

var closed = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("fec0::/10")}

func public(a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range closed {
		if n.Contains(a) {
			return false
		}
	}
	return true
}
