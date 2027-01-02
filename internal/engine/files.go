package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/wire"
)

// The file manager itself is internal/files. It runs as the customer, in their slice, and sees no other home folder. The
// engine starts it, hands over what the panel asks for and takes its answers for what they are: words of the customer.
// Two things are left for root: the bin in a home folder that belongs to root, and giving back lost files.

// box is the home folder of a customer. os.Root keeps every path inside it, whatever links are in there, so root can
// work on files the customer controls. The virus scan and the move from another server do that; people work as the
// customer, through the keeper below.
type box struct {
	*os.Root
	uid, gid int
}

func openBox(account string) (*box, error) {
	if _, err := owned(account); err != nil {
		return nil, err
	}
	uid, gid, err := idsOf(account)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(home(account))
	if err != nil {
		return nil, err
	}
	return &box{r, uid, gid}, nil
}

func (b *box) mkdirs(dir string) error { return mkdirAll(b.Root, dir, b.uid, b.gid) }

// sitesRoot opens a customer's "sites" folder as a root of its own. A customer with a command line owns their home
// folder and can rename "sites" to a link that leads out of it; os.OpenRoot(home+"/sites") would follow that link and
// let root make, remove or give away folders outside the home folder. files.Narrow opens the folder only when it really
// is the one the engine made, never a link that lies in its place.
func sitesRoot(account string) (*os.Root, error) {
	h, err := os.OpenRoot(home(account))
	if err != nil {
		return nil, err
	}
	defer h.Close()
	return files.Narrow(h, "sites")
}

// create opens a file for writing. New ones belong to the customer; a pipe or a device is refused.
func (b *box) create(name string) (*os.File, error) {
	if st, err := b.Stat(name); err == nil && !st.Mode().IsRegular() {
		return nil, core.Conflict(core.Tf("%s is not a file.", "%s bir dosya değil.", path.Base(name)))
	}
	f, err := b.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, err
	}
	if err := f.Chown(b.uid, b.gid); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func (b *box) open(name string) (*os.File, os.FileInfo, error) {
	f, err := b.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = core.ErrNotFound
	}
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return f, st, nil
}

// readable turns the errors of files into sentences.
func readable(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return core.ErrNotFound.With(err)
	case errors.Is(err, fs.ErrExist):
		return core.Conflict(core.T("Something with this name is already there.", "Bu adda bir şey zaten var.")).With(err)
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return core.Conflict(core.T("There is no space left.", "Yer kalmadı.")).With(err)
	case errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EISDIR), errors.Is(err, syscall.ENOTDIR):
		return core.Conflict(core.T("This does not work with a folder.", "Bu, bir klasörle yapılamaz.")).With(err)
	case strings.Contains(err.Error(), "escapes from parent"):
		return core.Conflict(core.T("This link leads out of your files.", "Bu bağlantı dosyalarınızın dışına çıkıyor.")).With(err)
	}
	return err
}

var errFull = core.Conflict(core.T("This needs more space than your package has left.", "Bunun için paketinizde kalan yerden fazlası gerekiyor."))

// atMost copies until a budget is used up.
func atMost(w io.Writer, r io.Reader, left *int64, limited bool) error {
	if !limited {
		_, err := io.Copy(w, r)
		return err
	}
	n, err := io.Copy(w, io.LimitReader(r, *left+1))
	if *left -= n; *left < 0 {
		return errFull
	}
	return err
}

// keepers are the programs that look after the files of the customers.
type keepers struct {
	mu sync.Mutex
	up map[string]*wire.Client
}

func keeperUnit(account string) string   { return brand.Bin + "-files-" + account }
func keeperSocket(account string) string { return brand.Run + "/files-" + account + ".sock" }

func keeperBox(account string) []string {
	dir := home(account)
	return []string{
		"User=" + account, "Group=" + account, "Slice=" + slice(account), "UMask=0022", "WorkingDirectory=/",
		"ProtectHome=tmpfs", "BindPaths=" + dir, "ProtectSystem=strict", "ReadWritePaths=" + dir,
		"TemporaryFileSystem=/run:ro", "BindReadOnlyPaths=-/run/systemd/resolve -/run/resolvconf",
		"InaccessiblePaths=-" + brand.Etc + " -" + brand.Lib + " -" + brand.Backups + " -" + brand.Log + " -/var/lib/mysql -/var/lib/postgresql",
		"PrivateTmp=yes", "PrivateDevices=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=", "ProtectProc=invisible",
		"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes",
		"RestrictNamespaces=yes", "RestrictSUIDSGID=yes", "RestrictRealtime=yes", "LockPersonality=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM", "RemoveIPC=yes",
		"MemoryMax=1G", "TasksMax=64", "LimitNOFILE=4096", "LimitCORE=0", "Nice=5", "TimeoutStopSec=15",
	}
}

