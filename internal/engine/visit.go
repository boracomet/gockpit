package engine

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"strconv"

	"github.com/boracomet/gockpit/internal/brand"
)

// client runs the program of a database for SQL that somebody else wrote. env is one variable, "" for none. Such SQL can make it start programs, so it runs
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
		"InaccessiblePaths=-" + brand.Etc + " -" + brand.Backups + " -/var/lib/mysql -/var/lib/postgresql"}, lockedDown...) {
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
