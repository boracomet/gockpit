package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/foreign"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Import is what comes in from another panel for one account.
type Import struct {
	User  int64       `json:"user"`
	Name  string      `json:"name"`  // of the file or the server it came from
	State string      `json:"state"` // new, reading, found, working, done, partly or failed
	Error *core.Text  `json:"error,omitempty"`
	Found *core.Found `json:"found,omitempty"`
	Task  int64       `json:"task,omitempty"`
	At    int64       `json:"at"`
	Short []core.Text `json:"short"`          // what the package has no room for
	Lead  *Lead       `json:"lead,omitempty"` // what to change where the names are looked after
	// Suggest is a free short name for a new customer it could go to.
	Suggest string `json:"suggest,omitempty"`
	id      string
	node    int64
}

func (p *Panel) importOf(ctx context.Context, user int64) (*Import, error) {
	var i Import
	var fault, found string
	err := p.DB.QueryRowContext(ctx, `SELECT user, id, server, name, state, error, found, task, at FROM imports WHERE user = ?`, user).Scan(&i.User, &i.id, &i.node, &i.Name, &i.State, &fault, &found, &i.Task, &i.At)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, core.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if fault != "" {
		if err := json.Unmarshal([]byte(fault), &i.Error); err != nil {
			return nil, err
		}
	}
	if found != "" {
		err = json.Unmarshal([]byte(found), &i.Found)
	}
	i.Short = []core.Text{}
	if err == nil && i.State == "found" && i.Found != nil && core.AccountName(i.Found.Name) == nil && !reserved[i.Found.Name] {
		var taken int
		if err = p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM users WHERE account = ?1) + (SELECT count(*) FROM vaults WHERE account = ?1)`, i.Found.Name).Scan(&taken); taken == 0 {
			i.Suggest = i.Found.Name
		}
	}
	return &i, err
}

// ImportOf is the import of an account u looks after, nil when there is none.
func (p *Panel) ImportOf(ctx context.Context, u *User, user int64) (*Import, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return nil, err
	}
	i, err := p.importOf(ctx, t.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil //nolint:nilnil // most accounts never came from elsewhere
	}
	if err != nil {
		return nil, err
	}
	if i.Found != nil && i.State != "done" {
		if i.Short, err = p.short(ctx, &t, i.Found, Pick{All: true}); err != nil {
			return nil, err
		}
	}
	if i.State == "done" || i.State == "partly" {
		var info engine.Info
		if c, err := p.Engine(ctx, t.Server); err == nil && c.Call(ctx, "sys.info", struct{}{}, &info, nil) == nil {
			i.Lead = &Lead{IPs: info.IPs, Host: p.Hostname(ctx, t.Server)}
		}
	}
	return i, nil
}

// ImportRow is one line of the list of imports.
type ImportRow struct {
	User  int64      `json:"user"`
	Email string     `json:"email"`
	Name  string     `json:"name"`
	State string     `json:"state"`
	Error *core.Text `json:"error,omitempty"`
	At    int64      `json:"at"`
}

// Imports lists the imports of all accounts u looks after.
func (p *Panel) Imports(ctx context.Context, u *User) ([]ImportRow, error) {
	where, args := p.below(u, "i.user")
	return store.Query(ctx, p.DB, func(scan func(...any) error) (r ImportRow, err error) {
		fault := ""
		if err = scan(&r.User, &r.Email, &r.Name, &r.State, &fault, &r.At); err == nil && fault != "" {
			err = json.Unmarshal([]byte(fault), &r.Error)
		}
		return r, err
	}, `SELECT i.user, u.email, i.name, i.state, i.error, i.at FROM imports i JOIN users u ON u.id = i.user WHERE `+where+` ORDER BY i.at DESC`, args...)
}

// beginImport makes room for a new import. An older one that nobody took over goes.
//
// An administrator who does not know yet whose it will be reads it into an account of their own, on any server.
func (p *Panel) beginImport(ctx context.Context, u *User, user, server int64, name string) (t User, i Import, err error) {
	if t, err = p.Person(ctx, u, user); err != nil {
		return t, i, err
	}
	if err := p.Away(ctx, t.ID); err != nil {
		return t, i, err
	}
	if name, err = core.Line("file", path.Base(name), 200); err != nil {
		return t, i, err
	}
	defer p.lockAccount(t.ID)()
	if old, err := p.importOf(ctx, t.ID); err == nil {
		if old.State == "reading" || old.State == "working" {
			return t, i, errImporting
		}
		p.dropStage(ctx, old)
	} else if !errors.Is(err, core.ErrNotFound) {
		return t, i, err
	}
	i = Import{User: t.ID, Name: name, State: "new", At: p.now(), id: core.Secret(15), node: t.Server}
	if server != 0 && u.Role == Admin && t.ID == u.ID {
		i.node = server
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM imports WHERE user = ?`, t.ID); err != nil {
		return t, i, err
	}
	_, err = p.DB.ExecContext(ctx, `INSERT INTO imports (user, id, server, name, state, at) VALUES (?,?,?,?,?,?)`, i.User, i.id, i.node, i.Name, i.State, i.At)
	return t, i, err
}

