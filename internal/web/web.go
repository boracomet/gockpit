// Package web shows the panel in the browser. Every address also answers in JSON, which is the interface for programs,
// for the command line and for the terminal.
package web

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

//go:embed all:static all:templates
var assets embed.FS

const cookie = "__Host-" + brand.Bin

type Server struct {
	P       *panel.Panel
	Program string // the path of this program, which new servers download
	Port    int
	router  *gin.Engine
	pages   pages
	stamp   string
	guard   *http.CrossOriginProtection
	certs   *certs

	visits   dataVisits
	toolPort int // 0 when it could not be opened
	more     addressCerts
}

func New(p *panel.Panel, program string, port int) (*Server, error) {
	gin.SetMode(gin.ReleaseMode)
	p.Port = port
	s := &Server{P: p, Program: program, Port: port, router: gin.New(), stamp: strconv.FormatInt(time.Now().Unix(), 36), guard: http.NewCrossOriginProtection(), certs: panelCerts(p.Dir), visits: dataVisits{open: map[string]*dataVisit{}, tickets: map[string]*dataVisit{}}, more: addressCerts{dir: filepath.Join(p.Dir, "addresses"), known: map[string]*certs{}}}
	if err := s.parse(); err != nil {
		return nil, err
	}
	s.router.HandleMethodNotAllowed = true
	_ = s.router.SetTrustedProxies(nil)
	s.router.Use(s.recover, s.headers, s.door)
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	serve := http.StripPrefix("/static/", http.FileServerFS(static))
	s.router.GET("/static/*path", func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		serve.ServeHTTP(c.Writer, c.Request)
	})
	s.routes()
	s.router.NoRoute(func(c *gin.Context) { s.fail(c, core.ErrNotFound) })
	s.router.NoMethod(func(c *gin.Context) {
		s.fail(c, &core.Error{Status: 405, Code: "method", Msg: core.T("This address does not take that.", "Bu adres bunu kabul etmiyor.")})
	})
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.router }

type rootKey struct{}

// Local answers the command line on the server itself, which only root can reach. It acts as the first administrator.
func (s *Server) Local() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.router.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), rootKey{}, true)))
	})
}

func (s *Server) recover(c *gin.Context) {
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			slog.Error("panic in a page", "path", c.Request.URL.Path, "err", v)
			if !c.Writer.Written() {
				s.fail(c, core.ErrServer)
			}
			c.Abort()
		}
	}()
	c.Next()
}

func (s *Server) headers(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; media-src 'self'; connect-src 'self'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if c.Request.TLS != nil {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	if !strings.HasPrefix(c.Request.URL.Path, "/static/") {
		h.Set("Cache-Control", "no-store")
	}
	c.Next()
}

// req is one request of somebody who is signed in.
type req struct {
	*gin.Context
	s *Server
	U *panel.User
	P *panel.Panel
}

func ip(c *gin.Context) string {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		return ""
	}
	return host
}

