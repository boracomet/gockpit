package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/boracomet/gockpit/internal/stand/pgtest"
	"github.com/boracomet/gockpit/internal/store"
)

// both runs a test on SQLite, and on PostgreSQL when there is one for tests.
func both(t *testing.T, f func(t *testing.T, open func(t *testing.T) *sql.DB)) {
	t.Run("sqlite", func(t *testing.T) {
		f(t, func(t *testing.T) *sql.DB { return open(t, filepath.Join(t.TempDir(), "panel.db")) })
	})
	t.Run("postgres", func(t *testing.T) { f(t, postgres) })
}

func postgres(t *testing.T) *sql.DB {
	t.Helper()
	at, drop, err := pgtest.New()
	if err != nil {
		t.Fatal(err)
	}
	if at == "" {
		t.Skip("GOCKPIT_TEST_DATABASE names no PostgreSQL server")
	}
	t.Cleanup(drop)
	return open(t, at)
}

func open(t *testing.T, at string) *sql.DB {
	t.Helper()
	db, err := store.Open(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func add(t *testing.T, db *sql.DB, q string, args ...any) int64 {
	t.Helper()
	res, err := db.ExecContext(t.Context(), q, args...)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

const addUser = `INSERT INTO users (role, email, password, limits, server, account, suspended, created) VALUES ('admin', ?1, 'x', '{}', 1, ?2, ?3, 7)`

func TestSame(t *testing.T) {
	both(t, func(t *testing.T, open func(*testing.T) *sql.DB) {
		ctx, db := t.Context(), open(t)
		a := add(t, db, addUser, "a@example.com", "aa", true)
		var off bool
		if err := db.QueryRowContext(ctx, `SELECT suspended FROM users WHERE id = ?`, a).Scan(&off); err != nil || !off {
			t.Errorf("a yes came back as %v, %v", off, err)
		}
		for q, want := range map[string]string{
			`INSERT INTO users (role, email, password, limits, server, account, created) VALUES ('admin', 'a@example.com', '', '', 1, 'bb', 7)`: "UNIQUE constraint failed: users.email",
			`INSERT INTO users (role, email, password, limits, server, account, created) VALUES ('admin', 'b@example.com', '', '', 1, 'aa', 7)`: "UNIQUE constraint failed: users.account",
			`INSERT INTO users (role, email, password, limits, server, account, created) VALUES ('admin', 'b@example.com', '', '', 9, 'bb', 7)`: "FOREIGN KEY constraint failed",
			`INSERT INTO users (role, email, password, limits, server, account, created) VALUES ('king', 'b@example.com', '', '', 1, 'bb', 7)`:  "CHECK constraint failed",
			`INSERT INTO keys (user, name) VALUES (1, 'x')`: "NOT NULL constraint failed: keys.key",
		} {
			if _, err := db.ExecContext(ctx, q); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: got %v, want %s", q, err, want)
			}
		}
		res, err := db.ExecContext(ctx, `UPDATE users SET note = ? WHERE user = ?`, "x", a)
		if err == nil {
			t.Errorf("a column that is not there: %v", res)
		}
		if res, err = db.ExecContext(ctx, `UPDATE users SET note = ? WHERE id = ?`, "a\x00b\xffc ?1 user", a); err != nil {
			t.Fatal(err)
		}
		if n, err := res.RowsAffected(); n != 1 || err != nil {
			t.Error(n, err)
		}
		// A row that goes takes its own along.
		add(t, db, `INSERT INTO keys (user, name, key) VALUES (?, 'x', 'y')`, a)
		if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, a); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM keys`).Scan(&n); err != nil || n != 0 {
			t.Error(n, err)
		}
		// Texts sort by their bytes.
		for _, k := range []string{"b", "ä", "B", "_"} {
			if _, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?1, ?2) ON CONFLICT (key) DO UPDATE SET value = ?2`, k, k); err != nil {
				t.Fatal(err)
			}
		}
		keys, err := store.Query(ctx, db, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `SELECT key FROM settings ORDER BY key`)
		if err != nil || strings.Join(keys, "") != "B_bä" {
			t.Error(keys, err)
		}
	})
}

