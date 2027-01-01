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
	"github.com/boracomet/gockpit/internal/store"
)

// Field is one number of a package. Pages, checks and the terminal all go by this list.
type Field struct {
	Key      string    `json:"key"`
	Title    core.Text `json:"title"`
	Hint     core.Text `json:"hint"`
	Unit     string    `json:"unit"` // MB, % or ""
	Standard int       `json:"standard"`
	at       func(*core.Limits) *int
}

var Fields = []Field{
	{"domains", core.T("Websites", "Web sitesi"), core.T("How many sites", "Kaç site açılabilir"), "", 5, func(l *core.Limits) *int { return &l.Domains }},
	{"disk", core.T("Disk space", "Disk alanı"), core.T("Files, databases and mail together", "Dosyalar, veritabanları ve posta toplamı"), "MB", 10240, func(l *core.Limits) *int { return &l.Disk }},
	{"ram", core.T("Memory", "Bellek (RAM)"), core.T("All programs of the customer together", "Müşterinin bütün programları toplamı"), "MB", 1024, func(l *core.Limits) *int { return &l.RAM }},
	{"cpu", core.T("Processor", "İşlemci"), core.T("100 is one whole core", "100, tam bir çekirdektir"), "%", 100, func(l *core.Limits) *int { return &l.CPU }},
	{"procs", core.T("Processes", "Süreç"), core.T("Programs running at once", "Aynı anda çalışan program"), "", 200, func(l *core.Limits) *int { return &l.Procs }},
	{"iops", core.T("Disk operations", "Disk işlemi"), core.T("Reads and writes a second. 1000 is enough for most sites", "Saniyede okuma ve yazma sayısı. Çoğu siteye 1000 yeter"), "IOPS", 1000, func(l *core.Limits) *int { return &l.IOPS }},
	{"io", core.T("Disk speed", "Disk hızı"), core.T("Own programs and files. The shared database server does not count", "Kendi programları ve dosyaları. Ortak veritabanı sunucusu buna girmez"), "MB/s", 50, func(l *core.Limits) *int { return &l.IO }},
	{"traffic", core.T("Traffic a month", "Aylık trafik"), core.T("What visitors download from the websites. It begins again on the first of the month", "Ziyaretçilerin sitelerden indirdiği. Her ayın birinde baştan başlar"), "MB", 102400, func(l *core.Limits) *int { return &l.Traffic }},
	{"databases", core.T("Databases", "Veritabanı"), core.Text{}, "", 10, func(l *core.Limits) *int { return &l.Databases }},
	{"mailboxes", core.T("Mailboxes", "E-posta kutusu"), core.Text{}, "", 20, func(l *core.Limits) *int { return &l.Mailboxes }},
	{"ftp", core.T("FTP accounts", "FTP hesabı"), core.Text{}, "", 5, func(l *core.Limits) *int { return &l.FTP }},
	{"cron", core.T("Scheduled jobs", "Zamanlanmış iş"), core.Text{}, "", 10, func(l *core.Limits) *int { return &l.Cron }},
	{"backups", core.T("Kept backups", "Saklanan yedek"), core.T("On the server, where they count as disk space, and at places you share", "Sunucuda (disk alanından sayılır) ve paylaştığınız yerlerde"), "", 7, func(l *core.Limits) *int { return &l.Backups }},
	{"targets", core.T("Own backup places", "Kendi yedek yeri"), core.T("Such as an S3 storage or another server of theirs. 0 means none", "Kendi S3 deposu ya da başka bir sunucusu gibi. 0 ise ekleyemez"), "", 3, func(l *core.Limits) *int { return &l.Targets }},
	{"customers", core.T("Customers", "Müşteri"), core.T("Resellers only", "Yalnızca bayiler"), "", 0, func(l *core.Limits) *int { return &l.Customers }},
}

func (f Field) Of(l core.Limits) int { return *f.at(&l) }

func (f Field) Set(l *core.Limits, n int) { *f.at(l) = n }

// Read understands what people type at a command line: 500, 10G, 512M, off.
func (f Field) Read(s string) (int, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" || s == "OFF" || s == "-1" {
		return -1, nil
	}
	times := 1.0
	if f.Unit == "MB" {
		s = strings.TrimSuffix(s, "B")
		if v, ok := strings.CutSuffix(s, "G"); ok {
			s, times = v, 1024
		}
		s = strings.TrimSuffix(s, "M")
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n < 0 || n > 1e8 {
		return 0, core.Bad(f.Key, core.T("Write a number, 10G or 512M for sizes, or off for no limit.", "Bir sayı yazın. Boyutlar için 10G ya da 512M, sınırsız için off."))
	}
	return int(n * times), nil
}