// address is how others reach this panel. The command line comes over a socket, which has no name of its own.
func (s *Server) address(c *gin.Context) string {
	ctx := c.Request.Context()
	if ctx.Value(rootKey{}) == nil {
		return c.Request.Host
	}
	host := s.P.Setting(ctx, "hostname:1")
	if host == "" {
		var i engine.Info
		if e, err := s.P.Engine(ctx, 1); err == nil {
			_ = e.Call(ctx, "sys.info", struct{}{}, &i, nil)
		}
		host = i.Hostname
		for _, a := range i.IPs {
			if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() {
				host = a
				break
			}
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(s.Port))
}

// addressFor is the same for somebody who belongs to a reseller with an address of their own. An administrator who looks
// at it over the VPN does not hand the address inside to people who are not in there.
func (s *Server) addressFor(c *gin.Context, u *panel.User) string {
	if host, _ := s.P.PanelOf(c.Request.Context(), u.ID); host != s.P.Home(c.Request.Context()) {
		return host
	}
	if !u.OfAdmin() && s.P.Door() != core.DoorAll {
		return s.outer(c)
	}
	return s.address(c)
}

// who finds out who asks, and whether they may ask from where they are.
func (s *Server) who(c *gin.Context) (*panel.User, error) {
	u, err := s.known(c)
	if err == nil {
		err = s.pass(c, "", u)
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Server) known(c *gin.Context) (*panel.User, error) {
	ctx := c.Request.Context()
	if ctx.Value(rootKey{}) != nil {
		root, err := s.P.Root(ctx)
		if err != nil {
			return nil, err
		}
		u := *root
		u.Here = true
		if as := c.GetHeader("X-As"); as != "" {
			if u, err = s.P.As(ctx, as); err != nil {
				return nil, err
			}
			u.IP = "terminal"
		}
		if l := core.Locale(c.GetHeader("Accept-Language")); l != "" {
			u.Locale = l // the person at the terminal reads the answer
		}
		u.Root = true
		u.ReadOnly = c.GetHeader("X-Look") != ""
		return s.P.Acting(ctx, &u)
	}
	if t, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer "); ok {
		return s.P.ByToken(ctx, t, ip(c))
	}
	if err := s.guard.Check(c.Request); err != nil {
		return nil, core.ErrDenied.With(err)
	}
	t, err := c.Cookie(cookie)
	if err != nil {
		return nil, core.ErrLogin
	}
	return s.P.BySession(ctx, t, ip(c))
}

// in runs f for somebody who is signed in and may be there.
func (s *Server) in(role string, f func(r *req) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := s.pass(c, role, nil); err != nil {
			s.fail(c, err)
			return
		}
		u, err := s.who(c)
		me := u
		if err == nil {
			c.Set("user", u)
			me, err = allowed(u, role, c.Request.Method, c.FullPath())
		}
		if err != nil {
			s.fail(c, err)
			return
		}
		if s.owes(c, u) {
			return
		}
		if err := f(&req{Context: c, s: s, U: me, P: s.P}); err != nil {
			s.fail(c, err)
		}
	}
}

// get is a page. do is an action. Both also speak JSON.
func (s *Server) get(role, path, page string, f func(r *req) (any, error)) {
	s.router.GET(path, s.in(role, func(r *req) error {
		d, err := f(r)
		if err != nil {
			return err
		}
		if r.Writer.Written() {
			return nil
		}
		if wantsJSON(r.Context) || page == "" {
			r.JSON(http.StatusOK, d)
			return nil
		}
		return s.show(r.Context, http.StatusOK, page, r.U, d)
	}))
}

// Done is the answer to an action.
type Done struct {
	OK      bool      `json:"ok"`
	Message string    `json:"message,omitempty"`
	Go      string    `json:"go,omitempty"`   // the page to look at next
	Task    int64     `json:"task,omitempty"` // work that goes on in the background
	Show    []Secret  `json:"show,omitempty"` // shown once
	Data    any       `json:"data,omitempty"`
	msg     core.Text // Message in every language
}

// Secret is a line somebody has to copy now, because it is never shown again.
type Secret struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Image string `json:"image,omitempty"` // a picture of it, as a data address
	File  string `json:"file,omitempty"`  // the name it is saved under
	Link  string `json:"link,omitempty"`  // or a page to go to
}

func said(en, tr string) *Done { return &Done{msg: core.T(en, tr)} }

func (d *Done) to(path string) *Done { d.Go = path; return d }
func (d *Done) task(id int64) *Done  { d.Task = id; return d }
func (d *Done) with(v any) *Done     { d.Data = v; return d }
func (d *Done) secret(kv ...string) *Done {
	for i := 0; i+1 < len(kv); i += 2 {
		d.Show = append(d.Show, Secret{Name: kv[i], Value: kv[i+1]})
	}
	return d
}

func (s *Server) do(role, path string, f func(r *req) (*Done, error)) {
	s.router.POST(path, s.in(role, func(r *req) error {
		r.Request.Body = http.MaxBytesReader(r.Writer, r.Request.Body, 16<<20)
		if r.U != nil && r.U.Role == panel.Customer {
			if err := r.P.Away(r.Request.Context(), r.U.ID); err != nil {
				return err
			}
		}
		d, err := f(r)
		if err != nil {
			return err
		}
		if d == nil { // it wrote a page itself
			return nil
		}
		d.OK, d.Message = true, d.msg.In(r.U.Locale)
		if wantsJSON(r.Context) {
			r.JSON(http.StatusOK, d)
			return nil
		}
		if d.Go == "" {
			d.Go = back(r.Context)
		}
		if len(d.Show) > 0 { // without scripts there is nobody to show it in a dialog
			return s.show(r.Context, http.StatusOK, "once", r.U, d)
		}
		if d.Task != 0 {
			d.Go = "/tasks/" + strconv.FormatInt(d.Task, 10)
		}
		r.Redirect(http.StatusSeeOther, d.Go)
		return nil
	}))
}

