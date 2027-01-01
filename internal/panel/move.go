package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// An account moves to another server in two rounds. The first one runs while the sites are up and proves that everything
// works on the other side. Then the sites are paused, a second round brings what changed, and the panel looks at the new
// server from there on. The old server passes visitors on and goes on answering for DNS and mail, because names lead to
// it for a while. The copy on it stays until somebody deletes it.

// Moving is an account on its way, or one whose old copy is still there.
type Moving struct {
	User   int64  `json:"user"`
	Source int64  `json:"source"`
	Target int64  `json:"target"`
	From   string `json:"from"` // their names
	To     string `json:"to"`
	At     int64  `json:"at"`
	State  string `json:"state"` // going, away, moved, clearing or failed
	Lead   *Lead  `json:"lead,omitempty"`
	synced int64
	rest   rest
}

// Lead is what people have to change where a name is looked after elsewhere, and in their mail programs.
type Lead struct {
	IPs     []string `json:"ips"`      // of the new server
	Host    string   `json:"host"`     // its name
	OldHost string   `json:"old_host"` // the name mail programs may still have
}

// rest is what has to be deleted on the server that is not used.
type rest struct {
	Databases []engine.Database
	Domains   []string // of mail
	Was, Is   []string // the addresses of the old and the new server, for mail in the browser
	Turned    int64    // when the account began to live on the new one
	Loose     bool     // something is left to do after the move
}

const moveCols = `SELECT m.user, m.source, m.target, a.name, b.name, m.at, m.state, m.synced, m.rest FROM moves m JOIN servers a ON a.id = m.source JOIN servers b ON b.id = m.target WHERE `

func scanMove(scan func(...any) error) (m Moving, err error) {
	var raw string
	if err = scan(&m.User, &m.Source, &m.Target, &m.From, &m.To, &m.At, &m.State, &m.synced, &raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return m, err
	}
	for _, s := range []struct {
		id   int64
		name *string
	}{{m.Source, &m.From}, {m.Target, &m.To}} {
		if *s.name == "" {
			*s.name, _ = os.Hostname()
		}
	}
	return m, json.Unmarshal([]byte(raw), &m.rest)
}

func (p *Panel) moveOf(ctx context.Context, user int64) (Moving, error) {
	return scanMove(p.DB.QueryRowContext(ctx, moveCols+`m.user = ?`, user).Scan)
}

// MoveOf is the move of somebody u looks after, nil when there is none.
func (p *Panel) MoveOf(ctx context.Context, u *User, user int64) (*Moving, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return nil, err
	}
	m, err := p.moveOf(ctx, t.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil //nolint:nilnil // most accounts never move
	}
	if m.State == "moved" {
		var i engine.Info
		if c, err := p.Engine(ctx, m.Target); err == nil && c.Call(ctx, "sys.info", struct{}{}, &i, nil) == nil {
			m.Lead = &Lead{IPs: i.IPs, Host: p.Hostname(ctx, m.Target), OldHost: p.Hostname(ctx, m.Source)}
		}
	}
	return &m, err
}

func (p *Panel) Moves(ctx context.Context, u *User) ([]Moving, error) {
	if u.Role != Admin {
		return nil, core.ErrDenied
	}
	return store.Query(ctx, p.DB, scanMove, moveCols+`1 = 1 ORDER BY m.at`)
}

// Away tells whether the sites of somebody are paused for the last round. What they change now would be lost.
func (p *Panel) Away(ctx context.Context, user int64) error {
	var n int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM moves WHERE user = ? AND state = 'away'`, user).Scan(&n); err != nil || n == 0 {
		return err
	}
	return errAway
}

var errAway = core.Conflict(core.T("Your account is moving to another server right now. Try again in a few minutes.", "Hesabınız şu anda başka bir sunucuya taşınıyor. Birkaç dakika sonra yeniden deneyin."))

// notNow turns the refusal into nothing, for what a move brings along anyway.
func notNow(err error) error {
	if errors.Is(err, errAway) {
		return nil
	}
	return err
}

func (p *Panel) writers(user int64) *sync.RWMutex {
	m, _ := p.locks.LoadOrStore("writers:"+itoa(user), &sync.RWMutex{})
	return m.(*sync.RWMutex)
}

// writing stands around everything that writes to the files, databases or sites of an account. It refuses during the last
// round of a move, and that round begins only when everybody is done. It may be used again inside itself.
func (p *Panel) writing(ctx context.Context, user int64) (done func(), err error) {
	w := p.writers(user)
	w.RLock()
	if err := p.Away(ctx, user); err != nil {
		w.RUnlock()
		return nil, err
	}
	return w.RUnlock, nil
}

// patience is how long a move waits for an upload.
const patience = 10 * time.Minute

// quiet waits for what is still being written. The account is away already, so nothing new begins.
func (p *Panel) quiet(ctx context.Context, t *User, log func(string)) error {
	w, begin, told := p.writers(t.ID), time.Now(), false
	for !w.TryLock() { // Lock would make whoever is inside already wait for itself
		if time.Since(begin) > patience {
			return core.Conflict(core.T("Something is still being written to this account, a long upload for instance. Try again later.", "Bu hesaba hâlâ bir şey yazılıyor, uzun bir yükleme olabilir. Daha sonra yeniden deneyin."))
		}
		if !told && time.Since(begin) > time.Second {
			told = true
			log("… " + core.T("Something is still being written, an upload for instance. The move waits for it.", "Hâlâ bir şey yazılıyor, örneğin bir yükleme. Taşıma onu bekliyor.").In(t.Locale))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	w.Unlock()
	return nil
}

func (p *Panel) setMove(ctx context.Context, m *Moving, state string) error {
	raw, err := json.Marshal(m.rest)
	if err != nil {
		return err
	}
	m.State = state
	_, err = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE moves SET state = ?, rest = ?, synced = ? WHERE user = ?`, state, string(raw), m.synced, m.User)
	return err
}

