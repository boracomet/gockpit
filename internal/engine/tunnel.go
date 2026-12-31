package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/relay"
)

// Tunnels lead visitors to this server without an open port: cloudflared calls Cloudflare from here. A test address
// needs no account and ends by itself. The tunnel of an account stays. Each one runs in the slice of its customer, so
// the limits of the package hold, but as a user of its own that may speak to nothing on this machine but the web server.

const (
	relayUser   = brand.Bin + "-tunnel"
	cloudflared = "/usr/bin/cloudflared"
	itself      = "/usr/local/bin/" + brand.Bin
)

func relayUID() (int, bool) {
	u, err := user.Lookup(relayUser)
	if err != nil {
		return 0, false
	}
	id, err := strconv.Atoi(u.Uid)
	return id, err == nil && id > 0
}

// cloudflaredSource adds the signed package source of Cloudflare, so updates come with those of the system.
func cloudflaredSource(ctx context.Context) error {
	key, err := fetch(ctx, "https://pkg.cloudflare.com/cloudflare-main.gpg", 1<<20)
	if err != nil {
		return err
	}
	ring := "/usr/share/keyrings/" + brand.Bin + "-cloudflared.gpg"
	if _, err := write(ring, string(key), 0o644); err != nil {
		return err
	}
	_, err = write("/etc/apt/sources.list.d/"+brand.Bin+"-cloudflared.list", "deb [signed-by="+ring+"] https://pkg.cloudflare.com/cloudflared any main\n", 0o644)
	return err
}

func (e *Engine) afterCloudflared(ctx context.Context, _ func(string)) error {
	if _, there := relayUID(); !there {
		if err := run(ctx, "useradd", "--system", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", "--comment", brand.Name+" tunnel", relayUser); err != nil {
			return err
		}
	}
	// First the wall, then the trust: nobody else may speak from the address of the relay.
	if err := e.raiseWall(ctx); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.tellVisitors(ctx)
}

// relayRules keep the tunnels away from everything on this machine but the web server, and everybody else off the
// address the web server trusts. cloudflared takes orders from whoever owns the account at Cloudflare, so it gets
// nothing a stranger should not have.
func relayRules(uid int) string {
	id, at := strconv.Itoa(uid), relay.Address
	return "\t\toif lo ip saddr " + at + " ct state new meta skuid != " + id + " reject with tcp reset\n" +
		"\t\toif lo ip daddr " + at + " ct state new meta skuid != " + id + " reject\n" +
		"\t\toif lo meta skuid " + id + " ip saddr " + at + " tcp dport 443 accept\n" +
		"\t\toif lo meta skuid " + id + " ct state new meta l4proto { tcp, udp } th dport != 53 reject\n"
}

// relayBox locks a tunnel in. dir is the only folder it writes to.
func relayBox(dir, account string) []string {
	return []string{
		"User=" + relayUser, "Group=" + relayUser, "Slice=" + slice(account), "UMask=0077",
		"RuntimeDirectory=" + strings.TrimPrefix(dir, "/run/"), "RuntimeDirectoryMode=0700",
		"TemporaryFileSystem=/run:ro", "BindPaths=" + dir, "BindReadOnlyPaths=-/run/systemd/resolve -/run/resolvconf",
		"ProtectSystem=strict", "ProtectHome=yes", "InaccessiblePaths=-" + brand.Etc + " -" + brand.Backups + " -" + brand.Log + " -/var/lib/mysql -/var/lib/postgresql",
		"PrivateTmp=yes", "PrivateDevices=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=", "ProtectProc=invisible", "MemoryDenyWriteExecute=yes",
		"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes",
		"RestrictNamespaces=yes", "RestrictSUIDSGID=yes", "RestrictRealtime=yes", "LockPersonality=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
		"SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM",
	}
}

// Test is a test address of a site.
type Test struct {
	Address string `json:"address"`
	Until   int64  `json:"until"`
}

func testUnit(id int64) string { return fmt.Sprintf("%s-try-%d.service", brand.Bin, id) }
func testDir(id int64) string  { return fmt.Sprintf("/run/%s-try-%d", brand.Bin, id) }
func testFile(id int64) string { return fmt.Sprintf("%s/try-%d.json", brand.Run, id) }

var reTestAddress = regexp.MustCompile(`^https://[a-z0-9-]{1,200}\.trycloudflare\.com$`)

// testOf is the test address a site has just now, nil when it has none.
func testOf(id int64) *Test {
	raw, err := os.ReadFile(testFile(id))
	if err != nil {
		return nil
	}
	var t Test
	if json.Unmarshal(raw, &t) != nil || t.Until < time.Now().Unix() {
		_ = drop(testFile(id))
		return nil
	}
	b, err := os.ReadFile(testDir(id) + "/" + relay.Found)
	if t.Address = string(b); err != nil || !reTestAddress.MatchString(t.Address) {
		return nil
	}
	return &t
}

