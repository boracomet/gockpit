// preview shows the pages with sample data and a stand-in for the engine, only on this computer. It changes nothing.
//
//	go run ./cmd/preview               http://localhost:8099, bora@panel.example or defne@kahve.example, see stand.Password
//	go run ./cmd/preview tui           the terminal view with the same data
//	go run ./cmd/preview -port 8123    somewhere else, as PORT=8123 does
//
// http://panel.ajans.localhost:8099 is the address of a reseller there, and a pretend Google is on the port above.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/stand"
	"github.com/boracomet/gockpit/internal/stand/live"
	"github.com/boracomet/gockpit/internal/tui"
)

func main() {
	usual, err := strconv.Atoi(cmp.Or(os.Getenv("PORT"), "8099"))
	if err != nil {
		log.Fatal(err)
	}
	port := flag.Int("port", usual, "where the pages are")
	flag.Parse()
	ctx := context.Background()
	l, err := live.Start(ctx, *port)
	if err != nil {
		log.Fatal(err)
	}
	if flag.Arg(0) == "tui" {
		err := tui.Run(ctx, api.New("tr"), os.Stdin, os.Stdout)
		l.Stop()
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := signIn(ctx, l, *port); err != nil {
		log.Fatal(err)
	}
	log.Printf("http://localhost:%d", *port)
	pages := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *port), Handler: l.Web.Handler()}
	end := make(chan os.Signal, 1)
	signal.Notify(end, os.Interrupt, syscall.SIGTERM)
	go func() { <-end; _ = pages.Close() }()
	err = pages.ListenAndServe()
	l.Stop() // the sample files are real ones
	if !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// signIn gives the panel names that every browser finds on this computer, and a Google that only pretends.
func signIn(ctx context.Context, l *live.Live, port int) error {
	g := stand.NewGoogle()
	g.URL = fmt.Sprintf("http://localhost:%d", port+1)
	go func() { log.Print(http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port+1), g)) }()
	p := l.Panel
	p.Scheme, p.Google = "http", g.Issuer()
	if err := p.SetSetting(ctx, "hostname:1", "localhost"); err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE addresses SET name = 'panel.ajans.localhost' WHERE name = 'panel.ajans.example'`); err != nil {
		return err
	}
	u, err := p.Root(ctx)
	if err != nil {
		return err
	}
	all, err := p.Addresses(ctx, u)
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.CertUntil > 0 {
			if err := p.SetGoogle(ctx, u, a.ID, g.Client, g.Secret, true); err != nil {
				return err
			}
		}
	}
	return p.SetGoogle(ctx, u, 0, g.Client, g.Secret, false)
}