// Move takes an account to another server of this panel.
func (p *Panel) Move(ctx context.Context, u *User, user, to int64) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return 0, err
	}
	s, err := p.Server(ctx, to)
	if err != nil {
		return 0, core.Bad("server", core.T("Choose a server.", "Bir sunucu seçin."))
	}
	if t.Server == to {
		return 0, core.Conflict(core.Tf("The account is on %s already.", "Hesap zaten %s üzerinde.", s.Name))
	}
	c, err := p.Engine(ctx, to)
	if err != nil {
		return 0, err
	}
	old, err := p.moveOf(ctx, user)
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return 0, err
	case old.State == "going" || old.State == "away":
		return 0, core.Conflict(core.T("This account is moving right now.", "Bu hesap şu anda taşınıyor."))
	case old.State != "failed":
		return 0, core.Conflict(core.Tf("The old copy on %s is still there. Delete it first.", "%s üzerindeki eski kopya hâlâ duruyor. Önce onu silin.", old.From))
	}
	if old.State != "failed" || old.Target != to {
		var look engine.MoveLook
		if err := c.Call(ctx, "move.look", map[string]string{"account": t.Account}, &look, nil); err != nil {
			return 0, err
		}
		if look.There {
			return 0, core.Conflict(core.Tf("%s already has a user called %s.", "%s üzerinde %s adında bir kullanıcı zaten var.", s.Name, t.Account))
		}
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO moves (user, source, target, at, state) VALUES (?1,?2,?3,?4,'going')
		ON CONFLICT (user) DO UPDATE SET source = ?2, target = ?3, at = ?4, state = 'going', synced = 0 WHERE moves.state = 'failed'`, t.ID, t.Server, to, p.now())
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, core.Conflict(core.T("This account is moving right now.", "Bu hesap şu anda taşınıyor."))
	}
	p.going.Store(t.ID, true)
	p.Audit(ctx, u, "person.move", t.Email+" → "+s.Name)
	id, err := p.start(ctx, u, core.Tf("Move %s to %s", "%s, %s sunucusuna taşınıyor", t.Email, s.Name), personLink(t.ID), 48*time.Hour, func(ctx context.Context, log func(string)) error {
		defer p.going.Delete(t.ID)
		if old.State == "failed" {
			if err := p.dropCopy(ctx, old.Target, &t, &old.rest, log); err != nil {
				_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE moves SET state = 'failed', target = ? WHERE user = ?`, old.Target, t.ID)
				return err
			}
		}
		return p.move(ctx, u, t.ID, log)
	})
	if err != nil {
		p.going.Delete(t.ID)
	}
	return id, err
}

// mover is one move.
type mover struct {
	*Panel
	u        *User // for whom the engines write
	t        User
	m        Moving
	v        Vault
	repo     engine.Repo
	from, to *wire.Client
	was, is  engine.Info // the two servers
	made     map[int64]string
	log      func(string)
}

func (p *Panel) move(ctx context.Context, u *User, user int64, log func(string)) error {
	defer p.lockAccount(user)()
	x := &mover{Panel: p, made: map[int64]string{}, log: log}
	var err error
	if x.m, err = p.moveOf(ctx, user); err != nil {
		return err
	}
	x.m.rest = rest{}
	started, err := x.run(ctx)
	if err == nil || x.m.State == "moved" {
		return err
	}
	// Nothing has changed for the panel yet. The sites go on where they are.
	log("! " + core.AsError(err).Msg.In(u.Locale))
	log("← " + x.m.From)
	if e := p.backOut(context.WithoutCancel(ctx), &x.m, started, log); e != nil {
		log("! " + core.AsError(e).Msg.In(u.Locale))
	}
	return err
}

