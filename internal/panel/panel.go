// Package panel knows people, packages, servers and sites. It decides who may do what and asks an engine to do it.
package panel

import (
	"cmp"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/secret"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

type Panel struct {
	DB  *sql.DB
	Dir string
	Box *secret.Box

	dataPlace string // the address of a PostgreSQL database, "" for the file in Dir
	hasher    *auth.Hasher
	limit     *auth.Limiter
	own       tls.Certificate // shown to engines on other servers
	mu        sync.Mutex
	clients   map[int64]*wire.Client
	locks     sync.Map // one change at a time for every server
	running   sync.WaitGroup
	life      context.Context
	post      chan struct{} // a letter waits
	away      map[int64]int // answers a server did not give
	hosts     map[int64]known
	looking   sync.Mutex // a round of looks at the sites
	tending   sync.Mutex // a round of the slow work
	passing   sync.Mutex // a round of messages
	asking    sync.Mutex // a round of questions to the watchdogs
	clouds    sync.Map   // the domains somebody has at Cloudflare, for a few minutes
	vpn       atomic.Pointer[core.VPN]
	came      atomic.Int64 // when an administrator last came through the VPN
	waits     sync.Map     // sites whose copies at Cloudflare are cleared in a moment
	reading   sync.Mutex   // one archive of another server at a time
	Port      int          // where the panel answers
	API       string       // where the API of Cloudflare answers
	Now       func() time.Time

	Scheme    string // https; only the preview on somebody's own computer has http
	Google    *auth.Issuer
	Lookup    func(ctx context.Context, name string) ([]netip.Addr, error)
	questions map[string]question // about passkeys, see askNew
	links     links
	pictures  sync.Mutex
	reach     func(ctx context.Context, c *wire.Client, names []string) (yes, no []string, err error)
	orderCert func(ctx context.Context, user, server int64, names []string, log func(string)) (cert, key string, err error)
}

func Open(ctx context.Context, dir string) (*Panel, error) {
	box, err := secret.Open(dir, "")
	if err != nil {
		return nil, err
	}
	place, err := DataPlace(dir)
	if err != nil {
		return nil, err
	}
	db, err := openAt(ctx, dir, place)
	if err != nil {
		return nil, err
	}
	own, err := wire.Certificate(filepath.Join(dir, "engines.crt"), filepath.Join(dir, "engines.key"), []string{"panel"}, 20)
	if err != nil {
		return nil, err
	}
	p := &Panel{DB: db, Dir: dir, Box: box, dataPlace: place, hasher: auth.NewHasher(), limit: auth.NewLimiter(time.Now), own: own, clients: map[int64]*wire.Client{}, life: ctx, post: make(chan struct{}, 1), Port: 8443, Now: time.Now, API: cmp.Or(os.Getenv("GOCKPIT_CLOUDFLARE_API"), cloudflare.Address),
		Scheme: "https", Google: auth.NewGoogle(time.Now), questions: map[string]question{}, reach: reaches,
		Lookup: func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		}}
	if err := p.ownKey(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	p.orderCert = p.order
	// Work that ran when the panel stopped is not running any more.
	b, _ := json.Marshal(core.T("The panel was restarted while this ran. Please start it again.", "Bu iş sürerken panel yeniden başladı. Lütfen yeniden başlatın."))
	_, err = db.ExecContext(ctx, `UPDATE tasks SET state = 'failed', error = ?, ended = ? WHERE state = 'running'`, string(b), time.Now().Unix())
	p.recallVPN(ctx)
	return p, err
}

// Wait lets running tasks finish for a moment before the program ends.
func (p *Panel) Wait(d time.Duration) {
	done := make(chan struct{})
	go func() { p.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
	}
}

func (p *Panel) now() int64 { return p.Now().Unix() }

// Settings

func (p *Panel) Setting(ctx context.Context, key string) string {
	var v string
	_ = p.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	return v
}

func (p *Panel) SetSetting(ctx context.Context, key, value string) error {
	_, err := p.DB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?1, ?2) ON CONFLICT (key) DO UPDATE SET value = ?2`, key, value)
	return err
}

// Far is the outside storage for backups, nil when there is none.
func (p *Panel) Far(ctx context.Context) *engine.Far {
	raw := p.Setting(ctx, "far")
	if raw == "" {
		return nil
	}
	plain, err := p.Box.Open("settings:far", raw)
	var f engine.Far
	if err != nil || json.Unmarshal([]byte(plain), &f) != nil || f.Endpoint == "" {
		return nil
	}
	return &f
}

func (p *Panel) SetFar(ctx context.Context, f engine.Far) error {
	if f.Endpoint == "" {
		return p.SetSetting(ctx, "far", "")
	}
	var err error
	if f.Endpoint, err = core.Target("endpoint", f.Endpoint); err != nil {
		return err
	}
	if old := p.Far(ctx); f.Secret == "" && old != nil {
		f.Secret = old.Secret
	}
	if f.Bucket == "" || f.Key == "" || f.Secret == "" {
		return core.Bad("bucket", core.T("The storage needs a bucket, a key and a secret.", "Depolama için kova, anahtar ve gizli anahtar gerekir."))
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return p.SetSetting(ctx, "far", p.Box.Seal("settings:far", string(raw)))
}

// Tasks: work that takes longer than a page may wait.

type Task struct {
	ID      int64      `json:"id"`
	User    int64      `json:"user"`
	Title   core.Text  `json:"title"`
	State   string     `json:"state"` // running, done or failed
	Log     string     `json:"log"`
	Error   *core.Text `json:"error,omitempty"`
	Link    string     `json:"link"`
	Created int64      `json:"created"`
	Ended   int64      `json:"ended"`
	by      int64      // who of a team started it
}

func scanTask(scan func(...any) error) (t Task, err error) {
	var title, bad string
	if err = scan(&t.ID, &t.User, &title, &t.State, &t.Log, &bad, &t.Link, &t.Created, &t.Ended, &t.by); err != nil {
		return t, err
	}
	_ = json.Unmarshal([]byte(title), &t.Title)
	if bad != "" {
		t.Error = &core.Text{}
		_ = json.Unmarshal([]byte(bad), t.Error)
	}
	return t, nil
}

const taskCols = `id, user, title, state, log, error, link, created, ended, COALESCE(by, 0)`

func (p *Panel) Task(ctx context.Context, u *User, id int64) (Task, error) {
	t, err := scanTask(p.DB.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return t, core.ErrNotFound
	}
	if err == nil && t.User != u.ID {
		_, err = p.Person(ctx, u, t.User)
	}
	if err == nil && u.Mate != nil && !u.Mate.Rights.whole() && t.by != u.Mate.ID {
		err = core.ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return t, nil
}

func (p *Panel) Tasks(ctx context.Context, u *User, n int) ([]Task, error) {
	where, args := "(user = ? OR ? = 'admin')", []any{u.ID, u.Role}
	if u.Mate != nil && !u.Mate.Rights.whole() {
		where, args = "by = ?", []any{u.Mate.ID}
	}
	return store.Query(ctx, p.DB, scanTask, `SELECT id, user, title, state, '', error, link, created, ended, 0 FROM tasks WHERE `+where+` ORDER BY id DESC LIMIT ?`, append(args, n)...)
}

const maxLog = 200 << 10

// Start runs work in the background. It goes on when the person closes the page.
func (p *Panel) Start(ctx context.Context, u *User, title core.Text, link string, work func(ctx context.Context, log func(string)) error) (int64, error) {
	raw, err := json.Marshal(title)
	if err != nil {
		return 0, err
	}
	var by any
	if u.Mate != nil {
		by = u.Mate.ID
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO tasks (user, by, title, state, link, created) VALUES (?, ?, ?, 'running', ?, ?)`, u.ID, by, string(raw), link, p.now())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		var mu sync.Mutex
		var log strings.Builder
		cut := false
		flush := func() {
			mu.Lock()
			text := log.String()
			mu.Unlock()
			_, _ = p.DB.ExecContext(context.WithoutCancel(p.life), `UPDATE tasks SET log = ? WHERE id = ?`, text, id)
		}
		stop := make(chan struct{})
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					flush()
				}
			}
		}()
		err := func() (err error) {
			defer func() {
				if v := recover(); v != nil {
					err = fmt.Errorf("panic: %v", v)
				}
			}()
			ctx, cancel := context.WithTimeout(p.life, 2*time.Hour)
			defer cancel()
			return work(ctx, func(s string) {
				mu.Lock()
				defer mu.Unlock()
				if log.Len() < maxLog {
					log.WriteString(s + "\n")
				} else if !cut {
					cut = true
					log.WriteString("…\n")
				}
			})
		}()
		close(stop)
		state, bad := "done", ""
		if err != nil {
			slog.Warn("task failed", "task", id, "title", title.EN, "err", err)
			state = "failed"
			b, _ := json.Marshal(core.AsError(err).Msg)
			bad = string(b)
		}
		flush()
		_, _ = p.DB.ExecContext(context.WithoutCancel(p.life), `UPDATE tasks SET state = ?, error = ?, ended = ? WHERE id = ?`, state, bad, p.now(), id)
	}()
	return id, nil
}

