package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// A toolVisit is one database, open in one tool, for one person. The tool runs as the customer the database belongs to,
// inside the slice of that customer, and stops when nobody uses it any more. Nothing listens on a port: the panel hands
// every request to the engine, and the engine asks PHP over a socket. How to get into the database is only in the memory
// of the engine and goes along with each of these requests.

type toolVisit struct {
	id, tool, dir string
	db            Database
	uid           int
	guest         visitor
	began, used   time.Time
	params        map[string]string
}

var dataVisits = struct {
	sync.Mutex
	in map[string]*toolVisit
}{in: map[string]*toolVisit{}}

const (
	visitIdle = 30 * time.Minute
	visitLife = 12 * time.Hour
	visitMost = 3 // at the same time for one account
)

var visitRun = brand.Run + "/visits"

func visitUnit(id string) string { return brand.Bin + "-visit-" + id + ".service" }

type openVisit struct {
	Database
	Tool   string `json:"tool"`
	Locale string `json:"locale"`
}

func (e *Engine) dataVisits() {
	add(e, "visit.open", func(ctx context.Context, in openVisit, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		if in.Name == "" || !kindOf(in.Engine).there() {
			return nil, core.ErrNotFound
		}
		if !slices.Contains(core.DBKindOf(in.Engine).Tools, in.Tool) {
			return nil, core.Bad("tool", core.T("This tool cannot open this database.", "Bu araç bu veritabanını açamaz."))
		}
		v, err := beginVisit(ctx, in)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": v.id}, nil
	})
	add(e, "visit.close", func(ctx context.Context, in struct{ ID string }, _ func(string)) (any, error) {
		endVisits(ctx, func(v *toolVisit) bool { return v.id == in.ID })
		return nil, nil
	})
}

func beginVisit(ctx context.Context, in openVisit) (*toolVisit, error) {
	php := toolPHPVersion()
	if ownVersion(in.Tool) == "" || php == "" {
		return nil, core.Conflict(core.Tf("%s is not installed on this server.", "Bu sunucuda %s kurulu değil.", makers[in.Tool].title))
	}
	uid, gid, err := idsOf(in.Account)
	if err != nil {
		return nil, err
	}
	v := &toolVisit{id: core.Secret(24), tool: in.Tool, dir: ownDir(in.Tool) + "/" + ownVersion(in.Tool), db: in.Database, uid: uid, began: time.Now(), used: time.Now()}
	oldest := func() (id string) {
		dataVisits.Lock()
		defer dataVisits.Unlock()
		n := 0
		for _, o := range dataVisits.in {
			if o.db.Account != in.Account {
				continue
			}
			if n++; id == "" || o.used.Before(dataVisits.in[id].used) {
				id = o.id
			}
		}
		if n < visitMost {
			return ""
		}
		return id
	}()
	if oldest != "" {
		endVisits(ctx, func(o *toolVisit) bool { return o.id == oldest })
	}
	if err := writeStart(v.tool, v.dir); err != nil {
		return nil, err
	}
	run := visitRun + "/" + v.id
	if err := errors.Join(os.MkdirAll(visitRun, 0o711), os.Mkdir(run, 0o700), os.Chown(run, uid, gid)); err != nil {
		return nil, err
	}
	if v.guest, err = kindOf(in.Engine).guest(ctx, in.Database, false); err == nil {
		v.params = visitParams(in, v)
		err = startVisit(ctx, v, php, run)
	}
	if err != nil {
		v.end(ctx)
		return nil, err
	}
	dataVisits.Lock()
	dataVisits.in[v.id] = v
	dataVisits.Unlock()
	return v, nil
}

// visitParams is what the tool gets to know with every request.
func visitParams(in openVisit, v *toolVisit) map[string]string {
	kind := core.DBKindOf(in.Engine)
	p := map[string]string{"VISIT_DB": in.Name, "VISIT_USER": v.guest.name, "VISIT_PASSWORD": v.guest.password, "VISIT_TITLE": kind.Title, "VISIT_SECRET": core.Secret(32), "VISIT_LANG": "en",
		"VISIT_HOST": "127.0.0.1:" + strconv.Itoa(kind.Port), "VISIT_DRIVER": map[string]string{"postgresql": "pgsql", "mongodb": "mongo"}[in.Engine]}
	if in.Locale == "tr" {
		p["VISIT_LANG"] = "tr"
	}
	if k, ok := kindOf(in.Engine).(sqlKind); ok {
		p["VISIT_SOCKET"], p["VISIT_HOST"], p["VISIT_DRIVER"] = k.socket, ":"+k.socket, "server"
	}
	return p
}