// run says whether something was written to the new server.
func (x *mover) run(ctx context.Context) (started bool, err error) {
	p := x.Panel
	if x.t, err = p.user(ctx, p.DB, x.m.User); err != nil {
		return false, err
	}
	if x.v, err = p.vaultOf(ctx, &x.t); err != nil {
		return false, err
	}
	defer p.lockVault(x.v.ID)()
	if x.u, err = p.Root(ctx); err != nil {
		return false, err
	}
	disks, err := p.disks(ctx)
	if err != nil {
		return false, err
	}
	local := disks[0]
	if x.repo, err = p.repo(x.u, &x.v, &local); err != nil {
		return false, err
	}
	if x.from, err = p.Engine(ctx, x.m.Source); err != nil {
		return false, err
	}
	if x.to, err = p.Engine(ctx, x.m.Target); err != nil {
		return false, err
	}
	if err := errors.Join(x.from.Call(ctx, "sys.info", struct{}{}, &x.was, nil), x.to.Call(ctx, "sys.info", struct{}{}, &x.is, nil)); err != nil {
		return false, err
	}
	if address(x.is.IPs) == "" {
		return false, core.Conflict(core.Tf("%s does not know its own address.", "%s kendi adresini bilmiyor.", x.m.To))
	}
	if !x.t.ready {
		if err := p.applyAccount(ctx, x.t.ID, core.Password()); err != nil {
			return false, err
		}
	}
	if !x.is.Ready {
		x.log("› " + x.is.OS)
		if err := x.to.Call(ctx, "sys.setup", struct{}{}, nil, x.log); err != nil {
			return false, err
		}
	}
	var kept int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM snaps WHERE vault = ? AND place = ?`, x.v.ID, local.ID).Scan(&kept); err != nil {
		return false, err
	}

	if _, err := x.round(ctx, false); err != nil {
		return true, err
	}
	if err := p.setMove(ctx, &x.m, "away"); err != nil {
		return true, err
	}
	p.CheckTerms(ctx) // whoever sits in a terminal goes on writing
	if err := p.quiet(ctx, &x.t, x.log); err != nil {
		return true, err
	}
	x.log("‖ " + core.T("The sites are paused for a moment.", "Siteler bir an için duraklatıldı.").In(x.t.Locale))
	began := time.Now()
	var look engine.MoveLook
	if err := x.from.Call(ctx, "move.look", struct{}{}, &look, nil); err != nil {
		return true, err
	}
	if err := x.pause(ctx); err != nil {
		return true, err
	}
	for try := 0; ; try++ {
		parcel, err := x.round(ctx, true)
		if err != nil {
			return true, err
		}
		now, err := p.parcel(ctx, &x.t, 0, false)
		if err != nil {
			return true, err
		}
		if same(parcel, now) {
			break
		}
		if try == 3 { // somebody changes settings all the time
			return true, core.Conflict(core.T("The settings of the account changed again and again during the move. Try later.", "Taşıma sırasında hesabın ayarları durmadan değişti. Daha sonra deneyin."))
		}
		if err := x.pause(ctx); err != nil { // the change may have started a site again
			return true, err
		}
	}
	x.m.synced = look.Now
	if err := p.readTraffic(ctx, x.from, x.m.Source); err != nil { // afterwards only the new server is asked
		slog.Warn("the traffic before a move was not read", "account", x.t.Account, "err", err)
	}
	if err := x.turn(ctx); err != nil {
		return true, err
	}

	// From here on the account lives on the new server. What fails now does not undo the move and is tried again.
	bad := errors.Join(x.catchUp(ctx), p.leave(ctx, &x.m))
	if err := p.cloudFollows(ctx, &x.m, x.log); err != nil {
		slog.Warn("cloudflare did not follow a move", "account", x.t.Account, "err", err)
		x.log("! Cloudflare: " + core.AsError(err).Msg.In(x.t.Locale))
	}
	x.log("✓ " + core.Tf("The sites were away for %s.", "Siteler %s kapalı kaldı.", time.Since(began).Round(time.Second).String()).In(x.t.Locale))
	var scan engine.Scan
	if x.from.Call(ctx, "scan.get", engine.Named{Name: x.t.Account}, &scan, nil) == nil && len(scan.Locked) > 0 {
		x.log("! " + core.Tf("Files that the virus scan locked up stay on the old server: %d.", "Virüs taramasının kilitlediği dosyalar eski sunucuda kalıyor: %d.", len(scan.Locked)).In(x.t.Locale))
	}
	if bad = errors.Join(bad, p.settle(ctx, &x.m), x.tidy(ctx, disks, kept > 0)); bad != nil {
		slog.Error("after a move", "account", x.t.Account, "err", bad)
		x.log("! " + core.AsError(bad).Msg.In(x.t.Locale))
		return true, &core.Error{Status: 500, Code: "partly", Msg: core.T("The account has moved, but something is left to do. The panel tries it again every few minutes.", "Hesap taşındı ama yapılacak bir şey kaldı. Panel birkaç dakikada bir yeniden deniyor.")}
	}
	return true, nil
}

func same(a, b *core.Parcel) bool {
	x, y := *a, *b
	x.Made, y.Made = 0, 0
	x.Owner.Private, y.Owner.Private = "", "" // sealed anew each time
	x.Mail, y.Mail = unsealed(x.Mail), unsealed(y.Mail)
	one, err1 := json.Marshal(x)
	two, err2 := json.Marshal(y)
	return err1 == nil && err2 == nil && string(one) == string(two)
}

// unsealed leaves out the passwords for other mail servers. The panel keeps them itself during a move.
func unsealed(all []core.ParcelMail) []core.ParcelMail {
	all = slices.Clone(all)
	for i := range all {
		if s := all[i].Settings; s != nil {
			c := *s
			c.Ways.Out.Password = ""
			all[i].Settings = &c
		}
	}
	return all
}

// address picks the one that visitors are passed on to.
func address(ips []string) string {
	for _, ip := range ips {
		if !strings.Contains(ip, ":") {
			return ip
		}
	}
	for _, ip := range ips {
		return "[" + ip + "]"
	}
	return ""
}

// round makes a backup on the old server, carries it over and brings it back on the new one.
func (x *mover) round(ctx context.Context, last bool) (*core.Parcel, error) {
	p := x.Panel
	a, err := p.parcel(ctx, &x.t, 0, false)
	if err != nil {
		return nil, err
	}
	var s engine.Snap
	if err := x.from.Call(ctx, "vault.save", map[string]any{"place": x.repo.Place, "name": x.repo.Name, "secret": x.repo.Secret, "parcel": a, "tags": []string{"move"}}, &s, x.log); err != nil {
		return nil, err
	}
	if err := x.carry(ctx, s.Size); err != nil {
		return nil, err
	}
	src := engine.Source{Repo: x.repo, Snap: s.ID}
	call := func(op string, in map[string]any) error {
		in["place"], in["name"], in["secret"], in["snap"] = src.Place, src.Name, src.Secret, src.Snap
		return x.to.Call(ctx, op, in, nil, x.log)
	}

	gone := x.m.rest // what the round before made and nobody has any more
	x.m.rest = rest{}
	need, mail, zones, ids := []string{}, []string{}, []string{}, map[string]int64{}
	for _, d := range a.Databases {
		need = append(need, d.Engine)
		login := d.User
		if login == "" {
			login = d.Name
		}
		x.m.rest.Databases = append(x.m.rest.Databases, engine.Database{Engine: d.Engine, Account: x.t.Account, Name: d.Name, User: login})
	}
	var boxes, lists []string
	for _, m := range a.Mail {
		mail = append(mail, m.Domain)
	}
	doors, err := p.mailIDs(ctx, x.t.ID)
	if err != nil {
		return nil, err
	}
	x.m.rest.Domains = mail
	if len(mail) > 0 {
		need = append(need, "mail")
	}
	for _, z := range a.Zones {
		zones = append(zones, z.Name)
	}
	if len(zones) > 0 {
		need = append(need, "dns")
	}
	if len(a.FTP) > 0 {
		need = append(need, "ftp")
	}
	if err := p.setMove(ctx, &x.m, x.m.State); err != nil {
		return nil, err
	}
	if len(need) > 0 {
		if err := x.to.Call(ctx, "vault.need", map[string]any{"names": slices.Compact(slices.Sorted(slices.Values(need)))}, nil, x.log); err != nil {
			return nil, err
		}
	}
	// Nothing of an earlier owner of these domains may lie there.
	if fresh := slices.DeleteFunc(slices.Clone(mail), func(d string) bool { return slices.Contains(gone.Domains, d) }); len(fresh) > 0 {
		if err := x.to.Call(ctx, "mail.clear", map[string][]string{"domains": fresh}, nil, nil); err != nil {
			return nil, err
		}
	}
	acc, err := p.account(ctx, &x.t)
	if err != nil {
		return nil, err
	}
	if !last {
		acc.Password = core.Password() // nobody knows it, and the old one comes with the next step
	}
	if err := x.to.Call(ctx, "account.apply", acc, nil, nil); err != nil {
		return nil, err
	}
	for _, s := range a.Sites {
		ids[itoa(s.ID)] = s.ID
	}
	if err := call("vault.meta", map[string]any{"account": x.t.Account, "shadow": true, "sites": ids, "mail": mail, "zones": zones, "doors": doors}); err != nil {
		return nil, err
	}

	// The sites stay paused over there until the last round has brought everything.
	for id := range x.made {
		if ids[itoa(id)] == 0 {
			if err := x.to.Call(ctx, "site.remove", map[string]any{"id": id, "files": true}, nil, nil); err != nil {
				return nil, err
			}
			delete(x.made, id)
		}
	}
	for _, s := range a.Sites {
		s.Suspended, s.Behind = true, x.was.IPs
		raw, err := json.Marshal(s.Site)
		if err != nil {
			return nil, err
		}
		if x.made[s.ID] == string(raw) {
			continue
		}
		x.log("› " + s.Domain)
		if err := p.sendSite(ctx, x.m.Target, &s.Site, x.log); err != nil {
			return nil, err
		}
		x.made[s.ID] = string(raw)
	}
	if err := call("move.sync", map[string]any{"account": x.t.Account}); err != nil {
		return nil, err
	}
	for _, d := range gone.Databases {
		if !slices.Contains(x.m.rest.Databases, d) {
			if err := x.to.Call(ctx, "db.drop", d, nil, nil); err != nil {
				return nil, err
			}
		}
	}
	for n, d := range a.Databases {
		x.log("› " + d.Name)
		if err := call("vault.database", map[string]any{"from": d.File(), "fromuser": d.User, "to": x.m.rest.Databases[n], "users": d.Users, "only": true}); err != nil {
			return nil, err
		}
	}
	for _, m := range a.Mail {
		for _, b := range m.Boxes {
			x.log("› " + b.Address)
			if err := call("vault.mail", map[string]any{"from": b.Address, "to": b.Address}); err != nil {
				return nil, err
			}
			boxes = append(boxes, b.Address)
		}
		for _, l := range m.Settings.Lists {
			lists = append(lists, l.Name+"@"+m.Domain)
		}
	}
	if len(boxes)+len(lists) > 0 {
		if err := call("vault.notes", map[string]any{"boxes": boxes, "lists": lists}); err != nil {
			return nil, err
		}
	}
	if last {
		now, err := p.user(ctx, p.DB, x.t.ID) // the traffic of the month may be used up since the beginning
		if err != nil {
			return nil, err
		}
		x.t.Suspended, x.t.Over = now.Suspended, now.Over
		for _, s := range a.Sites {
			s.Suspended, s.Over, s.Behind = x.t.Suspended || x.t.Over, x.t.Over && !x.t.Suspended, x.was.IPs
			if err := p.sendSite(ctx, x.m.Target, &s.Site, x.log); err != nil {
				return nil, err
			}
		}
	}
	return a, nil
}

// carry copies the collection of backups from server to server, only what is not there yet.
func (x *mover) carry(ctx context.Context, unpacked int64) error {
	var have, want engine.MoveLook
	name := map[string]string{"name": x.repo.Name}
	if err := errors.Join(x.from.Call(ctx, "move.look", name, &want, nil), x.to.Call(ctx, "move.look", name, &have, nil)); err != nil {
		return err
	}
	there, config := map[string]int64{}, ""
	for _, f := range have.Files {
		there[f.Name] = f.Size
		if f.Name == "config" {
			config = f.Sum
		}
	}
	i := slices.IndexFunc(want.Files, func(f engine.VaultFile) bool { return f.Name == "config" })
	if i < 0 {
		return core.ErrNotFound
	}
	if len(there) > 0 && config != want.Files[i].Sum { // left from something else
		if err := x.to.Call(ctx, "vault.erase", x.repo, nil, nil); err != nil {
			return err
		}
		clear(there)
	}
	// What was copied last makes the rest visible, so a copy that breaks off is still a sound one.
	order := func(f engine.VaultFile) int {
		return slices.Index([]string{"config", "keys", "data", "index", "snapshots"}, strings.SplitN(f.Name, "/", 2)[0])
	}
	slices.SortStableFunc(want.Files, func(a, b engine.VaultFile) int { return order(a) - order(b) })
	var todo []engine.VaultFile
	var all int64
	for _, f := range want.Files {
		if n, ok := there[f.Name]; !ok || n != f.Size {
			todo = append(todo, f)
			all += f.Size
		}
		delete(there, f.Name)
	}
	if room := all + unpacked; have.Free > 0 && len(have.Files) == 0 && room > have.Free {
		return core.Conflict(core.Tf("%s has %s free, and the account needs about %s.", "%s üzerinde %s boş yer var, hesaba yaklaşık %s gerekiyor.", x.m.To, size(have.Free), size(room)))
	}
	if len(there) > 0 {
		var extra []string
		for f := range there {
			extra = append(extra, f)
		}
		if err := x.to.Call(ctx, "move.drop", map[string]any{"name": x.repo.Name, "files": extra}, nil, nil); err != nil {
			return err
		}
	}
	x.log("→ " + x.m.To + ": " + size(all))
	for n := 0; n < len(todo); {
		end := n + 1
		for end < len(todo) && order(todo[end]) == order(todo[n]) {
			end++
		}
		if err := x.copy(ctx, todo[n:end]); err != nil {
			return err
		}
		n = end
	}
	return nil
}

// copy carries files that do not depend on each other, a few at a time.
func (x *mover) copy(ctx context.Context, files []engine.VaultFile) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	next := make(chan engine.VaultFile)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var bad error
	for range 4 {
		wg.Go(func() {
			for f := range next {
				var err error
				for try := range 3 {
					if err = x.one(ctx, f.Name); err == nil || ctx.Err() != nil {
						break
					}
					time.Sleep(time.Duration(try+1) * 2 * time.Second)
				}
				if err != nil {
					mu.Lock()
					if bad == nil {
						bad = err
					}
					mu.Unlock()
					cancel()
				}
			}
		})
	}
	for _, f := range files {
		select {
		case next <- f:
		case <-ctx.Done():
		}
	}
	close(next)
	wg.Wait()
	if bad == nil {
		bad = ctx.Err()
	}
	return bad
}

func (x *mover) one(ctx context.Context, file string) error {
	q := url.Values{"name": {x.repo.Name}, "file": {file}}
	r, _, err := x.from.Get(ctx, "move.file", q)
	if err != nil {
		return err
	}
	defer r.Close()
	return x.to.Put(ctx, "move.file", q, r)
}

// pause stops everything of the account on the old server that could still write.
func (x *mover) pause(ctx context.Context) error {
	acc, err := x.account(ctx, &x.t)
	if err != nil {
		return err
	}
	acc.Suspended = true
	if err := x.from.Call(ctx, "account.apply", acc, nil, nil); err != nil {
		return err
	}
	if err := x.from.Call(ctx, "cron.apply", map[string]any{"account": x.t.Account, "jobs": []core.Job{}}, nil, nil); err != nil {
		return err
	}
	if err := x.pushFTP(ctx, x.m.Source); err != nil {
		return err
	}
	if err := x.doors(ctx, x.m.Source); err != nil { // calendars and contacts
		return err
	}
	sites, err := store.Query(ctx, x.DB, scanSite, `SELECT `+siteCols+` WHERE s.user = ?`, x.t.ID)
	if err != nil {
		return err
	}
	for _, s := range sites {
		s.Suspended = true
		if err := x.from.Call(ctx, "site.apply", s.Site, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// catchUp brings what happened to the account itself during the last round: somebody paused it, its traffic is used up,
// or it has another package or key. While the sites are away, applyAccount and applyAll leave the old server alone.
func (x *mover) catchUp(ctx context.Context) error {
	t, err := x.user(ctx, x.DB, x.t.ID)
	if err != nil {
		return err
	}
	err = x.applyAccount(ctx, t.ID, "")
	if t.Suspended != x.t.Suspended || t.Over != x.t.Over {
		err = errors.Join(err, x.applyAll(ctx, t.ID, x.log))
	}
	return err
}

// turn makes the panel look at the new server.
func (x *mover) turn(ctx context.Context) error {
	p, to := x.Panel, x.m.Target
	addresses := newAddresses(x.was.IPs, x.is.IPs)
	was, is := p.Hostname(ctx, x.m.Source), p.Hostname(ctx, to)
	host := func(v string) string { // of the servers themselves, for instance in MX records
		if bare := strings.TrimSuffix(v, "."); was != "" && is != "" && strings.EqualFold(bare, was) {
			return is
		}
		return v
	}
	ids := []int64{x.m.Source, to}
	slices.Sort(ids)
	for _, id := range ids {
		defer p.lock(-id)()
		defer p.lock(-1000 - id)()
	}
	x.m.State, x.m.rest.Loose = "moved", true
	x.m.rest.Was, x.m.rest.Is, x.m.rest.Turned = x.was.IPs, x.is.IPs, x.m.synced
	raw, err := json.Marshal(x.m.rest)
	if err != nil {
		return err
	}
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		for _, table := range []string{"sites", "databases", "mail_domains", "zones", "vaults"} {
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET server = ? WHERE user = ?`, to, x.t.ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET server = ?, ready = 1 WHERE id = ?`, to, x.t.ID); err != nil {
			return err
		}
		sites, err := store.Query(ctx, tx, scanSite, `SELECT `+siteCols+` WHERE s.user = ?`, x.t.ID)
		if err != nil {
			return err
		}
		for _, s := range sites {
			s.Behind = x.was.IPs
			if err := keepSpec(ctx, tx, &s.Site); err != nil {
				return err
			}
		}
		zones, err := store.Query(ctx, tx, scanZone, zoneCols+`user = ?`, x.t.ID)
		if err != nil {
			return err
		}
		for _, z := range zones {
			for i := range z.Records {
				r := &z.Records[i]
				if r.Value = addresses(r.Value); r.Type == "MX" || r.Type == "CNAME" {
					r.Value = host(r.Value)
				}
			}
			recs, err := json.Marshal(z.Records)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE zones SET records = ? WHERE id = ?`, string(recs), z.ID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE moves SET state = 'moved', synced = ?, rest = ? WHERE user = ?`, x.m.synced, string(raw), x.t.ID)
		return err
	})
	if err != nil {
		x.m.State = "away"
		return err
	}
	x.t.Server, x.v.Server = to, to
	return nil
}

// leave turns the sites on the old server into signs that lead to the new one.
func (p *Panel) leave(ctx context.Context, m *Moving) error {
	from, err := p.Engine(ctx, m.Source)
	if err != nil {
		return err
	}
	to, err := p.Engine(ctx, m.Target)
	if err != nil {
		return err
	}
	var i engine.Info
	if err := to.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return err
	}
	sites, err := store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE s.user = ?`, m.User)
	if err != nil {
		return err
	}
	var bad error
	for _, s := range sites {
		sign := core.Site{ID: s.ID, Account: s.Account, Domain: s.Domain, Aliases: s.Aliases, Kind: core.KindProxy, Proxy: "https://" + address(i.IPs), Dir: s.Dir, Public: s.Public, Cert: s.Cert, ForceHTTPS: s.ForceHTTPS, OnlyCloud: s.OnlyCloud, Sign: true}
		bad = errors.Join(bad, from.Call(ctx, "site.apply", sign, nil, nil))
	}
	return bad
}