// keeper reaches the program of an account. systemd holds its socket, which only root can open, and starts the program
// when somebody calls. It ends by itself when nobody does any more.
func (e *Engine) keeper(ctx context.Context, account string) (*wire.Client, error) {
	if _, err := owned(account); err != nil {
		return nil, err
	}
	uid, gid, err := idsOf(account)
	if err != nil {
		return nil, err
	}
	e.keepers.mu.Lock()
	defer e.keepers.mu.Unlock()
	if c := e.keepers.up[account]; c != nil && exists(keeperSocket(account)) {
		return c, nil
	}
	if err := binOf(account, uid, gid); err != nil {
		return nil, err
	}
	e.endKeeper(ctx, account) // one from before an update may still be there
	args := []string{"--quiet", "--unit=" + keeperUnit(account), "--description=" + brand.Name + " files of " + account,
		"--socket-property=ListenStream=" + keeperSocket(account), "--socket-property=SocketMode=0600", "--socket-property=RemoveOnStop=yes"}
	for _, p := range keeperBox(account) {
		args = append(args, "-p", p)
	}
	if err := run(ctx, "systemd-run", append(args, itself, "keeper", home(account))...); err != nil {
		return nil, err
	}
	c := wire.Bound(keeperSocket(account), 2*time.Minute, 64<<20)
	if e.keepers.up == nil {
		e.keepers.up = map[string]*wire.Client{}
	}
	e.keepers.up[account] = c
	return c, nil
}

func (e *Engine) endKeeper(ctx context.Context, account string) {
	u := keeperUnit(account)
	_ = systemctl(ctx, "stop", u+".socket", u+".service")
	_ = systemctl(ctx, "reset-failed", u+".socket", u+".service")
	_ = drop(keeperSocket(account))
	delete(e.keepers.up, account)
}

// away forgets a program that did not answer, so the next call starts it anew.
func (e *Engine) away(account string, err error) error {
	var known *core.Error
	if !errors.As(err, &known) || known.Code != "engine_away" {
		return err
	}
	e.keepers.mu.Lock()
	delete(e.keepers.up, account)
	e.keepers.mu.Unlock()
	return (&core.Error{Status: 503, Code: "files_away", Msg: core.T("The file manager stopped. The package may have no memory or no programs left for it. Try again in a moment.", "Dosya yöneticisi durdu. Pakette ona yetecek bellek ya da program hakkı kalmamış olabilir. Birazdan yeniden deneyin.")}).With(err)
}

