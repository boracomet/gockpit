package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
)

// Services that end by themselves are started again by systemd; the panel only makes sure that it is told to. What
// systemd cannot see is a service that runs and answers nobody. That is what the watchdog is for.

// Rescue is something that happened to a service while nobody watched.
type Rescue struct {
	N     int64  `json:"n"`
	At    int64  `json:"at"`
	Name  string `json:"name"`
	Title string `json:"title"`
	What  string `json:"what"` // ended: it stopped with an error and runs again; hung: it was started anew; stays: it hangs and is left alone
}

const (
	dogEvery  = 30 * time.Second
	dogRest   = 2 * time.Minute  // until a service that answered is asked again
	dogRare   = 10 * time.Minute // for those that write a line in their log about every visit
	dogMisses = 4                // about two minutes without an answer
	dogMost   = 3                // new starts in an hour
	dogKeep   = 50
)

// unitState is what systemd knows about a service.
type unitState struct {
	Load, Active, Type, Restart string
	Again                       int // how often systemd started it anew
}

type pulse struct {
	good   bool // it answered at least once, so it can be asked this way
	misses int
	starts []time.Time
	again  int
	known  bool
	stays  bool
	rest   time.Time // not asked before
}

// loud are services that write down every visit.
var loud = []string{"postfix", "dovecot", "pure-ftpd", "mariadb", dbUser("mysql"), dbUser("mongodb")}

// dog decides. What it needs to know and do is given to it, so that tests can play a server.
type dog struct {
	now     func() time.Time
	ask     func(ctx context.Context, name string) error
	restart func(ctx context.Context, name string) error
	tell    func(name, what string)
	of      map[string]*pulse
}

var (
	// errNoPulse says that there is no way to ask this service.
	errNoPulse = errors.New("cannot be asked")
	// errBusy says that somebody is changing the server right now.
	errBusy = errors.New("the server is being changed")
)

func (d *dog) look(ctx context.Context, units map[string]unitState) {
	for name, u := range units {
		p := d.of[name]
		if p == nil {
			p = &pulse{}
			d.of[name] = p
		}
		if p.known && u.Again > p.again {
			d.tell(name, "ended")
			p.rest = d.now().Add(time.Minute)
		}
		p.again, p.known = u.Again, true
		// Whatever somebody stopped, or systemd gave up on, is left alone.
		if u.Active != "active" {
			p.misses, p.good, p.stays = 0, false, false
			continue
		}
		if p.stays || d.now().Before(p.rest) {
			if p.stays && !d.now().Before(p.rest) {
				if p.rest = d.now().Add(dogRest - time.Second); d.ask(ctx, name) == nil {
					p.stays, p.misses = false, 0
				}
			}
			continue
		}
		err := d.ask(ctx, name)
		if err == nil {
			p.good, p.misses, p.rest = true, 0, d.now().Add(dogRest-time.Second)
			if slices.Contains(loud, name) {
				p.rest = d.now().Add(dogRare - time.Second)
			}
			continue
		}
		if errors.Is(err, errNoPulse) || !p.good || ctx.Err() != nil {
			continue
		}
		if p.misses++; p.misses < dogMisses {
			continue
		}
		p.misses = 0
		p.starts = slices.DeleteFunc(p.starts, func(t time.Time) bool { return d.now().Sub(t) > time.Hour })
		if len(p.starts) >= dogMost {
			p.stays = true
			d.tell(name, "stays")
			continue
		}
		why := err
		err = d.restart(ctx, name)
		if errors.Is(err, errBusy) { // the next round tries again
			p.misses = dogMisses - 1
			continue
		}
		if err != nil {
			slog.Error("service not started again", "service", name, "err", err)
			p.stays = true
			d.tell(name, "stays")
			continue
		}
		slog.Warn("a service ran but did not answer", "service", name, "err", why)
		p.starts = append(p.starts, d.now())
		p.rest = d.now().Add(time.Minute)
		d.tell(name, "hung")
	}
}

// Asking

type question struct {
	network, address, say string
	want                  []string // one of these begins the answer; empty means any answer will do
}

