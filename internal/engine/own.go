package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Programs that come straight from their makers. Debian and Ubuntu have no package of MySQL that fits beside MariaDB and
// none of MongoDB at all, so both live in a place of their own below brand.Opt, with their own user, unit, port and
// folder for the data. Every version has its folder; "current" points to the one that runs.

// maker is one of these programs.
type maker struct {
	name, title string
	port        int                                     // 0 for one that has no service
	need        uint64                                  // free space it wants, in bytes
	why         func() core.Text                        // says why it cannot be installed here, empty when it can
	find        func(ctx context.Context) (from, error) // looks for the newest version
	unpack      func(ctx context.Context, files []string, dir string) error
	packages    []string // of the system; "a|b" takes the one that is there
	before      func(e *Engine, ctx context.Context, log func(string)) error
	changed     func(name string) // told when another version, or none, is there now
	begin       func(ctx context.Context) error
	alive       func(ctx context.Context) error // answers when the program does
	held        func(ctx context.Context) ([]string, error)
}

// from is one version and where it is.
type from struct {
	version, url string
	sum          string // SHA-256, or
	sign, key    string // the address of the signature and the key it has to be made with
	also         []from // other files that belong to it
}

var makers = map[string]maker{}

func ownDir(name string) string       { return brand.Opt + "/" + name }
func ownBin(name, prog string) string { return ownDir(name) + "/current/bin/" + prog }
func ownUnit(name string) string      { return brand.Bin + "-" + name + ".service" }
func ownUser(name string) string      { return brand.Bin + "-" + name }
func ownData(name string) string      { return "/var/lib/" + brand.Bin + "-" + name }
func ownRun(name string) string       { return "/run/" + brand.Bin + "-" + name }
func ownEtc(name string) string       { return brand.Etc + "/" + name }

// ownVersion is the installed version, "" when there is none.
func ownVersion(name string) string {
	to, err := os.Readlink(ownDir(name) + "/current")
	if err != nil {
		return ""
	}
	return filepath.Base(to)
}

// install brings the newest version, or a newer one in the place of the one that is there.
func (m maker) install(e *Engine, ctx context.Context, log func(string)) error {
	if t := m.why(); t.EN != "" {
		return core.Conflict(t)
	}
	first := ownVersion(m.name) == ""
	if first && m.port != 0 && listens(m.port) {
		return core.Conflict(core.Tf("Another program already uses port %d on this server.", "Bu sunucuda %d portunu zaten başka bir program kullanıyor.", m.port))
	}
	f, err := m.find(ctx)
	if err != nil {
		return err
	}
	if f.version == ownVersion(m.name) {
		return nil
	}
	if err := e.systemPackages(ctx, log, m.packages); err != nil {
		return err
	}
	if m.before != nil {
		if err := m.before(e, ctx, log); err != nil {
			return err
		}
	}
	if err := bring(ctx, m, f, log); err != nil {
		return err
	}
	old := ownVersion(m.name)
	if m.port == 0 {
		log("› " + m.title + " " + f.version)
		err := link(ownDir(m.name)+"/current", f.version)
		if m.changed(m.name); err == nil && old != "" {
			err = os.RemoveAll(ownDir(m.name) + "/" + old)
		}
		return err
	}
	if first {
		if err := m.first(ctx, f.version, log); err != nil {
			_ = systemctl(context.WithoutCancel(ctx), "disable", "--now", ownUnit(m.name))
			_ = drop(ownDir(m.name) + "/current")
			_ = os.RemoveAll(ownData(m.name))
			return err
		}
		return nil
	}
	log("› " + m.title + " " + old + " → " + f.version)
	if err := m.swap(ctx, f.version); err != nil {
		slog.Error("the new version does not run", "program", m.name, "version", f.version, "err", err)
		if back := m.swap(context.WithoutCancel(ctx), old); back != nil {
			return errors.Join(err, back)
		}
		_ = os.RemoveAll(ownDir(m.name) + "/" + f.version)
		return core.Conflict(core.Tf("%s %s did not start here, so %s runs again.", "%s %s burada başlamadı, %s yeniden çalışıyor.", m.title, f.version, old)).With(err)
	}
	return os.RemoveAll(ownDir(m.name) + "/" + old)
}

