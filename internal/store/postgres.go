package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// The panel speaks one kind of SQL, the one of SQLite. This file is a thin driver around pgx that makes PostgreSQL
// understand it and behave the same: numbers for the places of values, one writer at a time, the number of a new row,
// and errors with the same words.

// IsPostgres tells whether a place is the address of a PostgreSQL database and not a file.
func IsPostgres(place string) bool {
	return strings.HasPrefix(place, "postgres://") || strings.HasPrefix(place, "postgresql://")
}

// Shown is an address without its password.
func Shown(place string) string {
	u, err := url.Parse(place)
	if err != nil || !IsPostgres(place) {
		return place
	}
	q := u.Query()
	for _, k := range []string{"password", "sslpassword"} {
		if q.Has(k) {
			q.Set(k, "xxxxx")
			u.RawQuery = q.Encode()
		}
	}
	return u.Redacted()
}

func pgConfig(place string) (*pgx.ConnConfig, error) {
	u, err := url.Parse(place)
	if err != nil {
		return nil, errors.New("this is not a complete address of a database") // the error of url.Parse repeats the password
	}
	c, err := pgx.ParseConfig(place)
	if err != nil {
		return nil, fmt.Errorf("the address %s cannot be used", Shown(place))
	}
	if ip := net.ParseIP(c.Host); u.Query().Get("sslmode") == "" && !strings.HasPrefix(c.Host, "/") && c.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		q := u.Query()
		q.Set("sslmode", "require") // passwords and customers' data never cross a network in the open unless somebody asks for it
		u.RawQuery = q.Encode()
		if c, err = pgx.ParseConfig(u.String()); err != nil {
			return nil, fmt.Errorf("the address %s cannot be used", Shown(place))
		}
	}
	c.DefaultQueryExecMode = pgx.QueryExecModeExec // no prepared statements, so a pooler such as PgBouncer may stand between
	c.ConnectTimeout = 10 * time.Second
	return c, nil
}

func pgOpen(c *pgx.ConnConfig) *sql.DB {
	return sql.OpenDB(pgConnector{stdlib.GetConnector(*c, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET lock_timeout = '10s'")
		return err
	}))})
}

// Clear takes the tables of a panel out of a PostgreSQL database.
func Clear(ctx context.Context, place string) error {
	c, err := pgConfig(place)
	if err != nil {
		return err
	}
	db := pgOpen(c)
	defer db.Close()
	return Tx(ctx, db, func(tx *sql.Tx) error {
		all, err := Query(ctx, tx, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`)
		if err != nil {
			return err
		}
		if !slices.Contains(all, "schema_version") {
			return errors.New("this database does not belong to a panel")
		}
		for _, t := range all {
			if _, err := tx.ExecContext(ctx, `DROP TABLE `+pgx.Identifier{t}.Sanitize()+` CASCADE`); err != nil {
				return err
			}
		}
		return nil
	})
}

func openPostgres(ctx context.Context, place string) (*sql.DB, error) {
	c, err := pgConfig(place)
	if err != nil {
		return nil, err
	}
	db := pgOpen(c)
	db.SetMaxOpenConns(8)
	db.SetConnMaxIdleTime(5 * time.Minute)
	// After a restart of the machine the panel may be up before its database is.
	for n := 0; ; n++ {
		err := db.PingContext(ctx)
		if err == nil {
			break
		}
		var refused *pgconn.PgError
		if errors.As(err, &refused) && refused.Code[:2] != "57" || n == 30 || ctx.Err() != nil || !patient(ctx) {
			_ = db.Close()
			return nil, fmt.Errorf("the database %s does not answer: %w", Shown(place), err)
		}
		if n == 0 {
			slog.Warn("the database does not answer yet", "at", Shown(place))
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	if err := upgradePostgres(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

type hurryKey struct{}

// Hurry makes Open give up at once when a database does not answer. The program that starts with the machine waits instead.
func Hurry(ctx context.Context) context.Context { return context.WithValue(ctx, hurryKey{}, true) }

func patient(ctx context.Context) bool { return ctx.Value(hurryKey{}) == nil }

func upgradePostgres(ctx context.Context, db *sql.DB) error {
	return Tx(ctx, db, func(tx *sql.Tx) error {
		var has bool
		if err := tx.QueryRowContext(ctx, `SELECT to_regclass('schema_version') IS NOT NULL`).Scan(&has); err != nil {
			return err
		}
		at := 0
		if !has {
			var other int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = current_schema()`).Scan(&other); err != nil {
				return err
			}
			if other > 0 {
				return errors.New("this database already holds the tables of another program, use an empty one")
			}
			if _, err := tx.ExecContext(ctx, `CREATE TABLE schema_version (at INTEGER NOT NULL)`); err != nil {
				return err
			}
		} else if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(at), 0) FROM schema_version`).Scan(&at); err != nil {
			return err
		}
		if at > len(steps) {
			return errors.New("the database was written by a newer version")
		}
		if at == len(steps) {
			return nil
		}
		for ; at < len(steps); at++ {
			for _, q := range pgSchema(steps[at]) {
				if _, err := tx.ExecContext(ctx, q); err != nil {
					return fmt.Errorf("schema %d: %w", at+1, err)
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (at) VALUES (?)`, at); err != nil {
			return err
		}
		return pgCount(ctx, tx)
	})
}

// pgCount makes the numbers of new rows go on after the highest one that is there.
func pgCount(ctx context.Context, tx *sql.Tx) error {
	for t := range numbered {
		if _, err := tx.ExecContext(ctx, `SELECT setval(s, m) FROM (SELECT s, GREATEST((SELECT max(id) FROM `+t+`), pg_sequence_last_value(s)) AS m
			FROM (SELECT pg_get_serial_sequence('`+t+`', 'id')::regclass AS s) x) y WHERE m > 0`); err != nil {
			return err
		}
	}
	return nil
}

