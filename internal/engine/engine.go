// Package engine is the part that runs as root. It knows a fixed list of operations, checks every value itself and
// never runs a command line that somebody else wrote, except as that customer and inside their sandbox.
package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

type Engine struct {
	mu      sync.Mutex // one change to the machine at a time
	apt     sync.Mutex
	ops     map[string]op
	jobs    scheduler
	wall    wall
	door    *time.Timer // the panel is closed on trial, see vpn.go; guarded by the lock of the wall
	follows follows
	albums  albums
	kennel  kennel
	known   knownSelf

	scanning atomic.Bool
	since    time.Time
}

type op func(ctx context.Context, raw json.RawMessage, log func(string)) (any, error)

func New() *Engine {
	e := &Engine{ops: map[string]op{}, since: time.Now()}
	e.albums.wake = make(chan struct{}, 1)
	e.system()
	e.watchdog()
	e.doctor()
	e.history()
	e.sites()
	e.gates()
	e.web()
	e.databases()
	e.files()
	e.scans()
	e.services()
	e.visitors()
	e.tunnels()
	e.takeover()
	e.vpn()
	return e
}

// add registers an operation with the type of its input.
func add[T any](e *Engine, name string, f func(ctx context.Context, in T, log func(string)) (any, error)) {
	e.ops[name] = func(ctx context.Context, raw json.RawMessage, log func(string)) (any, error) {
		var in T
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, core.Bad("", core.T("The engine did not understand this request.", "Motor bu isteği anlamadı.")).With(err)
			}
		}
		return f(ctx, in, log)
	}
}

// Handler serves the operations. Who may connect is decided by whoever opens the listener.
func (e *Engine) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/{op}", e.serveOp)
	mux.HandleFunc("GET /v1/files.get", e.fileGet)
	mux.HandleFunc("PUT /v1/files.put", e.filePut)
	mux.HandleFunc("GET /v1/vault.get", e.vaultGet)
	mux.HandleFunc("PUT /v1/vault.put", e.vaultPut)
	mux.HandleFunc("PUT /v1/import.put", e.importPut)
	mux.HandleFunc("GET /v1/move.file", e.moveGet)
	mux.HandleFunc("PUT /v1/move.file", e.movePut)
	mux.HandleFunc("GET /v1/move.mail", e.mailGet)
	mux.HandleFunc("PUT /v1/move.mail", e.mailPut)
	mux.HandleFunc("PUT /v1/db.import", e.dbImport)
	mux.HandleFunc("GET /v1/db.export", e.dbExport)
	return mux
}

func (e *Engine) serveOp(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("op")
	f := e.ops[name]
	w.Header().Set("Content-Type", "application/x-ndjson")
	var mu sync.Mutex
	enc, flush := json.NewEncoder(w), http.NewResponseController(w)
	write := func(l wire.Line) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(l)
		_ = flush.Flush()
	}
	if f == nil {
		write(wire.Line{Done: true, Err: &core.Error{Status: 501, Code: "unknown_op", Msg: core.T("This server runs an older version. Update it first.", "Bu sunucuda eski bir sürüm çalışıyor. Önce güncelleyin.")}})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		return
	}
	var out any
	func() {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic in an operation", "op", name, "err", v, "stack", string(debug.Stack()))
				err = errors.New("panic")
			}
		}()
		out, err = f(r.Context(), raw, func(s string) { write(wire.Line{Log: s}) })
	}()
	if err != nil {
		slog.Warn("operation failed", "op", name, "err", err)
		write(wire.Line{Done: true, Err: core.AsError(err)})
		return
	}
	b, err := json.Marshal(out)
	if err != nil {
		write(wire.Line{Done: true, Err: core.ErrServer})
		return
	}
	write(wire.Line{Done: true, Out: b})
}

func fail(w http.ResponseWriter, err error) {
	ce := core.AsError(err)
	slog.Warn("transfer failed", "err", err)
	w.WriteHeader(ce.Status)
	_ = json.NewEncoder(w).Encode(wire.Line{Done: true, Err: ce})
}

// Commands

var quiet = func(string) {}

type cmd struct {
	name string
	args []string
	in   io.Reader
	out  io.Writer // nil: lines go to log
	env  []string
	log  func(string)
	dir  string
}

