package foreign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/boracomet/gockpit/internal/core"
)

// Whoever made an archive, or runs the server files are fetched from, can make the reader of it take all the memory there
// is. So all of this runs in a process of its own that the engine starts, locks in and ends when it takes too much.

// Question tells that process what to do. It comes over the standard input, because everybody on a server can see the
// words a program was started with.
type Question struct {
	What    string   `json:"what"` // fetch, read, add or fit
	From    From     `json:"from"`
	Options Options  `json:"options"`
	Account string   `json:"account"`
	Taken   []string `json:"taken"`
}

// Answer is the last thing it writes.
type Answer struct {
	Found core.Found  `json:"found"`
	Was   string      `json:"was"`
	Lost  int         `json:"lost"`
	Error *core.Error `json:"error,omitempty"`
	Cause string      `json:"cause,omitempty"` // for the log of the engine
}

const (
	Ready      = "ready\n" // comes before the answer, so that nobody takes a process that never ran for one that was ended
	MostAnswer = 8 << 20
)

// ErrHuge is for what would take more memory than there is for it.
var ErrHuge = core.Bad("file", core.T("This archive is too large to be read.", "Bu arşiv okunamayacak kadar büyük."))

// Run is that process. It answers also when something went wrong.
func Run(ctx context.Context, dir string, in io.Reader, out io.Writer, log func(string)) error {
	if _, err := io.WriteString(out, Ready); err != nil {
		return err
	}
	var q Question
	if err := json.NewDecoder(in).Decode(&q); err != nil {
		return err
	}
	a, err := q.do(ctx, dir, log)
	if err != nil {
		a = Answer{Error: core.AsError(err), Cause: err.Error()}
	}
	return json.NewEncoder(out).Encode(a)
}

func (q *Question) do(ctx context.Context, dir string, log func(string)) (a Answer, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = errBroken.With(fmt.Errorf("panic: %v", v))
		}
	}()
	switch q.What {
	case "fetch":
		a.Was, a.Lost, err = Fetch(ctx, dir, q.From, q.Options.Most, log)
	case "read":
		a.Found, err = Read(dir, q.Options, log)
	case "add":
		a.Found, err = Add(dir, q.Options, log)
	case "fit":
		a.Found, err = Fit(dir, q.Account, q.Taken)
	default:
		err = errors.New("unknown question " + q.What)
	}
	return a, err
}
