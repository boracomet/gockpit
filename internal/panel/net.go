package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// DNS

type Zone struct {
	ID      int64         `json:"id"`
	User    int64         `json:"user"`
	Owner   string        `json:"owner"`
	Server  int64         `json:"server"`
	Name    string        `json:"name"`
	DNSSEC  bool          `json:"dnssec"`
	Records []core.Record `json:"records"`
	next    int64
}

func (z *Zone) add(r core.Record) {
	r.ID = z.next
	z.next++
	z.Records = append(z.Records, r)
}

func scanZone(scan func(...any) error) (z Zone, err error) {
	var recs string
	if err = scan(&z.ID, &z.User, &z.Owner, &z.Server, &z.Name, &z.DNSSEC, &z.next, &recs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return z, err
	}
	return z, json.Unmarshal([]byte(recs), &z.Records)
}

const zoneCols = `SELECT id, user, (SELECT email FROM users WHERE id = zones.user), server, name, dnssec, next, records FROM zones WHERE `

func (p *Panel) Zones(ctx context.Context, u *User) ([]Zone, error) {
	where, args := p.below(u, "user")
	return store.Query(ctx, p.DB, scanZone, zoneCols+where+` ORDER BY name`, args...)
}

func (p *Panel) Zone(ctx context.Context, u *User, id int64) (Zone, error) {
	z, err := scanZone(p.DB.QueryRowContext(ctx, zoneCols+`id = ?`, id).Scan)
	if err == nil {
		_, err = p.Person(ctx, u, z.User)
	}
	return z, err
}

func (p *Panel) zoneByName(ctx context.Context, name string) (Zone, error) {
	return scanZone(p.DB.QueryRowContext(ctx, zoneCols+`name = ?`, name).Scan)
}

// NameServers are what customers enter where they bought their domain.
func (p *Panel) NameServers(ctx context.Context) []string {
	if s := strings.Fields(p.Setting(ctx, "nameservers")); len(s) > 0 {
		return s
	}
	return nil
}

func (p *Panel) AddZone(ctx context.Context, u *User, user int64, name string) (int64, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return 0, err
	}
	if name, err = core.Domain("domain", name); err != nil {
		return 0, err
	}
	if err := p.claim(ctx, p.DB, &t, -1, []string{"dns-check." + name}); err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return 0, err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return 0, err
	}
	z := Zone{Name: name, next: 1, Records: []core.Record{}}
	ns := p.NameServers(ctx)
	if len(ns) == 0 {
		ns = []string{"ns1." + name, "ns2." + name}
	}
	for _, n := range ns {
		z.add(core.Record{Name: "@", Type: "NS", Value: n})
	}
	for _, ip := range i.IPs {
		kind := "A"
		if strings.Contains(ip, ":") {
			kind = "AAAA"
		}
		for _, n := range append([]string{"@", "www", "mail"}, glue(ns, name)...) {
			z.add(core.Record{Name: n, Type: kind, Value: ip})
		}
	}
	raw, err := json.Marshal(z.Records)
	if err != nil {
		return 0, err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO zones (user, server, name, next, records) VALUES (?,?,?,?,?)`, t.ID, t.Server, name, z.next, string(raw))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, core.Bad("domain", core.T("This domain is already here.", "Bu alan adı zaten burada."))
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := p.pushDNS(ctx, t.Server); err != nil {
		_, _ = p.DB.ExecContext(ctx, `DELETE FROM zones WHERE id = ?`, id)
		return 0, err
	}
	p.Audit(ctx, u, "dns.add", name)
	var mail int64
	if p.DB.QueryRowContext(ctx, `SELECT id FROM mail_domains WHERE name = ?`, name).Scan(&mail) == nil {
		return id, p.MailToZone(ctx, u, mail)
	}
	return id, nil
}

// glue are the names of name servers that lie in the zone itself and so need an address there.
func glue(ns []string, zone string) (out []string) {
	for _, n := range ns {
		if short, ok := strings.CutSuffix(n, "."+zone); ok {
			out = append(out, short)
		}
	}
	return out
}

func (p *Panel) changeZone(ctx context.Context, u *User, id int64, action string, f func(z *Zone) error) error {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return err
	}
	defer p.lock(-1000 - z.Server)()
	old, err := json.Marshal(z.Records)
	if err != nil {
		return err
	}
	was, wasNext := z.DNSSEC, z.next
	if err := f(&z); err != nil {
		return err
	}
	if len(z.Records) > 2000 {
		return core.Conflict(core.T("A domain can have at most 2000 records.", "Bir alan adının en fazla 2000 kaydı olabilir."))
	}
	if _, err := engine.ZoneFile(core.Zone{Name: z.Name, Records: z.Records}); err != nil {
		return err
	}
	raw, err := json.Marshal(z.Records)
	if err != nil {
		return err
	}
	keep := func(records string, dnssec bool, next int64) error {
		_, err := p.DB.ExecContext(ctx, `UPDATE zones SET records = ?, dnssec = ?, next = ? WHERE id = ?`, records, dnssec, next, id)
		return err
	}
	if err := keep(string(raw), z.DNSSEC, z.next); err != nil {
		return err
	}
	if err := p.pushDNS(ctx, z.Server); err != nil {
		return errors.Join(err, keep(string(old), was, wasNext))
	}
	p.Audit(ctx, u, action, z.Name)
	return nil
}

func (p *Panel) SaveRecord(ctx context.Context, u *User, zone int64, r core.Record) error {
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	r.Value = strings.TrimSpace(r.Value)
	return p.changeZone(ctx, u, zone, "dns.record", func(z *Zone) error {
		r.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Name), "."))
		if r.Name == z.Name || r.Name == "" {
			r.Name = "@"
		}
		r.Name = strings.TrimSuffix(r.Name, "."+z.Name)
		if r.ID == 0 {
			z.add(r)
			return nil
		}
		i := slices.IndexFunc(z.Records, func(o core.Record) bool { return o.ID == r.ID })
		if i < 0 {
			return core.ErrNotFound
		}
		z.Records[i] = r
		return nil
	})
}

func (p *Panel) RemoveRecord(ctx context.Context, u *User, zone, id int64) error {
	return p.changeZone(ctx, u, zone, "dns.record_remove", func(z *Zone) error {
		z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool { return o.ID == id })
		return nil
	})
}

func (p *Panel) SetDNSSEC(ctx context.Context, u *User, zone int64, on bool) error {
	return p.changeZone(ctx, u, zone, "dns.dnssec", func(z *Zone) error { z.DNSSEC = on; return nil })
}

// DS is what the seller of the domain needs once DNSSEC is on.
func (p *Panel) DS(ctx context.Context, z Zone) (out []string, err error) {
	if !z.DNSSEC {
		return nil, nil
	}
	c, err := p.Engine(ctx, z.Server)
	if err != nil {
		return nil, err
	}
	return out, c.Call(ctx, "dns.ds", engine.Named{Name: z.Name}, &out, nil)
}

func (p *Panel) RemoveZone(ctx context.Context, u *User, id int64, confirm string) error {
	z, err := p.Zone(ctx, u, id)
	if err != nil {
		return err
	}
	if confirm != z.Name {
		return core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", z.Name))
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM zones WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "dns.remove", z.Name)
	return p.pushDNS(ctx, z.Server)
}

func (p *Panel) pushDNS(ctx context.Context, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	all, err := store.Query(ctx, p.DB, scanZone, zoneCols+`server = ? ORDER BY name`, server)
	if err != nil {
		return err
	}
	key := "dns:" + strconv.FormatInt(server, 10)
	if len(all) == 0 && p.Setting(ctx, key) == "" {
		return nil
	}
	zones := []core.Zone{}
	for _, z := range all {
		zones = append(zones, core.Zone{Name: z.Name, DNSSEC: z.DNSSEC, Records: z.Records})
	}
	if err := c.Call(ctx, "dns.apply", map[string]any{"zones": zones}, nil, nil); err != nil {
		return err
	}
	return p.SetSetting(ctx, key, "1")
}

// FTP

type FTP struct {
	ID    int64  `json:"id"`
	User  int64  `json:"user"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Owner string `json:"owner"`
}

