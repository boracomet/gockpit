package engine

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/template"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
	"github.com/boracomet/gockpit/internal/wire"
)

var acmeDir = brand.Lib + "-acme"

func siteDir(s *core.Site) string {
	if s.ID <= 0 { // a door has no files, but some web servers want to see a folder
		return brand.Etc + "/pages"
	}
	return filepath.Join(home(s.Account), "sites", s.Dir)
}
func siteEtc(id int64) string   { return fmt.Sprintf("%s/sites/%d", brand.Etc, id) }
func siteRun(id int64) string   { return fmt.Sprintf("%s/site-%d", brand.Run, id) }
func siteLog(id int64) string   { return fmt.Sprintf("%s/%d", brand.Log, id) }
func siteNginx(id int64) string { return fmt.Sprintf("%s/nginx/%d.conf", brand.Etc, id) }
func certDir(id int64) string   { return fmt.Sprintf("%s/certs/%d", brand.Etc, id) }
func webFiles(id int64) []string {
	return []string{siteNginx(id), fmt.Sprintf("%s/apache/sites/%d.conf", brand.Etc, id)}
}
func unitPath(s *core.Site) string { return "/etc/systemd/system/" + s.Unit() }
func siteName(id int64) string     { return strconv.FormatInt(id, 10) }

func v6() bool {
	b, err := os.ReadFile("/proc/net/if_inet6")
	return err == nil && len(b) > 0
}

// newNginx tells whether http2 is a line of its own, as since 1.25.1.
var newNginx = sync.OnceValue(func() bool {
	b, _ := exec.Command("nginx", "-v").CombinedOutput()
	_, v, _ := strings.Cut(string(b), "nginx/")
	v, _, _ = strings.Cut(strings.TrimSpace(v), " ")
	return newer(v, "1.25.1") >= 0
})

func render(t *template.Template, data any) (string, error) {
	var b strings.Builder
	err := t.Execute(&b, data)
	return b.String(), err
}

// steps remembers what every file held before, so a change that does not work can be taken back completely.
type steps struct {
	undo    []func()
	changed map[string]bool
	after   []string // folders to delete once the change stands
	lands   string   // which networks of countries are written already
}

func (s *steps) put(path, content string, mode os.FileMode) error {
	return s.putFor(path, content, mode, 0)
}

// putFor writes a file only root and a group may read: what one customer has set is nothing for the others.
func (s *steps) putFor(path, content string, mode os.FileMode, gid int) error {
	old, err := os.ReadFile(path)
	was := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	oldMode := mode
	if st, err := os.Stat(path); err == nil {
		oldMode = st.Mode().Perm()
	}
	changed, err := writeFor(path, content, mode, gid)
	if err != nil {
		return err
	}
	if changed {
		s.changed[path] = true
		s.undo = append(s.undo, func() {
			if was {
				_, _ = writeFor(path, string(old), oldMode, gid)
			} else {
				_ = os.Remove(path)
			}
		})
	}
	return nil
}

// programs counts the changed files that concern the program of a site and not only the web server.
func (s *steps) programs() (n int) {
	for f := range s.changed {
		if !strings.HasPrefix(f, brand.Etc+"/nginx/") && !strings.HasPrefix(f, "/etc/nginx/") && !strings.HasPrefix(f, brand.Etc+"/apache/") && !strings.HasPrefix(f, brand.Etc+"/litespeed/") && !strings.HasPrefix(f, lsRoot) && !strings.HasSuffix(f, "/litespeed.conf") {
			n++
		}
	}
	return n
}

func (s *steps) back() {
	for _, f := range slices.Backward(s.undo) {
		f()
	}
}

