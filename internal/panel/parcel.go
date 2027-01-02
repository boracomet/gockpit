package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// private is what a parcel keeps for this panel only.
type private struct {
	Role     string `json:"role"`
	Password string `json:"password"`
	TOTP     string `json:"totp,omitempty"`
	Passkey  bool   `json:"passkey,omitempty"` // the second step was a passkey and nothing else; passkeys do not come back
	Note     string `json:"note,omitempty"`
}

// parcel collects what the panel knows about an account. With site it holds only what belongs to that site. planned
// leaves out the files and databases of sites whose owner wants no backups.
func (p *Panel) parcel(ctx context.Context, t *User, site int64, planned bool) (*core.Parcel, error) {
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return nil, err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return nil, err
	}
	out := &core.Parcel{Format: core.ParcelFormat, Version: brand.Version, Made: p.now(), Account: t.Account, IPs: i.IPs,
		Owner: core.ParcelOwner{Email: t.Email, Name: t.Name, Locale: t.Locale, Limits: t.Limits},
		Sites: []core.ParcelSite{}, Databases: []core.ParcelDB{}, Jobs: []core.Job{}, Zones: []core.Zone{}, Mail: []core.ParcelMail{}, FTP: []core.FTPUser{}, Keys: []core.ParcelKey{}}
	_ = p.DB.QueryRowContext(ctx, `SELECT name FROM plans WHERE id = ?`, t.Plan).Scan(&out.Owner.Plan)
	mine := private{Role: t.Role, Password: t.password, Note: t.Note, Passkey: t.Passkeys > 0 && !t.Phone}
	if t.Phone {
		if mine.TOTP, err = p.Box.Open(scopeTOTP(t.ID), t.totp); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(mine)
	if err != nil {
		return nil, err
	}
	out.Owner.Private = p.Box.Seal("parcel", string(raw))

	out.Owner.Limits.Shell, out.Owner.Extra, out.Owner.Shell = t.packed, t.Extra, t.Shell

	sites, err := store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE s.user = ? ORDER BY s.id`, t.ID)
	if err != nil {
		return nil, err
	}
	left := map[int64]bool{}
	for _, s := range sites {
		if site != 0 && s.ID != site {
			continue
		}
		files := s.Backup || !planned
		left[s.ID] = !files
		x := core.ParcelSite{Site: s.Site, Hook: s.hook, Commit: s.Commit, Backup: s.Backup, Files: files}
		var w core.ParcelWatch
		if err := p.DB.QueryRowContext(ctx, `SELECT every, path, word, slow FROM watches WHERE site = ?`, s.ID).Scan(&w.Every, &w.Path, &w.Word, &w.Slow); err == nil {
			x.Watch = &w
		}
		if s.Kind == core.KindContainer {
			x.Login = p.Setting(ctx, registryKey(s.ID))
		}
		out.Sites = append(out.Sites, x)
	}
	if site != 0 && len(out.Sites) == 0 {
		return nil, core.ErrNotFound
	}
	dbs, err := p.databases(ctx, "d.user = ?", t.ID)
	if err != nil {
		return nil, err
	}
	if err := p.withUsers(ctx, dbs); err != nil {
		return nil, err
	}
	for _, d := range dbs {
		if (site == 0 || d.Site == site) && !left[d.Site] {
			out.Databases = append(out.Databases, core.ParcelDB{Engine: d.Engine, Name: d.Name, User: d.Login, Site: d.Site, Users: d.Users})
		}
	}
	jobs, err := store.Query(ctx, p.DB, scanJob, jobCols+`j.user = ? ORDER BY j.id`, t.ID)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if site == 0 || j.Site == site {
			out.Jobs = append(out.Jobs, j.Job)
		}
	}
	if site != 0 {
		return out, nil
	}
	zones, err := store.Query(ctx, p.DB, scanZone, zoneCols+`user = ? ORDER BY name`, t.ID)
	if err != nil {
		return nil, err
	}
	for _, z := range zones {
		out.Zones = append(out.Zones, core.Zone{Name: z.Name, DNSSEC: z.DNSSEC, SOA: z.SOA, Records: z.Records})
	}
	mail, err := p.mailDomains(ctx, "user = ?", t.ID)
	if err != nil {
		return nil, err
	}
	for _, d := range mail {
		m := core.ParcelMail{Domain: d.Name, Boxes: []core.Mailbox{}, Aliases: []core.MailAlias{}}
		if m.Settings, err = p.packWays(ctx, &d); err != nil {
			return nil, err
		}
		for _, b := range d.Boxes {
			m.Boxes = append(m.Boxes, core.Mailbox{Address: b.Address, Hash: b.hash, Quota: b.Quota, Off: b.Off, Reply: b.Reply, Subject: b.Subject, Rules: b.MailRules, Kept: b.Kept})
		}
		for _, a := range d.Alias {
			m.Aliases = append(m.Aliases, core.MailAlias{From: a.From, To: a.To})
		}
		out.Mail = append(out.Mail, m)
	}
	if out.FTP, err = store.Query(ctx, p.DB, func(scan func(...any) error) (f core.FTPUser, err error) { return f, scan(&f.Name, &f.Hash, &f.Path) }, `SELECT name, hash, path FROM ftp WHERE user = ? ORDER BY id`, t.ID); err != nil {
		return nil, err
	}
	keys, err := p.Keys(ctx, t)
	for _, k := range keys {
		out.Keys = append(out.Keys, core.ParcelKey{Name: k.Name, Key: k.Key})
	}
	return out, err
}

// Pick says what comes back out of a backup.
type Pick struct {
	All       bool     `json:"all" form:"all"`
	Sites     []int64  `json:"sites" form:"sites"`         // their number in the backup
	Settings  bool     `json:"settings" form:"settings"`   // of these sites, with their jobs
	Content   bool     `json:"content" form:"content"`     // the files of these sites
	Databases []string `json:"databases" form:"databases"` // by name; with "site" all databases of these sites
	Boxes     []string `json:"boxes" form:"boxes"`
	Zones     []string `json:"zones" form:"zones"`
	Files     []string `json:"files" form:"files"` // single files and folders
}

func (k Pick) empty() bool {
	return !k.All && (len(k.Sites) == 0 || !k.Settings && !k.Content && !slices.Contains(k.Databases, "site")) && !slices.ContainsFunc(k.Databases, func(s string) bool { return s != "site" }) && len(k.Boxes)+len(k.Zones)+len(k.Files) == 0
}

// Restore brings back what was picked. An account that is gone is made again, which only people who look after it may.
func (p *Panel) Restore(ctx context.Context, u *User, vault, place int64, id string, k Pick) (int64, error) {
	v, s, src, _, err := p.source(ctx, u, vault, place, id)
	if err != nil {
		return 0, err
	}
	if k.empty() {
		return 0, core.Bad("what", core.T("Choose what to bring back.", "Neyin geri geleceğini seçin."))
	}
	if v.User == 0 && (!k.All || s.Site != 0) {
		return 0, core.Conflict(core.T("This account is gone. Bring back the whole account first.", "Bu hesap silinmiş. Önce hesabın tamamını geri getirin."))
	}
	if s.Site != 0 && k.All {
		k = Pick{Sites: []int64{s.Site}, Settings: true, Content: true, Databases: []string{"site"}}
	}
	if err := u.mayBring(&s, &k); err != nil {
		return 0, err
	}
	link := "/backups"
	if v.User != 0 && v.User != u.ID {
		link += "?user=" + itoa(v.User)
	}
	p.Audit(ctx, u, "backup.restore", v.Account+" "+time.Unix(s.At, 0).Format("2006-01-02 15:04"))
	return p.start(ctx, u, core.Tf("Restore %s", "%s geri yükleniyor", v.Account), link, 24*time.Hour, func(ctx context.Context, log func(string)) error {
		return p.restore(ctx, u, &v, src, k, log)
	})
}

func (p *Panel) restore(ctx context.Context, u *User, v *Vault, src engine.Source, k Pick, log func(string)) error {
	c, err := p.Engine(ctx, v.Server)
	if err != nil {
		return err
	}
	var parcel core.Parcel
	if err := c.Call(ctx, "vault.parcel", src, &parcel, nil); err != nil {
		return err
	}
	if v.User == 0 {
		t, err := p.reviveUser(ctx, u, v, &parcel, log)
		if err != nil {
			return err
		}
		v.User = t.ID
	}
	t, err := p.user(ctx, p.DB, v.User)
	if err != nil {
		return err
	}
	return p.bringBack(ctx, &back{u: u, t: t, c: c, src: src, parcel: parcel, pick: k, log: log})
}

// reviveUser makes the person again a backup belongs to, with the password and the limits they had.
func (p *Panel) reviveUser(ctx context.Context, u *User, v *Vault, a *core.Parcel, log func(string)) (n User, err error) {
	if !u.Staff() {
		return n, core.ErrDenied
	}
	var mine private
	if plain, err := p.Box.Open("parcel", a.Owner.Private); err != nil {
		return n, err
	} else if err := json.Unmarshal([]byte(plain), &mine); err != nil {
		return n, err
	}
	if mine.Role != Customer && u.Role != Admin {
		return n, core.ErrDenied
	}
	if mine.Role == Admin {
		if err := byHand(u); err != nil {
			return n, err
		}
	}
	if mine.Passkey { // the password alone must not open what needed more before
		if mine.Password, err = p.hasher.Hash(ctx, core.Password()); err != nil {
			return n, err
		}
		log("! " + core.Tf("%s signed in with a passkey, which does not come back. Send them a link for a new password.", "%s geçiş anahtarıyla giriyordu, o geri gelmez. Yeni parola için bir bağlantı gönderin.", a.Owner.Email).In(u.Locale))
	}
	parent := v.Parent
	if parent == 0 {
		parent = u.ID
	}
	var plan any
	var planID int64
	if p.DB.QueryRowContext(ctx, `SELECT id FROM plans WHERE name = ? AND role = ? AND (owner = ? OR owner IN (SELECT id FROM users WHERE role = 'admin')) ORDER BY id LIMIT 1`, a.Owner.Plan, mine.Role, parent).Scan(&planID) == nil {
		plan = planID
	}
	raw, err := json.Marshal(a.Owner.Limits)
	if err != nil {
		return n, err
	}
	extra, err := json.Marshal(a.Owner.Extra)
	if err != nil {
		return n, err
	}
	if a.Owner.Shell != "on" && a.Owner.Shell != "off" {
		a.Owner.Shell = ""
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if mine.Role == Customer {
			if err := p.promise(ctx, tx, parent, 0, a.Owner.Limits); err != nil {
				return err
			}
		}
		id, err := store.Next(ctx, p.DB, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO users (id, role, parent, email, name, password, changed, locale, plan, limits, extra, shell, server, account, note, created) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, mine.Role, parent, a.Owner.Email, a.Owner.Name, mine.Password, p.now(), a.Owner.Locale, plan, string(raw), string(extra), a.Owner.Shell, v.Server, v.Account, mine.Note, p.now())
		if err != nil {
			if strings.Contains(err.Error(), "users.email") {
				return core.Conflict(core.Tf("Somebody else uses the address %s now. Change it there first.", "%s adresini artık başka biri kullanıyor. Önce orada değiştirin.", a.Owner.Email))
			}
			return err
		}
		if mine.TOTP != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET totp = ?, totp_on = 1 WHERE id = ?`, p.Box.Seal(scopeTOTP(id), mine.TOTP), id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE vaults SET user = ?, gone = 0 WHERE id = ?`, id, v.ID); err != nil {
			return err
		}
		n, err = p.user(ctx, tx, id)
		return err
	})
	if err == nil {
		log("› " + n.Email)
		p.Audit(ctx, u, "person.add", mine.Role+" "+n.Email)
	}
	return n, err
}

// back is one restore.
type back struct {
	u      *User
	t      User
	c      *wire.Client
	src    engine.Source
	parcel core.Parcel
	pick   Pick
	fresh  bool // the numbers in the parcel come from another panel
	log    func(string)
	bad    int
	off    []int64         // sites whose image did not come
	ids    map[int64]int64 // the number of a site in the backup and here
}

// call adds the place of the backup to a request.
func (b *back) call(ctx context.Context, op string, in map[string]any) error {
	in["place"], in["name"], in["secret"], in["snap"], in["stage"] = b.src.Place, b.src.Name, b.src.Secret, b.src.Snap, b.src.Stage
	return b.c.Call(ctx, op, in, nil, b.log)
}

// step does one part. A part that fails does not stop the others.
func (b *back) step(ctx context.Context, what string, err error) bool {
	if err == nil {
		return true
	}
	b.bad++
	b.log("! " + what + ": " + core.AsError(err).Msg.In(b.u.Locale))
	return false
}

var errPartly = &core.Error{Status: 500, Code: "partly", Msg: core.T("Not everything came back. The log says what is missing.", "Her şey geri gelmedi. Neyin eksik olduğu günlükte yazıyor.")}

// bringBack writes a backup into the panel and onto the server. The order matters: first the account, then keys and
// certificates, then what uses them.
func (p *Panel) bringBack(ctx context.Context, b *back) error {
	defer p.lockAccount(b.t.ID)()
	if t, err := p.user(ctx, p.DB, b.t.ID); err != nil {
		return err
	} else if t.Server != b.t.Server {
		return core.Conflict(core.T("The account has moved to another server in the meantime. Try again.", "Hesap bu arada başka bir sunucuya taşındı. Yeniden deneyin."))
	}
	b.ids = map[int64]int64{}
	defer func() { // what Cloudflare keeps of the pages is older than what came back, or newer
		if sites, err := p.cloudSites(ctx, b.t.ID); err == nil {
			for _, s := range sites {
				p.stale(s)
			}
		}
	}()
	var i engine.Info
	if err := b.c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return err
	}
	if !i.Ready {
		b.log("› " + i.OS)
		if err := b.c.Call(ctx, "sys.setup", struct{}{}, nil, b.log); err != nil {
			return err
		}
	}
	a, k := &b.parcel, &b.pick
	if k.All {
		k.Settings, k.Content = true, true
	}
	var sites []core.ParcelSite
	for _, s := range a.Sites {
		if k.All || slices.Contains(k.Sites, s.ID) {
			sites = append(sites, s)
		}
	}
	var dbs []core.ParcelDB
	for _, d := range a.Databases {
		if k.All || slices.Contains(k.Databases, d.Name) || slices.Contains(k.Databases, "site") && d.Site != 0 && slices.Contains(k.Sites, d.Site) {
			dbs = append(dbs, d)
		}
	}
	var zones []core.Zone
	for _, z := range a.Zones {
		if k.All || slices.Contains(k.Zones, z.Name) {
			zones = append(zones, z)
		}
	}
	var mail []core.ParcelMail
	for _, m := range a.Mail {
		if !k.All {
			m.Aliases = nil
			m.Boxes = slices.DeleteFunc(slices.Clone(m.Boxes), func(x core.Mailbox) bool { return !slices.Contains(k.Boxes, x.Address) })
		}
		if k.All || len(m.Boxes) > 0 {
			mail = append(mail, m)
		}
	}
	need := []string{}
	for _, d := range dbs {
		need = append(need, d.Engine)
	}
	if len(mail) > 0 {
		need = append(need, "mail")
	}
	if len(zones) > 0 {
		need = append(need, "dns")
	}
	if k.All && len(a.FTP) > 0 {
		need = append(need, "ftp")
	}
	if len(need) > 0 {
		if err := b.c.Call(ctx, "vault.need", map[string]any{"names": slices.Compact(slices.Sorted(slices.Values(need)))}, nil, b.log); err != nil {
			return err
		}
	}
	if k.All {
		for _, x := range a.Keys {
			if key, err := core.SSHKey(x.Key); err == nil {
				if _, err := p.DB.ExecContext(ctx, `INSERT INTO keys (user, name, key) SELECT ?1, ?2, ?3 WHERE NOT EXISTS (SELECT 1 FROM keys WHERE user = ?1 AND key = ?3)`, b.t.ID, x.Name, key); err != nil {
					return err
				}
			}
		}
	}
	// The password for SFTP is set to one nobody knows. The old one comes back with the keys below.
	if k.All && !b.fresh || !b.t.ready {
		if err := p.applyAccount(ctx, b.t.ID, core.Password()); err != nil {
			return err
		}
	}
	for n := range sites {
		if !k.Settings && !k.All {
			if _, err := p.backSite(ctx, b, &sites[n], false); err != nil { // only its number
				return err
			}
			continue
		}
		id, err := p.backSite(ctx, b, &sites[n], true)
		if err == nil {
			err = p.backRegistry(ctx, b, &sites[n], id)
		}
		if b.step(ctx, sites[n].Domain, err) {
			b.ids[sites[n].ID] = id
		}
	}
	names := func() (m, z []string) {
		for _, x := range mail {
			m = append(m, x.Domain)
		}
		for _, x := range zones {
			z = append(z, x.Name)
		}
		return m, z
	}
	m, z := names()
	meta := map[string]int64{}
	if k.Settings {
		for old, id := range b.ids {
			meta[itoa(old)] = id
		}
	}
	if k.All || len(meta)+len(m)+len(z) > 0 {
		b.step(ctx, core.T("Keys and certificates", "Anahtarlar ve sertifikalar").In(b.u.Locale), b.call(ctx, "vault.meta", map[string]any{"account": b.t.Account, "shadow": k.All && !b.fresh, "sites": meta, "mail": m, "zones": z}))
	}
	if k.Settings {
		for _, s := range sites {
			if id := b.ids[s.ID]; id != 0 {
				b.log("› " + s.Domain)
				if err := p.applySaved(ctx, b, id); !b.step(ctx, s.Domain, err) {
					delete(b.ids, s.ID)
				}
			}
		}
	}
	if k.Content && !k.Settings {
		p.backImages(ctx, b, sites)
	}
	p.backFiles(ctx, b, sites)
	for _, d := range dbs {
		b.log("› " + d.Name)
		b.step(ctx, d.Name, p.backDB(ctx, b, d))
	}
	if k.Settings && len(b.ids) > 0 {
		b.step(ctx, core.T("Scheduled jobs", "Zamanlanmış işler").In(b.u.Locale), p.backJobs(ctx, b))
	}
	for _, s := range sites {
		if id := b.ids[s.ID]; id != 0 && !slices.Contains(b.off, id) && (s.Kind == core.KindPHP || s.Kind.App()) && !s.App.Stopped && !b.t.Suspended && !b.t.Over {
			b.step(ctx, s.Domain, b.c.Call(ctx, "site.do", map[string]any{"id": id, "do": "restart"}, nil, b.log))
		}
	}
	if len(zones) > 0 {
		b.log("› DNS")
		b.step(ctx, "DNS", p.backZones(ctx, b, zones, i.IPs))
	}
	if len(mail) > 0 {
		b.log("› " + core.T("E-mail", "E-posta").In(b.u.Locale))
		b.step(ctx, core.T("E-mail", "E-posta").In(b.u.Locale), p.backMail(ctx, b, mail))
	}
	if k.All && len(a.FTP) > 0 {
		b.step(ctx, "FTP", p.backFTP(ctx, b))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b.bad > 0 {
		return errPartly
	}
	return nil
}

// backSite finds the site of a backup in the panel. write also puts its old settings there, or makes it again.
func (p *Panel) backSite(ctx context.Context, b *back, s *core.ParcelSite, write bool) (int64, error) {
	old, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.user = ?1 AND (s.id = ?2 AND ?4 = 0 OR s.domain = ?3) ORDER BY s.id <> ?2 LIMIT 1`, b.t.ID, s.ID, s.Domain, b.fresh).Scan)
	there := err == nil
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return 0, err
	}
	if !write {
		if there {
			b.ids[s.ID] = old.ID
			return old.ID, nil
		}
		return 0, core.Conflict(core.Tf("%s is not there any more. Bring back its settings as well.", "%s artık yok. Ayarlarını da geri getirin.", s.Domain))
	}
	spec := s.Site
	spec.ID, spec.Account, spec.Behind = max(old.ID, 1), b.t.Account, old.Behind
	spec.Suspended, spec.Over = b.t.Suspended || b.t.Over, b.t.Over && !b.t.Suspended
	if there {
		spec.Dir = old.Dir
	} else if b.u.Role == Customer || b.fresh {
		if err := p.room(ctx, &b.t, "domains"); err != nil {
			return 0, err
		}
	}
	if spec.Kind.App() && !b.t.Limits.Apps {
		return 0, core.Conflict(core.T("The package of this account has no Node.js, Python or other programs.", "Bu hesabın paketinde Node.js, Python ve diğer programlar yok."))
	}
	if b.u.Role != Admin {
		spec.Nginx = old.Nginx
	}
	if err := spec.Clean(); err != nil {
		return 0, err
	}
	if err := p.rules(ctx, b.u, &old.Site, &spec); err != nil {
		return 0, err
	}
	var last int64
	if err := b.c.Call(ctx, "site.last", struct{}{}, &last, nil); err != nil {
		return 0, err
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if err := p.reclaim(ctx, tx, b, old.ID, slices.DeleteFunc(spec.Names(), func(n string) bool { return there && slices.Contains(old.Names(), n) })); err != nil {
			return err
		}
		if !there {
			var taken int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sites WHERE id = ?`, s.ID).Scan(&taken); err != nil {
				return err
			}
			same := taken == 0 && !b.fresh // then its folder of logs and settings is found again
			if !same {
				spec.App.Port = 0
				if err := store.After(ctx, p.DB, tx, "sites", last); err != nil {
					return err
				}
			}
			hook := s.Hook
			if len(hook) < 20 || b.fresh {
				hook = core.Secret(20)
			}
			if same { // a number that was given is not counted by itself
				if _, err := tx.ExecContext(ctx, `INSERT INTO sites (id, user, server, domain, spec, hook, version, backup, created) VALUES (?,?,?,?,'',?,?,?,?)`, s.ID, b.t.ID, b.t.Server, spec.Domain, hook, s.Commit, s.Backup, p.now()); err != nil {
					return err
				}
				spec.ID = s.ID
				if err := store.After(ctx, p.DB, tx, "sites", s.ID); err != nil {
					return err
				}
				return keepSpec(ctx, tx, &spec)
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO sites (user, server, domain, spec, hook, version, backup, created) VALUES (?,?,?,'',?,?,?,?)`, b.t.ID, b.t.Server, spec.Domain, hook, s.Commit, s.Backup, p.now())
			if err != nil {
				return err
			}
			if spec.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		}
		return keepSpec(ctx, tx, &spec)
	})
	if err == nil && s.Watch != nil {
		if err := p.SetWatch(ctx, b.u, spec.ID, func(w *Watch) {
			w.Every, w.Path, w.Word, w.Slow = s.Watch.Every, s.Watch.Path, s.Watch.Word, s.Watch.Slow
		}); err != nil {
			slog.Warn("the watch did not come back", "site", spec.ID, "err", err)
		}
	}
	return spec.ID, err
}

