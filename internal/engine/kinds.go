package engine

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// kind is a database server in which customers can have databases. Every name it gets was checked by Database.check.
type kind interface {
	name() string // what people call it
	there() bool
	create(ctx context.Context, d Database) error
	drop(ctx context.Context, d Database) error
	password(ctx context.Context, d Database) error
	sizes(ctx context.Context) (map[string]int64, error)
	dump(ctx context.Context, d Database, w io.Writer) error
	// guest makes a user that reaches nothing but this one database. clean empties the database first.
	guest(ctx context.Context, d Database, clean bool) (visitor, error)
	load(ctx context.Context, d Database, v visitor, r io.Reader) error
	// stored is the password of a user in the form the server keeps it in. With it programs find their database again
	// after a restore. good tells whether such a form is one that revive can take, wherever it comes from.
	stored(ctx context.Context, d Database) string
	good(stored string) bool
	// revive makes a database and its user when they are missing, with a stored password when there is one.
	revive(ctx context.Context, d Database, stored string) error
	query(ctx context.Context, d Database, v visitor, q string) ([]Result, error)
}

// visitor is a database user that works for one visit. done ends it.
type visitor struct {
	name, password string
	done           func()
}

func newVisitor() visitor { return visitor{name: "visit_" + core.Secret(5), password: core.Secret(20)} }

var kinds = map[string]kind{
	"mariadb": sqlKind{title: "MariaDB", server: "/usr/sbin/mariadbd", socket: "/run/mysqld/mysqld.sock", client: "mariadb", dumper: "mariadb-dump",
		secret: func(p string) string { return "IDENTIFIED BY PASSWORD '" + nativeHash(p) + "'" },
		ask:    "SELECT JSON_VALUE(Priv, '$.authentication_string') FROM mysql.global_priv WHERE User = '%s' AND Host = 'localhost';",
		found:  regexp.MustCompile(`^(\*[0-9A-F]{40})\s*$`), keeps: regexp.MustCompile(`^\*[0-9A-F]{40}$`),
		as: func(stored string) string { return "IDENTIFIED BY PASSWORD '" + stored + "'" }},
	"mysql": sqlKind{title: "MySQL", server: ownBin("mysql", "mysqld"), socket: ownRun("mysql") + "/mysqld.sock", client: ownBin("mysql", "mysql"), dumper: ownBin("mysql", "mysqldump"),
		admin: []string{"--defaults-file=" + ownEtc("mysql") + "/root.cnf"}, dumping: []string{"--set-gtid-purged=OFF", "--no-tablespaces"},
		secret: func(p string) string { return "IDENTIFIED BY " + myText(p) },
		ask:    "SET SESSION print_identified_with_as_hex = ON; SHOW CREATE USER '%s'@'localhost';",
		found:  regexp.MustCompile(` IDENTIFIED WITH 'caching_sha2_password' AS (0x[0-9A-Fa-f]+) `), keeps: regexp.MustCompile(`^0x(?:[0-9A-Fa-f]{2}){40,120}$`),
		as: func(stored string) string { return "IDENTIFIED WITH caching_sha2_password AS " + stored }},
	"postgresql": pgKind{},
	"mongodb":    mongoKind{},
}

func kindOf(engine string) kind { return kinds[engine] }

// MariaDB and MySQL

type sqlKind struct {
	title          string
	server         string // it is installed when this file exists
	socket         string
	client, dumper string
	admin, dumping []string
	secret         func(password string) string
	ask            string         // how to ask for the stored password of a user
	found, keeps   *regexp.Regexp // where it stands in the answer, and what one looks like
	as             func(stored string) string
}

func nativeHash(p string) string {
	a := sha1.Sum([]byte(p))
	b := sha1.Sum(a[:])
	return "*" + strings.ToUpper(hex.EncodeToString(b[:]))
}

// myText writes a text for MySQL, where a backslash means something too.
func myText(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s) + "'"
}

// pattern makes a name literal in GRANT, where "_" would stand for any character.
func pattern(name string) string { return strings.ReplaceAll(name, "_", `\_`) }

