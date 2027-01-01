package panel

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Server is a machine that runs an engine. Number 1 is the one the panel itself runs on.
type Server struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Joined  bool   `json:"joined"`
	Sites   int    `json:"sites"`
	pin     string
}

func scanServer(scan func(...any) error) (s Server, err error) {
	err = scan(&s.ID, &s.Name, &s.Address, &s.pin, &s.Sites)
	if errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	s.Joined = s.ID == 1 || s.pin != ""
	if s.Name == "" {
		s.Name, _ = os.Hostname()
	}
	return s, err
}

const serverCols = `id, name, address, pin, (SELECT count(*) FROM sites WHERE server = servers.id)`

func (p *Panel) Servers(ctx context.Context) ([]Server, error) {
	return store.Query(ctx, p.DB, scanServer, `SELECT `+serverCols+` FROM servers ORDER BY id`)
}

func (p *Panel) Server(ctx context.Context, id int64) (Server, error) {
	return scanServer(p.DB.QueryRowContext(ctx, `SELECT `+serverCols+` FROM servers WHERE id = ?`, id).Scan)
}

// Engine returns the way to the engine of a server.
func (p *Panel) Engine(ctx context.Context, id int64) (*wire.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.clients[id]; c != nil {
		return c, nil
	}
	if id == 1 {
		p.clients[1] = wire.Local(engine.Socket)
		return p.clients[1], nil
	}
	s, err := p.Server(ctx, id)
	if err != nil {
		return nil, err
	}
	if !s.Joined {
		return nil, core.Conflict(core.T("This server has not joined yet. Run the command on it first.", "Bu sunucu henüz katılmadı. Önce üzerinde komutu çalıştırın."))
	}
	c := wire.Remote(s.Address, s.pin, p.own)
	p.clients[id] = c
	return c, nil
}

func (p *Panel) forgetClient(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.clients, id)
}

// AddServer prepares a place for a new server and returns the word it has to say once.
func (p *Panel) AddServer(ctx context.Context, u *User, name string) (id int64, token string, err error) {
	if u.Role != Admin {
		return 0, "", core.ErrDenied
	}
	if name, err = core.Line("name", name, 100); err != nil || name == "" {
		return 0, "", core.Bad("name", core.T("Give the server a name.", "Sunucuya bir ad verin."))
	}
	token = core.Secret(25)
	res, err := p.DB.ExecContext(ctx, `INSERT INTO servers (name, token, token_until, created) VALUES (?,?,?,?)`, name, auth.HashToken(token), p.now()+3600, p.now())
	if err != nil {
		return 0, "", err
	}
	p.Audit(ctx, u, "server.add", name)
	p.tendDoor(ctx)
	id, err = res.LastInsertId()
	return id, token, err
}

// NewToken lets a server join again, for instance after it was set up anew.
func (p *Panel) NewToken(ctx context.Context, u *User, id int64) (string, error) {
	if u.Role != Admin || id == 1 {
		return "", core.ErrDenied
	}
	token := core.Secret(25)
	_, err := p.DB.ExecContext(ctx, `UPDATE servers SET token = ?, token_until = ? WHERE id = ?`, auth.HashToken(token), p.now()+3600, id)
	p.Audit(ctx, u, "server.token", strconv.FormatInt(id, 10))
	p.tendDoor(ctx)
	return token, err
}

var ruleJoin = auth.Rule{Name: "join", Free: 10, First: time.Second, Max: 5 * time.Minute, Forget: time.Hour}

// Join takes a server in that knows its word.
func (p *Panel) Join(ctx context.Context, in wire.JoinRequest, ip string) (a wire.JoinAnswer, err error) {
	if wait := p.limit.Take(ruleJoin, auth.Network(ip)); wait > 0 {
		return a, core.ErrTooMany
	}
	if in.Address == "" {
		in.Address = ip
	}
	if _, err := netip.ParseAddr(in.Address); err != nil {
		if in.Address, err = core.Domain("address", in.Address); err != nil {
			return a, err
		}
	}
	if len(in.Pin) != 64 || in.Port < 1 || in.Port > 65535 || len(in.Token) < 20 {
		return a, core.ErrDenied
	}
	res, err := p.DB.ExecContext(ctx, `UPDATE servers SET address = ?, pin = ?, token = '', token_until = 0 WHERE token = ? AND token_until > ? AND id <> 1`,
		net.JoinHostPort(in.Address, strconv.Itoa(in.Port)), in.Pin, auth.HashToken(in.Token), p.now())
	if err != nil {
		return a, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return a, &core.Error{Status: 403, Code: "token", Msg: core.T("This command was used already or is older than an hour. Make a new one in the panel.", "Bu komut kullanılmış ya da bir saatten eski. Panelde yenisini oluşturun.")}
	}
	p.mu.Lock()
	clear(p.clients)
	p.mu.Unlock()
	slog.Info("server joined", "address", in.Address, "name", in.Hostname)
	return wire.JoinAnswer{Panel: wire.Pin(p.own.Certificate[0])}, nil
}

