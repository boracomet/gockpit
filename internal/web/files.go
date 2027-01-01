package web

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
)

// fileForm is what the pages of the file manager send. folder and name stand for a path, for forms without a script.
type fileForm struct {
	files.In
	Folder string `json:"folder"`
	Into   int64  `json:"into"` // the account the target belongs to, when it is another one
}

// filesAt is the address of a folder.
func filesAt(user int64, p string) string {
	return "/files?" + url.Values{"user": {strconv.FormatInt(user, 10)}, "path": {p}}.Encode()
}

// who is the account whose files are open.
func (r *req) who() int64 { return cmp.Or(r.user(), r.U.ID) }

func (r *req) at() string { return r.DefaultQuery("path", "sites") }

func (s *Server) files() {
	call := func(r *req, op string, in files.In, out any) error {
		return r.P.FileCall(r.Request.Context(), r.U, r.user(), op, in, out)
	}
	s.get(anyone, "/files", "files", func(r *req) (any, error) {
		p := r.at()
		if m := r.U.Mate; m != nil && m.Rights.Only && r.Query("path") == "" && !wantsJSON(r.Context) { // straight to the only folder they have
			if all, err := r.sites(0); err == nil && len(all) == 1 {
				p = "sites/" + all[0].Dir
			}
		}
		f := files.Folder{Files: []files.File{}, Packs: []string{}}
		if err := call(r, "list", files.In{Path: p}, &f); err != nil {
			if core.AsError(err).Code == "conflict" && !wantsJSON(r.Context) {
				return gin.H{"path": p, "files": f.Files, "problem": core.AsError(err).Msg, "user": 0}, nil
			}
			return nil, err
		}
		return gin.H{"path": f.Path, "files": f.Files, "more": f.More, "can": f.Can && !r.U.ReadOnly, "packs": f.Packs, "user": r.who()}, nil
	})
	s.get(anyone, "/files/places", "", func(r *req) (any, error) { return r.P.FilePlaces(r.Request.Context(), r.U) })
	s.get(anyone, "/files/tree", "", func(r *req) (any, error) {
		out := []files.Branch{}
		return &out, call(r, "tree", files.In{Path: r.Query("path"), To: r.Query("to")}, &out)
	})
	s.get(anyone, "/files/size", "", func(r *req) (any, error) {
		var out files.Size
		return &out, call(r, "size", files.In{Paths: r.QueryArray("path")}, &out)
	})
	s.get(anyone, "/files/info", "file-info", func(r *req) (any, error) {
		var out files.Info
		if err := call(r, "info", files.In{Path: r.Query("path")}, &out); err != nil {
			return nil, err
		}
		out.Can = out.Can && !r.U.ReadOnly
		if wantsJSON(r.Context) {
			return out, nil
		}
		return gin.H{"file": out, "user": r.who()}, nil
	})
	s.get(anyone, "/files/find", "file-find", func(r *req) (any, error) {
		in := files.In{Path: r.at(), Name: r.Query("name"), Text: r.Query("text")}
		out := files.Hits{Hits: []files.Hit{}}
		if in.Name+in.Text != "" || wantsJSON(r.Context) {
			if err := call(r, "find", in, &out); err != nil {
				return nil, err
			}
		}
		return gin.H{"path": in.Path, "name": in.Name, "text": in.Text, "hits": out.Hits, "more": out.More, "user": r.who()}, nil
	})
	s.get(anyone, "/files/bin", "file-bin", func(r *req) (any, error) {
		out := []files.Gone{}
		if err := call(r, "bin", files.In{}, &out); err != nil {
			return nil, err
		}
		return gin.H{"files": out, "user": r.who()}, nil
	})
	s.get(anyone, "/files/peek", "file-peek", func(r *req) (any, error) {
		var out files.Peek
		p := r.Query("path")
		if err := call(r, "peek", files.In{Path: p}, &out); err != nil {
			return nil, err
		}
		return gin.H{"path": p, "folder": path.Dir(p), "files": out.Files, "count": out.Count, "folders": out.Folders, "bytes": out.Bytes, "more": out.More, "user": r.who()}, nil
	})
	s.get(anyone, "/files/edit", "file-edit", func(r *req) (any, error) {
		var out files.Text
		p := r.Query("path")
		if err := call(r, "read", files.In{Path: p, Charset: r.Query("charset")}, &out); err != nil {
			return nil, err
		}
		return gin.H{"path": p, "text": out.Text, "mark": out.Mark, "charset": out.Charset, "lines": out.Lines, "size": out.Size, "at": out.At, "user": r.who(), "folder": path.Dir(p), "sets": files.Charsets}, nil
	})

	// Transfers
	s.router.GET("/files/get", s.in(anyone, func(r *req) error {
		body, head, err := r.P.FileGet(r.Request.Context(), r.U, r.user(), r.Query("path"), 0, -1)
		if err != nil {
			return err
		}
		return send(r.Context, body, files.Look(path.Base(r.Query("path"))), head.Get("Content-Length"))
	}))
	// Many names do not fit into an address, so this can be a form as well.
	all := s.in(anyone, func(r *req) error {
		_ = r.Request.ParseForm()
		paths, kind := r.Request.Form["path"], cmp.Or(r.Request.Form.Get("kind"), "zip")
		if len(paths) == 0 {
			return core.ErrNotFound
		}
		body, err := r.P.FileAll(r.Request.Context(), r.U, r.user(), paths, kind)
		if err != nil {
			return err
		}
		name := path.Base(paths[0])
		if len(paths) > 1 {
			if name = path.Base(path.Dir(paths[0])); name == "." || name == "/" {
				name = "files"
			}
		}
		return send(r.Context, body, files.Look(name)+"."+kind, "")
	})
	s.router.GET("/files/all", all)
	s.router.POST("/files/all", all)
	s.router.GET("/files/view", s.in(anyone, s.fileView))
	s.router.PUT("/files/put", s.in(anyone, func(r *req) error {
		var out files.Done
		if err := r.P.FilePut(r.Request.Context(), r.U, r.user(), files.In{Path: r.Query("path"), Exists: r.Query("exists")}, false, r.Request.Body, &out); err != nil {
			return err
		}
		r.JSON(http.StatusOK, Done{OK: true, Data: out})
		return nil
	}))
	s.get(anyone, "/files/part", "", func(r *req) (any, error) {
		var out files.Have
		return &out, call(r, "have", files.In{Name: r.Query("id")}, &out)
	})
	s.router.PUT("/files/part", s.in(anyone, func(r *req) error {
		var out files.Have
		n := func(k string) int64 { v, _ := strconv.ParseInt(r.Query(k), 10, 64); return v }
		if err := r.P.FilePut(r.Request.Context(), r.U, r.user(), files.In{Name: r.Query("id"), At: n("at"), Size: n("size")}, true, r.Request.Body, &out); err != nil {
			return err
		}
		r.JSON(http.StatusOK, out)
		return nil
	}))
	// Uploads of a browser without a script
	s.router.POST("/files/upload", s.in(anyone, func(r *req) error {
		m, err := r.Request.MultipartReader()
		if err != nil {
			return core.Bad("", core.T("This request cannot be read.", "Bu istek okunamıyor.")).With(err)
		}
		for {
			f, err := m.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return core.Bad("", core.T("This request cannot be read.", "Bu istek okunamıyor.")).With(err)
			}
			if name := f.FileName(); name != "" {
				if err := r.P.FilePut(r.Request.Context(), r.U, r.user(), files.In{Path: path.Join(r.at(), files.Show(name)), Exists: "both"}, false, f, nil); err != nil {
					return err
				}
			}
		}
		if wantsJSON(r.Context) {
			r.JSON(http.StatusOK, Done{OK: true})
			return nil
		}
		to := filesAt(r.user(), r.at())
		if n, err := strconv.ParseInt(r.Query("back"), 10, 64); err == nil { // it came from the site builder
			to = "/sites/" + strconv.FormatInt(n, 10) + "/build"
		}
		r.Redirect(http.StatusSeeOther, to)
		return nil
	}))

	s.do(anyone, "/files/:op", func(r *req) (*Done, error) {
		var in fileForm
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return s.fileDo(r, r.Param("op"), in)
	})
}