func back(c *gin.Context) string {
	if u, err := url.Parse(c.GetHeader("Referer")); err == nil && u.Host == c.Request.Host && strings.HasPrefix(u.Path, "/") {
		return u.RequestURI()
	}
	return "/"
}

func wantsJSON(c *gin.Context) bool {
	return strings.Contains(c.GetHeader("Accept"), "application/json") || c.GetHeader("Authorization") != "" || c.Request.Context().Value(rootKey{}) != nil
}

func (s *Server) fail(c *gin.Context, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		err = &core.Error{Status: 413, Code: "too_big", Msg: core.T("This is too large.", "Bu çok büyük.")}
	}
	e := core.AsError(err)
	if e.Status >= 500 {
		slog.Error("request failed", "path", c.Request.URL.Path, "err", err)
	}
	if c.Writer.Written() {
		return
	}
	u, _ := c.Value("user").(*panel.User)
	if wantsJSON(c) {
		locale := c.GetHeader("Accept-Language")
		if u != nil {
			locale = u.Locale
		}
		c.JSON(e.Status, gin.H{"error": gin.H{"status": e.Status, "code": e.Code, "field": e.Field, "message": e.Msg, "text": e.Msg.In(locale)}})
		return
	}
	if e.Status == http.StatusUnauthorized && c.Request.Method == http.MethodGet {
		to := "/login"
		if p := c.Request.URL.RequestURI(); p != "/" {
			to += "?next=" + url.QueryEscape(p)
		}
		c.Redirect(http.StatusSeeOther, to)
		return
	}
	page, d := "error", any(e)
	if e.Code == panel.ErrOutside.Code {
		page, d = "outside", any(s.P.Door())
	}
	if err := s.show(c, e.Status, page, u, d); err != nil {
		slog.Error("error page", "err", err)
	}
}

// language is the one of a visitor without an account.
func language(c *gin.Context) string {
	return cmp.Or(core.Locale(c.GetHeader("Accept-Language")), "en")
}

// show writes a page. It is made completely first, so that a mistake never leaves half a page behind.
func (s *Server) show(c *gin.Context, status int, page string, u *panel.User, d any) error {
	locale := language(c)
	if u != nil {
		locale = u.Locale
	}
	t, err := s.pages.get(locale, page)
	if err != nil {
		return err
	}
	v := &view{U: u, D: d, Path: c.Request.URL.Path, Query: c.Request.URL.Query(), Locale: locale, Page: page, Stamp: s.stamp, Host: c.Request.Host, Brand: s.entrance(c).Brand, Bare: page == "duty"}
	if u != nil {
		v.In = u
		if in, ok := c.Value("user").(*panel.User); ok {
			v.In = in
		}
		if s.entrance(c).Owner == 0 {
			v.Brand = s.P.BrandOf(c.Request.Context(), v.In)
		}
		v.Skin = u.Skin
		v.Menu = menu(v.In, v.Path)
		ctx := c.Request.Context()
		if v.In.Role != panel.Admin { // a page with nothing on it, and nothing they could do about it
			if all, err := s.P.Extensions(ctx, v.In); err == nil && len(all) == 0 {
				for g := range v.Menu {
					v.Menu[g].Items = slices.DeleteFunc(v.Menu[g].Items, func(i item) bool { return i.Path == "/extensions" })
				}
			}
		}
		if u.Skin != "" {
			if v.May("whole") {
				v.Used, _ = s.P.Used(ctx, v.In)
			}
			v.Sites, _ = s.P.Sites(ctx, v.In, 0)
		}
	}
	name := "page"
	if c.Query("part") != "" && t.Lookup(c.Query("part")) != nil {
		name = c.Query("part")
	}
	var b bytes.Buffer
	if err := t.ExecuteTemplate(&b, name, v); err != nil {
		return err
	}
	out := b.Bytes()
	if v.In != nil && limited(v.In) {
		if out, err = trim(out, v.In, v.Path); err != nil {
			return err
		}
	}
	c.Data(status, "text/html; charset=utf-8", out)
	return nil
}

