// Package store opens the database of the panel: one SQLite file, or PostgreSQL when somebody asks for it.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	_ "modernc.org/sqlite"
)

// steps are the versions of the schema. Old ones never change; a new version adds one at the end. They are written for
// SQLite; pgSchema turns them into what PostgreSQL wants, so keep to plain CREATE TABLE, CREATE INDEX, ALTER TABLE and INSERT.
var steps = []string{`
CREATE TABLE users (
	id INTEGER PRIMARY KEY, role TEXT NOT NULL CHECK (role IN ('admin','reseller','customer')), parent INTEGER REFERENCES users(id),
	email TEXT NOT NULL UNIQUE, name TEXT NOT NULL DEFAULT '', password TEXT NOT NULL, changed INTEGER NOT NULL DEFAULT 0,
	totp TEXT NOT NULL DEFAULT '', totp_on INTEGER NOT NULL DEFAULT 0, totp_step INTEGER NOT NULL DEFAULT 0,
	locale TEXT NOT NULL DEFAULT 'en', skin TEXT NOT NULL DEFAULT '', plan INTEGER REFERENCES plans(id) ON DELETE SET NULL, limits TEXT NOT NULL,
	server INTEGER NOT NULL REFERENCES servers(id), account TEXT NOT NULL UNIQUE, ready INTEGER NOT NULL DEFAULT 0,
	suspended INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE INDEX users_parent ON users(parent);
CREATE TABLE recovery (user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, hash TEXT NOT NULL, used INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (user, hash));
CREATE TABLE sessions (hash TEXT PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, by INTEGER REFERENCES users(id) ON DELETE CASCADE, parent_hash TEXT NOT NULL DEFAULT '',
	created INTEGER NOT NULL, seen INTEGER NOT NULL, ip TEXT NOT NULL, agent TEXT NOT NULL);
CREATE TABLE tokens (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, hash TEXT NOT NULL UNIQUE, readonly INTEGER NOT NULL, created INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0);
CREATE TABLE plans (id INTEGER PRIMARY KEY, owner INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, role TEXT NOT NULL, name TEXT NOT NULL, limits TEXT NOT NULL);
CREATE TABLE servers (id INTEGER PRIMARY KEY, name TEXT NOT NULL, address TEXT NOT NULL DEFAULT '', pin TEXT NOT NULL DEFAULT '', token TEXT NOT NULL DEFAULT '', token_until INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
CREATE TABLE sites (id INTEGER PRIMARY KEY AUTOINCREMENT, user INTEGER NOT NULL REFERENCES users(id), server INTEGER NOT NULL REFERENCES servers(id), domain TEXT NOT NULL UNIQUE, spec TEXT NOT NULL,
	hook TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', backup INTEGER NOT NULL DEFAULT 0, cert_error TEXT NOT NULL DEFAULT '', cert_until INTEGER NOT NULL DEFAULT 0, cert_try INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
CREATE INDEX sites_user ON sites(user);
CREATE TABLE names (name TEXT PRIMARY KEY, site INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE);
CREATE TABLE databases (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id), server INTEGER NOT NULL, site INTEGER REFERENCES sites(id) ON DELETE SET NULL, engine TEXT NOT NULL, name TEXT NOT NULL, login TEXT NOT NULL, created INTEGER NOT NULL, UNIQUE (server, engine, name));
CREATE TABLE jobs (id INTEGER PRIMARY KEY AUTOINCREMENT, user INTEGER NOT NULL REFERENCES users(id), site INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE, whenever TEXT NOT NULL, command TEXT NOT NULL, off INTEGER NOT NULL DEFAULT 0);
CREATE TABLE zones (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id), server INTEGER NOT NULL, name TEXT NOT NULL UNIQUE, dnssec INTEGER NOT NULL DEFAULT 0, next INTEGER NOT NULL DEFAULT 1, records TEXT NOT NULL);
CREATE TABLE mail_domains (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id), server INTEGER NOT NULL, name TEXT NOT NULL UNIQUE);
CREATE TABLE mailboxes (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id), domain INTEGER NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE, address TEXT NOT NULL UNIQUE, hash TEXT NOT NULL, quota INTEGER NOT NULL, off INTEGER NOT NULL DEFAULT 0, reply TEXT NOT NULL DEFAULT '', subject TEXT NOT NULL DEFAULT '');
CREATE TABLE mail_aliases (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id), domain INTEGER NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE, address TEXT NOT NULL UNIQUE, goes TEXT NOT NULL);
CREATE TABLE ftp (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id), name TEXT NOT NULL UNIQUE, hash TEXT NOT NULL, path TEXT NOT NULL);
CREATE TABLE keys (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, key TEXT NOT NULL);
CREATE TABLE tasks (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, title TEXT NOT NULL, state TEXT NOT NULL, log TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', link TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL, ended INTEGER NOT NULL DEFAULT 0);
CREATE TABLE audit (id INTEGER PRIMARY KEY, at INTEGER NOT NULL, user INTEGER NOT NULL, email TEXT NOT NULL, by TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL, action TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '');
CREATE INDEX audit_user ON audit(user, at);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE usage (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, disk INTEGER NOT NULL, memory INTEGER NOT NULL, cpu REAL NOT NULL, procs INTEGER NOT NULL, at INTEGER NOT NULL);
INSERT INTO servers (id, name, created) VALUES (1, '', 0);
`, `
ALTER TABLE users ADD COLUMN quiet INTEGER NOT NULL DEFAULT 0;
CREATE TABLE letters (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, mark TEXT NOT NULL DEFAULT '', subject TEXT NOT NULL, body TEXT NOT NULL,
	tries INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL, sent INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE UNIQUE INDEX letters_mark ON letters(user, mark) WHERE mark <> '';
CREATE TABLE resets (hash TEXT PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, until INTEGER NOT NULL);
`, `
ALTER TABLE usage ADD COLUMN iops INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage ADD COLUMN io INTEGER NOT NULL DEFAULT 0;
`, `
CREATE TABLE cloudflare (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, token TEXT NOT NULL, account TEXT NOT NULL DEFAULT '', rights TEXT NOT NULL DEFAULT '{}',
	auto INTEGER NOT NULL DEFAULT 1, orange INTEGER NOT NULL DEFAULT 1, error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE TABLE tunnels (user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, server INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE, account TEXT NOT NULL, tunnel TEXT NOT NULL, PRIMARY KEY (user, server));
ALTER TABLE sites ADD COLUMN cloud TEXT NOT NULL DEFAULT '{}';
`, `
ALTER TABLE users ADD COLUMN over INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN open TEXT NOT NULL DEFAULT '';
CREATE TABLE traffic (user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, site INTEGER NOT NULL, day TEXT NOT NULL, hits INTEGER NOT NULL, bytes INTEGER NOT NULL, PRIMARY KEY (user, site, day));
`, `
CREATE TABLE watches (site INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE, every INTEGER NOT NULL DEFAULT 15, path TEXT NOT NULL DEFAULT '/', word TEXT NOT NULL DEFAULT '', slow INTEGER NOT NULL DEFAULT 5000,
	state TEXT NOT NULL DEFAULT '', why TEXT NOT NULL DEFAULT '', code INTEGER NOT NULL DEFAULT 0, ms INTEGER NOT NULL DEFAULT 0, outside TEXT NOT NULL DEFAULT '', until INTEGER NOT NULL DEFAULT 0, trusted INTEGER NOT NULL DEFAULT 0,
	misses INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, turn INTEGER NOT NULL DEFAULT 0, since INTEGER NOT NULL DEFAULT 0, seen INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL DEFAULT 0);
CREATE INDEX watches_due ON watches(due);
CREATE TABLE looks (site INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE, hour INTEGER NOT NULL, secs INTEGER NOT NULL, good INTEGER NOT NULL, ms INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY (site, hour));
CREATE TABLE outages (id INTEGER PRIMARY KEY, site INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE, began INTEGER NOT NULL, ended INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL, why TEXT NOT NULL, code INTEGER NOT NULL DEFAULT 0);
CREATE INDEX outages_site ON outages(site, began);
CREATE TABLE places (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, kind TEXT NOT NULL, name TEXT NOT NULL, address TEXT NOT NULL DEFAULT '', wants TEXT NOT NULL DEFAULT '', others INTEGER NOT NULL DEFAULT 0,
	sent INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE INDEX places_user ON places(user);
CREATE TABLE messages (id INTEGER PRIMARY KEY, place INTEGER NOT NULL REFERENCES places(id) ON DELETE CASCADE, mark TEXT NOT NULL DEFAULT '', body TEXT NOT NULL,
	tries INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL, sent INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
CREATE UNIQUE INDEX messages_mark ON messages(place, mark) WHERE mark <> '';
`, `
CREATE TABLE addresses (id INTEGER PRIMARY KEY AUTOINCREMENT, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL UNIQUE,
	cert_until INTEGER NOT NULL DEFAULT 0, cert_try INTEGER NOT NULL DEFAULT 0, cert_error TEXT NOT NULL DEFAULT '', signpost TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE INDEX addresses_user ON addresses(user);
CREATE TABLE resellers (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, may_add INTEGER NOT NULL DEFAULT 0, duty INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL DEFAULT '', logo TEXT NOT NULL DEFAULT '', stamp TEXT NOT NULL DEFAULT '');
CREATE TABLE google (address INTEGER PRIMARY KEY, client TEXT NOT NULL, secret TEXT NOT NULL, by_mail INTEGER NOT NULL DEFAULT 0);
CREATE TABLE google_people (user INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, sub TEXT NOT NULL UNIQUE, email TEXT NOT NULL, created INTEGER NOT NULL);
CREATE TABLE passkeys (id INTEGER PRIMARY KEY, user INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, host TEXT NOT NULL, credential TEXT NOT NULL UNIQUE, key TEXT NOT NULL,
	handle TEXT NOT NULL, count INTEGER NOT NULL, name TEXT NOT NULL, created INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0);
CREATE INDEX passkeys_user ON passkeys(user);
`, `
ALTER TABLE users ADD COLUMN boss INTEGER REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE users ADD COLUMN rights TEXT NOT NULL DEFAULT '{}';
CREATE INDEX users_boss ON users(boss);
ALTER TABLE tasks ADD COLUMN by INTEGER REFERENCES users(id) ON DELETE SET NULL;
`, `
ALTER TABLE users ADD COLUMN extra TEXT NOT NULL DEFAULT '{}';
`, `
ALTER TABLE resellers ADD COLUMN colour TEXT NOT NULL DEFAULT '';
`, `
ALTER TABLE users ADD COLUMN shell TEXT NOT NULL DEFAULT '';
`, `
ALTER TABLE zones ADD COLUMN soa TEXT NOT NULL DEFAULT '';
`, backupTables, moveTables, importTables, `
ALTER TABLE mail_domains ADD COLUMN created INTEGER NOT NULL DEFAULT 0;
ALTER TABLE mail_domains ADD COLUMN cert_until INTEGER NOT NULL DEFAULT 0;
ALTER TABLE mail_domains ADD COLUMN cert_try INTEGER NOT NULL DEFAULT 0;
ALTER TABLE mail_domains ADD COLUMN cert_error TEXT NOT NULL DEFAULT '';
ALTER TABLE mail_domains ADD COLUMN cert_names TEXT NOT NULL DEFAULT '';
ALTER TABLE mail_domains ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';
ALTER TABLE mailboxes ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';
CREATE TABLE mail_sessions (hash TEXT PRIMARY KEY, box INTEGER NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE, created INTEGER NOT NULL, seen INTEGER NOT NULL, ip TEXT NOT NULL);
`, appTables, orderTables, dataUsers, `
CREATE TABLE extensions (id INTEGER PRIMARY KEY, name TEXT NOT NULL, about TEXT NOT NULL DEFAULT '', url TEXT NOT NULL, who TEXT NOT NULL, off INTEGER NOT NULL DEFAULT 0, secret TEXT NOT NULL, created INTEGER NOT NULL);
`, `
ALTER TABLE extensions ADD COLUMN place TEXT NOT NULL DEFAULT 'tab';
`}

