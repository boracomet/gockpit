package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/wire"
)

// The terminal in the browser. The page talks to the panel over a WebSocket, the panel to the engine of the server.
// Keys and screen are binary messages; everything else is a small JSON message.

// termSays is what the page tells.
type termSays struct {
	engine.Window
	Word string `json:"word"` // for a terminal as root, see panel.RootWord
	Took int    `json:"took"` // so many bytes are on the screen now
}

// termTold is what the page gets to know.
type termTold struct {
	Open  string `json:"open,omitempty"` // the place that is open now
	End   string `json:"end,omitempty"`  // it is over, and why
	Code  string `json:"code,omitempty"`
	Error bool   `json:"error,omitempty"`
}

const (
	// A browser takes everything at once and keeps it in memory. So the panel waits until the screen has caught up, and
	// Ctrl+C works at once even when a program floods the screen.
	termAhead = 256 << 10
	termHello = 15 * time.Second
	termPulse = 25 * time.Second
	termDoor  = 2 * time.Second
)

// sameSite tells whether a WebSocket was opened by a page of this panel. Browsers do not ask before they open one for a
// foreign page, and they send the cookie along, so this is what keeps other websites out.
func sameSite(r *http.Request) bool {
	if r.Context().Value(rootKey{}) != nil {
		return true // the command line on the server
	}
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" {
		return false
	}
	o, err := url.Parse(r.Header.Get("Origin"))
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return err == nil && o.Host != "" && o.Scheme == scheme && strings.EqualFold(o.Host, r.Host)
}

// term answers an address with a terminal.
func (s *Server) term(role, path string, place func(r *req) panel.ShellPlace) {
	s.router.GET(path, func(c *gin.Context) {
		c.Request.Header.Set("Accept", "application/json") // nobody reads a page here
		if !sameSite(c.Request) {
			s.fail(c, core.ErrDenied)
			return
		}
		s.in(role, func(r *req) error {
			at := place(r)
			// Whoever may not come here learns it before a line is open.
			if _, err := r.P.MayTerm(r.Request.Context(), r.U, at); err != nil {
				return err
			}
			w, err := websocket.Accept(r.Writer, r.Request, &websocket.AcceptOptions{InsecureSkipVerify: true}) // sameSite is stricter
			if err != nil {
				return nil // it has answered already
			}
			w.SetReadLimit(64 << 10)
			s.talk(r, w, at)
			return nil
		})(c)
	})
}

func (s *Server) talk(r *req, w *websocket.Conn, at panel.ShellPlace) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Request.Context()))
	defer cancel()
	defer func() { _ = w.CloseNow() }()
	tell := func(v termTold) {
		b, _ := json.Marshal(v)
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		_ = w.Write(c, websocket.MessageText, b)
	}
	over := func(v termTold) {
		tell(v)
		_ = w.Close(websocket.StatusNormalClosure, "")
	}
	failed := func(err error) {
		e := core.AsError(err)
		over(termTold{End: e.Msg.In(r.U.Locale), Code: e.Code, Error: true})
	}
	var hello termSays
	c, stop := context.WithTimeout(ctx, termHello)
	kind, b, err := w.Read(c)
	stop()
	if err != nil || kind != websocket.MessageText || json.Unmarshal(b, &hello) != nil {
		return
	}
	t, err := r.P.OpenTerm(ctx, r.U, at, hello.Word, hello.Window)
	if err != nil {
		failed(err)
		return
	}
	defer t.Close()
	tell(termTold{Open: t.Title})
	go t.Keep(ctx)

	flow := &flow{room: termAhead}
	flow.wake = sync.NewCond(&flow.mu)
	context.AfterFunc(ctx, flow.end)
	done := make(chan error, 1) // the first reason counts
	finish := func(err error) {
		select {
		case done <- err:
		default:
		}
	}
	go func() { // the screen
		for {
			kind, b, err := t.Read()
			if err != nil {
				finish(core.ErrServer.With(err))
				return
			}
			switch kind {
			case wire.Data:
				t.Shown()
				if !flow.take(len(b)) || w.Write(ctx, websocket.MessageBinary, b) != nil {
					finish(nil)
					return
				}
			case wire.End:
				finish(wire.EndError(b))
				return
			}
		}
	}()
	go func() { // the keys
		defer finish(nil)
		for {
			kind, b, err := w.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				t.Typed()
				if t.Write(wire.Data, b) != nil {
					return
				}
				continue
			}
			var m termSays
			if json.Unmarshal(b, &m) != nil {
				return
			}
			flow.give(m.Took)
			if m.Cols > 0 && m.Rows > 0 && t.Say(wire.Size, m.Window) != nil {
				return
			}
		}
	}()
	go func() { // a phone that lost its connection never says goodbye
		tick := time.NewTicker(termPulse)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			c, stop := context.WithTimeout(ctx, 2*termPulse)
			err := w.Ping(c)
			stop()
			if err != nil {
				finish(nil)
				return
			}
		}
	}()
	go func() { // the panel moves behind a VPN: who is in from outside goes out
		tick := time.NewTicker(termDoor)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if s.left(r.Context, r.U) {
					finish(panel.ErrOutside)
					return
				}
			}
		}
	}()
	select {
	case err = <-done:
	case <-t.Over():
		_ = t.Stream.Close()
		over(termTold{End: t.Why().In(r.U.Locale), Code: "ended", Error: true})
		return
	}
	_ = t.Stream.Close()
	if err != nil {
		failed(err)
		return
	}
	over(termTold{End: core.T("The terminal is closed.", "Terminal kapandı.").In(r.U.Locale)})
}