func (p *Panel) FTPs(ctx context.Context, u *User) ([]FTP, error) {
	where, args := p.below(u, "f.user")
	return store.Query(ctx, p.DB, func(scan func(...any) error) (f FTP, err error) {
		return f, scan(&f.ID, &f.User, &f.Name, &f.Path, &f.Owner)
	}, `SELECT f.id, f.user, f.name, f.path, u.email FROM ftp f JOIN users u ON u.id = f.user WHERE `+where+` ORDER BY f.name`, args...)
}

func (p *Panel) AddFTP(ctx context.Context, u *User, user int64, name, password, path string) (string, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return "", err
	}
	if !t.ready {
		return "", core.Conflict(core.T("Add a site first.", "Önce bir site ekleyin."))
	}
	if err := p.room(ctx, &t, "ftp"); err != nil {
		return "", err
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if err := core.MailLocal(name); err != nil {
		return "", err
	}
	name = t.Account + "-" + strings.TrimPrefix(name, t.Account+"-")
	if path, err = core.PlainPath("path", path); err != nil {
		return "", err
	}
	if path == "." {
		path = "sites"
	}
	if err := p.checkPassword(password, t.Email, name); err != nil {
		return "", err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return "", err
	}
	hash := ""
	if err := c.Call(ctx, "sys.hash", map[string]string{"password": password}, &hash, nil); err != nil {
		return "", err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO ftp (user, name, hash, path) VALUES (?,?,?,?)`, t.ID, name, hash, path)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return "", core.Bad("name", core.T("This name is already taken.", "Bu ad zaten kullanılıyor."))
		}
		return "", err
	}
	if err := p.pushFTP(ctx, t.Server); err != nil {
		id, _ := res.LastInsertId()
		_, _ = p.DB.ExecContext(ctx, `DELETE FROM ftp WHERE id = ?`, id)
		return "", err
	}
	p.Audit(ctx, u, "ftp.add", name)
	return name, nil
}

func (p *Panel) RemoveFTP(ctx context.Context, u *User, id int64) error {
	var user int64
	if err := p.DB.QueryRowContext(ctx, `SELECT user FROM ftp WHERE id = ?`, id).Scan(&user); err != nil {
		return core.ErrNotFound
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM ftp WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "ftp.remove", "")
	return p.pushFTP(ctx, t.Server)
}

func (p *Panel) pushFTP(ctx context.Context, server int64) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	users, err := store.Query(ctx, p.DB, func(scan func(...any) error) (f core.FTPUser, err error) {
		return f, scan(&f.Name, &f.Hash, &f.Account, &f.Path)
	}, `SELECT f.name, f.hash, u.account, f.path FROM ftp f JOIN users u ON u.id = f.user WHERE u.server = ? AND u.suspended = 0`, server)
	if err != nil {
		return err
	}
	key := "ftp:" + strconv.FormatInt(server, 10)
	if len(users) == 0 && p.Setting(ctx, key) == "" {
		return nil
	}
	if err := c.Call(ctx, "ftp.apply", map[string]any{"users": users}, nil, nil); err != nil {
		return err
	}
	return p.SetSetting(ctx, key, "1")
}
