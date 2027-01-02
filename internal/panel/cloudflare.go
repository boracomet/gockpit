package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Everybody links their own account at Cloudflare with a token. It is kept like the other secrets and never shown again.

// Cloud is that link as its owner sees it.
type Cloud struct {
	On      bool       `json:"on"`
	Account string     `json:"account,omitempty"`
	Rights  []Right    `json:"rights"`
	Auto    bool       `json:"auto"`   // names of sites get their records by themselves
	Orange  bool       `json:"orange"` // …and send their visitors through Cloudflare
	Error   *core.Text `json:"error,omitempty"`
	Link    string     `json:"link"` // where a token is made
	Created int64      `json:"created,omitempty"`
}

// Right is something the token has to allow.
type Right struct {
	Name  string    `json:"name"` // as Cloudflare calls it
	For   core.Text `json:"for"`
	State string    `json:"state"` // yes, no, or unknown: it shows when it is used
	Extra bool      `json:"extra,omitempty"`
}

var cloudRights = []Right{
	{Name: cloudflare.RightZone, For: core.T("See your domains", "Alan adlarınızı görmek")},
	{Name: cloudflare.RightDNS, For: core.T("Records, and certificates for *.domain", "Kayıtlar ve *.alanadi sertifikaları")},
	{Name: cloudflare.RightSettings, For: core.T("Encryption, development mode, attack mode", "Şifreleme, geliştirme modu, saldırı modu")},
	{Name: cloudflare.RightPurge, For: core.T("Clear what Cloudflare stores", "Cloudflare'in sakladıklarını temizlemek")},
	{Name: cloudflare.RightCache, For: core.T("Let Cloudflare serve files and pages", "Dosya ve sayfaları Cloudflare'in sunması")},
	{Name: cloudflare.RightTunnel, For: core.T("Sites on a server without open ports", "Açık portu olmayan sunucudaki siteler")},
	{Name: cloudflare.RightBalance, For: core.T("Only if you bought load balancing at Cloudflare", "Yalnızca Cloudflare'den yük dağıtma satın aldıysanız"), Extra: true},
}

// Edge is what Cloudflare does for one site.
type Edge struct {
	Static  bool `json:"static"`  // it serves pictures, scripts and styles
	Browser int  `json:"browser"` // seconds a browser keeps them
	Pages   bool `json:"pages"`   // whole pages too
	Tunnel  bool `json:"tunnel"`  // visitors come through the tunnel
}

// BrowserTimes are the times to choose from.
var BrowserTimes = []int{0, 14400, 86400, 604800, 2592000, 31536000}

func scopeCloud(user int64) string { return "cloudflare:" + strconv.FormatInt(user, 10) }

type cloudRow struct {
	Cloud
	client *cloudflare.Client
}

func (p *Panel) cloud(ctx context.Context, user int64) (c cloudRow, err error) {
	var token, rights, bad string
	c.Rights = slices.Clone(cloudRights)
	c.Link = cloudflare.TokenLink(brand.Name)
	c.Auto, c.Orange = true, true
	for i := range c.Rights {
		c.Rights[i].State = "unknown"
	}
	err = p.DB.QueryRowContext(ctx, `SELECT token, account, rights, auto, orange, error, created FROM cloudflare WHERE user = ?`, user).Scan(&token, &c.Account, &rights, &c.Auto, &c.Orange, &bad, &c.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return c, core.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if token, err = p.Box.Open(scopeCloud(user), token); err != nil {
		return c, err
	}
	can := map[string]bool{}
	_ = json.Unmarshal([]byte(rights), &can)
	for i, r := range c.Rights {
		if v, known := can[r.Name]; known {
			c.Rights[i].State = map[bool]string{true: "yes", false: "no"}[v]
		}
	}
	c.On, c.Error, c.client = true, decodeText(bad), &cloudflare.Client{Base: p.API, Token: token}
	return c, nil
}

// Cloud shows the own link.
func (p *Panel) Cloud(ctx context.Context, u *User) (Cloud, error) {
	c, err := p.cloud(ctx, u.ID)
	if errors.Is(err, core.ErrNotFound) {
		err = nil
	}
	return c.Cloud, err
}

// LinkCloud keeps a token after Cloudflare has accepted it.
func (p *Panel) LinkCloud(ctx context.Context, u *User, token string) error {
	token = strings.TrimSpace(token)
	if len(token) < 20 || len(token) > 300 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return core.Bad("token", core.T("This does not look like a token of Cloudflare.", "Bu, Cloudflare anahtarına benzemiyor."))
	}
	c := &cloudflare.Client{Base: p.API, Token: token}
	if err := c.Check(ctx); err != nil {
		if core.AsError(err).Code == "cloudflare_token" {
			return core.Bad("token", core.AsError(err).Msg).With(err)
		}
		return err
	}
	zones, err := c.Zones(ctx)
	if err != nil {
		return err
	}
	name, can := "", map[string]bool{cloudflare.RightZone: true}
	if len(zones) > 0 {
		name, can = zones[0].Account.Name, c.Can(ctx, zones[0])
	}
	raw, err := json.Marshal(can)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO cloudflare (user, token, account, rights, created) VALUES (?1,?2,?3,?4,?5)
		ON CONFLICT (user) DO UPDATE SET token = ?2, account = ?3, rights = ?4, error = ''`, u.ID, p.Box.Seal(scopeCloud(u.ID), token), name, string(raw), p.now()); err != nil {
		return err
	}
	p.clouds.Store(u.ID, seenZones{time.Now(), zones})
	p.Audit(ctx, u, "cloud.link", name)
	return nil
}

func (p *Panel) SetCloud(ctx context.Context, u *User, auto, orange bool) error {
	_, err := p.DB.ExecContext(ctx, `UPDATE cloudflare SET auto = ?, orange = ? WHERE user = ?`, auto, orange, u.ID)
	return err
}

// UnlinkCloud forgets the token. What stands at Cloudflare stays there.
func (p *Panel) UnlinkCloud(ctx context.Context, u *User) error {
	sites, err := p.cloudSites(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, s := range sites {
		if s.Cloud.Tunnel {
			return core.Conflict(core.Tf("%s still comes through the tunnel. Turn that off first.", "%s hâlâ tünelden geliyor. Önce onu kapatın.", s.Title()))
		}
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM cloudflare WHERE user = ?`, u.ID); err != nil {
		return err
	}
	p.clouds.Delete(u.ID)
	p.Audit(ctx, u, "cloud.unlink", "")
	return nil
}

type seenZones struct {
	at   time.Time
	list []cloudflare.Zone
}