// After makes sure that the next row of a table gets a number above last.
func After(ctx context.Context, db *sql.DB, tx *sql.Tx, table string, last int64) error {
	if _, ok := db.Driver().(pgDriver); ok {
		_, err := tx.ExecContext(ctx, `SELECT setval(s, ?1) FROM (SELECT pg_get_serial_sequence(?2, 'id')::regclass AS s) x WHERE ?1 > COALESCE(pg_sequence_last_value(s), 0)`, last, table)
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = max(seq, ?) WHERE name = ?`, last, table)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)`, table, last)
	return err
}

// Next is the number for a new account. SQLite gives the highest one out again when its row is deleted, and work that
// still waits for the old account would then reach the new one.
func Next(ctx context.Context, db *sql.DB, tx *sql.Tx) (id int64, err error) {
	if _, ok := db.Driver().(pgDriver); ok {
		return id, tx.QueryRowContext(ctx, `SELECT nextval(pg_get_serial_sequence('users', 'id')::regclass)`).Scan(&id)
	}
	if err = tx.QueryRowContext(ctx, `SELECT 1 + max((SELECT coalesce(max(id), 0) FROM users), (SELECT coalesce(max(CAST(value AS INTEGER)), 0) FROM settings WHERE key = 'last_user'))`).Scan(&id); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('last_user', ?1) ON CONFLICT (key) DO UPDATE SET value = ?1`, strconv.FormatInt(id, 10))
	return id, err
}

type pgConnector struct{ driver.Connector }

type pgDriver struct{ driver.Driver }

func (c pgConnector) Driver() driver.Driver { return pgDriver{c.Connector.Driver()} }

func (c pgConnector) Connect(ctx context.Context) (driver.Conn, error) {
	x, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &pgConn{Conn: x.(*stdlib.Conn)}, nil
}

type pgConn struct {
	*stdlib.Conn
	in bool // a transaction is open
}

// One writer at a time, like SQLite: what a transaction has read stays true until it ends.
const pgLock = `SELECT pg_advisory_xact_lock(4850372)`

func (c *pgConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.BeginTx(ctx, o)
	if err != nil {
		return nil, err
	}
	if _, err := c.Conn.ExecContext(ctx, pgLock, nil); err != nil {
		return nil, errors.Join(err, tx.Rollback())
	}
	c.in = true
	return pgTx{tx, c}, nil
}

func (c *pgConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

type pgTx struct {
	driver.Tx
	c *pgConn
}

func (t pgTx) Commit() error   { t.c.in = false; return pgSay(t.Tx.Commit()) }
func (t pgTx) Rollback() error { t.c.in = false; return t.Tx.Rollback() }

func (c *pgConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	return c.Conn.PrepareContext(ctx, pgQuery(q))
}

func (c *pgConn) CheckNamedValue(v *driver.NamedValue) error {
	x, err := driver.DefaultParameterConverter.ConvertValue(v.Value)
	if err != nil {
		return err
	}
	v.Value = pgValue(x)
	return nil
}

func pgValue(v any) any {
	switch x := v.(type) {
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	case []byte:
		return pgValue(string(x))
	case string: // logs of programs can hold anything
		return strings.ReplaceAll(strings.ToValidUTF8(x, "\uFFFD"), "\x00", "")
	}
	return v
}

func (c *pgConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.QueryContext(ctx, pgQuery(q), args)
	return rows, pgSay(err)
}

func (c *pgConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	q = pgQuery(q)
	if c.in {
		return c.exec(ctx, q, args)
	}
	tx, err := c.BeginTx(ctx, driver.TxOptions{})
	if err != nil {
		return nil, err
	}
	res, err := c.exec(ctx, q, args)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return res, tx.Commit()
}

type pgResult struct{ id, n int64 }

func (r pgResult) LastInsertId() (int64, error) {
	if r.id == 0 {
		return 0, errors.New("no row was added")
	}
	return r.id, nil
}
func (r pgResult) RowsAffected() (int64, error) { return r.n, nil }

func (c *pgConn) exec(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if !numbered[into(q)] {
		res, err := c.Conn.ExecContext(ctx, q, args)
		return res, pgSay(err)
	}
	rows, err := c.Conn.QueryContext(ctx, q+" RETURNING id", args)
	if err != nil {
		return nil, pgSay(err)
	}
	var r pgResult
	one := make([]driver.Value, 1)
	for {
		if err := rows.Next(one); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			_ = rows.Close()
			return nil, pgSay(err)
		}
		r.n++
		r.id, _ = one[0].(int64)
	}
	return r, pgSay(rows.Close())
}

type pgError struct {
	text  string
	cause error
}

func (e *pgError) Error() string { return e.text + " (" + e.cause.Error() + ")" }
func (e *pgError) Unwrap() error { return e.cause }

// pgSay gives a broken rule the words SQLite has for it, because the panel reads them.
func pgSay(err error) error {
	var e *pgconn.PgError
	if !errors.As(err, &e) {
		return err
	}
	what := ""
	switch e.Code {
	case "23505":
		what = "UNIQUE constraint failed: " + e.TableName + "." + strings.TrimSuffix(strings.TrimPrefix(e.ConstraintName, e.TableName+"_"), "_key")
	case "23503":
		what = "FOREIGN KEY constraint failed"
	case "23514":
		what = "CHECK constraint failed"
	case "23502":
		what = "NOT NULL constraint failed: " + e.TableName + "." + e.ColumnName
	default:
		return err
	}
	return &pgError{what, err}
}