func (p *Panel) dropStage(ctx context.Context, i *Import) {
	if c, err := p.Engine(ctx, i.node); err == nil {
		_ = c.Call(ctx, "import.drop", map[string]string{"id": i.id}, nil, nil) // what stays is swept away after a week
	}
}

// setImport writes how an import goes. found is kept when it is nil.
func (p *Panel) setImport(ctx context.Context, i *Import, state string, fault error, found *core.Found) error {
	text := ""
	if fault != nil {
		b, err := json.Marshal(core.AsError(fault).Msg)
		if err != nil {
			return err
		}
		text = string(b)
	}
	_, err := p.DB.ExecContext(ctx, `UPDATE imports SET state = ?, error = ? WHERE id = ?`, state, text, i.id)
	if err == nil && found != nil {
		// Passwords stay on the server, also the scrambled ones.
		f := *found
		f.Parcel.Mail = slices.Clone(f.Parcel.Mail)
		for n := range f.Parcel.Mail {
			m := &f.Parcel.Mail[n]
			m.Boxes = slices.Clone(m.Boxes)
			for k := range m.Boxes {
				m.Boxes[k].Hash = ""
			}
		}
		f.Parcel.FTP = slices.Clone(f.Parcel.FTP)
		for n := range f.Parcel.FTP {
			f.Parcel.FTP[n].Hash = ""
		}
		var raw []byte
		if raw, err = json.Marshal(f); err == nil {
			_, err = p.DB.ExecContext(ctx, `UPDATE imports SET found = ? WHERE id = ?`, string(raw), i.id)
		}
	}
	return err
}

// ImportUpload takes an archive as it comes in and starts to read it.
func (p *Panel) ImportUpload(ctx context.Context, u *User, user, server int64, name, domain string, r io.Reader) (int64, error) {
	t, i, err := p.beginImport(ctx, u, user, server, name)
	if err != nil {
		return 0, err
	}
	err = p.sendImport(ctx, &t, &i, "archive", r)
	if err != nil {
		p.dropStage(context.WithoutCancel(ctx), &i)
		_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `DELETE FROM imports WHERE id = ?`, i.id)
		return 0, err
	}
	return p.readImport(ctx, u, &t, &i, map[string]any{"domain": strings.TrimSpace(domain)})
}

func (p *Panel) sendImport(ctx context.Context, t *User, i *Import, what string, r io.Reader) error {
	most, err := p.spare(ctx, t)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, i.node)
	if err != nil {
		return err
	}
	return c.Put(ctx, "import.put", url.Values{"id": {i.id}, "what": {what}, "most": {strconv.FormatInt(most, 10)}}, r)
}