// flow counts what is on its way to the screen.
type flow struct {
	mu   sync.Mutex
	wake *sync.Cond
	room int
	over bool
}

func (f *flow) take(n int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.room <= 0 && !f.over {
		f.wake.Wait()
	}
	f.room -= n
	return !f.over
}

func (f *flow) give(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.room = min(f.room+max(n, 0), termAhead)
	f.wake.Signal()
}

func (f *flow) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.over = true
	f.wake.Broadcast()
}

// termPage is what the page of a terminal knows.
type termPage struct {
	At    string       `json:"at"` // where the WebSocket is
	Title string       `json:"title"`
	No    *core.Text   `json:"no,omitempty"` // why there is none
	Who   *panel.User  `json:"person,omitempty"`
	Sites []panel.Site `json:"sites,omitempty"`
	Key   bool         `json:"key,omitempty"`  // as root: a passkey does instead of the password
	Lost  bool         `json:"lost,omitempty"` // as root: signs in without the password, and may not know it
}

func (s *Server) termPage(r *req, at string, place panel.ShellPlace) (termPage, error) {
	p := termPage{At: at}
	var err error
	if p.Title, err = r.P.MayTerm(r.Request.Context(), r.U, place); err != nil {
		e := core.AsError(err)
		if e.Code != "no_terminal" && e.Code != "paused" {
			return p, err
		}
		p.No = &e.Msg
	}
	return p, nil
}

func (s *Server) terminals() {
	s.get(anyone, "/sites/:id/terminal", "site-terminal", func(r *req) (any, error) {
		p, err := s.termPage(r, "/sites/"+r.Param("id")+"/terminal/open", panel.ShellPlace{Site: r.id()})
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "terminal", p)
	})
	s.term(anyone, "/sites/:id/terminal/open", func(r *req) panel.ShellPlace { return panel.ShellPlace{Site: r.id()} })
	s.term(anyone, "/terminal/open", func(r *req) panel.ShellPlace { return panel.ShellPlace{Person: r.user()} })
	s.term(admin, "/servers/:id/terminal/open", func(r *req) panel.ShellPlace { return panel.ShellPlace{Server: r.id()} })
	s.get(anyone, "/terminal", "terminal", func(r *req) (any, error) {
		ctx := r.Request.Context()
		x, err := r.P.Person(ctx, r.U, r.user())
		if err != nil {
			return nil, err
		}
		at := "/terminal/open"
		if x.ID != r.U.ID {
			at += "?user=" + strconv.FormatInt(x.ID, 10)
		}
		p, err := s.termPage(r, at, panel.ShellPlace{Person: x.ID})
		if err != nil {
			return nil, err
		}
		p.Who = &x
		if p.No == nil {
			p.Sites, err = r.P.Sites(ctx, r.U, x.ID)
		}
		return p, err
	})
	s.get(admin, "/servers/:id/terminal", "server-terminal", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		p, err := s.termPage(r, "/servers/"+r.Param("id")+"/terminal/open", panel.ShellPlace{Server: x.ID})
		p.Key, p.Lost = r.P.RootWays(r.Request.Context(), r.U, s.entrance(r.Context))
		return gin.H{"server": x, "terminal": p}, err
	})
	s.do(admin, "/servers/:id/terminal", func(r *req) (*Done, error) {
		var in struct {
			Password string      `json:"password"`
			Key      *auth.Shown `json:"key"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		w, err := r.P.RootWord(r.Request.Context(), r.U, s.visit(r.Context), r.id(), in.Password, in.Key)
		return said("The terminal opens.", "Terminal açılıyor.").with(gin.H{"word": w}), err
	})
	s.do(admin, "/servers/:id/terminal/passkey", func(r *req) (*Done, error) {
		q, err := r.P.AskRoot(r.Request.Context(), r.U, s.visit(r.Context), r.id())
		return said("Use your passkey.", "Geçiş anahtarınızı kullanın.").with(q), err
	})
	s.do(staff, "/customers/:id/terminal", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		d := said("The terminal is switched off. Open ones were closed.", "Terminal kapatıldı. Açık olanlar da kapandı.")
		if in.On {
			d = said("The terminal is switched on.", "Terminal açıldı.")
		}
		return d, r.P.SetShell(r.Request.Context(), r.U, r.id(), in.On)
	})
}
