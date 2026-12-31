package panel

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Whoever comes from another panel brings an archive of it, or lets the panel fetch the files. First it is looked into,
// then somebody decides who gets it, and from there on it comes back like a backup.

// Import is one of them. It waits a week for a decision.
type Import struct {
	ID      int64         `json:"id"`
	By      int64         `json:"by"`
	Server  int64         `json:"server"`
	Domain  string        `json:"domain,omitempty"`
	State   string        `json:"state"` // new, looking, ready, importing or done
	Found   *engine.Found `json:"found,omitempty"`
	Error   *core.Text    `json:"error,omitempty"`
	User    int64         `json:"user,omitempty"` // who got it
	Task    int64         `json:"task,omitempty"`
	Created int64         `json:"created"`
	stage   string
}

// Title is the main domain in it.
func (i Import) Title() string {
	if i.Found != nil && len(i.Found.Parcel.Sites) > 0 {
		return i.Found.Parcel.Sites[0].Domain
	}
	return i.Domain
}

// KindName is the panel it comes from.
func (i Import) KindName() string {
	if i.Found == nil {
		return ""
	}
	return map[string]string{"cpanel": "cPanel", "plesk": "Plesk", "cyberpanel": "CyberPanel"}[i.Found.Kind]
}

const importCols = `SELECT id, owner, server, domain, state, found, error, coalesce(user, 0), task, created, stage FROM imports WHERE `

func scanImport(scan func(...any) error) (i Import, err error) {
	var found, bad string
	if err = scan(&i.ID, &i.By, &i.Server, &i.Domain, &i.State, &found, &bad, &i.User, &i.Task, &i.Created, &i.stage); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = core.ErrNotFound
		}
		return i, err
	}
	if found != "" {
		i.Found = &engine.Found{}
		if err = json.Unmarshal([]byte(found), i.Found); err != nil {
			return i, err
		}
	}
	if bad != "" {
		i.Error = &core.Text{}
		_ = json.Unmarshal([]byte(bad), i.Error)
	}
	return i, nil
}

func (p *Panel) Imports(ctx context.Context, u *User) ([]Import, error) {
	if !u.Staff() {
		return nil, core.ErrDenied
	}
	return store.Query(ctx, p.DB, scanImport, importCols+`(owner = ? OR ? = 'admin') ORDER BY id DESC LIMIT 200`, u.ID, u.Role)
}

func (p *Panel) Import(ctx context.Context, u *User, id int64) (Import, error) {
	if !u.Staff() {
		return Import{}, core.ErrDenied
	}
	return scanImport(p.DB.QueryRowContext(ctx, importCols+`id = ? AND (owner = ? OR ? = 'admin')`, id, u.ID, u.Role).Scan)
}