var localHosts = []string{"localhost", "127.0.0.1"}

// do runs statements the engine wrote itself as the administrator of the database.
func (k sqlKind) do(ctx context.Context, q string, out io.Writer) error {
	return cmd{name: k.client, args: append(append([]string{}, k.admin...), "--batch", "--skip-column-names"), in: strings.NewReader(q), out: out}.run(ctx)
}

func mariadb(ctx context.Context, q string, out io.Writer) error {
	return kinds["mariadb"].(sqlKind).do(ctx, q, out)
}

func (k sqlKind) name() string { return k.title }
func (k sqlKind) there() bool  { return exists(k.server) }

func (k sqlKind) create(ctx context.Context, d Database) error {
	q := "CREATE DATABASE `" + d.Name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
	for _, host := range localHosts {
		q += "CREATE USER IF NOT EXISTS '" + d.User + "'@'" + host + "' " + k.secret(d.Password) + " WITH MAX_USER_CONNECTIONS 60;" +
			"GRANT ALL PRIVILEGES ON `" + pattern(d.Name) + "`.* TO '" + d.User + "'@'" + host + "';"
	}
	return k.do(ctx, q, nil)
}

func (k sqlKind) drop(ctx context.Context, d Database) error {
	q := ""
	if d.Name != "" {
		q += "DROP DATABASE IF EXISTS `" + d.Name + "`; DROP USER IF EXISTS '" + sqlVisitor(d.Name) + "'@'localhost';"
	}
	if d.User != "" {
		q += "DROP USER IF EXISTS '" + d.User + "'@'localhost', '" + d.User + "'@'127.0.0.1';"
	}
	return k.do(ctx, q, nil)
}

func (k sqlKind) password(ctx context.Context, d Database) error {
	s := k.secret(d.Password)
	return k.do(ctx, "ALTER USER '"+d.User+"'@'localhost' "+s+", '"+d.User+"'@'127.0.0.1' "+s+";", nil)
}

func (k sqlKind) sizes(ctx context.Context) (map[string]int64, error) {
	var b bytes.Buffer
	err := k.do(ctx, "SELECT table_schema, COALESCE(SUM(data_length+index_length),0) FROM information_schema.tables GROUP BY table_schema;", &b)
	return lineSizes(b.String()), err
}

func (k sqlKind) dump(ctx context.Context, d Database, w io.Writer) error {
	args := append(append(append([]string{}, k.admin...), "--single-transaction", "--quick", "--routines", "--triggers", "--events"), k.dumping...)
	return cmd{name: k.dumper, args: append(args, d.Name), out: w}.run(ctx)
}

// Views, triggers and procedures remember who made them and stop working when that user is gone. So the visitor of a
// database is always the same user. It is locked while nobody visits, and goes with the database.
var sqlGuests = struct {
	sync.Mutex
	in map[string]*sqlGuest // by kind and database
}{in: map[string]*sqlGuest{}}

type sqlGuest struct {
	password string
	visits   int
}

func sqlVisitor(db string) string {
	sum := sha256.Sum256([]byte(db))
	return "visit_" + hex.EncodeToString(sum[:10])
}

func (k sqlKind) guest(ctx context.Context, d Database, clean bool) (visitor, error) {
	if clean {
		if err := k.do(ctx, "DROP DATABASE IF EXISTS `"+d.Name+"`; CREATE DATABASE `"+d.Name+"` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;", nil); err != nil {
			return visitor{}, err
		}
	}
	g, key := &sqlGuests, k.title+"/"+d.Name
	who := "'" + sqlVisitor(d.Name) + "'@'localhost'"
	g.Lock()
	defer g.Unlock()
	in := g.in[key]
	if in == nil {
		in = &sqlGuest{password: core.Secret(20)}
		if err := k.do(ctx, "CREATE USER IF NOT EXISTS "+who+" IDENTIFIED BY '"+in.password+"'; ALTER USER "+who+" IDENTIFIED BY '"+in.password+"' ACCOUNT UNLOCK; GRANT ALL PRIVILEGES ON `"+pattern(d.Name)+"`.* TO "+who+";", nil); err != nil {
			return visitor{}, err
		}
		g.in[key] = in
	}
	in.visits++
	return visitor{name: sqlVisitor(d.Name), password: in.password, done: func() {
		g.Lock()
		defer g.Unlock()
		if in.visits--; in.visits == 0 {
			delete(g.in, key)
			_ = k.do(context.WithoutCancel(ctx), "ALTER USER IF EXISTS "+who+" ACCOUNT LOCK;", nil)
		}
	}}, nil
}

