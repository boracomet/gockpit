// Package notes carries what a mailbox keeps beside its letters: calendars and contacts, and what mail in the browser knows
// about it. It runs as the user those files belong to, so a file somebody has prepared can reach nothing else.
package notes

import (
	"archive/tar"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "modernc.org/sqlite" // the driver

	"github.com/boracomet/gockpit/internal/core"
)

// Home says where these files lie.
type Home struct {
	Dav  string // a file for each mailbox: DOMAIN/NAME.db
	Cube string // the database of mail in the browser, one for everybody
	Temp string
}

// The names in an archive: ADDRESS/dav.db and so on. bad holds what could not be read.
const (
	davFile  = "dav.db"
	cubeFile = "webmail.db"
	badFile  = "bad.json"
	most     = 256 << 20 // for one file
)

// parts takes an address apart. Its parts become names of files.
func parts(address string) (domain, local string, err error) {
	a, err := core.Email("address", address)
	if err != nil || a != address {
		return "", "", core.ErrNotFound
	}
	local, domain, _ = strings.Cut(a, "@")
	return domain, local, core.MailLocal(local)
}

func uri(path string, q url.Values) string {
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: q.Encode()}
	return u.String()
}

// open opens a database for one connection, which believes nothing the file says about itself.
func open(path, mode string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", uri(path, url.Values{"mode": {mode}, "_pragma": {"busy_timeout(20000)", "trusted_schema(0)", "cell_size_check(1)"}}))
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

func regular(path string) (bool, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err == nil && !st.Mode().IsRegular() {
		err = fmt.Errorf("%s is no file", filepath.Base(path))
	}
	return err == nil, err
}

// Save writes an archive with what is there of some mailboxes. One that cannot be read does not stop the others.
func (h Home) Save(ctx context.Context, boxes []string, w io.Writer) error {
	dir, err := os.MkdirTemp(h.Temp, "notes-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	t := tar.NewWriter(w)
	bad := map[string]string{}
	for _, a := range boxes {
		domain, local, err := parts(a)
		if err != nil {
			return err
		}
		for _, f := range []struct {
			name string
			make func(to string) (bool, error)
		}{
			{davFile, func(to string) (bool, error) { return copyDav(ctx, filepath.Join(h.Dav, domain, local+".db"), to) }},
			{cubeFile, func(to string) (bool, error) { return h.takeOut(ctx, a, to) }},
		} {
			to := filepath.Join(dir, f.name)
			there, err := f.make(to)
			if err == nil && there {
				err = check(ctx, to, f.name)
			}
			if err != nil {
				bad[a] = err.Error()
			} else if there {
				if err := add(t, a+"/"+f.name, to); err != nil {
					return err
				}
			}
			if err := os.RemoveAll(to); err != nil {
				return err
			}
		}
	}
	if len(bad) > 0 {
		raw, err := json.Marshal(bad)
		if err != nil {
			return err
		}
		if err := t.WriteHeader(&tar.Header{Name: badFile, Mode: 0o600, Size: int64(len(raw))}); err != nil {
			return err
		}
		if _, err := t.Write(raw); err != nil {
			return err
		}
	}
	return t.Close()
}

func add(t *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size()}); err != nil {
		return err
	}
	_, err = io.CopyN(t, f, st.Size())
	return err
}

// Each goes through an archive and refuses everything Save does not write.
func Each(r io.Reader, f func(address, name string, size int64, r io.Reader) error) (bad map[string]string, err error) {
	for t := tar.NewReader(r); ; {
		h, err := t.Next()
		if err == io.EOF {
			return bad, nil
		}
		if err != nil {
			return bad, err
		}
		if h.Typeflag != tar.TypeReg || h.Size > most {
			return bad, core.ErrDenied
		}
		if h.Name == badFile {
			raw, err := io.ReadAll(io.LimitReader(t, 1<<20))
			if err != nil {
				return bad, err
			}
			if err := json.Unmarshal(raw, &bad); err != nil {
				return bad, err
			}
			continue
		}
		address, name, _ := strings.Cut(h.Name, "/")
		if _, _, err := parts(address); err != nil || !Known(name) {
			return bad, core.ErrDenied
		}
		if err := f(address, name, h.Size, t); err != nil {
			return bad, err
		}
	}
}

