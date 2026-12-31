package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// MySQL. Oracle's packages for Debian and Ubuntu exist for amd64 only and put themselves in the place of MariaDB, so this
// is the build for every Linux, which exists for both processors. It is signed; the key below is the one the manual of
// MySQL names, BCA4 3417 C3B4 85DD 128E C6D4 B7B3 B788 A8D3 785C.

//go:embed keys/mysql.gpg
var mysqlKey string

const (
	mysqlPort   = 3307
	mysqlSeries = "8.4" // gets corrections until 2032
)

func init() {
	need := uint64(600 << 20)
	if runtime.GOARCH == "arm64" { // there is no small archive for this processor
		need = 2 << 30
	}
	makers["mysql"] = maker{name: "mysql", title: "MySQL", port: mysqlPort, need: need, why: noReason, find: findMySQL, unpack: unpackMySQL,
		packages: []string{"gpgv", "xz-utils", "libaio1t64|libaio1", "libnuma1", "libncurses6"}, begin: beginMySQL, alive: func(ctx context.Context) error {
			return kinds["mysql"].(sqlKind).do(ctx, "SELECT 1;", nil)
		}, held: func(ctx context.Context) ([]string, error) {
			var b bytes.Buffer
			err := kinds["mysql"].(sqlKind).do(ctx, "SELECT schema_name FROM information_schema.schemata WHERE schema_name NOT IN ('mysql','sys','information_schema','performance_schema');", &b)
			return strings.Fields(b.String()), err
		}}
}

func noReason() core.Text { return core.Text{} }

func mysqlNote() core.Text {
	size := "80 MB"
	if runtime.GOARCH == "arm64" {
		size = "820 MB"
	}
	return core.Tf("The original from Oracle, version %s. Runs beside MariaDB on a port of its own, 3307. PHP needs version 7.4 or newer for it. Download: %s; in memory about 200 MB.",
		"Oracle'ın özgün sürümü, %s. MariaDB'nin yanında kendi portunda, 3307'de çalışır. PHP 7.4 ya da üstü gerekir. İndirme: %s; bellekte yaklaşık 200 MB.", mysqlSeries, size)
}

var reMySQL = regexp.MustCompile(`(?m)^Package: mysql-community-server-core\n(?:.+\n)*?Version: ([0-9.]+)-`)

// findMySQL reads the newest version of the series from the list of Oracle's own packages.
func findMySQL(ctx context.Context) (f from, err error) {
	raw, err := fetch(ctx, "https://repo.mysql.com/apt/debian/dists/bookworm/mysql-"+mysqlSeries+"-lts/binary-amd64/Packages.gz", 10<<20)
	if err != nil {
		return f, err
	}
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return f, err
	}
	list, err := io.ReadAll(io.LimitReader(z, 50<<20))
	if err != nil {
		return f, err
	}
	for _, m := range reMySQL.FindAllStringSubmatch(string(list), -1) {
		if v := m[1]; strings.HasPrefix(v, mysqlSeries+".") && newer(v, f.version) > 0 {
			f.version = v
		}
	}
	if f.version == "" {
		return f, away("https://repo.mysql.com", fmt.Errorf("no version %s in the list", mysqlSeries))
	}
	name := "mysql-" + f.version + "-linux-glibc2.28-" + arch()
	if runtime.GOARCH == "amd64" {
		name += "-minimal"
	}
	f.url = "https://cdn.mysql.com/Downloads/MySQL-" + mysqlSeries + "/" + name + ".tar.xz"
	f.sign, f.key = f.url+".asc", mysqlKey
	return f, nil
}

// unpackMySQL takes the server, its two clients and their libraries. The rest of the archive is for people who build things.
func unpackMySQL(ctx context.Context, files []string, dir string) error {
	args := []string{"-xJf", files[0], "-C", dir, "--strip-components=1", "--no-same-owner", "--no-same-permissions", "--wildcards"}
	for _, p := range []string{"bin/mysqld", "bin/mysql", "bin/mysqldump", "lib/private/*", "share/*", "LICENSE"} {
		args = append(args, "*/"+p)
	}
	if err := run(ctx, "tar", args...); err != nil {
		return err
	}
	// Newer systems renamed this library and left it the same.
	if all, _ := filepath.Glob("/usr/lib/*-linux-gnu/libaio.so.1t64"); len(all) == 1 {
		return os.Symlink(all[0], dir+"/lib/private/libaio.so.1")
	}
	return nil
}