func (k sqlKind) stored(ctx context.Context, d Database) string {
	var b bytes.Buffer
	if k.do(ctx, fmt.Sprintf(k.ask, d.User), &b) != nil {
		return ""
	}
	if m := k.found.FindStringSubmatch(b.String()); m != nil && k.good(m[1]) {
		return m[1]
	}
	return ""
}

func (k sqlKind) good(stored string) bool { return k.keeps.MatchString(stored) }

func (k sqlKind) revive(ctx context.Context, d Database, stored string) error {
	q := "CREATE DATABASE IF NOT EXISTS `" + d.Name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
	for _, host := range localHosts {
		who := "'" + d.User + "'@'" + host + "'"
		q += "CREATE USER IF NOT EXISTS " + who + " " + k.secret(core.Secret(20)) + " WITH MAX_USER_CONNECTIONS 60;"
		if stored != "" {
			q += "ALTER USER " + who + " " + k.as(stored) + ";"
		}
		q += "GRANT ALL PRIVILEGES ON `" + pattern(d.Name) + "`.* TO " + who + ";"
	}
	return k.do(ctx, q, nil)
}

func (k sqlKind) load(ctx context.Context, d Database, v visitor, r io.Reader) error {
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(withoutDefiner(pw, r, k.title == "MySQL")) }()
	defer pr.Close()
	// In binary mode only the server reads the lines: "\!" would start a program here.
	return client(ctx, d.Account, "MYSQL_PWD="+v.password, pr, nil, k.client, "--no-defaults", "--binary-mode", "--user="+v.name, "--socket="+k.socket, d.Name)
}

func (k sqlKind) query(ctx context.Context, d Database, v visitor, q string) ([]Result, error) {
	c := mysql.NewConfig()
	c.User, c.Passwd, c.Net, c.Addr, c.DBName, c.MultiStatements = v.name, v.password, "unix", k.socket, d.Name, true
	con, err := mysql.NewConnector(c)
	if err != nil {
		return nil, err
	}
	return ask(ctx, sql.OpenDB(con), q)
}

// PostgreSQL

type pgKind struct{}

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func postgres(ctx context.Context, q string, out io.Writer) error {
	return cmd{name: "runuser", args: []string{"-u", "postgres", "--", "psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1"}, in: strings.NewReader("SET standard_conforming_strings = on;\n" + q), out: out, dir: "/"}.run(ctx)
}

func (pgKind) name() string { return "PostgreSQL" }
func (pgKind) there() bool  { return exists("/usr/bin/psql") }

func (pgKind) create(ctx context.Context, d Database) error {
	return postgres(ctx, `CREATE ROLE "`+d.User+`" LOGIN CONNECTION LIMIT 60 PASSWORD `+literal(d.Password)+";\n"+
		`CREATE DATABASE "`+d.Name+`" OWNER "`+d.User+`";`+"\n"+`REVOKE CONNECT ON DATABASE "`+d.Name+`" FROM PUBLIC;`, nil)
}

func (pgKind) drop(ctx context.Context, d Database) error {
	q := ""
	if d.Name != "" {
		q += `DROP DATABASE IF EXISTS "` + d.Name + `" WITH (FORCE);` + "\n"
	}
	if d.User != "" {
		q += `DROP ROLE IF EXISTS "` + d.User + `";` + "\n"
	}
	return postgres(ctx, q, nil)
}

func (pgKind) password(ctx context.Context, d Database) error {
	return postgres(ctx, `ALTER ROLE "`+d.User+`" PASSWORD `+literal(d.Password)+";", nil)
}

