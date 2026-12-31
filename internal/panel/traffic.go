package panel

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Month is what the visitors of somebody's sites got in one month.
type Month struct {
	Month string `json:"month"` // 2026-12
	Hits  int64  `json:"hits"`
	Bytes int64  `json:"bytes"`
}

// SiteTraffic is the share of one site in the running month. Site is 0 for sites that are gone.
type SiteTraffic struct {
	Site   int64  `json:"site,omitempty"`
	Domain string `json:"domain,omitempty"`
	Hits   int64  `json:"hits"`
	Bytes  int64  `json:"bytes"`
}

type TrafficUse struct {
	Months []Month       `json:"months"` // the newest first
	Sites  []SiteTraffic `json:"sites"`
}

func (p *Panel) month() string { return p.Now().Format("2006-01") }

// Traffic tells what went out to visitors in the last twelve months. For a reseller the customers count too.
func (p *Panel) Traffic(ctx context.Context, u *User) (t TrafficUse, err error) {
	who := usersOf(u) + u.only("site")
	now := p.Now()
	from := time.Date(now.Year(), now.Month()-11, 1, 0, 0, 0, 0, now.Location()).Format(time.DateOnly)
	t.Months, err = store.Query(ctx, p.DB, func(scan func(...any) error) (m Month, err error) {
		return m, scan(&m.Month, &m.Hits, &m.Bytes)
	}, `SELECT substr(day, 1, 7), sum(hits), sum(bytes) FROM traffic WHERE user `+who+` AND day >= ?2 GROUP BY substr(day, 1, 7) ORDER BY 1 DESC`, u.ID, from)
	if err != nil {
		return t, err
	}
	t.Sites, err = store.Query(ctx, p.DB, func(scan func(...any) error) (s SiteTraffic, err error) {
		return s, scan(&s.Site, &s.Domain, &s.Hits, &s.Bytes)
	}, `SELECT COALESCE(s.id, 0), COALESCE(s.domain, ''), sum(t.hits), sum(t.bytes) FROM traffic t LEFT JOIN sites s ON s.id = t.site AND s.user = t.user
		WHERE t.user `+who+` AND t.day >= ?2 GROUP BY COALESCE(s.id, 0), COALESCE(s.domain, '') ORDER BY sum(t.bytes) DESC LIMIT 100`, u.ID, p.month()+"-01")
	return t, err
}

// usersOf is a condition for the rows of ?1, for a reseller with all customers.
func usersOf(u *User) string {
	if u.Role == Reseller && u.Staff() {
		return "IN (SELECT id FROM users WHERE id = ?1 OR parent = ?1)"
	}
	return "= ?1"
}

// readTraffic takes over what a server counted in the logs of its sites. The sums of a day only grow, so an answer that
// got lost does no harm: the next one says the same again.
func (p *Panel) readTraffic(ctx context.Context, c *wire.Client, server int64) error {
	key := "traffic:" + itoa(server)
	since := p.Setting(ctx, key)
	if since == "" {
		since = p.Now().AddDate(0, 0, -40).Format(time.DateOnly)
	}
	today := p.Now().Format(time.DateOnly)
	var all []engine.Traffic
	if err := c.Call(ctx, "site.traffic", map[string]string{"since": since}, &all, nil); err != nil {
		return err
	}
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		for _, x := range all {
			if len(x.Day) != 10 || x.Hits < 0 || x.Bytes < 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO traffic (user, site, day, hits, bytes) SELECT user, id, ?2, ?3, ?4 FROM sites WHERE id = ?1 AND server = ?5
				ON CONFLICT (user, site, day) DO UPDATE SET hits = excluded.hits, bytes = excluded.bytes WHERE excluded.bytes >= traffic.bytes`, x.Site, x.Day, x.Hits, x.Bytes, server); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	// The day before is asked for again, because it may have ended after this look.
	if from := p.Now().AddDate(0, 0, -1).Format(time.DateOnly); from != since && today != "" {
		return p.SetSetting(ctx, key, from)
	}
	return nil
}

// meter compares the traffic of the month with the packages. It writes letters, pauses sites and opens them again.
func (p *Panel) meter(ctx context.Context) {
	month := p.month()
	people, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE role <> 'admin' AND boss IS NULL`)
	if err != nil {
		return
	}
	used, parents := map[int64]int64{}, map[int64]int64{}
	for _, u := range people {
		if u.Role == Customer {
			parents[u.ID] = u.Parent
		}
	}
	for _, x := range must(store.Query(ctx, p.DB, func(scan func(...any) error) (x [2]int64, err error) { return x, scan(&x[0], &x[1]) },
		`SELECT user, sum(bytes) FROM traffic WHERE day >= ? GROUP BY user`, month+"-01")) {
		used[x[0]] += x[1]
		if r := parents[x[0]]; r != 0 {
			used[r] += x[1]
		}
	}
	full := map[int64]bool{}
	for i := range people {
		u := &people[i]
		most := int64(u.Limits.Traffic) << 20
		if u.Limits.Traffic < 0 || u.Suspended {
			continue
		}
		n := used[u.ID]
		if n >= most && !u.Limits.Soft && u.Open != month {
			full[u.ID] = true
		}
		if most > 0 && n*100 >= most*80 {
			p.tellTraffic(ctx, u, month, n, full[u.ID])
		}
	}
	for i := range people {
		u := &people[i]
		over := full[u.ID] || full[parents[u.ID]]
		if over == u.Over {
			continue
		}
		if err := p.setOver(ctx, u, over); err != nil && ctx.Err() == nil {
			slog.Error("traffic limit not applied", "account", u.Account, "err", err)
		}
	}
}

