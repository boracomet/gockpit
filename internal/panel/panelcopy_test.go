package panel

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// The passwords and keys of everybody are in a copy of the panel. A program with an app password of an administrator gets
// neither the copy nor its password, and cannot lead it to a place of its own.
func TestPrograms(t *testing.T) {
	p, boss, _, c, _ := open(t)
	ctx := t.Context()
	if err := p.SetSetting(ctx, "backup:panel", p.Box.Seal("backup:panel", "a word")); err != nil {
		t.Fatal(err)
	}
	program := *boss
	program.Via = "WHMCS"
	mine := Depot{Name: "Mine", Kind: "s3", Place: engine.Place{Endpoint: "https://evil.example", Bucket: "b", User: "u", Password: "p"}}
	refused := map[string]error{}
	_, refused["a new password"] = p.NewPanelPassword(ctx, &program)
	_, refused["a copy now"] = p.CopyPanel(ctx, &program)
	_, refused["the file"] = p.PanelFile(ctx, &program)
	_, _, refused["a place"] = p.SaveDepot(ctx, &program, mine)
	mine.ID = 1
	_, _, refused["another place"] = p.SaveDepot(ctx, &program, mine)
	for what, err := range refused {
		if core.AsError(err).Code != "by_hand" {
			t.Errorf("a program gets %s: %v", what, err)
		}
	}
	if p.panelPassword(ctx) != "a word" {
		t.Error("it was refused and the password is another one")
	}
	for _, u := range []*User{c, boss} {
		f, err := p.PanelFile(ctx, u)
		if (err == nil) != (u == boss) {
			t.Fatalf("%s: %v", u.Role, err)
		}
		if err == nil {
			_ = f.Close()
		}
	}
}

// Whoever was signed out or lost an app password after the copy was made does not get in with the copy. Second steps stay.
func TestCopyLetsNobodyIn(t *testing.T) {
	p, _, _, _, _ := open(t)
	ctx := t.Context()
	for _, q := range []string{`UPDATE users SET totp = 'x', totp_on = 1 WHERE id = 1`,
		`INSERT INTO sessions (hash, user, created, seen, ip, agent) VALUES ('h', 1, 1, 1, '', '')`, `INSERT INTO resets (hash, user, until) VALUES ('h', 1, 9999999999)`,
		`INSERT INTO tokens (user, name, hash, readonly, created) VALUES (1, 'old', 'h', 0, 1)`,
		`INSERT INTO passkeys (user, host, credential, key, handle, count, name, created) VALUES (3, 'panel.example.com', 'c', 'k', 'h', 0, 'Phone', 1)`,
		`INSERT INTO google_people (user, sub, email, created) VALUES (3, 's', 'c@x.example', 1)`,
		`INSERT INTO addresses (user, name, cert_until, cert_try, signpost, created) VALUES (2, 'panel.r.example', 9999999999, 9, 'u0', 1)`,
		`INSERT INTO settings (key, value) VALUES ('vpn', '{"door":"all"}')`} {
		if _, err := p.DB.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := p.SetSetting(ctx, "backup:panel", p.Box.Seal("backup:panel", "a word")); err != nil {
		t.Fatal(err)
	}
	p.recallVPN(ctx)
	var file bytes.Buffer
	if err := p.writePanel(ctx, &file); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPanel(ctx, bytes.NewReader(file.Bytes()), "another word", t.TempDir()); err == nil {
		t.Error("it opens with a wrong password")
	}
	dir := t.TempDir()
	if info, err := ReadPanel(ctx, &file, "a word", dir); err != nil || info.Door != "all" {
		t.Fatalf("nobody would say that the VPN is missing: %+v %v", info, err)
	}
	if left, _ := filepath.Glob(dir + "/*-wal"); len(left) > 0 {
		t.Errorf("not closed: %v", left)
	}
	db, err := store.Open(ctx, filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for q, want := range map[string]int{`sessions`: 0, `resets`: 0, `tokens`: 0, `settings WHERE key = 'vpn'`: 0, `addresses WHERE cert_until + cert_try > 0`: 0,
		`addresses`: 1, `passkeys`: 1, `google_people`: 1, `users WHERE totp_on = 1`: 1, `users`: 4} {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+q).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d instead of %d %v", q, n, want, err)
		}
	}
}

// A passkey does not come back with an account, and then the password alone must not open what needed a passkey before.
func TestPasskeyAndBackup(t *testing.T) {
	p, boss, _, c, _ := open(t)
	ctx := t.Context()
	hash, err := p.hasher.Hash(ctx, "Uzun-Bir-Parola-77")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"role":"customer","password":"` + hash + `","passkey":true}`)
	a := &core.Parcel{Account: c.Account, Owner: core.ParcelOwner{Email: c.Email, Locale: "en", Private: p.Box.Seal("parcel", string(raw))}}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO vaults (id, parent, account, server, email, secret, gone) VALUES (9, 1, ?, 1, 'c@x.example', 's', 1)`, c.Account); err != nil {
		t.Fatal(err)
	}
	said := ""
	n, err := p.reviveUser(ctx, boss, &Vault{ID: 9, Parent: 1, Account: c.Account, Server: 1}, a, func(l string) { said += l + "\n" })
	if err != nil {
		t.Fatal(err)
	}
	if n.password == hash || n.password == "" || !strings.Contains(said, "link for a new password") {
		t.Errorf("the old password still opens the account, or nobody was told: %q", said)
	}
	// An administrator is brought back by a person, not by a program.
	program := *boss
	program.Via = "WHMCS"
	a.Owner.Private, a.Owner.Email = p.Box.Seal("parcel", `{"role":"admin","password":"`+hash+`"}`), "eski@x.example"
	if _, err := p.reviveUser(ctx, &program, &Vault{ID: 9, Parent: 1, Account: "eski", Server: 1}, a, func(string) {}); core.AsError(err).Code != "by_hand" {
		t.Errorf("a program makes an administrator: %v", err)
	}
}

func TestFar(t *testing.T) {
	p, _, r, _, _ := open(t)
	ctx := t.Context()
	put := func(owner any, kind string, off int) {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO depots (owner, name, kind, off, created) VALUES (?, 'x', ?, ?, 1)`, owner, kind, off); err != nil {
			t.Fatal(err)
		}
	}
	put(r.ID, "s3", 0) // of a reseller
	put(nil, "s3", 1)  // switched off
	put(nil, "local", 0)
	if p.far(ctx) {
		t.Error("nothing of the administrators leaves this server")
	}
	put(nil, "sftp", 0)
	if !p.far(ctx) {
		t.Error("there is a place elsewhere")
	}
}