func (pgKind) sizes(ctx context.Context) (map[string]int64, error) {
	var b bytes.Buffer
	err := postgres(ctx, "SELECT datname || ' ' || pg_database_size(datname) FROM pg_database WHERE NOT datistemplate AND datname NOT IN ('postgres', '"+brand.Bin+"');", &b)
	return lineSizes(b.String()), err
}

func (pgKind) dump(ctx context.Context, d Database, w io.Writer) error {
	return cmd{name: "runuser", args: []string{"-u", "postgres", "--", "pg_dump", "--no-owner", "--no-privileges", d.Name}, out: w, dir: "/"}.run(ctx)
}

func (pgKind) guest(ctx context.Context, d Database, clean bool) (visitor, error) {
	var owner bytes.Buffer
	if err := postgres(ctx, "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = "+literal(d.Name)+";", &owner); err != nil {
		return visitor{}, err
	}
	own := strings.TrimSpace(owner.String())
	if core.DBName("user", own) != nil || !strings.HasPrefix(own, d.Account+"_") {
		return visitor{}, core.ErrNotFound
	}
	if clean {
		if err := postgres(ctx, `DROP DATABASE IF EXISTS "`+d.Name+`" WITH (FORCE);`+"\n"+`CREATE DATABASE "`+d.Name+`" OWNER "`+own+`";`+"\n"+`REVOKE CONNECT ON DATABASE "`+d.Name+`" FROM PUBLIC;`, nil); err != nil {
			return visitor{}, err
		}
	}
	v := newVisitor()
	v.done = func() { _ = postgres(context.WithoutCancel(ctx), `DROP ROLE IF EXISTS "`+v.name+`";`, nil) }
	return v, postgres(ctx, `CREATE ROLE "`+v.name+`" LOGIN PASSWORD '`+v.password+`' IN ROLE "`+own+`";`+"\n"+`ALTER ROLE "`+v.name+`" SET role = '`+own+`';`, nil)
}

var reScram = regexp.MustCompile(`^SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$`)

func (k pgKind) stored(ctx context.Context, d Database) string {
	var b bytes.Buffer
	_ = postgres(ctx, "SELECT rolpassword FROM pg_authid WHERE rolname = "+literal(d.User)+";", &b)
	if s := strings.TrimSpace(b.String()); k.good(s) {
		return s
	}
	return ""
}

func (pgKind) good(stored string) bool { return reScram.MatchString(stored) }

func (pgKind) revive(ctx context.Context, d Database, stored string) error {
	var b bytes.Buffer
	if err := postgres(ctx, "SELECT 'user' FROM pg_roles WHERE rolname = "+literal(d.User)+" UNION ALL SELECT 'db' FROM pg_database WHERE datname = "+literal(d.Name)+";", &b); err != nil {
		return err
	}
	q := ""
	if !strings.Contains(b.String(), "user") {
		q += `CREATE ROLE "` + d.User + `" LOGIN CONNECTION LIMIT 60 PASSWORD ` + literal(core.Secret(20)) + ";\n"
	}
	if stored != "" {
		q += `ALTER ROLE "` + d.User + `" PASSWORD ` + literal(stored) + ";\n"
	}
	if !strings.Contains(b.String(), "db") {
		q += `CREATE DATABASE "` + d.Name + `" OWNER "` + d.User + `";` + "\n" + `REVOKE CONNECT ON DATABASE "` + d.Name + `" FROM PUBLIC;`
	}
	return postgres(ctx, q, nil)
}

func (pgKind) load(ctx context.Context, d Database, v visitor, r io.Reader) error {
	return client(ctx, d.Account, "PGPASSWORD="+v.password, older(r), io.Discard, "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", v.name, d.Name)
}

func (pgKind) query(ctx context.Context, d Database, v visitor, q string) ([]Result, error) {
	c, err := pgx.ParseConfig("host=127.0.0.1 sslmode=disable default_query_exec_mode=simple_protocol")
	if err != nil {
		return nil, err
	}
	c.User, c.Password, c.Database = v.name, v.password, d.Name
	return ask(ctx, stdlib.OpenDB(*c), q)
}