// reclaim is claim for what comes back. A backup of this panel proves that the account had these names, so an
// administrator may bring them back even if the domain above belongs to somebody else by now. A name in use stays taken.
func (p *Panel) reclaim(ctx context.Context, tx *sql.Tx, b *back, site int64, names []string) error {
	if b.u.Role != Admin || b.fresh {
		return p.claim(ctx, tx, &b.t, site, names)
	}
	for _, n := range names {
		var other int64
		err := tx.QueryRowContext(ctx, `SELECT site FROM names WHERE name = ? AND site <> ?`, n, site).Scan(&other)
		if err == nil {
			return core.Bad("domain", core.Tf("%s already belongs to a site on this panel.", "%s bu paneldeki bir siteye ait.", core.ShowDomain(n)))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// applySaved tells the server about a site whose settings came back.
func (p *Panel) applySaved(ctx context.Context, b *back, id int64) error {
	s, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, id).Scan)
	if err != nil {
		return err
	}
	if err := p.sendSite(ctx, s.Server, &s.Site, b.log); err != nil {
		if s.Kind == core.KindContainer {
			return p.withoutImage(ctx, b, &s, err)
		}
		return err
	}
	p.cloudNames(ctx, &s, nil, b.log)
	return nil
}

// backFiles brings back the files of sites, or single files.
func (p *Panel) backFiles(ctx context.Context, b *back, sites []core.ParcelSite) {
	k := b.pick
	if k.All && !b.fresh {
		clean := []string{}
		for _, s := range sites {
			if b.ids[s.ID] != 0 && s.Files {
				clean = append(clean, "sites/"+s.Dir)
			}
		}
		b.step(ctx, core.T("Files", "Dosyalar").In(b.u.Locale), b.call(ctx, "vault.files", map[string]any{"account": b.t.Account, "from": ".", "to": ".", "clean": clean}))
		return
	}
	if k.Content {
		for _, s := range sites {
			var spec string
			var now core.Site
			err := p.DB.QueryRowContext(ctx, `SELECT spec FROM sites WHERE id = ?`, b.ids[s.ID]).Scan(&spec)
			if err == nil {
				err = json.Unmarshal([]byte(spec), &now)
			}
			if err == nil && s.Files {
				err = b.call(ctx, "vault.files", map[string]any{"account": b.t.Account, "from": "sites/" + s.Dir, "to": "sites/" + now.Dir, "clean": []string{"sites/" + now.Dir}})
			}
			if !errors.Is(err, sql.ErrNoRows) {
				b.step(ctx, s.Domain, err)
			}
		}
	}
	for _, f := range k.Files {
		b.step(ctx, f, b.call(ctx, "vault.files", map[string]any{"account": b.t.Account, "from": f, "to": f}))
	}
}

func (p *Panel) backDB(ctx context.Context, b *back, d core.ParcelDB) error {
	name, login := d.Name, d.User
	if !strings.HasPrefix(name, b.t.Account+"_") || login != "" && !strings.HasPrefix(login, b.t.Account+"_") {
		return core.ErrDenied
	}
	if login == "" {
		login = name
	}
	defer p.turn("datausers:" + itoa(b.t.ID))()
	var owner, id int64
	err := p.DB.QueryRowContext(ctx, `SELECT id, user, login FROM databases WHERE server = ? AND engine = ? AND name = ?`, b.t.Server, d.Engine, name).Scan(&id, &owner, &login)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	there := err == nil
	if there && owner != b.t.ID {
		return core.ErrDenied
	}
	if !there && (b.u.Role == Customer || b.fresh) {
		if err := p.room(ctx, &b.t, "databases"); err != nil {
			return err
		}
	}
	if !there { // the name may belong to a user of another database now
		if yes, err := p.extraNamed(ctx, b.t.Server, d.Engine, login); err != nil {
			return err
		} else if yes {
			return core.Conflict(core.Tf("The name %s belongs to a user of another database now. Delete that user first.", "%s adı artık başka bir veritabanının kullanıcısına ait. Önce o kullanıcıyı silin.", login))
		}
	}
	users, err := p.backUsers(ctx, b, d, id, login)
	if err != nil {
		return err
	}
	if err := b.call(ctx, "vault.database", map[string]any{"from": d.File(), "fromuser": d.User, "to": engine.Database{Engine: d.Engine, Account: b.t.Account, Name: name, User: login}, "users": users}); err != nil {
		return err
	}
	keep := func(tx *sql.Tx, id int64) error {
		for _, x := range users {
			if _, err := tx.ExecContext(ctx, `INSERT INTO database_users (database, name, only_read, created) VALUES (?,?,?,?) ON CONFLICT (database, name) DO UPDATE SET only_read = excluded.only_read`, id, x.Name, x.Read, p.now()); err != nil {
				return err
			}
		}
		return nil
	}
	if there {
		return store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return keep(tx, id) })
	}
	var site any
	if id := b.ids[d.Site]; id != 0 {
		site = id
	} else if d.Site != 0 && !b.fresh {
		var n int64
		if p.DB.QueryRowContext(ctx, `SELECT id FROM sites WHERE id = ? AND user = ?`, d.Site, b.t.ID).Scan(&n) == nil {
			site = n
		}
	}
	return store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO databases (user, server, site, engine, name, login, created) VALUES (?,?,?,?,?,?,?)`, b.t.ID, b.t.Server, site, d.Engine, name, login, p.now())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return keep(tx, id)
	})
}

// backJobs puts the scheduled jobs of the sites that came back in place of those they have now.
func (p *Panel) backJobs(ctx context.Context, b *back) error {
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		for _, id := range b.ids {
			if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE site = ?`, id); err != nil {
				return err
			}
		}
		for _, j := range b.parcel.Jobs {
			if id := b.ids[j.Site]; id != 0 {
				if _, err := tx.ExecContext(ctx, `INSERT INTO jobs (user, site, whenever, command, off) VALUES (?,?,?,?,?)`, b.t.ID, id, j.When, j.Command, j.Off); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return p.pushJobs(ctx, &b.t)
}

// backZones writes DNS zones. Records that led to the server the backup was made on lead to this one.
func (p *Panel) backZones(ctx context.Context, b *back, zones []core.Zone, now []string) error {
	change := newAddresses(b.parcel.IPs, now)
	for _, z := range zones {
		if b.fresh { // it comes from another panel, whose name servers it leaves
			own, err := p.ownServers(ctx, &b.t, z.Name)
			if err != nil {
				b.step(ctx, z.Name, err)
				continue
			}
			z.Records = slices.Concat(own, slices.DeleteFunc(slices.Clone(z.Records), func(r core.Record) bool {
				return r.Type != "TXT" && slices.ContainsFunc(own, func(o core.Record) bool { return o.Name != "@" && o.Name == r.Name })
			}))
		}
		if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
			var id, owner int64
			err := tx.QueryRowContext(ctx, `SELECT id, user FROM zones WHERE name = ?`, z.Name).Scan(&id, &owner)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && owner != b.t.ID {
				return core.Bad("domain", core.Tf("%s already belongs to somebody on this panel.", "%s bu panelde başka birine ait.", core.ShowDomain(z.Name)))
			}
			if err != nil {
				if err := p.reclaim(ctx, tx, b, -1, []string{"dns-check." + z.Name}); err != nil {
					return err
				}
			}
			next := int64(1)
			recs := []core.Record{}
			for _, r := range z.Records {
				r.Value = change(r.Value)
				if r.ID < next || b.fresh {
					r.ID = next
				}
				next = r.ID + 1
				recs = append(recs, r)
			}
			_, err = dns.File(core.Zone{Name: z.Name, SOA: z.SOA, Records: recs}, nil)
			if err == nil && b.fresh {
				err = dns.Fits(z.Name, recs)
			}
			if err != nil {
				return err
			}
			raw, err := json.Marshal(recs)
			if err != nil {
				return err
			}
			soa := []byte{}
			if z.SOA != nil {
				if soa, err = json.Marshal(z.SOA); err != nil {
					return err
				}
			}
			if id != 0 {
				_, err = tx.ExecContext(ctx, `UPDATE zones SET dnssec = ?, next = ?, records = ?, soa = ? WHERE id = ?`, z.DNSSEC, next, string(raw), string(soa), id)
			} else {
				_, err = tx.ExecContext(ctx, `INSERT INTO zones (user, server, name, dnssec, next, records, soa) VALUES (?,?,?,?,?,?,?)`, b.t.ID, b.t.Server, z.Name, z.DNSSEC, next, string(raw), string(soa))
			}
			return err
		}); err != nil {
			b.step(ctx, z.Name, err)
		}
	}
	return p.pushDNS(ctx, b.t.Server)
}

