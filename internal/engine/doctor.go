package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/peek"
)

// The doctor looks for what is wrong with this machine. A repair says beforehand what it does, and none of them ever
// deletes anything of a customer.

// ail is a finding together with its repair.
type ail struct {
	core.Finding
	fix func(ctx context.Context, log func(string)) error
}

func (a *ail) repair(what core.Text, f func(ctx context.Context, log func(string)) error) {
	a.Fix, a.fix = &what, f
}

func well(id string, title core.Text) ail {
	return ail{Finding: core.Finding{ID: id, State: core.Fine, Title: title}}
}

func ill(id, state string, title, why core.Text) ail {
	return ail{Finding: core.Finding{ID: id, State: state, Title: title, Why: why}}
}

func (e *Engine) doctor() {
	type known struct {
		Sites  []int64  // what the panel knows about; anything else can be a leftover
		IDs    []string // what to repair, empty: all that is safe
		Locale string   // of the person who reads the log
	}
	add(e, "doctor.look", func(ctx context.Context, in known, _ func(string)) (any, error) {
		return findings(e.examine(ctx, in.Sites)), nil
	})
	add(e, "doctor.fix", func(ctx context.Context, in known, log func(string)) (any, error) {
		err := mend(ctx, e.examine(ctx, in.Sites), in.IDs, in.Locale, log)
		return findings(e.examine(ctx, in.Sites)), err
	})
	add(e, "site.doctor", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		return findings(e.examineSite(ctx, &s, 100_000)), nil
	})
	add(e, "site.heal", func(ctx context.Context, in struct {
		ID     int64
		IDs    []string
		Locale string
	}, log func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		err = mend(ctx, e.examineSite(ctx, &s, 100_000), in.IDs, in.Locale, log)
		return findings(e.examineSite(ctx, &s, 100_000)), err
	})
}

func findings(all []ail) []core.Finding {
	out := make([]core.Finding, len(all))
	for i := range all {
		out[i] = all[i].Finding
	}
	return out
}

// mend does the repairs somebody chose, or all that may be done together. One that fails does not keep the others back.
func mend(ctx context.Context, all []ail, ids []string, locale string, log func(string)) error {
	var bad error
	n := 0
	for i := range all {
		a := &all[i]
		if a.fix == nil || len(ids) == 0 && a.Alone || len(ids) > 0 && !slices.Contains(ids, a.ID) {
			continue
		}
		n++
		log("› " + a.Title.In(locale))
		log("  " + a.Fix.In(locale))
		if err := a.fix(ctx, log); err != nil {
			log("  ✗ " + err.Error())
			bad = errors.Join(bad, err)
		} else {
			log("  ✓")
		}
	}
	if n == 0 {
		log("› " + core.T("nothing to repair", "onarılacak bir şey yok").In(locale))
	}
	if bad != nil {
		return core.Conflict(core.T("Not everything could be repaired. The log shows why.", "Her şey onarılamadı. Nedeni günlükte yazıyor.")).With(bad)
	}
	return nil
}

func (e *Engine) examine(ctx context.Context, sites []int64) []ail {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	parts := []func(context.Context) []ail{e.serviceAils, tunnelAils, e.webAils, portAils, diskAils, e.wallAils, clockAils, e.updateAils, swapAils, e.siteAils, e.adviceAils,
		func(ctx context.Context) []ail { return e.leftovers(ctx, sites) }, func(context.Context) []ail { return lost(sites) }}
	out := make([][]ail, len(parts))
	var all sync.WaitGroup
	for i, f := range parts {
		all.Go(func() { out[i] = f(ctx) })
	}
	all.Wait()
	return slices.Concat(out...)
}

// Services

