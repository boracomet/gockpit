package web

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// phpMyAdmin and Adminer show what strangers wrote into a database, and they are programs of others. If a script of a
// stranger ever ran in one of them at the address of the panel, it could do whatever the person in front of it can do. So
// they live at a second port: for a browser that is another place, which can neither read the panel nor act in it.
//
// Nobody can walk in there. The panel gives out a ticket that works once and for a minute; it becomes a cookie that opens
// exactly one visit, and only while the person who asked for it is still signed in to the panel.

const (
	visitCookie = "__Secure-visit"
	ticketLife  = time.Minute
	visitLife   = 12 * time.Hour
)

type dataVisit struct {
	panel.DataVisit
	path   string // stands in the address, opens nothing
	key    string // the hash of the cookie, "" while the ticket waits
	user   int64
	local  bool // opened at the terminal of the server, where nobody is signed in with a browser
	opened time.Time
}

type dataVisits struct {
	sync.Mutex
	open    map[string]*dataVisit // by path
	tickets map[string]*dataVisit // by the hash of the ticket
}

// addVisit remembers a visit and returns its ticket.
func (s *Server) addVisit(v *dataVisit) string {
	ticket := core.Secret(32)
	s.visits.Lock()
	defer s.visits.Unlock()
	for k, o := range s.visits.open {
		if time.Since(o.opened) > visitLife || o.key == "" && time.Since(o.opened) > ticketLife {
			delete(s.visits.open, k)
		}
	}
	for k, o := range s.visits.tickets {
		if time.Since(o.opened) > ticketLife {
			delete(s.visits.tickets, k)
		}
	}
	s.visits.open[v.path], s.visits.tickets[auth.HashToken(ticket)] = v, v
	return ticket
}

// openVisit is the button on the page of a database.
func (s *Server) openVisit(r *req) error {
	if s.toolPort == 0 {
		return core.Conflict(core.Tf("The port for these tools, %d, is used by another program on the server of the panel.", "Bu araçların portu %d, panelin sunucusunda başka bir program tarafından kullanılıyor.", core.ToolPort(s.Port)))
	}
	ctx := r.Request.Context()
	o, err := r.P.OpenVisit(ctx, r.U, r.id())
	if err != nil {
		return err
	}
	v := &dataVisit{DataVisit: o, path: core.Secret(24), user: r.U.ID, local: ctx.Value(rootKey{}) != nil, opened: time.Now()}
	host := s.address(r.Context)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if in := r.P.VPN().Inner(); ctx.Value(rootKey{}) != nil && in != "" && r.P.Door() != core.DoorOpen {
		host = in // the terminal has no address of its own to go by
	}
	to := "https://" + net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(s.toolPort)) + "/enter/" + s.addVisit(v)
	if wantsJSON(r.Context) {
		d := said("Open this address in your browser within a minute. It works once.", "Bu adresi bir dakika içinde tarayıcınızda açın. Bir kez çalışır.").secret(panel.ToolTitles[o.Tool], to).with(gin.H{"url": to, "tool": o.Tool})
		d.OK, d.Message = true, d.msg.In(r.U.Locale)
		r.JSON(http.StatusOK, d)
		return nil
	}
	// Not a redirect: a form of the panel may only lead to the panel.
	r.Header("Referrer-Policy", "no-referrer")
	r.Header("Refresh", "0; url="+to)
	return s.show(r.Context, http.StatusOK, "visit", r.U, gin.H{"url": to, "tool": panel.ToolTitles[o.Tool], "port": s.toolPort, "db": o.DB})
}