// newAddresses replaces the addresses of one server by those of another one, also inside the text of SPF records.
func newAddresses(old, now []string) func(string) string {
	first := func(all []string, six bool) string {
		for _, a := range all {
			if strings.Contains(a, ":") == six {
				return a
			}
		}
		return ""
	}
	swap := map[string]string{}
	for _, a := range old {
		if to := first(now, strings.Contains(a, ":")); to != "" && !slices.Contains(now, a) {
			swap[a] = to
		}
	}
	return func(v string) string {
		if to, ok := swap[v]; ok {
			return to
		}
		if !strings.HasPrefix(v, "v=spf1 ") {
			return v
		}
		words := []string{}
		for _, w := range strings.Fields(v) {
			for _, kind := range []string{"ip4:", "ip6:"} {
				if ip, ok := strings.CutPrefix(w, kind); ok && swap[ip] != "" {
					w = kind + swap[ip]
				}
			}
			if !slices.Contains(words, w) {
				words = append(words, w)
			}
		}
		return strings.Join(words, " ")
	}
}

func (p *Panel) backMail(ctx context.Context, b *back, mail []core.ParcelMail) error {
	var boxes, lists []string
	if b.fresh {
		// A mailbox whose password nobody knows gets one nobody can guess, until its owner sets a new one.
		for n := range mail {
			mail[n].Boxes = slices.Clone(mail[n].Boxes)
			for i := range mail[n].Boxes {
				if x := &mail[n].Boxes[i]; x.Hash == "" {
					if err := b.c.Call(ctx, "sys.hash", map[string]string{"password": core.Password()}, &x.Hash, nil); err != nil {
						return err
					}
				}
			}
		}
	}
	err := func() error {
		defer p.lock(-b.t.Server)()
		for _, m := range mail {
			m = p.mayBringMail(ctx, b, m)
			all, out := p.opens(ctx, b.u, b.t.ID, "@"+m.Domain), p.sendsAs(ctx, b.u, m.Domain)
			// Nothing of an earlier owner of the domain may be left, or it would lie in the new mailboxes.
			n := 0
			err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM mail_domains WHERE name = ?`, m.Domain).Scan(&n)
			if err == nil && n == 0 {
				err = p.wipeMail(ctx, b.t.Server, nil, []string{m.Domain})
			}
			if !b.step(ctx, m.Domain, err) {
				continue
			}
			err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
				var id, owner int64
				err := tx.QueryRowContext(ctx, `SELECT id, user FROM mail_domains WHERE name = ?`, m.Domain).Scan(&id, &owner)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err == nil && owner != b.t.ID {
					return core.Bad("domain", core.Tf("%s already belongs to somebody on this panel.", "%s bu panelde başka birine ait.", core.ShowDomain(m.Domain)))
				}
				if err != nil {
					if err := p.reclaim(ctx, tx, b, -1, []string{"mail-check." + m.Domain}); err != nil {
						return err
					}
					res, err := tx.ExecContext(ctx, `INSERT INTO mail_domains (user, server, name, created) VALUES (?,?,?,?)`, b.t.ID, b.t.Server, m.Domain, p.now())
					if err != nil {
						return err
					}
					if id, err = res.LastInsertId(); err != nil {
						return err
					}
				}
				var now domainSettings
				if err := p.readSettings(ctx, tx, id, &now); err != nil {
					return err
				}
				lists := taken(m.Domain, now.Lists)
				for _, a := range m.Boxes {
					if lists[a.Address] {
						return core.Bad("name", core.Tf("The address %s is a mailing list now. Delete it first.", "%s adresi artık bir e-posta listesi. Önce onu silin.", a.Address))
					}
				}
				m.Aliases = slices.DeleteFunc(m.Aliases, func(a core.MailAlias) bool { return lists[a.From] })
				for _, x := range m.Boxes {
					if !strings.HasSuffix(x.Address, "@"+m.Domain) {
						return core.ErrDenied
					}
					if _, err := tx.ExecContext(ctx, `DELETE FROM mail_aliases WHERE address = ? AND domain = ?`, x.Address, id); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `INSERT INTO mailboxes (user, domain, address, hash, quota, off, reply, subject) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)
						ON CONFLICT (address) DO UPDATE SET hash = ?4, quota = ?5, off = ?6, reply = ?7, subject = ?8`, b.t.ID, id, x.Address, x.Hash, x.Quota, x.Off, x.Reply, x.Subject); err != nil {
						return err
					}
					if m.Settings == nil {
						continue // the backup does not say anything about rules
					}
					rules := BoxRules{MailRules: x.Rules, Kept: x.Kept}
					if err := rules.Check(); err != nil {
						return err
					}
					raw, err := json.Marshal(rules)
					if err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `UPDATE mailboxes SET settings = ? WHERE address = ?`, string(raw), x.Address); err != nil {
						return err
					}
				}
				for _, x := range m.Aliases {
					if !strings.HasSuffix(x.From, "@"+m.Domain) {
						return core.ErrDenied
					}
					if _, err := tx.ExecContext(ctx, `INSERT INTO mail_aliases (user, domain, address, goes) SELECT ?1, ?2, ?3, ?4 WHERE NOT EXISTS (SELECT 1 FROM mailboxes WHERE address = ?3) ON CONFLICT (address) DO UPDATE SET goes = ?4`, b.t.ID, id, x.From, strings.Join(x.To, " ")); err != nil {
						return err
					}
				}
				if m.Settings != nil && b.pick.All {
					return p.backWays(ctx, tx, b, id, &m, all, out)
				}
				return nil
			})
			if !b.step(ctx, m.Domain, err) {
				continue
			}
			for _, x := range m.Boxes {
				boxes = append(boxes, x.Address)
			}
			if m.Settings != nil && b.pick.All {
				for _, l := range m.Settings.Lists {
					lists = append(lists, l.Name+"@"+m.Domain)
				}
			}
		}
		return p.pushMail(ctx, b.t.Server)
	}()
	if err != nil {
		return err
	}
	for _, a := range boxes {
		b.log("› " + a)
		b.step(ctx, a, b.call(ctx, "vault.mail", map[string]any{"from": a, "to": a}))
	}
	if !b.fresh && len(boxes)+len(lists) > 0 {
		what := core.T("Mailing lists, calendars, contacts and settings of webmail", "E-posta listeleri, takvimler, kişiler ve web posta ayarları").In(b.u.Locale)
		b.log("› " + what)
		b.step(ctx, what, b.call(ctx, "vault.notes", map[string]any{"boxes": boxes, "lists": lists}))
	}
	return nil
}

func (p *Panel) backFTP(ctx context.Context, b *back) error {
	for _, f := range b.parcel.FTP {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO ftp (user, name, hash, path) VALUES (?1,?2,?3,?4) ON CONFLICT (name) DO UPDATE SET hash = ?3, path = ?4 WHERE ftp.user = ?1`, b.t.ID, f.Name, f.Hash, f.Path); err != nil {
			return err
		}
	}
	return p.pushFTP(ctx, b.t.Server)
}