func (e *Engine) serviceAils(ctx context.Context) (out []ail) {
	names := []string{}
	for _, s := range serviceNames {
		names = append(names, s[0])
	}
	units, err := unitStates(ctx, names)
	if err != nil {
		return nil
	}
	for i, s := range serviceNames {
		u, ok := units[s[0]]
		if !ok || i < 3 && s[0]+".service" != webUnit(front()) && u.Active != "failed" { // only one web server is in front
			continue
		}
		id, unit := "service:"+s[0], s[0]+".service"
		again := func(do string) func(context.Context, func(string)) error {
			return func(ctx context.Context, _ func(string)) error {
				_ = setStopped(s[0], false)
				_ = systemctl(ctx, "reset-failed", unit)
				return systemctl(ctx, do, unit)
			}
		}
		switch {
		case u.Active == "active" || u.Active == "activating" || u.Active == "reloading":
			if err := askService(ctx, s[0]); err != nil && !errors.Is(err, errNoPulse) && u.Active == "active" {
				a := ill(id, core.Sick, core.Tf("%s runs, but does not answer", "%s çalışıyor ama yanıt vermiyor", s[1]), core.T("Whoever needs it waits for nothing.", "Ona ihtiyaç duyan her şey boşuna bekler."))
				a.repair(core.Tf("Restarts %s.", "%s servisini yeniden başlatır.", s[1]), again("restart"))
				out = append(out, a)
				continue
			}
			out = append(out, well(id, core.Tf("%s runs", "%s çalışıyor", s[1])))
		case s[0] == "ssh": // a socket may start it when somebody comes
			if u.Active == "failed" {
				a := ill(id, core.Sick, core.T("SSH does not run", "SSH çalışmıyor"), core.T("Nobody can reach the command line of this server from outside.", "Sunucunun komut satırına dışarıdan kimse ulaşamaz."))
				a.repair(core.T("Starts SSH.", "SSH'yi başlatır."), again("start"))
				out = append(out, a)
			}
		case u.Active != "failed" && isStopped(s[0]):
			out = append(out, well(id, core.Tf("%s is off, as you wanted", "%s istediğiniz gibi kapalı", s[1])))
		default:
			a := ill(id, core.Sick, core.Tf("%s does not run", "%s çalışmıyor", s[1]), serviceWhy(s[0]))
			if log, _ := output(ctx, "journalctl", "-u", unit, "-n", "4", "-o", "cat", "--no-pager"); log != "" {
				a.Detail = short(log)
			}
			a.repair(core.Tf("Starts %s.", "%s servisini başlatır.", s[1]), again("start"))
			out = append(out, a)
		}
	}
	return out
}

// tunnelAils finds tunnels to Cloudflare that are set up and do not hold.
func tunnelAils(ctx context.Context) (out []ail) {
	keys, _ := filepath.Glob(brand.Etc + "/tunnels/*")
	for _, k := range keys {
		account := filepath.Base(k)
		t := tunnelOf(ctx, account)
		if !t.There || t.Up {
			continue
		}
		a := ill("tunnel:"+account, core.Sick, core.Tf("The tunnel of %s to Cloudflare is away", "%s hesabının Cloudflare tüneli kopuk", account), core.T("Sites that are reached through it do not open.", "Ona bağlı siteler açılmaz."))
		a.Detail = short(t.Why)
		a.repair(core.T("Starts the tunnel again.", "Tüneli yeniden başlatır."), func(ctx context.Context, _ func(string)) error {
			return systemctl(ctx, "restart", tunnelUnit(account))
		})
		out = append(out, a)
	}
	return out
}

func serviceWhy(name string) core.Text {
	switch name {
	case "nginx", brand.Bin + "-apache", "lsws":
		return core.T("Without it no website opens.", "O olmadan hiçbir site açılmaz.")
	case "mariadb", "postgresql":
		return core.T("Sites with a database show errors.", "Veritabanı kullanan siteler hata verir.")
	case "postfix", "dovecot", "rspamd":
		return core.T("E-mail does not come or go.", "E-posta gelmez ve gitmez.")
	case brand.Bin + "-webmail", brand.Bin + "-door":
		return core.T("Nobody can read mail in the browser. Phones and mail programs go on working.", "Tarayıcıda posta okunamaz. Telefonlar ve posta programları çalışmaya devam eder.")
	case "named":
		return core.T("Domains that use this server for DNS cannot be found.", "DNS için bu sunucuyu kullanan alan adları bulunamaz.")
	case "pure-ftpd":
		return core.T("Nobody can upload files over FTP.", "FTP ile kimse dosya yükleyemez.")
	case VPNName:
		return core.T("Devices do not reach the panel through its VPN.", "Cihazlar panele VPN'i üzerinden ulaşamaz.")
	}
	return core.T("Sites that use it become slow or show errors.", "Onu kullanan siteler yavaşlar ya da hata verir.")
}

func short(s string) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > 700 {
		return string(r[:700]) + "…"
	}
	return strings.TrimSpace(s)
}