// Audit keeps who did what. What somebody of a team does stands in the list of the account they work in, with their name.
func (p *Panel) Audit(ctx context.Context, u *User, action, detail string) {
	id, by := u.ID, u.Via
	switch {
	case u.By != nil:
		by = u.By.Email
	case u.Mate != nil:
		by = u.Mate.Email
		if u.Via != "" {
			by += viaMark + u.Via
		}
	case u.Boss != 0:
		id = u.Boss
	}
	if _, err := p.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO audit (at, user, email, by, ip, action, detail) VALUES (?,?,?,?,?,?,?)`, p.now(), id, u.Email, by, u.IP, action, detail); err != nil {
		slog.Error("activity not written down", "action", action, "err", err)
	}
}

const viaMark = " · " // between somebody of a team and the app password of their program

type Entry struct {
	At     int64  `json:"at"`
	Email  string `json:"email"`
	By     string `json:"by,omitempty"`
	IP     string `json:"ip"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

func (p *Panel) Activity(ctx context.Context, u *User, n int) ([]Entry, error) {
	where, args := p.below(u, "user")
	if u.Mate != nil && !u.Mate.Rights.whole() { // the names of things the others work on are not for them
		m := u.Mate.Email
		where, args = where+" AND (email = ? OR by = ? OR substr(by, 1, length(?)) = ?)", append(args, m, m, m+viaMark, m+viaMark)
	}
	return store.Query(ctx, p.DB, func(scan func(...any) error) (e Entry, err error) {
		return e, scan(&e.At, &e.Email, &e.By, &e.IP, &e.Action, &e.Detail)
	}, `SELECT at, email, by, ip, action, detail FROM audit WHERE `+where+` ORDER BY id DESC LIMIT ?`, append(args, n)...)
}

// below limits a question to what somebody may see: everything, their customers, or only their own.
func (p *Panel) below(u *User, col string) (where string, args []any) {
	switch {
	case !u.Staff():
	case u.Role == Admin:
		return "1 = 1", nil
	default:
		return "(" + col + " = ? OR " + col + " IN (SELECT id FROM users WHERE parent = ?))", []any{u.ID, u.ID}
	}
	return col + " = ?", []any{u.ID}
}

// lock makes changes to one server wait for each other.
func (p *Panel) lock(server int64) func() {
	m, _ := p.locks.LoadOrStore(server, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

// inTurn makes what is sent to the server about one account wait for each other. Each of them reads the account when its
// turn comes, so whoever is last sends how things are now. Otherwise a pause could come in after the resume that followed it.
func (p *Panel) inTurn(user int64) func() {
	m, _ := p.locks.LoadOrStore("account:"+itoa(user), &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}