// cloudFollows leads the names somebody has at Cloudflare to the new server, and builds the tunnel anew there. It can be
// done again.
func (p *Panel) cloudFollows(ctx context.Context, m *Moving, log func(string)) error {
	cl, err := p.cloud(ctx, m.User)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer p.cloudLock(m.User)()
	sites, err := p.cloudSites(ctx, m.User)
	if err != nil {
		return err
	}
	var bad error
	account, tunnel := "", false
	for _, s := range sites {
		account = s.Account
		if s.Cloud.Tunnel {
			zones, err := p.cloudZones(ctx, m.User, cl.client, false)
			if err == nil && !tunnel {
				_, err = p.digTunnel(ctx, &s, cl.client, zoneOf(zones, s.Domain).Account.ID, log)
			}
			if err == nil && !tunnel {
				err = p.leadTunnel(ctx, m.User, m.Target, s.Account)
			}
			if err != nil {
				bad = errors.Join(bad, err)
				continue
			}
			tunnel = true
		}
		bad = errors.Join(bad, p.point(ctx, &s, s.Names(), s.Cloud.Tunnel, log))
	}
	if bad == nil && account != "" {
		bad = p.leadTunnel(ctx, m.User, m.Source, account) // no name comes through the old one any more
	}
	return bad
}