// run starts a program with fixed arguments, without a shell. Its last lines are part of the error.
func (c cmd) run(ctx context.Context) error {
	x := exec.CommandContext(ctx, c.name, c.args...)
	x.Cancel = func() error { return x.Process.Signal(os.Interrupt) }
	x.WaitDelay = 10 * time.Second
	x.Env = append([]string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "HOME=/root", "DEBIAN_FRONTEND=noninteractive"}, c.env...)
	x.Stdin, x.Dir = c.in, c.dir
	tail := &tail{log: c.log}
	x.Stderr = tail
	if c.out != nil {
		x.Stdout = c.out
	} else {
		x.Stdout = tail
	}
	err := x.Run()
	tail.end()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &toolError{name: filepath.Base(c.name), err: err, said: tail.text()}
}

type toolError struct {
	name string
	err  error
	said string
}

func (e *toolError) Error() string { return e.name + ": " + e.err.Error() + ": " + e.said }
func (e *toolError) Unwrap() error { return e.err }

// tail cuts output into lines, passes them on and remembers the last ones.
type tail struct {
	mu   sync.Mutex
	log  func(string)
	part []byte
	last []string
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.part = append(t.part, b...)
	for {
		i := bytes.IndexAny(t.part, "\n\r")
		if i < 0 {
			break
		}
		t.line(string(t.part[:i]))
		t.part = t.part[i+1:]
	}
	if len(t.part) > 16<<10 {
		t.line(string(t.part))
		t.part = nil
	}
	return len(b), nil
}

func (t *tail) line(s string) {
	s = strings.TrimRight(s, " \t")
	if s == "" {
		return
	}
	if t.last = append(t.last, s); len(t.last) > 12 {
		t.last = t.last[1:]
	}
	if t.log != nil {
		t.log(s)
	}
}

func (t *tail) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.part) > 0 {
		t.line(string(t.part))
		t.part = nil
	}
}

func (t *tail) text() string { return strings.Join(t.last, "\n") }

func run(ctx context.Context, name string, args ...string) error {
	return cmd{name: name, args: args}.run(ctx)
}

func output(ctx context.Context, name string, args ...string) (string, error) {
	var b bytes.Buffer
	err := cmd{name: name, args: args, out: &b}.run(ctx)
	return strings.TrimSpace(b.String()), err
}

func has(program string) bool {
	_, err := exec.LookPath(program)
	return err == nil
}

func systemctl(ctx context.Context, args ...string) error { return run(ctx, "systemctl", args...) }

// Files of the engine

// write puts a whole file in place at once, so no program ever reads half of one. It reports whether anything changed.
func write(path, content string, mode os.FileMode) (changed bool, err error) {
	return writeFor(path, content, mode, 0)
}

// groupOf is the number of a group, or 0 when there is none of this name.
func groupOf(name string) int {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(g.Gid)
	return n
}

// writeFor does so for files that a group may read and others may not.
func writeFor(path, content string, mode os.FileMode, gid int) (changed bool, err error) {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		if gid != 0 {
			err = os.Chown(path, 0, gid)
		}
		return false, errors.Join(err, os.Chmod(path, mode))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(content)
	if gid != 0 {
		err = errors.Join(err, f.Chown(0, gid))
	}
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err != nil {
		return false, err
	}
	return true, os.Rename(f.Name(), path)
}

func drop(paths ...string) error {
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// What the engine remembers, one JSON file each.

func statePath(kind, name string) string {
	return filepath.Join(brand.Etc, "state", kind, name+".json")
}

func save(kind, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(brand.Etc, "state", kind), 0o700); err != nil {
		return err
	}
	_, err = write(statePath(kind, name), string(b), 0o600)
	return err
}

func load[T any](kind, name string) (v T, err error) {
	b, err := os.ReadFile(statePath(kind, name))
	if errors.Is(err, os.ErrNotExist) {
		return v, core.ErrNotFound
	}
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(b, &v)
}

func loadAll[T any](kind string) (all []T, err error) {
	files, err := filepath.Glob(filepath.Join(brand.Etc, "state", kind, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		v, err := load[T](kind, strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		all = append(all, v)
	}
	return all, nil
}

func lastLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 512<<10 {
		_, _ = f.Seek(-512<<10, io.SeekEnd)
	}
	var out []string
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		if out = append(out, s.Text()); len(out) > n {
			out = out[1:]
		}
	}
	return out
}