func (m maker) first(ctx context.Context, version string, log func(string)) error {
	log("› " + m.title + " " + version)
	if _, err := user.Lookup(ownUser(m.name)); err != nil {
		if err := run(ctx, "useradd", "--system", "--user-group", "--home-dir", ownData(m.name), "--no-create-home", "--shell", "/usr/sbin/nologin", ownUser(m.name)); err != nil {
			return err
		}
	}
	if err := run(ctx, "install", "-d", "-o", ownUser(m.name), "-g", ownUser(m.name), "-m", "0700", ownData(m.name)); err != nil {
		return err
	}
	if err := link(ownDir(m.name)+"/current", version); err != nil {
		return err
	}
	if err := m.begin(ctx); err != nil {
		return err
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", "--now", ownUnit(m.name)); err != nil {
		return err
	}
	return m.wait(ctx)
}

func (m maker) swap(ctx context.Context, version string) error {
	if err := systemctl(ctx, "stop", ownUnit(m.name)); err != nil {
		return err
	}
	if err := link(ownDir(m.name)+"/current", version); err != nil {
		return err
	}
	if err := systemctl(ctx, "start", ownUnit(m.name)); err != nil {
		return err
	}
	return m.wait(ctx)
}

// wait gives a database time to start. After an update it may have to go through its files first.
func (m maker) wait(ctx context.Context) error {
	var err error
	for range 180 {
		if err = m.alive(ctx); err == nil {
			return nil
		}
		if s, _ := output(ctx, "systemctl", "is-failed", ownUnit(m.name)); s == "failed" {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("%s does not answer: %w", m.title, err)
}

func (m maker) remove(ctx context.Context) error {
	if ownVersion(m.name) == "" {
		return core.ErrNotFound
	}
	if m.port == 0 {
		err := os.RemoveAll(ownDir(m.name))
		m.changed(m.name)
		return err
	}
	names, err := m.held(ctx)
	if err != nil {
		return core.Conflict(core.Tf("%s does not say what it holds, so nothing was removed.", "%s içinde ne olduğunu söylemiyor, bu yüzden hiçbir şey kaldırılmadı.", m.title)).With(err)
	}
	if len(names) > 0 {
		return core.Conflict(core.Tf("There are still %d databases in it. Delete them first.", "İçinde hâlâ %d veritabanı var. Önce onları silin.", len(names)))
	}
	if err := systemctl(ctx, "disable", "--now", ownUnit(m.name)); err != nil {
		return err
	}
	if err := drop("/etc/systemd/system/" + ownUnit(m.name)); err != nil {
		return err
	}
	for _, d := range []string{ownDir(m.name), ownData(m.name), ownEtc(m.name)} {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	return systemctl(ctx, "daemon-reload")
}

func listens(port int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// link points a name somewhere else at once.
func link(path, to string) error {
	tmp := path + ".new"
	_ = os.Remove(tmp)
	if err := os.Symlink(to, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// systemPackages installs packages of the system. "libaio1t64|libaio1" names one package that has two names.
func (e *Engine) systemPackages(ctx context.Context, log func(string), names []string) error {
	args := []string{"install", "--no-install-recommends"}
	for _, n := range names {
		for _, one := range strings.Split(n, "|") {
			if s, _ := output(ctx, "apt-cache", "pkgnames", one); slices.Contains(strings.Fields(s), one) {
				args = append(args, one)
				break
			}
		}
	}
	if len(args) == 2 {
		return nil
	}
	return e.aptGet(ctx, log, args...)
}

var bigWeb = &http.Client{Timeout: 2 * time.Hour}

// bring downloads a version, proves that it is from its maker and puts it into its folder.
func bring(ctx context.Context, m maker, f from, log func(string)) error {
	dir := ownDir(m.name)
	if !reOwnVersion.MatchString(f.version) {
		return fmt.Errorf("%q is not a version", f.version)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err == nil && uint64(st.Bavail)*uint64(st.Bsize) < m.need {
		return core.Conflict(core.Tf("%s needs %d MB of free space for this.", "%s bunun için %d MB boş alan istiyor.", m.title, m.need>>20))
	}
	tmp, err := os.MkdirTemp(dir, ".new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	paths := []string{}
	for i, one := range append([]from{f}, f.also...) {
		p := fmt.Sprintf("%s/archive%d", tmp, i)
		if err := download(ctx, one, p, log); err != nil {
			return err
		}
		paths = append(paths, p)
	}
	files := tmp + "/files"
	if err := os.Mkdir(files, 0o755); err != nil {
		return err
	}
	if err := m.unpack(ctx, paths, files); err != nil {
		return err
	}
	to := dir + "/" + f.version
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return os.Rename(files, to)
}

// download gets one file and proves that it is the one its maker published.
func download(ctx context.Context, f from, to string, log func(string)) error {
	log("› " + f.url)
	sum, err := fetchFile(ctx, f.url, to, 2<<30, log)
	if err != nil {
		return err
	}
	bad := &core.Error{Status: 502, Code: "checksum", Msg: core.Tf("%s is not the file its maker published. Nothing was installed.", "%s, yayıncısının yayımladığı dosya değil. Hiçbir şey kurulmadı.", f.url)}
	switch {
	case f.sum != "":
		if sum != strings.ToLower(f.sum) {
			return bad
		}
	case f.sign != "" && f.key != "":
		sign, err := fetch(ctx, f.sign, 64<<10)
		if err != nil {
			return err
		}
		if err := errors.Join(os.WriteFile(to+".sign", sign, 0o600), os.WriteFile(to+".key", []byte(f.key), 0o600)); err != nil {
			return err
		}
		if err := run(ctx, "gpgv", "--keyring", to+".key", to+".sign", to); err != nil {
			return bad.With(err)
		}
	default:
		return bad
	}
	return nil
}

var reOwnVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)

// fetchFile downloads something large straight to the disk and returns its SHA-256.
func fetchFile(ctx context.Context, url, to string, most int64, log func(string)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "hosting-panel")
	res, err := bigWeb.Do(req)
	if err != nil {
		return "", away(url, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", away(url, fmt.Errorf("status %d", res.StatusCode))
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	w := newSummer(f, res.ContentLength, log)
	n, err := io.Copy(w, io.LimitReader(res.Body, most+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return "", away(url, err)
	}
	if n > most {
		return "", away(url, fmt.Errorf("larger than %d bytes", most))
	}
	return w.sum(), nil
}

// arch is the name makers use for the processor of this machine.
func arch() string {
	return map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
}

// cpuCan looks for an ability of the processor, such as avx.
func cpuCan(what string) bool {
	b, _ := os.ReadFile("/proc/cpuinfo")
	for l := range strings.Lines(string(b)) {
		k, v, _ := strings.Cut(l, ":")
		if k = strings.TrimSpace(k); k == "flags" || k == "Features" {
			return slices.Contains(strings.Fields(v), what)
		}
	}
	return false
}

// installMaker is the "after" of these programs in the list.
func installMaker(name string) func(*Engine, context.Context, func(string)) error {
	return func(e *Engine, ctx context.Context, log func(string)) error {
		ownLock.Lock()
		defer ownLock.Unlock()
		return makers[name].install(e, ctx, log)
	}
}

func takeAway(ctx context.Context, name string) error {
	ownLock.Lock()
	defer ownLock.Unlock()
	if m, ok := makers[name]; ok {
		return m.remove(ctx)
	}
	return core.ErrNotFound
}

var ownLock sync.Mutex // one of these programs is installed or taken away at a time

// Newer versions

const newsFile = "newer"

// lookForNews remembers which of these programs have a newer version. The list of updates shows them.
func (e *Engine) lookForNews(ctx context.Context) {
	news := map[string]string{}
	for name, m := range makers {
		if ownVersion(name) == "" {
			continue
		}
		f, err := m.find(ctx)
		if err != nil {
			slog.Warn("no answer about newer versions", "program", name, "err", err)
			continue
		}
		if newer(f.version, ownVersion(name)) > 0 {
			news[name] = f.version
		}
	}
	if err := save("own", newsFile, news); err != nil {
		slog.Error("newer versions not kept", "err", err)
	}
}

// ownUpdates are the programs from their makers that have a newer version. They get only versions of the series that is
// installed, and those are corrections, so they count as security updates.
func ownUpdates() (out []Update) {
	news, _ := load[map[string]string]("own", newsFile)
	for name, to := range news {
		if now := ownVersion(name); now != "" && newer(to, now) > 0 {
			out = append(out, Update{Name: name, From: now, To: to, Safety: true})
		}
	}
	return out
}

func (e *Engine) installOwnUpdates(ctx context.Context, log func(string)) error {
	var bad error
	for _, u := range ownUpdates() {
		if err := installMaker(u.Name)(e, ctx, log); err != nil {
			log(core.AsError(err).Msg.EN)
			bad = errors.Join(bad, err)
		}
	}
	return bad
}

// ownNews runs once a day. At night it installs what it finds when security updates install themselves.
func (e *Engine) ownNews(ctx context.Context) {
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	day := ""
	for {
		if now := time.Now(); now.Hour() == 4 && now.Format(time.DateOnly) != day {
			day = now.Format(time.DateOnly)
			e.lookForNews(ctx)
			if u, err := waiting(ctx); err == nil && u.Auto {
				if err := e.installOwnUpdates(ctx, func(s string) { slog.Info("update", "said", s) }); err != nil {
					slog.Error("an update did not work", "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func jsonAt(ctx context.Context, url string, to any) error {
	raw, err := fetch(ctx, url, 20<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, to); err != nil {
		return away(url, err)
	}
	return nil
}