// Open opens the file, or the PostgreSQL database behind an address, and brings its schema up to date.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if IsPostgres(path) {
		return openPostgres(ctx, path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	var at int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&at); err != nil {
		return nil, err
	}
	if at > len(steps) {
		return nil, fmt.Errorf("%s was written by a newer version", path)
	}
	for ; at < len(steps); at++ {
		if err := Tx(ctx, db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, steps[at]); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", at+1))
			return err
		}); err != nil {
			return nil, fmt.Errorf("schema %d: %w", at+1, err)
		}
	}
	return db, nil
}

// Tx runs f in one transaction.
func Tx(ctx context.Context, db *sql.DB, f func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Query collects the rows of a question.
func Query[T any](ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, scan func(func(...any) error) (T, error), q string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Check looks whether the database is whole. It returns what is wrong, at most a few lines. PostgreSQL has no such
// question for a program without its highest rights, so there every row is read once: what is damaged gives an error.
func Check(ctx context.Context, db *sql.DB) ([]string, error) {
	if _, ok := db.Driver().(pgDriver); ok {
		var bad []string
		for _, t := range tables {
			var n int64
			if err := db.QueryRowContext(ctx, `SELECT count(x::text) FROM `+t+` x`).Scan(&n); err != nil && len(bad) < 8 {
				bad = append(bad, t+": "+err.Error())
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return bad, nil
	}
	lines, err := Query(ctx, db, func(scan func(...any) error) (s string, err error) { return s, scan(&s) }, `PRAGMA integrity_check(8)`)
	if len(lines) == 1 && lines[0] == "ok" {
		lines = nil
	}
	return lines, err
}

// OnlyIndexes tells whether all the damage is in indexes, which can be built anew from the entries.
func OnlyIndexes(lines []string) bool {
	for _, l := range lines {
		if !strings.Contains(l, "missing from index") && !strings.Contains(l, "wrong # of entries in index") && !strings.Contains(l, "non-unique entry in index") {
			return false
		}
	}
	return len(lines) > 0
}

func Reindex(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `REINDEX`)
	return err
}
