package engine

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/visit"
)

const (
	mostLooks = 60 // in one request
	looksRoom = 5  // at the same time
)

// lookAt asks the web server on this machine for one page of each site. Names are not looked up and nothing leaves the
// machine: a site is only told apart by the name in the request, as for every visitor.
func lookAt(ctx context.Context, in []core.Look) ([]core.Seen, error) {
	if len(in) > mostLooks {
		return nil, core.ErrDenied
	}
	out := make([]core.Seen, len(in))
	room := make(chan struct{}, looksRoom)
	var all sync.WaitGroup
	for i, q := range in {
		out[i] = core.Seen{ID: q.ID, Why: "gone"}
		path, err := core.WatchPath("path", q.Path)
		if err != nil {
			return nil, err
		}
		s, err := siteByID(q.ID)
		if err != nil || s.Suspended || s.Kind.App() && s.App.Stopped {
			continue
		}
		room <- struct{}{}
		all.Go(func() {
			defer func() { <-room }()
			out[i] = visit.Page(ctx, here, visit.Question{Names: s.Names(), Path: path, Word: q.Word})
			out[i].ID = q.ID
		})
	}
	all.Wait()
	return out, ctx.Err()
}

func here(ctx context.Context, port string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", port))
}