// Known tells whether this is a name of a file about a mailbox.
func Known(name string) bool { return name == davFile || name == cubeFile }

// Load puts back what is in an archive. What was there of these mailboxes before is gone then.
func (h Home) Load(ctx context.Context, r io.Reader) (bad map[string]string, err error) {
	dir, err := os.MkdirTemp(h.Temp, "notes-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	failed := map[string]string{}
	_, err = Each(r, func(address, name string, _ int64, r io.Reader) error {
		at := filepath.Join(dir, name)
		f, err := os.OpenFile(at, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		if err = check(ctx, at, name); err == nil {
			if name == davFile {
				err = h.putDav(ctx, address, at)
			} else {
				err = h.putIn(ctx, address, at)
			}
		}
		if err != nil {
			failed[address] = err.Error()
		}
		return os.RemoveAll(at)
	})
	return failed, err
}

// check looks at a file before anybody works with it: only tables and their indexes, nothing that does something by itself.
func check(ctx context.Context, path, name string) error {
	if st, err := os.Lstat(path); err != nil || st.Size() > most {
		return errors.Join(err, core.Conflict(core.T("This is too much.", "Bu çok fazla.")))
	}
	db, err := open(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var odd, version int
	var ok string
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type NOT IN ('table', 'index') OR sql LIKE 'create virtual%'`).Scan(&odd); err != nil {
		return err
	}
	if odd > 0 {
		return errors.New("there is more than tables in it")
	}
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&ok); err != nil {
		return err
	}
	if ok != "ok" {
		return errors.New("the file is damaged: " + ok)
	}
	if name == davFile {
		if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
			return err
		}
		if version < 1 {
			return errors.New("these are no calendars")
		}
	}
	return nil
}

// Calendars and contacts

// copyDav makes a whole copy while others may be writing.
func copyDav(ctx context.Context, from, to string) (bool, error) {
	if there, err := regular(from); !there {
		return false, err
	}
	db, err := open(from, "rw") // reading a file that broke off in a change means finishing it first
	if err != nil {
		return false, err
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version < 1 {
		return false, err // nobody has used it yet
	}
	_, err = db.ExecContext(ctx, `VACUUM INTO ?`, to)
	return err == nil, err
}

func (h Home) putDav(ctx context.Context, address, from string) error {
	domain, local, err := parts(address)
	if err != nil {
		return err
	}
	dir := filepath.Join(h.Dav, domain)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	at := filepath.Join(dir, local+".db")
	there, err := regular(at)
	if err != nil {
		return err
	}
	if there {
		// Whoever is writing comes to an end first. What a change that broke off left behind belongs to the old file.
		if db, err := open(at, "rw"); err == nil {
			defer db.Close()
			if _, err := db.ExecContext(ctx, `BEGIN EXCLUSIVE`); err != nil && strings.Contains(err.Error(), "locked") {
				return err
			}
		}
	}
	if err := os.Remove(at + "-journal"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(from, at)
}

// Mail in the browser

// tables are those of Roundcube that hold something of a person, with the name of their number. What it only keeps to be
// faster is not among them, and neither is who is signed in.
var tables = []struct{ name, id string }{
	{"contacts", "contact_id"}, {"contactgroups", "contactgroup_id"}, {"identities", "identity_id"}, {"responses", "response_id"},
	{"collected_addresses", "address_id"}, {"searches", "search_id"}, {"dictionary", ""}, {"filestore", "file_id"},
}

const members = "contactgroupmembers"

// columns returns those a table has. Without the table there are none.
func columns(ctx context.Context, c *sql.Conn, schema, table string) (out []string, err error) {
	rows, err := c.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?)`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// with opens the database of webmail together with the file of one mailbox.
func (h Home) with(ctx context.Context, file, mode, begin string, f func(c *sql.Conn) error) error {
	db, err := open(h.Cube, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if file != "" {
		if _, err := c.ExecContext(ctx, `ATTACH ? AS box`, uri(file, url.Values{"mode": {mode}})); err != nil {
			return err
		}
	}
	if _, err := c.ExecContext(ctx, `PRAGMA temp_store = MEMORY`); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, begin); err != nil {
		return err
	}
	if err := f(c); err != nil {
		_, _ = c.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		return err
	}
	_, err = c.ExecContext(ctx, `COMMIT`)
	return err
}

// cube tells whether webmail has been set up here. Its file is there before its tables are.
func (h Home) cube(ctx context.Context) (bool, error) {
	if ok, err := regular(h.Cube); !ok {
		return false, err
	}
	db, err := open(h.Cube, "rw")
	if err != nil {
		return false, err
	}
	defer db.Close()
	n := 0
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN ('users', 'contacts', '`+members+`')`).Scan(&n)
	return n == 3, err
}

const person = `SELECT user_id FROM main.users WHERE username = ? AND mail_host = 'localhost'`

// takeOut writes the rows of a mailbox into a file of their own.
func (h Home) takeOut(ctx context.Context, address, to string) (there bool, err error) {
	if ok, err := h.cube(ctx); !ok {
		return false, err
	}
	err = h.with(ctx, to, "rwc", `BEGIN`, func(c *sql.Conn) error {
		var id int64
		if err := c.QueryRowContext(ctx, person, address).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil // its owner never came
			}
			return err
		}
		there = true
		mine := fmt.Sprintf(" WHERE user_id = %d", id)
		if _, err := c.ExecContext(ctx, `CREATE TABLE box.users AS SELECT * FROM main.users`+mine); err != nil {
			return err
		}
		for _, t := range tables {
			if have, err := columns(ctx, c, "main", t.name); err != nil || len(have) == 0 {
				if err != nil {
					return err
				}
				continue
			}
			if _, err := c.ExecContext(ctx, `CREATE TABLE box.`+t.name+` AS SELECT * FROM main.`+t.name+mine); err != nil {
				return err
			}
		}
		_, err := c.ExecContext(ctx, `CREATE TABLE box.`+members+` AS SELECT * FROM main.`+members+` WHERE contactgroup_id IN (SELECT contactgroup_id FROM main.contactgroups`+mine+`)`)
		return err
	})
	return there, err
}

// putIn replaces the rows of a mailbox by those of a file. Their numbers are new ones, for the old may be in use.
func (h Home) putIn(ctx context.Context, address, from string) error {
	if ok, err := h.cube(ctx); !ok {
		return errors.Join(err, core.Conflict(core.T("Mail in the browser is not installed on this server.", "Bu sunucuda tarayıcıdan e-posta kurulu değil.")))
	}
	return h.with(ctx, from, "ro", `BEGIN IMMEDIATE`, func(c *sql.Conn) error {
		do := func(q string, args ...any) error {
			_, err := c.ExecContext(ctx, q, args...)
			return err
		}
		both := func(table string, not ...string) (string, error) {
			here, err := columns(ctx, c, "main", table)
			if err != nil {
				return "", err
			}
			there, err := columns(ctx, c, "box", table)
			var out []string
			for _, n := range here {
				if slices.Contains(there, n) && !slices.Contains(not, n) {
					out = append(out, `"`+strings.ReplaceAll(n, `"`, `""`)+`"`)
				}
			}
			return strings.Join(out, ", "), err
		}
		var id int64
		err := c.QueryRowContext(ctx, person, address).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = c.QueryRowContext(ctx, `INSERT INTO main.users (username, mail_host, created) VALUES (?, 'localhost', datetime('now')) RETURNING user_id`, address).Scan(&id)
		}
		if err != nil {
			return err
		}
		var lang, prefs sql.NullString
		if err := c.QueryRowContext(ctx, `SELECT CAST(language AS TEXT), CAST(preferences AS TEXT) FROM box.users`).Scan(&lang, &prefs); err != nil {
			return err
		}
		if len(lang.String) > 16 {
			lang = sql.NullString{}
		}
		if !plainPHP(prefs.String) {
			prefs = sql.NullString{}
		}
		if err := do(`UPDATE main.users SET language = ?, preferences = ? WHERE user_id = ?`, lang, prefs, id); err != nil {
			return err
		}
		if err := do(`DELETE FROM main.`+members+` WHERE contactgroup_id IN (SELECT contactgroup_id FROM main.contactgroups WHERE user_id = ?)`, id); err != nil {
			return err
		}
		for _, t := range tables {
			cols, err := both(t.name, "user_id", t.id)
			if err != nil {
				return err
			}
			if cols == "" {
				continue // this version of webmail or the one before does not know it
			}
			if err := do(`DELETE FROM main.`+t.name+` WHERE user_id = ?`, id); err != nil {
				return err
			}
			if t.id == "" {
				if err := do(`INSERT INTO main.`+t.name+` (user_id, `+cols+`) SELECT ?, `+cols+` FROM box.`+t.name, id); err != nil {
					return err
				}
				continue
			}
			if err := do(`CREATE TEMP TABLE new_` + t.name + ` AS SELECT ` + t.id + ` AS old, (SELECT coalesce(max(` + t.id + `), 0) FROM main.` + t.name + `) + row_number() OVER (ORDER BY ` + t.id + `) AS new FROM box.` + t.name); err != nil {
				return err
			}
			if err := do(`INSERT INTO main.`+t.name+` (`+t.id+`, user_id, `+cols+`) SELECT n.new, ?, `+cols+` FROM box.`+t.name+` b JOIN temp.new_`+t.name+` n ON n.old = b.`+t.id, id); err != nil {
				return err
			}
		}
		if cols, err := both(members); err != nil || cols == "" {
			return err
		}
		return do(`INSERT INTO main.` + members + ` (contactgroup_id, contact_id, created) SELECT g.new, c.new, m.created FROM box.` + members + ` m JOIN temp.new_contactgroups g ON g.old = m.contactgroup_id JOIN temp.new_contacts c ON c.old = m.contact_id`)
	})
}

