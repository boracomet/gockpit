// Package live runs the whole panel with sample data and a stand-in for the engine, for tests and for cmd/preview.
package live

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/web"
)

type Live struct {
	Engine *stand.Engine
	Panel  *panel.Panel
	Web    *web.Server
	Stop   func()
}

// Start fills an empty folder of its own and answers the command line on a socket there. The path of a socket may only be
// about a hundred letters long, so the folder has a short name.
func Start(ctx context.Context, port int) (*Live, error) {
	dir, err := os.MkdirTemp("", "gp")
	if err != nil {
		return nil, err
	}
	e, stop, err := stand.Start(dir)
	if err != nil {
		return nil, err
	}
	p, err := panel.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	p.Lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, nil } // the names of the sample do not exist
	if err := stand.Fill(ctx, p); err != nil {
		return nil, err
	}
	s, err := web.New(p, os.Args[0], port)
	if err != nil {
		return nil, err
	}
	api.Socket = filepath.Join(dir, "p.sock")
	l, err := net.Listen("unix", api.Socket)
	if err != nil {
		return nil, err
	}
	local := &http.Server{Handler: s.Local()}
	go func() { _ = local.Serve(l) }()
	go p.Deliver(ctx)
	return &Live{e, p, s, func() { _ = local.Close(); stop(); _ = os.RemoveAll(dir) }}, nil
}