// cloudZones are the domains of an account. They are asked for once in five minutes.
func (p *Panel) cloudZones(ctx context.Context, user int64, c *cloudflare.Client, fresh bool) ([]cloudflare.Zone, error) {
	if v, ok := p.clouds.Load(user); ok && !fresh && time.Since(v.(seenZones).at) < 5*time.Minute {
		return v.(seenZones).list, nil
	}
	z, err := c.Zones(ctx)
	bad := ""
	if err != nil {
		bad = encodeText(core.AsError(err).Msg)
	}
	_, _ = p.DB.ExecContext(ctx, `UPDATE cloudflare SET error = ? WHERE user = ?`, bad, user)
	if err != nil {
		return nil, err
	}
	p.clouds.Store(user, seenZones{time.Now(), z})
	return z, nil
}

func (p *Panel) CloudZones(ctx context.Context, u *User) ([]cloudflare.Zone, error) {
	c, err := p.cloud(ctx, u.ID)
	if errors.Is(err, core.ErrNotFound) {
		return []cloudflare.Zone{}, nil
	}
	if err != nil {
		return nil, err
	}
	return p.cloudZones(ctx, u.ID, c.client, true)
}

// zoneOf finds the domain a name lies in, "" as ID when it is not in the account.
func zoneOf(zones []cloudflare.Zone, name string) (best cloudflare.Zone) {
	name = strings.TrimPrefix(name, "*.")
	for _, z := range zones {
		if (name == z.Name || strings.HasSuffix(name, "."+z.Name)) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best
}

// CloudZone is the page of one domain.
type CloudZone struct {
	cloudflare.Zone
	Records []cloudflare.Record `json:"records"`
	SSL     string              `json:"ssl"` // off, flexible, full or strict
	Dev     bool                `json:"development"`
	Attack  bool                `json:"attack"`
	Error   *core.Text          `json:"error,omitempty"` // a part Cloudflare did not show
	Pools   []CloudPool         `json:"pools,omitempty"`
	Balance []CloudBalancer     `json:"balancers,omitempty"`
}

type CloudPool struct {
	ID      string              `json:"id"`
	Name    string              `json:"name"`
	Healthy *bool               `json:"healthy"`
	Origins []cloudflare.Origin `json:"origins"`
}

type CloudBalancer struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	On    bool     `json:"on"`
	Pools []string `json:"pools"` // names
}

// ownZone checks that a domain is in the account of u.
func (p *Panel) ownZone(ctx context.Context, u *User, zone string) (*cloudflare.Client, cloudflare.Zone, error) {
	c, err := p.cloud(ctx, u.ID)
	if err != nil {
		return nil, cloudflare.Zone{}, err
	}
	zones, err := p.cloudZones(ctx, u.ID, c.client, false)
	if err != nil {
		return nil, cloudflare.Zone{}, err
	}
	for _, z := range zones {
		if z.ID == zone || z.Name == zone {
			return c.client, z, nil
		}
	}
	return nil, cloudflare.Zone{}, core.ErrNotFound
}

func (p *Panel) CloudZone(ctx context.Context, u *User, zone string) (out CloudZone, err error) {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return out, err
	}
	out = CloudZone{Zone: z, Records: []cloudflare.Record{}}
	miss := func(err error) {
		if err != nil && out.Error == nil {
			m := core.AsError(err).Msg
			out.Error = &m
		}
	}
	if r, err := c.Records(ctx, z.ID); err == nil {
		out.Records = r
	} else {
		miss(err)
	}
	level := ""
	for _, s := range []struct {
		name string
		to   *string
	}{{"ssl", &out.SSL}, {"security_level", &level}} {
		v, err := c.Setting(ctx, z.ID, s.name)
		*s.to = v
		miss(err)
	}
	dev, err := c.Setting(ctx, z.ID, "development_mode")
	miss(err)
	out.Dev, out.Attack = dev == "on", level == "under_attack"
	// Whoever did not buy load balancing has nothing here, and nothing is shown.
	if pools, err := c.Pools(ctx, z.Account.ID); err == nil && len(pools) > 0 {
		name := map[string]string{}
		for _, x := range pools {
			name[x.ID] = x.Name
			out.Pools = append(out.Pools, CloudPool{x.ID, x.Name, x.Healthy, x.Origins()})
		}
		all, err := c.Balancers(ctx, z.ID)
		miss(err)
		for _, b := range all {
			x := CloudBalancer{ID: b.ID, Name: b.Name, On: b.Enabled}
			for _, id := range b.Pools {
				x.Pools = append(x.Pools, name[id])
			}
			out.Balance = append(out.Balance, x)
		}
	}
	return out, nil
}

// CloudRecord is what the form for a record sends. Names are short, @ is the domain itself.
type CloudRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Value   string `json:"value"`
	Prio    int    `json:"prio"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

// CloudTypes are the kinds of records the panel can write there.
var CloudTypes = []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA"}

func (p *Panel) SaveCloudRecord(ctx context.Context, u *User, zone string, in CloudRecord) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Name), "."))
	if name == "" || name == "@" {
		name = z.Name
	} else if name != z.Name && !strings.HasSuffix(name, "."+z.Name) {
		name += "." + z.Name
	}
	value := strings.TrimSpace(in.Value)
	if value == "" || len(value) > 4000 || strings.ContainsAny(value, "\r\n\x00") {
		return core.Bad("value", core.T("Write the value in one line.", "Değeri tek satıra yazın."))
	}
	r := cloudflare.Record{ID: in.ID, Type: in.Type, Name: name, Content: value, TTL: in.TTL, Proxied: in.Proxied}
	if r.TTL != 1 && r.TTL != 0 && (r.TTL < 60 || r.TTL > 86400) {
		return core.Bad("ttl", core.T("The time is from 60 to 86400 seconds, or 1 to let Cloudflare decide.", "Süre 60 ile 86400 saniye arasındadır; 1 yazarsanız Cloudflare karar verir."))
	}
	if !slices.Contains(CloudTypes, in.Type) {
		return core.Bad("type", core.T("This kind of record cannot be written here.", "Bu tür kayıt buradan yazılamaz."))
	}
	if r.Proxied && !r.Address() {
		r.Proxied = false
	}
	f := strings.Fields(value)
	switch in.Type {
	case "A", "AAAA":
		a, err := netip.ParseAddr(value)
		if err != nil || a.Is4() != (in.Type == "A") {
			return core.Bad("value", core.T("Write an IP address such as 203.0.113.7. AAAA takes one of the long kind.", "203.0.113.7 gibi bir IP adresi yazın. AAAA, uzun türden bir adres ister."))
		}
	case "MX":
		r.Priority = &in.Prio
	case "SRV":
		if len(f) != 3 || !digits(f[0]) || !digits(f[1]) {
			return core.Bad("value", core.T("Write the weight, the port and the name: 5 5060 sip.example.com", "Ağırlık, port ve adı yazın: 5 5060 sip.ornek.com"))
		}
		r.Content, r.Data = "", map[string]any{"priority": in.Prio, "weight": atoi(f[0]), "port": atoi(f[1]), "target": f[2]}
	case "CAA":
		if len(f) != 3 || !digits(f[0]) {
			return core.Bad("value", core.T(`Write it like this: 0 issue "letsencrypt.org"`, `Şöyle yazın: 0 issue "letsencrypt.org"`))
		}
		r.Content, r.Data = "", map[string]any{"flags": atoi(f[0]), "tag": f[1], "value": strings.Trim(f[2], `"`)}
	}
	if err := p.cloudMail(ctx, u, c, z, in.ID, &r); err != nil {
		return err
	}
	if _, err := c.SaveRecord(ctx, z.ID, r); err != nil {
		return err
	}
	p.Audit(ctx, u, "cloud.record", name+" "+in.Type)
	return nil
}