func (r *req) id() int64 {
	n, _ := strconv.ParseInt(r.Param("id"), 10, 64)
	return n
}

func (r *req) num(name string) int64 {
	n, _ := strconv.ParseInt(r.Param(name), 10, 64)
	return n
}

// read fills v from JSON or from a form. A form names its fields like the JSON: "php.memory". Fields it does not send
// keep their value; an empty check box says so with a second field "_php.exec".
func (r *req) read(v any) error {
	bad := core.Bad("", core.T("This request cannot be read.", "Bu istek okunamıyor."))
	if strings.HasPrefix(r.ContentType(), "application/json") {
		if err := json.NewDecoder(r.Request.Body).Decode(v); err != nil {
			var big *http.MaxBytesError
			if errors.As(err, &big) {
				return err
			}
			return bad.With(err)
		}
		return nil
	}
	if err := r.Request.ParseForm(); err != nil {
		return bad.With(err)
	}
	return fill(reflect.ValueOf(v).Elem(), "", r.Request.PostForm)
}

func fill(v reflect.Value, prefix string, form url.Values) error {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && name == "" {
			if err := fill(v.Field(i), prefix, form); err != nil {
				return err
			}
			continue
		}
		if name == "" || name == "-" {
			continue
		}
		name = prefix + name
		at := v.Field(i)
		if at.Kind() == reflect.Struct {
			if err := fill(at, name+".", form); err != nil {
				return err
			}
			continue
		}
		if at.Kind() == reflect.Bool {
			if form.Has(name) || form.Has("_"+name) {
				x := form.Get(name)
				at.SetBool(x == "on" || x == "true" || x == "1")
			}
			continue
		}
		if !form.Has(name) {
			if at.Kind() == reflect.Slice && form.Has("_"+name) { // a list of choices with none of them ticked
				at.SetZero()
			}
			continue
		}
		s := strings.ReplaceAll(form.Get(name), "\r\n", "\n")
		number := core.Bad(name, core.T("Write a number.", "Bir sayı yazın."))
		switch at.Kind() {
		case reflect.String:
			at.SetString(s)
		case reflect.Int, reflect.Int64:
			s = strings.TrimSpace(s)
			if s == "" {
				at.SetInt(0)
				continue
			}
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return number
			}
			at.SetInt(n)
		case reflect.Slice:
			if text, ok := at.Addr().Interface().(encoding.TextUnmarshaler); ok {
				if err := text.UnmarshalText([]byte(s)); err != nil {
					return err
				}
				continue
			}
			if at.Type().Elem().Kind() == reflect.String {
				at.Set(reflect.ValueOf(core.Lines(strings.Join(form[name], "\n"))))
			} else if at.Type().Elem().Kind() == reflect.Int64 {
				all := []int64{}
				for _, x := range form[name] {
					n, err := strconv.ParseInt(x, 10, 64)
					if err != nil {
						return number
					}
					all = append(all, n)
				}
				at.Set(reflect.ValueOf(all))
			} else if list, ok := at.Addr().Interface().(*[]int64); ok {
				for _, x := range form[name] {
					n, err := strconv.ParseInt(x, 10, 64)
					if err != nil {
						return number
					}
					*list = append(*list, n)
				}
			}
		case reflect.Map: // NAME=value lines
			m := map[string]string{}
			for l := range strings.Lines(s) {
				l = strings.TrimSpace(l)
				if l == "" || strings.HasPrefix(l, "#") {
					continue
				}
				k, val, ok := strings.Cut(strings.TrimPrefix(l, "export "), "=")
				if !ok {
					return core.Bad(name, core.Tf("Write %q as NAME=value.", "%q satırını AD=değer biçiminde yazın.", l))
				}
				val = strings.TrimSpace(val)
				if len(val) > 1 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
					val = val[1 : len(val)-1]
				}
				m[strings.TrimSpace(k)] = val
			}
			at.Set(reflect.ValueOf(m))
		}
	}
	return nil
}