var questions = map[string]question{
	"mariadb":      {"unix", "/run/mysqld/mysqld.sock", "", nil},                                                                 // it speaks first
	"postgresql":   {"unix", "/run/postgresql/.s.PGSQL.5432", "\x00\x00\x00\x08\x04\xd2\x16\x2f", nil},                           // may we use TLS? yes or no
	"redis-server": {"tcp", "127.0.0.1:6379", "PING\r\n", []string{"+PONG", "-NOAUTH", "-ERR", "-LOAD"}},                         // a password in front is an answer
	"memcached":    {"tcp", "127.0.0.1:11211", "version\r\n", []string{"VERSION"}},                                               //
	"postfix":      {"tcp", "127.0.0.1:25", "", []string{"220", "421", "554"}},                                                   //
	"dovecot":      {"tcp", "127.0.0.1:143", "", []string{"* "}},                                                                 //
	"rspamd":       {"tcp", "127.0.0.1:11334", "GET /ping HTTP/1.0\r\n\r\n", nil},                                                //
	"named":        {"tcp", "127.0.0.1:53", "\x00\x11\x00\x01\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x01", nil}, // who looks after the root?
	"pure-ftpd":    {"tcp", "127.0.0.1:21", "", []string{"2", "4", "5"}},                                                         //
}

// asks makes the first contact a client would make and wants to hear anything sensible.
func (q question) asks(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, q.network, q.address)
	if err != nil {
		return err
	}
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	if q.say != "" {
		if _, err := io.WriteString(c, q.say); err != nil {
			return err
		}
	}
	b := make([]byte, 64)
	n, err := c.Read(b)
	if n == 0 {
		return errors.Join(errors.New("no answer"), err)
	}
	if len(q.want) > 0 && !slices.ContainsFunc(q.want, func(w string) bool { return bytes.HasPrefix(b[:n], []byte(w)) }) {
		return errors.New("an answer nobody understands")
	}
	return nil
}

func askService(ctx context.Context, name string) error {
	if q, ok := questions[name]; ok {
		return q.asks(ctx)
	}
	if m, ok := makers[strings.TrimPrefix(name, dbUser(""))]; ok && m.alive != nil && name == dbUser(m.name) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return m.alive(ctx)
	}
	if name+".service" == webUnit(front()) {
		return question{"tcp", "127.0.0.1:80", "HEAD / HTTP/1.0\r\nHost: localhost\r\nUser-Agent: " + brand.Name + "\r\n\r\n", []string{"HTTP/"}}.asks(ctx)
	}
	return errNoPulse
}

// Systemd

func serviceTitle(name string) string {
	for _, s := range serviceNames {
		if s[0] == name {
			return s[1]
		}
	}
	return name
}

// unitStates asks systemd about all services at once.
func unitStates(ctx context.Context, names []string) (map[string]unitState, error) {
	args := []string{"show", "-p", "Id,LoadState,ActiveState,Type,Restart,NRestarts"}
	for _, n := range names {
		args = append(args, n+".service")
	}
	s, err := output(ctx, "systemctl", args...)
	if err != nil {
		return nil, err
	}
	return readUnits(s, names), nil
}

// readUnits reads blocks of name=value. They come in the order of the question; an alias shows another Id.
func readUnits(s string, names []string) map[string]unitState {
	out := map[string]unitState{}
	for i, block := range strings.Split(strings.TrimSpace(s), "\n\n") {
		if i >= len(names) {
			break
		}
		var u unitState
		for l := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
			switch k {
			case "LoadState":
				u.Load = v
			case "ActiveState":
				u.Active = v
			case "Type":
				u.Type = v
			case "Restart":
				u.Restart = v
			case "NRestarts":
				u.Again, _ = strconv.Atoi(v)
			}
		}
		if u.Load == "loaded" {
			out[names[i]] = u
		}
	}
	return out
}

// againText asks systemd to start a service that ended with an error, but not for ever. Whoever stops it on purpose is
// obeyed: that is no error.
const againText = `# Written by the panel. Changes in this file are lost.
[Unit]
StartLimitIntervalSec=600
StartLimitBurst=8

[Service]
Restart=on-failure
RestartSec=5
`