// cloudMail asks the same of a record at Cloudflare as changeZone does here: record id becomes r, or goes when r is nil.
func (p *Panel) cloudMail(ctx context.Context, u *User, c *cloudflare.Client, z cloudflare.Zone, id string, r *cloudflare.Record) error {
	in, err := p.signedIn(ctx, u, u.ID, z.Name)
	if err != nil || len(in) == 0 {
		return err
	}
	all, err := c.Records(ctx, z.ID)
	if err != nil {
		return err
	}
	plain := func(r cloudflare.Record) core.Record {
		return core.Record{Name: r.Name, Type: r.Type, Value: r.Content}
	}
	var before, after []core.Record
	for _, x := range all {
		before = append(before, plain(x))
		if x.ID != id {
			after = append(after, plain(x))
		}
	}
	if r != nil {
		after = append(after, plain(*r))
	}
	if mailMoves(z.Name, in, before, after) {
		return notYours(u, nil)
	}
	return nil
}

func digits(s string) bool {
	return s != "" && len(s) < 7 && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

func (p *Panel) RemoveCloudRecord(ctx context.Context, u *User, zone, record string) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	if err := p.cloudMail(ctx, u, c, z, record, nil); err != nil {
		return err
	}
	p.Audit(ctx, u, "cloud.record.remove", z.Name)
	return c.RemoveRecord(ctx, z.ID, record)
}

func (p *Panel) OrangeRecord(ctx context.Context, u *User, zone, record string, on bool) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "cloud.record", z.Name)
	return c.Orange(ctx, z.ID, record, on)
}

// SetCloudZone changes one setting of a domain: ssl, development or attack.
func (p *Panel) SetCloudZone(ctx context.Context, u *User, zone, what, value string) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	on := value == "on" || value == "true" || value == "1"
	switch what {
	case "ssl":
		if !slices.Contains([]string{"off", "flexible", "full", "strict"}, value) {
			return core.Bad("ssl", core.T("Choose off, flexible, full or strict.", "off, flexible, full ya da strict seçin."))
		}
		err = c.SetSetting(ctx, z.ID, "ssl", value)
	case "development":
		err = c.SetSetting(ctx, z.ID, "development_mode", map[bool]string{true: "on", false: "off"}[on])
	case "attack":
		key, level := "cloud_level:"+z.ID, "under_attack"
		now, e := c.Setting(ctx, z.ID, "security_level")
		if e != nil {
			return e
		}
		if on && now != level {
			err = p.SetSetting(ctx, key, now) // it comes back afterwards
		} else if !on {
			if level = p.Setting(ctx, key); level == "" || level == "under_attack" {
				level = "medium"
			}
		}
		if err == nil {
			err = c.SetSetting(ctx, z.ID, "security_level", level)
		}
	default:
		return core.ErrNotFound
	}
	if err == nil {
		p.Audit(ctx, u, "cloud.setting", z.Name+" "+what+" "+value)
	}
	return err
}

// PurgeCloud clears what Cloudflare stores of a domain: single addresses, or everything.
func (p *Panel) PurgeCloud(ctx context.Context, u *User, zone string, files []string) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	list := []string{}
	for _, f := range files {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if !strings.Contains(f, "://") {
			f = "https://" + f
		}
		if f, err = core.Target("files", f); err != nil {
			return err
		}
		list = append(list, f)
	}
	if len(list) > 300 {
		return core.Bad("files", core.T("These are too many addresses. Clear everything instead.", "Bu kadar çok adres olmaz. Hepsini temizleyin."))
	}
	p.Audit(ctx, u, "cloud.purge", z.Name)
	return c.Purge(ctx, z.ID, list, nil)
}

// ChangeCloudOrigin changes a target of a pool the account already has.
func (p *Panel) ChangeCloudOrigin(ctx context.Context, u *User, zone, pool, name string, on bool, weight float64) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	if weight < 0 || weight > 1 {
		return core.Bad("weight", core.T("The weight is a number from 0 to 1.", "Ağırlık 0 ile 1 arasında bir sayıdır."))
	}
	pools, err := c.Pools(ctx, z.Account.ID)
	if err != nil {
		return err
	}
	for _, x := range pools {
		if x.ID == pool || x.Name == pool {
			p.Audit(ctx, u, "cloud.balance", x.Name+" "+name)
			return c.ChangeOrigin(ctx, z.Account.ID, x, name, on, weight)
		}
	}
	return core.ErrNotFound
}

func (p *Panel) SwitchCloudBalancer(ctx context.Context, u *User, zone, balancer string, on bool) error {
	c, z, err := p.ownZone(ctx, u, zone)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "cloud.balance", z.Name)
	return c.SwitchBalancer(ctx, z.ID, balancer, on)
}

// Names of sites

// outside are the addresses under which the world finds a server. There are none behind a router that lets nobody in.
func (p *Panel) outside(ctx context.Context, c *wire.Client) (out []string) {
	var i engine.Info
	if c.Call(ctx, "sys.info", struct{}{}, &i, nil) != nil {
		return nil
	}
	seen := map[bool]bool{}
	for _, s := range i.IPs {
		a, err := netip.ParseAddr(s)
		if err != nil || !a.IsGlobalUnicast() || a.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a) || seen[a.Is4()] {
			continue
		}
		seen[a.Is4()] = true
		out = append(out, s)
	}
	if len(out) > 0 {
		return out
	}
	// Some clouds give a server an address it does not know itself. It counts when the web server answers there.
	at := ""
	if c.Call(ctx, "cloudflare.outside", struct{}{}, &at, nil) != nil || at == "" {
		return nil
	}
	if yes, _, err := reaches(ctx, c, []string{at}); err == nil && len(yes) == 1 {
		return yes
	}
	return nil
}

