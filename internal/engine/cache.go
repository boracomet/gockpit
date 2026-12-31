package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// The Redis and the Memcached of the server ask nobody for a password, so the firewall keeps the programs of customers
// away from them. A customer who wants one gets an own one: it runs as the customer in the customer's slice, so its memory
// counts there, listens on no port, and lies behind a folder that only this customer can enter. It keeps nothing on disk.

// caches is what an account has: the memory in MB by the name of the kind.
type caches struct {
	Account string         `json:"account"`
	Memory  map[string]int `json:"memory"`
}

type cacheProgram struct {
	bin, unit string // bin is the program, unit how it tells systemd that it is ready
	args      func(socket string, mb int) string
}

var cachePrograms = map[string]cacheProgram{
	"redis": {"/usr/bin/redis-server", "notify", func(socket string, mb int) string {
		return `--supervised systemd --daemonize no --port 0 --unixsocket ` + socket + ` --unixsocketperm 600 --maxmemory ` + strconv.Itoa(mb) + `mb --maxmemory-policy allkeys-lru --save "" --appendonly no --databases 16 --dir ` + strings.TrimSuffix(socket, "/redis.sock")
	}},
	"memcached": {"/usr/bin/memcached", "exec", func(socket string, mb int) string {
		return "-s " + socket + " -a 0600 -m " + strconv.Itoa(mb) + " -t 2 -c 512"
	}},
}

const (
	cacheLeast = 16
	cacheMost  = 4096
)

func cacheUnit(kind, account string) string {
	return brand.Bin + "-" + kind + "-" + account + ".service"
}
func cacheSocket(kind, account string) string {
	return "/run/" + brand.Bin + "-" + kind + "/" + account + "/" + kind + ".sock"
}

// cacheRoom is the most an account may give to one of them: half of its memory.
func cacheRoom(a core.Account) int {
	if a.RAM > 0 {
		return min(max(a.RAM/2, cacheLeast), cacheMost)
	}
	return cacheMost
}

func (e *Engine) caches() {
	add(e, "cache.get", func(ctx context.Context, in Named, _ func(string)) (any, error) { return cachesOf(ctx, in.Name) })
	add(e, "cache.set", func(ctx context.Context, in setCache, log func(string)) (any, error) {
		if _, err := owned(in.Account); err != nil {
			return nil, err
		}
		// WordPress runs what the customer wrote into wp-config.php, and that may never end. So nobody else waits for it.
		if in.Memory == 0 && in.Name == "redis" && hasCache("redis", in.Account) {
			wordpressCache(ctx, in.Account, false, log) // while it still answers
		}
		if err := e.setCache(ctx, in); err != nil {
			return nil, err
		}
		if in.Memory > 0 && in.Name == "redis" {
			wordpressCache(ctx, in.Account, true, log)
		}
		return nil, nil
	})
}

