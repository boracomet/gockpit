package engine

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// runAs runs a command line of the customer as the customer, locked into the site like its own programs.
func runAs(ctx context.Context, s *core.Site, line string, in io.Reader, out io.Writer, log func(string)) error {
	args := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--uid=" + s.Account, "--gid=" + s.Account, "--slice=" + slice(s.Account), "--working-directory=" + siteDir(s),
		"-p", "EnvironmentFile=" + siteEtc(s.ID) + "/env", "-p", "RuntimeMaxSec=3600"}
	for _, p := range sandbox(s) {
		if !strings.HasPrefix(p, "User=") && !strings.HasPrefix(p, "Group=") && !strings.HasPrefix(p, "Slice=") {
			args = append(args, "-p", p)
		}
	}
	// systemd would fill in ${…} itself before the shell sees it; "$$" is how it is told not to.
	err := cmd{name: "systemd-run", args: append(args, "/bin/sh", "-c", strings.ReplaceAll(line, "$", "$$")), in: in, out: out, log: log}.run(ctx)
	var te *toolError
	if errors.As(err, &te) {
		return &core.Error{Status: 422, Code: "command", Msg: core.T("The command ended with an error. The log shows why.", "Komut hatayla bitti. Nedeni günlükte yazıyor.")}
	}
	return err
}

func virtualEnv(ctx context.Context, s *core.Site, log func(string)) error {
	mark := siteEtc(s.ID) + "/venv"
	if b, _ := os.ReadFile(mark); string(b) == s.App.Version {
		return nil
	}
	log("› Python " + s.App.Version)
	if err := runAs(ctx, s, pythonBin(s.App.Version)+" -m venv --clear .venv", nil, nil, log); err != nil {
		return err
	}
	_, err := write(mark, s.App.Version, 0o644)
	return err
}

// Commit is the version a site got from its repository.
type Commit struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Root    bool   `json:"root"` // the first page lies beside the public folder, which is not part of the project
}

const keyFile = "/deploy_key"

func gitEnv(s *core.Site) string {
	etc := siteEtc(s.ID)
	return "export GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND='ssh -i " + etc + keyFile + " -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=" + siteDir(s) + "/.home/known_hosts'; "
}

// deployKey is the public half of the key a site shows to its repository.
func deployKey(ctx context.Context, s *core.Site) (string, error) {
	path := siteEtc(s.ID) + keyFile
	if !exists(path) {
		if err := run(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", s.Domain, "-f", path); err != nil {
			return "", err
		}
	}
	uid, gid, err := idsOf(s.Account)
	if err != nil {
		return "", err
	}
	if err := os.Chown(path, uid, gid); err != nil {
		return "", err
	}
	b, err := os.ReadFile(path + ".pub")
	return strings.TrimSpace(string(b)), err
}