// The web server

func (e *Engine) webAils(ctx context.Context) []ail {
	if !hasWeb(front()) {
		return nil
	}
	title := core.T("The settings of the web server are in order", "Web sunucusunun ayarları düzgün")
	err := testWeb(ctx)
	if err == nil {
		return []ail{well("web", title)}
	}
	a := ill("web", core.Sick, core.T("The settings of the web server are broken", "Web sunucusunun ayarları bozuk"),
		core.T("It goes on with the old ones, but does not come back after a restart, and changes to sites do not work.", "Eskileriyle çalışmaya devam eder ama yeniden başlayınca açılmaz; sitelerdeki değişiklikler de uygulanamaz."))
	var te *toolError
	if errors.As(err, &te) {
		a.Detail = short(te.said)
	} else {
		a.Detail = short(err.Error())
	}
	a.repair(core.T("Writes all files of the panel anew, tests them and only then uses them. If they are still refused, everything stays as it was.", "Panelin bütün dosyalarını yeniden yazar, dener ve ancak ondan sonra kullanır. Yine kabul edilmezse her şey olduğu gibi kalır."), e.rewriteWeb)
	return []ail{a}
}

// rewriteWeb writes everything the panel tells the web server again. Files of others are never touched.
func (e *Engine) rewriteWeb(ctx context.Context, log func(string)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	all, err := loadAll[core.Site]("sites")
	if err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	err = func() error {
		if err := errors.Join(certFor(0, []string{"localhost"}), writePages(), nginxMain(st)); err != nil {
			return err
		}
		if front() == "apache" {
			if err := apacheBase(st); err != nil {
				return err
			}
		}
		for i := range all {
			s := seen(all[i])
			if err := siteFolders(ctx, s, false); err != nil {
				log("  " + s.Domain + ": " + err.Error())
				continue
			}
			if err := errors.Join(certFor(s.ID, s.Names()), siteFiles(st, s)); err != nil {
				return err
			}
		}
		return testWeb(ctx)
	}()
	if err != nil {
		st.back()
		return err
	}
	for f := range st.changed {
		log("  " + f)
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	_ = systemctl(ctx, "reset-failed", webUnit(front()))
	return e.reloadWeb(ctx)
}

// Ports

var holder = regexp.MustCompile(`\(\("([^"]+)",pid=([0-9]+)`)

type listens struct {
	port int
	name string
	pid  int
}

// readPorts reads the lines of "ss -Hltnp".
func readPorts(s string) (out []listens) {
	for l := range strings.Lines(s) {
		f := strings.Fields(l)
		m := holder.FindStringSubmatch(l)
		if len(f) < 5 || m == nil {
			continue
		}
		at := f[3]
		p, err := strconv.Atoi(at[strings.LastIndexByte(at, ':')+1:])
		if err != nil || strings.HasPrefix(at, "127.") || strings.HasPrefix(at, "[::1]") {
			continue
		}
		pid, _ := strconv.Atoi(m[2])
		out = append(out, listens{p, m[1], pid})
	}
	return out
}

// unitOf finds the service a process belongs to.
func unitOf(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return ""
	}
	return filepath.Base(strings.TrimSpace(string(b)))
}

var reUnit = regexp.MustCompile(`^[A-Za-z0-9@._:-]+\.service$`)

