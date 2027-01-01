package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// The panel's own database: one file, or PostgreSQL. Root starts and stops the panel here, but everything that touches
// its folder or its database runs as the user of the panel. That user is the one the internet talks to, so root does not
// follow what it finds there.

const localPostgres = "postgres:///" + brand.Bin + "?host=/var/run/postgresql"

// step runs one of the parts below as the user of the panel. The address travels over the standard input, because
// everybody on the server can read the arguments of a program.
func step(ctx context.Context, name, place string, args ...string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	return stepOf(ctx, self, name, place, args...)
}

func stepOf(ctx context.Context, self, name, place string, args ...string) (string, error) {
	u, err := user.Lookup(brand.Bin)
	if err != nil {
		return "", say("The panel is not set up on this server.", "Bu sunucuda panel kurulu değil.")
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err := errors.Join(err1, err2); err != nil {
		return "", err
	}
	c := exec.CommandContext(ctx, self, append([]string{"database-step", name, "--" + locale}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, Setpgid: true} // Ctrl+C stays with root
	c.Dir, c.Env, c.Stdin = "/", []string{"HOME=" + brand.Lib, "PATH=/usr/bin:/bin"}, strings.NewReader(place)
	var out, bad bytes.Buffer
	c.Stdout, c.Stderr = &out, &bad
	if err := c.Run(); err != nil {
		if s := strings.TrimPrefix(strings.TrimSpace(bad.String()), "▲ "); s != "" {
			return "", errors.New(s)
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func databaseStep(ctx context.Context, f flags) error {
	if len(f.args) != 1 {
		return errors.New("database-step is for the panel itself")
	}
	syscall.Umask(0o077)
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		return err
	}
	place := strings.TrimSpace(string(raw))
	switch f.args[0] {
	case "show":
		if place, err = panel.DataPlace(brand.Lib); err == nil {
			fmt.Println(panel.PlaceText(place))
		}
		return err
	case "choose":
		return panel.ChoosePlace(ctx, brand.Lib, place)
	case "check":
		return panel.CheckPlace(ctx, brand.Lib, place, f.on("replace"))
	case "move":
		copied, err := panel.Move(ctx, brand.Lib, place, f.on("replace"), time.Now())
		if err == nil {
			fmt.Println(copied)
		}
		return err
	case "finish":
		return panel.FinishMove(brand.Lib)
	case "undo":
		return panel.UndoMove(brand.Lib)
	case "keep":
		return panel.KeepAside(ctx, brand.Lib)
	case "bring":
		return panel.BringBack(ctx, brand.Lib)
	}
	return errors.New("database-step is for the panel itself")
}

func ownDatabase(c *cmd) error {
	if os.Geteuid() != 0 {
		return say("Run this as root on the server of the panel.", "Bunu panelin sunucusunda root olarak çalıştırın.")
	}
	s, err := step(c, "show", "")
	if err != nil {
		return err
	}
	if c.on("json") {
		return c.show(map[string]string{"database": s}, nil, nil)
	}
	fmt.Println(s)
	return nil
}

// place reads what somebody wrote for a database: an address, "-" to type it unseen, "postgres" for one on this server
// or "sqlite" for the file.
func place(ctx context.Context, s string) (string, error) {
	switch {
	case s == "sqlite":
		return "", nil
	case s == "postgres" || s == "postgresql":
		return localPostgres, postgresHere(ctx)
	case s == "-":
		if term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Print(tr("Address of the database (it is not shown): ", "Veritabanının adresi (gösterilmez): "))
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Println()
			s = strings.TrimSpace(string(b))
			if err != nil {
				return "", err
			}
		} else {
			l, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return "", err
			}
			s = strings.TrimSpace(l)
		}
	}
	if !store.IsPostgres(s) {
		return "", say("Write postgres://user:password@host/database, postgres for a database on this server, or sqlite.", "postgres://kullanıcı:parola@sunucu/veritabanı, bu sunucudaki bir veritabanı için postgres ya da sqlite yazın.")
	}
	return s, nil
}

// postgresHere installs PostgreSQL on this server and makes a database only the user of the panel can enter. It asks
// for no password: PostgreSQL knows who is at the other end of its socket.
func postgresHere(ctx context.Context) error {
	c := wire.Local(engine.Socket)
	var all []engine.Software
	if err := c.Call(ctx, "software.list", struct{}{}, &all, nil); err != nil {
		return err
	}
	for _, s := range all {
		if s.Name == "postgresql" && !s.Installed {
			fmt.Println("  › PostgreSQL")
			if err := c.Call(ctx, "software.install", engine.Named{Name: s.Name}, nil, func(string) {}); err != nil {
				return err
			}
		}
	}
	psql := func(q string) (string, error) {
		x := exec.CommandContext(ctx, "runuser", "-u", "postgres", "--", "psql", "-XAtq", "-v", "ON_ERROR_STOP=1", "-d", "postgres", "-c", q)
		x.Dir = "/"
		out, err := x.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("psql: %w\n%s", err, out)
		}
		return strings.TrimSpace(string(out)), nil
	}
	for _, x := range [][2]string{
		{"SELECT 1 FROM pg_roles WHERE rolname = '" + brand.Bin + "'", "CREATE ROLE " + brand.Bin + " LOGIN"},
		{"SELECT 1 FROM pg_database WHERE datname = '" + brand.Bin + "'", "CREATE DATABASE " + brand.Bin + " OWNER " + brand.Bin + " TEMPLATE template0 ENCODING 'UTF8'"},
	} {
		has, err := psql(x[0])
		if err == nil && has == "" {
			_, err = psql(x[1])
		}
		if err != nil {
			return err
		}
	}
	_, err := psql("REVOKE ALL ON DATABASE " + brand.Bin + " FROM PUBLIC")
	return err
}

func databaseMove(c *cmd) error {
	if os.Geteuid() != 0 {
		return say("Run this as root on the server of the panel.", "Bunu panelin sunucusunda root olarak çalıştırın.")
	}
	to, err := place(c, c.args[0])
	if err != nil {
		return err
	}
	var more []string
	if c.on("replace") {
		more = append(more, "--replace")
	}
	if to != "" {
		if _, err := step(c, "check", to, more...); err != nil {
			return err
		}
	}
	unit, ctx := brand.Bin+".service", context.WithoutCancel(c) // nobody stops this half way with Ctrl+C
	start := func() error {
		_ = sh(ctx, "systemctl", "reset-failed", unit) // a panel that ended again and again would not be started any more
		if err := sh(ctx, "systemctl", "start", unit); err != nil {
			return err
		}
		return api.New(locale).Wait(ctx, time.Minute)
	}
	fmt.Println("  › " + tr("The panel stops for a moment, websites keep running", "Panel kısa bir süre duruyor, web siteleri çalışmayı sürdürür"))
	if err := sh(ctx, "systemctl", "stop", unit); err != nil {
		return err
	}
	fmt.Println("  › " + tr("Copy", "Kopya"))
	copied, err := step(ctx, "move", to, more...)
	if err != nil {
		return errors.Join(err, start())
	}
	fmt.Println("  › " + tr("The panel starts from its new database", "Panel yeni veritabanıyla başlıyor"))
	if bad := start(); bad != nil {
		_ = sh(ctx, "systemctl", "stop", unit)
		_, err := step(ctx, "undo", "")
		return core.Conflict(core.Tf("The panel did not start from there, so it uses its old database again. The reason: journalctl -u %s", "Panel oradan başlamadı, yeniden eski veritabanını kullanıyor. Nedeni: journalctl -u %s", unit)).With(errors.Join(bad, err, start()))
	}
	if _, err := step(ctx, "finish", ""); err != nil {
		return err
	}
	now, err := step(ctx, "show", "")
	if err != nil {
		return err
	}
	fmt.Println("● " + tr("The panel keeps its data here now: ", "Panel verilerini artık burada tutuyor: ") + now)
	fmt.Println("  " + tr("A copy from before: ", "Önceki halin kopyası: ") + copied)
	return nil
}

// chooseDatabase is setup --database.
func chooseDatabase(ctx context.Context, s string) error {
	to, err := place(ctx, s)
	if err != nil {
		return err
	}
	if err := sh(ctx, "install", "-d", "-o", brand.Bin, "-g", brand.Bin, "-m", "0700", brand.Lib); err != nil {
		return err
	}
	_, err = step(ctx, "choose", to)
	return err
}

var databaseHelp = core.T("move the panel's own data: postgres://…, postgres (on this server), sqlite, or - to type the address", "panelin kendi verilerini taşı: postgres://…, postgres (bu sunucuda), sqlite ya da adresi yazmak için -")
