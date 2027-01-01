package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// Database is one database of a customer. Its password is shown once and never kept.
type Database struct {
	ID     int64  `json:"id"`
	User   int64  `json:"user"`
	Owner  string `json:"owner"`
	Server int64  `json:"server"`
	Site   int64  `json:"site,omitempty"`
	Engine string `json:"engine"`
	Name   string `json:"name"`
	Login  string `json:"login"`
	Size   int64  `json:"size"`

	Users []core.DBUser `json:"users"` // besides Login
}

func (d Database) wire(account string) engine.Database {
	return engine.Database{Engine: d.Engine, Account: account, Name: d.Name, User: d.Login}
}

// Kind is the name people know.
func (d Database) Kind() string { return core.DBKindOf(d.Engine).Title }

// Port is where it answers.
func (d Database) Port() int { return core.DBKindOf(d.Engine).Port }

// file is the name of what is downloaded.
func (d Database) file() string {
	if d.Engine == "mongodb" {
		return d.Name + ".archive.gz"
	}
	return d.Name + ".sql.gz"
}

func scanDatabase(scan func(...any) error) (d Database, err error) {
	err = scan(&d.ID, &d.User, &d.Owner, &d.Server, &d.Site, &d.Engine, &d.Name, &d.Login)
	if errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	return d, err
}

const dbCols = `SELECT d.id, d.user, (SELECT email FROM users WHERE id = d.user), d.server, COALESCE(d.site, 0), d.engine, d.name, d.login FROM databases d WHERE `

func (p *Panel) databases(ctx context.Context, where string, args ...any) ([]Database, error) {
	return store.Query(ctx, p.DB, scanDatabase, dbCols+where+` ORDER BY d.name`, args...)
}

func (p *Panel) Databases(ctx context.Context, u *User, site int64) ([]Database, error) {
	where, args := p.below(u, "d.user")
	if site != 0 {
		where, args = where+" AND d.site = ?", append(args, site)
	}
	all, err := p.databases(ctx, where+u.only("d.site"), args...)
	if err != nil {
		return nil, err
	}
	if err := p.withUsers(ctx, all); err != nil {
		return nil, err
	}
	sizes := map[int64]map[string]int64{}
	for i, d := range all {
		if sizes[d.Server] == nil {
			m := map[string]int64{}
			if c, err := p.Engine(ctx, d.Server); err == nil {
				_ = c.Call(ctx, "db.sizes", struct{}{}, &m, nil)
			}
			sizes[d.Server] = m
		}
		all[i].Size = sizes[d.Server][d.Engine+"/"+d.Name]
	}
	return all, nil
}

func (p *Panel) Database(ctx context.Context, u *User, id int64) (d Database, account string, err error) {
	if d, err = scanDatabase(p.DB.QueryRowContext(ctx, dbCols+`d.id = ?`, id).Scan); err != nil {
		return d, "", err
	}
	t, err := p.Person(ctx, u, d.User)
	if err == nil && !u.sees(d.Site) {
		err = core.ErrNotFound
	}
	if err != nil {
		return Database{}, "", err
	}
	d.Users, err = p.dataUsers(ctx, d.ID)
	return d, t.Account, err
}

type NewDatabase struct {
	User     int64  `json:"user" form:"user"`
	Site     int64  `json:"site" form:"site"`
	Engine   string `json:"engine" form:"engine"`
	Name     string `json:"name" form:"name"` // without the account in front
	Password string `json:"password" form:"password"`
}

// Access is what a program needs to reach a database.
type Access struct {
	ID       int64  `json:"id"`
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Name     string `json:"name"`
	Login    string `json:"login"`
	Password string `json:"password"`
	URL      string `json:"url"` // all of it in one line, for programs that want it so
}

// address writes everything in one line.
func (a Access) address() string {
	u := url.URL{Scheme: a.Engine, User: url.UserPassword(a.Login, a.Password), Host: "127.0.0.1:" + strconv.Itoa(a.Port), Path: "/" + a.Name}
	if a.Engine == "mariadb" {
		u.Scheme = "mysql"
	}
	return u.String()
}

