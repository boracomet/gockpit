package engine

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// MariaDB writes into every view, trigger and routine who made it, and none of them works any more when that user is
// gone. So whoever plays SQL into a database comes in as the user the database has anyway, with a second password that
// is good for this one visit. The own password goes on working.

var visits = struct {
	sync.Mutex
	open map[string][]string // by user: the hashes of the passwords of those who are here
}{open: map[string][]string{}}

var reNativeHash = regexp.MustCompile(`'(\*[0-9A-F]{40})'`)

// ownUser finds the user of a MariaDB database, d.User when that is one of several.
func ownUser(ctx context.Context, d Database) string {
	var b bytes.Buffer
	if err := mariadb(ctx, "SELECT User FROM mysql.db WHERE Db = "+literal(pattern(d.Name))+" AND Host = 'localhost' ORDER BY User <> "+literal(d.User)+", User;", &b); err != nil {
		return ""
	}
	for l := range strings.Lines(b.String()) {
		if n := strings.TrimSpace(l); core.DBName("user", n) == nil && strings.HasPrefix(n, d.Account+"_") {
			return n
		}
	}
	return ""
}

// visitAs lets a password in beside the one a user has.
func visitAs(ctx context.Context, user, pw string) (done func(), err error) {
	h := nativeHash(pw)
	change := func(ctx context.Context, open []string) error {
		var b bytes.Buffer
		if err := mariadb(ctx, "SHOW CREATE USER '"+user+"'@'localhost';", &b); err != nil {
			return err
		}
		own := reNativeHash.FindStringSubmatch(b.String())
		if own == nil {
			return core.ErrNotFound
		}
		q := "ALTER USER '" + user + "'@'localhost' IDENTIFIED VIA mysql_native_password USING '" + own[1] + "'"
		for _, x := range open {
			q += " OR mysql_native_password USING '" + x + "'"
		}
		if err := mariadb(ctx, q+";", nil); err != nil {
			return err
		}
		if visits.open[user] = open; len(open) == 0 {
			delete(visits.open, user)
		}
		return nil
	}
	visits.Lock()
	defer visits.Unlock()
	if err := change(ctx, append(slices.Clone(visits.open[user]), h)); err != nil {
		return nil, err
	}
	return func() {
		visits.Lock()
		defer visits.Unlock()
		_ = change(context.WithoutCancel(ctx), slices.DeleteFunc(slices.Clone(visits.open[user]), func(x string) bool { return x == h }))
	}, nil
}

// client runs the program of a database for SQL that somebody else wrote. Such SQL can make it start programs, so it runs
// where the programs of the customer run: with their rights and limits, and without a view of anybody else.
func client(ctx context.Context, account, env string, in io.Reader, out io.Writer, args ...string) error {
	uid, gid, err := idsOf(account)
	if err != nil {
		return err
	}
	dir, done, err := workplace()
	if err != nil {
		return err
	}
	defer done()
	// Everybody can ask systemd for the variables of a unit, but not read this file.
	if err := os.WriteFile(dir+"/env", []byte(env+"\nHOME=/nonexistent\nLC_ALL=C.UTF-8\n"), 0o600); err != nil {
		return err
	}
	run := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--uid=" + strconv.Itoa(uid), "--gid=" + strconv.Itoa(gid), "--slice=" + slice(account), "--working-directory=/"}
	for _, x := range append([]string{"EnvironmentFile=" + dir + "/env", "ProtectHome=yes", "ProtectSystem=strict", "ProtectProc=invisible", "CapabilityBoundingSet=", "RuntimeMaxSec=86400",
		"InaccessiblePaths=-" + brand.Etc + "/state -" + brand.Etc + "/certs -" + brand.Backups + " -/var/lib/mysql -/var/lib/postgresql"}, lockedDown...) {
		run = append(run, "-p", x)
	}
	return cmd{name: "systemd-run", args: append(run, args...), in: in, out: out}.run(ctx)
}

// older takes a setting out of the beginning of a dump that PostgreSQL 17 writes and older ones do not know. Debian 13
// has the newer one and Debian 12 the older one.
func older(r io.Reader) io.Reader {
	b := bufio.NewReaderSize(r, 4<<10)
	head, _ := b.Peek(4 << 10)
	at := 0
	for line := range bytes.Lines(head) {
		if bytes.HasPrefix(line, []byte("CREATE ")) || bytes.HasPrefix(line, []byte("COPY ")) || bytes.HasPrefix(line, []byte("INSERT ")) {
			break // from here on it may be data
		}
		if string(line) == "SET transaction_timeout = 0;\n" {
			start := bytes.Clone(head[:at])
			_, _ = b.Discard(at + len(line))
			return io.MultiReader(bytes.NewReader(start), b)
		}
		at += len(line)
	}
	return b
}
