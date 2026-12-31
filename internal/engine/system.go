package engine

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Info describes a machine.
type Info struct {
	Hostname string   `json:"hostname"`
	OS       string   `json:"os"`
	Kernel   string   `json:"kernel"`
	Arch     string   `json:"arch"`
	Cores    int      `json:"cores"`
	Memory   int64    `json:"memory"` // bytes
	Uptime   int64    `json:"uptime"` // seconds
	Version  string   `json:"version"`
	Quota    bool     `json:"quota"` // the kernel keeps disk limits
	IPs      []string `json:"ips"`
	Ready    bool     `json:"ready"` // the base programs are there
}

// Sample is one look at the load of a machine.
type Sample struct {
	At       int64   `json:"at"`
	CPU      float64 `json:"cpu"` // percent of all cores
	Memory   int64   `json:"memory"`
	MemTotal int64   `json:"mem_total"`
	Swap     int64   `json:"swap"`
	Disk     int64   `json:"disk"`
	DiskAll  int64   `json:"disk_total"`
	In       int64   `json:"in"` // bytes a second
	Out      int64   `json:"out"`
	Load     float64 `json:"load"`
}

// Usage is what one account uses.
type Usage struct {
	Name   string  `json:"name"`
	Disk   int64   `json:"disk"` // bytes
	Memory int64   `json:"memory"`
	CPU    float64 `json:"cpu"` // percent of one core
	Procs  int     `json:"procs"`
}

type ServiceState struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
	State  string `json:"state"`
}

var serviceNames = [][2]string{
	{"nginx", "Nginx"}, {brand.Bin + "-apache", "Apache"}, {"lsws", "LiteSpeed"}, {"mariadb", "MariaDB"}, {"postgresql", "PostgreSQL"}, {"redis-server", "Redis"}, {"memcached", "Memcached"},
	{"postfix", "Postfix"}, {"dovecot", "Dovecot"}, {"rspamd", "Rspamd"}, {brand.Bin + "-webmail", "Webmail"}, {brand.Bin + "-door", "Webmail (Nginx)"}, {"named", "BIND DNS"}, {"pure-ftpd", "Pure-FTPd"}, {"ssh", "SSH"},
}

type meters struct {
	mu      sync.Mutex
	minute  []Sample // every 10 seconds, one hour
	day     []Sample // every 5 minutes, one day
	usage   []Usage
	usageAt time.Time
	cpuWork map[string]int64
	cpuAt   time.Time
}

var meter = &meters{cpuWork: map[string]int64{}}

type Named struct {
	Name string `json:"name"`
}

func (e *Engine) system() {
	add(e, "sys.info", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) { return info(ctx), nil })
	add(e, "sys.metrics", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		meter.mu.Lock()
		defer meter.mu.Unlock()
		return map[string]any{"hour": slices.Clone(meter.minute), "day": slices.Clone(meter.day)}, nil
	})
	add(e, "sys.services", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		out := []ServiceState{}
		for i, s := range serviceNames {
			state, _ := output(ctx, "systemctl", "show", s[0]+".service", "-p", "LoadState,ActiveState", "--value")
			f := strings.Fields(state)
			if len(f) == 2 && f[0] == "loaded" && (f[1] != "inactive" || i > 2 || s[0]+".service" == webUnit(front())) {
				out = append(out, ServiceState{Name: s[0], Title: s[1], Active: f[1] == "active", State: f[1]})
			}
		}
		return out, nil
	})
	add(e, "sys.service", func(ctx context.Context, in struct{ Name, Do string }, _ func(string)) (any, error) {
		if !slices.ContainsFunc(serviceNames, func(s [2]string) bool { return s[0] == in.Name }) || !slices.Contains([]string{"start", "stop", "restart"}, in.Do) {
			return nil, core.ErrNotFound
		}
		if in.Name == "ssh" && in.Do == "stop" {
			return nil, core.Conflict(core.T("SSH stays on, or nobody could repair this server any more.", "SSH açık kalır, yoksa bu sunucuyu onarmanın yolu kalmaz."))
		}
		return nil, systemctl(ctx, in.Do, in.Name+".service")
	})
	add(e, "sys.reboot", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		return nil, run(ctx, "shutdown", "-r", "+1", brand.Name)
	})
	add(e, "sys.setup", func(ctx context.Context, _ struct{}, log func(string)) (any, error) { return nil, e.setup(ctx, log) })
	add(e, "software.list", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) { return software(ctx), nil })
	add(e, "software.install", func(ctx context.Context, in Named, log func(string)) (any, error) {
		return nil, e.install(ctx, in.Name, log)
	})
	add(e, "account.apply", func(ctx context.Context, in core.Account, log func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, applyAccount(ctx, in)
	})
	add(e, "account.remove", func(ctx context.Context, in Named, log func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, e.removeAccount(ctx, in.Name)
	})
	add(e, "account.usage", func(ctx context.Context, in struct{ Fresh bool }, _ func(string)) (any, error) {
		meter.mu.Lock()
		old := in.Fresh || time.Since(meter.usageAt) > 10*time.Minute
		meter.mu.Unlock()
		if old {
			measure(ctx)
		}
		meter.mu.Lock()
		defer meter.mu.Unlock()
		return slices.Clone(meter.usage), nil
	})
}