func (p *Panel) AddDatabase(ctx context.Context, u *User, in NewDatabase) (a Access, err error) {
	if in.Site != 0 {
		s, err := p.Site(ctx, u, in.Site)
		if err != nil {
			return a, err
		}
		in.User = s.User
	} else if u.only("") != "" {
		return a, core.Bad("site", core.T("Choose the website it is for.", "Hangi site için olduğunu seçin."))
	}
	t, err := p.Person(ctx, u, in.User)
	if err != nil {
		return a, err
	}
	done, err := p.writing(ctx, t.ID)
	if err != nil {
		return a, err
	}
	defer done()
	if err := p.room(ctx, &t, "databases"); err != nil {
		return a, err
	}
	if in.Engine == "" {
		in.Engine = "mariadb"
	}
	kind := core.DBKindOf(in.Engine)
	if kind.Name == "" {
		return a, core.Bad("engine", core.T("Choose a kind of database from the list.", "Listeden bir veritabanı türü seçin."))
	}
	name := t.Account + "_" + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(in.Name)), t.Account+"_")
	if in.Name == "" || core.DBName("name", name) != nil || len(name) > 32 {
		return a, core.Bad("name", core.T("Use up to 15 small letters, digits and _.", "En fazla 15 küçük harf, rakam ve _ kullanın."))
	}
	if in.Password == "" {
		in.Password = core.Password()
	} else if err := p.checkPassword(in.Password, t.Email, in.Name); err != nil {
		return a, err
	}
	if !t.ready {
		if err := p.applyAccount(ctx, t.ID, core.Password()); err != nil {
			return a, err
		}
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return a, err
	}
	defer p.turn("datausers:" + itoa(t.ID))()
	if yes, err := p.dataNameTaken(ctx, t.Server, in.Engine, name); err != nil {
		return a, err
	} else if yes {
		return a, core.Bad("name", core.T("This name is already taken.", "Bu ad zaten kullanılıyor."))
	}
	if err := c.Call(ctx, "db.create", engine.Database{Engine: in.Engine, Account: t.Account, Name: name, User: name, Password: in.Password}, nil, nil); err != nil {
		return a, err
	}
	var site any
	if in.Site != 0 {
		site = in.Site
	}
	res, err := p.DB.ExecContext(ctx, `INSERT INTO databases (user, server, site, engine, name, login, created) VALUES (?,?,?,?,?,?,?)`, t.ID, t.Server, site, in.Engine, name, name, p.now())
	if err != nil {
		return a, err
	}
	p.Audit(ctx, u, "db.add", name)
	a = Access{Engine: in.Engine, Host: kind.Host, Port: kind.Port, Name: name, Login: name, Password: in.Password}
	a.URL = a.address()
	a.ID, err = res.LastInsertId()
	return a, err
}

// DatabasePassword sets a new one and shows it once: for the first user of a database, or for the one with this name.
func (p *Panel) DatabasePassword(ctx context.Context, u *User, id int64, name, password string) (string, error) {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return "", err
	}
	if name != "" && name != d.Login {
		_, x, _, err := p.dataUser(ctx, u, id, name)
		if err != nil {
			return "", err
		}
		d.Login = x.Name
	}
	if password == "" {
		password = core.Password()
	} else if err := p.checkPassword(password, "", d.Name); err != nil {
		return "", err
	}
	done, err := p.writing(ctx, d.User)
	if err != nil {
		return "", err
	}
	defer done()
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return "", err
	}
	w := d.wire(account)
	w.Password = password
	p.Audit(ctx, u, "db.password", d.Login)
	return password, c.Call(ctx, "db.password", w, nil, nil)
}

func (p *Panel) RemoveDatabase(ctx context.Context, u *User, id int64, confirm string) error {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return err
	}
	if confirm != d.Name {
		return core.Bad("confirm", core.Tf("Type %s to confirm.", "Onaylamak için %s yazın.", d.Name))
	}
	p.Audit(ctx, u, "db.remove", d.Name)
	return p.dropDatabase(ctx, d, account)
}

func (p *Panel) dropDatabase(ctx context.Context, d Database, account string) error {
	done, err := p.writing(ctx, d.User)
	if err != nil {
		return err
	}
	defer done()
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "db.drop", d.wire(account), nil, nil); err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `DELETE FROM databases WHERE id = ?`, d.ID)
	return err
}