func (p *Panel) tellTraffic(ctx context.Context, u *User, month string, n int64, stopped bool) {
	mb := n >> 20
	l := Letter{Path: "/account/usage", Button: core.T("See where it went", "Nereye gittiğini gör")}
	line := core.Tf("Your visitors got %d of %d MB this month.", "Ziyaretçileriniz bu ay %d / %d MB indirdi.", mb, u.Limits.Traffic)
	switch {
	case mb < int64(u.Limits.Traffic):
		l.Mark, l.Subject = "traffic80:"+month, core.T("The traffic of this month is nearly used up", "Bu ayın trafiği bitmek üzere")
		l.Lines = []core.Text{line}
		if !u.Limits.Soft {
			l.Lines = append(l.Lines, core.T("When all of it is used, your websites pause until the first of the next month. E-mail goes on.", "Tamamı bitince web siteleriniz gelecek ayın birine kadar durur. E-posta çalışmaya devam eder."))
		}
	case stopped:
		l.Must, l.Mark, l.Subject = true, "traffic100:"+month, core.T("Your websites are paused: the traffic is used up", "Web siteleriniz duraklatıldı: trafik bitti")
		l.Lines = []core.Text{line, core.T("They open again by themselves on the first of the next month, or at once with a larger package. E-mail goes on.", "Gelecek ayın birinde kendiliğinden, daha büyük bir paketle hemen açılırlar. E-posta çalışmaya devam eder.")}
	default:
		l.Must, l.Mark, l.Subject = true, "traffic101:"+month, core.T("The traffic of this month is used up", "Bu ayın trafiği bitti")
		l.Lines = []core.Text{line, core.T("Your websites stay open.", "Web siteleriniz açık kalıyor.")}
	}
	p.tell(ctx, u, l)
	l.Lines = append(l.Lines, core.Tf("Account: %s.", "Hesap: %s.", u.Email))
	l.Mark += ":" + itoa(u.ID)
	p.about(ctx, u.ID, report{Letter: l, topic: "package", state: "warn"})
}

// setOver pauses the websites of somebody, or opens them again. The account itself goes on: files, mail, the panel.
func (p *Panel) setOver(ctx context.Context, u *User, over bool) error {
	root, err := p.Root(ctx)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE users SET over = ? WHERE id = ?`, over, u.ID); err != nil {
		return err
	}
	action, title := "traffic.open", core.Tf("Open the sites of %s again", "%s hesabının siteleri yeniden açılıyor", u.Email)
	if over {
		action, title = "traffic.full", core.Tf("The traffic of %s is used up: pause the sites", "%s hesabının trafiği bitti: siteler duraklatılıyor", u.Email)
	}
	p.Audit(ctx, root, action, u.Email)
	_, err = p.Start(ctx, root, title, personLink(u.ID), func(ctx context.Context, log func(string)) error { return p.applyAll(ctx, u.ID, log) })
	return err
}

// OpenTraffic lets the sites of somebody stay open until the end of the month although the traffic is used up.
func (p *Panel) OpenTraffic(ctx context.Context, u *User, id int64) error {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return err
	}
	if t.ID == u.ID {
		return core.ErrDenied
	}
	if t.Parent != 0 && t.Over {
		if r, err := p.user(ctx, p.DB, t.Parent); err == nil && r.Over {
			return core.Conflict(core.T("The traffic of the whole reseller is used up. Open the reseller.", "Bayinin toplam trafiği bitmiş. Bayiyi açın."))
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE users SET open = ? WHERE id = ?`, p.month(), t.ID); err != nil {
		return err
	}
	p.Audit(ctx, u, "traffic.extend", t.Email)
	p.meter(ctx)
	return nil
}