// binOf makes the bin where the customer cannot: a home folder without a command line belongs to root.
func binOf(account string, uid, gid int) error {
	b, err := openBox(account)
	if err != nil {
		return err
	}
	defer b.Close()
	st, err := b.Stat(".")
	if err != nil {
		return err
	}
	if s, ok := st.Sys().(*syscall.Stat_t); !ok || s.Uid != 0 {
		return nil // the customer owns the folder, and the program makes the bin itself
	}
	if err := b.Mkdir(files.Bin, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if st, err := b.Lstat(files.Bin); err != nil || !st.IsDir() {
		return err // what lies there instead is of no use, but harms nobody
	}
	return b.Lchown(files.Bin, uid, gid)
}

type fileCall struct {
	Account string
	files.In
}

func (e *Engine) files() {
	for _, name := range files.Ops() {
		add(e, "files."+name, func(ctx context.Context, in fileCall, log func(string)) (any, error) {
			c, err := e.keeper(ctx, in.Account)
			if err != nil {
				return nil, err
			}
			if in.Keep, err = siteFolderNames(in.Account); err != nil {
				return nil, err
			}
			var out json.RawMessage
			err = c.Call(ctx, "files."+name, in.In, &out, log)
			return out, e.away(in.Account, err)
		})
	}
	add(e, "files.own", func(ctx context.Context, in fileCall, log func(string)) (any, error) {
		b, err := openBox(in.Account)
		if err != nil {
			return nil, err
		}
		defer b.Close()
		return b.repair(ctx, in.Paths, in.Within, log)
	})
}

// siteFolderNames are the folders the panel made for websites. They keep their names.
func siteFolderNames(account string) ([]string, error) {
	all, err := loadAll[core.Site]("sites")
	out := []string{}
	for _, s := range all {
		if s.Account == account {
			out = append(out, files.Show(s.Dir))
		}
	}
	return out, err
}

// Repaired says how many files belong to the customer again.
type Repaired struct {
	Files int `json:"files"`
	Out   int `json:"out"` // left alone: files with a second name could be known elsewhere
}

// repair gives files in the folder of a website back to the customer. Only root can do that, so it looks closely: each
// file is held while it is checked, links are never followed, and a file with a second name is left alone, because that
// name could be somewhere else.
func (b *box) repair(ctx context.Context, paths, within []string, log func(string)) (r Repaired, err error) {
	top, err := b.Lstat(".")
	if err != nil {
		return r, err
	}
	for _, p := range paths {
		p, err := files.Real("paths", p)
		if err != nil {
			return r, err
		}
		if !strings.HasPrefix(p, "sites/") {
			return r, core.Conflict(core.T("This works for the files of websites.", "Bu, web sitelerinin dosyaları için çalışır."))
		}
		dir, err := b.above(p, within)
		if err != nil {
			return r, core.ErrNotFound.With(err)
		}
		err = b.give(ctx, dir, path.Base(p), top, path.Dir(p) != "sites", 0, &r, log)
		if err = errors.Join(err, dir.Close()); err != nil {
			return r, err
		}
	}
	return r, nil
}

// above opens the folder that p lies in. Somebody who looks after single websites stays in those, whatever links are there.
func (b *box) above(p string, within []string) (*os.Root, error) {
	if within == nil {
		return b.OpenRoot(path.Dir(p))
	}
	for _, d := range within {
		if p == d && path.Dir(d) == "sites" {
			return b.OpenRoot("sites")
		}
		rest, ok := strings.CutPrefix(p, d+"/")
		if !ok || path.Dir(d) != "sites" {
			continue
		}
		site, err := files.Narrow(b.Root, d)
		if err != nil {
			return nil, err
		}
		defer site.Close()
		return site.OpenRoot(path.Dir(rest))
	}
	return nil, core.ErrNotFound
}

func (b *box) give(ctx context.Context, in *os.Root, name string, top fs.FileInfo, itself bool, deep int, r *Repaired, log func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	isDir := false
	if itself {
		changed, st, err := hand(in, name, b.uid, b.gid, top)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st == nil {
			r.Out++
			return nil
		}
		if changed {
			if r.Files++; r.Files%500 == 0 {
				log(wire.Step(int64(r.Files), 0, files.Look(files.Show(name))))
			}
		}
		isDir = st.IsDir()
	} else { // the folder of the website itself has the group of the web server and stays as it is
		st, err := in.Lstat(name)
		if err != nil {
			return core.ErrNotFound.With(err)
		}
		isDir = st.IsDir()
	}
	if !isDir {
		return nil
	}
	if deep > 200 {
		r.Out++
		return nil
	}
	sub, err := in.OpenRoot(name)
	if err != nil {
		return nil //nolint:nilerr // it is something else by now
	}
	defer sub.Close()
	d, err := sub.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	for {
		some, err := d.Readdirnames(500)
		for _, n := range some {
			if err := b.give(ctx, sub, n, top, true, deep+1, r, log); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Transfers

// pass hands a request to the program of the account that it names.
func (e *Engine) pass(f func(w http.ResponseWriter, r *http.Request, c *wire.Client, q url.Values) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		account := q.Get("account")
		q.Del("account")
		c, err := e.keeper(r.Context(), account)
		if err == nil {
			err = e.away(account, f(w, r, c, q))
		}
		if err != nil {
			fail(w, err)
		}
	}
}

func (e *Engine) fileOut(op string) http.HandlerFunc {
	return e.pass(func(w http.ResponseWriter, r *http.Request, c *wire.Client, q url.Values) error {
		body, head, err := c.Get(r.Context(), op, q)
		if err != nil {
			return err
		}
		defer body.Close()
		for _, k := range []string{"Content-Length", "X-Size", "X-At"} {
			if n, err := strconv.ParseInt(head.Get(k), 10, 64); err == nil {
				w.Header().Set(k, strconv.FormatInt(n, 10))
			}
		}
		if _, err := io.Copy(w, body); err != nil {
			panic(http.ErrAbortHandler) // nobody shall take a half for the whole
		}
		return nil
	})
}

func (e *Engine) fileIn(op string) http.HandlerFunc {
	return e.pass(func(w http.ResponseWriter, r *http.Request, c *wire.Client, q url.Values) error {
		var out json.RawMessage
		if err := c.Send(r.Context(), op, q, r.Body, &out); err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(wire.Line{Done: true, Out: out})
	})
}

// binDays is how long deleted things can be brought back.
const binDays = 30

// Sweep lets old things leave the bins. It looks first, so that it wakes nobody for nothing.
func (e *Engine) Sweep(ctx context.Context) {
	for wait := 10 * time.Minute; ; wait = 24 * time.Hour {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		accounts, err := loadAll[core.Account]("accounts")
		if err != nil {
			continue
		}
		for _, a := range accounts {
			if !stale(a.Name) {
				continue
			}
			c, err := e.keeper(ctx, a.Name)
			if err == nil {
				err = e.away(a.Name, c.Call(ctx, "files.sweep", files.In{Days: binDays}, nil, nil))
			}
			if err != nil {
				slog.Warn("a bin was not emptied", "account", a.Name, "err", err)
			}
		}
	}
}

// stale tells whether something in the bin of an account is old enough to go.
func stale(account string) bool {
	b, err := openBox(account)
	if err != nil {
		return false
	}
	defer b.Close()
	for dir, days := range map[string]int{files.Bin: binDays, files.Bin + "/.parts": 2} {
		d, err := b.OpenFile(dir, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
		if err != nil {
			continue
		}
		names, _ := d.Readdirnames(20_000)
		_ = d.Close()
		if slices.ContainsFunc(names, func(n string) bool {
			if n == ".parts" {
				return false
			}
			at := files.When(n)
			if at.IsZero() {
				st, err := b.Lstat(dir + "/" + n)
				if err != nil {
					return false
				}
				at = st.ModTime()
			}
			return time.Since(at) > time.Duration(days)*24*time.Hour
		}) {
			return true
		}
	}
	return false
}