// ImportFrom is another server files are fetched from, or a file that is on this one.
type ImportFrom struct {
	Kind     string `json:"kind" form:"kind"` // sftp, ftps, ftp or file
	Host     string `json:"host" form:"host"`
	Login    string `json:"login" form:"login"`
	Password string `json:"password" form:"password"`
	Key      string `json:"key" form:"key"`
	Path     string `json:"path" form:"path"`
	Domain   string `json:"domain" form:"domain"`
	Server   int64  `json:"server" form:"server"` // of this panel, see beginImport
}

func (p *Panel) ImportFetch(ctx context.Context, u *User, user int64, in ImportFrom) (int64, error) {
	ask := map[string]any{"domain": strings.TrimSpace(in.Domain)}
	name := in.Path
	if in.Kind == "file" {
		if u.Role != Admin {
			return 0, core.ErrDenied
		}
		if in.Path = strings.TrimSpace(in.Path); !path.IsAbs(in.Path) {
			return 0, core.Bad("path", core.T("Write the whole path, such as /root/backup.tar.gz.", "/root/yedek.tar.gz gibi tam yolu yazın."))
		}
		ask["file"] = in.Path
	} else {
		f := foreign.From{Kind: in.Kind, Host: in.Host, User: in.Login, Password: in.Password, Key: strings.TrimSpace(in.Key), Path: in.Path, Guard: u.Role != Admin}
		if err := f.Clean(); err != nil {
			e := *core.AsError(err)
			if e.Field == "user" {
				e.Field = "login"
			}
			return 0, &e
		}
		if _, err := core.Domain("domain", in.Domain); err != nil {
			return 0, err
		}
		name = f.Host
		for k, v := range map[string]any{"kind": f.Kind, "host": f.Host, "user": f.User, "password": f.Password, "key": f.Key, "path": f.Path, "guard": f.Guard} {
			ask[k] = v
		}
	}
	t, i, err := p.beginImport(ctx, u, user, in.Server, name)
	if err != nil {
		return 0, err
	}
	return p.readImport(ctx, u, &t, &i, ask)
}

// ImportAgain reads an archive once more, now with the domain it did not tell.
func (p *Panel) ImportAgain(ctx context.Context, u *User, user int64, domain string) (int64, error) {
	t, i, err := p.waiting(ctx, u, user, "new")
	if err != nil {
		return 0, err
	}
	if _, err := core.Domain("domain", domain); err != nil {
		return 0, err
	}
	return p.readImport(ctx, u, &t, i, map[string]any{"domain": domain})
}

// waiting finds an import that stands in one of these states.
func (p *Panel) waiting(ctx context.Context, u *User, user int64, states ...string) (User, *Import, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return t, nil, err
	}
	i, err := p.importOf(ctx, t.ID)
	if err != nil {
		return t, nil, err
	}
	if !slices.Contains(states, i.State) {
		return t, nil, core.Conflict(core.T("This import is not at that point.", "Bu içe aktarma şu an o aşamada değil."))
	}
	if i.node != t.Server && (t.ID != u.ID || u.Role != Admin) {
		return t, nil, core.Conflict(core.T("The account moved to another server in the meantime. Start the import again.", "Hesap bu arada başka bir sunucuya taşındı. İçe aktarmayı yeniden başlatın."))
	}
	return t, i, p.Away(ctx, t.ID)
}

// claimImport changes the state only if it is still the one that was seen, so that two clicks start one task.
func (p *Panel) claimImport(ctx context.Context, i *Import, state string) error {
	res, err := p.DB.ExecContext(ctx, `UPDATE imports SET state = ? WHERE id = ? AND state = ?`, state, i.id, i.State)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, core.Conflict(core.T("This import is running already.", "Bu içe aktarma zaten sürüyor.")))
	}
	return nil
}

func importLink(u *User, user int64) string {
	if user == u.ID {
		return "/import"
	}
	return "/import?user=" + itoa(user)
}

