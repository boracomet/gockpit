// releases asks the makers of every program of the shop for their newest version, and says which ones cannot be checked.
//
//	go run ./scripts/lab/releases            a list
//	go run ./scripts/lab/releases -sql arm64  the same as rows for the database of a lab server, which may not ask GitHub
//	                                          more than 60 times an hour. GITHUB_TOKEN raises that here.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/panel"
)

func get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "hosting-panel")
	if t := os.Getenv("GITHUB_TOKEN"); t != "" && strings.HasPrefix(url, "https://api.github.com/") {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	return io.ReadAll(res.Body)
}

func main() {
	arch, sql := "amd64", len(os.Args) > 1 && os.Args[1] == "-sql"
	if len(os.Args) > 2 {
		arch = os.Args[2]
	}
	ctx, end := context.WithTimeout(context.Background(), 5*time.Minute)
	defer end()
	type answer struct {
		key string
		r   panel.Release
		err error
	}
	out := make([]answer, len(panel.Catalog))
	var all sync.WaitGroup
	room := make(chan struct{}, 6)
	for i, a := range panel.Catalog {
		all.Go(func() {
			room <- struct{}{}
			defer func() { <-room }()
			out[i].key, out[i].r, out[i].err = panel.AskRelease(ctx, get, a.Name, arch, "8.4")
		})
	}
	all.Wait()
	bad := 0
	for i, a := range out {
		switch {
		case a.err != nil:
			bad++
			fmt.Fprintln(os.Stderr, "BAD", panel.Catalog[i].Name, a.err)
		case sql:
			raw, _ := json.Marshal(a.r)
			fmt.Printf("INSERT OR REPLACE INTO releases (app, data, at) VALUES ('%s', '%s', strftime('%%s','now') + 86400);\n", a.key, strings.ReplaceAll(string(raw), "'", "''"))
		default:
			sum, _, _ := strings.Cut(a.r.Sum, ":")
			fmt.Printf("%-24s %-16s %-7s %s\n", a.key, a.r.Version, sum, a.r.File)
		}
	}
	if bad > 0 {
		os.Exit(1)
	}
}