// Query runs SQL as a user who can reach nothing but this database.
func (p *Panel) Query(ctx context.Context, u *User, id int64, q string) (out []engine.Result, err error) {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return nil, err
	}
	if q = strings.TrimSpace(q); q == "" || len(q) > 1<<20 {
		return nil, core.Bad("sql", core.T("Write what the database should do.", "Veritabanının ne yapacağını yazın."))
	}
	done, err := p.writing(ctx, d.User)
	if err != nil {
		return nil, err
	}
	defer done()
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return nil, err
	}
	err = c.Call(ctx, "db.query", map[string]any{"engine": d.Engine, "account": account, "name": d.Name, "sql": q}, &out, nil)
	return out, err
}

// Tables lists what is in a database.
func (p *Panel) Tables(ctx context.Context, u *User, id int64) (engine.Result, error) {
	d, _, err := p.Database(ctx, u, id)
	if err != nil {
		return engine.Result{}, err
	}
	q := `SELECT table_name AS name, COALESCE(table_rows, 0) AS n, COALESCE(data_length + index_length, 0) AS size FROM information_schema.tables WHERE table_schema = DATABASE() ORDER BY table_name`
	switch d.Engine {
	case "mongodb":
		q = "show collections"
	case "postgresql":
		q = `SELECT c.oid::regclass::text AS name, GREATEST(c.reltuples, 0)::bigint AS n, pg_total_relation_size(c.oid) AS size FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r','p','v','m') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`
	}
	out, err := p.Query(ctx, u, id, q)
	if err != nil || len(out) == 0 {
		return engine.Result{}, err
	}
	return out[0], nil
}

// Rows shows one page of a table.
func (p *Panel) Rows(ctx context.Context, u *User, id int64, table string, page int) (engine.Result, error) {
	all, err := p.Tables(ctx, u, id)
	if err != nil {
		return engine.Result{}, err
	}
	for _, r := range all.Rows {
		if len(r) > 0 && r[0] != nil && *r[0] == table {
			d, _, _ := p.Database(ctx, u, id)
			from, name := strconv.Itoa(max(page, 0)*50), table // PostgreSQL already quoted it
			if d.Engine == "mariadb" || d.Engine == "mysql" {
				name = "`" + strings.ReplaceAll(table, "`", "``") + "`"
			}
			q := "SELECT * FROM " + name + " LIMIT 51 OFFSET " + from
			if d.Engine == "mongodb" {
				name, _ := json.Marshal(table)
				q = `{"find": ` + string(name) + `, "skip": ` + from + `, "limit": 51}`
			}
			out, err := p.Query(ctx, u, id, q)
			if err != nil || len(out) == 0 {
				return engine.Result{}, err
			}
			if len(out[0].Rows) > 50 {
				out[0].Rows, out[0].More = out[0].Rows[:50], true
			}
			return out[0], nil
		}
	}
	return engine.Result{}, core.ErrNotFound
}

func (p *Panel) ImportDatabase(ctx context.Context, u *User, id int64, r io.Reader) error {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return err
	}
	t, err := p.Person(ctx, u, d.User)
	if err != nil {
		return err
	}
	done, err := p.writing(ctx, t.ID)
	if err != nil {
		return err
	}
	defer done()
	if _, err := p.spare(ctx, &t); err != nil {
		return err
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "db.import", d.Name)
	return c.Put(ctx, "db.import", url.Values{"engine": {d.Engine}, "account": {account}, "name": {d.Name}}, r)
}

func (p *Panel) ExportDatabase(ctx context.Context, u *User, id int64) (io.ReadCloser, string, error) {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return nil, "", err
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return nil, "", err
	}
	p.Audit(ctx, u, "db.export", d.Name)
	r, _, err := c.Get(ctx, "db.export", url.Values{"engine": {d.Engine}, "account": {account}, "name": {d.Name}})
	return r, d.file(), err
}

// Scheduled jobs

type Job struct {
	core.Job
	User   int64          `json:"user"`
	Domain string         `json:"domain"`
	Last   *engine.JobRun `json:"last,omitempty"`
	Next   int64          `json:"next,omitempty"`
}

func scanJob(scan func(...any) error) (j Job, err error) {
	err = scan(&j.ID, &j.User, &j.Site, &j.Domain, &j.When, &j.Command, &j.Off)
	if errors.Is(err, sql.ErrNoRows) {
		err = core.ErrNotFound
	}
	return j, err
}

const jobCols = `SELECT j.id, j.user, j.site, s.domain, j.whenever, j.command, j.off FROM jobs j JOIN sites s ON s.id = j.site WHERE `