func beginMySQL(ctx context.Context) error {
	const name = "mysql"
	conf := ownEtc(name) + "/my.cnf"
	if _, err := write(conf, `# Written by the panel.
[mysqld]
basedir = `+ownDir(name)+`/current
datadir = `+ownData(name)+`
socket = `+ownRun(name)+`/mysqld.sock
pid-file = `+ownRun(name)+`/mysqld.pid
port = `+strconv.Itoa(mysqlPort)+`
bind-address = 127.0.0.1
mysqlx = OFF
skip-name-resolve
skip-log-bin
local-infile = OFF
secure-file-priv = NULL
character-set-server = utf8mb4
information_schema_stats_expiry = 0
performance_schema = OFF
innodb_buffer_pool_size = 128M
max_connections = 200
`, 0o644); err != nil {
		return err
	}
	bin, as := ownBin(name, "mysqld"), []string{"-u", ownUser(name), "--"}
	if err := (cmd{name: "runuser", args: append(as, bin, "--defaults-file="+conf, "--initialize-insecure"), dir: "/"}).run(ctx); err != nil {
		return err
	}
	// The administrator has no password yet. Until it has one the server listens only inside its own folder, which nobody
	// else can enter.
	sock, pw := ownData(name)+"/first.sock", core.Secret(30)
	client := func(q string) error {
		return cmd{name: ownBin(name, "mysql"), args: []string{"--no-defaults", "--user=root", "--socket=" + sock}, in: strings.NewReader(q)}.run(ctx)
	}
	if err := aside(ctx, ownUser(name), []string{bin, "--defaults-file=" + conf, "--skip-networking", "--socket=" + sock, "--pid-file=" + ownData(name) + "/first.pid"},
		func() error { return client("SELECT 1;") },
		func() error { return client("ALTER USER 'root'@'localhost' IDENTIFIED BY '" + pw + "';") }); err != nil {
		return err
	}
	if _, err := write(ownEtc(name)+"/root.cnf", "[client]\nuser = root\npassword = "+pw+"\nsocket = "+ownRun(name)+"/mysqld.sock\n", 0o600); err != nil {
		return err
	}
	return writeUnit(name, "MySQL", bin+" --defaults-file="+conf)
}

// writeUnit is the service of a program from its maker. It can write only its own data.
func writeUnit(name, title, start string) error {
	_, err := write("/etc/systemd/system/"+ownUnit(name), `[Unit]
Description=`+title+`
After=network.target

[Service]
User=`+ownUser(name)+`
Group=`+ownUser(name)+`
ExecStart=`+start+`
Restart=on-failure
RestartSec=2
TimeoutStartSec=600
TimeoutStopSec=300
RuntimeDirectory=`+strings.TrimPrefix(ownRun(name), "/run/")+`
RuntimeDirectoryMode=0755
LimitNOFILE=65536
OOMScoreAdjust=-200
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=`+ownData(name)+`
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
`, 0o644)
	return err
}

// aside runs a server for a moment, does something with it and stops it again.
func aside(ctx context.Context, as string, argv []string, up, work func() error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "setpriv", append([]string{"--reuid", as, "--regid", as, "--clear-groups", "--"}, argv...)...)
	c.Dir = "/"
	var out tail
	c.Stdout, c.Stderr = &out, &out
	if err := c.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	stop := func() error {
		_ = c.Process.Signal(syscall.SIGTERM)
		return <-ended
	}
	for {
		err := up()
		if err == nil {
			break
		}
		select {
		case e := <-ended:
			return fmt.Errorf("%s ended: %w: %s", argv[0], e, out.text())
		case <-ctx.Done():
			_ = stop()
			return fmt.Errorf("%s does not answer: %w: %s", argv[0], err, out.text())
		case <-time.After(500 * time.Millisecond):
		}
	}
	err := work()
	if e := stop(); err == nil && e != nil && c.ProcessState.ExitCode() > 0 {
		err = e
	}
	return err
}
