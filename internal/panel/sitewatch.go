package panel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/peek"
	"github.com/boracomet/gockpit/internal/store"
)

// Every site is asked for one page now and then: on its own server, and by its name when that leads there.

// What a site can be like.
const (
	Up    = "up"
	Slow  = "slow"
	Wrong = "wrong" // it answers, but not as it should
	Down  = "down"
)

// Watch says how a site is watched and what was seen last.
type Watch struct {
	Site  int64  `json:"site"`
	Every int    `json:"every"` // minutes, 0 = not at all
	Path  string `json:"path"`
	Word  string `json:"word,omitempty"` // has to stand on the page
	Slow  int    `json:"slow"`           // milliseconds from which on it counts as slow

	State   string `json:"state"`         // up, slow, wrong, down, or "" before the first look
	Why     string `json:"why,omitempty"` // refused, late, broken, outside, code or word
	Code    int    `json:"code,omitempty"`
	MS      int    `json:"ms"`
	Outside string `json:"outside,omitempty"` // up, down, or elsewhere when the name leads to another machine
	Until   int64  `json:"until,omitempty"`   // when the certificate ends
	Trusted bool   `json:"trusted"`           // browsers accept the certificate
	Misses  int    `json:"misses"`            // bad looks in a row
	Hits    int    `json:"hits"`              // good ones in a row
	Since   int64  `json:"since,omitempty"`   // how long the state lasts already
	Seen    int64  `json:"seen,omitempty"`
	Due     int64  `json:"due"`
	turn    int64  // when the row of misses or hits began
}

// Failing tells whether visitors do not get what they came for.
func (w Watch) Failing() bool { return w.State == Down || w.State == Wrong }

// CertSoon tells whether the certificate ends within two weeks.
func (w Watch) CertSoon() bool { return w.Until > 0 && w.Until < w.Seen+14*86400 }

// WatchEvery are the choices in minutes.
var WatchEvery = []int{1, 5, 15}

const (
	missesTold = 2 // bad looks in a row before anybody hears of it
	hitsTold   = 2 // good ones before it is over
	perRound   = 300
)

// glance is one look, judged.
type glance struct {
	state, why string
	code, ms   int
}

func (g glance) bad() bool { return g.state == Down || g.state == Wrong }

// judge makes one sentence out of the look from inside and the one by name. shut says that the rules of the site keep this
// server out. false means that nobody could look.
func (w *Watch) judge(in, out *core.Seen, shut bool) (g glance, ok bool) {
	first := in
	if first == nil || first.Why == "gone" {
		first = out
	}
	if first == nil || first.Why == "gone" {
		return g, false
	}
	g.code, g.ms = first.Code, first.MS
	switch c := first.Code; {
	case first.Why != "":
		g.state, g.why = Down, first.Why
	case c == 502 || c == 503 || c == 504:
		g.state, g.why = Down, "code"
	case c == 403 && shut:
		g.state = Up
	case c >= 400 && c != 401 && c != 429 || c < 200: // asking for a password or for patience is an answer too
		g.state, g.why = Wrong, "code"
	case c < 300 && !first.Word:
		g.state, g.why = Wrong, "word"
	case out != nil && first != out && (out.Why != "" && out.Why != "gone" || out.Code >= 500):
		// Its own server gets the page and the rest of the world does not.
		g.state, g.why, g.code = Down, "outside", out.Code
	case first.MS > w.Slow:
		g.state = Slow
	default:
		g.state = Up
	}
	return g, true
}

