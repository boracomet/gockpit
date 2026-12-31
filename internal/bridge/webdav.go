package bridge

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
)

// WebDAV: restic talks to a program called rclone over HTTP/2 on standard input and output. This answers the same
// questions (https://restic.readthedocs.io/en/stable/100_references.html#rest-backend) and passes them on to a WebDAV
// server, for instance Nextcloud or a storage box.

type dav struct {
	base, user, password string
	http                 *http.Client
	made                 sync.Map
}

func runDAV(in io.Reader, out io.Writer) error {
	d := &dav{base: strings.TrimSuffix(os.Getenv("BRIDGE_HOST"), "/"), user: os.Getenv("BRIDGE_USER"), password: os.Getenv("BRIDGE_PASSWORD"), http: davClient()}
	(&http2.Server{}).ServeConn(&pipe{in, out, make(chan struct{})}, &http2.ServeConnOpts{Handler: d})
	return nil
}

func davClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) { return connect(ctx, address) }, TLSHandshakeTimeout: 15 * time.Second,
			ResponseHeaderTimeout: 5 * time.Minute, MaxIdleConnsPerHost: 10, IdleConnTimeout: time.Minute, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // the password stays here
	}
}

// pipe makes standard input and output look like one connection.
type pipe struct {
	io.Reader
	io.Writer
	done chan struct{}
}

func (p *pipe) Close() error {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	return nil
}

type nowhere struct{}

func (nowhere) Network() string { return "pipe" }
func (nowhere) String() string  { return "pipe" }

func (p *pipe) LocalAddr() net.Addr              { return nowhere{} }
func (p *pipe) RemoteAddr() net.Addr             { return nowhere{} }
func (p *pipe) SetDeadline(time.Time) error      { return nil }
func (p *pipe) SetReadDeadline(time.Time) error  { return nil }
func (p *pipe) SetWriteDeadline(time.Time) error { return nil }

func (d *dav) send(ctx context.Context, method, at string, header map[string]string, size int64, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.base+at, body)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	if body != nil {
		req.ContentLength = size
	}
	if d.user != "" {
		req.SetBasicAuth(d.user, d.password)
	}
	return d.http.Do(req)
}