func (p *Panel) cloudSites(ctx context.Context, user int64) ([]Site, error) {
	return store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE s.user = ? ORDER BY s.id`, user)
}

func ours(r cloudflare.Record) bool { return r.Address() && strings.HasPrefix(r.Comment, brand.Name) }

// point lets names of a site lead here. Records that somebody else made stay, unless force says that they shall change.
func (p *Panel) point(ctx context.Context, s *Site, names []string, force bool, log func(string)) error {
	cl, err := p.cloud(ctx, s.User)
	if errors.Is(err, core.ErrNotFound) || err == nil && !cl.Auto && !force {
		return nil
	}
	if err != nil {
		return err
	}
	zones, err := p.cloudZones(ctx, s.User, cl.client, false)
	if err != nil {
		return err
	}
	names = slices.DeleteFunc(slices.Clone(names), func(n string) bool { return zoneOf(zones, n).ID == "" })
	if len(names) == 0 {
		return nil
	}
	var want []cloudflare.Record
	if s.Cloud.Tunnel {
		t, err := p.tunnelRow(ctx, s.User, s.Server)
		if err != nil {
			return err
		}
		want = []cloudflare.Record{{Type: "CNAME", Content: t.id + ".cfargotunnel.com", Proxied: true}}
	} else {
		c, err := p.Engine(ctx, s.Server)
		if err != nil {
			return err
		}
		for _, ip := range p.outside(ctx, c) {
			kind := "A"
			if strings.Contains(ip, ":") {
				kind = "AAAA"
			}
			want = append(want, cloudflare.Record{Type: kind, Content: ip, Proxied: cl.Orange || s.OnlyCloud})
		}
		if len(want) == 0 {
			return core.Conflict(core.T("The world cannot reach this server directly. Turn on the tunnel, then the names lead here.", "Dünya bu sunucuya doğrudan ulaşamıyor. Tüneli açın, adlar o zaman buraya gelir."))
		}
	}
	var bad error
	for _, n := range names {
		z := zoneOf(zones, n)
		have, err := cl.client.Named(ctx, z.ID, n)
		if err != nil {
			return err
		}
		have = slices.DeleteFunc(have, func(r cloudflare.Record) bool { return !r.Address() })
		if !force && slices.ContainsFunc(have, func(r cloudflare.Record) bool { return !ours(r) }) {
			fits := slices.ContainsFunc(have, func(r cloudflare.Record) bool {
				return slices.ContainsFunc(want, func(w cloudflare.Record) bool { return w.Type == r.Type && w.Content == r.Content })
			})
			if !fits {
				log(core.Tf("%s leads to %s at Cloudflare. It stays like that.", "%s Cloudflare'de %s adresine gidiyor. Öyle kaldı.", n, have[0].Content).EN)
			}
			continue
		}
		if err := lead(ctx, cl.client, z.ID, n, have, want); err != nil {
			bad = errors.Join(bad, err)
			log(core.AsError(err).Msg.EN)
			continue
		}
		log("› Cloudflare: " + n + " → " + want[0].Content)
	}
	return bad
}

// lead brings the address records of one name into the wanted state. When it fails, the old ones come back.
func lead(ctx context.Context, c *cloudflare.Client, zone, name string, have, want []cloudflare.Record) error {
	missing := []cloudflare.Record{}
	for _, w := range want {
		i := slices.IndexFunc(have, func(r cloudflare.Record) bool { return r.Type == w.Type && r.Content == w.Content })
		if i < 0 {
			w.Name, w.Comment = name, brand.Name
			missing = append(missing, w)
			continue
		}
		if have[i].Proxied != w.Proxied {
			if err := c.Orange(ctx, zone, have[i].ID, w.Proxied); err != nil {
				return err
			}
		}
		have = slices.Delete(slices.Clone(have), i, i+1)
	}
	var gone []cloudflare.Record
	back := func(err error) error {
		for _, r := range gone {
			_, _ = c.SaveRecord(ctx, zone, cloudflare.Record{Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL, Proxied: r.Proxied, Comment: r.Comment})
		}
		return err
	}
	for _, r := range have {
		if err := c.RemoveRecord(ctx, zone, r.ID); err != nil {
			return back(err)
		}
		gone = append(gone, r)
	}
	for _, w := range missing {
		if _, err := c.SaveRecord(ctx, zone, w); err != nil {
			return back(err)
		}
	}
	return nil
}

// unpoint takes the records away that this panel made for names it no longer serves.
func (p *Panel) unpoint(ctx context.Context, user int64, names []string) error {
	cl, err := p.cloud(ctx, user)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		return err
	}
	zones, err := p.cloudZones(ctx, user, cl.client, false)
	if err != nil {
		return err
	}
	for _, n := range names {
		z := zoneOf(zones, n)
		if z.ID == "" {
			continue
		}
		have, err := cl.client.Named(ctx, z.ID, n)
		if err != nil {
			return err
		}
		for _, r := range have {
			if ours(r) {
				if err := cl.client.RemoveRecord(ctx, z.ID, r.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// PointSite is the button "let the names lead here".
func (p *Panel) PointSite(ctx context.Context, u *User, id int64) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if _, err := p.cloud(ctx, s.User); err != nil {
		return 0, noCloud(err)
	}
	p.Audit(ctx, u, "cloud.point", s.Domain)
	return p.Start(ctx, u, core.Tf("Lead %s here", "%s buraya yönlendiriliyor", s.Title()), siteLink(id)+"/cloudflare", func(ctx context.Context, log func(string)) error {
		return p.point(ctx, &s, s.Names(), true, log)
	})
}

func noCloud(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return core.Conflict(core.T("No Cloudflare account is linked yet.", "Henüz bir Cloudflare hesabı bağlı değil."))
	}
	return err
}

// Words in the DNS, for certificates

// cloudWord shows a word in the DNS of Cloudflare for a moment. ok is false when the name is not there.
func (p *Panel) cloudWord(ctx context.Context, user int64, name, value string) (undo func(), err error) {
	c, z, ok := p.cloudFor(ctx, user, name)
	if !ok {
		return nil, core.ErrNotFound
	}
	r, err := c.SaveRecord(ctx, z.ID, cloudflare.Record{Type: "TXT", Name: "_acme-challenge." + name, Content: `"` + value + `"`, TTL: 60, Comment: brand.Name})
	if err != nil {
		return nil, err
	}
	if p.API == cloudflare.Address {
		shown(ctx, z.NameServers, "_acme-challenge."+name, value)
	}
	return func() { _ = c.RemoveRecord(context.WithoutCancel(ctx), z.ID, r.ID) }, nil
}

// cloudFor tells whether the DNS of a name is at Cloudflare and in the linked account.
func (p *Panel) cloudFor(ctx context.Context, user int64, name string) (*cloudflare.Client, cloudflare.Zone, bool) {
	if user == 0 {
		return nil, cloudflare.Zone{}, false
	}
	cl, err := p.cloud(ctx, user)
	if err != nil {
		return nil, cloudflare.Zone{}, false
	}
	zones, err := p.cloudZones(ctx, user, cl.client, false)
	if err != nil {
		return nil, cloudflare.Zone{}, false
	}
	z := zoneOf(zones, name)
	return cl.client, z, z.ID != "" && z.Live()
}

// shown waits until the name servers of Cloudflare show the word.
func shown(ctx context.Context, servers []string, name, value string) {
	ctx, stop := context.WithTimeout(ctx, 40*time.Second)
	defer stop()
	at := 0
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		at++
		return d.DialContext(ctx, network, net.JoinHostPort(servers[at%len(servers)], "53"))
	}}
	for good := 0; len(servers) > 0 && good < 2 && ctx.Err() == nil; {
		if all, err := r.LookupTXT(ctx, name+"."); err == nil && slices.Contains(all, value) {
			good++
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// Files and pages at the edge

var (
	edgeFiles = []string{"css", "js", "mjs", "jpg", "jpeg", "png", "gif", "ico", "svg", "webp", "avif", "woff", "woff2", "ttf", "otf", "eot", "mp4", "webm", "mp3", "pdf"}
	edgeSkip  = []string{"/wp-admin", "/wp-login", "/wp-json", "/xmlrpc", "/cart", "/checkout", "/my-account", "/admin", "/login", "/.well-known"}
	edgeKnown = []string{"wordpress_logged_in", "wp-postpass", "comment_author", "woocommerce_items_in_cart", "PHPSESSID", "session"}
)

const edgeMark = brand.Bin + "_"

func quoted(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = strconv.Quote(s)
	}
	return strings.Join(q, " ")
}

func edgeHosts(names []string) string {
	var plain, parts []string
	for _, n := range names {
		if rest, star := strings.CutPrefix(n, "*"); star {
			parts = append(parts, "ends_with(http.host, "+strconv.Quote(rest)+")")
		} else {
			plain = append(plain, n)
		}
	}
	if len(plain) > 0 {
		parts = append([]string{"http.host in {" + quoted(plain) + "}"}, parts...)
	}
	return "(" + strings.Join(parts, " or ") + ")"
}

// edgeRules are the rules one domain needs for the sites in it.
func edgeRules(sites []Site, in func(name string) bool) []cloudflare.Rule {
	files, pages := map[int][]string{}, []string{}
	for _, s := range sites {
		for _, n := range s.Names() {
			if !in(n) {
				continue
			}
			if s.Cloud.Static {
				files[s.Cloud.Browser] = append(files[s.Cloud.Browser], n)
			}
			if s.Cloud.Pages {
				pages = append(pages, n)
			}
		}
	}
	ending := "http.request.uri.path.extension in {" + quoted(edgeFiles) + "}"
	out := []cloudflare.Rule{}
	for _, t := range BrowserTimes {
		if len(files[t]) == 0 {
			continue
		}
		browser := map[string]any{"mode": "respect_origin"}
		if t > 0 {
			browser = map[string]any{"mode": "override_origin", "default": t}
		}
		out = append(out, cloudflare.Rule{Ref: edgeMark + "files_" + strconv.Itoa(t), Description: brand.Name + ": files", Enabled: true, Action: "set_cache_settings", Expression: edgeHosts(files[t]) + " and " + ending,
			Parameters: map[string]any{"cache": true, "edge_ttl": map[string]any{"mode": "override_origin", "default": 86400, "status_code_ttl": noErrors()}, "browser_ttl": browser}})
	}
	if len(pages) > 0 {
		var known, skip []string
		for _, k := range edgeKnown {
			known = append(known, "http.cookie contains "+strconv.Quote(k))
		}
		for _, k := range edgeSkip {
			skip = append(skip, "starts_with(http.request.uri.path, "+strconv.Quote(k)+")")
		}
		out = append(out, cloudflare.Rule{Ref: edgeMark + "pages", Description: brand.Name + ": pages", Enabled: true, Action: "set_cache_settings",
			Expression: edgeHosts(pages) + " and not " + ending + " and not (" + strings.Join(known, " or ") + ") and not (" + strings.Join(skip, " or ") + ")",
			Parameters: map[string]any{"cache": true, "edge_ttl": map[string]any{"mode": "override_origin", "default": 7200, "status_code_ttl": noErrors()}, "browser_ttl": map[string]any{"mode": "respect_origin"}}})
	}
	return out
}

func noErrors() []any {
	return []any{map[string]any{"status_code_range": map[string]any{"from": 300, "to": 599}, "value": -1}}
}

// edge brings the rules of all domains that names lie in into the wanted state.
func (p *Panel) edge(ctx context.Context, user int64, names []string) error {
	cl, err := p.cloud(ctx, user)
	if err != nil {
		return err
	}
	zones, err := p.cloudZones(ctx, user, cl.client, false)
	if err != nil {
		return err
	}
	sites, err := p.cloudSites(ctx, user)
	if err != nil {
		return err
	}
	done := map[string]bool{"": true}
	for _, n := range names {
		z := zoneOf(zones, n)
		if done[z.ID] {
			continue
		}
		done[z.ID] = true
		want := edgeRules(sites, func(name string) bool { return zoneOf(zones, name).ID == z.ID })
		if err := cl.client.CacheRules(ctx, z.ID, edgeMark, want); err != nil {
			return err
		}
	}
	return nil
}

// purgeSite clears what Cloudflare stores of one site.
func (p *Panel) purgeSite(ctx context.Context, s *Site) error {
	if !s.Cloud.Static && !s.Cloud.Pages {
		return nil
	}
	cl, err := p.cloud(ctx, s.User)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		return err
	}
	zones, err := p.cloudZones(ctx, s.User, cl.client, false)
	if err != nil {
		return err
	}
	hosts, whole := map[string][]string{}, map[string]bool{}
	for _, n := range s.Names() {
		if z := zoneOf(zones, n); z.ID != "" {
			hosts[z.ID] = append(hosts[z.ID], n)
			whole[z.ID] = whole[z.ID] || strings.HasPrefix(n, "*") // it takes no name with a star
		}
	}
	for z, list := range hosts {
		if whole[z] {
			list = nil
		}
		if err := cl.client.Purge(ctx, z, nil, list); err != nil {
			return err
		}
	}
	return nil
}

// stale clears the store of Cloudflare a moment after a site has changed. Many changes in a row count as one.
func (p *Panel) stale(s Site) {
	if !s.Cloud.Static && !s.Cloud.Pages {
		return
	}
	t := time.AfterFunc(20*time.Second, func() {
		p.waits.Delete(s.ID)
		ctx, stop := context.WithTimeout(p.life, time.Minute)
		defer stop()
		if err := p.purgeSite(ctx, &s); err != nil {
			slog.Warn("the store of Cloudflare was not cleared", "site", s.Domain, "err", err)
		}
	})
	if old, there := p.waits.Swap(s.ID, t); there {
		old.(*time.Timer).Stop()
	}
}

// staleFiles looks which site a changed file belongs to.
func (p *Panel) staleFiles(ctx context.Context, user int64, paths ...string) {
	dirs := []string{}
	for _, f := range paths {
		if rest, ok := strings.CutPrefix(strings.TrimPrefix(f, "/"), "sites/"); ok {
			d, _, _ := strings.Cut(rest, "/")
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		return
	}
	sites, err := p.cloudSites(ctx, user)
	if err != nil {
		return
	}
	for _, s := range sites {
		if slices.Contains(dirs, s.Dir) {
			p.stale(s)
		}
	}
}

// PurgeSite empties the stores of a site here and at Cloudflare.
func (p *Panel) PurgeSite(ctx context.Context, u *User, id int64) error {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return err
	}
	return errors.Join(p.Ask(ctx, u, id, "site.do", map[string]any{"do": "purge"}, nil), p.purgeSite(ctx, &s))
}

// Tunnels

type tunnelRow struct{ account, id string }

func (p *Panel) tunnelRow(ctx context.Context, user, server int64) (t tunnelRow, err error) {
	err = p.DB.QueryRowContext(ctx, `SELECT account, tunnel FROM tunnels WHERE user = ? AND server = ?`, user, server).Scan(&t.account, &t.id)
	if errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	return t, err
}

func tunnelService(account string) string {
	return "unix:/run/" + brand.Bin + "-tunnel-" + account + "/web.sock"
}

// digTunnel makes the tunnel of a customer on a server, if there is none yet, and starts it there.
func (p *Panel) digTunnel(ctx context.Context, s *Site, cl *cloudflare.Client, account string, log func(string)) (t tunnelRow, err error) {
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return t, err
	}
	t, err = p.tunnelRow(ctx, s.User, s.Server)
	if err == nil {
		_, err = cl.Tunnel(ctx, t.account, t.id) // somebody may have deleted it there
	}
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return t, err
	}
	if err == nil && t.account != account {
		return t, core.Conflict(core.T("This domain is in another account at Cloudflare than the tunnel of this server.", "Bu alan adı, sunucunun tünelinden başka bir Cloudflare hesabında."))
	}
	if err != nil {
		log("› Cloudflare Tunnel")
		var i engine.Info
		_ = c.Call(ctx, "sys.info", struct{}{}, &i, nil)
		made, err := cl.MakeTunnel(ctx, account, strings.Trim(brand.Bin+"-"+i.Hostname+"-"+s.Account, "-")+"-"+core.Secret(4))
		if err != nil {
			return t, err
		}
		t = tunnelRow{account, made.ID}
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO tunnels (user, server, account, tunnel) VALUES (?1,?2,?3,?4) ON CONFLICT (user, server) DO UPDATE SET account = ?3, tunnel = ?4`, s.User, s.Server, t.account, t.id); err != nil {
			return t, err
		}
	}
	token, err := cl.TunnelToken(ctx, t.account, t.id)
	if err != nil {
		return t, err
	}
	return t, c.Call(ctx, "tunnel.put", map[string]string{"account": s.Account, "token": token}, nil, log)
}

