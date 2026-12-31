package engine

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/boracomet/gockpit/internal/core"
)

// Database names one database or one database user of a customer.
type Database struct {
	Engine   string `json:"engine"` // mariadb or postgresql
	Account  string `json:"account"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
}

// check makes sure that names belong to the account: every one starts with "account_".
func (d Database) check() error {
	if d.Engine != "mariadb" && d.Engine != "postgresql" {
		return core.Bad("engine", core.T("Choose MariaDB or PostgreSQL.", "MariaDB ya da PostgreSQL seçin."))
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
		if in.Engine == "mariadb" {
			q := ""
			if in.Name != "" {
				q += "DROP DATABASE IF EXISTS `" + in.Name + "`;"
			}
			if in.User != "" {
				q += "DROP USER IF EXISTS '" + in.User + "'@'localhost', '" + in.User + "'@'127.0.0.1';"
			}
			return nil, mariadb(ctx, q, nil)
		}
		q := ""
		if in.Name != "" {
			q += `DROP DATABASE IF EXISTS "` + in.Name + `" WITH (FORCE);` + "\n"
		}
		if in.User != "" {
			q += `DROP ROLE IF EXISTS "` + in.User + `";` + "\n"
		}
		return nil, postgres(ctx, q, nil)
	})
	add(e, "db.password", func(ctx context.Context, in Database, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.User == "" || len(in.Password) < 8 || strings.ContainsAny(in.Password, "\x00\r\n") {
			return nil, core.Bad("password", core.T("Use at least 8 characters.", "En az 8 karakter kullanın."))
		}
		if in.Engine == "mariadb" {
			h := nativeHash(in.Password)
			return nil, mariadb(ctx, "ALTER USER '"+in.User+"'@'localhost' IDENTIFIED BY PASSWORD '"+h+"', '"+in.User+"'@'127.0.0.1' IDENTIFIED BY PASSWORD '"+h+"';", nil)
		}
		return nil, postgres(ctx, `ALTER ROLE "`+in.User+`" PASSWORD `+literal(in.Password)+";", nil)
	})
	add(e, "db.query", func(ctx context.Context, in struct {
		Database
		SQL string
	}, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.Name == "" || !hasDB(in.Engine) {
			return nil, core.ErrNotFound
		}
		return queryDB(ctx, in.Database, in.SQL)
	})
	add(e, "db.sizes", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) { return dbSizes(ctx), nil })
}

func hasDB(engine string) bool {
	if engine == "mariadb" {
		return exists("/usr/sbin/mariadbd")
	}
	return exists("/usr/bin/psql")
}

func nativeHash(p string) string {
	a := sha1.Sum([]byte(p))
	b := sha1.Sum(a[:])
	return "*" + strings.ToUpper(hex.EncodeToString(b[:]))
}

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// mariadb runs statements the engine wrote itself as the administrator of the database.
func mariadb(ctx context.Context, q string, out io.Writer) error {
	return cmd{name: "mariadb", args: []string{"--batch", "--skip-column-names"}, in: strings.NewReader(q), out: out}.run(ctx)
}

func postgres(ctx context.Context, q string, out io.Writer) error {
	return cmd{name: "runuser", args: []string{"-u", "postgres", "--", "psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1"}, in: strings.NewReader("SET standard_conforming_strings = on;\n" + q), out: out, dir: "/"}.run(ctx)
}

// pattern makes a name literal in GRANT, where "_" would stand for any character.
func pattern(name string) string { return strings.ReplaceAll(name, "_", `\_`) }

func createDB(ctx context.Context, d Database) error {
	if d.Engine == "mariadb" {
		if !exists("/usr/sbin/mariadbd") {
			return core.Conflict(core.T("MariaDB is not installed on this server.", "Bu sunucuda MariaDB kurulu değil."))
		}
		h := nativeHash(d.Password)
		q := "CREATE DATABASE `" + d.Name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
		for _, host := range []string{"localhost", "127.0.0.1"} {
			q += "CREATE USER IF NOT EXISTS '" + d.User + "'@'" + host + "' IDENTIFIED BY PASSWORD '" + h + "' WITH MAX_USER_CONNECTIONS 60;" +
				"GRANT ALL PRIVILEGES ON `" + pattern(d.Name) + "`.* TO '" + d.User + "'@'" + host + "';"
		}
		return taken(mariadb(ctx, q, nil))
	}
	if !exists("/usr/bin/psql") {
		return core.Conflict(core.T("PostgreSQL is not installed on this server.", "Bu sunucuda PostgreSQL kurulu değil."))
	}
	return taken(postgres(ctx, `CREATE ROLE "`+d.User+`" LOGIN CONNECTION LIMIT 60 PASSWORD `+literal(d.Password)+";\n"+
		`CREATE DATABASE "`+d.Name+`" OWNER "`+d.User+`";`+"\n"+`REVOKE CONNECT ON DATABASE "`+d.Name+`" FROM PUBLIC;`, nil))
}