func cachesOf(ctx context.Context, account string) ([]core.Cache, error) {
	a, err := owned(account)
	if err != nil && !errors.Is(err, core.ErrNotFound) { // it is made with the first site
		return nil, err
	}
	have, err := load[caches]("caches", account)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	out := []core.Cache{}
	for _, k := range core.CacheKinds {
		c := core.Cache{Name: k.Name, Installed: exists(cachePrograms[k.Name].bin), Memory: have.Memory[k.Name], Most: cacheRoom(a)}
		if c.Memory > 0 {
			c.Socket, c.URL = cacheSocket(k.Name, account), cacheAddress(k.Name, account)
			s, _ := output(ctx, "systemctl", "show", "-p", "ActiveState,MemoryCurrent", cacheUnit(k.Name, account))
			c.Running = strings.Contains(s, "ActiveState=active")
			for l := range strings.Lines(s) {
				if v, ok := strings.CutPrefix(strings.TrimSpace(l), "MemoryCurrent="); ok {
					c.Used, _ = strconv.ParseInt(v, 10, 64)
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func cacheAddress(kind, account string) string {
	if kind == "redis" {
		return "unix://" + cacheSocket(kind, account)
	}
	return cacheSocket(kind, account)
}

// cacheEnv are the lines for the environment of the account's sites.
func cacheEnv(account string) (env []string) {
	have, err := load[caches]("caches", account)
	if err != nil {
		return nil
	}
	for _, k := range core.CacheKinds {
		if have.Memory[k.Name] > 0 {
			env = append(env, k.Env+"="+quote(cacheAddress(k.Name, account)))
		}
	}
	return env
}

type setCache struct {
	Account string `json:"account"`
	Name    string `json:"name"`
	Memory  int    `json:"memory"` // MB, 0 switches it off
}

func (e *Engine) setCache(ctx context.Context, in setCache) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := owned(in.Account)
	if err != nil {
		return err
	}
	p, ok := cachePrograms[in.Name]
	if !ok {
		return core.ErrNotFound
	}
	on := in.Memory != 0
	if on && !exists(p.bin) {
		return core.Conflict(core.T("The administrator has to install this program first, under Programs.", "Yöneticinin bu programı önce Programlar altında kurması gerekir."))
	}
	if most := cacheRoom(a); on && (in.Memory < cacheLeast || in.Memory > most) {
		return core.Bad("memory", core.Tf("Give it between %d and %d MB. It counts into the memory of the account.", "%d ile %d MB arasında verin. Hesabın belleğinden sayılır.", cacheLeast, most))
	}
	have, err := load[caches]("caches", a.Name)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	was := have.Memory[in.Name] > 0
	if have.Account = a.Name; have.Memory == nil {
		have.Memory = map[string]int{}
	}
	have.Memory[in.Name] = in.Memory
	if on && !a.Suspended {
		if err := startCache(ctx, a, in.Name, in.Memory); err != nil {
			return err
		}
	}
	if err := save("caches", a.Name, have); err != nil {
		return err
	}
	if !on {
		if err := stopCache(ctx, in.Name, a.Name); err != nil {
			return err
		}
	}
	if on != was { // the sites have to hear of it
		e.refresh(ctx, func(s core.Site) bool { return s.Account == a.Name })
	}
	return nil
}

func startCache(ctx context.Context, a core.Account, kind string, mb int) error {
	p, unit, socket := cachePrograms[kind], cacheUnit(kind, a.Name), cacheSocket(kind, a.Name)
	mb = min(mb, cacheRoom(a)) // the package may have become smaller since
	lines := []string{"[Unit]", "Description=" + brand.Name + " " + kind + " " + a.Name, "", "[Service]", "Type=" + p.unit, "ExecStart=" + p.bin + " " + p.args(socket, mb),
		"User=" + a.Name, "Group=" + a.Name, "Slice=" + slice(a.Name), "UMask=0077", "RuntimeDirectory=" + brand.Bin + "-" + kind + "/" + a.Name, "RuntimeDirectoryMode=0700",
		// The customer may tell the own Redis to take more than it was given. Here it ends.
		fmt.Sprintf("MemoryMax=%dM", mb+mb/2+48), "Restart=always", "RestartSec=2", "ProtectHome=yes", "InaccessiblePaths=-" + brand.Etc + " -" + brand.Backups + " -/var/lib/mysql -/var/lib/postgresql"}
	for _, l := range hardened {
		if !strings.HasPrefix(l, "RestrictAddressFamilies=") {
			lines = append(lines, l)
		}
	}
	lines = append(lines, "RestrictAddressFamilies=AF_UNIX", "", "[Install]", "WantedBy=multi-user.target", "")
	changed, err := write("/etc/systemd/system/"+unit, strings.Join(lines, "\n"), 0o644)
	if err != nil {
		return err
	}
	if changed {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	if err := systemctl(ctx, "enable", unit); err != nil {
		return err
	}
	_ = systemctl(ctx, "reset-failed", unit)
	do := "start"
	if changed {
		do = "restart"
	}
	if err := systemctl(ctx, do, unit); err != nil {
		return core.Conflict(core.T("It does not start. Often the account has no memory left.", "Başlamıyor. Çoğu zaman hesabın belleği dolmuştur.")).With(err)
	}
	return nil
}

func stopCache(ctx context.Context, kind, account string) error {
	unit := cacheUnit(kind, account)
	if !exists("/etc/systemd/system/" + unit) {
		return nil
	}
	if err := systemctl(ctx, "disable", "--now", unit); err != nil {
		return err
	}
	return errors.Join(drop("/etc/systemd/system/"+unit), systemctl(ctx, "daemon-reload"))
}

// followCaches lets them stop and start together with their account.
func followCaches(ctx context.Context, a core.Account) error {
	have, err := load[caches]("caches", a.Name)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	for kind, mb := range have.Memory {
		if p, ok := cachePrograms[kind]; !ok || mb <= 0 || !exists(p.bin) {
			continue
		}
		if a.Suspended {
			err = errors.Join(err, systemctl(ctx, "disable", "--now", cacheUnit(kind, a.Name)))
		} else if e := startCache(ctx, a, kind, mb); e != nil { // no reason to refuse the new limits
			slog.Error("fast memory does not start", "kind", kind, "account", a.Name, "err", e)
		}
	}
	return err
}

func removeCaches(ctx context.Context, account string) error {
	var err error
	for kind := range cachePrograms {
		err = errors.Join(err, stopCache(ctx, kind, account))
	}
	return errors.Join(err, drop(statePath("caches", account)))
}

// wordpressCache writes into the wp-config.php of an account's sites what the plugin "Redis Object Cache" needs, or takes
// it out again. Who already has a Redis elsewhere keeps it. A site that does not play along is no reason to fail.
func wordpressCache(ctx context.Context, account string, on bool, log func(string)) {
	all, err := loadAll[core.Site]("sites")
	if err != nil {
		return
	}
	for _, s := range all {
		if s.Account != account || s.Kind != core.KindPHP || s.Suspended {
			continue
		}
		// The file belongs to the customer, so the customer changes it, not root.
		if err := runAs(ctx, &s, wpCacheLines(&s, on), nil, nil, quiet); err != nil {
			log(core.Tf("%s: WordPress did not take the setting.", "%s: WordPress ayarı almadı.", s.Domain).EN)
		}
	}
}

func wpCacheLines(s *core.Site, on bool) string {
	socket := cacheSocket("redis", s.Account)
	set := []string{"WP_REDIS_SCHEME", "WP_REDIS_PATH", "WP_REDIS_PREFIX"}
	line := `w() { timeout -k 5 30 wp "$@"; }; cd '` + s.Public + `' && [ -f wp-config.php ] || exit 0; at="$(w config get WP_REDIS_PATH 2>/dev/null)"; [ $? -lt 124 ] || exit 1; `
	if !on {
		return line + `[ "$at" = '` + socket + `' ] || exit 0; w redis disable >/dev/null 2>&1; for k in ` + strings.Join(set, " ") + `; do w config delete $k --quiet || exit 1; done`
	}
	value := []string{"unix", socket, s.Domain + ":"} // several sites share one Redis, each under its own name
	line += `[ "$at" = '` + socket + `' ] || { [ -z "$at" ] && ! w config has WP_REDIS_HOST && ! w config has WP_REDIS_SERVERS && ! w config has WP_REDIS_CLUSTER; } || exit 0; `
	for i, k := range set {
		line += `w config set ` + k + ` '` + value[i] + `' --type=constant --quiet && `
	}
	return line + "true"
}

// hasCache tells whether an account has this kind right now.
func hasCache(kind, account string) bool {
	have, err := load[caches]("caches", account)
	return err == nil && have.Memory[kind] > 0
}
