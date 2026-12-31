package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// get sends a file, or a piece of one.
func (h *Home) get(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	in := In{Path: q.Get("path")}
	if err := h.check(&in, ""); err != nil {
		return err
	}
	f, st, err := h.open(in.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	at, _ := strconv.ParseInt(q.Get("at"), 10, 64)
	n, err := strconv.ParseInt(q.Get("n"), 10, 64)
	if at = min(max(at, 0), st.Size()); err != nil || n < 0 || n > st.Size()-at {
		n = st.Size() - at
	}
	if _, err := f.Seek(at, io.SeekStart); err != nil {
		return err
	}
	w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	w.Header().Set("X-Size", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("X-At", strconv.FormatInt(st.ModTime().Unix(), 10))
	_, _ = io.CopyN(w, f, n)
	return nil
}

// all sends several things as one archive, which is made while it travels.
func (h *Home) all(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	in := In{Paths: q["path"]}
	if err := h.check(&in, ""); err != nil {
		return err
	}
	if len(in.Paths) == 0 {
		return core.ErrNotFound
	}
	for _, p := range in.Paths {
		if _, err := h.root.Lstat(p); err != nil {
			return err
		}
	}
	j := h.job(r.Context(), &in, nil)
	z, err := newPacker(j, q.Get("kind"), w)
	if err != nil {
		return err
	}
	if err := errors.Join(h.through(j, in.Paths, z, ""), z.Close()); err != nil {
		// Too late for an answer. The connection breaks, so nobody takes a half for the whole.
		panic(http.ErrAbortHandler)
	}
	return nil
}

// put takes a file in one go. The old one stays whole until the new one has arrived completely.
func (h *Home) put(_ http.ResponseWriter, r *http.Request) (any, error) {
	in, err := h.fromQuery(r.URL.Query())
	if err != nil {
		return nil, err
	}
	if in.Path == "." {
		return nil, errStays
	}
	j := h.job(r.Context(), in, nil)
	if r.ContentLength > 0 && j.limited && r.ContentLength > j.left {
		return nil, errFull
	}
	if err := h.root.MkdirAll(path.Dir(in.Path), 0o755); err != nil {
		return nil, err
	}
	f, part, err := fresh(h.root, in.Path)
	if err != nil {
		return nil, err
	}
	name := ""
	_, err = io.CopyBuffer(&metered{j, onlyWriter{f}}, r.Body, make([]byte, 256<<10))
	if err = errors.Join(err, f.Close()); err == nil {
		name, err = settle(h.root, part, in.Path, in.Exists)
	}
	if err != nil {
		_ = h.root.Remove(part)
		return nil, first(j, err)
	}
	return Done{Names: names(name)}, nil
}

func names(name string) []string {
	if name == "" {
		return nil
	}
	return []string{Show(name)}
}

func (h *Home) fromQuery(q url.Values) (*In, error) {
	n := func(k string) int64 { v, _ := strconv.ParseInt(q.Get(k), 10, 64); return max(v, 0) }
	in := &In{Path: q.Get("path"), To: q.Get("to"), Name: q.Get("id"), Exists: q.Get("exists"), At: n("at"), Size: n("size"), Most: n("most")}
	return in, h.check(in, "")
}

// Uploads in parts. The halves lie in the bin, where the customer pays for them and where they leave by themselves.

var rePart = regexp.MustCompile(`^[a-z0-9]{8,64}$`)

type Have struct {
	Have int64 `json:"have"`
}

func partOf(id string) (string, error) {
	if !rePart.MatchString(id) {
		return "", core.ErrNotFound
	}
	return parts + "/" + id, nil
}

// have says how much of an upload has arrived.
func (h *Home) have(_ *job, in *In) (any, error) {
	name, err := partOf(in.Name)
	if err != nil {
		return nil, err
	}
	st, err := h.root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() {
		return Have{}, nil //nolint:nilerr // nothing yet
	}
	return Have{st.Size()}, nil
}

func (h *Home) part(_ http.ResponseWriter, r *http.Request) (any, error) {
	in, err := h.fromQuery(r.URL.Query())
	if err != nil {
		return nil, err
	}
	name, err := partOf(in.Name)
	if err != nil {
		return nil, err
	}
	j := h.job(r.Context(), in, nil)
	if j.limited && in.Size-in.At > j.left {
		return nil, errFull
	}
	if err := h.root.MkdirAll(parts, 0o700); err != nil {
		return nil, err
	}
	f, err := h.root.OpenFile(name, os.O_CREATE|os.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() < in.At {
		return nil, &core.Error{Status: 409, Code: "offset", Msg: core.T("A part of this file is missing. The upload has to start again.", "Bu dosyanın bir parçası eksik. Yükleme yeniden başlamalı.")}
	}
	if err := f.Truncate(in.At); err != nil {
		return nil, err
	}
	if _, err := f.Seek(in.At, io.SeekStart); err != nil {
		return nil, err
	}
	n, err := io.CopyBuffer(&metered{j, onlyWriter{f}}, r.Body, make([]byte, 256<<10))
	if err != nil {
		return nil, first(j, err)
	}
	return Have{in.At + n}, nil
}

// finish puts an upload that is complete where it belongs.
func (h *Home) finish(_ *job, in *In) (any, error) {
	part, err := partOf(in.Name)
	if err != nil {
		return nil, err
	}
	st, err := h.root.Lstat(part)
	if err != nil {
		return nil, err
	}
	if in.Path == "." || !st.Mode().IsRegular() || st.Size() != in.Size {
		return nil, &core.Error{Status: 409, Code: "offset", Msg: core.T("A part of this file is missing. The upload has to start again.", "Bu dosyanın bir parçası eksik. Yükleme yeniden başlamalı.")}
	}
	if err := errors.Join(h.root.Chmod(part, 0o644), h.root.MkdirAll(path.Dir(in.Path), 0o755)); err != nil {
		return nil, err
	}
	name, err := settle(h.root, part, in.Path, in.Exists)
	return Done{Names: names(name)}, err
}

// drop forgets an upload.
func (h *Home) drop(_ *job, in *In) (any, error) {
	name, err := partOf(in.Name)
	if err != nil {
		return nil, err
	}
	return Done{}, gone(h.root.Remove(name))
}

// take unpacks what comes from the files of another account.
func (h *Home) take(_ http.ResponseWriter, r *http.Request) (any, error) {
	in, err := h.fromQuery(r.URL.Query())
	if err != nil {
		return nil, err
	}
	j := h.job(r.Context(), in, nil)
	to, err := h.root.OpenRoot(in.To)
	if err != nil {
		return nil, err
	}
	defer to.Close()
	u := &unpacker{j: j, to: to, exists: in.Exists}
	if in.Exists == "both" {
		u.exists, u.names = "replace", map[string]string{}
	}
	n := 0
	err = tarEntries(r.Body, func(e *Entry) error {
		if n++; n > mostEntries {
			return errMany
		}
		if e.name = within(e.Name); e.name == "" || strings.Count(e.name, "/") > maxDepth {
			return nil
		}
		return u.put(e)
	})
	if err != nil {
		return nil, first(j, err)
	}
	u.end()
	return Done{Out: j.out}, nil
}

// Fetching

const mostFetch = 20 << 30

var errNear = core.Bad("url", core.T("This address is not on the open internet.", "Bu adres açık internette değil."))

// fetch loads a file from the internet. It runs as the customer, so it reaches nothing their own programs could not
// reach, and still every address is looked at when it is dialled: a name can change what it means.
func (h *Home) fetch(j *job, in *In) (any, error) {
	u, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, core.Bad("url", core.T("Write an address that begins with https://", "https:// ile başlayan bir adres yazın."))
	}
	d := net.Dialer{Timeout: 15 * time.Second, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(address)
		if err != nil || !h.reach(a.Addr().Unmap()) {
			return errNear
		}
		return nil
	}}
	t := &http.Transport{DialContext: d.DialContext, TLSClientConfig: h.trust, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: time.Minute, DisableKeepAlives: true, DisableCompression: true, ForceAttemptHTTP2: true}
	c := &http.Client{Transport: t, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || r.URL.Scheme != "https" {
			return core.Bad("url", core.T("This address leads to another one that is not allowed.", "Bu adres izin verilmeyen başka bir adrese yönlendiriyor."))
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(j, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, core.Bad("url", core.T("Write an address that begins with https://", "https:// ile başlayan bir adres yazın.")).With(err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; file download)")
	res, err := c.Do(req)
	if err != nil {
		var known *core.Error
		if errors.As(err, &known) || j.Err() != nil {
			return nil, first(j, err)
		}
		return nil, core.Bad("url", core.T("This address does not answer.", "Bu adres yanıt vermiyor.")).With(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, core.Bad("url", core.Tf("The other server answers with %d.", "Karşı sunucu %d yanıtını veriyor.", res.StatusCode))
	}
	if j.all = max(res.ContentLength, 0); j.limited && j.all > j.left {
		return nil, errFull
	}
	if j.all > mostFetch {
		return nil, core.Bad("url", core.T("This file is too large.", "Bu dosya çok büyük."))
	}
	name, err := Real("name", in.Name)
	if err != nil || strings.Contains(name, "/") {
		return nil, core.Bad("name", core.T("Write a name without a slash.", "Eğik çizgi olmayan bir ad yazın."))
	}
	if name == "." {
		name = nameOf(res)
	}
	to := path.Join(in.To, name)
	if in.Exists == "" && h.taken(to) {
		return nil, there(to)
	}
	f, part, err := fresh(h.root, to)
	if err != nil {
		return nil, err
	}
	n, err := io.CopyBuffer(&metered{j, onlyWriter{f}}, &steady{j, io.LimitReader(res.Body, mostFetch+1), Show(name)}, make([]byte, 256<<10))
	if err == nil && n > mostFetch {
		err = core.Bad("url", core.T("This file is too large.", "Bu dosya çok büyük."))
	}
	if err = errors.Join(err, f.Close()); err == nil {
		to, err = settle(h.root, part, to, in.Exists)
	}
	if err != nil {
		_ = h.root.Remove(part)
		return nil, first(j, err)
	}
	return Done{Names: names(to)}, nil
}

// nameOf is what a downloaded file is called: what the other server says, or the end of the address.
func nameOf(res *http.Response) string {
	name := ""
	if _, p, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err == nil {
		name = p["filename"]
	}
	if name == "" {
		name = path.Base(res.Request.URL.Path)
	}
	name = path.Base(within(strings.ReplaceAll(name, `\`, "/")))
	name = strings.TrimLeft(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name), ".")
	if len(name) > 200 {
		name = name[len(name)-200:]
	}
	if name == "" || name == "/" {
		return fmt.Sprintf("download-%d", time.Now().Unix())
	}
	return strings.ToValidUTF8(name, "_")
}
