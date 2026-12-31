package wire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"github.com/boracomet/gockpit/internal/core"
)

// Answer runs an operation for one request and writes its lines, as Call expects them.
func Answer(w http.ResponseWriter, r *http.Request, name string, f func(ctx context.Context, raw json.RawMessage, log func(string)) (any, error)) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	var mu sync.Mutex
	enc, flush := json.NewEncoder(w), http.NewResponseController(w)
	write := func(l Line) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(l)
		_ = flush.Flush()
	}
	if f == nil {
		write(Line{Done: true, Err: &core.Error{Status: 501, Code: "unknown_op", Msg: core.T("This server runs an older version. Update it first.", "Bu sunucuda eski bir sürüm çalışıyor. Önce güncelleyin.")}})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		slog.Warn("request not read", "op", name, "err", err)
		return
	}
	// The other side waits for a sign of life, and the work may be silent for long. Not before the request is read: the
	// first byte of an answer closes it.
	_ = flush.Flush()
	var out any
	func() {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic in an operation", "op", name, "err", v, "stack", string(debug.Stack()))
				err = errors.New("panic")
			}
		}()
		out, err = f(r.Context(), raw, func(s string) { write(Line{Log: s}) })
	}()
	if err != nil {
		slog.Warn("operation failed", "op", name, "err", err)
		write(Line{Done: true, Err: core.AsError(err)})
		return
	}
	b, err := json.Marshal(out)
	if err != nil {
		write(Line{Done: true, Err: core.ErrServer})
		return
	}
	write(Line{Done: true, Out: b})
}

// Fail answers a transfer that did not work.
func Fail(w http.ResponseWriter, err error) {
	ce := core.AsError(err)
	slog.Warn("transfer failed", "err", err)
	w.Header().Set(Refused, "1")
	w.WriteHeader(ce.Status)
	_ = json.NewEncoder(w).Encode(Line{Done: true, Err: ce})
}

// Step is a line of the log that says how far something is. all is 0 while nobody knows how much there is.
func Step(done, all int64, what string) string {
	return "\x1e" + strconv.FormatInt(done, 10) + " " + strconv.FormatInt(all, 10) + " " + what
}

// StepOf reads such a line.
func StepOf(line string) (done, all int64, what string, ok bool) {
	rest, ok := strings.CutPrefix(line, "\x1e")
	if !ok {
		return 0, 0, "", false
	}
	a, rest, _ := strings.Cut(rest, " ")
	b, what, _ := strings.Cut(rest, " ")
	done, e1 := strconv.ParseInt(a, 10, 64)
	all, e2 := strconv.ParseInt(b, 10, 64)
	return max(done, 0), max(all, 0), what, e1 == nil && e2 == nil
}