func (e *Engine) sites() {
	add(e, "site.apply", func(ctx context.Context, in core.Site, log func(string)) (any, error) {
		if crated(&in) {
			return nil, e.applyContainer(ctx, in, log)
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, e.applySite(ctx, in, log)
	})
	add(e, "site.last", func(context.Context, struct{}, func(string)) (any, error) {
		all, err := loadAll[core.Site]("sites")
		last := int64(0)
		for _, s := range all {
			if s.ID < core.Signposts {
				last = max(last, s.ID)
			}
		}
		return last, err
	})
	add(e, "site.remove", func(ctx context.Context, in struct {
		ID    int64
		Files bool
	}, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, e.removeSite(ctx, in.ID, in.Files)
	})
	add(e, "site.state", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		out := struct {
			State  string         `json:"state"` // active, failed, inactive or "" when nothing runs
			Memory int64          `json:"memory"`
			Cert   *core.CertInfo `json:"cert"`
			Rules  string         `json:"rules,omitempty"` // why the last change of the .htaccess file is not in place
			Test   *Test          `json:"test,omitempty"`
			Small  *Pictures      `json:"pictures,omitempty"`
			Image  *core.Running  `json:"image,omitempty"`
		}{Image: running(&s), Cert: certInfo(in.ID), Rules: e.follows.trouble(in.ID), Test: testOf(in.ID), Small: e.picturesNow(&s)}
		if s.Kind == core.KindPHP || s.Kind.App() {
			out.State, _ = output(ctx, "systemctl", "show", s.Unit(), "-p", "ActiveState", "--value")
			m, _ := output(ctx, "systemctl", "show", s.Unit(), "-p", "MemoryCurrent", "--value")
			out.Memory, _ = strconv.ParseInt(m, 10, 64)
		}
		return out, nil
	})
	add(e, "site.look", func(ctx context.Context, in []core.Look, _ func(string)) (any, error) { return lookAt(ctx, in) })
	add(e, "site.do", func(ctx context.Context, in struct {
		ID int64
		Do string
	}, log func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		if in.Do == "purge" {
			return nil, clearCache(ctx, s.ID)
		}
		if in.Do != "restart" || s.Suspended || s.App.Stopped || (s.Kind != core.KindPHP && !s.Kind.App()) {
			return nil, core.Conflict(core.T("There is nothing to restart here.", "Burada yeniden başlatılacak bir şey yok."))
		}
		return nil, e.startUnit(ctx, &s, true, log)
	})
	add(e, "site.run", func(ctx context.Context, in struct {
		ID      int64
		Command string
		Script  string // several lines, for the programs the panel knows how to install
		Input   string // secrets travel over the input, because everybody can read arguments
		Fresh   bool   // take the first page away
	}, log func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		if in.Script != "" {
			if len(in.Script) > 64<<10 {
				return nil, core.ErrDenied
			}
			if in.Fresh {
				if err := dropStarter(&s); err != nil {
					return nil, err
				}
			}
			return nil, runAs(ctx, &s, in.Script, strings.NewReader(in.Input), nil, log)
		}
		if in.Command, err = core.Line("command", in.Command, 4000); err != nil || in.Command == "" {
			return nil, core.Bad("command", core.T("Write a command in one line.", "Tek satırlık bir komut yazın."))
		}
		return nil, runAs(ctx, &s, in.Command, nil, nil, log)
	})
	add(e, "site.deploy", func(ctx context.Context, in struct{ ID int64 }, log func(string)) (any, error) {
		return e.deploy(ctx, in.ID, log)
	})
	add(e, "site.key", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		return deployKey(ctx, &s)
	})
	add(e, "site.logs", func(ctx context.Context, in struct {
		ID    int64
		Which string
		Lines int
	}, _ func(string)) (any, error) {
		if _, err := siteByID(in.ID); err != nil {
			return nil, err
		}
		if !slices.Contains([]string{"access", "error", "app", "cron"}, in.Which) {
			return nil, core.ErrNotFound
		}
		return plainLog(lastLines(siteLog(in.ID)+"/"+in.Which+".log", min(max(in.Lines, 1), 2000))), nil
	})
	add(e, "site.stats", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		if _, err := siteByID(in.ID); err != nil {
			return nil, err
		}
		return siteStats(in.ID)
	})
	add(e, "site.traffic", func(ctx context.Context, in struct{ Since string }, _ func(string)) (any, error) {
		return traffic(ctx, in.Since)
	})
	add(e, "cert.put", func(ctx context.Context, in struct {
		ID        int64
		Cert, Key string
	}, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		return nil, e.putCert(ctx, &s, in.Cert, in.Key)
	})
	add(e, "acme.put", func(ctx context.Context, in struct{ Token, Value string }, _ func(string)) (any, error) {
		if in.Token == "" || strings.ContainsFunc(in.Token+in.Value, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
		}) || strings.Contains(in.Token, ".") {
			return nil, core.ErrDenied
		}
		path := filepath.Join(acmeDir, ".well-known/acme-challenge", in.Token)
		if in.Value == "" {
			return nil, drop(path)
		}
		_, err := write(path, in.Value, 0o644)
		return nil, err
	})
}

func siteByID(id int64) (core.Site, error) { return load[core.Site]("sites", siteName(id)) }

// needed is the first program that a site cannot run without and that is not there.
func needed(s *core.Site) (name string, there bool) {
	switch s.Kind {
	case core.KindPHP:
		if s.Apache() && !exists("/usr/sbin/apache2") {
			return "apache", false
		}
		if s.LiteSpeed() && !hasWeb(s.Web) {
			return s.Web, false
		}
		return "php-" + s.PHP.Version, exists("/usr/sbin/php-fpm" + s.PHP.Version)
	case core.KindNode:
		return "node-" + s.App.Version, exists(nodeDir(s.App.Version))
	case core.KindPython:
		return "python-" + s.App.Version, pythonBin(s.App.Version) != ""
	case core.KindContainer:
		return "podman", exists(podman) && exists("/usr/bin/slirp4netns")
	}
	return "", true
}