func info(ctx context.Context) Info {
	i := Info{Arch: runtime.GOARCH, Cores: runtime.NumCPU(), Version: brand.Version, IPs: []string{}}
	i.Hostname, _ = os.Hostname()
	i.OS = osRelease()["PRETTY_NAME"]
	i.Kernel, _ = output(ctx, "uname", "-r")
	i.Memory = memInfo()["MemTotal"]
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		f, _, _ := strings.Cut(string(b), ".")
		i.Uptime, _ = strconv.ParseInt(f, 10, 64)
	}
	if s, err := output(ctx, "hostname", "-I"); err == nil {
		for _, ip := range strings.Fields(s) {
			if !strings.HasPrefix(ip, "fe80") {
				i.IPs = append(i.IPs, ip)
			}
		}
	}
	i.Quota = quotaOn(ctx)
	_, err := os.Stat("/etc/nginx/conf.d/" + brand.Bin + ".conf")
	i.Ready = err == nil
	return i
}

func osRelease() map[string]string {
	m := map[string]string{}
	b, _ := os.ReadFile("/etc/os-release")
	for l := range strings.Lines(string(b)) {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		m[k] = strings.Trim(v, `"`)
	}
	return m
}

func memInfo() map[string]int64 {
	m := map[string]int64{}
	b, _ := os.ReadFile("/proc/meminfo")
	for l := range strings.Lines(string(b)) {
		k, v, _ := strings.Cut(l, ":")
		n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		m[k] = n << 10
	}
	return m
}

type counters struct {
	busy, all int64
	in, out   int64
	at        time.Time
}

func readCounters() (c counters) {
	c.at = time.Now()
	b, _ := os.ReadFile("/proc/stat")
	first, _, _ := strings.Cut(string(b), "\n")
	for i, f := range strings.Fields(first)[min(1, len(strings.Fields(first))):] {
		n, _ := strconv.ParseInt(f, 10, 64)
		if i < 8 {
			c.all += n
			if i != 3 && i != 4 {
				c.busy += n
			}
		}
	}
	b, _ = os.ReadFile("/proc/net/dev")
	for l := range strings.Lines(string(b)) {
		name, rest, ok := strings.Cut(strings.TrimSpace(l), ":")
		f := strings.Fields(rest)
		if !ok || name == "lo" || len(f) < 9 || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") {
			continue
		}
		in, _ := strconv.ParseInt(f[0], 10, 64)
		out, _ := strconv.ParseInt(f[8], 10, 64)
		c.in, c.out = c.in+in, c.out+out
	}
	return c
}

func (m *meters) sample(before counters) counters {
	now := readCounters()
	s := Sample{At: now.at.Unix()}
	if d := now.all - before.all; d > 0 {
		s.CPU = float64(now.busy-before.busy) * 100 / float64(d)
	}
	if sec := now.at.Sub(before.at).Seconds(); sec > 0 {
		s.In, s.Out = int64(float64(now.in-before.in)/sec), int64(float64(now.out-before.out)/sec)
	}
	mem := memInfo()
	s.MemTotal, s.Memory, s.Swap = mem["MemTotal"], mem["MemTotal"]-mem["MemAvailable"], mem["SwapTotal"]-mem["SwapFree"]
	var fs syscall.Statfs_t
	if syscall.Statfs(brand.Homes, &fs) == nil {
		s.DiskAll = int64(fs.Blocks) * int64(fs.Bsize)
		s.Disk = s.DiskAll - int64(fs.Bavail)*int64(fs.Bsize)
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f, _, _ := strings.Cut(string(b), " ")
		s.Load, _ = strconv.ParseFloat(f, 64)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.minute = append(m.minute, s); len(m.minute) > 360 {
		m.minute = m.minute[1:]
	}
	if n := len(m.day); n == 0 || s.At-m.day[n-1].At >= 300 {
		if m.day = append(m.day, s); len(m.day) > 288 {
			m.day = m.day[1:]
		}
	}
	return now
}

// Watch measures the machine until ctx ends.
func (e *Engine) Watch(ctx context.Context) {
	before := readCounters()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			before = meter.sample(before)
		}
	}
}