func portAils(ctx context.Context) (out []ail) {
	s, err := output(ctx, "ss", "-Hltnp")
	if err != nil {
		return nil
	}
	list := readPorts(s)
	for _, w := range []struct {
		port  int
		title string
		units []string
		on    bool
	}{
		{80, serviceTitle(strings.TrimSuffix(webUnit(front()), ".service")), []string{webUnit(front())}, true},
		{443, serviceTitle(strings.TrimSuffix(webUnit(front()), ".service")), []string{webUnit(front())}, true},
		{25, "Postfix", []string{"postfix.service", "postfix@-.service"}, exists("/usr/sbin/postfix")},
	} {
		if !w.on {
			continue
		}
		for _, l := range list {
			unit := unitOf(l.pid)
			if l.port != w.port || unit == "" || slices.Contains(w.units, unit) {
				continue
			}
			a := ill(fmt.Sprintf("port:%d", w.port), core.Sick, core.Tf("Port %d belongs to %s and not to %s", "%d portunu %s kullanıyor, %s değil", w.port, l.name, w.title),
				core.Tf("Visitors and mail for this port reach the wrong program, and %s cannot start.", "Bu porta gelenler yanlış programa ulaşır ve %s başlayamaz.", w.title))
			a.Detail = unit
			if reUnit.MatchString(unit) && !strings.HasPrefix(unit, brand.Bin) && unit != "docker.service" && !strings.HasPrefix(unit, "user@") && !strings.HasPrefix(unit, "ssh") {
				a.Alone = true // somebody may have wanted it this way
				a.repair(core.Tf("Stops %s, keeps it from starting again and starts %s. Nothing is deleted.", "%s servisini durdurur, yeniden başlamasını engeller ve %s servisini başlatır. Hiçbir şey silinmez.", unit, w.title), func(ctx context.Context, _ func(string)) error {
					if err := systemctl(ctx, "disable", "--now", unit); err != nil {
						return err
					}
					_ = systemctl(ctx, "reset-failed", w.units[0])
					return systemctl(ctx, "restart", w.units[0])
				})
			}
			out = append(out, a)
			break
		}
	}
	if len(out) == 0 {
		out = append(out, well("ports", core.T("The web and mail ports belong to the right programs", "Web ve e-posta portları doğru programlarda")))
	}
	return out
}

// The disk

type space struct {
	path          string
	used, inodes  int // percent
	free, freeIno uint64
}

func spaces() (out []space) {
	seen := map[uint64]bool{}
	for _, p := range []string{"/", brand.Homes, "/var", "/var/lib", "/tmp"} {
		var st syscall.Stat_t
		var fs syscall.Statfs_t
		if syscall.Stat(p, &st) != nil || syscall.Statfs(p, &fs) != nil || fs.Blocks == 0 || seen[uint64(st.Dev)] {
			continue
		}
		seen[uint64(st.Dev)] = true
		s := space{path: p, used: int((uint64(fs.Blocks) - uint64(fs.Bavail)) * 100 / uint64(fs.Blocks)), free: uint64(fs.Bavail) * uint64(fs.Bsize)}
		if fs.Files > 0 {
			s.inodes = int((uint64(fs.Files) - uint64(fs.Ffree)) * 100 / uint64(fs.Files))
		}
		out = append(out, s)
	}
	return out
}

func diskAils(ctx context.Context) (out []ail) {
	for _, s := range spaces() {
		full, what := s.used, core.Tf("The disk is %d %% full: %s", "Disk %%%d dolu: %s", s.used, s.path)
		if s.inodes > full {
			full, what = s.inodes, core.Tf("The disk has room for few more files (%d %%): %s", "Diskte yeni dosyalara az yer kaldı (%%%d): %s", s.inodes, s.path)
		}
		if full < 90 {
			continue
		}
		a := ill("disk:"+s.path, core.Warn, what, core.T("A full disk stops databases, mail and backups.", "Dolu disk veritabanlarını, e-postayı ve yedekleri durdurur."))
		if full >= 97 {
			a.State = core.Sick
		}
		files, size := oldLogs()
		if n := junk(ctx) + size; n > 5<<20 {
			a.repair(core.Tf("Deletes downloaded packages and old logs of the system, about %d MB. Files, mail and backups of customers stay.", "İndirilmiş paketleri ve sistemin eski günlüklerini siler, yaklaşık %d MB. Müşterilerin dosyaları, e-postaları ve yedekleri kalır.", n>>20), func(ctx context.Context, log func(string)) error {
				err := run(ctx, "apt-get", "clean")
				err = errors.Join(err, run(ctx, "journalctl", "--rotate"), run(ctx, "journalctl", "--vacuum-size=50M"))
				for _, f := range files {
					err = errors.Join(err, os.Remove(f))
				}
				log(fmt.Sprintf("  %d", len(files)))
				return err
			})
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		out = append(out, well("disk", core.T("There is enough room on the disk", "Diskte yeterince yer var")))
	}
	return out
}

// junk is how much apt and the journal could give back.
func junk(ctx context.Context) (n int64) {
	for _, dir := range []string{"/var/cache/apt/archives", "/var/log/journal"} {
		if s, _ := output(ctx, "du", "-sk", dir); s != "" {
			kb, _ := strconv.ParseInt(strings.Fields(s)[0], 10, 64)
			if dir == "/var/log/journal" {
				kb = max(kb-50<<10, 0)
			}
			n += kb << 10
		}
	}
	return n
}

var reOldLog = regexp.MustCompile(`\.(gz|xz|old|[1-9][0-9]?)$`)

// oldLogs are logs that were put aside already. The ones of the sites stay: they belong to the customers.
func oldLogs() (files []string, size int64) {
	_ = filepath.WalkDir("/var/log", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // what cannot be read stays
		}
		if d.IsDir() && (p == brand.Log || p == "/var/log/journal") {
			return fs.SkipDir
		}
		if d.Type().IsRegular() && reOldLog.MatchString(p) {
			if st, err := d.Info(); err == nil {
				files, size = append(files, p), size+st.Size()
			}
		}
		return nil
	})
	return files, size
}