func taken(err error) error {
	var te *toolError
	if errors.As(err, &te) && strings.Contains(te.said, "exists") {
		return core.Conflict(core.T("This name is already taken.", "Bu ad zaten kullanılıyor.")).With(err)
	}
	return err
}

func dbSizes(ctx context.Context) map[string]int64 {
	m := map[string]int64{}
	var b bytes.Buffer
	if exists("/usr/sbin/mariadbd") {
		_ = mariadb(ctx, "SELECT table_schema, COALESCE(SUM(data_length+index_length),0) FROM information_schema.tables GROUP BY table_schema;", &b)
	}
	if exists("/usr/bin/psql") {
		_ = postgres(ctx, "SELECT datname || ' ' || pg_database_size(datname) FROM pg_database WHERE NOT datistemplate;", &b)
	}
	for l := range strings.Lines(b.String()) {
		if f := strings.Fields(l); len(f) == 2 {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			m[f[0]] += n
		}
	}
	return m
}

func dumpDB(ctx context.Context, d Database, w io.Writer) error {
	z := gzip.NewWriter(w)
	var err error
	if d.Engine == "mariadb" {
		err = cmd{name: "mariadb-dump", args: []string{"--single-transaction", "--quick", "--routines", "--triggers", "--events", d.Name}, out: z}.run(ctx)
	} else {
		err = cmd{name: "runuser", args: []string{"-u", "postgres", "--", "pg_dump", "--no-owner", "--no-privileges", d.Name}, out: z, dir: "/"}.run(ctx)
	}
	return errors.Join(err, z.Close())
}

var reDefiner = regexp.MustCompile("DEFINER=`[^`]*`@`[^`]*`")

// guest makes a database user for one visit that can reach nothing but this one database. done takes it away again.
func guest(ctx context.Context, d Database, clean bool) (name, pw string, done func(), err error) {
	name, pw = "visit_"+core.Secret(5), core.Secret(20)
	if d.Engine == "mariadb" {
		q := ""
		if clean {
			q = "DROP DATABASE IF EXISTS `" + d.Name + "`; CREATE DATABASE `" + d.Name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
		}
		q += "CREATE USER '" + name + "'@'localhost' IDENTIFIED BY '" + pw + "'; GRANT ALL PRIVILEGES ON `" + pattern(d.Name) + "`.* TO '" + name + "'@'localhost';"
		return name, pw, func() {
			_ = mariadb(context.WithoutCancel(ctx), "DROP USER IF EXISTS '"+name+"'@'localhost';", nil)
		}, mariadb(ctx, q, nil)
	}
	var owner bytes.Buffer
	if err := postgres(ctx, "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = "+literal(d.Name)+";", &owner); err != nil {
		return "", "", nil, err
	}
	own := strings.TrimSpace(owner.String())
	if core.DBName("user", own) != nil || !strings.HasPrefix(own, d.Account+"_") {
		return "", "", nil, core.ErrNotFound
	}
	if clean {
		if err := postgres(ctx, `DROP DATABASE IF EXISTS "`+d.Name+`" WITH (FORCE);`+"\n"+`CREATE DATABASE "`+d.Name+`" OWNER "`+own+`";`+"\n"+`REVOKE CONNECT ON DATABASE "`+d.Name+`" FROM PUBLIC;`, nil); err != nil {
			return "", "", nil, err
		}
	}
	return name, pw, func() {
		_ = postgres(context.WithoutCancel(ctx), `DROP ROLE IF EXISTS "`+name+`";`, nil)
	}, postgres(ctx, `CREATE ROLE "`+name+`" LOGIN PASSWORD '`+pw+`' IN ROLE "`+own+`";`+"\n"+`ALTER ROLE "`+name+`" SET role = '`+own+`';`, nil)
}