// leadTunnel tells Cloudflare which names come through the tunnel. Without any name the tunnel goes away.
func (p *Panel) leadTunnel(ctx context.Context, user, server int64, account string) error {
	t, err := p.tunnelRow(ctx, user, server)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	cl, err := p.cloud(ctx, user)
	if err != nil {
		return err
	}
	zones, err := p.cloudZones(ctx, user, cl.client, false)
	if err != nil {
		return err
	}
	sites, err := p.cloudSites(ctx, user)
	if err != nil {
		return err
	}
	var plain, stars []string
	for _, s := range sites {
		if s.Server != server || !s.Cloud.Tunnel {
			continue
		}
		for _, n := range s.Names() {
			if zoneOf(zones, n).ID == "" {
				continue
			}
			if strings.HasPrefix(n, "*") {
				stars = append(stars, n) // the first that fits wins, so these come last
			} else {
				plain = append(plain, n)
			}
		}
	}
	if len(plain)+len(stars) > 0 {
		return cl.client.LeadTunnel(ctx, t.account, t.id, append(plain, stars...), tunnelService(account))
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "tunnel.put", map[string]string{"account": account, "token": ""}, nil, nil); err != nil && core.AsError(err).Code != "not_found" {
		return err
	}
	if err := cl.client.RemoveTunnel(ctx, t.account, t.id); err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `DELETE FROM tunnels WHERE user = ? AND server = ?`, user, server)
	return err
}