func (s *Server) fileDo(r *req, op string, in fileForm) (*Done, error) {
	ctx := r.Request.Context()
	if in.Path == "" && in.Folder != "" && in.Name != "" {
		in.Path = path.Join(in.Folder, in.Name)
		if op == "write" {
			in.Mark = "new" // nothing that is there may be lost
		}
	} else if op == "move" && in.Path != "" && in.To == "" && in.Name != "" {
		in.To = path.Join(path.Dir(in.Path), in.Name)
	}
	if op == "unpack" && in.To == "" {
		in.To = path.Dir(in.Path)
	}
	ok := said("Done.", "Tamam.")
	switch op {
	case "write":
		if in.Check {
			in.PHP = r.P.PHPOf(ctx, r.U, r.user(), in.Path)
		}
		var out files.Text
		err := r.P.FileCall(ctx, r.U, r.user(), op, in.In, &out)
		return said("Saved.", "Kaydedildi.").with(out), err
	case "clash":
		out := []string{}
		err := r.P.FileCall(ctx, r.U, r.user(), op, in.In, &out)
		return ok.with(&out), err
	case "mkdir", "restore", "finish", "drop":
		var out files.Done
		err := r.P.FileCall(ctx, r.U, r.user(), op, in.In, &out)
		if op == "restore" {
			ok = said("It is back where it was.", "Eski yerine döndü.")
		}
		return ok.with(out), err
	}
	user := r.who()
	if (op == "copy" || op == "move") && in.Into != 0 && in.Into != user {
		id, err := r.P.FileAcross(ctx, r.U, user, in.Into, op == "move", in.In)
		return ok.task(id), err
	}
	if op == "remove" && !in.Forever {
		ok = said("It is in the bin.", "Çöp kutusuna taşındı.")
	}
	out, id, err := r.P.FileWork(ctx, r.U, user, op, in.In)
	if err != nil {
		return nil, err
	}
	if out.Out > 0 {
		ok.msg = core.Tf("Done. %d links or special files were left out.", "Tamam. %d bağlantı ya da özel dosya atlandı.", out.Out)
	}
	if op == "remove" && r.Query("go") == "" && !wantsJSON(r.Context) && len(in.Paths) > 0 {
		ok = ok.to(filesAt(user, path.Dir(in.Paths[0]))) // its own page is gone
	}
	return ok.with(out).task(id), nil
}