// step takes a look in and tells what became of it: "down", "back" or "". secs is the time since the look before, and
// good how much of it the site was there. A look stands for the time until the next one.
func (w *Watch) step(now int64, g glance) (event string, secs, good int64) {
	if w.Seen > 0 {
		// While the panel was off nobody looked, so that time does not count.
		secs = min(max(now-w.Seen, 0), int64(max(w.Every, 5))*60+120)
		if w.Misses == 0 {
			good = secs
		}
	}
	w.Seen, w.Code, w.MS = now, g.code, g.ms
	if g.bad() {
		if w.Misses == 0 {
			w.turn = now
		}
		w.Misses, w.Hits, w.Why = w.Misses+1, 0, g.why
		if w.Misses >= missesTold {
			if !w.Failing() {
				event, w.Since = "down", w.turn
			}
			w.State = g.state
		}
		// The next look comes soon, so that a real outage is known quickly and its end too.
		w.Due = now + 60
		if w.Misses > 10 {
			w.Due = now + int64(min(w.Every, 5))*60
		}
		return event, secs, good
	}
	if w.Hits == 0 {
		w.turn = now
	}
	w.Misses, w.Hits = 0, w.Hits+1
	if w.Failing() && w.Hits < hitsTold {
		w.Due = now + 60
		return "", secs, good
	}
	if w.Failing() {
		event = "back"
	}
	if w.Failing() || w.State == "" {
		w.Since = w.turn
	}
	w.State, w.Why = g.state, g.why
	w.Due = now + int64(w.Every)*60
	return event, secs, good
}

const watchCols = `w.site, w.every, w.path, w.word, w.slow, w.state, w.why, w.code, w.ms, w.outside, w.until, w.trusted, w.misses, w.hits, w.turn, w.since, w.seen, w.due`

func (w *Watch) fields() []any {
	return []any{&w.Site, &w.Every, &w.Path, &w.Word, &w.Slow, &w.State, &w.Why, &w.Code, &w.MS, &w.Outside, &w.Until, &w.Trusted, &w.Misses, &w.Hits, &w.turn, &w.Since, &w.Seen, &w.Due}
}

func scanWatch(scan func(...any) error) (w Watch, err error) {
	if err = scan(w.fields()...); errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	return w, err
}

func (p *Panel) keepWatch(ctx context.Context, w *Watch) error {
	_, err := p.DB.ExecContext(ctx, `UPDATE watches SET state = ?, why = ?, code = ?, ms = ?, outside = ?, until = ?, trusted = ?, misses = ?, hits = ?, turn = ?, since = ?, seen = ?, due = ? WHERE site = ?`,
		w.State, w.Why, w.Code, w.MS, w.Outside, w.Until, w.Trusted, w.Misses, w.Hits, w.turn, w.Since, w.Seen, w.Due, w.Site)
	return err
}

// newWatches begins to watch sites that are new. Their first looks are spread over the minutes, and so are all later ones.
func (p *Panel) newWatches(ctx context.Context) error {
	_, err := p.DB.ExecContext(ctx, `INSERT INTO watches (site, due) SELECT id, ? + (id % 15) * 60 FROM sites WHERE id NOT IN (SELECT site FROM watches)`, p.now())
	return err
}

// watched is a site together with its watch.
type watched struct {
	Site
	W Watch
}

// lookAround looks at every site that is due. Only one round runs at a time; a slow one makes the next one wait.
func (p *Panel) lookAround(ctx context.Context) {
	if !p.looking.TryLock() {
		return
	}
	defer p.looking.Unlock()
	if err := p.newWatches(ctx); err != nil {
		slog.Error("new sites are not watched", "err", err)
	}
	due, err := p.dueSites(ctx)
	if err != nil {
		slog.Error("sites not looked at", "err", err)
		return
	}
	p.lookAt(ctx, due)
}

// dueSites are the sites whose turn it is. A site that is paused, also because its traffic is used up or because it moves
// to another server right now, is away on purpose.
func (p *Panel) dueSites(ctx context.Context) ([]watched, error) {
	return store.Query(ctx, p.DB, func(scan func(...any) error) (x watched, err error) {
		x.Site, err = scanSite(func(f ...any) error { return scan(append(f, x.W.fields()...)...) })
		return x, err
	}, `SELECT `+strings.Replace(siteCols, " FROM ", ", "+watchCols+" FROM ", 1)+` JOIN watches w ON w.site = s.id WHERE w.every > 0 AND w.due <= ? AND u.suspended = 0 AND u.over = 0 AND NOT EXISTS (SELECT 1 FROM moves m WHERE m.user = u.id AND m.state = 'away') ORDER BY w.due LIMIT ?`, p.now()+20, perRound)
}