// settle starts what belongs to an account beside its sites on the new server, and tells the old one what is left to it.
func (p *Panel) settle(ctx context.Context, m *Moving) error {
	t, err := p.user(ctx, p.DB, m.User)
	if err != nil {
		return err
	}
	err = p.pushJobs(ctx, &t)
	for _, id := range []int64{m.Target, m.Source} {
		func() {
			defer p.lock(-id)()
			err = errors.Join(err, p.pushMail(ctx, id))
		}()
		func() {
			defer p.lock(-1000 - id)()
			err = errors.Join(err, p.pushDNS(ctx, id))
		}()
		err = errors.Join(err, p.pushFTP(ctx, id))
	}
	if err = errors.Join(err, p.followMail(ctx, m)); err != nil {
		return err
	}
	m.rest.Loose = false
	return p.setMove(ctx, m, "moved")
}

// tidy leaves one backup of the move. Without a place on the servers themselves, none stays.
func (x *mover) tidy(ctx context.Context, disks []Depot, kept bool) error {
	// Backups on other disks of the old server do not come along.
	for _, pl := range disks[1:] {
		if _, err := x.DB.ExecContext(ctx, `DELETE FROM snaps WHERE vault = ? AND place = ?`, x.v.ID, pl.ID); err != nil {
			return err
		}
	}
	local := &disks[0]
	if local.Off && !kept {
		return errors.Join(x.to.Call(ctx, "vault.erase", x.repo, nil, nil), x.from.Call(ctx, "vault.erase", x.repo, nil, nil))
	}
	var all []engine.Snap
	if err := x.to.Call(ctx, "vault.list", x.repo, &all, nil); err != nil {
		return err
	}
	slices.SortFunc(all, func(a, b engine.Snap) int { return int(b.At - a.At) })
	var old []string
	first := true
	for _, s := range all {
		if slices.Contains(s.Tags, "move") {
			if !first {
				old = append(old, s.ID)
			}
			first = false
		}
	}
	if len(old) > 0 {
		if err := x.to.Call(ctx, "vault.forget", map[string]any{"place": x.repo.Place, "name": x.repo.Name, "secret": x.repo.Secret, "ids": old}, nil, nil); err != nil {
			return err
		}
	}
	return x.lookAgain(ctx, x.u, &x.v, local)
}