// Show writes a number the way people read it.
func (f Field) Show(n int, locale string) string { return f.Says(n).In(locale) }

// Says is Show in every language.
func (f Field) Says(n int) core.Text {
	switch {
	case n < 0:
		return core.T("unlimited", "sınırsız")
	case f.Unit == "MB" && n >= 1024:
		return core.Tf("%.4g GB", "%.4g GB", float64(n)/1024)
	case f.Unit != "":
		return core.Tf("%d %s", "%d %s", n, f.Unit)
	}
	return core.Tf("%d", "%d", n)
}

// Plan is a package an administrator or a reseller gives to people.
type Plan struct {
	ID     int64       `json:"id" form:"id"`
	Owner  int64       `json:"owner"`
	Role   string      `json:"role" form:"role"`
	Name   string      `json:"name" form:"name"`
	Limits core.Limits `json:"limits"`
	People int         `json:"people"`
}

func scanPlan(scan func(...any) error) (pl Plan, err error) {
	var l string
	if err = scan(&pl.ID, &pl.Owner, &pl.Role, &pl.Name, &l, &pl.People); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return pl, err
	}
	return pl, readLimits(l, &pl.Limits)
}

// readLimits reads what the database kept. Limits that did not exist yet when it was written are open.
func readLimits(raw string, l *core.Limits) error {
	l.IOPS, l.IO, l.Traffic, l.Targets = -1, -1, -1, -1
	return json.Unmarshal([]byte(raw), l)
}

const planCols = `id, owner, role, name, limits, (SELECT count(*) FROM users WHERE plan = plans.id)`

// Plans lists the packages u can give. An administrator sees those of all administrators.
func (p *Panel) Plans(ctx context.Context, u *User) ([]Plan, error) {
	if !u.Staff() {
		return nil, core.ErrDenied
	}
	return store.Query(ctx, p.DB, scanPlan, `SELECT `+planCols+` FROM plans WHERE owner = ?1 OR ?2 = 'admin' AND owner IN (SELECT id FROM users WHERE role = 'admin') ORDER BY role DESC, name`, u.ID, u.Role)
}

func (p *Panel) Plan(ctx context.Context, u *User, id int64) (Plan, error) {
	if u == nil {
		return Plan{}, core.ErrNotFound
	}
	pl, err := scanPlan(p.DB.QueryRowContext(ctx, `SELECT `+planCols+` FROM plans WHERE id = ?`, id).Scan)
	if err != nil {
		return pl, err
	}
	if pl.Owner != u.ID {
		o, err := p.user(ctx, p.DB, pl.Owner)
		if err != nil || u.Role != Admin || o.Role != Admin {
			return Plan{}, core.ErrNotFound
		}
	}
	return pl, nil
}

