package files

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// clean checks everything that came from outside and turns shown names into real ones.
func (in *In) clean() error {
	var err error
	if in.Path, err = Real("path", in.Path); err != nil {
		return err
	}
	if in.To, err = Real("to", in.To); err != nil {
		return err
	}
	if len(in.Paths) > maxList {
		return core.Bad("paths", core.T("These are too many at once.", "Bir seferde bu kadarı fazla."))
	}
	in.Paths = slices.Clone(in.Paths)
	for i, p := range in.Paths {
		if in.Paths[i], err = Real("paths", p); err != nil {
			return err
		}
	}
	if !slices.Contains([]string{"", "replace", "both", "skip"}, in.Exists) {
		return core.Bad("exists", core.T("Choose replace, both or skip.", "replace, both ya da skip seçin."))
	}
	return nil
}

// check makes the paths of a request real ones, and keeps them where whoever sent it may be.
func (h *Home) check(in *In, op string) error {
	if err := in.clean(); err != nil {
		return err
	}
	return h.root.admit(in, op)
}

func (h *Home) ops() map[string]func(*job, *In) (any, error) {
	return map[string]func(*job, *In) (any, error){
		"list": h.list, "tree": h.tree, "info": h.info, "size": h.size, "find": h.find, "clash": h.clash,
		"read": h.read, "write": h.write, "mkdir": h.mkdir, "copy": h.copy, "move": h.move, "chmod": h.chmod,
		"remove": h.remove, "bin": h.bin, "restore": h.restore, "empty": h.empty, "sweep": h.sweep,
		"pack": h.pack, "unpack": h.unpack, "peek": h.peek, "fetch": h.fetch,
		"have": h.have, "finish": h.finish, "drop": h.drop,
	}
}

// Ops are the names of all operations, for the engine that passes them on.
func Ops() (out []string) {
	for name := range (*Home)(nil).ops() {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Handler answers the engine.
func (h *Home) Handler() http.Handler {
	ops := (*Home)(nil).ops()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/{op}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("op")
		op := strings.TrimPrefix(name, "files.")
		if ops[op] == nil {
			wire.Answer(w, r, name, nil)
			return
		}
		wire.Answer(w, r, name, func(ctx context.Context, raw json.RawMessage, log func(string)) (any, error) {
			in := &In{}
			if err := json.Unmarshal(raw, in); err != nil {
				return nil, core.ErrNotFound.With(err)
			}
			h, err := h.fenced(in.Within)
			if err != nil {
				return nil, err
			}
			defer h.unfence()
			if err := h.check(in, op); err != nil {
				return nil, err
			}
			out, err := h.ops()[op](h.job(ctx, in, log), in)
			return out, readable(err)
		})
	})
	stream := func(f func(*Home, http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			h, err := h.fenced(r.URL.Query()["within"])
			if err == nil {
				defer h.unfence()
				err = f(h, w, r)
			}
			if err != nil {
				wire.Fail(w, readable(err))
			}
		}
	}
	taking := func(f func(*Home, http.ResponseWriter, *http.Request) (any, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var out any
			h, err := h.fenced(r.URL.Query()["within"])
			if err == nil {
				defer h.unfence()
				out, err = f(h, w, r)
			}
			if err != nil {
				wire.Fail(w, readable(err))
				return
			}
			raw, _ := json.Marshal(out)
			_ = json.NewEncoder(w).Encode(wire.Line{Done: true, Out: raw})
		}
	}
	mux.HandleFunc("GET /v1/files.get", stream((*Home).get))
	mux.HandleFunc("GET /v1/files.all", stream((*Home).all))
	mux.HandleFunc("PUT /v1/files.put", taking((*Home).put))
	mux.HandleFunc("PUT /v1/files.part", taking((*Home).part))
	mux.HandleFunc("PUT /v1/files.take", taking((*Home).take))
	return mux
}

// idle is how long the program waits for more work before it ends. It costs memory of the customer while it runs.
const idle = 90 * time.Second

// Serve is the program that runs as the customer. systemd opened the socket for it, which only root can reach, and
// starts it again when somebody knocks.
func Serve(ctx context.Context, dir string) error {
	if os.Getuid() < 1000 {
		return errors.New("this only runs as a customer")
	}
	harden()
	if os.Getenv("LISTEN_FDS") != "1" {
		return errors.New("this is started by the engine")
	}
	l, err := net.FileListener(os.NewFile(3, "socket"))
	if err != nil {
		return err
	}
	h, err := Open(path.Clean(dir))
	if err != nil {
		return err
	}
	defer h.Close()
	var busy atomic.Int64
	last := atomic.Int64{}
	last.Store(time.Now().Unix())
	inner := h.Handler()
	s := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		busy.Add(1)
		defer func() { last.Store(time.Now().Unix()); busy.Add(-1) }()
		inner.ServeHTTP(w, r)
	})}
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
			case <-t.C:
				if busy.Load() > 0 || time.Now().Unix()-last.Load() < int64(idle/time.Second) {
					continue
				}
			}
			stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.Shutdown(stop)
			cancel()
			return
		}
	}()
	if err := s.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