// Firewall, clock, updates and memory

func (e *Engine) wallAils(ctx context.Context) []ail {
	if !has("nft") {
		return nil
	}
	if run(ctx, "nft", "list", "table", "inet", "panel") == nil {
		return []ail{well("firewall", core.T("The firewall is loaded", "Güvenlik duvarı yüklü"))}
	}
	a := ill("firewall", core.Sick, core.T("The firewall is not loaded", "Güvenlik duvarı yüklü değil"), core.T("Blocked addresses get in, and customers' programs reach services that are not meant for them.", "Engellenen adresler girebilir ve müşterilerin programları kendilerine ait olmayan servislere ulaşabilir."))
	a.repair(core.T("Loads the saved rules again. SSH and the panel stay reachable.", "Kayıtlı kuralları yeniden yükler. SSH ve panel erişilebilir kalır."), func(ctx context.Context, _ func(string)) error { return e.raiseWall(ctx) })
	return []ail{a}
}

// contained tells whether this is a container. Its clock and its memory belong to the machine around it.
func contained(ctx context.Context) bool {
	return !has("systemd-detect-virt") || run(ctx, "systemd-detect-virt", "--container", "--quiet") == nil
}

func clockAils(ctx context.Context) []ail {
	if contained(ctx) {
		return nil
	}
	s, err := output(ctx, "timedatectl", "show", "-p", "NTP", "-p", "NTPSynchronized")
	if err != nil {
		return nil
	}
	if strings.Contains(s, "NTPSynchronized=yes") {
		return []ail{well("clock", core.T("The clock is right", "Saat doğru"))}
	}
	a := ill("clock", core.Warn, core.T("Nobody checks the clock of the server", "Sunucunun saatini kimse denetlemiyor"), core.T("With a wrong clock certificates, sign-in codes and e-mail fail.", "Saat yanlış olursa sertifikalar, giriş kodları ve e-posta çalışmaz."))
	if strings.Contains(s, "NTP=yes") {
		a.Title = core.T("The clock could not be compared yet", "Saat henüz karşılaştırılamadı")
	}
	a.repair(core.T("Turns on the time service of the system.", "Sistemin saat servisini açar."), func(ctx context.Context, log func(string)) error {
		if run(ctx, "timedatectl", "set-ntp", "true") != nil {
			if err := (cmd{name: "apt-get", args: []string{"install", "-y", "-q", "--no-install-recommends", "systemd-timesyncd"}, log: log}).run(ctx); err != nil {
				return err
			}
			if err := run(ctx, "timedatectl", "set-ntp", "true"); err != nil {
				return err
			}
		}
		return nil
	})
	return []ail{a}
}

func (e *Engine) updateAils(ctx context.Context) []ail {
	u, err := waiting(ctx)
	if err != nil {
		return nil
	}
	n := 0
	for _, x := range u.List {
		if x.Safety {
			n++
		}
	}
	if n == 0 {
		return []ail{well("updates", core.T("No security update is waiting", "Bekleyen güvenlik güncellemesi yok"))}
	}
	a := ill("updates", core.Warn, core.Tf("%d security updates are waiting", "%d güvenlik güncellemesi bekliyor", n), core.T("They close holes that others know already.", "Başkalarının zaten bildiği açıkları kapatırlar."))
	a.Alone = true // services restart, so somebody should choose the moment
	a.repair(core.T("Installs only the security updates. Services restart for a moment.", "Yalnızca güvenlik güncellemelerini kurar. Servisler kısa süre yeniden başlar."), func(ctx context.Context, log func(string)) error {
		_, err := e.ops["updates.install"](ctx, json.RawMessage(`{"safety":true}`), log)
		return err
	})
	return []ail{a}
}