// loadDB plays SQL from outside. The clients of both databases can start programs and read files, so they run as the
// customer.
func loadDB(ctx context.Context, d Database, r io.Reader, clean bool) error {
	uid, gid, err := idsOf(d.Account)
	if err != nil {
		return err
	}
	tmp, pw, done, err := guest(ctx, d, clean)
	if done != nil {
		defer done()
	}
	if err != nil {
		return err
	}
	as := []string{"--reuid", strconv.Itoa(uid), "--regid", strconv.Itoa(gid), "--clear-groups", "--no-new-privs", "--"}
	if d.Engine == "mariadb" {
		pr, pw2 := io.Pipe()
		go func() { pw2.CloseWithError(withoutDefiner(pw2, r)) }()
		defer pr.Close()
		err = cmd{name: "setpriv", args: append(as, "mariadb", "--no-defaults", "--user="+tmp, "--socket=/run/mysqld/mysqld.sock", d.Name), env: []string{"MYSQL_PWD=" + pw, "HOME=/nonexistent"}, in: pr, dir: "/"}.run(ctx)
	} else {
		err = cmd{name: "setpriv", args: append(as, "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", tmp, d.Name), env: []string{"PGPASSWORD=" + pw, "HOME=/nonexistent"}, in: r, out: io.Discard, dir: "/"}.run(ctx)
	}
	var te *toolError
	if errors.As(err, &te) {
		return &core.Error{Status: 422, Code: "sql", Msg: core.Tf("The database stopped at an error: %s", "Veritabanı bir hatada durdu: %s", te.said)}
	}
	return err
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
	tmp, pw, done, err := guest(ctx, d, false)
	if done != nil {
		defer done()
	}
	if err != nil {
		return nil, err
	}
	var db *sql.DB
	if d.Engine == "mariadb" {
		c := mysql.NewConfig()
		c.User, c.Passwd, c.Net, c.Addr, c.DBName, c.MultiStatements = tmp, pw, "unix", "/run/mysqld/mysqld.sock", d.Name, true
		con, err := mysql.NewConnector(c)
		if err != nil {
			return nil, err
		}
		db = sql.OpenDB(con)
	} else {
		c, err := pgx.ParseConfig("host=127.0.0.1 sslmode=disable default_query_exec_mode=simple_protocol")
		if err != nil {
			return nil, err
		}
		c.User, c.Password, c.Database = tmp, pw, d.Name
		db = stdlib.OpenDB(*c)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, q)
	said := func(err error) error {
		return &core.Error{Status: 422, Code: "sql", Field: "sql", Msg: core.Text{EN: err.Error(), TR: err.Error()}}
	}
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
			if len(r.Rows) >= 1000 || size > 8<<20 {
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
					v := strings.ToValidUTF8(c.String, "\uFFFD")
					if len(v) > 2000 {
						v = strings.ToValidUTF8(v[:2000], "") + "…"
					}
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

// withoutDefiner takes out who made a view or a trigger: that user may not exist here.
func withoutDefiner(w io.Writer, r io.Reader) error {
	b := bufio.NewReaderSize(r, 256<<10)
	start := true
	for {
		part, err := b.ReadSlice('\n')
		if start && (bytes.HasPrefix(part, []byte("/*!")) || bytes.HasPrefix(part, []byte("CREATE"))) {
			part = reDefiner.ReplaceAll(part, nil)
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
	if err == nil && (d.Name == "" || !hasDB(d.Engine)) {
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