func startVisit(ctx context.Context, v *toolVisit, php, run string) error {
	conf := visitRun + "/" + v.id + ".conf"
	if err := os.WriteFile(conf, []byte(`[global]
daemonize = no
error_log = /dev/null
[visit]
listen = `+run+`/php.sock
listen.mode = 0600
pm = ondemand
pm.max_children = 4
pm.process_idle_timeout = 60s
clear_env = yes
php_admin_value[open_basedir] = `+v.dir+`:/tmp
php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec,mail
php_admin_value[session.save_path] = /tmp
php_admin_value[session.gc_maxlifetime] = 43200
php_admin_value[upload_tmp_dir] = /tmp
php_admin_value[sys_temp_dir] = /tmp
php_admin_value[memory_limit] = 256M
php_admin_value[upload_max_filesize] = 512M
php_admin_value[post_max_size] = 520M
php_admin_value[max_execution_time] = 600
php_admin_value[max_input_vars] = 20000
php_admin_value[opcache.memory_consumption] = 48
php_admin_value[mysqli.allow_local_infile] = 0
php_admin_flag[allow_url_fopen] = off
php_admin_flag[display_errors] = off
php_admin_flag[expose_php] = off
`), 0o644); err != nil {
		return err
	}
	args := []string{"--quiet", "--collect", "--unit=" + visitUnit(v.id), "--service-type=notify", "--description=" + brand.Name + " " + v.tool + " " + v.db.Name}
	for _, p := range append([]string{"User=" + v.db.Account, "Group=" + v.db.Account, "Slice=" + slice(v.db.Account), "UMask=0077", "ProtectHome=yes", "ReadWritePaths=" + run,
		"InaccessiblePaths=-" + brand.Etc + " -" + brand.Backups + " -/var/lib/mysql -/var/lib/postgresql -" + ownData("mysql") + " -" + ownData("mongodb"), "RuntimeMaxSec=" + strconv.Itoa(int(visitLife.Seconds()))}, hardened...) {
		args = append(args, "-p", p)
	}
	return cmd{name: "systemd-run", args: append(args, "/usr/sbin/php-fpm"+php, "--nodaemonize", "--fpm-config", conf)}.run(ctx)
}

func (v *toolVisit) end(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	_ = systemctl(ctx, "stop", visitUnit(v.id))
	if v.guest.done != nil {
		v.guest.done()
	}
	_ = errors.Join(os.RemoveAll(visitRun+"/"+v.id), drop(visitRun+"/"+v.id+".conf"))
}

// endVisits ends the visits that which picks.
func endVisits(ctx context.Context, which func(*toolVisit) bool) {
	var over []*toolVisit
	dataVisits.Lock()
	for id, v := range dataVisits.in {
		if which(v) {
			over = append(over, v)
			delete(dataVisits.in, id)
		}
	}
	dataVisits.Unlock()
	for _, v := range over {
		v.end(ctx)
	}
}

// watchVisits ends visits nobody uses any more, and all of them when the engine stops.
func (e *Engine) watchVisits(ctx context.Context) {
	if left, _ := filepath.Glob(visitRun + "/*"); len(left) > 0 { // from an engine that was killed
		_ = systemctl(ctx, "stop", visitUnit("*"))
		_ = os.RemoveAll(visitRun)
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			endVisits(ctx, func(*toolVisit) bool { return true })
			return
		case <-t.C:
			endVisits(ctx, func(v *toolVisit) bool { return time.Since(v.used) > visitIdle || time.Since(v.began) > visitLife })
		}
	}
}

var (
	visitBase = regexp.MustCompile(`^/[a-z]+/[a-zA-Z0-9]{16,64}/$`)
	visitOver = &core.Error{Status: 410, Code: "over", Msg: core.T("This visit is over. Open the database again from the panel.", "Bu ziyaret bitti. Veritabanını panelden yeniden açın.")}
	// what a tool may give away as it lies on the disk
	visitFiles = map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".json": "application/json", ".map": "application/json",
		".png": "image/png", ".gif": "image/gif", ".svg": "image/svg+xml", ".ico": "image/x-icon", ".jpg": "image/jpeg", ".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf"}
)