const swapFile = "/swapfile"

func swapAils(ctx context.Context) []ail {
	m := memInfo()
	if m["MemTotal"] == 0 || m["MemTotal"] > 2200<<20 || contained(ctx) {
		return nil
	}
	if m["SwapTotal"] >= 200<<20 {
		return []ail{well("swap", core.T("The server has spare memory on the disk", "Sunucunun diskte yedek belleği var"))}
	}
	a := ill("swap", core.Warn, core.T("The server has little memory and nothing to fall back on", "Sunucunun belleği az ve yedeği yok"), core.T("When the memory is used up, the system ends programs, often the database.", "Bellek bitince sistem programları kapatır, çoğu zaman da veritabanını."))
	var st syscall.Statfs_t
	if syscall.Statfs("/", &st) == nil && uint64(st.Bavail)*uint64(st.Bsize) > 6<<30 && !exists(swapFile) {
		a.repair(core.T("Makes a file of 2 GB on the disk that serves as spare memory, also after a restart.", "Diskte, yeniden başlatınca da kalan 2 GB'lık bir yedek bellek dosyası oluşturur."), makeSwap)
	}
	return []ail{a}
}

func makeSwap(ctx context.Context, _ func(string)) error {
	f, err := os.OpenFile(swapFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	err = run(ctx, "dd", "if=/dev/zero", "of="+swapFile, "bs=1M", "count=2048", "conv=fsync", "status=none")
	if err == nil {
		err = run(ctx, "mkswap", swapFile)
	}
	if err == nil {
		err = run(ctx, "swapon", swapFile)
	}
	if err != nil {
		return errors.Join(err, os.Remove(swapFile))
	}
	tab, err := os.ReadFile("/etc/fstab")
	if err != nil || strings.Contains(string(tab), swapFile) {
		return err
	}
	_, err = write("/etc/fstab", strings.TrimRight(string(tab), "\n")+"\n"+swapFile+" none swap sw 0 0\n", 0o644)
	return err
}

// Sites

func siteID(id int64, what string) string { return "site:" + siteName(id) + ":" + what }

// siteAils looks at all sites. On a server with many of them the files are only looked at for a while.
func (e *Engine) siteAils(ctx context.Context) []ail {
	all, err := loadAll[core.Site]("sites")
	if err != nil {
		a := ill("sites", core.Sick, core.T("The panel cannot read its notes about the sites", "Panel siteler hakkındaki kayıtlarını okuyamıyor"), core.T("Until then no site can be changed.", "Düzelene kadar hiçbir site değiştirilemez."))
		a.Detail = short(err.Error())
		return []ail{a}
	}
	if len(all) == 0 {
		return nil
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := []ail{}
	for i := range all {
		if short.Err() != nil {
			break
		}
		for _, a := range e.examineSite(short, &all[i], 5000) {
			if a.State != core.Fine {
				out = append(out, a)
			}
		}
	}
	if len(out) == 0 {
		out = append(out, well("sites", core.T("Files, rights and programs of the sites are in order", "Sitelerin dosyaları, izinleri ve programları düzgün")))
	}
	return out
}

func (e *Engine) examineSite(ctx context.Context, s *core.Site, most int) (out []ail) {
	name := core.ShowDomain(s.Domain)
	put := func(a ail) {
		if a.Site = s.ID; s.ID >= core.Signposts {
			a.Site, a.Link = 0, fmt.Sprintf("/signin/%d", s.ID-core.Signposts)
		}
		out = append(out, a)
	}
	if n, there := needed(s); !there {
		a := ill(siteID(s.ID, "version"), core.Sick, core.Tf("%s: %s is not installed any more", "%s: %s artık kurulu değil", name, title(n)), core.T("Without it the site cannot start.", "O olmadan site başlayamaz."))
		a.repair(core.Tf("Installs %s again.", "%s sürümünü yeniden kurar.", title(n)), func(ctx context.Context, log func(string)) error {
			if err := e.install(ctx, n, log); err != nil {
				return err
			}
			return e.restartSite(ctx, s, log)
		})
		put(a)
	} else if (s.Kind == core.KindPHP || s.Kind.App()) && !s.Suspended && !s.App.Stopped {
		state, _ := output(ctx, "systemctl", "show", s.Unit(), "-p", "ActiveState", "--value")
		if state != "active" && state != "activating" && state != "reloading" {
			a := ill(siteID(s.ID, "program"), core.Sick, core.Tf("%s: its program does not run", "%s: programı çalışmıyor", name), core.T("Visitors see an error page.", "Ziyaretçiler hata sayfası görür."))
			a.Detail = short(strings.Join(plainLog(lastLines(siteLog(s.ID)+"/app.log", 5)), "\n"))
			a.Link = "/sites/" + siteName(s.ID) + "/logs"
			a.repair(core.T("Writes its settings anew and starts it.", "Ayarlarını yeniden yazar ve başlatır."), func(ctx context.Context, log func(string)) error {
				return e.restartSite(ctx, s, log)
			})
			put(a)
		}
	}
	if lacksIonCube(s) {
		a := ill(siteID(s.ID, "ioncube"), core.Warn, core.Tf("%s: ionCube is missing", "%s: ionCube eksik", name), core.T("Files that are encrypted with it do not run.", "Onunla şifrelenmiş dosyalar çalışmaz."))
		a.repair(core.T("Downloads it from its maker again.", "Yayıncısından yeniden indirir."), func(ctx context.Context, log func(string)) error {
			if err := installIonCube(ctx, s.PHP.Version); err != nil {
				return err
			}
			return e.restartSite(ctx, s, log)
		})
		put(a)
	}
	if s.Suspended {
		put(well(siteID(s.ID, "paused"), core.Tf("%s is paused", "%s duraklatılmış", name)))
		return out
	}
	if i := certInfo(s.ID); i == nil || time.Now().After(i.Until) {
		a := ill(siteID(s.ID, "cert"), core.Sick, core.Tf("%s: the certificate is missing or too old", "%s: sertifika eksik ya da süresi dolmuş", name), core.T("Browsers warn everybody who visits the site.", "Tarayıcılar siteyi açan herkesi uyarır."))
		a.Link = "/sites/" + siteName(s.ID) + "/ssl"
		if i == nil {
			a.repair(core.T("Puts a temporary one in place, so that the site answers. The panel then gets a real one.", "Site yanıt versin diye geçici bir sertifika koyar. Panel sonra gerçeğini alır."), func(ctx context.Context, _ func(string)) error {
				e.mu.Lock()
				defer e.mu.Unlock()
				if err := certFor(s.ID, s.Names()); err != nil {
					return err
				}
				return e.reloadWeb(ctx)
			})
		}
		put(a)
	}
	if s.Sign { // the account has moved: what lies here is only a copy
		put(well(siteID(s.ID, "moved"), core.Tf("%s leads to its new server", "%s yeni sunucusuna götürüyor", name)))
		return out
	}
	for _, a := range e.fileAils(ctx, s, name, most) {
		put(a)
	}
	if most > 5000 && len(out) == 0 { // somebody asks about this one site
		if r := peek.Page(ctx, here, peek.Question{Names: s.Names(), Path: "/"}); r.Why != "" || r.Code >= 500 {
			a := ill(siteID(s.ID, "page"), core.Sick, core.Tf("%s does not answer", "%s yanıt vermiyor", name), core.T("Visitors see an error page.", "Ziyaretçiler hata sayfası görür."))
			a.Detail, a.Link = short(strings.Join(lastLines(siteLog(s.ID)+"/error.log", 3), "\n")), "/sites/"+siteName(s.ID)+"/logs"
			if s.Kind == core.KindPHP || s.Kind.App() {
				a.repair(core.T("Writes its settings anew and starts its program again.", "Ayarlarını yeniden yazar ve programını yeniden başlatır."), func(ctx context.Context, log func(string)) error {
					return e.restartSite(ctx, s, log)
				})
			}
			put(a)
		} else if (r.Code == 403 && !s.Gate.StopsSelf("/", peek.Agent) || r.Code == 404) && (s.Kind == core.KindPHP || s.Kind == core.KindStatic) {
			a := ill(siteID(s.ID, "page"), core.Warn, core.Tf("%s: the first page answers with error %d", "%s: ilk sayfa %d hatasıyla yanıt veriyor", name, r.Code), core.T("Mostly there is no index.php or index.html in its folder, or the wrong folder is shown.", "Çoğu zaman klasöründe index.php ya da index.html yoktur ya da yanlış klasör gösteriliyordur."))
			a.Detail, a.Link = "sites/"+path.Join(s.Dir, s.Public), "/sites/"+siteName(s.ID)+"/settings"
			put(a)
		} else {
			put(well(siteID(s.ID, "page"), core.Tf("%s answers, and its files and rights are in order", "%s yanıt veriyor; dosyaları ve izinleri düzgün", name)))
		}
	}
	return out
}

func title(program string) string {
	kind, version, _ := strings.Cut(program, "-")
	name := map[string]string{"php": "PHP", "node": "Node.js", "python": "Python", "apache": "Apache", "openlitespeed": "OpenLiteSpeed", "litespeed": "LiteSpeed", "podman": "Podman"}[kind]
	return strings.TrimSpace(name + " " + version)
}

func (e *Engine) restartSite(ctx context.Context, s *core.Site, log func(string)) error {
	if s.Kind == core.KindContainer {
		return e.reviveContainer(ctx, s.ID, log)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now, err := siteByID(s.ID)
	if err != nil {
		return err
	}
	if err := e.applySite(ctx, now, log); err != nil {
		return err
	}
	return e.startUnit(ctx, seen(now), true, log)
}

// Leftovers

// lost are sites the panel knows and this server does not, after a bad restore for instance. The panel says it in its own
// words and sets them up again, because only it knows how they should be.
func lost(known []int64) (out []ail) {
	for _, id := range known {
		if !exists(statePath("sites", siteName(id))) {
			a := ill(core.LostSite+siteName(id), core.Sick, core.T("A site is missing on this server", "Bu sunucuda bir site eksik"), core.Text{})
			a.Site = id
			out = append(out, a)
		}
	}
	return out
}

var reNumber = regexp.MustCompile(`[0-9]+`)

// leftovers finds settings of sites that neither the engine nor the panel knows any more. Folders of customers and logs
// are not looked at.
func (e *Engine) leftovers(ctx context.Context, known []int64) []ail {
	if known == nil { // whoever asks does not say which sites there are, so nothing can be called a leftover
		return nil
	}
	left := map[int64]bool{}
	for _, g := range []string{brand.Etc + "/sites/*", brand.Etc + "/certs/*", brand.Etc + "/nginx/*.conf", brand.Etc + "/apache/sites/*.conf", "/etc/systemd/system/" + brand.Bin + "-site-*.service"} {
		files, _ := filepath.Glob(g)
		for _, f := range files {
			id, err := strconv.ParseInt(reNumber.FindString(filepath.Base(f)), 10, 64)
			if err == nil && id > 0 && !slices.Contains(known, id) && !exists(statePath("sites", siteName(id))) {
				left[id] = true
			}
		}
	}
	if len(left) == 0 {
		return []ail{well("leftovers", core.T("Nothing is left of deleted sites", "Silinen sitelerden kalan bir şey yok"))}
	}
	a := ill("leftovers", core.Warn, core.Tf("Settings of %d deleted sites are still there", "Silinen %d sitenin ayarları hâlâ duruyor", len(left)), core.T("They can get in the way of new sites and keep old programs running.", "Yeni sitelere engel olabilir ve eski programları çalışır tutabilirler."))
	a.repair(core.T("Removes these settings. Folders of customers are not touched.", "Bu ayarları kaldırır. Müşterilerin klasörlerine dokunmaz."), func(ctx context.Context, log func(string)) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		for id := range left {
			if exists(statePath("sites", siteName(id))) {
				continue
			}
			s := core.Site{ID: id}
			log("  " + s.Unit())
			_ = systemctl(ctx, "disable", "--now", s.Unit())
			endTest(ctx, id)
			if err := drop(append(webFiles(id), unitPath(&s), "/etc/tmpfiles.d/"+brand.Bin+"-"+siteName(id)+".conf")...); err != nil {
				return err
			}
			for _, d := range []string{siteEtc(id), siteRun(id), certDir(id), fmt.Sprintf("/var/cache/%s/%d", brand.Bin, id)} {
				if err := os.RemoveAll(d); err != nil {
					return err
				}
			}
		}
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
		if err := testWeb(ctx); err != nil {
			return err
		}
		return e.reloadWeb(ctx)
	})
	return []ail{a}
}