func (p *Panel) readImport(ctx context.Context, u *User, t *User, i *Import, ask map[string]any) (int64, error) {
	most, err := p.spare(ctx, t)
	if err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, i.node)
	if err != nil {
		return 0, err
	}
	if err := p.claimImport(ctx, i, "reading"); err != nil {
		return 0, err
	}
	ask["id"], ask["most"] = i.id, most
	p.Audit(ctx, u, "import.read", t.Account+" "+i.Name)
	id, err := p.start(ctx, u, core.Tf("Read %s", "%s okunuyor", i.Name), importLink(u, t.ID), 19*time.Hour, func(ctx context.Context, log func(string)) error {
		var f core.Found
		err := c.Call(ctx, "import.open", ask, &f, log)
		keep := context.WithoutCancel(ctx)
		if err == nil {
			return p.setImport(keep, i, "found", nil, &f)
		}
		if core.AsError(err).Field == "domain" && ask["host"] == nil {
			return errors.Join(p.setImport(keep, i, "new", err, nil), err)
		}
		p.dropStage(keep, i)
		return errors.Join(p.setImport(keep, i, "failed", err, nil), err)
	})
	if err == nil {
		_, err = p.DB.ExecContext(ctx, `UPDATE imports SET task = ? WHERE id = ?`, id, i.id)
	}
	return id, err
}

// ImportDump adds the dump of a database to what was found.
func (p *Panel) ImportDump(ctx context.Context, u *User, user int64, r io.Reader) error {
	t, i, err := p.waiting(ctx, u, user, "found")
	if err != nil {
		return err
	}
	if err := p.sendImport(ctx, &t, i, "dump", r); err != nil {
		return err
	}
	c, err := p.Engine(ctx, i.node)
	if err != nil {
		return err
	}
	if err := p.claimImport(ctx, i, "reading"); err != nil { // nobody takes over what is just being changed
		return err
	}
	var f core.Found
	keep := context.WithoutCancel(ctx)
	if err := c.Call(ctx, "import.add", map[string]any{"id": i.id}, &f, nil); err != nil {
		return errors.Join(err, p.setImport(keep, i, "found", nil, nil))
	}
	p.Audit(ctx, u, "import.dump", t.Account)
	return p.setImport(keep, i, "found", nil, &f)
}

// GiveImport hands what was read to another account. Without to it goes to a new customer, who is made for it. Nothing is
// taken over yet: whoever does that sees first whether the package has room for it.
func (p *Panel) GiveImport(ctx context.Context, u *User, user, to int64, fresh NewPerson) (n User, err error) {
	if !u.Staff() {
		return n, core.ErrDenied
	}
	t, i, err := p.waiting(ctx, u, user, "found")
	if err != nil {
		return n, err
	}
	if to == 0 {
		if fresh.Parent != 0 {
			if r, err := p.Person(ctx, u, fresh.Parent); err != nil {
				return n, err
			} else if r.Role == Reseller && r.Server != i.node {
				return n, errElsewhere
			}
		}
		if fresh.Email == "" {
			fresh.Email = i.Found.Parcel.Owner.Email
		}
		if fresh.Name == "" {
			fresh.Name, _, _ = strings.Cut(fresh.Email, "@")
		}
		if fresh.Account == "" && i.Suggest != "" { // the name it had there, when it is free here
			fresh.Account = i.Suggest
		}
		fresh.Role, fresh.Server = Customer, i.node
		if n, err = p.AddPerson(ctx, u, fresh); n.ID == 0 {
			return n, err
		}
	} else if n, err = p.Person(ctx, u, to); err != nil {
		return n, err
	}
	if n.Server != i.node {
		return n, errElsewhere
	}
	if err := p.Away(ctx, n.ID); err != nil || n.ID == t.ID {
		return n, err
	}
	defer p.lockAccount(n.ID)()
	if old, err := p.importOf(ctx, n.ID); err == nil {
		if old.State == "reading" || old.State == "working" {
			return n, errImporting
		}
		p.dropStage(ctx, old)
	} else if !errors.Is(err, core.ErrNotFound) {
		return n, err
	}
	gone := false
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM imports WHERE user = ?`, n.ID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE imports SET user = ? WHERE id = ? AND state = 'found'`, n.ID, i.id)
		if err != nil {
			return err
		}
		c, err := res.RowsAffected()
		gone = c == 0
		return err
	}); err != nil {
		return n, err
	}
	if gone {
		return n, errImporting
	}
	p.Audit(ctx, u, "import.give", n.Account+" "+i.Name)
	return n, err
}