// Accounts

func home(account string) string { return filepath.Join(brand.Homes, account) }

func slice(account string) string { return brand.Bin + "-" + account + ".slice" }

func idsOf(account string) (uid, gid int, err error) {
	u, err := user.Lookup(account)
	if err != nil {
		return 0, 0, err
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	if uid < 1000 || gid < 1000 {
		return 0, 0, core.ErrDenied // never touch a user of the system
	}
	return uid, gid, nil
}

// owned makes sure that an account is one of ours before anything happens to it.
func owned(name string) (core.Account, error) {
	if err := core.AccountName(name); err != nil {
		return core.Account{}, err
	}
	return load[core.Account]("accounts", name)
}

func applyAccount(ctx context.Context, a core.Account) error {
	if err := core.AccountName(a.Name); err != nil {
		return err
	}
	if strings.ContainsAny(a.Password, "\n\r\x00") {
		return core.Bad("password", core.T("This password cannot be used.", "Bu parola kullanılamaz."))
	}
	for i, k := range a.Keys {
		var err error
		if a.Keys[i], err = core.SSHKey(k); err != nil {
			return err
		}
	}
	_, known := owned(a.Name)
	if _, err := user.Lookup(a.Name); err == nil && known != nil {
		return core.Conflict(core.Tf("The server already has a user called %s.", "Sunucuda %s adında bir kullanıcı zaten var.", a.Name))
	} else if err != nil {
		if err := run(ctx, "useradd", "--no-create-home", "--user-group", "--home-dir", home(a.Name), "--shell", "/usr/sbin/nologin", "--comment", brand.Name, a.Name); err != nil {
			return err
		}
	}
	uid, gid, err := idsOf(a.Name)
	if err != nil {
		return err
	}
	if err := watchCustomer(ctx, uid); err != nil {
		return err
	}
	web, err := webGroup()
	if err != nil {
		return err
	}
	// Without a command line the home folder belongs to root: SSH locks SFTP into it, and that needs exactly this.
	owner, shell, group := 0, "/usr/sbin/nologin", brand.Bin+"-sftp"
	if a.Shell {
		owner, shell, group = uid, "/bin/bash", brand.Bin+"-shell"
	}
	for _, d := range []struct {
		path     string
		uid, gid int
		mode     os.FileMode
	}{{home(a.Name), owner, gid, 0o751}, {home(a.Name) + "/sites", uid, web, 0o710}} {
		if err := os.Mkdir(d.path, d.mode); err != nil && !os.IsExist(err) {
			return err
		}
		// Lchown: the customer may own the folder above, so the name could be a link by now.
		if st, err := os.Lstat(d.path); err != nil || !st.IsDir() {
			return core.Conflict(core.Tf("%s is not a folder.", "%s bir klasör değil.", d.path))
		}
		if err := os.Lchown(d.path, d.uid, d.gid); err != nil {
			return err
		}
		if err := os.Chmod(d.path, d.mode); err != nil {
			return err
		}
	}
	for _, g := range []string{brand.Bin + "-sftp", brand.Bin + "-shell"} {
		if err := run(ctx, "groupadd", "--force", "--system", g); err != nil {
			return err
		}
	}
	expire := ""
	if a.Suspended {
		expire = "1"
	}
	if err := run(ctx, "usermod", "--shell", shell, "--groups", group, "--expiredate", expire, a.Name); err != nil {
		return err
	}
	if a.Password != "" {
		if err := (cmd{name: "chpasswd", in: strings.NewReader(a.Name + ":" + a.Password + "\n")}).run(ctx); err != nil {
			return err
		}
	}
	if _, err := write(filepath.Join(brand.Etc, "keys", a.Name), strings.Join(a.Keys, "\n")+"\n", 0o644); err != nil {
		return err
	}
	limits := limitLines(a)
	c1, err := write("/etc/systemd/system/"+slice(a.Name), "[Unit]\nDescription="+brand.Name+" account "+a.Name+"\n\n[Slice]\n"+limits, 0o644)
	if err != nil {
		return err
	}
	c2, err := write(fmt.Sprintf("/etc/systemd/system/user-%d.slice.d/%s.conf", uid, brand.Bin), "[Slice]\n"+limits, 0o644)
	if err != nil {
		return err
	}
	if c1 || c2 {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	if quotaOn(ctx) {
		kb := strconv.Itoa(max(a.Disk, 0) << 10)
		if err := run(ctx, "setquota", "-u", a.Name, kb, kb, "0", "0", brand.Homes); err != nil {
			return err
		}
	}
	a.Password = ""
	return save("accounts", a.Name, a)
}

func limitLines(a core.Account) string {
	var b strings.Builder
	if a.RAM > 0 {
		fmt.Fprintf(&b, "MemoryHigh=%dM\nMemoryMax=%dM\nMemorySwapMax=%dM\n", a.RAM*9/10, a.RAM, a.RAM/2)
	}
	if a.CPU > 0 {
		fmt.Fprintf(&b, "CPUQuota=%d%%\n", a.CPU)
	}
	if a.Procs > 0 {
		fmt.Fprintf(&b, "TasksMax=%d\n", a.Procs)
	}
	return b.String()
}

func webGroup() (int, error) {
	g, err := user.LookupGroup("www-data")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(g.Gid)
}

// quotaOn tells whether the kernel keeps disk limits per user where the homes are.
func quotaOn(ctx context.Context) bool {
	if !has("quotaon") {
		return false
	}
	s, _ := output(ctx, "quotaon", "-pu", brand.Homes)
	return strings.Contains(s, "is on") || strings.Contains(s, "enforced")
}

func (e *Engine) removeAccount(ctx context.Context, name string) error {
	if _, err := owned(name); err != nil {
		return err
	}
	uid, _, err := idsOf(name)
	if err != nil {
		return err
	}
	sites, err := loadAll[core.Site]("sites")
	if err != nil {
		return err
	}
	for _, s := range sites {
		if s.Account == name {
			if err := e.removeSite(ctx, s.ID, true); err != nil {
				return err
			}
		}
	}
	_ = systemctl(ctx, "stop", slice(name), fmt.Sprintf("user-%d.slice", uid))
	_ = run(ctx, "pkill", "-KILL", "-u", strconv.Itoa(uid))
	// Root never follows a link here: RemoveAll removes the links themselves.
	if err := os.RemoveAll(home(name)); err != nil {
		return err
	}
	if err := run(ctx, "userdel", name); err != nil {
		return err
	}
	if err := os.RemoveAll(fmt.Sprintf("/etc/systemd/system/user-%d.slice.d", uid)); err != nil {
		return err
	}
	if err := drop("/etc/systemd/system/"+slice(name), filepath.Join(brand.Etc, "keys", name), statePath("accounts", name)); err != nil {
		return err
	}
	return systemctl(ctx, "daemon-reload")
}

// measure looks at what every account uses.
func measure(ctx context.Context) {
	accounts, err := loadAll[core.Account]("accounts")
	if err != nil {
		return
	}
	sizes := dbSizes(ctx)
	out := []Usage{}
	meter.mu.Lock()
	before, beforeAt := meter.cpuWork, meter.cpuAt
	meter.mu.Unlock()
	work, now := map[string]int64{}, time.Now()
	for _, a := range accounts {
		u := Usage{Name: a.Name}
		if s, _ := output(ctx, "nice", "-n", "15", "du", "-sk", "--one-file-system", home(a.Name)); s != "" {
			n, _ := strconv.ParseInt(strings.Fields(s)[0], 10, 64)
			u.Disk = n << 10
		}
		for db, size := range sizes {
			if strings.HasPrefix(db, a.Name+"_") {
				u.Disk += size
			}
		}
		dir := "/sys/fs/cgroup/" + brand.Bin + ".slice/" + slice(a.Name)
		u.Memory = readInt(dir + "/memory.current")
		u.Procs = int(readInt(dir + "/pids.current"))
		if b, err := os.ReadFile(dir + "/cpu.stat"); err == nil {
			for l := range strings.Lines(string(b)) {
				if v, ok := strings.CutPrefix(l, "usage_usec "); ok {
					work[a.Name], _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				}
			}
			if old, ok := before[a.Name]; ok && work[a.Name] >= old {
				u.CPU = float64(work[a.Name]-old) / 1e4 / now.Sub(beforeAt).Seconds()
			}
		}
		out = append(out, u)
	}
	meter.mu.Lock()
	defer meter.mu.Unlock()
	meter.usage, meter.usageAt, meter.cpuWork, meter.cpuAt = out, now, work, now
}

func readInt(path string) int64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}