// What a transaction has counted stays true until it ends, whoever else wants to write.
func TestOneWriter(t *testing.T) {
	both(t, func(t *testing.T, open func(*testing.T) *sql.DB) {
		ctx, db := t.Context(), open(t)
		full := errors.New("full")
		var wg sync.WaitGroup
		var mu sync.Mutex
		in := 0
		for i := range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := store.Tx(ctx, db, func(tx *sql.Tx) error {
					var n int
					if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM settings`).Scan(&n); err != nil {
						return err
					}
					if n >= 5 {
						return full
					}
					_, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, '')`, string(rune('a'+i)))
					return err
				})
				if err == nil {
					mu.Lock()
					in++
					mu.Unlock()
				} else if !errors.Is(err, full) {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if in != 5 {
			t.Errorf("%d got one of 5 places", in)
		}
	})
}

func TestAfter(t *testing.T) {
	both(t, func(t *testing.T, open func(*testing.T) *sql.DB) {
		ctx, db := t.Context(), open(t)
		u := add(t, db, addUser, "a@example.com", "aa", false)
		site := func(last int64, name string) (id int64) {
			t.Helper()
			if err := store.Tx(ctx, db, func(tx *sql.Tx) error {
				if err := store.After(ctx, db, tx, "sites", last); err != nil {
					return err
				}
				res, err := tx.ExecContext(ctx, `INSERT INTO sites (user, server, domain, spec, created) VALUES (?, 1, ?, '', 1)`, u, name)
				if err == nil {
					id, err = res.LastInsertId()
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return id
		}
		for i, want := range []int64{1, 2, 41, 42} {
			if got := site([]int64{0, 1, 40, 7}[i], string(rune('a'+i))); got != want {
				t.Errorf("site %d has number %d, want %d", i, got, want)
			}
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM sites`); err != nil {
			t.Fatal(err)
		}
		if got := site(0, "x"); got != 43 {
			t.Errorf("a number was given out twice: %d", got)
		}
	})
}

func fill(t *testing.T, db *sql.DB) {
	t.Helper()
	a := add(t, db, addUser, "a@example.com", "aa", true)
	b := add(t, db, `INSERT INTO users (role, parent, email, password, limits, server, account, created) VALUES ('customer', ?, 'b@example.com', 'ş€\n''', '{}', 1, 'bb', 7)`, a)
	pl := add(t, db, `INSERT INTO plans (owner, role, name, limits) VALUES (?, 'customer', 'Küçük', '{"a":1}')`, a)
	for _, q := range []string{
		`UPDATE users SET plan = ?1 WHERE id > 0`,
		`INSERT INTO usage (user, disk, memory, cpu, procs, at) VALUES (1, 9007199254740993, 2, 0.1, 4, ?1)`,
		`INSERT INTO usage (user, disk, memory, cpu, procs, at) VALUES (2, 1, 2, 7, 4, ?1)`,
	} {
		if _, err := db.ExecContext(t.Context(), q, pl); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"x.example.com", "y.example.com"} {
		add(t, db, `INSERT INTO sites (user, server, domain, spec, created) VALUES (?, 1, ?, '{}', 1)`, b, d)
	}
	if _, err := db.ExecContext(t.Context(), `DELETE FROM sites WHERE domain = 'y.example.com'`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO addresses (user, name, created) VALUES (2, 'panel.example.net', 1)`,
		`INSERT INTO resellers (user, name) VALUES (2, 'Ajans')`,
		`INSERT INTO google (address, client, secret) VALUES (0, 'c', 's')`,
		`INSERT INTO google_people (user, sub, email, created) VALUES (2, 's', 'b@example.com', 1)`,
		`INSERT INTO passkeys (user, host, credential, key, handle, count, name, created) VALUES (2, 'h', 'c', 'k', 'h', 0, 'n', 1)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCopy(t *testing.T) {
	both(t, func(t *testing.T, there func(*testing.T) *sql.DB) {
		ctx := t.Context()
		from := open(t, filepath.Join(t.TempDir(), "from.db"))
		fill(t, from)
		to := there(t)
		if err := store.Copy(ctx, from, to, false); err != nil {
			t.Fatal(err)
		}
		if err := store.Copy(ctx, from, to, false); !errors.Is(err, store.ErrUsed) {
			t.Errorf("a panel was written over: %v", err)
		}
		if err := store.Copy(ctx, from, to, true); err != nil {
			t.Error(err)
		}
		// Numbers go on, also those of rows that are gone.
		if id := add(t, to, `INSERT INTO sites (user, server, domain, spec, created) VALUES (2, 1, 'z.example.com', '', 1)`); id != 3 {
			t.Errorf("the next site has number %d", id)
		}
		if id := add(t, to, addUser, "c@example.com", "cc", false); id != 3 {
			t.Errorf("the next person has number %d", id)
		}
		if id := add(t, to, `INSERT INTO passkeys (user, host, credential, key, handle, count, name, created) VALUES (2, 'h', 'd', 'k', 'h', 0, 'n', 1)`); id != 2 {
			t.Errorf("the next passkey has number %d", id)
		}
		file := filepath.Join(t.TempDir(), "back.db")
		if err := store.Snapshot(ctx, to, file); err != nil {
			t.Fatal(err)
		}
		if err := store.Snapshot(ctx, to, file); err == nil {
			t.Error("a file was written over")
		}
		back := open(t, file)
		var name string
		var cpu float64
		var disk int64
		if err := back.QueryRowContext(ctx, `SELECT u.password, g.cpu, (SELECT disk FROM usage WHERE user = 1) FROM users u JOIN usage g ON g.user = u.id WHERE u.id = 2`).Scan(&name, &cpu, &disk); err != nil || name != `ş€\n'` || cpu != 7 || disk != 9007199254740993 {
			t.Errorf("%q %v %d %v", name, cpu, disk, err)
		}
		if id := add(t, back, `INSERT INTO sites (user, server, domain, spec, created) VALUES (2, 1, 'q.example.com', '', 1)`); id != 4 {
			t.Errorf("the next site has number %d", id)
		}
	})
}

func TestForeignTables(t *testing.T) {
	at, drop, err := pgtest.New()
	if err != nil {
		t.Fatal(err)
	}
	if at == "" {
		t.Skip("GOCKPIT_TEST_DATABASE names no PostgreSQL server")
	}
	defer drop()
	db, err := sql.Open("pgx", at)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE orders (id int)`); err != nil {
		t.Fatal(err)
	}
	if db, err := store.Open(t.Context(), at); err == nil {
		_ = db.Close()
		t.Error("the tables went between those of another program")
	}
}

func TestShown(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://me:secret@db.example.com/x":           "postgres://me:xxxxx@db.example.com/x",
		"postgres:///x?host=/run/postgresql&password=abc": "postgres:///x?host=%2Frun%2Fpostgresql&password=xxxxx",
		"/var/lib/x.db": "/var/lib/x.db",
	} {
		if got := store.Shown(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	_, err := store.Open(store.Hurry(context.Background()), "postgres://me:secret@127.0.0.1:1/x")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("%v", err)
	}
	_, err = store.Open(store.Hurry(context.Background()), "postgres://me:sec%ret@127.0.0.1:1/x")
	if err == nil || strings.Contains(err.Error(), "ret@") {
		t.Errorf("%v", err)
	}
}

// The doctor asks this on both databases.
func TestCheck(t *testing.T) {
	both(t, func(t *testing.T, open func(*testing.T) *sql.DB) {
		db := open(t)
		add(t, db, addUser, "a@example.com", "aa", false)
		if bad, err := store.Check(t.Context(), db); err != nil || len(bad) != 0 {
			t.Errorf("a whole database: %q, %v", bad, err)
		}
		if t.Name() == "TestCheck/sqlite" { // only there it can be of use
			if err := store.Reindex(t.Context(), db); err != nil {
				t.Errorf("the lists for searching: %v", err)
			}
			return
		}
		if _, err := db.ExecContext(t.Context(), `DROP TABLE messages`); err != nil {
			t.Fatal(err)
		}
		if bad, _ := store.Check(t.Context(), db); len(bad) != 1 || store.OnlyIndexes(bad) {
			t.Errorf("a table that cannot be read: %q", bad)
		}
	})
}
