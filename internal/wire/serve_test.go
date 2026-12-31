package wire

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// What is asked for arrives over a real socket, and so does the answer: lines while the work goes on, and mistakes.
func TestAnswer(t *testing.T) {
	at := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch op := r.URL.Path[len("/v1/"):]; op {
			case "echo":
				Answer(w, r, op, func(_ context.Context, raw json.RawMessage, log func(string)) (any, error) {
					log("half")
					return raw, nil
				})
			case "slow":
				Answer(w, r, op, func(context.Context, json.RawMessage, func(string)) (any, error) {
					time.Sleep(300 * time.Millisecond)
					return nil, core.ErrNotFound
				})
			case "panic":
				Answer(w, r, op, func(context.Context, json.RawMessage, func(string)) (any, error) { panic("x") })
			default:
				Answer(w, r, op, nil)
			}
		}))
	}()
	defer l.Close()
	for name, c := range map[string]*Client{"engine": Local(at), "keeper": Bound(at, 150*time.Millisecond, 1<<20)} {
		var out struct{ Name string }
		said := ""
		if err := c.Call(t.Context(), "echo", map[string]string{"Name": "kahve"}, &out, func(s string) { said += s }); err != nil || out.Name != "kahve" || said != "half" {
			t.Errorf("%s: %v %q %q", name, err, out.Name, said)
		}
		for op, code := range map[string]string{"slow": "not_found", "panic": "internal", "other": "unknown_op"} { // the headers come at once, so slow work is no silence
			if err := c.Call(t.Context(), op, struct{}{}, nil, nil); core.AsError(err).Code != code {
				t.Errorf("%s: %s says %v", name, op, err)
			}
		}
	}
}
