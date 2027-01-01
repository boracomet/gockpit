package engine

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Database names one database or one database user of a customer.
type Database struct {
	Engine   string `json:"engine"` // mariadb, mysql, postgresql or mongodb
	Account  string `json:"account"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
}

// check makes sure that names belong to the account: every one starts with "account_".
func (d Database) check() error {
	if kindOf(d.Engine) == nil {
		return core.Bad("engine", core.T("Choose a kind of database from the list.", "Listeden bir veritabanı türü seçin."))
	}
	if _, err := owned(d.Account); err != nil {
		return err
	}
	for field, n := range map[string]string{"name": d.Name, "user": d.User} {
		if n == "" {
			continue
		}
		if err := core.DBName(field, n); err != nil {
			return err
		}
		if !strings.HasPrefix(n, d.Account+"_") {
			return core.ErrDenied
		}
	}
	return nil
}

func (e *Engine) databases() {
	add(e, "db.create", func(ctx context.Context, in Database, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.Name == "" || in.User == "" || len(in.Password) < 8 {
			return nil, core.Bad("password", core.T("A database needs a name, a user and a password of at least 8 characters.", "Veritabanı için ad, kullanıcı ve en az 8 karakterlik parola gerekir."))
		}
		return nil, createDB(ctx, in)
	})
	add(e, "db.drop", func(ctx context.Context, in Database, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		endVisits(ctx, func(v *toolVisit) bool { return v.db.Engine == in.Engine && v.db.Name == in.Name })
		return nil, kindOf(in.Engine).drop(ctx, in)
	})
	add(e, "db.password", func(ctx context.Context, in Database, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.User == "" || len(in.Password) < 8 || strings.ContainsAny(in.Password, "\x00\r\n") {
			return nil, core.Bad("password", core.T("Use at least 8 characters.", "En az 8 karakter kullanın."))
		}
		return nil, kindOf(in.Engine).password(ctx, in)
	})
	add(e, "db.extra", func(ctx context.Context, in extraArgs, _ func(string)) (any, error) {
		if in.Password != "" && (len(in.Password) < 8 || strings.ContainsAny(in.Password, "\x00\r\n")) {
			return nil, core.Bad("password", core.T("Use at least 8 characters.", "En az 8 karakter kullanın."))
		}
		return nil, extraDB(ctx, in, "")
	})
	add(e, "db.extra.drop", func(ctx context.Context, in Database, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.Name == "" || in.User == "" {
			return nil, core.ErrNotFound
		}
		if !kindOf(in.Engine).there() {
			return nil, nil
		}
		return nil, kindOf(in.Engine).dropExtra(ctx, in)
	})
	add(e, "db.query", func(ctx context.Context, in struct {
		Database
		SQL string
	}, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.Name == "" || !kindOf(in.Engine).there() {
			return nil, core.ErrNotFound
		}
		return queryDB(ctx, in.Database, in.SQL)
	})
	add(e, "db.sizes", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) { return dbSizes(ctx), nil })
}

// extraArgs is one more user of a database: User and Password are its own.
type extraArgs struct {
	Database
	Read bool // it may not change anything
}

// extraDB makes or changes one. stored is its password from a backup.
func extraDB(ctx context.Context, in extraArgs, stored string) error {
	if err := in.check(); err != nil {
		return err
	}
	k := kindOf(in.Engine)
	if in.Name == "" || in.User == "" || !k.there() {
		return core.ErrNotFound
	}
	if stored != "" && !k.good(stored) {
		stored = ""
	}
	return k.extra(ctx, in.Database, in.Read, stored)
}

// ownNames picks the names of an account out of lines.
func ownNames(s, account string) []string {
	var out []string
	for n := range strings.FieldsSeq(s) {
		if core.DBName("user", n) == nil && strings.HasPrefix(n, account+"_") && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func createDB(ctx context.Context, d Database) error {
	k := kindOf(d.Engine)
	if !k.there() {
		return core.Conflict(core.Tf("%s is not installed on this server.", "Bu sunucuda %s kurulu değil.", k.name()))
	}
	return taken(k.create(ctx, d))
}

func taken(err error) error {
	var te *toolError
	if errors.As(err, &te) && strings.Contains(te.said, "exists") {
		return core.Conflict(core.T("This name is already taken.", "Bu ad zaten kullanılıyor.")).With(err)
	}
	return err
}

// dbSizes knows how large every database is. The names stand with their kind: "mariadb/ali_shop".
func dbSizes(ctx context.Context) map[string]int64 {
	m := map[string]int64{}
	for kind, k := range kinds {
		if !k.there() {
			continue
		}
		all, err := k.sizes(ctx)
		if err != nil {
			slog.Warn("the sizes of the databases are not known", "kind", kind, "err", err)
		}
		for name, n := range all {
			m[kind+"/"+name] = n
		}
	}
	return m
}

// lineSizes reads lines such as "ali_shop 16384".
func lineSizes(s string) map[string]int64 {
	m := map[string]int64{}
	for l := range strings.Lines(s) {
		if f := strings.Fields(l); len(f) == 2 {
			m[f[0]], _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	return m
}

func dumpDB(ctx context.Context, d Database, w io.Writer) error {
	z := gzip.NewWriter(w)
	return errors.Join(kindOf(d.Engine).dump(ctx, d, z), z.Close())
}

// loadDB plays a file from outside into a database. The clients can start programs and read files, so they run where the
// programs of the customer run, and as a database user that reaches nothing but this one database.
func loadDB(ctx context.Context, d Database, r io.Reader, clean bool) error {
	k := kindOf(d.Engine)
	if !k.there() {
		return core.Conflict(core.Tf("%s is not installed on this server.", "Bu sunucuda %s kurulu değil.", k.name()))
	}
	v, err := k.guest(ctx, d, clean)
	if v.done != nil {
		defer v.done()
	}
	if err != nil {
		return err
	}
	err = k.load(ctx, d, v, r)
	var te *toolError
	if errors.As(err, &te) {
		return &core.Error{Status: 422, Code: "sql", Msg: core.Tf("The database stopped at an error: %s", "Veritabanı bir hatada durdu: %s", te.said)}
	}
	return err
}

// asCustomer is the beginning of a command that runs as the customer and can never become more.
func asCustomer(uid, gid int, more ...string) []string {
	return append([]string{"--reuid", strconv.Itoa(uid), "--regid", strconv.Itoa(gid), "--clear-groups", "--no-new-privs", "--"}, more...)
}

// Result is one table that came back from a statement.
type Result struct {
	Columns  []string    `json:"columns"`
	Rows     [][]*string `json:"rows"`
	More     bool        `json:"more"` // there were more rows than fit
	Affected int64       `json:"affected"`
}

// queryDB runs what a customer typed. The driver talks to the database itself, so no client program can be tricked.
func queryDB(ctx context.Context, d Database, q string) ([]Result, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	v, err := kindOf(d.Engine).guest(ctx, d, false)
	if v.done != nil {
		defer v.done()
	}
	if err != nil {
		return nil, err
	}
	return kindOf(d.Engine).query(ctx, d, v, q)
}

const (
	mostRows  = 1000
	mostBytes = 8 << 20
	mostCell  = 2000
)

func cell(s string) string {
	if s = strings.ToValidUTF8(s, "\uFFFD"); len(s) > mostCell {
		return strings.ToValidUTF8(s[:mostCell], "") + "…"
	}
	return s
}

// ask runs SQL on an open connection and collects every table that comes back.
func ask(ctx context.Context, db *sql.DB, q string) ([]Result, error) {
	defer db.Close()
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, said(err)
	}
	defer rows.Close()
	out := []Result{}
	size := 0
	for {
		cols, err := rows.Columns()
		if err != nil {
			return nil, said(err)
		}
		r := Result{Columns: cols, Rows: [][]*string{}}
		for rows.Next() {
			if len(r.Rows) >= mostRows || size > mostBytes {
				r.More = true
				break
			}
			cells, to := make([]sql.NullString, len(cols)), make([]any, len(cols))
			for i := range cells {
				to[i] = &cells[i]
			}
			if err := rows.Scan(to...); err != nil {
				return nil, said(err)
			}
			line := make([]*string, len(cols))
			for i, c := range cells {
				if c.Valid {
					v := cell(c.String)
					size += len(v)
					line[i] = &v
				}
			}
			r.Rows = append(r.Rows, line)
		}
		if err := rows.Err(); err != nil {
			return nil, said(err)
		}
		if len(cols) > 0 {
			out = append(out, r)
		}
		if r.More || len(out) >= 20 || !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, said(err)
	}
	return out, nil
}

var reDefiner = regexp.MustCompile("DEFINER=`[^`]*`@`[^`]*`")

func said(err error) error {
	return &core.Error{Status: 422, Code: "sql", Field: "sql", Msg: core.Text{EN: err.Error(), TR: err.Error()}}
}

// withoutDefiner takes out who made a view or a trigger: that user may not exist here. MySQL also stumbles over the first
// line of a file from MariaDB.
func withoutDefiner(w io.Writer, r io.Reader, mysql bool) error {
	b := bufio.NewReaderSize(r, 256<<10)
	start := true
	for {
		part, err := b.ReadSlice('\n')
		if start && (bytes.HasPrefix(part, []byte("/*!")) || bytes.HasPrefix(part, []byte("CREATE"))) {
			part = reDefiner.ReplaceAll(part, nil)
		} else if start && mysql && bytes.HasPrefix(part, []byte(`/*M!999999\-`)) {
			part = []byte("\n")
		}
		if len(part) > 0 {
			if _, err := w.Write(part); err != nil {
				return err
			}
			start = part[len(part)-1] == '\n'
		}
		switch {
		case err == io.EOF:
			return nil
		case err != nil && !errors.Is(err, bufio.ErrBufferFull):
			return err
		}
	}
}

// unzipped opens gzip when it is one.
func unzipped(r io.Reader) (io.Reader, error) {
	b := bufio.NewReaderSize(r, 64<<10)
	if head, _ := b.Peek(2); len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b {
		return gzip.NewReader(b)
	}
	return b, nil
}

func (e *Engine) dbImport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := Database{Engine: q.Get("engine"), Account: q.Get("account"), Name: q.Get("name")}
	err := d.check()
	if err == nil && d.Name == "" {
		err = core.ErrNotFound
	}
	if err == nil {
		var in io.Reader
		if in, err = unzipped(r.Body); err == nil {
			err = loadDB(r.Context(), d, in, false)
		}
	}
	if err != nil {
		fail(w, err)
	}
}

func (e *Engine) dbExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := Database{Engine: q.Get("engine"), Account: q.Get("account"), Name: q.Get("name")}
	err := d.check()
	if err == nil && (d.Name == "" || !kindOf(d.Engine).there()) {
		err = core.ErrNotFound
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	if err := dumpDB(r.Context(), d, w); err != nil {
		slog.Error("export stopped", "database", d.Name, "err", err)
		panic(http.ErrAbortHandler) // half a file must not look like a whole one
	}
}
