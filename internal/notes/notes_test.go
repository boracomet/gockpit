package notes

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cube is the part of Roundcube's tables that matters here.
const cube = `
CREATE TABLE users (user_id integer NOT NULL PRIMARY KEY, username varchar(128) NOT NULL default '', mail_host varchar(128) NOT NULL default '', created datetime NOT NULL default '0000-00-00 00:00:00', last_login datetime, language varchar(16), preferences text);
CREATE UNIQUE INDEX ix_users_username ON users(username, mail_host);
CREATE TABLE contacts (contact_id integer NOT NULL PRIMARY KEY, user_id integer NOT NULL REFERENCES users (user_id) ON DELETE CASCADE, changed datetime NOT NULL default '0000-00-00 00:00:00', del tinyint NOT NULL default '0', name varchar(128) NOT NULL default '', email text NOT NULL default '');
CREATE TABLE contactgroups (contactgroup_id integer NOT NULL PRIMARY KEY, user_id integer NOT NULL, name varchar(128) NOT NULL default '');
CREATE TABLE contactgroupmembers (contactgroup_id integer NOT NULL, contact_id integer NOT NULL, created datetime NOT NULL default '0000-00-00 00:00:00', PRIMARY KEY (contactgroup_id, contact_id));
CREATE TABLE identities (identity_id integer NOT NULL PRIMARY KEY, user_id integer NOT NULL, email varchar(128) NOT NULL default '', "reply-to" varchar(128) NOT NULL default '', signature text NOT NULL default '');
CREATE TABLE cache (user_id integer NOT NULL, cache_key varchar(128) NOT NULL, data text NOT NULL);
CREATE TABLE dictionary (user_id integer, language varchar(16) NOT NULL, data text NOT NULL);
`

const dav = `CREATE TABLE cards (id integer primary key asc NOT NULL, carddata blob, uri text NOT NULL); CREATE UNIQUE INDEX cards_uri ON cards (uri); PRAGMA user_version = 1;`