func (e *Engine) deploy(ctx context.Context, id int64, log func(string)) (any, error) {
	s, err := siteByID(id)
	if err != nil {
		return nil, err
	}
	if s.Git.URL != "" {
		if _, err := deployKey(ctx, &s); err != nil {
			return nil, err
		}
		if err := dropStarter(&s); err != nil {
			return nil, err
		}
		// Both values were checked by Git.clean: they hold no quotes and do not start with a dash.
		line := gitEnv(&s) + "set -e; [ -d .git ] || git init -q; git remote remove origin 2>/dev/null || true; git remote add origin '" + s.Git.URL + "'; " +
			"git fetch --depth 1 origin '" + s.Git.Branch + "'; git reset --hard -q FETCH_HEAD; [ ! -f .gitmodules ] || git submodule update --init --depth 1"
		log("› git " + s.Git.Branch)
		if err := runAs(ctx, &s, line, nil, nil, log); err != nil {
			return nil, err
		}
	}
	install := s.App.Install
	if install == "" {
		install = map[core.Kind]string{
			core.KindNode:   "if [ -f package-lock.json ]; then npm ci; elif [ -f package.json ]; then npm install; fi; if [ -f package.json ]; then npm run build --if-present; fi",
			core.KindPython: "if [ -f requirements.txt ]; then pip install --disable-pip-version-check -r requirements.txt; fi",
			core.KindPHP:    "if [ -f composer.json ]; then composer install --no-dev --no-interaction --optimize-autoloader; fi",
		}[s.Kind]
	}
	if install != "" {
		log("› " + install)
		if err := runAs(ctx, &s, install, nil, nil, log); err != nil {
			return nil, err
		}
	}
	var c Commit
	if s.Git.URL != "" {
		var b strings.Builder
		if err := runAs(ctx, &s, "git log -1 --format='%h%n%s'", nil, &b, nil); err == nil {
			c.ID, c.Subject, _ = strings.Cut(strings.TrimSpace(b.String()), "\n")
		}
	}
	c.Root = s.Git.URL != "" && runAs(ctx, &s, `[ -z "$(git ls-files -- '`+s.Public+`' | head -n 1)" ] && { [ -f index.html ] || [ -f index.php ]; }`, nil, nil, nil) == nil
	if s.Kind == core.KindPHP || s.Kind.App() && !s.App.Stopped {
		if err := e.startUnit(ctx, &s, true, log); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// dropStarter takes the first page away when nobody changed it, so that it does not hide the real one.
func dropStarter(s *core.Site) error {
	name, content := starterFile(s)
	if name == "" {
		return nil
	}
	root, err := os.OpenRoot(siteDir(s))
	if err != nil {
		return err
	}
	defer root.Close()
	if st, err := root.Lstat(name); err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(content)) {
		return nil
	}
	if b, err := root.ReadFile(name); err != nil || string(b) != content {
		return nil
	}
	return root.Remove(name)
}

// WordPress is what a new WordPress needs to know.
type WordPress struct {
	ID       int64
	Title    string
	Admin    string
	Password string
	Email    string
	Locale   string
	DB       string
	DBUser   string
	DBPass   string
}

func wordpress(ctx context.Context, in WordPress, log func(string)) error {
	s, err := siteByID(in.ID)
	if err != nil {
		return err
	}
	if s.Kind != core.KindPHP {
		return core.Conflict(core.T("WordPress needs a PHP site.", "WordPress için PHP sitesi gerekir."))
	}
	if err := errors.Join(core.DBName("db", in.DB), core.DBName("db", in.DBUser), core.LoginName("admin", in.Admin)); err != nil {
		return err
	}
	if in.Email, err = core.Email("email", in.Email); err != nil {
		return err
	}
	if in.Title, err = core.Line("title", in.Title, 200); err != nil {
		return err
	}
	if in.Locale != "tr_TR" {
		in.Locale = "en_US"
	}
	if strings.ContainsAny(in.Password+in.DBPass, "\r\n\x00") {
		return core.Bad("password", core.T("This password cannot be used.", "Bu parola kullanılamaz."))
	}
	if err := dropStarter(&s); err != nil {
		return err
	}
	// Everybody on the machine can read the arguments of a program, so the secret parts travel over its input.
	line := `set -e; read -r DB; read -r PW; read -r TITLE; cd '` + s.Public + `'; ` +
		`wp core download --locale=` + in.Locale + `; ` +
		`printf '%s\n' "$DB" | wp config create --dbname='` + in.DB + `' --dbuser='` + in.DBUser + `' --dbhost=localhost --prompt=dbpass >/dev/null; ` +
		`printf '%s\n' "$PW" | wp core install --url='https://` + s.Domain + `' --title="$TITLE" --admin_user='` + in.Admin + `' --admin_email='` + in.Email + `' --skip-email --prompt=admin_password >/dev/null; ` +
		`wp rewrite structure '/%postname%/' >/dev/null; echo WordPress $(wp core version)`
	if err := runAs(ctx, &s, line, strings.NewReader(in.DBPass+"\n"+in.Password+"\n"+in.Title+"\n"), nil, log); err != nil {
		return err
	}
	if hasCache("redis", s.Account) {
		return runAs(ctx, &s, wpCacheLines(&s, true), nil, nil, log)
	}
	return nil
}

// Jobs at fixed times

type scheduler struct {
	mu   sync.Mutex
	busy map[int64]bool
	last map[int64]JobRun
}

// JobRun is how a job went the last time.
type JobRun struct {
	ID      int64 `json:"id"`
	At      int64 `json:"at"`
	Seconds int   `json:"seconds"`
	OK      bool  `json:"ok"`
	Running bool  `json:"running"`
}

// Schedule starts the jobs of all customers until ctx ends.
func (e *Engine) Schedule(ctx context.Context) {
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		jobs, err := loadAll[core.Job]("cron")
		if err != nil {
			continue
		}
		for _, j := range jobs {
			if when, err := core.ParseCron(j.When); err == nil && !j.Off && when.Due(next) {
				go e.runJob(ctx, j)
			}
		}
	}
}