// cloudLock makes changes to one account at Cloudflare wait for each other.
func (p *Panel) cloudLock(user int64) func() {
	m, _ := p.locks.LoadOrStore(scopeCloud(user), &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

func (p *Panel) keepEdge(ctx context.Context, id int64, e Edge) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE sites SET cloud = ? WHERE id = ?`, string(raw), id)
	return err
}

// CloudSwitches is what the page of a site sends.
type CloudSwitches struct {
	Edge
	Only bool `json:"only"` // nobody else reaches the site
}

// SetSiteCloud changes what Cloudflare does for a site. It returns a task when that takes a while.
func (p *Panel) SetSiteCloud(ctx context.Context, u *User, id int64, change func(*CloudSwitches) error) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	in := CloudSwitches{s.Cloud, s.OnlyCloud}
	if err := change(&in); err != nil {
		return 0, err
	}
	if !slices.Contains(BrowserTimes, in.Browser) {
		return 0, core.Bad("browser", core.T("Choose one of the times.", "Sürelerden birini seçin."))
	}
	old := s.Cloud
	if in.Edge != old {
		cl, err := p.cloud(ctx, s.User)
		if err != nil {
			return 0, noCloud(err)
		}
		zones, err := p.cloudZones(ctx, s.User, cl.client, false)
		if err != nil {
			return 0, err
		}
		if zoneOf(zones, s.Domain).ID == "" {
			return 0, core.Conflict(core.Tf("%s is not in the linked Cloudflare account. Add the domain there first.", "%s, bağlı Cloudflare hesabında yok. Önce alan adını orada ekleyin.", s.Title()))
		}
	}
	if in.Static != old.Static || in.Pages != old.Pages || in.Browser != old.Browser && in.Static {
		next := old
		next.Static, next.Pages, next.Browser = in.Static, in.Pages, in.Browser
		err := func() error {
			defer p.cloudLock(s.User)()
			if err := p.keepEdge(ctx, id, next); err != nil {
				return err
			}
			if err := p.edge(ctx, s.User, s.Names()); err != nil {
				_ = p.keepEdge(context.WithoutCancel(ctx), id, old)
				return err
			}
			return nil
		}()
		if err != nil {
			return 0, err
		}
		p.Audit(ctx, u, "cloud.site", s.Domain)
		if err := p.purgeSite(ctx, &Site{Site: s.Site, User: s.User, Cloud: Edge{Static: true}}); err != nil {
			slog.Warn("the store of Cloudflare was not cleared", "site", s.Domain, "err", err)
		}
		s.Cloud, old = next, next
	} else if in.Browser != old.Browser {
		old.Browser = in.Browser
		s.Cloud = old
		if err := p.keepEdge(ctx, id, old); err != nil {
			return 0, err
		}
	}
	if in.Only != s.OnlyCloud {
		if in.Only && !in.Tunnel {
			if away := p.straight(ctx, &s); len(away) > 0 {
				return 0, core.Conflict(core.Tf("%s does not go through Cloudflare, so nobody could open it any more. Turn on the orange cloud first.", "%s Cloudflare üzerinden gelmiyor, bu yüzden kimse açamaz. Önce turuncu bulutu açın.", strings.Join(away, ", ")))
			}
		}
		if _, err := p.EditSite(ctx, u, id, func(x *Site) error { x.OnlyCloud = in.Only; return nil }); err != nil {
			return 0, err
		}
		s.OnlyCloud = in.Only
	}
	if in.Tunnel == old.Tunnel {
		return 0, nil
	}
	p.Audit(ctx, u, "cloud.tunnel", s.Domain+" "+map[bool]string{true: "on", false: "off"}[in.Tunnel])
	return p.Start(ctx, u, core.Tf("Tunnel for %s", "%s için tünel", s.Title()), siteLink(id)+"/cloudflare", func(ctx context.Context, log func(string)) error {
		defer p.cloudLock(s.User)()
		if in.Tunnel {
			return p.openTunnel(ctx, &s, log)
		}
		return p.closeTunnel(ctx, &s, log)
	})
}

func (p *Panel) openTunnel(ctx context.Context, s *Site, log func(string)) error {
	cl, err := p.cloud(ctx, s.User)
	if err != nil {
		return noCloud(err)
	}
	zones, err := p.cloudZones(ctx, s.User, cl.client, true)
	if err != nil {
		return err
	}
	if _, err := p.digTunnel(ctx, s, cl.client, zoneOf(zones, s.Domain).Account.ID, log); err != nil {
		return err
	}
	was := s.Cloud
	s.Cloud.Tunnel = true
	if err := p.keepEdge(ctx, s.ID, s.Cloud); err != nil {
		return err
	}
	err = p.leadTunnel(ctx, s.User, s.Server, s.Account)
	if err == nil {
		err = p.point(ctx, s, s.Names(), true, log)
	}
	if err != nil {
		ctx := context.WithoutCancel(ctx)
		s.Cloud = was
		_ = p.keepEdge(ctx, s.ID, was)
		_ = p.leadTunnel(ctx, s.User, s.Server, s.Account)
		return err
	}
	for _, n := range s.Names() {
		if zoneOf(zones, n).ID == "" {
			log(core.Tf("%s is not in the Cloudflare account, so it does not come through the tunnel.", "%s Cloudflare hesabında yok, tünelden gelmez.", n).EN)
		}
	}
	var t engine.Tunnel
	if c, err := p.Engine(ctx, s.Server); err == nil && c.Call(ctx, "tunnel.state", map[string]string{"account": s.Account}, &t, nil) == nil && !t.Up {
		return core.Conflict(core.Tf("The tunnel does not reach Cloudflare yet. It keeps trying. %s", "Tünel henüz Cloudflare'e ulaşamadı. Denemeyi sürdürüyor. %s", t.Why))
	}
	if s.Cert == "acme" && s.CertUntil == 0 {
		if err := p.certify(ctx, s, log); err != nil {
			log(core.AsError(err).Msg.EN)
		}
	}
	return nil
}

func (p *Panel) closeTunnel(ctx context.Context, s *Site, log func(string)) error {
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	s.Cloud.Tunnel = false
	if err := p.keepEdge(ctx, s.ID, s.Cloud); err != nil {
		return err
	}
	if len(p.outside(ctx, c)) > 0 {
		err = p.point(ctx, s, s.Names(), true, log)
	} else {
		log(core.T("The world cannot reach this server without the tunnel. The records are taken away.", "Dünya bu sunucuya tünelsiz ulaşamıyor. Kayıtlar kaldırılıyor.").EN)
		err = p.unpoint(ctx, s.User, s.Names())
	}
	return errors.Join(err, p.leadTunnel(ctx, s.User, s.Server, s.Account))
}

// straight are the names of a site whose visitors do not come through Cloudflare.
func (p *Panel) straight(ctx context.Context, s *Site) (out []string) {
	for _, n := range s.Names() {
		if strings.HasPrefix(n, "*") {
			continue
		}
		if c, z, ok := p.cloudFor(ctx, s.User, n); ok {
			if have, err := c.Named(ctx, z.ID, n); err == nil && slices.ContainsFunc(have, func(r cloudflare.Record) bool { return r.Address() && r.Proxied }) {
				continue
			}
			out = append(out, core.ShowDomain(n))
			continue
		}
		find, stop := context.WithTimeout(ctx, 5*time.Second)
		all, err := net.DefaultResolver.LookupHost(find, n)
		stop()
		if err != nil || !slices.ContainsFunc(all, engine.OfCloudflare) {
			out = append(out, core.ShowDomain(n))
		}
	}
	return out
}

// CloudSite is the page of a site about Cloudflare.
type CloudSite struct {
	On      bool           `json:"on"` // an account is linked
	Mine    bool           `json:"mine"`
	Names   []CloudName    `json:"names"`
	SSL     string         `json:"ssl,omitempty"`
	Zone    string         `json:"zone,omitempty"`
	Tunnel  *engine.Tunnel `json:"tunnel,omitempty"`
	Error   *core.Text     `json:"error,omitempty"`
	Times   []int          `json:"times"`
	Loop    bool           `json:"loop,omitempty"`    // http to here and https by force: visitors turn in circles
	Refused bool           `json:"refused,omitempty"` // strict, but the certificate here is not trusted
}

type CloudName struct {
	Name  string `json:"name"`
	State string `json:"state"` // tunnel, orange, grey, away, none, or other: not in the account
	Leads string `json:"leads,omitempty"`
}

func (p *Panel) CloudSite(ctx context.Context, u *User, s *Site) (out CloudSite) {
	out = CloudSite{Names: []CloudName{}, Times: BrowserTimes, Mine: s.User == u.ID}
	cl, err := p.cloud(ctx, s.User)
	if err != nil {
		return out
	}
	out.On = true
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	miss := func(err error) {
		if err != nil && out.Error == nil {
			m := core.AsError(err).Msg
			out.Error = &m
		}
	}
	zones, err := p.cloudZones(ctx, s.User, cl.client, false)
	miss(err)
	here, records := []string{}, map[string][]cloudflare.Record{}
	c, err := p.Engine(ctx, s.Server)
	if err == nil {
		var i engine.Info
		_ = c.Call(ctx, "sys.info", struct{}{}, &i, nil)
		here = i.IPs
	}
	for _, n := range s.Names() {
		x := CloudName{Name: n, State: "other"}
		z := zoneOf(zones, n)
		if z.ID != "" {
			if _, seen := records[z.ID]; !seen {
				r, err := cl.client.Records(ctx, z.ID)
				miss(err)
				records[z.ID] = r
			}
			x.State = "none"
			for _, r := range records[z.ID] {
				if r.Name != n || !r.Address() {
					continue
				}
				x.Leads = r.Content
				switch {
				case strings.HasSuffix(r.Content, ".cfargotunnel.com"):
					x.State = "tunnel"
				case r.Proxied:
					x.State = "orange"
				case len(here) > 0 && slices.Contains(here, r.Content) || r.Comment == brand.Name:
					x.State = "grey"
				default:
					x.State = "away"
				}
			}
			if n == s.Domain {
				out.Zone = z.Name
				out.SSL, err = cl.client.Setting(ctx, z.ID, "ssl")
				miss(err)
			}
		}
		out.Names = append(out.Names, x)
	}
	through := slices.ContainsFunc(out.Names, func(n CloudName) bool { return n.State == "orange" })
	out.Loop = through && s.ForceHTTPS && (out.SSL == "flexible" || out.SSL == "off")
	out.Refused = through && out.SSL == "strict" && s.CertUntil == 0 && s.Cert != "own"
	if s.Cloud.Tunnel && c != nil {
		var t engine.Tunnel
		if c.Call(ctx, "tunnel.state", map[string]string{"account": s.Account}, &t, nil) == nil {
			out.Tunnel = &t
		}
	}
	return out
}

// cloudNames follows a site whose names have changed. What fails here does not undo the change of the site.
func (p *Panel) cloudNames(ctx context.Context, s *Site, was []string, log func(string)) {
	if log == nil {
		log = func(string) {}
	}
	if _, err := p.cloud(ctx, s.User); err != nil {
		return
	}
	fresh := slices.DeleteFunc(s.Names(), func(n string) bool { return slices.Contains(was, n) })
	gone := slices.DeleteFunc(slices.Clone(was), func(n string) bool { return slices.Contains(s.Names(), n) })
	if len(fresh)+len(gone) == 0 {
		return
	}
	defer p.cloudLock(s.User)()
	err := p.unpoint(ctx, s.User, gone)
	if s.Cloud.Tunnel {
		err = errors.Join(err, p.leadTunnel(ctx, s.User, s.Server, s.Account))
	}
	if s.Cloud.Static || s.Cloud.Pages {
		err = errors.Join(err, p.edge(ctx, s.User, append(fresh, gone...)))
	}
	if err = errors.Join(err, p.point(ctx, s, fresh, false, log)); err != nil {
		slog.Warn("cloudflare did not follow", "site", s.Domain, "err", err)
		log(core.AsError(err).Msg.EN)
	}
}

// leaveCloud cleans up at Cloudflare after a site is gone.
func (p *Panel) leaveCloud(ctx context.Context, s *Site) {
	if _, err := p.cloud(ctx, s.User); err != nil {
		return
	}
	defer p.cloudLock(s.User)()
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer stop()
	err := p.unpoint(ctx, s.User, s.Names())
	if s.Cloud.Static || s.Cloud.Pages {
		err = errors.Join(err, p.edge(ctx, s.User, s.Names()))
	}
	if s.Cloud.Tunnel {
		err = errors.Join(err, p.leadTunnel(ctx, s.User, s.Server, s.Account))
	}
	if err != nil {
		slog.Warn("something of a deleted site is left at Cloudflare", "site", s.Domain, "err", err)
	}
}

// leaveAll does the same for all sites of somebody who goes.
func (p *Panel) leaveAll(ctx context.Context, user int64) {
	sites, err := p.cloudSites(ctx, user)
	if err != nil {
		return
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE sites SET cloud = '{}' WHERE user = ?`, user); err != nil {
		return
	}
	for _, s := range sites {
		p.leaveCloud(ctx, &s)
	}
}

// Test addresses

// TestAddress gives a site an address of Cloudflare for a while. It needs no account.
func (p *Panel) TestAddress(ctx context.Context, u *User, id int64, minutes int) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if minutes < 5 || minutes > 1440 {
		return 0, core.Bad("minutes", core.T("A test address can last from 5 minutes to one day.", "Test adresi 5 dakikadan bir güne kadar açık kalabilir."))
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "site.test", s.Domain)
	return p.Start(ctx, u, core.Tf("Test address for %s", "%s için test adresi", s.Title()), siteLink(id), func(ctx context.Context, log func(string)) error {
		var t engine.Test
		if err := c.Call(ctx, "tunnel.test", map[string]any{"id": id, "minutes": minutes}, &t, log); err != nil {
			return err
		}
		log("› " + t.Address)
		return nil
	})
}