// SavePlan makes or changes a package. Everybody who has it gets the new limits.
func (p *Panel) SavePlan(ctx context.Context, u *User, pl Plan) (int64, error) {
	if !u.Staff() {
		return 0, core.ErrDenied
	}
	var err error
	if pl.Name, err = core.Line("name", pl.Name, 100); err != nil || pl.Name == "" {
		return 0, core.Bad("name", core.T("Give the package a name.", "Pakete bir ad verin."))
	}
	if pl.Role != Reseller || u.Role != Admin {
		pl.Role = Customer
	}
	if pl.Role == Customer {
		pl.Limits.Customers, pl.Limits.Oversell, pl.Limits.Addresses = 0, false, false
	}
	if pl.Limits.Off, err = checkOff(pl.Limits.Off); err != nil {
		return 0, err
	}
	for _, f := range Fields {
		if n := f.at(&pl.Limits); *n < -1 || *n > mostLimit {
			return 0, core.Bad(f.Key, core.T("Write a number, or leave the field empty for no limit.", "Bir sayı yazın ya da sınırsız için boş bırakın."))
		}
	}
	if r := pl.Limits.RAM; r >= 0 && r < 64 {
		return 0, core.Bad("ram", core.T("A site needs at least 64 MB of memory.", "Bir site en az 64 MB belleğe ihtiyaç duyar."))
	}
	if c := pl.Limits.CPU; c >= 0 && c < 5 {
		return 0, core.Bad("cpu", core.T("Give at least 5 %.", "En az %5 verin."))
	}
	if n := pl.Limits.Procs; n >= 0 && n < 20 {
		return 0, core.Bad("procs", core.T("A site needs at least 20 processes.", "Bir site en az 20 sürece ihtiyaç duyar."))
	}
	if n := pl.Limits.IOPS; n >= 0 && n < 50 {
		return 0, core.Bad("iops", core.T("Give at least 50 operations a second. With fewer, pages hardly open.", "Saniyede en az 50 işlem verin. Daha azında sayfalar zor açılır."))
	}
	if pl.Limits.IO == 0 {
		return 0, core.Bad("io", core.T("Give at least 1 MB/s.", "En az 1 MB/s verin."))
	}
	raw, err := json.Marshal(pl.Limits)
	if err != nil {
		return 0, err
	}
	if pl.Limits.Addresses && u.Via != "" { // it is about signing in, see own
		if old, err := p.Plan(ctx, u, pl.ID); err != nil || !old.Limits.Addresses {
			return 0, own(u)
		}
	}
	if pl.ID == 0 {
		res, err := p.DB.ExecContext(ctx, `INSERT INTO plans (owner, role, name, limits) VALUES (?,?,?,?)`, u.ID, pl.Role, pl.Name, string(raw))
		if err != nil {
			return 0, err
		}
		p.Audit(ctx, u, "plan.add", pl.Name)
		return res.LastInsertId()
	}
	old, err := p.Plan(ctx, u, pl.ID)
	if err != nil {
		return 0, err
	}
	if old.Role != pl.Role && old.People > 0 {
		return 0, core.Conflict(core.T("People already have this package, so its kind stays.", "Bu paketi kullananlar var, bu yüzden türü değişmez."))
	}
	var people []User
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) (err error) {
		if people, err = store.Query(ctx, tx, scanUser, `SELECT `+userCols+` FROM users WHERE plan = ?`, pl.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plans SET role = ?, name = ?, limits = ? WHERE id = ?`, pl.Role, pl.Name, string(raw), pl.ID); err != nil {
			return err
		}
		for _, x := range people {
			limits := with(pl.Limits, x.Extra)
			if x.Role == Customer && x.Parent != 0 {
				if err := p.promise(ctx, tx, x.Parent, x.ID, limits); err != nil {
					return err
				}
			}
			raw, err := json.Marshal(limits)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET limits = ? WHERE id = ?`, string(raw), x.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "plan.edit", pl.Name)
	p.CheckTerms(ctx)
	if len(people) > 0 {
		_, err = p.Start(ctx, u, core.Tf("New limits for %s", "%s için yeni sınırlar", pl.Name), "/plans", func(ctx context.Context, log func(string)) error {
			return p.refitAll(ctx, people, log)
		})
	}
	return pl.ID, err
}

func (p *Panel) RemovePlan(ctx context.Context, u *User, id int64) error {
	pl, err := p.Plan(ctx, u, id)
	if err != nil {
		return err
	}
	if pl.People > 0 {
		return core.Conflict(core.Tf("%d people have this package. Give them another one first.", "Bu paketi %d kişi kullanıyor. Önce onlara başka bir paket verin.", pl.People))
	}
	_, err = p.DB.ExecContext(ctx, `DELETE FROM plans WHERE id = ?`, id)
	p.Audit(ctx, u, "plan.remove", pl.Name)
	return err
}

// Share is how much of one limit somebody uses.
type Share struct {
	Field
	Used  int `json:"used"`
	Most  int `json:"most"`
	Extra int `json:"extra,omitempty"` // how much of Most does not come from the package
}

// Percent is how full the bar on the page is.
func (s Share) Percent() int {
	if s.Most <= 0 {
		return 0
	}
	return min(s.Used*100/s.Most, 100)
}

func (s Share) Tight() bool { return s.Most > 0 && s.Used*100 >= s.Most*90 }

