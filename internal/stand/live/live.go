// Package live runs the whole panel with sample data and a stand-in for the engine, for tests and for cmd/preview.
package live

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/stand/pgtest"
	"github.com/boracomet/gockpit/internal/web"
)

type Live struct {
	Engine *stand.Engine
	Panel  *panel.Panel
	Cloud  *cftest.API  // stands in for Cloudflare
	Names  *stand.Names // stands in for all name servers
	Web    *web.Server
	Tools  http.Handler  // what answers at the port of the tools
	Later  *atomic.Int64 // moves the clock of the panel forward, while it works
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
	place, drop, err := pgtest.New()
	if err != nil {
		return nil, err
	}
	if place != "" {
		if err := panel.ChoosePlace(ctx, dir, place); err != nil {
			return nil, err
		}
	}
	auth.Quick()
	p, err := panel.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	later := &atomic.Int64{}
	p.Now = func() time.Time { return time.Now().Add(time.Duration(later.Load())) }
	names := stand.NewNames()
	p.Names = names.Asker()
	p.Lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, nil } // the names of the sample do not exist
	// Samples never ask a real authority for a certificate.
	if err := p.SetSetting(ctx, "acme_directory", "http://127.0.0.1:9/"); err != nil {
		return nil, err
	}
	if err := stand.Fill(ctx, p); err != nil {
		return nil, err
	}
	names.Give("198.51.100.53", "kahve.example", core.Record{Name: "@", Type: "NS", Value: "ns1.old.example"}, core.Record{Name: "@", Type: "A", Value: "198.51.100.20"}, core.Record{Name: "www", Type: "CNAME", Value: "kahve.example"},
		core.Record{Name: "@", Type: "MX", Value: "mx.old.example", Prio: 10}, core.Record{Name: "@", Type: "TXT", Value: "v=spf1 include:old.example ~all"}, core.Record{Name: "blog", Type: "CNAME", Value: "sites.old.example"}, core.Record{Name: "_dmarc", Type: "TXT", Value: "v=DMARC1; p=none"})
	cloud := cftest.New("kahve.example", "rapor.example")
	at, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	far := &http.Server{Handler: cloud}
	go func() { _ = far.Serve(at) }()
	p.API = "http://" + at.Addr().String() + "/client/v4"
	if err := stand.Link(ctx, p, cloud); err != nil {
		return nil, err
	}
	s, err := web.New(p, os.Args[0], port)
	if err != nil {
		return nil, err
	}
	tools := s.Tools(core.ToolPort(port))
	api.Socket = filepath.Join(dir, "p.sock")
	l, err := net.Listen("unix", api.Socket)
	if err != nil {
		return nil, err
	}
	local := &http.Server{Handler: s.Local()}
	go func() { _ = local.Serve(l) }()
	go p.Deliver(ctx)
	return &Live{e, p, cloud, names, s, tools, later, func() { _ = local.Close(); _ = far.Close(); stop(); drop(); _ = os.RemoveAll(dir) }}, nil
}