func (e *Engine) applySite(ctx context.Context, s core.Site, log func(string)) (err error) {
	if err := s.Clean(); err != nil {
		return err
	}
	if _, err := owned(s.Account); err != nil {
		return err
	}
	if s.App.Port == 0 && s.ID < core.Signposts { // nothing ever listens behind a signpost
		s.App.Port = int(20000 + s.ID%40000)
	}
	old, oldErr := siteByID(s.ID)
	if oldErr == nil && (old.Account != s.Account || old.Dir != s.Dir) {
		return core.Conflict(core.T("The folder of a site cannot change.", "Bir sitenin klasörü değiştirilemez."))
	}
	others, err := loadAll[core.Site]("sites")
	if err != nil {
		return err
	}
	for _, o := range others {
		if o.ID == s.ID {
			continue
		}
		for _, n := range s.Names() {
			if slices.Contains(o.Names(), n) {
				return core.Conflict(core.Tf("%s already belongs to another site.", "%s zaten başka bir siteye ait.", core.ShowDomain(n)))
			}
		}
		if o.Account == s.Account && o.Dir == s.Dir {
			return core.Conflict(core.T("Another site uses this folder.", "Bu klasörü başka bir site kullanıyor."))
		}
		if o.App.Port == s.App.Port && s.ID < core.Signposts {
			return core.Conflict(core.Tf("Port %d is taken by another site.", "%d portunu başka bir site kullanıyor.", s.App.Port))
		}
	}
	want := s.Web
	s.Web = seen(s).Web
	for range 2 { // a web server, and what runs behind it
		if name, there := needed(&s); !there {
			log("› " + name)
			if err := e.install(ctx, name, log); err != nil {
				return err
			}
		}
	}
	if lacksIonCube(&s) {
		log("› ionCube")
		if err := installIonCube(ctx, s.PHP.Version); err != nil { // their server is slow at times, and that is no reason to have no site
			log("  " + core.AsError(err).Msg.EN + " The site runs without it for now, and its encrypted files do not. Save its settings again to try once more.")
		}
	}
	if s.Pictures && (oldErr != nil || !old.Pictures) {
		if err := copiesFree(&s); err != nil {
			return err
		}
	}
	if s.Pictures && !exists(pictures.Encoders["webp"]) {
		log("› " + pictures.Encoders["webp"])
		if err := e.install(ctx, "pictures", log); err != nil {
			return err
		}
	}
	if err := e.needLands(ctx, &s, log); err != nil {
		return err
	}
	if err := siteFolders(ctx, &s, oldErr != nil); err != nil {
		return err
	}
	if err := certFor(s.ID, s.Names()); err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	defer func() {
		if err != nil {
			st.back()
			if oldErr != nil {
				forget(ctx, &s)
			}
			_ = systemctl(ctx, "daemon-reload")
		}
	}()
	if err := siteFiles(st, &s); err != nil {
		return err
	}
	if len(st.changed) > 0 {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	if s.Kind == core.KindPython {
		if err := virtualEnv(ctx, &s, log); err != nil {
			return err
		}
	}
	if s.Kind == core.KindPHP || s.Kind.App() {
		if s.Suspended || s.App.Stopped {
			if err := systemctl(ctx, "disable", "--now", s.Unit()); err != nil {
				return err
			}
		} else if err := e.startUnit(ctx, &s, st.programs() > 0, log); err != nil {
			return err
		}
	} else if exists(unitPath(&s)) {
		_ = systemctl(ctx, "disable", "--now", s.Unit())
		if err := drop(unitPath(&s)); err != nil {
			return err
		}
	}
	if err := testWeb(ctx); err != nil {
		return core.Conflict(core.T("The web server refused these settings, so nothing was changed.", "Web sunucusu bu ayarları kabul etmedi, bu yüzden hiçbir şey değiştirilmedi.")).With(err)
	}
	if s.Suspended || oldErr == nil && !slices.Equal(old.Names(), s.Names()) {
		endTest(ctx, s.ID) // it was made for the old names
	}
	s.Web = want
	if err := save("sites", siteName(s.ID), s); err != nil {
		return err
	}
	e.follows.set(&s)
	if oldErr == nil && old.Pictures && (!s.Pictures || old.Public != s.Public) {
		if err := e.dropPictures(ctx, &s); err != nil {
			slog.Error("copies of pictures not taken away", "site", s.Domain, "err", err)
		}
	}
	e.albums.watch(&s)
	if err := e.moveDoors(ctx); err != nil { // the site may use a name that mail had
		return err
	}
	return e.reloadWeb(ctx)
}

// Refresh writes the files of all sites again after an update of the engine. Only what differs is started anew.
func (e *Engine) Refresh(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if exists(brand.Etc + "/pages") { // a new version may bring new ones
		if err := writePages(); err != nil {
			slog.Error("pages not refreshed", "err", err)
		}
	}
	e.refresh(ctx, func(core.Site) bool { return true })
	have, _ := loadAll[caches]("caches")
	for _, c := range have {
		if a, err := owned(c.Account); err == nil && !a.Suspended {
			_ = followCaches(ctx, a)
		}
	}
}

func (e *Engine) refresh(ctx context.Context, which func(core.Site) bool) {
	if err := shutBase(); err != nil {
		slog.Error("settings and logs stay open to customers", "err", err)
	}
	all, err := loadAll[core.Site]("sites")
	all = slices.DeleteFunc(all, func(s core.Site) bool { return !which(s) })
	if err != nil || len(all) == 0 {
		return
	}
	st := &steps{changed: map[string]bool{}}
	if waf := brand.Etc + "/modsecurity.conf"; exists(waf) {
		if err := st.put(waf, wafRules, 0o644); err != nil {
			slog.Error("rules against attacks not refreshed", "err", err)
		}
	}
	var again []core.Site
	for _, s := range all {
		e.follows.set(&s)
		e.albums.watch(&s)
		before := st.programs()
		s = *seen(s)
		if err := siteFiles(st, &s); err != nil {
			slog.Error("site not refreshed", "site", s.Domain, "err", err)
			continue
		}
		if st.programs() > before && (s.Kind == core.KindPHP || s.Kind.App()) && !s.Suspended && !s.App.Stopped {
			again = append(again, s)
		}
	}
	if len(st.undo) == 0 {
		return
	}
	if err := testWeb(ctx); err != nil {
		slog.Error("the new version writes settings the web server refuses; the old ones stay", "err", err)
		st.back()
		return
	}
	_ = systemctl(ctx, "daemon-reload")
	_ = e.reloadWeb(ctx)
	for _, s := range again {
		if err := e.startUnit(ctx, &s, true, quiet); err != nil {
			slog.Error("site not started again", "site", s.Domain, "err", err)
		}
	}
	slog.Info("settings refreshed", "sites", len(all), "started again", len(again))
}

// startUnit starts the program of a site and looks whether it stays up.
func (e *Engine) startUnit(ctx context.Context, s *core.Site, again bool, log func(string)) error {
	do := "start"
	if again {
		do = "restart"
	}
	if err := systemctl(ctx, "enable", s.Unit()); err != nil {
		return err
	}
	_ = systemctl(ctx, "reset-failed", s.Unit())
	err := systemctl(ctx, do, s.Unit())
	if err == nil && s.Kind.App() && (s.App.Start != "" || s.Kind == core.KindContainer) { // without a command there is nothing yet that could run
		// An app that ends at once is not started. Its site stays, so the customer can upload the missing files.
		time.Sleep(700 * time.Millisecond)
		if state, _ := output(ctx, "systemctl", "is-active", s.Unit()); state != "active" {
			log(core.T("The app does not stay running yet. Look at its log.", "Uygulama henüz ayakta kalmıyor. Günlüğüne bakın.").EN)
		}
		return nil
	}
	if err != nil {
		if s.Kind.App() {
			return nil
		}
		why := strings.Join(lastLines(siteLog(s.ID)+"/app.log", 5), "\n")
		log(why)
		return core.Conflict(core.T("PHP does not start with these settings, so nothing was changed.", "PHP bu ayarlarla başlamıyor, bu yüzden hiçbir şey değiştirilmedi.")).With(fmt.Errorf("%w: %s", err, why))
	}
	return nil
}

// letWebIn opens a folder that was there before its site, from a backup or made by hand, to the web server.
func letWebIn(root *os.Root, dir string, uid, web int) error {
	f, err := root.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil // a link, for instance: what follows says what is wrong with it
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	who, ok := st.Sys().(*syscall.Stat_t)
	if !ok || int(who.Uid) != uid || int(who.Gid) == web && st.Mode()&0o010 != 0 {
		return nil
	}
	return errors.Join(f.Chown(-1, web), f.Chmod(st.Mode().Perm()|0o010))
}

// siteFolders makes the folders of a site. Those below the customer's own folder are made as the customer.
func siteFolders(ctx context.Context, s *core.Site, first bool) error {
	uid, gid, err := idsOf(s.Account)
	if err != nil {
		return err
	}
	web, err := webGroup()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(home(s.Account) + "/sites")
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(s.Dir, 0o710); err == nil {
		if err := errors.Join(root.Lchown(s.Dir, uid, web), root.Chmod(s.Dir, 0o710)); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	} else if err := letWebIn(root, s.Dir, uid, web); err != nil {
		return err
	}
	for _, d := range []string{s.Dir + "/.home", s.Dir + "/" + s.Public} {
		if err := mkdirAll(root, d, uid, gid); err != nil {
			return err
		}
	}
	if s.Public == "." { // the web server also has to read the folder to find its first page
		st, err := root.Stat(s.Dir)
		if err == nil && st.Mode()&0o040 == 0 {
			err = root.Chmod(s.Dir, st.Mode().Perm()|0o040)
		}
		if err != nil {
			return err
		}
	}
	if first {
		if err := starter(root, s, uid, gid); err != nil {
			return err
		}
	}
	log := siteLog(s.ID)
	if err := errors.Join(os.MkdirAll(log, 0o751), os.Chmod(log, 0o751), os.MkdirAll(siteEtc(s.ID), 0o755)); err != nil {
		return err
	}
	f, err := os.OpenFile(log+"/app.log", os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chown(uid, gid); err != nil {
		return err
	}
	if _, err := write("/etc/tmpfiles.d/"+brand.Bin+"-"+siteName(s.ID)+".conf", fmt.Sprintf("d %s 0710 %s www-data -\n", siteRun(s.ID), s.Account), 0o644); err != nil {
		return err
	}
	return run(ctx, "systemd-tmpfiles", "--create", "/etc/tmpfiles.d/"+brand.Bin+"-"+siteName(s.ID)+".conf")
}

// mkdirAll makes folders below root and gives the new ones to the customer.
func mkdirAll(root *os.Root, dir string, uid, gid int) error {
	at := ""
	for part := range strings.SplitSeq(dir, "/") {
		at = filepath.Join(at, part)
		if err := root.Mkdir(at, 0o755); err == nil {
			if err := root.Lchown(at, uid, gid); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

// starter puts a first page or a tiny app into an empty site, so that it answers from the first second on.
func starter(root *os.Root, s *core.Site, uid, gid int) error {
	name, content := starterFile(s)
	if name == "" {
		return nil
	}
	f, err := root.OpenFile(s.Dir+"/"+name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		return err
	}
	return f.Chown(uid, gid)
}

func starterFile(s *core.Site) (name, content string) {
	page := strings.ReplaceAll(pages["welcome.html"], "{{domain}}", core.ShowDomain(s.Domain))
	switch s.Kind {
	case core.KindPHP, core.KindStatic:
		return s.Public + "/index.html", page
	case core.KindNode:
		return "server.js", strings.ReplaceAll(nodeStarter, "{{page}}", strconv.Quote(page))
	case core.KindPython:
		return "app.py", strings.ReplaceAll(pythonStarter, "{{page}}", strconv.QuoteToASCII(page))
	}
	return "", ""
}

const nodeStarter = `// Your app starts here. Replace this file with your own code.
const page = {{page}};
require("node:http").createServer((req, res) => {
  res.setHeader("Content-Type", "text/html; charset=utf-8");
  res.end(page);
}).listen(process.env.PORT, "127.0.0.1", () => console.log("listening on " + process.env.PORT));
`

const pythonStarter = `# Your app starts here. Replace this file with your own code.
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PAGE = {{page}}


class App(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.end_headers()
        self.wfile.write(PAGE.encode())


ThreadingHTTPServer(("127.0.0.1", int(os.environ["PORT"])), App).serve_forever()
`

// sandbox is what every program of a site is locked into: its own files, no other site, no new rights. The other sites of
// the same customer run as the same user, so file rights alone would not keep a broken-in one away from them.
func sandbox(s *core.Site) []string {
	out := lockedIn(s.Account, siteDir(s)+" "+siteRun(s.ID)+" "+siteLog(s.ID)+"/app.log", siteEtc(s.ID))
	if s.Kind.App() { // Node.js asks the kernel over netlink which addresses the server has; Ghost and Next.js end without an answer
		for i, p := range out {
			if strings.HasPrefix(p, "RestrictAddressFamilies=") {
				out[i] += " AF_NETLINK"
			}
		}
	}
	return out
}

// lockedIn keeps programs of an account among their own files. own is what they may change, see what they only read.
func lockedIn(account, own, see string) []string {
	return append([]string{
		"User=" + account, "Group=" + account, "Slice=" + slice(account), "UMask=0022",
		"ProtectHome=tmpfs", "TemporaryFileSystem=" + brand.Etc + ":ro " + brand.Log + ":ro " + brand.Run + ":ro /dev/shm:mode=1777",
		"BindPaths=" + own, "BindReadOnlyPaths=" + see, "ReadWritePaths=" + own,
		"InaccessiblePaths=-" + brand.Backups + " -/var/lib/mysql -/var/lib/postgresql",
	}, append(ownUsers(), hardened...)...)
}

// lockedDown is what no program needs that works for a customer.
var lockedDown = []string{
	"PrivateTmp=yes", "PrivateDevices=yes", "NoNewPrivileges=yes",
	"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes",
	"RestrictNamespaces=yes", "RestrictSUIDSGID=yes", "RestrictRealtime=yes", "LockPersonality=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
	"SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM", "RemoveIPC=yes",
}

// hardened is what every program that runs as a customer has to live with.
var hardened = append([]string{"ProtectSystem=strict", "CapabilityBoundingSet=", "ProtectProc=invisible"}, lockedDown...)

// ownUsers gives a program its own list of users. Without it /proc/PID/root of a program of another site of the same
// customer is a way into the files of that site. A few servers have no such lists at all; there nothing would start.
func ownUsers() []string {
	if b, err := os.ReadFile("/proc/sys/user/max_user_namespaces"); err != nil || strings.TrimSpace(string(b)) == "0" {
		return nil
	}
	return []string{"PrivateUsers=yes"}
}

func pathOf(s *core.Site) string {
	p := siteEtc(s.ID) + "/bin:"
	switch s.Kind {
	case core.KindNode:
		p += siteDir(s) + "/node_modules/.bin:" + nodeDir(s.App.Version) + "/bin:"
	case core.KindPython:
		p += siteDir(s) + "/.venv/bin:"
	}
	return p + "/usr/local/bin:/usr/bin:/bin"
}

func iniDirs(s *core.Site) string {
	// ionCube wants to be the first extension, so the folder of the site comes first.
	if len(s.PHP.Without) > 0 {
		return siteEtc(s.ID) + "/php.d:" + siteEtc(s.ID) + "/php.ext"
	}
	return siteEtc(s.ID) + "/php.d:/etc/php/" + s.PHP.Version + "/fpm/conf.d"
}

var reIniFile = regexp.MustCompile(`^[0-9]+-([a-z0-9_]+)\.ini$`)

// extensions copies the lines that load the extensions of PHP, apart from those the site does not want.
func extensions(st *steps, s *core.Site) error {
	to := siteEtc(s.ID) + "/php.ext"
	old, _ := filepath.Glob(to + "/*.ini")
	keep := []string{}
	if len(s.PHP.Without) > 0 {
		all, err := filepath.Glob("/etc/php/" + s.PHP.Version + "/fpm/conf.d/*.ini")
		if err != nil {
			return err
		}
		for _, f := range all {
			name := filepath.Base(f)
			if m := reIniFile.FindStringSubmatch(name); m != nil && slices.Contains(s.PHP.Without, m[1]) {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			if err := st.put(to+"/"+name, string(b), 0o644); err != nil {
				return err
			}
			keep = append(keep, to+"/"+name)
		}
	}
	for _, f := range old {
		if !slices.Contains(keep, f) {
			if err := st.put(f, "", 0o644); err != nil { // an empty file loads nothing, and going back stays possible
				return err
			}
		}
	}
	return nil
}

// quote makes a value safe in an environment file of systemd.
func quote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace(v) + `"`
}

func siteFiles(st *steps, s *core.Site) error {
	etc := siteEtc(s.ID)
	web, err := webGroup()
	if err != nil {
		return err
	}
	_, gid, err := idsOf(s.Account)
	if err != nil {
		return err
	}
	if err := shutLogs(s, web); err != nil {
		return err
	}
	var logins strings.Builder
	for _, l := range s.Lock {
		logins.WriteString(l.Name + ":" + l.Hash + "\n")
	}
	if err := st.putFor(etc+"/logins", logins.String(), 0o640, web); err != nil {
		return err
	}
	for i, f := range s.Folders {
		var b strings.Builder
		for _, l := range f.Logins {
			b.WriteString(l.Name + ":" + l.Hash + "\n")
		}
		if err := st.putFor(fmt.Sprintf("%s/logins-%d", etc, i+1), b.String(), 0o640, web); err != nil {
			return err
		}
	}
	env := []string{"PATH=" + quote(pathOf(s)), "HOME=" + quote(siteDir(s)+"/.home"), `LANG="C.UTF-8"`}
	if s.Kind.App() {
		env = append(env, `HOST="127.0.0.1"`, fmt.Sprintf(`PORT="%d"`, s.App.Port))
		if s.Kind == core.KindNode {
			env = append(env, `NODE_ENV="production"`)
		}
	}
	if s.Kind == core.KindPHP {
		env = append(env, "PHP_INI_SCAN_DIR="+quote(iniDirs(s)))
	}
	if s.Kind == core.KindPython {
		env = append(env, `PYTHONUNBUFFERED="1"`)
	}
	env = append(env, cacheEnv(s.Account)...)
	for _, k := range sortedKeys(s.App.Env) { // the customer's own come last and win
		env = append(env, k+"="+quote(s.App.Env[k]))
	}
	if err := st.put(etc+"/env", strings.Join(env, "\n")+"\n", 0o600); err != nil {
		return err
	}
	unit := map[string]any{"S": s, "Name": brand.Name, "Sandbox": sandbox(s), "Etc": etc, "Dir": siteDir(s), "Log": siteLog(s.ID)}
	switch {
	case s.Kind == core.KindPHP:
		bin := "/usr/sbin/php-fpm" + s.PHP.Version
		if err := phpFiles(st, s, gid); err != nil {
			return err
		}
		unit["Type"], unit["Reload"], unit["Sessions"] = "notify", true, siteDir(s)+sessions
		unit["Start"] = bin + " --nodaemonize --fpm-config " + etc + "/fpm.conf"
	case s.Kind == core.KindContainer:
		if err := containerFiles(st, s); err != nil {
			return err
		}
	case s.Kind.App():
		start := s.App.Start
		if start == "" {
			start = map[core.Kind]string{core.KindNode: "node server.js", core.KindPython: "python app.py", core.KindOther: "echo 'Write the start command in the settings of this site.'; exit 1"}[s.Kind]
		}
		if err := st.putFor(etc+"/start.sh", "#!/bin/sh\ncd "+siteDir(s)+" || exit 1\n"+start+"\n", 0o750, gid); err != nil {
			return err
		}
		unit["Type"], unit["Start"] = "exec", etc+"/start.sh"
		unit["Bind"] = s.App.Port
	}
	if unit["Start"] != nil {
		text, err := render(unitFile, unit)
		if err != nil {
			return err
		}
		if err := st.put(unitPath(s), text, 0o644); err != nil {
			return err
		}
	}
	return frontFiles(st, s)
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

const sessions = "/.home/sessions"

// shutLogs keeps the logs of a site away from other customers: they hold the visitors and what they looked at. The web
// servers append to a file that is there and leave its rights alone.
func shutLogs(s *core.Site, web int) error {
	dir := siteLog(s.ID)
	if err := os.MkdirAll(dir, 0o751); err != nil {
		return err
	}
	for _, name := range []string{"access.log", "error.log"} {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := errors.Join(f.Chown(web, web), f.Close()); err != nil { // the user has the same number as the group
			return err
		}
	}
	return shut(filepath.Join(dir, "*"))
}

// shut takes the rights of everybody else from files in folders only root can write to.
func shut(pattern string) error {
	all, err := filepath.Glob(pattern)
	for _, f := range all {
		if st, e := os.Lstat(f); e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o007 != 0 {
			err = errors.Join(err, os.Chmod(f, st.Mode().Perm()&^0o007))
		}
	}
	return err
}

// shutTo leaves files to root and one group. A group that is gone means that nobody needs them.
func shutTo(pattern, group string) error {
	all, err := filepath.Glob(pattern)
	for _, f := range all {
		if st, e := os.Lstat(f); e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o007 != 0 {
			err = errors.Join(err, os.Lchown(f, 0, groupOf(group)), os.Chmod(f, 0o640))
		}
	}
	return err
}

// shutBase does so for what the services keep about all customers together: every site, mailbox and domain.
func shutBase() error {
	err := errors.Join(shut(brand.Log+"/*.log"), shut(brand.Etc+"/sites/*/litespeed.conf*"), shutTo(postfixDir+"/*", "postfix"), shutTo(zoneConf, "bind"), shutTo(copyConf, "bind"))
	keys, _ := filepath.Glob(brand.Etc + "/keys/*")
	for _, f := range keys { // sshd reads them as the user they belong to
		err = errors.Join(err, shutTo(f, filepath.Base(f)))
	}
	for d, mode := range map[string]os.FileMode{zoneDir: 0o750, copyDir: 0o750, bindCache: 0o770} {
		if e := os.Chmod(d, mode); !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	for _, d := range []string{"/nginx", "/apache"} { // only root reads these, before a web server becomes somebody else
		if e := os.Chmod(brand.Etc+d, 0o700); !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return err
}

func phpFiles(st *steps, s *core.Site, gid int) error {
	etc, p := siteEtc(s.ID), s.PHP
	ini := fmt.Sprintf("memory_limit = %dM\nupload_max_filesize = %dM\npost_max_size = %dM\nmax_execution_time = %d\nmax_input_time = %d\nmax_input_vars = %d\nexpose_php = Off\ndate.timezone = %s\nopen_basedir = %s:/tmp:/usr/share/php:%s\n",
		p.Memory, p.Upload, p.Upload+8, p.Time, p.Time, p.Vars, zone(), siteDir(s), brand.Opt)
	if p.Errors {
		ini += "display_errors = On\n"
	} else {
		ini += "display_errors = Off\nlog_errors = On\n"
	}
	// The usual folder for sessions is one for all customers and closed to a site. Nobody else tidies up here, so PHP does.
	ini += "session.save_path = " + siteDir(s) + sessions + "\nsession.gc_probability = 1\nsession.gc_divisor = 1000\n"
	for _, k := range sortedKeys(p.Ini) {
		ini += core.IniLine(k, p.Ini[k])
	}
	// The own mail program passes messages on over SMTP, because sendmail of Postfix needs rights a site does not have.
	ini += "sendmail_path = \"/usr/local/bin/" + brand.Bin + " sendmail --site=" + strconv.FormatInt(s.ID, 10) + " -t -i\"\n" // without quotes PHP stops reading at the second "="
	if err := st.putFor(etc+"/php.d/99-site.ini", ini, 0o640, gid); err != nil {
		return err
	}
	if err := extensions(st, s); err != nil {
		return err
	}
	loader := "" // PHP would not start with the name of a file that is not there
	if p.IonCube && !lacksIonCube(s) {
		loader = "zend_extension = " + ionCubeFile(p.Version) + "\n"
	}
	if err := st.put(etc+"/php.d/00-ioncube.ini", loader, 0o644); err != nil {
		return err
	}
	// On the command line people have all rights of the account anyway, and tools such as composer or artisan give up when
	// PHP may not even look whether some file exists. What they start in turn inherits this folder with the variable.
	if err := st.put(etc+"/shell.d/99-shell.ini", "open_basedir =\n", 0o644); err != nil {
		return err
	}
	for name, line := range map[string]string{"php": `/usr/bin/php` + p.Version, "composer": "/usr/bin/php" + p.Version + " " + brand.Opt + "/bin/composer.phar", "wp": "/usr/bin/php" + p.Version + " " + brand.Opt + "/bin/wp.phar"} {
		if err := st.put(etc+"/bin/"+name, "#!/bin/sh\nPHP_INI_SCAN_DIR="+iniDirs(s)+":"+etc+"/shell.d exec "+line+` "$@"`+"\n", 0o755); err != nil {
			return err
		}
	}
	text, err := render(fpmFile, map[string]any{"S": s, "Run": siteRun(s.ID), "Log": siteLog(s.ID)})
	if err != nil {
		return err
	}
	if err := st.putFor(etc+"/fpm.conf", text, 0o640, gid); err != nil {
		return err
	}
	if !s.Apache() {
		return nil
	}
	if text, err = render(apacheFile, map[string]any{"S": s, "Run": siteRun(s.ID), "Log": siteLog(s.ID), "Root": filepath.Join(siteDir(s), s.Public), "Port": s.App.Port, "W": rulesOf(s), "Small": copiesOf(s)}); err != nil {
		return err
	}
	return st.putFor(etc+"/apache.conf", text, 0o640, gid)
}

func zone() string {
	if to, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(to, "/zoneinfo/"); ok {
			return name
		}
	}
	return "UTC"
}

func nginxFile(st *steps, s *core.Site) error {
	text, err := nginxText(s)
	if err != nil {
		return err
	}
	return st.put(siteNginx(s.ID), text, 0o644)
}

func nginxText(s *core.Site) (string, error) {
	d := map[string]any{
		"S": s, "Name": brand.Name, "V6": v6(), "H2": newNginx(), "Quic": http3For(s), "Root": filepath.Join(siteDir(s), s.Public), "Run": siteRun(s.ID), "Log": siteLog(s.ID), "Etc": siteEtc(s.ID), "Certs": certDir(s.ID),
		"Names": strings.Join(s.Names(), " "), "Pages": brand.Etc + "/pages", "Acme": acmeDir, "Waf": s.WAF && exists("/usr/share/modsecurity-crs"), "WafRules": brand.Etc + "/modsecurity.conf",
		"Body": max(s.PHP.Upload+8, 64), "Time": max(s.PHP.Time, 60) + 10, "Cache": "/var/cache/" + brand.Bin,
		"X": extrasOf(s), "G": gateOf(s), "W": rulesOf(s), "Old": oldOnes(s), "Known": believed(), "Small": copiesOf(s),
	}
	switch {
	case s.Kind == core.KindProxy:
		d["To"], d["Body"] = strings.TrimSuffix(s.Proxy, "/"), 1024
		if b := backsOf(s); len(b) > 0 {
			d["Backs"], d["To"] = b, fmt.Sprintf("%s://panel_app%d", b[0].Scheme, s.ID)
		}
	case s.Kind.App() || s.Apache() || s.LiteSpeed():
		d["To"] = backTo(s)
		if s.Kind.App() {
			d["Body"] = 1024
		}
	}
	return render(nginxSite, d)
}

func (e *Engine) removeSite(ctx context.Context, id int64, files bool) error {
	s, err := siteByID(id)
	if err != nil {
		return err
	}
	e.follows.drop(id)
	if s.Pictures {
		if err := e.dropPictures(ctx, &s); err != nil {
			return err
		}
	}
	endTest(ctx, id)
	if exists(unitPath(&s)) {
		_ = systemctl(ctx, "disable", "--now", s.Unit())
		_ = systemctl(ctx, "reset-failed", s.Unit()) // a program that never ran would stay in the list of broken services
	}
	if err := drop(append(webFiles(id), unitPath(&s), "/etc/tmpfiles.d/"+brand.Bin+"-"+siteName(id)+".conf", statePath("sites", siteName(id)))...); err != nil {
		return err
	}
	if err := liteSpeedFiles(&steps{changed: map[string]bool{}}, nil); err != nil {
		return err
	}
	if err := e.moveDoors(ctx); err != nil {
		return err
	}
	if err := e.reloadWeb(ctx); err != nil {
		return err
	}
	for _, d := range []string{siteEtc(id), siteRun(id), siteLog(id), certDir(id), fmt.Sprintf("/var/cache/%s/%d", brand.Bin, id)} {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	if files {
		root, err := os.OpenRoot(home(s.Account) + "/sites")
		if err != nil {
			return err
		}
		defer root.Close()
		if err := root.RemoveAll(s.Dir); err != nil {
			return err
		}
	}
	return systemctl(ctx, "daemon-reload")
}

// forget takes away what a site that never came to life left behind. The folder of the customer stays.
func forget(ctx context.Context, s *core.Site) {
	_ = systemctl(ctx, "disable", "--now", s.Unit())
	_ = drop(append(webFiles(s.ID), unitPath(s), "/etc/tmpfiles.d/"+brand.Bin+"-"+siteName(s.ID)+".conf")...)
	for _, d := range []string{siteEtc(s.ID), siteRun(s.ID), siteLog(s.ID), certDir(s.ID)} {
		_ = os.RemoveAll(d)
	}
}

func clearCache(ctx context.Context, id int64) error {
	dir := fmt.Sprintf("/var/cache/%s/%d", brand.Bin, id)
	all, err := filepath.Glob(dir + "/*")
	if err != nil {
		return err
	}
	for _, d := range all {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	return nil
}

// Certificates

// certFor makes sure that a site has some certificate, so https answers from the first second on.
func certFor(id int64, names []string) error {
	dir := certDir(id)
	if i := certInfo(id); i != nil && (!i.Self || covers(i.Names, names) && time.Until(i.Until) > 30*24*time.Hour) {
		return nil
	}
	cert, key, err := wire.SelfSigned(names, 2)
	if err != nil {
		return err
	}
	if _, err := write(dir+"/key.pem", string(key), 0o600); err != nil {
		return err
	}
	_, err = write(dir+"/full.pem", string(cert), 0o644)
	return err
}

func covers(have, want []string) bool {
	return !slices.ContainsFunc(want, func(n string) bool { return !slices.Contains(have, n) })
}

func certInfo(id int64) *core.CertInfo {
	raw, err := os.ReadFile(certDir(id) + "/full.pem")
	if err != nil {
		return nil
	}
	c, err := firstCert(raw)
	if err != nil {
		return nil
	}
	i := &core.CertInfo{Issuer: c.Issuer.CommonName, Names: c.DNSNames, Until: c.NotAfter, Self: c.Issuer.String() == c.Subject.String()}
	if len(c.Issuer.Organization) > 0 {
		i.Issuer = c.Issuer.Organization[0]
	}
	return i
}

func firstCert(raw []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(raw)
	if b == nil || b.Type != "CERTIFICATE" {
		return nil, errors.New("no certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}

func (e *Engine) putCert(ctx context.Context, s *core.Site, cert, key string) error {
	bad := core.Bad("cert", core.T("The certificate and the key do not belong together, or one of them is incomplete.", "Sertifika ile anahtar birbirine ait değil ya da biri eksik."))
	c, err := firstCert([]byte(cert))
	if err != nil {
		return bad.With(err)
	}
	if err := pair(cert, key); err != nil {
		return bad.With(err)
	}
	if time.Now().After(c.NotAfter) {
		return core.Bad("cert", core.T("This certificate has expired.", "Bu sertifikanın süresi dolmuş."))
	}
	if c.VerifyHostname(strings.TrimPrefix(s.Domain, "*.")) != nil {
		return core.Bad("cert", core.Tf("This certificate is not for %s.", "Bu sertifika %s için değil.", core.ShowDomain(s.Domain)))
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	st := &steps{changed: map[string]bool{}}
	err = errors.Join(st.put(certDir(s.ID)+"/key.pem", key, 0o600), st.put(certDir(s.ID)+"/full.pem", cert, 0o644))
	if err == nil {
		err = testWeb(ctx)
	}
	if err != nil {
		st.back()
		return err
	}
	if err := e.siteCert(ctx, s.ID); err != nil {
		return err
	}
	return e.reloadWeb(ctx)
}