// Used counts what somebody has. For a reseller the customers count too.
func (p *Panel) Used(ctx context.Context, u *User) ([]Share, error) {
	who := usersOf(u)
	var domains, dbs, boxes, ftp, cron, customers, targets int
	var disk, memory, traffic int64
	var cpu float64
	var procs, iops, io int
	err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM sites WHERE user `+who+`), (SELECT count(*) FROM databases WHERE user `+who+`), (SELECT count(*) FROM mailboxes WHERE user `+who+`), (SELECT count(*) FROM ftp WHERE user `+who+`),
		(SELECT count(*) FROM jobs WHERE user `+who+`), (SELECT count(*) FROM users WHERE parent = ?1), (SELECT COALESCE(sum(disk),0) FROM usage WHERE user `+who+`), (SELECT COALESCE(sum(memory),0) FROM usage WHERE user `+who+`),
		(SELECT COALESCE(sum(cpu),0) FROM usage WHERE user `+who+`), (SELECT COALESCE(sum(procs),0) FROM usage WHERE user `+who+`), (SELECT COALESCE(sum(iops),0) FROM usage WHERE user `+who+`), (SELECT COALESCE(sum(io),0) FROM usage WHERE user `+who+`), (SELECT COALESCE(sum(bytes),0) FROM traffic WHERE user `+who+` AND day >= ?2), (SELECT count(*) FROM depots WHERE owner `+who+`)`, u.ID, p.month()+"-01").Scan(&domains, &dbs, &boxes, &ftp, &cron, &customers, &disk, &memory, &cpu, &procs, &iops, &io, &traffic, &targets)
	if err != nil {
		return nil, err
	}
	n := map[string]int{"domains": domains, "databases": dbs, "mailboxes": boxes, "ftp": ftp, "cron": cron, "targets": targets, "customers": customers, "disk": int(disk >> 20), "ram": int(memory >> 20), "cpu": int(cpu), "procs": procs, "iops": iops, "io": io / 1e6, "traffic": int(traffic >> 20)}
	out := []Share{}
	for _, f := range Fields {
		if f.Key == "backups" || f.Key == "customers" && u.Role != Reseller || slices.Contains(u.Off, partOfLimit[f.Key]) {
			continue
		}
		out = append(out, Share{f, n[f.Key], f.Of(u.Limits), f.Of(u.Extra)})
	}
	return out, nil
}

// room refuses what a package has no place for. A reseller's own limits hold for all customers together.
func (p *Panel) room(ctx context.Context, u *User, key string) error {
	return p.roomFor(ctx, u, key, 1)
}

func (p *Panel) roomFor(ctx context.Context, u *User, key string, more int) error {
	check := func(x *User) error {
		if part, _ := partOf(partOfLimit[key]); part.Key != "" && slices.Contains(x.Off, part.Key) {
			return core.Conflict(core.Tf("%s: the package of this account does not have this part.", "%s: bu hesabın paketinde bu bölüm yok.", part.Title))
		}
		all, err := p.Used(ctx, x)
		if err != nil {
			return err
		}
		for _, s := range all {
			if s.Key == key && s.Most >= 0 && s.Used+more > s.Most {
				return core.Conflict(core.Tf("%s: the package allows %d, and all are used.", "%s: paket %d tane veriyor ve hepsi dolu.", s.Title, s.Most))
			}
			if s.Key == "disk" && key != "targets" && s.Most > 0 && s.Used >= s.Most {
				return errFull
			}
		}
		return nil
	}
	if err := check(u); err != nil {
		return err
	}
	if u.Role == Customer && u.Parent != 0 {
		if r, err := p.user(ctx, p.DB, u.Parent); err == nil && r.Role == Reseller {
			return check(&r)
		}
	}
	return nil
}

var errFull = core.Conflict(core.T("The disk space of the package is used up. Delete something or choose a larger package.", "Paketin disk alanı dolu. Bir şeyler silin ya da daha büyük bir paket seçin."))

// spare is how many bytes somebody may still write, 0 when there is no limit.
func (p *Panel) spare(ctx context.Context, u *User) (int64, error) {
	if u.Limits.Disk < 0 {
		return 0, nil
	}
	var used int64
	if err := p.DB.QueryRowContext(ctx, `SELECT COALESCE((SELECT disk FROM usage WHERE user = ?), 0)`, u.ID).Scan(&used); err != nil {
		return 0, err
	}
	left := int64(u.Limits.Disk)<<20 - used
	if left <= 0 {
		return 0, errFull
	}
	return left, nil
}

// FirstPlans makes two packages to begin with, so that the first customer is three clicks away.
func (p *Panel) FirstPlans(ctx context.Context, u *User) error {
	small, big := Plan{Role: Customer}, Plan{Role: Reseller}
	small.Name, big.Name = core.T("Starter", "Başlangıç").In(u.Locale), core.T("Reseller", "Bayi").In(u.Locale)
	for _, f := range Fields {
		n := f.Standard
		*f.at(&small.Limits) = n
		if n > 0 && f.Key != "backups" {
			n *= 10
		}
		*f.at(&big.Limits) = n
	}
	small.Limits.Apps, big.Limits.Apps, big.Limits.Customers = true, true, 20
	for _, pl := range []Plan{small, big} {
		if _, err := p.SavePlan(ctx, u, pl); err != nil {
			return err
		}
	}
	return nil
}
