// releases asks the makers of every program of the shop for their newest version, and says which ones cannot be checked.
//
//	go run ./scripts/lab/releases            a list
//	go run ./scripts/lab/releases -sql arm64  the same as rows for the database of a lab server, which may not ask GitHub
//	                                          more than 60 times an hour. GITHUB_TOKEN raises that here.
//	go run ./scripts/lab/releases -old arm64  rows with the release before the newest one, to try updates. Makers that keep
//	                                          no list a program can read are left out.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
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

// before hides the release called newest, and everything after it, from the lists of GitHub, npm and PyPI.
func before(newest string) func(context.Context, string) ([]byte, error) {
	older := func(all []string) string {
		best := ""
		for _, v := range all {
			if strings.Trim(v, "0123456789.") == "" && compare(v, newest) < 0 && (best == "" || compare(v, best) > 0) {
				best = v
			}
		}
		return best
	}
	return func(ctx context.Context, url string) ([]byte, error) {
		switch {
		case strings.HasPrefix(url, "https://api.github.com/"):
			if strings.HasSuffix(url, "/latest") {
				return []byte("{}"), nil
			}
			raw, err := get(ctx, url)
			var all []map[string]any
			if err != nil || json.Unmarshal(raw, &all) != nil {
				return raw, err
			}
			number := func(x map[string]any) string {
				tag, _ := x["tag_name"].(string)
				return tag[max(0, strings.IndexAny(tag, "0123456789")):]
			}
			all = slices.DeleteFunc(all, func(x map[string]any) bool { return compare(number(x), newest) >= 0 })
			slices.SortStableFunc(all, func(a, b map[string]any) int { return compare(number(b), number(a)) })
			return json.Marshal(all)
		case strings.HasPrefix(url, "https://registry.npmjs.org/") && strings.HasSuffix(url, "/latest"):
			url = strings.TrimSuffix(url, "/latest")
			raw, err := get(ctx, url)
			var x struct{ Versions map[string]json.RawMessage }
			if err != nil || json.Unmarshal(raw, &x) != nil {
				return raw, err
			}
			return get(ctx, url+"/"+older(slices.Collect(maps.Keys(x.Versions))))
		case strings.HasPrefix(url, "https://pypi.org/pypi/"):
			raw, err := get(ctx, url)
			var x struct{ Releases map[string]json.RawMessage }
			if err != nil || json.Unmarshal(raw, &x) != nil {
				return raw, err
			}
			return get(ctx, strings.TrimSuffix(url, "json")+older(slices.Collect(maps.Keys(x.Releases)))+"/json")
		}
		return nil, errors.New("no list")
	}
}

func compare(a, b string) int {
	part := func(s string) []int {
		out := []int{}
		for _, n := range strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
			i, _ := strconv.Atoi(n)
			out = append(out, i)
		}
		return out
	}
	return slices.Compare(part(a), part(b))
}

func main() {
	old := len(os.Args) > 1 && os.Args[1] == "-old"
	arch, sql := "amd64", old || len(os.Args) > 1 && os.Args[1] == "-sql"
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
			if old && out[i].err == nil {
				out[i].key, out[i].r, out[i].err = panel.AskRelease(ctx, before(out[i].r.Version), a.Name, arch, "8.4")
			}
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