// NewImport makes a place for an archive on a server.
func (p *Panel) NewImport(ctx context.Context, u *User, server int64, domain string) (int64, error) {
	if !u.Staff() {
		return 0, core.ErrDenied
	}
	if u.Role != Admin || server == 0 {
		server = u.Server
	}
	if domain != "" {
		var err error
		if domain, err = core.Domain("domain", domain); err != nil {
			return 0, err
		}
	}
	var open int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM imports WHERE owner = ? AND state <> 'done'`, u.ID).Scan(&open); err != nil {
		return 0, err
	}
	if open >= 10 {
		return 0, core.Conflict(core.T("Ten imports are waiting already. Finish or delete one first.", "Zaten on içe aktarma bekliyor. Önce birini bitirin ya da silin."))
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return 0, err
	}
	var stage string
	if err := c.Call(ctx, "import.new", struct{}{}, &stage, nil); err != nil {
		return 0, err
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO imports (stage, owner, server, domain, state, created) VALUES (?,?,?,?,'new',?)`, stage, u.ID, server, domain, p.now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

var errImportBusy = core.Conflict(core.T("This import is being worked on. Wait until it is done.", "Bu içe aktarma üzerinde çalışılıyor. Bitmesini bekleyin."))

// SendImport takes the archive, or a database dump for files that are here already.
func (p *Panel) SendImport(ctx context.Context, u *User, id int64, dump bool, r io.Reader) error {
	i, err := p.Import(ctx, u, id)
	if err != nil {
		return err
	}
	if want := map[bool]string{false: "new", true: "ready"}[dump]; i.State != want {
		return errImportBusy
	}
	c, err := p.Engine(ctx, i.Server)
	if err != nil {
		return err
	}
	q := url.Values{"stage": {i.stage}, "what": {"archive"}}
	if dump {
		q.Set("what", "dump")
	}
	return c.Put(ctx, "import.put", q, r)
}

// work moves an import on in the background. It ends in the state then, or back in the one before.
func (p *Panel) work(ctx context.Context, u *User, i *Import, before, now, then string, title core.Text, do func(ctx context.Context, log func(string)) error) (int64, error) {
	res, err := p.DB.ExecContext(ctx, `UPDATE imports SET state = ?, error = '' WHERE id = ? AND state = ?`, now, i.ID, before)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return 0, errors.Join(err, errImportBusy)
	}
	task, err := p.start(ctx, u, title, "/imports/"+itoa(i.ID), 24*time.Hour, func(ctx context.Context, log func(string)) (err error) {
		state, bad := before, ""
		defer func() { // also when something went badly wrong
			_, e := p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE imports SET state = ?, error = ? WHERE id = ?`, state, bad, i.ID)
			err = errors.Join(err, e)
		}()
		if err := do(ctx, log); err != nil {
			raw, _ := json.Marshal(core.AsError(err).Msg)
			bad = string(raw)
			return err
		}
		state = then
		return nil
	})
	if err != nil {
		_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE imports SET state = ? WHERE id = ?`, before, i.ID)
		return 0, err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE imports SET task = ? WHERE id = ?`, task, i.ID)
	return task, err
}

// AddDump takes the database out of the dump that was sent.
func (p *Panel) AddDump(ctx context.Context, u *User, id int64) (int64, error) {
	i, err := p.Import(ctx, u, id)
	if err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, i.Server)
	if err != nil {
		return 0, err
	}
	return p.work(ctx, u, &i, "ready", "looking", "ready", core.T("Look into a database dump", "Veritabanı dökümüne bakılıyor"), func(ctx context.Context, log func(string)) error {
		return p.found(ctx, c, &i, "import.dump", log)
	})
}

// found asks the engine what an import holds and remembers it.
func (p *Panel) found(ctx context.Context, c *wire.Client, i *Import, op string, log func(string)) error {
	var f engine.Found
	if err := c.Call(ctx, op, map[string]string{"stage": i.stage, "domain": i.Domain}, &f, log); err != nil {
		return err
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE imports SET found = ? WHERE id = ?`, string(raw), i.ID)
	return err
}

// Fetch is a server whose files are copied.
type Fetch struct {
	bridge.Login
	Path   string `json:"path"`
	Domain string `json:"domain"`
}

// LookImport finds out what is in the archive. With from it copies the files first. domain names the website when the
// archive does not come from a panel.
func (p *Panel) LookImport(ctx context.Context, u *User, id int64, domain string, from *Fetch) (int64, error) {
	i, err := p.Import(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if from != nil {
		domain = from.Domain
		if domain == "" && i.Domain == "" {
			return 0, core.Bad("domain", core.T("Write the domain of the website.", "Sitenin alan adını yazın."))
		}
	}
	if domain != "" {
		if i.Domain, err = core.Domain("domain", domain); err != nil {
			return 0, err
		}
		if _, err := p.DB.ExecContext(ctx, `UPDATE imports SET domain = ? WHERE id = ?`, i.Domain, i.ID); err != nil {
			return 0, err
		}
	}
	c, err := p.Engine(ctx, i.Server)
	if err != nil {
		return 0, err
	}
	return p.work(ctx, u, &i, "new", "looking", "ready", core.T("Look into an import", "İçe aktarılacaklara bakılıyor"), func(ctx context.Context, log func(string)) error {
		if from != nil {
			from.Private = u.Role == Admin // a reseller must not reach into the network of the server
			log("› " + from.Host)
			if err := c.Call(ctx, "import.fetch", struct {
				bridge.Login
				Stage string `json:"stage"`
				Path  string `json:"path"`
			}{from.Login, i.stage, from.Path}, nil, log); err != nil {
				return err
			}
		}
		return p.found(ctx, c, &i, "import.look", log)
	})
}

// TakeImport gives everything to a customer. Whoever is not there yet is made first.
func (p *Panel) TakeImport(ctx context.Context, u *User, id, user int64, fresh NewPerson) (task int64, t User, err error) {
	i, err := p.Import(ctx, u, id)
	if err != nil {
		return 0, t, err
	}
	if i.State != "ready" {
		return 0, t, errImportBusy
	}
	if user == 0 {
		fresh.Role, fresh.Server = Customer, i.Server
		if t, err = p.AddPerson(ctx, u, fresh); err != nil {
			return 0, t, err
		}
	} else if t, err = p.Person(ctx, u, user); err != nil {
		return 0, t, err
	}
	if t.Server != i.Server {
		return 0, t, core.Bad("user", core.T("The archive lies on another server than this customer. Choose a customer of that server or make a new one.", "Arşiv bu müşterininkinden başka bir sunucuda. O sunucudan bir müşteri seçin ya da yenisini oluşturun."))
	}
	if t.Suspended {
		return 0, t, errPaused
	}
	c, err := p.Engine(ctx, i.Server)
	if err != nil {
		return 0, t, err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE imports SET user = ? WHERE id = ?`, t.ID, i.ID); err != nil {
		return 0, t, err
	}
	p.Audit(ctx, u, "import.take", i.Title()+" "+t.Email)
	who := t
	task, err = p.work(ctx, u, &i, "ready", "importing", "done", core.Tf("Import %s", "%s içe aktarılıyor", core.ShowDomain(i.Title())), func(ctx context.Context, log func(string)) error {
		if err := p.take(ctx, u, &who, &i, c, log); err != nil {
			return err
		}
		if err := c.Call(ctx, "import.drop", map[string]string{"stage": i.stage}, nil, nil); err != nil {
			log("! " + core.AsError(err).Msg.In(u.Locale)) // it is swept away later
		}
		return nil
	})
	return task, t, err
}

func (p *Panel) take(ctx context.Context, u, t *User, i *Import, c *wire.Client, log func(string)) error {
	var info engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &info, nil); err != nil {
		return err
	}
	if !info.Ready { // before that nobody knows which versions of PHP there are
		if err := c.Call(ctx, "sys.setup", struct{}{}, nil, log); err != nil {
			return err
		}
	}
	var list []engine.Software
	if err := c.Call(ctx, "software.list", struct{}{}, &list, nil); err != nil {
		return err
	}
	have, php := []string{}, ""
	for _, s := range list {
		if v, ok := strings.CutPrefix(s.Name, "php-"); ok {
			have = append(have, v)
			if v == "8.4" || php == "" {
				php = v
			}
		}
	}
	taken, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) },
		`SELECT name FROM databases WHERE server = ?1 UNION SELECT login FROM databases WHERE server = ?1`, i.Server)
	if err != nil {
		return err
	}
	var a core.Parcel
	if err := c.Call(ctx, "import.ready", map[string]any{"stage": i.stage, "account": t.Account, "taken": taken, "php": cmp.Or(php, "8.4"), "have": have}, &a, log); err != nil {
		return err
	}
	ns := p.NameServers(ctx)
	for n := range a.Zones {
		a.Zones[n].Records = ownNames(a.Zones[n], ns, info.IPs)
	}
	err = p.bringBack(ctx, &back{u: u, t: *t, c: c, src: engine.Source{Stage: i.stage}, parcel: a, pick: Pick{All: true}, fresh: true, log: log})
	if err != nil && !errors.Is(err, errPartly) {
		return err
	}
	// Mail is signed with a key of this server now, and goes out from it.
	for _, m := range a.Mail {
		var id int64
		if p.DB.QueryRowContext(ctx, `SELECT m.id FROM mail_domains m JOIN zones z ON z.name = m.name AND z.user = m.user WHERE m.name = ? AND m.user = ?`, m.Domain, t.ID).Scan(&id) != nil {
			continue
		}
		if e := p.MailToZone(ctx, u, id); e != nil {
			log("! " + m.Domain + ": " + core.AsError(e).Msg.In(u.Locale))
			err = errPartly
		}
	}
	return err
}

// ownNames puts the name servers of this panel in front of the records another panel had.
func ownNames(z core.Zone, ns, ips []string) []core.Record {
	if len(ns) == 0 {
		ns = []string{"ns1." + z.Name, "ns2." + z.Name}
	}
	inside := glue(ns, z.Name)
	out := []core.Record{}
	add := func(r core.Record) {
		r.ID = int64(len(out) + 1)
		out = append(out, r)
	}
	for _, n := range ns {
		add(core.Record{Name: "@", Type: "NS", Value: n})
	}
	for _, n := range inside {
		for _, ip := range ips {
			kind := "A"
			if strings.Contains(ip, ":") {
				kind = "AAAA"
			}
			add(core.Record{Name: n, Type: kind, Value: ip})
		}
	}
	for _, r := range z.Records {
		if !slices.Contains(inside, r.Name) && (r.Type != "NS" || r.Name != "@") {
			add(r)
		}
	}
	return out
}

// DropImport deletes an import with everything that was unpacked. What a customer got already stays.
func (p *Panel) DropImport(ctx context.Context, u *User, id int64) error {
	i, err := p.Import(ctx, u, id)
	if err != nil {
		return err
	}
	res, err := p.DB.ExecContext(ctx, `DELETE FROM imports WHERE id = ? AND state NOT IN ('looking', 'importing')`, i.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, errImportBusy)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE tasks SET link = '' WHERE link = ?`, "/imports/"+itoa(i.ID)); err != nil {
		return err
	}
	c, err := p.Engine(ctx, i.Server)
	if err != nil {
		return err
	}
	return c.Call(ctx, "import.drop", map[string]string{"stage": i.stage}, nil, nil)
}

// oldImports deletes what nobody has decided about for a week. It takes room on the server.
func (p *Panel) oldImports(ctx context.Context) {
	all, err := store.Query(ctx, p.DB, scanImport, importCols+`created < ? AND state NOT IN ('looking', 'importing')`, p.now()-7*86400)
	if err != nil {
		slog.Error("old imports not removed", "err", err)
		return
	}
	root := &User{Role: Admin}
	for _, i := range all {
		if err := p.DropImport(ctx, root, i.ID); err != nil {
			slog.Warn("old import not removed", "import", i.ID, "err", err)
		}
	}
}