// folder makes a folder with everything above it. Servers refuse a file whose folder is missing.
func (d *dav) folder(ctx context.Context, at string) error {
	if _, ok := d.made.Load(at); ok {
		return nil
	}
	res, err := d.send(ctx, "MKCOL", at, nil, 0, nil)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	switch res.StatusCode {
	case http.StatusCreated, http.StatusMethodNotAllowed, http.StatusOK: // 405: it is there
	case http.StatusConflict, http.StatusNotFound:
		u, err := url.Parse(d.base)
		if err != nil || at == "" && (u.Path == "" || u.Path == "/") {
			return errors.New("the folder cannot be made: 409")
		}
		if at == "" { // above the folder of this collection
			up := &dav{base: d.base[:strings.LastIndexByte(d.base, '/')], user: d.user, password: d.password, http: d.http}
			if err := up.folder(ctx, ""); err != nil {
				return err
			}
		} else if err := d.folder(ctx, strings.TrimSuffix(path.Dir(at), "/")); err != nil {
			return err
		}
		if res, err = d.send(ctx, "MKCOL", at, nil, 0, nil); err != nil {
			return err
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusMethodNotAllowed {
			return fmt.Errorf("the folder cannot be made: %s", res.Status)
		}
	default:
		return fmt.Errorf("the folder cannot be made: %s", res.Status)
	}
	d.made.Store(at, true)
	return nil
}

// place is where a file of the collection lies. The many files of "data" are spread over 256 folders.
func place(kind, name string) string {
	if kind == "data" && len(name) > 2 {
		return "/data/" + name[:2] + "/" + name
	}
	return "/" + kind + "/" + name
}

func known(kind string) bool {
	switch kind {
	case "data", "index", "keys", "locks", "snapshots":
		return true
	}
	return false
}

func (d *dav) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	at := strings.Trim(r.URL.Path, "/")
	kind, name, _ := strings.Cut(at, "/")
	fail := func(err error) {
		fmt.Fprintln(os.Stderr, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
	switch {
	case at == "" && r.Method == http.MethodPost && r.URL.Query().Get("create") == "true":
		for _, k := range []string{"", "/data", "/index", "/keys", "/locks", "/snapshots"} {
			if err := d.folder(r.Context(), k); err != nil {
				fail(err)
				return
			}
		}
	case known(kind) && name == "" && r.Method == http.MethodGet:
		all, err := d.list(r.Context(), kind)
		if err != nil {
			fail(err)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.x.restic.rest.v2")
		_ = json.NewEncoder(w).Encode(all)
	case at == "config", known(kind) && name != "" && !strings.Contains(name, "/"):
		to := "/config"
		if kind != "config" {
			to = place(kind, name)
		}
		if err := d.file(w, r, to); err != nil {
			fail(err)
		}
	default:
		http.NotFound(w, r)
	}
}

func (d *dav) file(w http.ResponseWriter, r *http.Request, at string) error {
	method, header, body, size := r.Method, map[string]string{"Range": r.Header.Get("Range")}, io.Reader(nil), int64(0)
	if r.Method == http.MethodPost {
		if err := d.folder(r.Context(), strings.TrimSuffix(path.Dir(at), "/")); err != nil {
			return err
		}
		method, body, size = http.MethodPut, r.Body, r.ContentLength
	}
	res, err := d.send(r.Context(), method, at, header, size, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		if r.Method == http.MethodPost || r.Method == http.MethodDelete { // restic knows no other good answer
			w.WriteHeader(http.StatusOK)
			return nil
		}
	case res.StatusCode == http.StatusNotFound:
		http.Error(w, "not found", http.StatusNotFound)
		return nil
	default:
		if r.Method == http.MethodPost { // half a file must not look like a whole one
			if res, err := d.send(context.WithoutCancel(r.Context()), http.MethodDelete, at, nil, 0, nil); err == nil {
				_ = res.Body.Close()
			}
		}
		fmt.Fprintln(os.Stderr, "the storage answered", res.Status)
		http.Error(w, res.Status, res.StatusCode)
		return nil
	}
	if n := res.Header.Get("Content-Length"); n != "" {
		w.Header().Set("Content-Length", n)
	}
	if n := res.Header.Get("Content-Range"); n != "" {
		w.Header().Set("Content-Range", n)
	}
	w.WriteHeader(res.StatusCode)
	if r.Method == http.MethodGet {
		_, err = io.Copy(w, res.Body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			panic(http.ErrAbortHandler)
		}
	}
	return nil
}

type davFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (d *dav) list(ctx context.Context, kind string) ([]davFile, error) {
	if kind != "data" {
		all, _, err := d.look(ctx, "/"+kind)
		return all, err
	}
	_, dirs, err := d.look(ctx, "/data")
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	out, room := []davFile{}, make(chan struct{}, 8)
	var bad error
	for _, sub := range dirs {
		room <- struct{}{}
		wg.Go(func() {
			defer func() { <-room }()
			all, _, err := d.look(ctx, "/data/"+sub)
			mu.Lock()
			defer mu.Unlock()
			out, bad = append(out, all...), errors.Join(bad, err)
		})
	}
	wg.Wait()
	return out, bad
}

// look lists one folder. One that is not there is empty.
func (d *dav) look(ctx context.Context, at string) (files []davFile, dirs []string, err error) {
	const ask = `<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><getcontentlength/><resourcetype/></prop></propfind>`
	res, err := d.send(ctx, "PROPFIND", at+"/", map[string]string{"Depth": "1", "Content-Type": "application/xml"}, int64(len(ask)), strings.NewReader(ask))
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	files = []davFile{}
	if res.StatusCode == http.StatusNotFound {
		return files, nil, nil
	}
	if res.StatusCode != http.StatusMultiStatus {
		return nil, nil, fmt.Errorf("the storage answered %s", res.Status)
	}
	var x struct {
		Response []struct {
			Href string `xml:"href"`
			Prop []struct {
				Length string    `xml:"prop>getcontentlength"`
				Folder *struct{} `xml:"prop>resourcetype>collection"`
			} `xml:"propstat"`
		} `xml:"response"`
	}
	if err := xml.NewDecoder(io.LimitReader(res.Body, 256<<20)).Decode(&x); err != nil {
		return nil, nil, err
	}
	own, err := url.Parse(d.base + at)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range x.Response {
		u, err := url.Parse(r.Href)
		if err != nil || strings.Trim(u.Path, "/") == strings.Trim(own.Path, "/") {
			continue
		}
		name, folder, size := path.Base(u.Path), false, int64(0)
		for _, p := range r.Prop {
			folder = folder || p.Folder != nil
			if n, err := strconv.ParseInt(p.Length, 10, 64); err == nil {
				size = n
			}
		}
		if folder {
			dirs = append(dirs, name)
		} else {
			files = append(files, davFile{name, size})
		}
	}
	return files, dirs, nil
}
