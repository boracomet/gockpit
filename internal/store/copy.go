package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrUsed says that a database already holds a panel.
var ErrUsed = errors.New("this database already holds a panel")

// Snapshot writes everything in db into a new SQLite file, which a panel can start from.
func Snapshot(ctx context.Context, db *sql.DB, file string) error {
	if _, err := os.Lstat(file); err == nil {
		return fmt.Errorf("%s is already there", file)
	}
	to, err := Open(ctx, file)
	if err == nil {
		err = errors.Join(Copy(ctx, db, to, false), to.Close()) // closing puts everything into the one file
	}
	if err != nil {
		for _, end := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(file + end)
		}
	}
	return err
}

// Copy brings everything from one database into another one and compares both afterwards. It is one transaction, so the
// other database holds either all of it or what it held before. Both have the newest schema, because Open sees to that.
func Copy(ctx context.Context, from, to *sql.DB, replace bool) error {
	_, pg := to.Driver().(pgDriver)
	return Tx(ctx, to, func(tx *sql.Tx) error {
		var people int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&people); err != nil {
			return err
		}
		if people > 0 && !replace {
			return ErrUsed
		}
		wait := `PRAGMA defer_foreign_keys = ON`
		if pg {
			wait = `SET CONSTRAINTS ALL DEFERRED`
		}
		if _, err := tx.ExecContext(ctx, wait); err != nil {
			return err
		}
		for _, t := range tables {
			// The rows of all tables go in any order, so nothing may follow the deletion of a row into another table by then.
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+t); err != nil {
				return err
			}
		}
		for _, t := range tables {
			if err := copyTable(ctx, from, tx, t); err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
		}
		if pg {
			if err := pgCount(ctx, tx); err != nil {
				return err
			}
		}
		// Numbers of websites that are gone are never given out again: their folders and names may still be on a server.
		for t := range numbered {
			last, err := lastNumber(ctx, from, t)
			if err == nil && last > 0 {
				err = keepNumber(ctx, to, tx, t, last)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
		}
		for _, t := range tables {
			if err := same(ctx, from, tx, t); err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
		}
		return nil
	})
}

// tables are all tables of the newest schema, in the order in which they were made.
var tables = func() (out []string) {
	for _, s := range steps {
		for _, q := range statements(s) {
			if m := reTable.FindStringSubmatch(q); m != nil {
				out = append(out, m[1])
			}
			if name, ok := strings.CutPrefix(q, "DROP TABLE "); ok {
				for i, t := range out {
					if t == name {
						out = append(out[:i], out[i+1:]...)
						break
					}
				}
			}
		}
	}
	return out
}()

type asker interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// all asks for a whole table, sorted by everything in it, so that both databases answer in the same order.
func all(ctx context.Context, db asker, table string) (*sql.Rows, []string, error) {
	rows, err := db.QueryContext(ctx, `SELECT * FROM `+table+` LIMIT 0`)
	if err != nil {
		return nil, nil, err
	}
	cols, err := rows.Columns()
	if err := errors.Join(err, rows.Close()); err != nil {
		return nil, nil, err
	}
	list := strings.Join(cols, ", ")
	rows, err = db.QueryContext(ctx, `SELECT `+list+` FROM `+table+` ORDER BY `+list)
	return rows, cols, err
}

// row reads one row. Texts come out the way PostgreSQL can keep them.
func row(rows *sql.Rows, n int) ([]any, error) {
	v, at := make([]any, n), make([]any, n)
	for i := range v {
		at[i] = &v[i]
	}
	if err := rows.Scan(at...); err != nil {
		return nil, err
	}
	for i := range v {
		v[i] = pgValue(v[i])
	}
	return v, nil
}

func copyTable(ctx context.Context, from *sql.DB, to *sql.Tx, table string) error {
	rows, cols, err := all(ctx, from, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	q := `INSERT INTO ` + table + ` (` + strings.Join(cols, ", ") + `) VALUES (` + strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",") + `)`
	for rows.Next() {
		v, err := row(rows, len(cols))
		if err != nil {
			return err
		}
		if _, err := to.ExecContext(ctx, q, v...); err != nil {
			return err
		}
	}
	return rows.Err()
}

// same compares a table in both databases row by row.
func same(ctx context.Context, from *sql.DB, to *sql.Tx, table string) error {
	a, cols, err := all(ctx, from, table)
	if err != nil {
		return err
	}
	defer a.Close()
	b, other, err := all(ctx, to, table)
	if err != nil {
		return err
	}
	defer b.Close()
	if strings.Join(cols, " ") != strings.Join(other, " ") {
		return errors.New("the copy has other columns")
	}
	for n := 1; ; n++ {
		more := a.Next()
		if more != b.Next() {
			return fmt.Errorf("the copy has another number of rows, seen at row %d", n)
		}
		if !more {
			return errors.Join(a.Err(), b.Err())
		}
		x, err := row(a, len(cols))
		if err != nil {
			return err
		}
		y, err := row(b, len(cols))
		if err != nil {
			return err
		}
		for i := range x {
			if x[i] != y[i] {
				return fmt.Errorf("the copy differs in %s, seen at row %d", cols[i], n) // the value may be a secret
			}
		}
	}
}

// lastNumber is the highest number a table ever gave out, as far as its database remembers it.
func lastNumber(ctx context.Context, db *sql.DB, table string) (last int64, err error) {
	q := `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = ?), 0)`
	if _, ok := db.Driver().(pgDriver); ok {
		q = `SELECT COALESCE(pg_sequence_last_value(pg_get_serial_sequence(?, 'id')::regclass), 0)`
	}
	return last, db.QueryRowContext(ctx, q, table).Scan(&last)
}

func keepNumber(ctx context.Context, db *sql.DB, tx *sql.Tx, table string, last int64) error {
	if _, ok := db.Driver().(pgDriver); !ok && !strings.Contains(strings.Join(steps, ""), "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY AUTOINCREMENT") {
		return nil // SQLite remembers this only for tables that ask for it
	}
	return After(ctx, db, tx, table, last)
}