// RestoreAll brings every account of this panel back from its newest backup, for a server that was set up anew.
func (p *Panel) RestoreAll(ctx context.Context, u *User, server int64) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	if _, err := p.Server(ctx, server); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "backup.restore", "*")
	return p.start(ctx, u, core.T("Bring all accounts back", "Bütün hesaplar geri geliyor"), "/backups", 72*time.Hour, func(ctx context.Context, log func(string)) error {
		all, err := store.Query(ctx, p.DB, scanVault, vaultCols+`server = ? AND user IS NOT NULL ORDER BY id`, server)
		if err != nil {
			return err
		}
		bad := 0
		for _, v := range all {
			log("• " + v.Account)
			places, err := p.seenFor(ctx, u, &v)
			if err != nil {
				return err
			}
			for _, pl := range places {
				if err := p.lookAgain(ctx, u, &v, &pl); err != nil {
					log("! " + pl.titleFor(u) + ": " + core.AsError(err).Msg.In(u.Locale))
				}
			}
			s, err := scanSnap(p.DB.QueryRowContext(ctx, snapCols+`vault = ? AND tag NOT LIKE '%-%' ORDER BY at DESC, place LIMIT 1`, v.ID).Scan)
			if err == nil {
				var src engine.Source
				if _, _, src, _, err = p.source(ctx, u, v.ID, s.Place, s.ID); err == nil {
					err = p.restore(ctx, u, &v, src, Pick{All: true}, log)
				}
			} else if errors.Is(err, core.ErrNotFound) {
				err = core.Conflict(core.T("There is no backup.", "Yedek yok."))
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				bad++
				log("! " + v.Account + ": " + core.AsError(err).Msg.In(u.Locale))
			}
		}
		if bad > 0 {
			return errPartly
		}
		return nil
	})
}