func endTest(ctx context.Context, id int64) {
	if exists(testFile(id)) || exists(testDir(id)) {
		_ = systemctl(ctx, "stop", testUnit(id))
		_ = drop(testFile(id))
	}
}

func (e *Engine) ready(ctx context.Context, log func(string)) error {
	if _, there := relayUID(); there && exists(cloudflared) {
		return nil
	}
	log("› cloudflared")
	return e.install(ctx, "cloudflared", log)
}

func (e *Engine) startTest(ctx context.Context, id int64, minutes int, log func(string)) (*Test, error) {
	s, err := siteByID(id)
	if err != nil {
		return nil, err
	}
	if s.Suspended {
		return nil, core.Conflict(core.T("This site is paused.", "Bu site duraklatılmış."))
	}
	if minutes < 5 || minutes > 1440 {
		return nil, core.Bad("minutes", core.T("A test address can last from 5 minutes to one day.", "Test adresi 5 dakikadan bir güne kadar açık kalabilir."))
	}
	if err := e.ready(ctx, log); err != nil {
		return nil, err
	}
	endTest(ctx, id)
	dir := testDir(id)
	args := []string{"--quiet", "--collect", "--service-type=exec", "--unit=" + testUnit(id), "--description=" + brand.Name + " test address of " + s.Domain, "-p", "RuntimeMaxSec=" + strconv.Itoa(minutes*60), "-p", "TimeoutStopSec=10"}
	for _, p := range relayBox(dir, s.Account) {
		args = append(args, "-p", p)
	}
	if err := run(ctx, "systemd-run", append(args, itself, "relay", "test", dir, strings.Join(s.Names(), ","))...); err != nil {
		return nil, err
	}
	if _, err := write(testFile(id), fmt.Sprintf(`{"until":%d}`, time.Now().Unix()+int64(minutes)*60), 0o644); err != nil {
		return nil, err
	}
	log("› trycloudflare.com")
	for range 90 {
		if t := testOf(id); t != nil {
			log("› " + t.Address)
			log(core.T("Cloudflare makes the name known. This takes about half a minute.", "Cloudflare adı duyuruyor. Yarım dakika kadar sürer.").EN)
			known(ctx, strings.TrimPrefix(t.Address, "https://"))
			return t, nil
		}
		if s, _ := output(ctx, "systemctl", "is-active", testUnit(id)); s != "active" && s != "activating" {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	said, _ := output(ctx, "journalctl", "-u", testUnit(id), "-n", "15", "-o", "cat", "--no-pager")
	log(said)
	endTest(ctx, id)
	return nil, &core.Error{Status: 502, Code: "tunnel", Msg: core.T("Cloudflare gave no address. This server has to reach the internet, and Cloudflare allows only some test addresses at a time. Try again in a few minutes.", "Cloudflare adres vermedi. Bu sunucunun internete çıkabilmesi gerekir, Cloudflare de aynı anda sınırlı sayıda test adresi verir. Birkaç dakika sonra yeniden deneyin.")}
}

// known waits until the name servers of Cloudflare know a new name. It asks them directly: the ones in between would
// remember for a minute that the name was missing, and the first visitor would stand before a closed door.
func known(ctx context.Context, name string) {
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	ns, err := net.DefaultResolver.LookupNS(ctx, "trycloudflare.com")
	if err != nil || len(ns) == 0 {
		return
	}
	at := 0
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		at++
		return d.DialContext(ctx, network, net.JoinHostPort(ns[at%len(ns)].Host, "53"))
	}}
	for ctx.Err() == nil {
		if a, err := r.LookupHost(ctx, name+"."); err == nil && len(a) > 0 {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// Tunnel is the state of the lasting tunnel of a customer.
type Tunnel struct {
	There bool   `json:"there"`
	Up    bool   `json:"up"` // Cloudflare and this server talk to each other
	Why   string `json:"why,omitempty"`
}

func tunnelUnit(account string) string { return brand.Bin + "-tunnel-" + account + ".service" }
func tunnelDir(account string) string  { return "/run/" + brand.Bin + "-tunnel-" + account }
func tunnelKey(account string) string  { return brand.Etc + "/tunnels/" + account }

var reTunnelToken = regexp.MustCompile(`^[A-Za-z0-9+/=_-]{20,}$`)

func (e *Engine) putTunnel(ctx context.Context, account, token string, log func(string)) error {
	if _, err := owned(account); err != nil {
		return err
	}
	unit := "/etc/systemd/system/" + tunnelUnit(account)
	if token == "" {
		if exists(unit) {
			_ = systemctl(ctx, "disable", "--now", tunnelUnit(account))
		}
		if err := drop(unit, tunnelKey(account)); err != nil {
			return err
		}
		return systemctl(ctx, "daemon-reload")
	}
	if len(token) > 4000 || !reTunnelToken.MatchString(token) {
		return core.Bad("token", core.T("This is no token of a tunnel.", "Bu bir tünel anahtarı değil."))
	}
	if err := e.ready(ctx, log); err != nil {
		return err
	}
	if err := os.MkdirAll(brand.Etc+"/tunnels", 0o700); err != nil {
		return err
	}
	if _, err := write(tunnelKey(account), token, 0o600); err != nil {
		return err
	}
	dir := tunnelDir(account)
	text := "# The tunnel of " + account + " — written by the panel. Changes in this file are lost.\n[Unit]\nDescription=" + brand.Name + " tunnel of " + account + "\nWants=network-online.target\nAfter=network-online.target\nStartLimitIntervalSec=0\n\n" +
		"[Service]\nType=exec\nExecStart=" + itself + " relay stay " + dir + "\nLoadCredential=token:" + tunnelKey(account) + "\nRestart=always\nRestartSec=10\nTimeoutStopSec=15\n" + strings.Join(relayBox(dir, account), "\n") + "\n\n[Install]\nWantedBy=multi-user.target\n"
	if _, err := write(unit, text, 0o644); err != nil {
		return err
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", tunnelUnit(account)); err != nil {
		return err
	}
	if err := systemctl(ctx, "restart", tunnelUnit(account)); err != nil {
		return err
	}
	for range 40 {
		if tunnelOf(ctx, account).Up {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return nil
}

func tunnelOf(ctx context.Context, account string) Tunnel {
	t := Tunnel{There: exists("/etc/systemd/system/" + tunnelUnit(account)), Up: exists(tunnelDir(account) + "/" + relay.Found)}
	if t.There && !t.Up {
		said, _ := output(ctx, "journalctl", "-u", tunnelUnit(account), "-n", "40", "-o", "cat", "--no-pager")
		for l := range strings.Lines(said) {
			if strings.Contains(l, " ERR ") {
				t.Why = strings.TrimSpace(l)
			}
		}
	}
	return t
}

func (e *Engine) tunnels() {
	add(e, "tunnel.test", func(ctx context.Context, in struct {
		ID      int64
		Minutes int
	}, log func(string)) (any, error) {
		return e.startTest(ctx, in.ID, in.Minutes, log)
	})
	add(e, "tunnel.end", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		if _, err := siteByID(in.ID); err != nil {
			return nil, err
		}
		endTest(ctx, in.ID)
		return nil, nil
	})
	add(e, "tunnel.put", func(ctx context.Context, in struct{ Account, Token string }, log func(string)) (any, error) {
		return nil, e.putTunnel(ctx, in.Account, in.Token, log)
	})
	add(e, "tunnel.state", func(ctx context.Context, in struct{ Account string }, _ func(string)) (any, error) {
		if _, err := owned(in.Account); err != nil {
			return nil, err
		}
		return tunnelOf(ctx, in.Account), nil
	})
}

// Relay is the program inside a tunnel's unit: KIND FOLDER [NAMES].
func Relay(ctx context.Context, args []string) error {
	if len(args) < 2 || !slices.Contains([]string{"test", "stay"}, args[0]) {
		return errors.New("relay test FOLDER NAMES | relay stay FOLDER")
	}
	j := relay.Job{Dir: args[1], Relay: relay.Options{Front: "127.0.0.1:443", From: relay.Address}}
	base := []string{cloudflared, "tunnel", "--no-autoupdate", "--metrics", relay.Address + ":0", "--management-diagnostics=false"}
	if args[0] == "test" {
		if len(args) != 3 {
			return errors.New("which names?")
		}
		j.Quick, j.Relay.Names = true, strings.Split(args[2], ",")
		// Only a file can name a socket; the address is there because without one cloudflared looks for an account.
		conf := j.Dir + "/config.yml"
		if err := os.WriteFile(conf, []byte("ingress:\n  - service: unix:"+j.Dir+"/"+relay.Socket+"\n"), 0o600); err != nil {
			return err
		}
		j.Args = append(base, "--config", conf, "--url", "http://localhost")
	} else {
		j.Args = append(base, "run", "--token-file", os.Getenv("CREDENTIALS_DIRECTORY")+"/token")
	}
	return relay.Run(ctx, j)
}