func (e *Engine) runJob(ctx context.Context, j core.Job) {
	e.jobs.mu.Lock()
	if e.jobs.busy == nil {
		e.jobs.busy, e.jobs.last = map[int64]bool{}, map[int64]JobRun{}
	}
	if e.jobs.busy[j.ID] {
		e.jobs.mu.Unlock()
		return // the last round is not over
	}
	e.jobs.busy[j.ID] = true
	begin := time.Now()
	e.jobs.last[j.ID] = JobRun{ID: j.ID, At: begin.Unix(), Running: true}
	e.jobs.mu.Unlock()
	ok := false
	defer func() {
		e.jobs.mu.Lock()
		defer e.jobs.mu.Unlock()
		delete(e.jobs.busy, j.ID)
		e.jobs.last[j.ID] = JobRun{ID: j.ID, At: begin.Unix(), Seconds: int(time.Since(begin).Seconds()), OK: ok}
	}()
	s, err := siteByID(j.Site)
	if err != nil || s.Suspended {
		return
	}
	f, err := os.OpenFile(siteLog(s.ID)+"/cron.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\n", begin.Format(time.DateTime), j.Command)
	n := 0
	err = runAs(ctx, &s, j.Command, nil, nil, func(l string) {
		if n++; n <= 1000 {
			fmt.Fprintln(f, l)
		}
	})
	if ok = err == nil; !ok {
		fmt.Fprintf(f, "[%s] failed: %v\n", time.Now().Format(time.DateTime), err)
	}
}