var (
	errImporting = core.Conflict(core.T("An import is running for this account. Wait until it is done.", "Bu hesap için bir içe aktarma sürüyor. Bitmesini bekleyin."))
	errElsewhere = core.Conflict(core.T("What was read lies on another server than this account. Read it again for this account.", "Okunanlar bu hesabınkinden başka bir sunucuda. Bu hesap için yeniden okutun."))
)

func (p *Panel) DropImport(ctx context.Context, u *User, user int64) error {
	t, i, err := p.waiting(ctx, u, user, "new", "found", "failed", "done", "partly")
	if err != nil {
		return err
	}
	p.dropStage(ctx, i)
	_, err = p.DB.ExecContext(ctx, `DELETE FROM imports WHERE id = ?`, i.id)
	p.Audit(ctx, u, "import.drop", t.Account+" "+i.Name)
	return err
}

func (k Pick) database(d core.ParcelDB) bool {
	return k.All || slices.Contains(k.Databases, d.Name) || slices.Contains(k.Databases, "site") && slices.Contains(k.Sites, d.Site)
}

// picked counts what of a parcel was chosen.
func (k Pick) picked(a *core.Parcel) map[string]int {
	n := map[string]int{}
	for _, s := range a.Sites {
		if k.All || slices.Contains(k.Sites, s.ID) {
			n["domains"]++
			for _, j := range a.Jobs {
				if j.Site == s.ID {
					n["cron"]++
				}
			}
		}
	}
	for _, d := range a.Databases {
		if k.database(d) {
			n["databases"]++
		}
	}
	for _, m := range a.Mail {
		for _, b := range m.Boxes {
			if k.All || slices.Contains(k.Boxes, b.Address) {
				n["mailboxes"]++
			}
		}
	}
	if k.All {
		n["ftp"] = len(a.FTP)
	}
	return n
}