// Tools is everything that answers at the second port. It is asked for once, before the panel answers anybody.
func (s *Server) Tools(port int) http.Handler {
	s.toolPort = port
	g := gin.New()
	g.HandleMethodNotAllowed = true
	_ = g.SetTrustedProxies(nil)
	g.Use(s.recover, s.toolDoor)
	g.GET("/static/*path", func(c *gin.Context) { s.router.ServeHTTP(c.Writer, c.Request) }) // for the page that says it is over
	g.GET("/enter/:ticket", s.headers, func(c *gin.Context) {
		c.Header("Referrer-Policy", "no-referrer")
		hash := auth.HashToken(c.Param("ticket"))
		s.visits.Lock()
		v := s.visits.tickets[hash]
		delete(s.visits.tickets, hash)
		s.visits.Unlock()
		if v == nil || time.Since(v.opened) > ticketLife || !s.visitor(c, v) {
			s.over(c)
			return
		}
		key := core.Secret(32)
		s.visits.Lock()
		v.key = auth.HashToken(key)
		s.visits.Unlock()
		http.SetCookie(c.Writer, &http.Cookie{Name: visitCookie, Value: key, Path: "/v/" + v.path + "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		c.Redirect(http.StatusSeeOther, "/v/"+v.path+"/")
	})
	g.Any("/v/:visit/*path", s.visitPage)
	g.NoRoute(s.headers, s.over)
	g.NoMethod(s.headers, s.over)
	return g
}

// visitor tells whether the person who opened a visit is still signed in.
func (s *Server) visitor(c *gin.Context, v *dataVisit) bool {
	if v.local { // nobody is signed in who could be asked, so with a closed door this is only for the inside
		return !panel.Outside(c.Request.Context())
	}
	c.Request.Header.Del("Authorization")
	u, err := s.who(c)
	return err == nil && u.ID == v.user && (!u.ReadOnly || c.Request.Method == http.MethodGet)
}

func (s *Server) visitPage(c *gin.Context) {
	s.visits.Lock()
	v, key := s.visits.open[c.Param("visit")], ""
	if v != nil {
		key = v.key
	}
	s.visits.Unlock()
	t, err := c.Cookie(visitCookie)
	if v == nil || err != nil || key == "" || auth.HashToken(t) != key {
		s.headers(c)
		s.over(c)
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		if err := s.guard.Check(c.Request); err != nil {
			s.headers(c)
			s.over(c)
			return
		}
	}
	if path := c.Param("path"); path == "/.end" || !s.visitor(c, v) {
		s.endVisit(c.Request.Context(), v)
		s.headers(c)
		s.over(c)
		return
	}
	e, err := s.P.Engine(c.Request.Context(), v.Server)
	if err != nil {
		s.headers(c)
		s.over(c)
		return
	}
	base := "/v/" + v.path + "/"
	e.Relay(c.Writer, c.Request, "/v1/visit/"+v.ID+c.Param("path"), func(out *http.Request) {
		out.Header.Set("X-Base", base)
		cookies := out.Cookies()
		out.Header.Del("Cookie")
		for _, k := range cookies {
			if !ours(k.Name) {
				out.AddCookie(k)
			}
		}
	}, func(h http.Header) { toolHeaders(h, base) }, func(err error) {
		s.headers(c)
		if e := core.AsError(err); e.Code == "over" {
			s.endVisit(context.WithoutCancel(c.Request.Context()), v)
			s.over(c)
			return
		}
		s.toolError(c, err)
	})
}

// ours are the cookies a tool neither sees nor sets. The panel's begin with "__Host-".
func ours(cookie string) bool { return cookie == visitCookie || strings.HasPrefix(cookie, "__Host-") }

// toolHeaders keeps what a tool says inside its own corner.
func toolHeaders(h http.Header, base string) {
	lines := h.Values("Set-Cookie")
	h.Del("Set-Cookie")
	for _, l := range lines {
		k, err := http.ParseSetCookie(l)
		if err != nil || ours(k.Name) {
			continue
		}
		k.Path, k.Domain, k.Secure = base, "", true
		if k.SameSite != http.SameSiteStrictMode {
			k.SameSite = http.SameSiteLaxMode
		}
		h.Add("Set-Cookie", k.String())
	}
	for _, k := range []string{"Strict-Transport-Security", "Server", "Access-Control-Allow-Origin", "Clear-Site-Data", "Service-Worker-Allowed", "Refresh"} {
		h.Del(k)
	}
	// The tools have rules of their own. This one comes on top: nothing goes out, nothing puts them into a frame.
	h.Add("Content-Security-Policy", "default-src 'self' 'unsafe-inline' 'unsafe-eval' data: blob:; form-action 'self'; frame-ancestors 'self'; worker-src 'none'; base-uri 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
}

func (s *Server) endVisit(ctx context.Context, v *dataVisit) {
	s.visits.Lock()
	_, there := s.visits.open[v.path]
	delete(s.visits.open, v.path)
	s.visits.Unlock()
	if there {
		s.P.CloseVisit(ctx, v.DataVisit)
	}
}

// over says that there is nothing here, whoever asks and why ever.
func (s *Server) over(c *gin.Context) {
	s.toolError(c, &core.Error{Status: http.StatusGone, Code: "over", Msg: core.T("This visit is over. Open the database again from the panel. You can close this window.", "Bu ziyaret bitti. Veritabanını panelden yeniden açın. Bu pencereyi kapatabilirsiniz.")})
}

func (s *Server) toolError(c *gin.Context, err error) {
	if c.Writer.Written() {
		return
	}
	e := core.AsError(err)
	h := url.URL{Host: c.Request.Host}
	back := "https://" + net.JoinHostPort(h.Hostname(), strconv.Itoa(s.Port)) + "/databases"
	if err := s.show(c, e.Status, "over", nil, gin.H{"error": e, "back": back}); err != nil {
		slog.Error("page of a tool", "err", err)
	}
}