func (e *Engine) cronOps() {
	add(e, "cron.apply", func(ctx context.Context, in struct {
		Account string
		Jobs    []core.Job
	}, _ func(string)) (any, error) {
		if _, err := owned(in.Account); err != nil {
			return nil, err
		}
		for i, j := range in.Jobs {
			if _, err := core.ParseCron(j.When); err != nil {
				return nil, err
			}
			if s, err := siteByID(j.Site); err != nil || s.Account != in.Account {
				return nil, core.ErrNotFound
			}
			var err error
			if in.Jobs[i].Command, err = core.Line("command", j.Command, 4000); err != nil {
				return nil, err
			}
		}
		old, err := loadAll[core.Job]("cron")
		if err != nil {
			return nil, err
		}
		for _, j := range old {
			s, err := siteByID(j.Site)
			if (err != nil || s.Account == in.Account) && !slices.ContainsFunc(in.Jobs, func(n core.Job) bool { return n.ID == j.ID }) {
				if err := drop(statePath("cron", siteName(j.ID))); err != nil {
					return nil, err
				}
			}
		}
		for _, j := range in.Jobs {
			if err := save("cron", siteName(j.ID), j); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	add(e, "cron.last", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		e.jobs.mu.Lock()
		defer e.jobs.mu.Unlock()
		out := []JobRun{}
		for _, r := range e.jobs.last {
			out = append(out, r)
		}
		return out, nil
	})
	add(e, "cron.run", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		j, err := load[core.Job]("cron", siteName(in.ID))
		if err != nil {
			return nil, err
		}
		go e.runJob(context.WithoutCancel(ctx), j)
		return nil, nil
	})
}

// Visitors

// Stats is what the access log of a site tells about the last 30 days.
type Stats struct {
	Days  []Day   `json:"days"`
	Pages []Count `json:"pages"`
	From  []Count `json:"from"`
	Codes []Count `json:"codes"`
}

type Day struct {
	Date     string `json:"date"`
	Hits     int    `json:"hits"`
	Visitors int    `json:"visitors"`
	Bytes    int64  `json:"bytes"`
}

type Count struct {
	Name string `json:"name"`
	N    int    `json:"n"`
}

func siteStats(id int64) (*Stats, error) {
	files, err := filepath.Glob(siteLog(id) + "/access.log*")
	if err != nil {
		return nil, err
	}
	days, who := map[string]*Day{}, map[string]map[string]bool{}
	pages, from, codes := map[string]int{}, map[string]int{}, map[string]int{}
	since := time.Now().AddDate(0, 0, -30).Format(time.DateOnly)
	left := int64(300 << 20) // a busy site must not keep this server busy
	for _, name := range files {
		err := func() error {
			f, err := os.Open(name)
			if err != nil {
				return err
			}
			defer f.Close()
			var r io.Reader = f
			if strings.HasSuffix(name, ".gz") {
				if r, err = gzip.NewReader(f); err != nil {
					return nil
				}
			}
			sc := bufio.NewScanner(io.LimitReader(r, left))
			sc.Buffer(make([]byte, 64<<10), 1<<20)
			for sc.Scan() {
				l := sc.Text()
				left -= int64(len(l))
				ip, rest, _ := strings.Cut(l, " ")
				_, rest, _ = strings.Cut(rest, "[")
				if len(rest) < 27 || rest[:10] < since {
					continue
				}
				part := strings.SplitN(rest, `"`, 7) // date], request, status bytes, referer, "", agent
				if len(part) < 6 {
					continue
				}
				date := rest[:10]
				d := days[date]
				if d == nil {
					d = &Day{Date: date}
					days[date], who[date] = d, map[string]bool{}
				}
				d.Hits++
				if len(who[date]) < 200_000 {
					who[date][ip+part[5]] = true
				}
				var status string
				var bytes int64
				_, _ = fmt.Sscan(part[2], &status, &bytes)
				d.Bytes += bytes
				if len(status) == 3 {
					codes[status]++
				}
				req := strings.Fields(part[1])
				if len(req) >= 2 && status == "200" && req[0] == "GET" {
					p, _, _ := strings.Cut(req[1], "?")
					if ext := filepath.Ext(p); (ext == "" || ext == ".php" || ext == ".html") && len(pages) < 50_000 {
						pages[p]++
					}
				}
				if ref := part[3]; strings.HasPrefix(ref, "http") && len(from) < 50_000 {
					_, h, _ := strings.Cut(ref, "://")
					h, _, _ = strings.Cut(h, "/")
					from[h]++
				}
			}
			return nil
		}()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	s := &Stats{Days: []Day{}, Pages: top(pages), From: top(from), Codes: top(codes)}
	for i := 29; i >= 0; i-- {
		date := time.Now().AddDate(0, 0, -i).Format(time.DateOnly)
		d := Day{Date: date}
		if days[date] != nil {
			d = *days[date]
			d.Visitors = len(who[date])
		}
		s.Days = append(s.Days, d)
	}
	return s, nil
}

func top(m map[string]int) []Count {
	out := []Count{}
	for k, n := range m {
		out = append(out, Count{k, n})
	}
	slices.SortFunc(out, func(a, b Count) int {
		if a.N != b.N {
			return b.N - a.N
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out[:min(len(out), 10)]
}