// backOut leaves everything on the old server as it was, and takes the unfinished copy away from the new one.
func (p *Panel) backOut(ctx context.Context, m *Moving, started bool, log func(string)) error {
	t, err := p.user(ctx, p.DB, m.User)
	if err != nil {
		return err
	}
	away := m.State == "away"
	if err := p.setMove(ctx, m, "failed"); err != nil {
		return err
	}
	if away {
		err = errors.Join(p.applyAccount(ctx, t.ID, ""), p.applyAll(ctx, t.ID, log), p.pushJobs(ctx, &t), p.pushFTP(ctx, m.Source), p.doors(ctx, m.Source))
	}
	if started {
		err = errors.Join(err, p.dropCopy(ctx, m.Target, &t, &m.rest, log))
	}
	if err == nil {
		_, err = p.DB.ExecContext(ctx, `DELETE FROM moves WHERE user = ?`, t.ID)
	}
	return err
}

// dropCopy deletes an account on a server the panel does not use for it.
func (p *Panel) dropCopy(ctx context.Context, server int64, t *User, r *rest, log func(string)) error {
	if t.Server == server {
		return core.ErrDenied // that one is in use
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	for _, d := range r.Databases {
		log("× " + d.Name)
		if err := c.Call(ctx, "db.drop", d, nil, nil); err != nil {
			return err
		}
	}
	log("× " + t.Account)
	if err := c.Call(ctx, "account.remove", map[string]any{"name": t.Account, "post": true}, nil, log); err != nil && core.AsError(err).Code != "not_found" {
		return err
	}
	if len(r.Domains) > 0 {
		if err := func() error {
			defer p.lock(-server)()
			return p.pushMail(ctx, server)
		}(); err != nil {
			return err
		}
		if err := p.clearMail(ctx, server, nil, r.Domains); err != nil {
			return err
		}
	}
	if err := func() error {
		defer p.lock(-1000 - server)()
		return p.pushDNS(ctx, server)
	}(); err != nil {
		return err
	}
	v, err := p.vaultOf(ctx, t)
	if err != nil {
		return err
	}
	root, err := p.Root(ctx)
	if err != nil {
		return err
	}
	disks, err := p.disks(ctx)
	if err != nil {
		return err
	}
	for i := range disks {
		repo, err := p.repo(root, &v, &disks[i])
		if err != nil {
			return err
		}
		if err := c.Call(ctx, "vault.erase", repo, nil, nil); err != nil && i == 0 { // the server may not have the others
			return err
		}
	}
	return nil
}

// disks are the places that every server has for itself, the usual folder first.
func (p *Panel) disks(ctx context.Context) ([]Depot, error) {
	all, err := p.depots(ctx, &User{Role: Admin})
	all = slices.DeleteFunc(all, func(l Depot) bool { return l.Kind != "local" })
	if err == nil && len(all) == 0 {
		err = core.ErrNotFound
	}
	return all, err
}

// ClearMove deletes the old copy. It refuses while names still lead to the old server, unless anyway is set.
func (p *Panel) ClearMove(ctx context.Context, u *User, user int64, anyway bool) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return 0, err
	}
	m, err := p.moveOf(ctx, user)
	if err != nil {
		return 0, err
	}
	if m.State != "moved" && m.State != "clearing" {
		return 0, core.Conflict(core.T("There is no old copy to delete.", "Silinecek eski bir kopya yok."))
	}
	if !anyway && m.State == "moved" {
		if names := p.StillOld(ctx, &m); len(names) > 0 {
			list := strings.Join(names, ", ")
			return 0, core.Conflict(core.Tf("These names still lead to %s: %s. Change them where the DNS is looked after, and wait a day.", "Şu adlar hâlâ %s sunucusuna gidiyor: %s. DNS'in yönetildiği yerde değiştirin ve bir gün bekleyin.", m.From, list))
		}
	}
	p.Audit(ctx, u, "person.move.clear", t.Email+" ← "+m.From)
	return p.start(ctx, u, core.Tf("Delete the old copy of %s", "%s hesabının eski kopyası siliniyor", t.Email), personLink(t.ID), 6*time.Hour, func(ctx context.Context, log func(string)) error {
		return p.clearMove(ctx, user, log)
	})
}