func do(t *testing.T, path, q string) {
	t.Helper()
	db, err := open(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

func ask(t *testing.T, path, q string) string {
	t.Helper()
	db, err := open(path, "ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var s sql.NullString
	if err := db.QueryRow(q).Scan(&s); err != nil {
		t.Fatal(q, err)
	}
	return s.String
}

func home(t *testing.T) Home {
	t.Helper()
	d := t.TempDir()
	h := Home{Dav: d + "/dav", Cube: d + "/webmail.db", Temp: d + "/temp"}
	for _, x := range []string{h.Dav, h.Temp, h.Dav + "/a.example"} {
		if err := os.MkdirAll(x, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	do(t, h.Cube, cube)
	return h
}

func TestNotes(t *testing.T) {
	from, to := home(t), home(t)
	do(t, from.Dav+"/a.example/ada.db", dav+`INSERT INTO cards (carddata, uri) VALUES ('BEGIN:VCARD', '1.vcf');`)
	do(t, from.Cube, `
		INSERT INTO users (user_id, username, mail_host, language, preferences) VALUES (1, 'bob@a.example', 'localhost', 'en_US', ''), (2, 'ada@a.example', 'localhost', 'tr_TR', 'a:1:{s:4:"skin";s:7:"elastic";}');
		INSERT INTO contacts (contact_id, user_id, changed, name) VALUES (4, 1, '2026-01-02 03:04:05', 'of bob'), (7, 2, '2026-01-02 03:04:05', 'Grace'), (9, 2, '2026-01-02 03:04:05', 'Alan');
		INSERT INTO contactgroups VALUES (3, 2, 'friends');
		INSERT INTO contactgroupmembers VALUES (3, 9, '2026-01-02 03:04:05');
		INSERT INTO identities VALUES (5, 2, 'ada@a.example', 'post@a.example', 'Best, Ada');
		INSERT INTO cache VALUES (2, 'k', 'v');`)
	var b bytes.Buffer
	if err := from.Save(t.Context(), []string{"ada@a.example", "nobody@a.example"}, &b); err != nil {
		t.Fatal(err)
	}
	// Over there the numbers are taken, and the mailbox has something already. A change that broke off lies beside it.
	do(t, to.Dav+"/a.example/ada.db", dav+`INSERT INTO cards (carddata, uri) VALUES ('old', 'old.vcf');`)
	if err := os.WriteFile(to.Dav+"/a.example/ada.db-journal", []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	do(t, to.Cube, `
		INSERT INTO users (user_id, username, mail_host) VALUES (2, 'eve@b.example', 'localhost'), (8, 'ada@a.example', 'localhost');
		INSERT INTO contacts (contact_id, user_id, name) VALUES (7, 2, 'of eve'), (12, 8, 'older');
		INSERT INTO contactgroups VALUES (3, 2, 'of eve'), (4, 8, 'older');
		INSERT INTO contactgroupmembers VALUES (3, 7, ''), (4, 12, '');`)
	raw := b.Bytes()
	for range 2 { // the second time changes nothing
		bad, err := to.Load(t.Context(), bytes.NewReader(raw))
		if err != nil || len(bad) != 0 {
			t.Fatal(bad, err)
		}
	}
	for q, want := range map[string]string{
		`SELECT group_concat(name) FROM (SELECT name FROM contacts WHERE user_id = 8 ORDER BY name)`: "Alan,Grace",
		`SELECT name FROM contacts WHERE user_id = 2`:                                                "of eve",
		`SELECT group_concat(c.name) FROM contactgroupmembers m JOIN contacts c ON c.contact_id = m.contact_id JOIN contactgroups g ON g.contactgroup_id = m.contactgroup_id WHERE g.name = 'friends'`: "Alan",
		`SELECT count(*) FROM contactgroupmembers`:                                           "2",
		`SELECT signature || "reply-to" FROM identities WHERE user_id = 8`:                   "Best, Adapost@a.example",
		`SELECT language || preferences FROM users WHERE user_id = 8`:                        `tr_TRa:1:{s:4:"skin";s:7:"elastic";}`,
		`SELECT CAST(changed AS TEXT) || '' FROM contacts WHERE user_id = 8 AND name='Alan'`: "2026-01-02 03:04:05",
	} {
		if is := ask(t, to.Cube, q); is != want {
			t.Errorf("%s: %q, not %q", q, is, want)
		}
	}
	if is := ask(t, to.Dav+"/a.example/ada.db", `SELECT group_concat(CAST(carddata AS TEXT)) FROM cards`); is != "BEGIN:VCARD" {
		t.Error("cards:", is)
	}
	if left, _ := filepath.Glob(to.Temp + "/*"); len(left) > 0 {
		t.Error("left behind:", left)
	}
	if err := to.Forget(t.Context(), "a.example"); err != nil {
		t.Fatal(err)
	}
	if is := ask(t, to.Cube, `SELECT group_concat(username) FROM users`) + ask(t, to.Cube, `SELECT count(*) FROM contacts`) + ask(t, to.Cube, `SELECT count(*) FROM contactgroupmembers`); is != "eve@b.example11" {
		t.Error("after forgetting:", is)
	}
}

func TestNotesHostile(t *testing.T) {
	from, to := home(t), home(t)
	at := from.Dav + "/a.example/ada.db"
	do(t, at, dav+`CREATE TRIGGER x AFTER INSERT ON cards BEGIN DELETE FROM cards; END;`)
	if err := os.WriteFile(from.Dav+"/a.example/bob.db", []byte(strings.Repeat("no database ", 500)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(at, from.Dav+"/a.example/eve.db"); err != nil {
		t.Fatal(err)
	}
	do(t, from.Cube, `INSERT INTO users (username, mail_host, preferences) VALUES ('kim@a.example', 'localhost', 'O:8:"stdClass":0:{}')`)
	var b bytes.Buffer
	if err := from.Save(t.Context(), []string{"ada@a.example", "bob@a.example", "eve@a.example", "kim@a.example"}, &b); err != nil {
		t.Fatal(err)
	}
	raw, n := b.Bytes(), 0
	bad, err := Each(bytes.NewReader(raw), func(a, name string, _ int64, _ io.Reader) error { n++; return nil })
	if err != nil || len(bad) != 3 || n != 1 {
		t.Error(bad, n, err)
	}
	if bad, err := to.Load(t.Context(), bytes.NewReader(raw)); err != nil || len(bad) != 0 {
		t.Error(bad, err)
	}
	if is := ask(t, to.Cube, `SELECT preferences FROM users WHERE username = 'kim@a.example'`); is != "" {
		t.Error("an object came in:", is)
	}
	for _, a := range []string{"../x@a.example", "a@../b", "Ada@a.example", ""} {
		if err := from.Save(t.Context(), []string{a}, &b); err == nil {
			t.Error("taken:", a)
		}
	}
}

// Webmail could not be downloaded: its file is there and empty, or not at all.
func TestNotesWithoutWebmail(t *testing.T) {
	from, to := home(t), home(t)
	do(t, from.Cube, `INSERT INTO users (username, mail_host) VALUES ('ada@a.example', 'localhost')`)
	do(t, from.Dav+"/a.example/ada.db", dav)
	var b, none bytes.Buffer
	if err := from.Save(t.Context(), []string{"ada@a.example"}, &b); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := os.Remove(to.Cube); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := os.WriteFile(to.Cube, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := errors.Join(to.Forget(t.Context(), "a.example"), to.Save(t.Context(), []string{"ada@a.example"}, &none)); err != nil {
			t.Error(err)
		}
		if bad, err := to.Load(t.Context(), bytes.NewReader(b.Bytes())); err != nil || len(bad) != 1 {
			t.Error(bad, err)
		}
		if _, err := os.Stat(to.Dav + "/a.example/ada.db"); err != nil {
			t.Error("the calendar did not come:", err)
		}
	}
}

func TestPlainPHP(t *testing.T) {
	for s, want := range map[string]bool{
		"": true, "N;": true, `a:2:{s:1:"a";b:1;i:0;a:1:{i:0;d:0.5;}}`: true, `s:9:"a;O:1:"b"";`: true, `s:2:"ş";`: true,
		`O:1:"a":0:{}`: false, `a:1:{i:0;O:1:"a":0:{}}`: false, `C:1:"a":0:{}`: false, `s:3:"a";`: false, `a:1:{i:0;}`: false, `a:0:{}x`: false, `R:1;`: false, `a:-1:{}`: false,
	} {
		if is := plainPHP(s); is != want {
			t.Errorf("%s: %v", s, is)
		}
	}
}