// lookAt asks for the pages, writes down what came back and tells the people concerned.
func (p *Panel) lookAt(ctx context.Context, due []watched) {
	by := map[int64][]watched{}
	for _, x := range due {
		if x.Kind.App() && x.App.Stopped {
			p.note(ctx, &x, nil, nil)
			continue
		}
		by[x.Server] = append(by[x.Server], x)
	}
	var mu sync.Mutex
	var news []event
	var servers sync.WaitGroup
	for server, sites := range by {
		servers.Go(func() {
			inside, outside := p.ask(ctx, server, sites)
			if ctx.Err() != nil {
				return
			}
			for i := range sites {
				x := &sites[i]
				what := p.note(ctx, x, inside[x.ID], outside[x.ID])
				if what != "" {
					mu.Lock()
					news = append(news, event{x.Site, x.W, what})
					mu.Unlock()
				}
			}
		})
	}
	servers.Wait()
	slices.SortFunc(news, func(a, b event) int { return strings.Compare(a.Domain, b.Domain) })
	p.siteNews(ctx, news)
}

// note writes one look down.
func (p *Panel) note(ctx context.Context, x *watched, in, out *core.Seen) string {
	w, now := &x.W, p.now()
	g, ok := w.judge(in, out, x.Gate.StopsSelf(w.Path, peek.Agent))
	if !ok { // nobody could look: the server is away, or the site is only just being made
		_, _ = p.DB.ExecContext(ctx, `UPDATE watches SET due = ? WHERE site = ?`, now+int64(max(w.Every, 1))*60, x.ID)
		return ""
	}
	w.Outside = "elsewhere"
	if out != nil {
		w.Outside = Up
		if out.Why != "" || out.Code >= 500 {
			w.Outside = Down
		}
	}
	for _, s := range []*core.Seen{in, out} {
		if s != nil && s.Why == "" {
			w.Until, w.Trusted = s.Until, s.Trusted
			break
		}
	}
	what, secs, good := w.step(now, g)
	err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		n, ms := 0, 0
		if !g.bad() {
			n, ms = 1, g.ms
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO looks (site, hour, secs, good, ms, n) VALUES (?,?,?,?,?,?) ON CONFLICT (site, hour) DO UPDATE SET secs = looks.secs + excluded.secs, good = looks.good + excluded.good, ms = looks.ms + excluded.ms, n = looks.n + excluded.n`,
			x.ID, now/3600, secs, good, ms, n); err != nil {
			return err
		}
		switch {
		case what == "down":
			_, err := tx.ExecContext(ctx, `INSERT INTO outages (site, began, state, why, code) VALUES (?,?,?,?,?)`, x.ID, w.Since, w.State, w.Why, w.Code)
			return err
		case what == "back":
			_, err := tx.ExecContext(ctx, `UPDATE outages SET ended = ? WHERE site = ? AND ended = 0`, w.Since, x.ID)
			return err
		}
		return nil
	})
	if err == nil {
		err = p.keepWatch(ctx, w)
	}
	if err != nil && ctx.Err() == nil { // also when the site was deleted in the meantime
		slog.Warn("look not written down", "site", x.Domain, "err", err)
		return ""
	}
	return what
}

// ask gets the pages of sites on one server: from the server itself, and by name where that leads there.
func (p *Panel) ask(ctx context.Context, server int64, sites []watched) (inside, outside map[int64]*core.Seen) {
	inside, outside = map[int64]*core.Seen{}, map[int64]*core.Seen{}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return inside, outside
	}
	for part := range slices.Chunk(sites, 30) {
		in := []core.Look{}
		for _, x := range part {
			in = append(in, core.Look{ID: x.ID, Path: x.W.Path, Word: x.W.Word})
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		var out []core.Seen
		if err := c.Call(ctx, "site.look", in, &out, nil); err != nil {
			slog.Warn("sites not looked at", "server", server, "err", err)
		}
		cancel()
		for _, s := range out {
			inside[s.ID] = &s
		}
	}
	own := p.addresses(ctx, server)
	if len(own) == 0 {
		return inside, outside
	}
	var mu sync.Mutex
	var all sync.WaitGroup
	room := make(chan struct{}, 4)
	for _, x := range sites {
		room <- struct{}{}
		all.Go(func() {
			defer func() { <-room }()
			if s := byName(ctx, own, &x); s != nil {
				mu.Lock()
				outside[x.ID] = s
				mu.Unlock()
			}
		})
	}
	all.Wait()
	return inside, outside
}

// byName asks for a page the way visitors do. The connection only ever goes to an address of the site's own server, so
// the name of a customer cannot lead it anywhere else. nil means the name leads to another machine.
func byName(ctx context.Context, own []netip.Addr, x *watched) *core.Seen {
	host := peek.Host(x.Names())
	short, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	all, err := net.DefaultResolver.LookupNetIP(short, "ip", host)
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(all, func(a netip.Addr) bool { return slices.Contains(own, a.Unmap()) })
	if i < 0 {
		return nil
	}
	to := all[i].Unmap().String()
	s := peek.Page(ctx, func(ctx context.Context, port string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(to, port))
	}, peek.Question{Names: x.Names(), Path: x.W.Path, Word: x.W.Word})
	return &s
}

type known struct {
	list []netip.Addr
	at   time.Time
}

// addresses are the ones a server has itself.
func (p *Panel) addresses(ctx context.Context, server int64) []netip.Addr {
	p.mu.Lock()
	k := p.hosts[server]
	p.mu.Unlock()
	if time.Since(k.at) < 10*time.Minute {
		return k.list
	}
	k = known{at: time.Now()}
	var texts []string
	if s, err := p.Server(ctx, server); err == nil && s.ID != 1 {
		if h, _, err := net.SplitHostPort(s.Address); err == nil {
			texts = append(texts, h)
		}
	}
	var i engine.Info
	if c, err := p.Engine(ctx, server); err == nil {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if c.Call(ctx, "sys.info", struct{}{}, &i, nil) == nil {
			texts = append(texts, i.IPs...)
		}
		cancel()
	}
	for _, t := range texts {
		if a, err := netip.ParseAddr(t); err == nil && !a.IsLoopback() {
			k.list = append(k.list, a.Unmap())
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hosts == nil {
		p.hosts = map[int64]known{}
	}
	p.hosts[server] = k
	return k.list
}

// What people see and change

// Outage is a time in which a site was not there.
type Outage struct {
	Began int64  `json:"began"`
	Ended int64  `json:"ended"` // 0: it still lasts
	State string `json:"state"`
	Why   string `json:"why"`
	Code  int    `json:"code,omitempty"`
}

// Hour is what was seen in one hour.
type Hour struct {
	At   int64 `json:"at"`
	Secs int64 `json:"secs"` // watched
	Good int64 `json:"good"` // and there
	MS   int64 `json:"ms"`   // the middle of all answers
}

// History is the past of a site. The shares are percent; -1 means nobody looked in that time.
type History struct {
	Day     float64  `json:"day"`
	Week    float64  `json:"week"`
	Month   float64  `json:"month"`
	Hours   []Hour   `json:"hours"` // the last 24
	Outages []Outage `json:"outages"`
}

func share(hours []Hour, since int64) float64 {
	var secs, good int64
	for _, h := range hours {
		if h.At >= since {
			secs, good = secs+h.Secs, good+h.Good
		}
	}
	if secs == 0 {
		return -1
	}
	return float64(good) * 100 / float64(secs)
}

func (p *Panel) Watch(ctx context.Context, u *User, id int64) (Watch, error) {
	if _, err := p.Site(ctx, u, id); err != nil {
		return Watch{}, err
	}
	w, err := scanWatch(p.DB.QueryRowContext(ctx, `SELECT `+watchCols+` FROM watches w WHERE w.site = ?`, id).Scan)
	if errors.Is(err, core.ErrNotFound) { // a site that is only a moment old
		return Watch{Site: id, Every: 15, Path: "/", Slow: 5000}, p.newWatches(ctx)
	}
	return w, err
}

// Watches are those of all sites somebody may see, by the number of the site.
func (p *Panel) Watches(ctx context.Context, u *User) (map[int64]Watch, error) {
	where, args := p.below(u, "s.user")
	all, err := store.Query(ctx, p.DB, scanWatch, `SELECT `+watchCols+` FROM watches w JOIN sites s ON s.id = w.site WHERE `+where, args...)
	out := map[int64]Watch{}
	for _, w := range all {
		out[w.Site] = w
	}
	return out, err
}

func (p *Panel) History(ctx context.Context, u *User, id int64) (h History, err error) {
	if _, err := p.Site(ctx, u, id); err != nil {
		return h, err
	}
	now := p.now()
	hours, err := store.Query(ctx, p.DB, func(scan func(...any) error) (x Hour, err error) {
		var n int64
		err = scan(&x.At, &x.Secs, &x.Good, &x.MS, &n)
		if x.At *= 3600; n > 0 {
			x.MS /= n
		}
		return x, err
	}, `SELECT hour, secs, good, ms, n FROM looks WHERE site = ? AND hour >= ? ORDER BY hour`, id, (now-30*86400)/3600)
	if err != nil {
		return h, err
	}
	h.Day, h.Week, h.Month = share(hours, now-86400), share(hours, now-7*86400), share(hours, now-30*86400)
	h.Hours = slices.DeleteFunc(hours, func(x Hour) bool { return x.At < now-86400 })
	h.Outages, err = store.Query(ctx, p.DB, func(scan func(...any) error) (o Outage, err error) {
		return o, scan(&o.Began, &o.Ended, &o.State, &o.Why, &o.Code)
	}, `SELECT began, ended, state, why, code FROM outages WHERE site = ? ORDER BY began DESC LIMIT 20`, id)
	return h, err
}

// SetWatch changes how a site is watched.
func (p *Panel) SetWatch(ctx context.Context, u *User, id int64, change func(*Watch)) error {
	w, err := p.Watch(ctx, u, id)
	if err != nil {
		return err
	}
	was := w.Every
	change(&w)
	if w.Every != 0 && !slices.Contains(WatchEvery, w.Every) {
		return core.Bad("every", core.T("Choose 1, 5 or 15 minutes, or 0 for not at all.", "1, 5 ya da 15 dakika seçin; 0 hiç demektir."))
	}
	if w.Path, err = core.WatchPath("path", w.Path); err != nil {
		return err
	}
	if w.Word, err = core.Line("word", w.Word, 200); err != nil {
		return err
	}
	if w.Slow < 100 || w.Slow > 10000 {
		return core.Bad("slow", core.T("Choose between 0.1 and 10 seconds.", "0,1 ile 10 saniye arasında seçin."))
	}
	now := p.now()
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE watches SET every = ?, path = ?, word = ?, slow = ?, due = ? WHERE site = ?`, w.Every, w.Path, w.Word, w.Slow, now, id); err != nil {
			return err
		}
		if w.Every == 0 || was == 0 { // what was seen before the break says nothing about now
			if _, err := tx.ExecContext(ctx, `UPDATE watches SET state = '', why = '', misses = 0, hits = 0, since = 0, seen = 0 WHERE site = ?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE outages SET ended = ? WHERE site = ? AND ended = 0`, now, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s, _ := p.Site(ctx, u, id)
		p.Audit(ctx, u, "watch.set", s.Domain)
	}
	return err
}

var ruleLook = auth.Rule{Name: "look", Free: 20, First: 10 * time.Second, Max: 5 * time.Minute, Forget: 10 * time.Minute}

// LookNow looks at a site at once. It counts like every other look.
func (p *Panel) LookNow(ctx context.Context, u *User, id int64) (Watch, error) {
	w, err := p.Watch(ctx, u, id)
	if err != nil {
		return w, err
	}
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return w, err
	}
	if wait := p.limit.Take(ruleLook, fmt.Sprint(id)); wait > 0 {
		return w, tooMany(wait)
	}
	if t, err := p.user(ctx, p.DB, s.User); err != nil || t.Suspended || t.Over || s.Kind.App() && s.App.Stopped {
		return w, errors.Join(err, core.Conflict(core.T("This site is paused.", "Bu site duraklatılmış.")))
	}
	if err := p.Away(ctx, s.User); err != nil {
		return w, err
	}
	for n := 0; !p.looking.TryLock(); n++ {
		if n == 50 || ctx.Err() != nil {
			return w, core.Conflict(core.T("Many sites are being looked at right now. Try again in a minute.", "Şu anda birçok siteye bakılıyor. Bir dakika sonra yeniden deneyin."))
		}
		time.Sleep(200 * time.Millisecond)
	}
	defer p.looking.Unlock()
	if w, err = p.Watch(ctx, u, id); err != nil {
		return w, err
	}
	p.lookAt(ctx, []watched{{s, w}})
	return p.Watch(ctx, u, id)
}