func (p *Panel) clearMove(ctx context.Context, user int64, log func(string)) error {
	defer p.lockAccount(user)()
	m, err := p.moveOf(ctx, user)
	if err != nil {
		return err
	}
	t, err := p.user(ctx, p.DB, user)
	if err != nil {
		return err
	}
	if m.State == "moved" {
		if err := p.followMail(ctx, &m); err != nil {
			return err
		}
	}
	if _, err := p.tunnelRow(ctx, user, m.Source); err == nil { // the names still come through the tunnel of the old server
		if err := p.cloudFollows(ctx, &m, log); err != nil {
			return err
		}
	}
	if err := p.setMove(ctx, &m, "clearing"); err != nil {
		return err
	}
	if err := p.dropCopy(ctx, m.Source, &t, &m.rest, log); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM moves WHERE user = ?`, user); err != nil {
		return err
	}
	// Nobody stands in front of the new server any more.
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		sites, err := store.Query(ctx, tx, scanSite, `SELECT `+siteCols+` WHERE s.user = ?`, user)
		if err != nil {
			return err
		}
		for _, s := range sites {
			s.Behind = nil
			if err := keepSpec(ctx, tx, &s.Site); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return errors.Join(p.applyAll(ctx, user, log), p.doors(ctx, m.Target))
}

// StillOld lists the names of a moved account that lead to its old server.
func (p *Panel) StillOld(ctx context.Context, m *Moving) []string {
	c, err := p.Engine(ctx, m.Source)
	if err != nil {
		return nil
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	leads := func(host string) bool {
		ips, _ := net.DefaultResolver.LookupHost(ctx, host)
		return slices.ContainsFunc(ips, func(ip string) bool { return slices.Contains(i.IPs, ip) })
	}
	text := func(q string) []string {
		return must(store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, q, m.User))
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var out []string
	ask := func(what string, f func() bool) {
		wg.Go(func() {
			if f() {
				mu.Lock()
				out = append(out, what)
				mu.Unlock()
			}
		})
	}
	const most = 40
	for n, name := range text(`SELECT n.name FROM names n JOIN sites s ON s.id = n.site WHERE s.user = ? AND n.name NOT LIKE '*%' ORDER BY n.name`) {
		if n < most {
			ask(core.ShowDomain(name), func() bool {
				if c, z, ok := p.cloudFor(ctx, m.User, name); ok { // from outside one sees only Cloudflare
					have, _ := c.Named(ctx, z.ID, name)
					return slices.ContainsFunc(have, func(r cloudflare.Record) bool { return r.Address() && slices.Contains(i.IPs, r.Content) })
				}
				return leads(name)
			})
		}
	}
	for n, name := range text(`SELECT name FROM mail_domains WHERE user = ? ORDER BY name`) {
		if n < most {
			ask("MX "+core.ShowDomain(name), func() bool {
				all, _ := net.DefaultResolver.LookupMX(ctx, name)
				return slices.ContainsFunc(all, func(x *net.MX) bool { return leads(x.Host) })
			})
		}
	}
	for n, name := range text(`SELECT name FROM zones WHERE user = ? ORDER BY name`) {
		if n < most {
			ask("NS "+core.ShowDomain(name), func() bool {
				all, _ := net.DefaultResolver.LookupNS(ctx, name)
				return slices.ContainsFunc(all, func(x *net.NS) bool { return leads(x.Host) })
			})
		}
	}
	wg.Wait()
	slices.Sort(out)
	return out
}

// followMail brings mail that reached the old server after the move.
func (p *Panel) followMail(ctx context.Context, m *Moving) error {
	boxes := must(store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT address FROM mailboxes WHERE user = ? ORDER BY address`, m.User))
	if len(m.rest.Domains) == 0 {
		return nil
	}
	from, err := p.Engine(ctx, m.Source)
	if err != nil {
		return err
	}
	to, err := p.Engine(ctx, m.Target)
	if err != nil {
		return err
	}
	var look engine.MoveLook
	if err := from.Call(ctx, "move.look", struct{}{}, &look, nil); err != nil {
		return err
	}
	for _, b := range boxes {
		if _, domain, _ := strings.Cut(b, "@"); !slices.Contains(m.rest.Domains, domain) {
			continue
		}
		if err := func() error {
			r, _, err := from.Get(ctx, "move.mail", url.Values{"address": {b}, "since": {strconv.FormatInt(m.synced, 10)}})
			if err != nil {
				return err
			}
			defer r.Close()
			return to.Put(ctx, "move.mail", url.Values{"address": {b}}, r)
		}(); err != nil {
			return fmt.Errorf("%s: %w", b, err)
		}
	}
	if err := p.followLists(ctx, m, from, to); err != nil {
		return err
	}
	m.synced = look.Now
	_, err = p.DB.ExecContext(ctx, `UPDATE moves SET synced = ? WHERE user = ? AND state = 'moved'`, m.synced, m.User)
	return err
}

// followMoves looks after accounts that moved: their late mail, and moves that broke off when the panel stopped.
func (p *Panel) followMoves(ctx context.Context) {
	all, err := store.Query(ctx, p.DB, scanMove, moveCols+`m.state IN ('moved', 'going', 'away')`)
	if err != nil {
		return
	}
	for _, m := range all {
		if _, busy := p.going.Load(m.User); busy {
			continue
		}
		switch {
		case m.State != "moved":
			err = p.backOut(ctx, &m, true, func(string) {})
		case m.rest.Loose:
			err = errors.Join(p.leave(ctx, &m), p.settle(ctx, &m))
		default:
			err = p.followMail(ctx, &m)
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("move not followed up", "user", m.User, "state", m.State, "err", err)
		}
	}
}

// oldServers are those that still pass visitors, mail and questions about names on to a server.
func (p *Panel) oldServers(ctx context.Context, server int64) []int64 {
	return must(store.Query(ctx, p.DB, func(scan func(...any) error) (id int64, err error) { return id, scan(&id) }, `SELECT DISTINCT source FROM moves WHERE target = ? AND state = 'moved'`, server))
}