// short lists what the package of an account, or its reseller, has no room for.
func (p *Panel) short(ctx context.Context, t *User, f *core.Found, k Pick) ([]core.Text, error) {
	need := k.picked(&f.Parcel)
	// What is here already is replaced and needs no place of its own.
	for _, s := range f.Parcel.Sites {
		if !k.All && !slices.Contains(k.Sites, s.ID) {
			continue
		}
		var n int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM sites WHERE user = ? AND domain = ?`, t.ID, s.Domain).Scan(&n); err != nil {
			return nil, err
		}
		need["domains"] -= n
	}
	for _, m := range f.Parcel.Mail {
		for _, b := range m.Boxes {
			if !k.All && !slices.Contains(k.Boxes, b.Address) {
				continue
			}
			var n int
			if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM mailboxes WHERE user = ? AND address = ?`, t.ID, b.Address).Scan(&n); err != nil {
				return nil, err
			}
			need["mailboxes"] -= n
		}
	}
	for _, d := range f.Parcel.Databases {
		if f.Account != t.Account || !k.database(d) { // only after a first try do they have the names they get
			continue
		}
		var n int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM databases WHERE user = ? AND name = ?`, t.ID, d.Name).Scan(&n); err != nil {
			return nil, err
		}
		need["databases"] -= n
	}
	who := []*User{t}
	if t.Role == Customer && t.Parent != 0 {
		if r, err := p.user(ctx, p.DB, t.Parent); err == nil && r.Role == Reseller {
			who = append(who, &r)
		}
	}
	out := []core.Text{}
	for _, x := range who {
		all, err := p.Used(ctx, x)
		if err != nil {
			return nil, err
		}
		for _, s := range all {
			n := need[s.Key]
			if s.Key == "disk" {
				n = int(f.Size >> 20)
			}
			if s.Most >= 0 && n > 0 && s.Used+n > s.Most {
				free := strconv.Itoa(max(s.Most-s.Used, 0))
				if s.Key == "disk" {
					free += " MB"
				}
				t := core.Tf("%s: %d are needed, %s are free.", "%s: %d gerekiyor, %s boş.", s.Title.EN, n, free)
				t.TR = strings.Replace(t.TR, s.Title.EN, s.Title.TR, 1)
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// ImportStart takes over what was found, or parts of it. Sites of the same name in the account are replaced.
func (p *Panel) ImportStart(ctx context.Context, u *User, user int64, k Pick) (int64, error) {
	t, i, err := p.waiting(ctx, u, user, "found", "partly")
	if err != nil {
		return 0, err
	}
	if i.node != t.Server {
		return 0, core.Conflict(core.T("This lies on another server than your own account. Give it to a customer first.", "Bunlar kendi hesabınızınkinden başka bir sunucuda. Önce bir müşteriye verin."))
	}
	k.Files, k.Settings, k.Content = nil, true, true
	if k.empty() {
		return 0, core.Bad("what", core.T("Choose what to take over.", "Neyin alınacağını seçin."))
	}
	short, err := p.short(ctx, &t, i.Found, k)
	if err != nil {
		return 0, err
	}
	if len(short) > 0 {
		all := core.T("The package has no room for this.", "Pakette bunun için yer yok.")
		for _, s := range short {
			all.EN += " " + s.EN
			all.TR += " " + s.TR
		}
		return 0, core.Conflict(all)
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return 0, err
	}
	if err := p.claimImport(ctx, i, "working"); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "import.start", t.Account+" "+i.Name)
	id, err := p.start(ctx, u, core.Tf("Take over %s", "%s alınıyor", i.Name), importLink(u, t.ID), 24*time.Hour, func(ctx context.Context, log func(string)) error {
		keep := context.WithoutCancel(ctx)
		f, err := p.takeOver(ctx, u, t.ID, c, i, k, log)
		if err != nil {
			return errors.Join(p.setImport(keep, i, "partly", err, f), err)
		}
		p.dropStage(keep, i)
		return p.setImport(keep, i, "done", nil, f)
	})
	if err == nil {
		_, err = p.DB.ExecContext(ctx, `UPDATE imports SET task = ? WHERE id = ?`, id, i.id)
	}
	return id, err
}

func (p *Panel) takeOver(ctx context.Context, u *User, user int64, c *wire.Client, i *Import, k Pick, log func(string)) (*core.Found, error) {
	t, err := p.user(ctx, p.DB, user)
	if err != nil {
		return nil, err
	}
	// Databases are chosen by the names they had when the page was shown.
	was := i.Found.Parcel.Databases
	taken, err := store.Query(ctx, p.DB, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT name FROM databases WHERE user = ?1 UNION SELECT login FROM databases WHERE user = ?1 UNION SELECT name FROM ftp WHERE user = ?1`, t.ID)
	if err != nil {
		return nil, err
	}
	var f core.Found
	if err := c.Call(ctx, "import.fit", map[string]any{"id": i.id, "account": t.Account, "taken": taken}, &f, nil); err != nil {
		return nil, err
	}
	if len(was) == len(f.Parcel.Databases) {
		for n, d := range was {
			if at := slices.Index(k.Databases, d.Name); at >= 0 {
				k.Databases[at] = f.Parcel.Databases[n].Name
			}
		}
	}
	b := &back{u: u, t: t, c: c, src: engine.Source{Stage: i.id}, parcel: f.Parcel, pick: k, fresh: true, log: log}
	if err := p.bringBack(ctx, b); err != nil {
		return &f, err
	}
	return &f, p.mailToZones(ctx, b)
}