func againFile(unit string) string {
	return filepath.Join("/etc/systemd/system", unit+".d", brand.Bin+"-again.conf")
}

// comeBack makes systemd start the services again that would otherwise stay down after a crash. Settings of a package that
// already does this stay as they are.
func comeBack(ctx context.Context, units map[string]unitState, first bool) error {
	changed := false
	for name, u := range units {
		if u.Type == "oneshot" || u.Restart != "no" && u.Restart != "on-abnormal" && u.Restart != "on-abort" {
			continue
		}
		c, err := write(againFile(name+".service"), againText, 0o644)
		if err != nil {
			return err
		}
		changed = changed || c || first // it may stand there since a round that did not come to its end
	}
	if changed {
		return systemctl(ctx, "daemon-reload")
	}
	return nil
}

func watchedServices() []string {
	var out []string
	for _, s := range serviceNames {
		if s[0] != "ssh" { // whoever repairs this server should not be thrown out by a mistake
			out = append(out, s[0])
		}
	}
	return out
}

// kennel keeps what the watchdog did.
type kennel struct {
	mu   sync.Mutex
	list []Rescue
	read bool
}

func (k *kennel) load() {
	if !k.read {
		k.list, _ = load[[]Rescue]("watchdog", "rescues")
		k.read = true
	}
}

func (k *kennel) add(name, what string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load()
	// The number is the time, so that it goes on growing when a server is set up anew.
	r := Rescue{N: time.Now().Unix(), At: time.Now().Unix(), Name: name, Title: serviceTitle(name), What: what}
	if n := len(k.list); n > 0 {
		r.N = max(r.N, k.list[n-1].N+1)
	}
	if k.list = append(k.list, r); len(k.list) > dogKeep {
		k.list = slices.Clone(k.list[len(k.list)-dogKeep:])
	}
	if err := save("watchdog", "rescues", k.list); err != nil {
		slog.Error("rescue not written down", "err", err)
	}
	slog.Warn("watchdog", "service", name, "what", what)
}

func (k *kennel) after(n int64) []Rescue {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load()
	out := []Rescue{}
	for _, r := range k.list {
		if r.N > n {
			out = append(out, r)
		}
	}
	return out
}

func (e *Engine) watchdog() {
	add(e, "sys.rescues", func(_ context.Context, in struct{ After int64 }, _ func(string)) (any, error) {
		return e.kennel.after(in.After), nil
	})
}

func (e *Engine) newDog() *dog {
	return &dog{now: time.Now, ask: askService, tell: e.kennel.add, of: map[string]*pulse{}, restart: func(ctx context.Context, name string) error {
		if !e.mu.TryLock() {
			return errBusy
		}
		defer e.mu.Unlock()
		if name+".service" == webUnit(front()) {
			if err := testWeb(ctx); err != nil { // it would not come back at all
				return err
			}
		}
		_ = systemctl(ctx, "reset-failed", name+".service")
		return systemctl(ctx, "restart", name+".service")
	}}
}

// guard is one round of the watchdog. Each one also tells systemd what to do after a crash, because services are
// installed at any time.
func (e *Engine) guard(ctx context.Context, d *dog, first bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	units, err := unitStates(ctx, watchedServices())
	if err != nil {
		return
	}
	if err := comeBack(ctx, units, first); err != nil && ctx.Err() == nil {
		slog.Error("services will not come back after a crash", "err", err)
	}
	for name, u := range units {
		if u.Active == "active" && isStopped(name) { // somebody started it on the command line
			_ = setStopped(name, false)
		}
	}
	d.look(ctx, units)
}

// setStopped remembers what an administrator stopped on purpose.
func setStopped(name string, on bool) error {
	if on {
		return save("stopped", name, map[string]int64{"at": time.Now().Unix()})
	}
	return drop(statePath("stopped", name))
}

func isStopped(name string) bool { return exists(statePath("stopped", name)) }