// Forget deletes what webmail knows about all mailboxes of a domain.
func (h Home) Forget(ctx context.Context, domain string) error {
	if d, err := core.Domain("domain", domain); err != nil || d != domain {
		return core.ErrNotFound
	}
	if ok, err := h.cube(ctx); !ok {
		return err
	}
	return h.with(ctx, "", "", `BEGIN IMMEDIATE`, func(c *sql.Conn) error {
		end := "@" + domain
		mine := fmt.Sprintf(`(SELECT user_id FROM main.users WHERE substr(username, -%d) = ?)`, len(end))
		if _, err := c.ExecContext(ctx, `DELETE FROM main.`+members+` WHERE contactgroup_id IN (SELECT contactgroup_id FROM main.contactgroups WHERE user_id IN `+mine+`)`, end); err != nil {
			return err
		}
		for _, t := range []string{"contacts", "contactgroups", "identities", "responses", "collected_addresses", "searches", "dictionary", "filestore", "cache", "cache_index", "cache_thread", "cache_messages", "users"} {
			have, err := columns(ctx, c, "main", t)
			if err != nil {
				return err
			}
			if len(have) == 0 {
				continue
			}
			if _, err := c.ExecContext(ctx, `DELETE FROM main.`+t+` WHERE user_id IN `+mine, end); err != nil {
				return err
			}
		}
		return nil
	})
}