// serveVisit answers a request the panel passed on. X-Base is the address of the visit at the panel.
func (e *Engine) serveVisit(w http.ResponseWriter, r *http.Request) {
	dataVisits.Lock()
	v := dataVisits.in[r.PathValue("id")]
	if v != nil {
		v.used = time.Now()
	}
	dataVisits.Unlock()
	base := r.Header.Get("X-Base")
	if v == nil {
		fail(w, visitOver)
		return
	}
	if !visitBase.MatchString(base) {
		fail(w, core.ErrNotFound)
		return
	}
	at := r.PathValue("path")
	file := path.Clean("/" + at)[1:]
	if file == "" {
		file = "index.php"
	}
	if kind, ok := visitFiles[path.Ext(file)]; ok && file != "package.json" && file != "composer.json" {
		root, err := os.OpenRoot(v.dir)
		if err != nil {
			fail(w, visitOver)
			return
		}
		defer root.Close()
		f, err := root.Open(file)
		if err != nil {
			fail(w, core.ErrNotFound)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			fail(w, core.ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Cache-Control", "private, max-age=43200")
		http.ServeContent(w, r, "", st.ModTime(), f)
		return
	}
	if !slices.Contains(toolPages[v.tool], file) {
		fail(w, core.ErrNotFound)
		return
	}
	if v.tool == "phpmyadmin" && at == "" && r.URL.RawQuery == "" { // straight to the database, not to the page about the server
		w.Header().Set("Location", base+"index.php?route=/database/structure&db="+url.QueryEscape(v.db.Name))
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	if r.ContentLength < 0 {
		fail(w, &core.Error{Status: 411, Code: "length", Msg: core.T("The browser did not say how large this is.", "Tarayıcı bunun ne kadar büyük olduğunu söylemedi.")})
		return
	}
	c, err := visitDial(v)
	if err != nil {
		slog.Warn("a tool does not answer", "tool", v.tool, "err", err)
		endVisits(r.Context(), func(o *toolVisit) bool { return o == v })
		fail(w, visitOver)
		return
	}
	defer c.Close()
	stop := context.AfterFunc(r.Context(), func() { _ = c.Close() })
	defer stop()
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		host, port = r.Host, "443"
	}
	p := map[string]string{"GATEWAY_INTERFACE": "CGI/1.1", "SERVER_SOFTWARE": brand.Bin, "SERVER_PROTOCOL": "HTTP/1.1", "SERVER_NAME": host, "SERVER_PORT": port, "HTTPS": "on", "REQUEST_SCHEME": "https", "REDIRECT_STATUS": "200",
		"REQUEST_METHOD": r.Method, "QUERY_STRING": r.URL.RawQuery, "REQUEST_URI": base + at, "SCRIPT_NAME": base + file, "SCRIPT_FILENAME": v.dir + "/" + file, "DOCUMENT_ROOT": v.dir, "DOCUMENT_URI": base + file,
		"CONTENT_TYPE": r.Header.Get("Content-Type"), "CONTENT_LENGTH": strconv.FormatInt(r.ContentLength, 10), "REMOTE_ADDR": "127.0.0.1", "HTTP_HOST": r.Host}
	if r.URL.RawQuery != "" {
		p["REQUEST_URI"] += "?" + r.URL.RawQuery
	}
	for k, h := range r.Header {
		switch k {
		case "Proxy", "X-Base", "Authorization", "Content-Type", "Content-Length": // a "Proxy" would become the address of a proxy
		default:
			p["HTTP_"+strings.ReplaceAll(strings.ToUpper(k), "-", "_")] = strings.Join(h, map[bool]string{true: "; ", false: ", "}[k == "Cookie"])
		}
	}
	p["HTTP_ACCEPT_LANGUAGE"] = v.params["VISIT_LANG"]
	for k, x := range v.params {
		p[k] = x
	}
	if err := fcgiCall(c, p, r.Body, w); err != nil {
		slog.Warn("a tool gave no page", "tool", v.tool, "err", err)
		fail(w, &core.Error{Status: 502, Code: "tool", Msg: core.T("The tool gave no answer. Try it again.", "Araç yanıt vermedi. Yeniden deneyin.")})
	}
}

// visitDial reaches the PHP of a visit. The folder of the socket belongs to the customer, so what answers there has to be
// a process of this customer before it hears a word.
func visitDial(v *toolVisit) (net.Conn, error) {
	c, err := net.DialTimeout("unix", visitRun+"/"+v.id+"/php.sock", 5*time.Second)
	if err != nil {
		return nil, err
	}
	if uid, err := PeerUID(c); err != nil || uid != v.uid {
		_ = c.Close()
		return nil, fmt.Errorf("somebody else answers for %s: %d, %v", v.db.Name, uid, err)
	}
	return c, nil
}