// ownNames are the records every zone of this panel has: its name servers, and their addresses when they lie in the zone.
func ownNames(ns []string, zone string, ips []string) (out []core.Record) {
	for _, n := range ns {
		out = append(out, core.Record{Name: "@", Type: "NS", Value: n})
	}
	for _, ip := range ips {
		kind := "A"
		if strings.Contains(ip, ":") {
			kind = "AAAA"
		}
		for _, n := range glue(ns, zone) {
			out = append(out, core.Record{Name: n, Type: kind, Value: ip})
		}
	}
	return out
}

func (p *Panel) serversFor(ctx context.Context, zone string) []string {
	if ns := p.NameServers(ctx); len(ns) > 0 {
		return ns
	}
	return []string{"ns1." + zone, "ns2." + zone}
}

// mailToZones writes the records of our mail server into the zones that came along, but only where the mail of the
// domain went to the old server. Who has it at Google or Microsoft keeps it there.
func (p *Panel) mailToZones(ctx context.Context, b *back) error {
	var i engine.Info
	if err := b.c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return err
	}
	for _, z := range b.parcel.Zones {
		var zone, domain int64
		if p.DB.QueryRowContext(ctx, `SELECT z.id, m.id FROM zones z JOIN mail_domains m ON m.name = z.name AND m.user = z.user WHERE z.name = ? AND z.user = ?`, z.Name, b.t.ID).Scan(&zone, &domain) != nil {
			continue
		}
		d, err := p.MailDomain(ctx, b.u, domain)
		if err != nil {
			return err
		}
		recs, err := p.MailRecords(ctx, d)
		if err != nil {
			return err
		}
		if err := p.changeZone(ctx, b.u, zone, "dns.mail", func(z *Zone) error {
			if !mailIsHere(z, i.IPs) {
				return nil
			}
			has := func(name, start string) bool {
				return slices.ContainsFunc(z.Records, func(r core.Record) bool {
					return r.Name == name && r.Type == "TXT" && strings.HasPrefix(strings.ToLower(r.Value), start)
				})
			}
			z.Records = slices.DeleteFunc(z.Records, func(r core.Record) bool { return r.Name == "@" && r.Type == "MX" })
			for _, r := range recs {
				if r.Type == "TXT" && (r.Name == "@" && has("@", "v=spf1") || r.Name == "_dmarc" && has("_dmarc", "v=dmarc1")) {
					continue
				}
				z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool { return r.Name != "@" && o.Name == r.Name && o.Type == r.Type })
				z.add(r)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// mailIsHere tells whether the mail of a zone goes to one of these addresses, as far as the zone itself says it.
func mailIsHere(z *Zone, ips []string) bool {
	find := func(name, kind string) (out []string) {
		for _, r := range z.Records {
			if r.Name == name && r.Type == kind {
				out = append(out, r.Value)
			}
		}
		return out
	}
	short := func(host string) string {
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if host == z.Name || host == "@" {
			return "@"
		}
		if s, ok := strings.CutSuffix(host, "."+z.Name); ok {
			return s
		}
		return ""
	}
	mx := find("@", "MX")
	for _, m := range mx {
		name := short(m)
		for range 3 {
			c := find(name, "CNAME")
			if name == "" || len(c) == 0 {
				break
			}
			name = short(c[0])
		}
		if name == "" {
			return false
		}
		if !slices.ContainsFunc(slices.Concat(find(name, "A"), find(name, "AAAA")), func(a string) bool { return slices.Contains(ips, a) }) {
			return false
		}
	}
	return true
}

// strandedImports are imports that ran when the panel stopped.
func (p *Panel) strandedImports(ctx context.Context, why string) error {
	_, err := p.DB.ExecContext(ctx, `UPDATE imports SET state = CASE state WHEN 'working' THEN 'partly' ELSE 'failed' END, error = ? WHERE state IN ('reading', 'working')`, why)
	return err
}