func (p *Panel) Jobs(ctx context.Context, u *User) ([]Job, error) {
	where, args := p.below(u, "j.user")
	jobs, err := store.Query(ctx, p.DB, scanJob, jobCols+where+u.only("j.site")+` ORDER BY s.domain, j.id`, args...)
	if err != nil {
		return nil, err
	}
	last := map[int64]engine.JobRun{}
	servers, _ := p.Servers(ctx)
	for _, s := range servers {
		var runs []engine.JobRun
		if c, err := p.Engine(ctx, s.ID); err == nil && len(jobs) > 0 {
			_ = c.Call(ctx, "cron.last", struct{}{}, &runs, nil)
		}
		for _, r := range runs {
			last[r.ID] = r
		}
	}
	for i, j := range jobs {
		if r, ok := last[j.ID]; ok {
			jobs[i].Last = &r
		}
		if when, err := core.ParseCron(j.When); err == nil && !j.Off {
			if n := when.Next(p.Now()); !n.IsZero() {
				jobs[i].Next = n.Unix()
			}
		}
	}
	return jobs, nil
}

func (p *Panel) job(ctx context.Context, u *User, id int64) (Job, error) {
	j, err := scanJob(p.DB.QueryRowContext(ctx, jobCols+`j.id = ?`, id).Scan)
	if err == nil {
		_, err = p.Person(ctx, u, j.User)
	}
	if err == nil && !u.sees(j.Site) {
		err = core.ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

// SaveJob makes a job, or changes the one with this number.
func (p *Panel) SaveJob(ctx context.Context, u *User, in core.Job) error {
	s, err := p.Site(ctx, u, in.Site)
	if err != nil {
		return core.Bad("site", core.T("Choose a site.", "Bir site seçin."))
	}
	t, err := p.Person(ctx, u, s.User)
	if err != nil {
		return err
	}
	if _, err := core.ParseCron(in.When); err != nil {
		return err
	}
	if in.Command, err = core.Line("command", in.Command, 4000); err != nil || in.Command == "" {
		return core.Bad("command", core.T("Write a command in one line.", "Tek satırlık bir komut yazın."))
	}
	if in.ID == 0 {
		if err := p.room(ctx, &t, "cron"); err != nil {
			return err
		}
		_, err = p.DB.ExecContext(ctx, `INSERT INTO jobs (user, site, whenever, command, off) VALUES (?,?,?,?,?)`, s.User, s.ID, in.When, in.Command, in.Off)
	} else {
		if _, err := p.job(ctx, u, in.ID); err != nil {
			return err
		}
		_, err = p.DB.ExecContext(ctx, `UPDATE jobs SET site = ?, whenever = ?, command = ?, off = ? WHERE id = ? AND user = ?`, s.ID, in.When, in.Command, in.Off, in.ID, s.User)
	}
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "cron.save", in.Command)
	return p.pushJobs(ctx, &t)
}

func (p *Panel) pushJobs(ctx context.Context, t *User) error {
	done, err := p.writing(ctx, t.ID)
	if err != nil {
		return notNow(err)
	}
	defer done()
	jobs, err := store.Query(ctx, p.DB, scanJob, jobCols+`j.user = ?`, t.ID)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return err
	}
	list := []core.Job{}
	for _, j := range jobs {
		list = append(list, j.Job)
	}
	return c.Call(ctx, "cron.apply", map[string]any{"account": t.Account, "jobs": list}, nil, nil)
}

func (p *Panel) RemoveJob(ctx context.Context, u *User, id int64) error {
	j, err := p.job(ctx, u, id)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id); err != nil {
		return err
	}
	p.Audit(ctx, u, "cron.remove", j.Command)
	t, err := p.user(ctx, p.DB, j.User)
	if err != nil {
		return err
	}
	return p.pushJobs(ctx, &t)
}

func (p *Panel) RunJob(ctx context.Context, u *User, id int64) error {
	j, err := p.job(ctx, u, id)
	if err != nil {
		return err
	}
	done, err := p.writing(ctx, j.User)
	if err != nil {
		return err
	}
	defer done()
	t, err := p.user(ctx, p.DB, j.User)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return err
	}
	return c.Call(ctx, "cron.run", map[string]int64{"id": id}, nil, nil)
}