func (p *Panel) RemoveServer(ctx context.Context, u *User, id int64) error {
	if u.Role != Admin || id == 1 {
		return core.ErrDenied
	}
	s, err := p.Server(ctx, id)
	if err != nil {
		return err
	}
	var people int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE server = ?`, id).Scan(&people); err != nil {
		return err
	}
	if s.Sites > 0 || people > 0 {
		return core.Conflict(core.Tf("%d people and %d sites are still on this server.", "Bu sunucuda hâlâ %d kişi ve %d site var.", people, s.Sites))
	}
	if slices.ContainsFunc(p.seconds(ctx), func(x Second) bool { return x.Server == id }) {
		return core.Conflict(core.T("This server is a second name server. Take that away under Domains first.", "Bu sunucu ikinci ad sunucusu. Önce Alan adları bölümünden bunu kaldırın."))
	}
	var copies int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM moves WHERE source = ?1 OR target = ?1`, id).Scan(&copies); err != nil {
		return err
	}
	if copies > 0 {
		return core.Conflict(core.Tf("Old copies of %d moved accounts are still on this server. Delete them first.", "Bu sunucuda taşınmış %d hesabın eski kopyası duruyor. Önce onları silin.", copies))
	}
	p.forgetClient(id)
	_, err = p.DB.ExecContext(ctx, `DELETE FROM servers WHERE id = ?`, id)
	_, _ = p.DB.ExecContext(ctx, `DELETE FROM settings WHERE key IN (?, ?)`, "dns:"+itoa(id), copiesKey(id))
	p.Audit(ctx, u, "server.remove", s.Name)
	return err
}

// Tend does the work nobody asks for. Every minute it looks at the sites that are due and asks the servers what they
// started again; every five minutes it measures, renews certificates, makes backups and cleans up.
func (p *Panel) Tend(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	p.firstLook(ctx)
	go func() {
		// The engine may still be ending what ran for the panel before, and another server may answer only later.
		for wait := 20 * time.Second; ; wait = 10 * time.Minute {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
				p.mend(ctx)
			}
		}
	}()
	for n := 0; ; n++ {
		go p.lookAround(ctx)
		go p.askWatchdogs(ctx)
		if n%5 == 0 {
			go p.tend(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *Panel) tend(ctx context.Context) {
	if !p.tending.TryLock() { // the round before is not over yet
		return
	}
	defer p.tending.Unlock()
	p.Measure(ctx)
	p.watch(ctx)
	p.renew(ctx)
	p.followMoves(ctx)
	p.nightly(ctx)
	p.tendDNS(ctx)
	p.appNight(ctx)
	now := p.now()
	for q, args := range map[string][]any{
		`DELETE FROM sessions WHERE seen < ?`:                        {now - int64(sessionLife.Seconds())},
		`DELETE FROM tasks WHERE created < ? AND state <> 'running'`: {now - 60*86400},
		`DELETE FROM audit WHERE at < ?`:                             {now - 400*86400},
		`DELETE FROM letters WHERE created < ?`:                      {now - 60*86400},
		`DELETE FROM traffic WHERE day < ?`:                          {p.Now().AddDate(0, -13, 0).Format(time.DateOnly)},
		`DELETE FROM resets WHERE until < ?`:                         {now},
		`DELETE FROM mail_sessions WHERE seen < ?`:                   {now - int64(boxLife.Seconds())},
		`DELETE FROM looks WHERE hour < ?`:                           {(now - 31*86400) / 3600},
		`DELETE FROM outages WHERE began < ? AND ended > 0`:          {now - 90*86400},
		`DELETE FROM messages WHERE created < ?`:                     {now - 30*86400},
	} {
		if _, err := p.DB.ExecContext(ctx, q, args...); err != nil && ctx.Err() == nil {
			slog.Error("old entries not removed", "err", err)
		}
	}
	p.limit.Sweep()
	p.forgetQuestions()
	p.oldSweep()
}

// Measure asks every server what its accounts use, and holds the traffic of the month against the packages.
func (p *Panel) Measure(ctx context.Context) {
	servers, err := p.Servers(ctx)
	if err != nil {
		return
	}
	for _, s := range servers {
		if s.Joined {
			_ = p.measureServer(ctx, s.ID, false)
		}
	}
	p.meter(ctx)
}

func (p *Panel) measureServer(ctx context.Context, id int64, fresh bool) error {
	c, err := p.Engine(ctx, id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var all []engine.Usage
	if err := c.Call(ctx, "account.usage", map[string]bool{"fresh": fresh}, &all, nil); err != nil {
		return err
	}
	mail := map[string]int64{}
	_ = c.Call(ctx, "mail.usage", struct{}{}, &mail, nil)
	boxes := map[int64]int64{}
	if len(mail) > 0 {
		rows, err := store.Query(ctx, p.DB, func(scan func(...any) error) (x struct {
			user    int64
			address string
		}, err error) {
			return x, scan(&x.user, &x.address)
		}, `SELECT user, address FROM mailboxes`)
		if err != nil {
			return err
		}
		for _, r := range rows {
			boxes[r.user] += mail[r.address]
		}
	}
	for _, x := range all {
		var user int64
		if p.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE account = ? AND server = ?`, x.Name, id).Scan(&user) != nil {
			continue
		}
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO usage (user, disk, memory, cpu, procs, at, iops, io) VALUES (?1,?2,?3,?4,?5,?6,?7,?8) ON CONFLICT (user) DO UPDATE SET disk = ?2, memory = ?3, cpu = ?4, procs = ?5, at = ?6, iops = ?7, io = ?8`,
			user, x.Disk+boxes[user], x.Memory, x.CPU, x.Procs, p.now(), x.IOPS, x.IO); err != nil {
			return err
		}
	}
	return p.readTraffic(ctx, c, id)
}