// seen are the files a browser may show by itself, each with the one type it is ever called. Nothing in here can run.
var seen = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon",
	".svg": "image/svg+xml", ".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
}

// fileView sends a picture, a film or a sound for the page to show. The file belongs to a customer and may be anything,
// so its type comes from this list, the browser may not guess, and as a page of its own it is locked in.
func (s *Server) fileView(r *req) error {
	name := r.Query("path")
	kind := seen[strings.ToLower(path.Ext(name))]
	// A drawing is a document that can hold a script. It is only given to a page that shows it as a picture.
	if kind == "" || kind == "image/svg+xml" && r.GetHeader("Sec-Fetch-Dest") != "image" {
		return core.ErrNotFound
	}
	at, n, part := piece(r.GetHeader("Range"))
	body, head, err := r.P.FileGet(r.Request.Context(), r.U, r.user(), name, at, n)
	if err != nil {
		return err
	}
	defer body.Close()
	h := r.Writer.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Accept-Ranges", "bytes")
	if h.Set("Content-Length", head.Get("Content-Length")); strings.HasPrefix(kind, "image/") {
		h.Set("Cache-Control", "private, max-age=600") // the address has the time of the last change in it
	}
	status := http.StatusOK
	if part {
		size, _ := strconv.ParseInt(head.Get("X-Size"), 10, 64)
		long, _ := strconv.ParseInt(head.Get("Content-Length"), 10, 64)
		if long == 0 {
			h.Set("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
			r.Status(http.StatusRequestedRangeNotSatisfiable)
			return nil
		}
		at = min(at, size)
		h.Set("Content-Range", "bytes "+strconv.FormatInt(at, 10)+"-"+strconv.FormatInt(at+long-1, 10)+"/"+strconv.FormatInt(size, 10))
		status = http.StatusPartialContent
	}
	r.Status(status)
	if _, err := io.Copy(r.Writer, body); err != nil && !errors.Is(err, r.Request.Context().Err()) {
		panic(http.ErrAbortHandler)
	}
	return nil
}

// piece reads "bytes=100-200". Other ways to ask for a part get the whole file, which is always allowed.
func piece(s string) (at, n int64, ok bool) {
	s, ok = strings.CutPrefix(s, "bytes=")
	if !ok || strings.Contains(s, ",") {
		return 0, -1, false
	}
	a, b, _ := strings.Cut(s, "-")
	at, err := strconv.ParseInt(a, 10, 64)
	if err != nil || at < 0 {
		return 0, -1, false
	}
	if b == "" {
		return at, -1, true
	}
	end, err := strconv.ParseInt(b, 10, 64)
	if err != nil || end < at {
		return 0, -1, false
	}
	return at, end - at + 1, true
}

// shows tells whether the browser can show a file by itself.
func shows(name string) bool { return seen[strings.ToLower(path.Ext(name))] != "" }

// packed tells whether a file is an archive that can be opened here.
func packed(name string) bool { return files.KindOf(name) != "" }

// words for the ways to write letters, the usual one first
func charsetName(c string) string {
	switch c {
	case "utf-8":
		return "UTF-8"
	case "utf-8-bom":
		return "UTF-8 (BOM)"
	case "windows-1254":
		return "Windows-1254 (Türkçe)"
	case "iso-8859-9":
		return "ISO-8859-9 (Türkçe)"
	}
	return strings.ToUpper(c[:1]) + c[1:]
}

func rightsOf(mode string) [3][3]bool {
	n, _ := strconv.ParseUint(mode, 8, 32)
	var out [3][3]bool
	for who := range 3 {
		for what := range 3 {
			out[who][what] = n>>(8-uint(who*3+what))&1 == 1
		}
	}
	return out
}
