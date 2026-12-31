package web

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/wire"
)

const (
	anyone = ""
	staff  = panel.Reseller
	admin  = panel.Admin
)

func (s *Server) routes() {
	s.account()
	s.sites()
	s.takeover()
	s.watching()
	s.cloudflare()
	s.data()
	s.scan()
	s.staff()
	s.signin()
	s.team()
	s.server()
	s.ai()
	s.vpn()
	s.mcp()
	s.api()
}

// Signing in, the own account and the first page

func setCookie(c *gin.Context, token string) {
	life := 0
	if token == "" {
		life = -1
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: cookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: life})
}

// inside keeps a "next" address on this panel.
func inside(p string) string {
	if u, err := url.Parse(p); err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") {
		return "/"
	}
	return p
}

type loginForm struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Code     string `json:"code"`
	Next     string `json:"next"`
}

// open is a page or an action for people who are not signed in.
func (s *Server) open(method, path, page string, f func(r *req) (d any, done *Done, err error)) {
	s.router.Handle(method, path, func(c *gin.Context) {
		r := &req{Context: c, s: s, P: s.P}
		if method != http.MethodGet {
			if err := s.guard.Check(c.Request); err != nil {
				s.fail(c, core.ErrDenied.With(err))
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<16)
		}
		c.Header("Referrer-Policy", "no-referrer") // the address may hold a secret
		d, done, err := f(r)
		e, status := (*core.Error)(nil), http.StatusOK
		if err != nil {
			e = core.AsError(err)
			status = e.Status
		}
		switch {
		case e != nil && (wantsJSON(c) || status >= 500 || d == nil):
			s.fail(c, err)
		case wantsJSON(c):
			if done != nil {
				done.OK, done.Message = true, done.msg.In(c.GetHeader("Accept-Language"))
				c.JSON(status, done)
			} else {
				c.JSON(status, d)
			}
		case done != nil && done.Go != "":
			c.Redirect(http.StatusSeeOther, done.Go)
		default:
			if err := s.show(c, status, page, nil, gin.H{"in": d, "error": e, "done": done != nil}); err != nil {
				s.fail(c, err)
			}
		}
	})
}

// forgotten helps people back in with a link that only their mailbox gets.
func (s *Server) forgotten() {
	type mail struct {
		Email string `json:"email"`
	}
	s.open(http.MethodGet, "/forgot", "forgot", func(*req) (any, *Done, error) { return mail{}, nil, nil })
	s.open(http.MethodPost, "/forgot", "forgot", func(r *req) (any, *Done, error) {
		var in mail
		if err := r.read(&in); err != nil {
			return in, nil, err
		}
		if err := s.P.Forgot(r.Request.Context(), s.entrance(r.Context), in.Email, ip(r.Context)); err != nil {
			return in, nil, err
		}
		return in, said("If this address has an account, a letter is on its way.", "Bu adresin bir hesabı varsa ileti yola çıktı."), nil
	})
	s.open(http.MethodGet, "/reset/:token", "reset", func(r *req) (any, *Done, error) {
		u, err := s.P.ResetFor(r.Request.Context(), r.Param("token"))
		if err == nil {
			err = s.pass(r.Context, "", &u)
		}
		if err != nil {
			return nil, nil, err
		}
		return mail{u.Email}, nil, nil
	})
	s.open(http.MethodPost, "/reset/:token", "reset", func(r *req) (any, *Done, error) {
		var in struct {
			Password string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, nil, err
		}
		if u, err := s.P.ResetFor(r.Request.Context(), r.Param("token")); err == nil {
			if err := s.pass(r.Context, "", &u); err != nil {
				return nil, nil, err
			}
		}
		u, err := s.P.Reset(r.Request.Context(), r.Param("token"), in.Password, ip(r.Context))
		if err != nil {
			if u.ID == 0 || core.AsError(err).Status == http.StatusGone {
				return nil, nil, err
			}
			return mail{u.Email}, nil, err
		}
		return mail{u.Email}, said("Your new password is set. Sign in with it.", "Yeni parolanız kaydedildi. Onunla giriş yapın.").to("/login"), nil
	})
}

func (s *Server) account() {
	s.login()
	s.accountWays()
	s.forgotten()
	// The command line of the server makes the first account and helps people who forgot their password.
	local := func(f func(c *gin.Context) (*Done, error)) gin.HandlerFunc {
		return func(c *gin.Context) {
			if c.Request.Context().Value(rootKey{}) == nil {
				s.fail(c, core.ErrNotFound)
				return
			}
			d, err := f(c)
			if err != nil {
				s.fail(c, err)
				return
			}
			d.OK = true
			c.JSON(http.StatusOK, d)
		}
	}
	s.router.POST("/local/first", local(func(c *gin.Context) (*Done, error) {
		in := panel.NewPerson{}
		r := &req{Context: c, s: s, P: s.P}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if !s.P.Empty(c.Request.Context()) {
			return nil, core.Conflict(core.T("There are accounts already.", "Zaten hesap var."))
		}
		in.Role = panel.Admin
		u, err := s.P.AddPerson(c.Request.Context(), nil, in)
		if err != nil {
			return nil, err
		}
		return (&Done{}).with(u), s.P.FirstPlans(c.Request.Context(), &u)
	}))
	s.router.POST("/local/password", local(func(c *gin.Context) (*Done, error) {
		var in struct {
			Email    string `json:"email"`
			Password string `json:"password"`
			DropCode bool   `json:"drop_code"`
		}
		r := &req{Context: c, s: s, P: s.P}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return &Done{}, s.P.ResetPassword(c.Request.Context(), in.Email, in.Password, in.DropCode)
	}))
	s.do(anyone, "/logout", func(r *req) (*Done, error) {
		if err := r.P.SignOut(r.Request.Context(), r.U); err != nil {
			return nil, err
		}
		if t, err := r.Cookie(cookie + "-own"); err == nil && r.U.By != nil {
			setCookie(r.Context, t)
			http.SetCookie(r.Writer, &http.Cookie{Name: cookie + "-own", Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
			return said("You are yourself again.", "Yeniden kendi hesabınızdasınız.").to("/customers"), nil
		}
		setCookie(r.Context, "")
		return said("Signed out.", "Çıkış yapıldı.").to("/login"), nil
	})

	s.get(anyone, "/", "home", func(r *req) (any, error) {
		ctx := r.Request.Context()
		out := gin.H{"nameservers": r.P.NameServers(ctx)}
		var err error
		out["sites"], out["used"] = []panel.Site{}, []panel.Share{}
		if opens(r.U, http.MethodGet, "/sites") {
			if out["sites"], err = r.sites(0); err != nil {
				return nil, err
			}
			if out["sites"], err = withWatch(ctx, r.P, r.U, out["sites"].([]panel.Site)); err != nil {
				return nil, err
			}
		}
		if whole(r.U) {
			if out["used"], err = r.P.Used(ctx, r.U); err != nil {
				return nil, err
			}
		}
		if out["tasks"], err = r.P.Tasks(ctx, r.U, 5); err != nil {
			return nil, err
		}
		if r.U.Staff() {
			people, err := r.P.People(ctx, r.U, "")
			if err != nil {
				return nil, err
			}
			out["people"] = len(people)
		}
		if r.U.May(panel.PartServer) {
			out["server"] = s.serverState(ctx, 1)
			servers, err := r.P.Servers(ctx)
			if err != nil {
				return nil, err
			}
			out["servers"] = servers
		}
		return out, nil
	})

	s.get(anyone, "/account", "account", func(r *req) (any, error) {
		ctx := r.Request.Context()
		sessions, err := r.P.Sessions(ctx, r.U)
		if err != nil {
			return nil, err
		}
		tokens, err := r.P.Tokens(ctx, r.U)
		if err != nil {
			return nil, err
		}
		used := []panel.Share{}
		if r.U.Boss == 0 {
			if used, err = r.P.Used(ctx, r.U); err != nil {
				return nil, err
			}
		}
		out := gin.H{"me": r.U, "sessions": sessions, "tokens": tokens, "used": used, "skins": panel.Skins}
		return out, s.ways(r, out)
	})
	s.get(anyone, "/account/usage", "usage", func(r *req) (any, error) {
		used, err := []panel.Share{}, error(nil)
		if whole(r.U) {
			if used, err = r.P.Used(r.Request.Context(), r.U); err != nil {
				return nil, err
			}
		}
		traffic, err := r.P.Traffic(r.Request.Context(), r.U)
		return gin.H{"used": used, "traffic": traffic}, err
	})
	s.do(anyone, "/account/look", func(r *req) (*Done, error) {
		l := panel.Look{Name: r.U.Name, Locale: r.U.Locale, Skin: r.U.Skin, News: !r.U.Quiet}
		if err := r.read(&l); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi.").to("/account"), r.P.SetLook(r.Request.Context(), r.U, l)
	})
	s.do(anyone, "/account/password", func(r *req) (*Done, error) {
		var in struct {
			Old  string `json:"old"`
			Next string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Your new password is set. Other devices were signed out.", "Yeni parolanız ayarlandı. Diğer cihazlardan çıkış yapıldı.").to("/account"), r.P.ChangePassword(r.Request.Context(), r.U, in.Old, in.Next)
	})
	s.do(anyone, "/account/2fa/start", func(r *req) (*Done, error) {
		t, err := r.P.StartTOTP(r.Request.Context(), r.U, s.entrance(r.Context).Name)
		return said("", "").with(t), err
	})
	s.do(anyone, "/account/2fa/confirm", func(r *req) (*Done, error) {
		var in struct {
			Code string `json:"code"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		codes, err := r.P.ConfirmTOTP(r.Request.Context(), r.U, in.Code)
		if err != nil {
			return nil, err
		}
		return said("Two-step sign-in is on. Keep these codes in a safe place: each one lets you in once when your phone is gone.", "İki adımlı giriş açık. Bu kodları güvenli bir yerde saklayın: telefonunuz yanınızda değilken her biri bir kez giriş sağlar.").secret("", strings.Join(codes, "\n")).to("/account"), nil
	})
	s.do(anyone, "/account/2fa/stop", func(r *req) (*Done, error) {
		var in struct {
			Password string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Two-step sign-in is off.", "İki adımlı giriş kapalı.").to("/account"), r.P.StopTOTP(r.Request.Context(), r.U, in.Password)
	})
	s.do(anyone, "/account/sessions/end", func(r *req) (*Done, error) {
		var in struct {
			ID string `json:"id"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Signed out there.", "Oradan çıkış yapıldı.").to("/account"), r.P.EndSessions(r.Request.Context(), r.U, in.ID)
	})
	s.do(anyone, "/account/tokens", func(r *req) (*Done, error) {
		var in struct {
			Name     string `json:"name"`
			ReadOnly bool   `json:"readonly"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		t, err := r.P.AddToken(r.Request.Context(), r.U, in.Name, in.ReadOnly)
		return said("Copy the token now. It is not shown again.", "Anahtarı şimdi kopyalayın. Bir daha gösterilmez.").secret(in.Name, t).to("/account"), err
	})
	s.do(anyone, "/account/tokens/:id/remove", func(r *req) (*Done, error) {
		return said("The token no longer works.", "Anahtar artık çalışmıyor."), r.P.RemoveToken(r.Request.Context(), r.U, r.id())
	})
	s.get(anyone, "/activity", "activity", func(r *req) (any, error) { return r.P.Activity(r.Request.Context(), r.U, 300) })
	s.get(anyone, "/tasks", "tasks", func(r *req) (any, error) { return r.P.Tasks(r.Request.Context(), r.U, 50) })
	s.get(anyone, "/tasks/:id", "task", func(r *req) (any, error) { return r.P.Task(r.Request.Context(), r.U, r.id()) })
	s.get(anyone, "/search", "", func(r *req) (any, error) {
		type hit struct {
			Title string `json:"title"`
			Note  string `json:"note"`
			Path  string `json:"path"`
			Icon  string `json:"icon"`
		}
		out := []hit{}
		for _, g := range menu(r.U, "") {
			for _, i := range g.Items {
				out = append(out, hit{i.Title.In(r.U.Locale), "", i.Path, i.Icon})
			}
		}
		var sites []panel.Site
		if opens(r.U, http.MethodGet, "/sites") {
			var err error
			if sites, err = r.sites(0); err != nil {
				return nil, err
			}
		}
		for _, x := range sites {
			out = append(out, hit{x.Title(), runtimeName(x, r.U.Locale), "/sites/" + strconv.FormatInt(x.ID, 10), "globe"})
		}
		if r.U.Staff() {
			people, err := r.P.People(r.Request.Context(), r.U, "")
			if err != nil {
				return nil, err
			}
			for _, x := range people {
				out = append(out, hit{x.Name, x.Email, "/customers/" + strconv.FormatInt(x.ID, 10), "person"})
			}
		}
		return out, nil
	})
}

// Sites

type sitePage struct {
	S     panel.Site  `json:"site"`
	State panel.State `json:"state"`
	Tab   string      `json:"-"`
	Extra any         `json:"extra,omitempty"`
}

func (s *Server) sitePage(r *req, tab string, extra any) (any, error) {
	x, err := r.P.Site(r.Request.Context(), r.U, r.id())
	if err != nil {
		return nil, err
	}
	p := sitePage{S: r.U.Show(x), Tab: tab, Extra: extra}
	if err := r.P.Ask(r.Request.Context(), r.U, x.ID, "site.state", nil, &p.State); err != nil {
		p.State.State = "unknown"
	}
	return p, nil
}

// dbKinds are the kinds of databases a server has, all of them when it does not say.
func dbKinds(programs []engine.Software) (out []core.DBKind) {
	for _, k := range core.DBKinds {
		if slices.ContainsFunc(programs, func(p engine.Software) bool { return p.Name == k.Name && p.Installed }) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return core.DBKinds
	}
	return out
}

func (s *Server) versions(ctx context.Context, server int64) map[string][]engine.Software {
	out := map[string][]engine.Software{}
	var list []engine.Software
	if c, err := s.P.Engine(ctx, server); err == nil {
		_ = c.Call(ctx, "software.list", struct{}{}, &list, nil)
	}
	for _, x := range list {
		out[x.Group] = append(out[x.Group], x)
	}
	return out
}

func (s *Server) sites() {
	s.get(anyone, "/sites", "sites", func(r *req) (any, error) {
		all, err := r.sites(0)
		if err != nil {
			return nil, err
		}
		return withWatch(r.Request.Context(), r.P, r.U, all)
	})
	s.get(anyone, "/sites/new", "site-new", func(r *req) (any, error) {
		ctx := r.Request.Context()
		out := gin.H{"versions": s.versions(ctx, r.U.Server), "apps": catalog(r.U), "kinds": core.Kinds, "webs": s.webs(ctx, r.U.Server)}
		if r.U.Staff() {
			people, err := r.P.People(ctx, r.U, "")
			if err != nil {
				return nil, err
			}
			out["people"] = people
		}
		return out, nil
	})
	s.do(anyone, "/sites", func(r *req) (*Done, error) {
		in := panel.NewSite{Kind: core.KindPHP}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		m, err := r.P.AddSite(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		d := said("The site is being made.", "Site oluşturuluyor.").to("/sites/" + strconv.FormatInt(m.ID, 10)).task(m.Task).with(m)
		if a, ok := panel.AppByName(in.App); ok && a.Login {
			d.secret(core.T("User", "Kullanıcı").In(r.U.Locale), m.Admin, core.T("Password", "Parola").In(r.U.Locale), m.Password)
		}
		return d, nil
	})
	s.get(anyone, "/sites/:id", "site", func(r *req) (any, error) {
		dbs := []panel.Database{}
		if r.U.May(panel.PartDatabases) {
			var err error
			if dbs, err = r.P.Databases(r.Request.Context(), r.U, r.id()); err != nil {
				return nil, err
			}
		}
		return s.sitePage(r, "", dbs)
	})
	s.get(anyone, "/sites/:id/settings", "site-settings", func(r *req) (any, error) {
		x, err := r.P.Site(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "settings", gin.H{"versions": s.versions(r.Request.Context(), x.Server), "webs": s.webs(r.Request.Context(), x.Server)})
	})
	s.get(anyone, "/sites/:id/speed", "site-speed", func(r *req) (any, error) {
		x, err := r.P.Site(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "speed", gin.H{"web": s.webs(r.Request.Context(), x.Server)})
	})
	for _, tab := range []string{"domains", "ssl", "security", "terminal", "remove"} {
		s.get(anyone, "/sites/:id/"+tab, "site-"+tab, func(r *req) (any, error) { return s.sitePage(r, tab, nil) })
	}
	// Every form on the pages of a site ends here. It sends only the fields it shows.
	s.do(anyone, "/sites/:id", func(r *req) (*Done, error) {
		task, err := r.P.EditSite(r.Request.Context(), r.U, r.id(), func(x *panel.Site) error {
			// JSON would mix new lines into the old ones, so each list is empty first and comes back when nobody sent it.
			gate, rules := x.Gate, x.Rules
			defer func() { x.Gate, x.Rules = gate, rules }() // have pages of their own
			lists := []*map[string]string{&x.App.Env, &x.PHP.Ini, &x.Pages}
			var old []map[string]string
			for _, m := range lists {
				old = append(old, *m)
				*m = nil
			}
			err := r.read(x)
			for i, m := range lists {
				if *m == nil {
					*m = old[i]
				}
			}
			return err
		})
		return said("Saved.", "Kaydedildi.").task(task), err
	})
	s.do(anyone, "/sites/:id/redirects", func(r *req) (*Done, error) {
		var in struct {
			From   string `json:"from"`
			To     string `json:"to"`
			Code   int    `json:"code"`
			Name   string `json:"name"`
			Remove bool   `json:"remove"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		_, err := r.P.EditSite(r.Request.Context(), r.U, r.id(), func(x *panel.Site) error {
			x.Redirects = slices.DeleteFunc(x.Redirects, func(o core.Redirect) bool { return o.From == in.From && o.Name == in.Name })
			if !in.Remove {
				x.Redirects = append(x.Redirects, core.Redirect{From: in.From, To: in.To, Code: in.Code, Name: in.Name})
			}
			return nil
		})
		return said("Saved.", "Kaydedildi."), err
	})
	s.do(anyone, "/sites/:id/logins", func(r *req) (*Done, error) {
		var in struct {
			Name     string `json:"name"`
			Password string `json:"password"`
			Remove   bool   `json:"remove"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Remove {
			in.Password = ""
		} else if len(in.Password) < 8 {
			return nil, core.Bad("password", core.T("Use at least 8 characters.", "En az 8 karakter kullanın."))
		}
		return said("Saved.", "Kaydedildi."), r.P.SetLogin(r.Request.Context(), r.U, r.id(), in.Name, in.Password)
	})
	s.do(anyone, "/sites/:id/folders", func(r *req) (*Done, error) {
		var in struct {
			Path     string `json:"path"`
			Name     string `json:"name"`
			Password string `json:"password"`
			Remove   bool   `json:"remove"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Remove {
			in.Password = ""
		} else if len(in.Password) < 8 {
			return nil, core.Bad("password", core.T("Use at least 8 characters.", "En az 8 karakter kullanın."))
		}
		return said("Saved.", "Kaydedildi."), r.P.SetFolder(r.Request.Context(), r.U, r.id(), in.Path, in.Name, in.Password)
	})
	s.gates()
	s.rules()
	s.do(anyone, "/sites/:id/do/:what", func(r *req) (*Done, error) {
		d := said("Restarted.", "Yeniden başlatıldı.")
		if r.Param("what") == "purge" {
			return said("The stored pages are gone.", "Saklanan sayfalar silindi."), r.P.PurgeSite(r.Request.Context(), r.U, r.id())
		}
		return d, r.P.Ask(r.Request.Context(), r.U, r.id(), "site.do", map[string]any{"do": r.Param("what")}, nil)
	})
	s.do(anyone, "/sites/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
			Files   bool   `json:"files"`
			DBs     bool   `json:"databases"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The site is gone.", "Site silindi.").to("/sites"), r.P.RemoveSite(r.Request.Context(), r.U, r.id(), in.Confirm, in.Files, in.DBs)
	})
	s.do(anyone, "/sites/:id/certificate", func(r *req) (*Done, error) {
		id, err := r.P.Certify(r.Request.Context(), r.U, r.id())
		return said("The certificate is on its way.", "Sertifika yolda.").task(id), err
	})
	s.do(anyone, "/sites/:id/certificate/own", func(r *req) (*Done, error) {
		var in struct {
			Cert string `json:"cert"`
			Key  string `json:"key"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The site uses your certificate now.", "Site artık sizin sertifikanızı kullanıyor."), r.P.OwnCert(r.Request.Context(), r.U, r.id(), in.Cert, in.Key)
	})
	s.do(anyone, "/sites/:id/run", func(r *req) (*Done, error) {
		var in struct {
			Command string `json:"command"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.RunCommand(r.Request.Context(), r.U, r.id(), in.Command)
		return said("", "").task(id), err
	})
	s.get(anyone, "/sites/:id/deploy", "site-deploy", func(r *req) (any, error) {
		key := ""
		if err := r.P.Ask(r.Request.Context(), r.U, r.id(), "site.key", nil, &key); err != nil {
			return nil, err
		}
		hook, err := r.P.Hook(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "deploy", gin.H{"key": key, "hook": "https://" + s.outer(r.Context) + "/hook/" + hook})
	})
	s.do(anyone, "/sites/:id/deploy", func(r *req) (*Done, error) {
		id, err := r.P.Deploy(r.Request.Context(), r.U, r.id())
		return said("The newest version is on its way.", "En yeni sürüm yolda.").task(id), err
	})
	s.router.POST("/hook/:secret", func(c *gin.Context) {
		id, err := s.P.Hooked(c.Request.Context(), c.Param("secret"), ip(c))
		if err != nil {
			c.Request.Header.Set("Accept", "application/json")
			s.fail(c, err)
			return
		}
		c.JSON(http.StatusAccepted, Done{OK: true, Task: id})
	})
	s.get(anyone, "/sites/:id/backups", "site-backups", func(r *req) (any, error) {
		all := []engine.Backup{}
		if err := r.P.Ask(r.Request.Context(), r.U, r.id(), "backup.list", nil, &all); err != nil {
			return nil, err
		}
		return s.sitePage(r, "backups", all)
	})
	s.do(anyone, "/sites/:id/backups", func(r *req) (*Done, error) {
		id, err := r.P.MakeBackup(r.Request.Context(), r.U, r.id())
		return said("The backup is being made.", "Yedek alınıyor.").task(id), err
	})
	s.do(anyone, "/sites/:id/backups/:name/restore", func(r *req) (*Done, error) {
		var in struct {
			Files bool `json:"files"`
			DBs   bool `json:"databases"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.RestoreBackup(r.Request.Context(), r.U, r.id(), r.Param("name"), in.Files, in.DBs)
		return said("The backup is coming back.", "Yedek geri yükleniyor.").task(id), err
	})
	s.do(anyone, "/sites/:id/backups/:name/remove", func(r *req) (*Done, error) {
		return said("The backup is gone.", "Yedek silindi."), r.P.Ask(r.Request.Context(), r.U, r.id(), "backup.remove", map[string]any{"name": r.Param("name")}, nil)
	})
	s.router.GET("/sites/:id/backups/:name", s.in(anyone, func(r *req) error {
		body, name, err := r.P.BackupGet(r.Request.Context(), r.U, r.id(), r.Param("name"))
		if err != nil {
			return err
		}
		return send(r.Context, body, name, "")
	}))
	s.get(anyone, "/sites/:id/logs", "site-logs", func(r *req) (any, error) {
		which := r.DefaultQuery("which", "access")
		lines := []string{}
		if err := r.P.Ask(r.Request.Context(), r.U, r.id(), "site.logs", map[string]any{"which": which, "lines": 300}, &lines); err != nil {
			return nil, err
		}
		return s.sitePage(r, "logs", gin.H{"which": which, "lines": lines})
	})
	s.get(anyone, "/sites/:id/stats", "site-stats", func(r *req) (any, error) {
		var st engine.Stats
		if err := r.P.Ask(r.Request.Context(), r.U, r.id(), "site.stats", nil, &st); err != nil {
			return nil, err
		}
		return s.sitePage(r, "stats", st)
	})
}

// webs are the web servers a site can choose on its server.
func (s *Server) webs(ctx context.Context, server int64) engine.Web {
	var w engine.Web
	if c, err := s.P.Engine(ctx, server); err == nil {
		_ = c.Call(ctx, "web.get", struct{}{}, &w, nil)
	}
	return w
}

// send passes a file on to the browser, always as a download.
func send(c *gin.Context, body io.ReadCloser, name, length string) error {
	defer body.Close()
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if length != "" {
		c.Header("Content-Length", length)
	}
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, body); err != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}

// Files, databases, mail, DNS, jobs and access

func (r *req) user() int64 {
	n, _ := strconv.ParseInt(r.Query("user"), 10, 64)
	return n
}

func (s *Server) data() {
	s.get(anyone, "/files", "files", func(r *req) (any, error) {
		p := r.DefaultQuery("path", "sites")
		if m := r.U.Mate; m != nil && m.Rights.Only && r.Query("path") == "" && !wantsJSON(r.Context) { // straight to the only folder they have
			if all, err := r.sites(0); err == nil && len(all) == 1 {
				p = "sites/" + all[0].Dir
			}
		}
		list := []engine.File{}
		if err := r.P.FileCall(r.Request.Context(), r.U, r.user(), "list", map[string]any{"path": p}, &list); err != nil {
			if core.AsError(err).Code == "conflict" && !wantsJSON(r.Context) {
				return gin.H{"path": p, "files": list, "problem": core.AsError(err).Msg, "user": r.user()}, nil
			}
			return nil, err
		}
		return gin.H{"path": p, "files": list, "user": r.user(), "home": p == "." || p == "" || p == "/"}, nil
	})
	s.get(anyone, "/files/edit", "file-edit", func(r *req) (any, error) {
		var out struct {
			Text string `json:"text"`
		}
		p := r.Query("path")
		if err := r.P.FileCall(r.Request.Context(), r.U, r.user(), "read", map[string]any{"path": p}, &out); err != nil {
			return nil, err
		}
		return gin.H{"path": p, "text": out.Text, "user": r.user(), "folder": path.Dir(p)}, nil
	})
	s.router.GET("/files/get", s.in(anyone, func(r *req) error {
		body, length, err := r.P.FileGet(r.Request.Context(), r.U, r.user(), r.Query("path"))
		if err != nil {
			return err
		}
		return send(r.Context, body, path.Base(r.Query("path")), length)
	}))
	s.router.PUT("/files/put", s.in(anyone, func(r *req) error {
		if err := r.P.FilePut(r.Request.Context(), r.U, r.user(), r.Query("path"), r.Request.Body); err != nil {
			return err
		}
		r.JSON(http.StatusOK, Done{OK: true})
		return nil
	}))
	s.do(anyone, "/files/:op", func(r *req) (*Done, error) {
		var in struct {
			Path  string   `json:"path"`
			To    string   `json:"to"`
			Paths []string `json:"paths"`
			Text  string   `json:"text"`
			Mode  string   `json:"mode"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		op := r.Param("op")
		if !slices.Contains([]string{"write", "mkdir", "move", "chmod", "remove", "zip", "unzip"}, op) {
			return nil, core.ErrNotFound
		}
		return said("Done.", "Tamam."), r.P.FileCall(r.Request.Context(), r.U, r.user(), op, map[string]any{"path": in.Path, "to": in.To, "paths": in.Paths, "text": in.Text, "mode": in.Mode}, nil)
	})

	s.get(anyone, "/databases", "databases", func(r *req) (any, error) {
		ctx := r.Request.Context()
		dbs, err := r.P.Databases(ctx, r.U, 0)
		if err != nil {
			return nil, err
		}
		sites, err := r.sites(0)
		programs := s.versions(ctx, r.U.Server)["database"]
		who, _ := strconv.ParseInt(r.Query("user"), 10, 64)
		caches, away := r.P.Caches(ctx, r.U, who) // without the server the list is still worth showing
		if away != nil && who != 0 {
			return nil, away
		}
		return gin.H{"databases": dbs, "sites": sites, "programs": programs, "kinds": dbKinds(programs), "caches": caches, "cache_kinds": core.CacheKinds}, err
	})
	s.do(anyone, "/databases/cache", func(r *req) (*Done, error) {
		var in struct {
			Name   string `json:"name"`
			Memory int    `json:"memory"`
			User   int64  `json:"user"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.SetCache(r.Request.Context(), r.U, in.User, in.Name, in.Memory)
		return said("Your sites start anew for a moment.", "Siteleriniz kısa bir an yeniden başlar.").task(id), err
	})
	s.do(anyone, "/databases", func(r *req) (*Done, error) {
		var in panel.NewDatabase
		if err := r.read(&in); err != nil {
			return nil, err
		}
		a, err := r.P.AddDatabase(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		l := r.U.Locale
		return said("The database is ready. Copy the password now, it is not shown again.", "Veritabanı hazır. Parolayı şimdi kopyalayın, bir daha gösterilmez.").
			secret(core.T("Server", "Sunucu").In(l), a.Host+":"+strconv.Itoa(a.Port), core.T("Database", "Veritabanı").In(l), a.Name, core.T("User", "Kullanıcı").In(l), a.Login, core.T("Password", "Parola").In(l), a.Password, core.T("All in one line", "Hepsi tek satırda").In(l), a.URL).with(a).to("/databases"), nil
	})
	s.do(anyone, "/databases/:id/password", func(r *req) (*Done, error) {
		var in struct {
			Password string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		p, err := r.P.DatabasePassword(r.Request.Context(), r.U, r.id(), in.Password)
		return said("The new password works now. Change it in your program too.", "Yeni parola geçerli. Programınızda da değiştirin.").secret(core.T("Password", "Parola").In(r.U.Locale), p), err
	})
	s.do(anyone, "/databases/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The database is gone.", "Veritabanı silindi.").to("/databases"), r.P.RemoveDatabase(r.Request.Context(), r.U, r.id(), in.Confirm)
	})
	s.get(anyone, "/databases/:id", "database", func(r *req) (any, error) {
		ctx := r.Request.Context()
		d, _, err := r.P.Database(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		out := gin.H{"db": d, "table": r.Query("table"), "at": 0, "tool": r.P.ToolFor(ctx, d.Engine, s.versions(ctx, d.Server)["tools"])}
		if out["tables"], err = r.P.Tables(ctx, r.U, d.ID); err != nil {
			return nil, err
		}
		if t := r.Query("table"); t != "" {
			at, _ := strconv.Atoi(r.Query("page"))
			if out["rows"], err = r.P.Rows(ctx, r.U, d.ID, t, at); err != nil {
				return nil, err
			}
			out["at"] = max(at, 0)
		}
		return out, nil
	})
	s.router.POST("/databases/:id/open", s.in(anyone, s.openVisit))
	s.do(anyone, "/databases/:id/query", func(r *req) (*Done, error) {
		var in struct {
			SQL string `json:"sql"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		out, err := r.P.Query(r.Request.Context(), r.U, r.id(), in.SQL)
		return said("Done.", "Tamam.").with(out), err
	})
	s.router.GET("/databases/:id/export", s.in(anyone, func(r *req) error {
		body, name, err := r.P.ExportDatabase(r.Request.Context(), r.U, r.id())
		if err != nil {
			return err
		}
		return send(r.Context, body, name, "")
	}))
	s.router.PUT("/databases/:id/import", s.in(anyone, func(r *req) error {
		if err := r.P.ImportDatabase(r.Request.Context(), r.U, r.id(), r.Request.Body); err != nil {
			return err
		}
		r.JSON(http.StatusOK, Done{OK: true, Message: core.T("The file is in the database.", "Dosya veritabanına aktarıldı.").In(r.U.Locale)})
		return nil
	}))

	s.get(anyone, "/cron", "cron", func(r *req) (any, error) {
		jobs, err := r.P.Jobs(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		sites, err := r.sites(0)
		return gin.H{"jobs": jobs, "sites": sites}, err
	})
	s.do(anyone, "/cron", func(r *req) (*Done, error) {
		var in core.Job
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi.").to("/cron"), r.P.SaveJob(r.Request.Context(), r.U, in)
	})
	s.do(anyone, "/cron/:id/run", func(r *req) (*Done, error) {
		return said("Started. The result is in the log of the site.", "Başladı. Sonuç sitenin günlüğünde."), r.P.RunJob(r.Request.Context(), r.U, r.id())
	})
	s.do(anyone, "/cron/:id/remove", func(r *req) (*Done, error) {
		return said("The job is gone.", "İş silindi.").to("/cron"), r.P.RemoveJob(r.Request.Context(), r.U, r.id())
	})

	s.get(anyone, "/mail", "mail", func(r *req) (any, error) {
		ctx := r.Request.Context()
		all, err := r.P.MailDomains(ctx, r.U)
		if err != nil {
			return nil, err
		}
		sites, err := r.sites(0)
		ready := slices.ContainsFunc(s.versions(ctx, r.U.Server)["mail"], func(x engine.Software) bool { return x.Installed })
		return gin.H{"domains": all, "sites": sites, "ready": ready}, err
	})
	s.do(anyone, "/mail", func(r *req) (*Done, error) {
		var in struct {
			User   int64  `json:"user"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.AddMailDomain(r.Request.Context(), r.U, in.User, in.Domain)
		return said("Mail is on for this domain. Add the first mailbox.", "Bu alan adı için e-posta açık. İlk posta kutusunu ekleyin.").to("/mail/" + strconv.FormatInt(id, 10)), err
	})
	s.get(anyone, "/mail/:id", "mail-domain", func(r *req) (any, error) {
		ctx := r.Request.Context()
		d, err := r.P.MailDomain(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		recs, err := r.P.MailRecords(ctx, d)
		return gin.H{"domain": d, "records": recs, "host": r.P.Hostname(ctx, d.Server)}, err
	})
	s.do(anyone, "/mail/:id/boxes", func(r *req) (*Done, error) {
		var in panel.SaveBox
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SaveMailbox(r.Request.Context(), r.U, r.id(), in)
	})
	s.do(anyone, "/mail/:id/boxes/:box/remove", func(r *req) (*Done, error) {
		return said("The mailbox is gone.", "Posta kutusu silindi."), r.P.RemoveMailbox(r.Request.Context(), r.U, r.id(), r.num("box"))
	})
	s.do(anyone, "/mail/:id/aliases", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
			To   string `json:"to"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.AddAlias(r.Request.Context(), r.U, r.id(), in.Name, in.To)
	})
	s.do(anyone, "/mail/:id/aliases/:alias/remove", func(r *req) (*Done, error) {
		return said("The forward is gone.", "Yönlendirme silindi."), r.P.RemoveAlias(r.Request.Context(), r.U, r.id(), r.num("alias"))
	})
	s.do(anyone, "/mail/:id/records", func(r *req) (*Done, error) {
		return said("The records are in the DNS now.", "Kayıtlar artık DNS'te."), r.P.MailToZone(r.Request.Context(), r.U, r.id())
	})
	s.do(anyone, "/mail/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Mail is off for this domain.", "Bu alan adı için e-posta kapalı.").to("/mail"), r.P.RemoveMailDomain(r.Request.Context(), r.U, r.id(), in.Confirm)
	})

	s.get(anyone, "/dns", "dns", func(r *req) (any, error) {
		ctx := r.Request.Context()
		all, err := r.P.Zones(ctx, r.U)
		ready := slices.ContainsFunc(s.versions(ctx, r.U.Server)["dns"], func(x engine.Software) bool { return x.Installed })
		return gin.H{"zones": all, "ready": ready, "nameservers": r.P.NameServers(ctx)}, err
	})
	s.do(anyone, "/dns", func(r *req) (*Done, error) {
		var in struct {
			User   int64  `json:"user"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.AddZone(r.Request.Context(), r.U, in.User, in.Domain)
		return said("The domain is ready.", "Alan adı hazır.").to("/dns/" + strconv.FormatInt(id, 10)), err
	})
	s.get(anyone, "/dns/:id", "dns-zone", func(r *req) (any, error) {
		z, err := r.P.Zone(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		ds, _ := r.P.DS(r.Request.Context(), z)
		return gin.H{"zone": z, "ds": ds, "types": []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA"}}, nil
	})
	s.do(anyone, "/dns/:id/records", func(r *req) (*Done, error) {
		var in core.Record
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SaveRecord(r.Request.Context(), r.U, r.id(), in)
	})
	s.do(anyone, "/dns/:id/records/:record/remove", func(r *req) (*Done, error) {
		return said("The record is gone.", "Kayıt silindi."), r.P.RemoveRecord(r.Request.Context(), r.U, r.id(), r.num("record"))
	})
	s.do(anyone, "/dns/:id/dnssec", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetDNSSEC(r.Request.Context(), r.U, r.id(), in.On)
	})
	s.do(anyone, "/dns/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The domain is gone.", "Alan adı silindi.").to("/dns"), r.P.RemoveZone(r.Request.Context(), r.U, r.id(), in.Confirm)
	})

	s.get(anyone, "/access", "access", func(r *req) (any, error) {
		ctx := r.Request.Context()
		keys, ftp, err := []panel.Key{}, []panel.FTP{}, error(nil)
		if r.U.May(panel.PartSSH) {
			if keys, err = r.P.Keys(ctx, r.U); err != nil {
				return nil, err
			}
		}
		if r.U.May(panel.PartFTP) {
			ftp, err = r.P.FTPs(ctx, r.U)
		}
		ready := slices.ContainsFunc(s.versions(ctx, r.U.Server)["access"], func(x engine.Software) bool { return x.Name == "ftp" && x.Installed })
		return gin.H{"keys": keys, "ftp": ftp, "host": r.P.Hostname(ctx, r.U.Server), "ftp_ready": ready, "account": r.U.Account}, err
	})
	s.do(anyone, "/access/password", func(r *req) (*Done, error) {
		var in struct {
			Password string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The password for SFTP is set.", "SFTP parolası ayarlandı."), r.P.SystemPassword(r.Request.Context(), r.U, in.Password)
	})
	s.do(anyone, "/access/keys", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
			Key  string `json:"key"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The key works now.", "Anahtar artık geçerli."), r.P.AddKey(r.Request.Context(), r.U, in.Name, in.Key)
	})
	s.do(anyone, "/access/keys/:id/remove", func(r *req) (*Done, error) {
		return said("The key no longer works.", "Anahtar artık geçerli değil."), r.P.RemoveKey(r.Request.Context(), r.U, r.id())
	})
	s.do(anyone, "/access/ftp", func(r *req) (*Done, error) {
		var in struct {
			User     int64  `json:"user"`
			Name     string `json:"name"`
			Password string `json:"password"`
			Path     string `json:"path"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		name, err := r.P.AddFTP(r.Request.Context(), r.U, in.User, in.Name, in.Password, in.Path)
		return &Done{msg: core.Tf("The FTP account %s is ready.", "%s FTP hesabı hazır.", name)}, err
	})
	s.do(anyone, "/access/ftp/:id/remove", func(r *req) (*Done, error) {
		return said("The FTP account is gone.", "FTP hesabı silindi."), r.P.RemoveFTP(r.Request.Context(), r.U, r.id())
	})
}

// Customers, resellers and packages

func (s *Server) staff() {
	s.get(staff, "/customers", "customers", func(r *req) (any, error) {
		ctx := r.Request.Context()
		people, err := r.P.People(ctx, r.U, "")
		if err != nil {
			return nil, err
		}
		plans, err := r.P.Plans(ctx, r.U)
		if err != nil {
			return nil, err
		}
		servers, err := r.P.Servers(ctx)
		if r.U.Role != panel.Admin {
			servers = nil
		}
		return gin.H{"people": people, "plans": plans, "servers": servers, "post": r.P.CanPost(ctx)}, err
	})
	s.do(staff, "/customers", func(r *req) (*Done, error) {
		var in panel.NewPerson
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Password == "" {
			in.Password = core.Password()
		}
		n, err := r.P.AddPerson(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		if in.Invite {
			return said("The account is ready. A letter with a link for the password is on its way.", "Hesap hazır. Parola bağlantısı olan ileti yola çıktı.").with(n).to("/customers/" + strconv.FormatInt(n.ID, 10)), nil
		}
		l := r.U.Locale
		return said("The account is ready. Send these details to the person.", "Hesap hazır. Bu bilgileri kişiye iletin.").
			secret(core.T("Address", "Adres").In(l), "https://"+s.addressFor(r.Context, &n), core.T("E-mail", "E-posta").In(l), n.Email, core.T("Password", "Parola").In(l), in.Password).
			with(n).to("/customers/" + strconv.FormatInt(n.ID, 10)), nil
	})
	s.get(staff, "/customers/:id", "customer", func(r *req) (any, error) {
		ctx := r.Request.Context()
		x, err := r.P.Person(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		used, err := r.P.Used(ctx, &x)
		if err != nil {
			return nil, err
		}
		sites, err := r.sites(x.ID)
		if err != nil {
			return nil, err
		}
		plans, err := r.P.Plans(ctx, r.U)
		if err != nil {
			return nil, err
		}
		traffic, err := r.P.Traffic(ctx, &x)
		if err != nil {
			return nil, err
		}
		team, err := r.team(ctx, x.ID, sites)
		if err != nil {
			return nil, err
		}
		out := gin.H{"person": x, "used": used, "sites": sites, "plans": plans, "traffic": traffic, "team": team, "fields": panel.Fields}
		if x.Role == panel.Reseller {
			own, err := r.P.Addresses(ctx, &x)
			if err != nil {
				return nil, err
			}
			out["reseller"], out["addresses"] = r.P.Reseller(ctx, x.ID), own
		}
		return out, nil
	})
	s.do(staff, "/customers/:id/traffic", func(r *req) (*Done, error) {
		return said("The websites open again and stay open until the end of the month.", "Web siteleri yeniden açılıyor ve ay sonuna kadar açık kalıyor."), r.P.OpenTraffic(r.Request.Context(), r.U, r.id())
	})
	s.do(staff, "/customers/:id", func(r *req) (*Done, error) {
		x, err := r.P.Person(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		in := panel.ChangePerson{Email: x.Email, Name: x.Name, Note: x.Note}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.EditPerson(r.Request.Context(), r.U, x.ID, in)
	})
	s.do(staff, "/customers/:id/extra", func(r *req) (*Done, error) {
		x, err := r.P.Person(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		in := x.Extra // a program says only what changes, the form says everything
		if strings.HasPrefix(r.ContentType(), "application/json") {
			err = r.read(&in)
		} else {
			in = core.Limits{}
			err = r.numbers(&in, core.T("Write how much more, or leave the field empty.", "Ne kadar fazla olacağını yazın ya da alanı boş bırakın."))
			for _, k := range panel.Switches {
				k.Set(&in, r.Request.PostForm.Get(k.Key) == "on")
			}
		}
		if err != nil {
			return nil, err
		}
		return said("Saved. It stays when the package changes.", "Kaydedildi. Paket değişse de kalır."), r.P.SetExtra(r.Request.Context(), r.U, x.ID, in)
	})
	s.do(staff, "/customers/:id/invite", func(r *req) (*Done, error) {
		return said("A letter with a link for a new password is on its way.", "Yeni parola bağlantısı olan ileti yola çıktı."), r.P.Invite(r.Request.Context(), r.U, r.id())
	})
	s.do(staff, "/customers/:id/pause", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.Suspend(r.Request.Context(), r.U, r.id(), in.On)
		return said("Working on it.", "İşlem sürüyor.").task(id), err
	})
	s.do(staff, "/customers/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.RemovePerson(r.Request.Context(), r.U, r.id(), in.Confirm)
		return said("The account is being deleted.", "Hesap siliniyor.").to("/customers").task(id), err
	})
	// For programs: a shop where the customer has signed in already leads them on with it.
	s.do(staff, "/customers/:id/link", func(r *req) (*Done, error) {
		to, err := r.P.SignInLink(r.Request.Context(), r.U, r.id())
		return said("This link signs the person in once, within two minutes.", "Bu bağlantı kişiyi iki dakika içinde bir kez içeri alır.").with(gin.H{"link": to}), err
	})
	s.do(staff, "/customers/:id/enter", func(r *req) (*Done, error) {
		own, _ := r.Cookie(cookie)
		t, err := r.P.LoginAs(r.Request.Context(), r.U, r.id(), r.Request.UserAgent())
		if err != nil {
			return nil, err
		}
		http.SetCookie(r.Writer, &http.Cookie{Name: cookie + "-own", Value: own, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		setCookie(r.Context, t)
		return said("You see the panel as this person now.", "Paneli artık bu kişi olarak görüyorsunuz.").to("/"), nil
	})
	s.get(staff, "/plans", "plans", func(r *req) (any, error) {
		plans, err := r.P.Plans(r.Request.Context(), r.U)
		return gin.H{"plans": plans, "fields": panel.Fields, "features": r.U.Offers()}, err
	})
	save := func(r *req) (*Done, error) {
		pl := panel.Plan{Limits: core.Limits{Domains: -1, Disk: -1, RAM: -1, CPU: -1, Procs: -1, IOPS: -1, IO: -1, Traffic: -1, Databases: -1, Mailboxes: -1, FTP: -1, Cron: -1, Backups: -1, Customers: -1}}
		var old panel.Plan
		if r.id() != 0 {
			var err error
			if old, err = r.P.Plan(r.Request.Context(), r.U, r.id()); err != nil {
				return nil, err
			}
		}
		if strings.HasPrefix(r.ContentType(), "application/json") {
			if old.ID != 0 {
				pl = old // a program says only what changes
			}
			if err := r.read(&pl); err != nil {
				return nil, err
			}
		} else {
			// People leave a field empty when there is no limit.
			if err := r.numbers(&pl.Limits, core.T("Write a number, or leave the field empty for no limit.", "Bir sayı yazın ya da sınırsız için boş bırakın.")); err != nil {
				return nil, err
			}
			f := r.Request.PostForm
			pl.Name, pl.Role = f.Get("name"), f.Get("role")
			on := func(k string) bool { return f.Get(k) == "on" }
			pl.Limits.Apps, pl.Limits.Shell, pl.Limits.Soft, pl.Limits.Oversell, pl.Limits.Addresses = on("apps"), on("shell"), on("soft"), on("oversell"), on("addresses")
			pl.Limits.Off = slices.Clone(old.Limits.Off)
			if f.Has("_parts") { // the list has only what they can hand out
				for _, x := range r.U.Offers() {
					pl.Limits.Off = slices.DeleteFunc(pl.Limits.Off, func(k string) bool { return k == x.Key })
					if !slices.Contains(f["parts"], x.Key) {
						pl.Limits.Off = append(pl.Limits.Off, x.Key)
					}
				}
			}
		}
		pl.ID = r.id()
		_, err := r.P.SavePlan(r.Request.Context(), r.U, pl)
		return said("Saved.", "Kaydedildi.").to("/plans"), err
	}
	s.do(staff, "/plans", save)
	s.do(staff, "/plans/:id", save)
	s.do(staff, "/plans/:id/remove", func(r *req) (*Done, error) {
		return said("The package is gone.", "Paket silindi.").to("/plans"), r.P.RemovePlan(r.Request.Context(), r.U, r.id())
	})
}

// The machines

type serverState struct {
	Away     string                `json:"away,omitempty"`
	Info     engine.Info           `json:"info"`
	Hour     []engine.Sample       `json:"hour"`
	Day      []engine.Sample       `json:"day"`
	Services []engine.ServiceState `json:"services"`
	Web      engine.Web            `json:"web"`
}

func (s *Server) serverState(ctx context.Context, id int64) *serverState {
	out := &serverState{}
	c, err := s.P.Engine(ctx, id)
	if err == nil {
		err = c.Call(ctx, "sys.info", struct{}{}, &out.Info, nil)
	}
	if err != nil {
		out.Away = core.AsError(err).Msg.EN
		return out
	}
	var m struct{ Hour, Day []engine.Sample }
	_ = c.Call(ctx, "sys.metrics", struct{}{}, &m, nil)
	out.Hour, out.Day = m.Hour, m.Day
	_ = c.Call(ctx, "sys.services", struct{}{}, &out.Services, nil)
	_ = c.Call(ctx, "web.get", struct{}{}, &out.Web, nil)
	return out
}

func (r *req) server() int64 {
	if n, _ := strconv.ParseInt(r.Query("server"), 10, 64); n > 0 {
		return n
	}
	return 1
}

// call asks the engine of the server the page is about.
func (r *req) call(op string, in, out any) error {
	c, err := r.P.Engine(r.Request.Context(), r.server())
	if err != nil {
		return err
	}
	if in == nil {
		in = struct{}{}
	}
	return c.Call(r.Request.Context(), op, in, out, nil)
}

func (s *Server) server() {
	s.router.GET("/join/"+brand.Bin, func(c *gin.Context) {
		f, err := os.Open(s.Program)
		if err != nil {
			s.fail(c, err)
			return
		}
		defer f.Close()
		c.Header("Content-Type", "application/octet-stream")
		if st, err := f.Stat(); err == nil {
			http.ServeContent(c.Writer, c.Request, brand.Bin, st.ModTime(), f)
		}
	})
	s.router.POST("/join", func(c *gin.Context) {
		c.Request.Header.Set("Accept", "application/json")
		var in wire.JoinRequest
		if err := json.NewDecoder(io.LimitReader(c.Request.Body, 1<<16)).Decode(&in); err != nil {
			s.fail(c, core.ErrDenied.With(err))
			return
		}
		a, err := s.P.Join(c.Request.Context(), in, ip(c))
		if err != nil {
			s.fail(c, err)
			return
		}
		c.JSON(http.StatusOK, a)
	})
	s.get(admin, "/servers", "servers", func(r *req) (any, error) {
		all, err := r.P.Servers(r.Request.Context())
		if err != nil {
			return nil, err
		}
		type line struct {
			panel.Server
			State *serverState `json:"state"`
		}
		out := []line{}
		for _, x := range all {
			l := line{Server: x, State: &serverState{Away: "-"}}
			if x.Joined {
				l.State = s.serverState(r.Request.Context(), x.ID)
			}
			out = append(out, l)
		}
		return out, nil
	})
	command := func(r *req, token string) string {
		host := s.outer(r.Context)
		pin := s.pin()
		return "curl -fsSk --pinnedpubkey 'sha256//" + s.keyPin() + "' https://" + host + "/join/" + brand.Bin + " -o /usr/local/bin/" + brand.Bin + " && chmod +x /usr/local/bin/" + brand.Bin + " && " + brand.Bin + " join " + host + " " + pin + " " + token
	}
	s.do(admin, "/servers", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		_, token, err := r.P.AddServer(r.Request.Context(), r.U, in.Name)
		if err != nil {
			return nil, err
		}
		return said("Run this command as root on the new server within an hour. It appears here by itself.", "Bu komutu yeni sunucuda bir saat içinde root olarak çalıştırın. Sunucu burada kendiliğinden görünür.").secret("", command(r, token)).to("/servers"), nil
	})
	s.get(admin, "/servers/:id", "server", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		return gin.H{"server": x, "state": s.serverState(r.Request.Context(), x.ID), "hostname": r.P.Hostname(r.Request.Context(), x.ID)}, nil
	})
	s.get(admin, "/servers/:id/queue", "queue", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		q, err := r.P.MailQueue(r.Request.Context(), x.ID)
		return gin.H{"server": x, "queue": q}, err
	})
	s.do(admin, "/servers/:id/queue/:what", func(r *req) (*Done, error) {
		var in struct {
			ID string `json:"id"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		done := said("The mail server tries again now.", "Posta sunucusu şimdi yeniden deniyor.")
		if r.Param("what") != "send" {
			done = said("Deleted. It will not be sent.", "Silindi. Gönderilmeyecek.")
		}
		return done, r.P.MailQueueDo(r.Request.Context(), r.U, r.id(), r.Param("what"), in.ID)
	})
	s.get(admin, "/servers/:id/updates", "updates", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		u, err := r.P.Updates(r.Request.Context(), x.ID, false)
		return gin.H{"server": x, "updates": u}, err
	})
	s.do(admin, "/servers/:id/updates/:what", func(r *req) (*Done, error) {
		ctx := r.Request.Context()
		switch r.Param("what") {
		case "look":
			_, err := r.P.Updates(ctx, r.id(), true)
			return said("Looked just now.", "Az önce bakıldı."), err
		case "install":
			var in struct {
				Safety bool `json:"safety"`
			}
			if err := r.read(&in); err != nil {
				return nil, err
			}
			id, err := r.P.InstallUpdates(ctx, r.U, r.id(), in.Safety)
			return said("The updates are being installed.", "Güncellemeler kuruluyor.").task(id), err
		case "auto":
			var in struct {
				On bool `json:"on"`
			}
			if err := r.read(&in); err != nil {
				return nil, err
			}
			return said("Saved.", "Kaydedildi."), r.P.AutoUpdates(ctx, r.U, r.id(), in.On)
		case "self":
			return said("The new version is being installed. The panel is away for a few seconds, the websites keep running.", "Yeni sürüm kuruluyor. Panel birkaç saniye kapalı kalır, web siteleri çalışmaya devam eder."), r.P.UpdateSelf(ctx, r.U, r.id())
		case "selfauto":
			var in struct {
				On bool `json:"on"`
			}
			if err := r.read(&in); err != nil {
				return nil, err
			}
			return said("Saved.", "Kaydedildi."), r.P.AutoSelf(ctx, r.U, r.id(), in.On)
		}
		return nil, core.ErrNotFound
	})
	s.do(admin, "/servers/:id/token", func(r *req) (*Done, error) {
		token, err := r.P.NewToken(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return said("Run this command as root on the server within an hour.", "Bu komutu sunucuda bir saat içinde root olarak çalıştırın.").secret("", command(r, token)), nil
	})
	s.do(admin, "/servers/:id/remove", func(r *req) (*Done, error) {
		return said("The server is gone from the panel.", "Sunucu panelden çıkarıldı.").to("/servers"), r.P.RemoveServer(r.Request.Context(), r.U, r.id())
	})
	s.do(admin, "/servers/:id/hostname", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"hostname"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.SetHostname(r.Request.Context(), r.U, r.id(), in.Name)
		return said("Saved. The certificate follows when the name leads here.", "Kaydedildi. Ad buraya yönlenince sertifika kendiliğinden gelir.").task(id), err
	})
	s.do(admin, "/servers/:id/reboot", func(r *req) (*Done, error) {
		c, err := r.P.Engine(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		r.P.Audit(r.Request.Context(), r.U, "reboot", r.Param("id"))
		return said("The server restarts now. It is back in a minute or two.", "Sunucu şimdi yeniden başlıyor. Bir iki dakikaya döner."), c.Call(r.Request.Context(), "sys.reboot", struct{}{}, nil, nil)
	})
	s.do(admin, "/servers/:id/services/:name/:what", func(r *req) (*Done, error) {
		c, err := r.P.Engine(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		r.P.Audit(r.Request.Context(), r.U, "service", r.Param("name")+" "+r.Param("what"))
		return said("Done.", "Tamam."), c.Call(r.Request.Context(), "sys.service", map[string]string{"name": r.Param("name"), "do": r.Param("what")}, nil, nil)
	})
	s.do(admin, "/servers/:id/web", func(r *req) (*Done, error) {
		var in struct {
			Front string `json:"front"`
			Key   string `json:"key"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.SetWeb(r.Request.Context(), r.U, r.id(), in.Front, in.Key)
		return said("The web server is changing.", "Web sunucusu değişiyor.").task(id), err
	})
	s.do(admin, "/servers/:id/http3", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetHTTP3(r.Request.Context(), r.U, r.id(), in.On)
	})
	s.get(admin, "/software", "software", func(r *req) (any, error) {
		servers, err := r.P.Servers(r.Request.Context())
		return gin.H{"groups": s.versions(r.Request.Context(), r.server()), "server": r.server(), "servers": servers, "tools": r.P.Tools(r.Request.Context()), "kinds": core.DBKinds, "toolport": core.ToolPort(s.Port)}, err
	})
	s.do(admin, "/tools", func(r *req) (*Done, error) {
		var in struct {
			MariaDB string `json:"mariadb"`
			MySQL   string `json:"mysql"`
			PG      string `json:"postgresql"`
			Mongo   string `json:"mongodb"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		want := map[string]string{}
		for kind, tool := range map[string]string{"mariadb": in.MariaDB, "mysql": in.MySQL, "postgresql": in.PG, "mongodb": in.Mongo} {
			if tool != "" {
				want[kind] = tool
			}
		}
		if len(want) == 0 {
			return nil, core.Bad("", core.T("Choose a kind of database and a tool.", "Bir veritabanı türü ve bir araç seçin."))
		}
		return said("Saved.", "Kaydedildi."), r.P.SetTools(r.Request.Context(), r.U, want)
	})
	s.do(admin, "/software/:name", func(r *req) (*Done, error) {
		id, err := r.P.Install(r.Request.Context(), r.U, r.server(), r.Param("name"))
		return said("The program is being installed.", "Program kuruluyor.").task(id), err
	})
	s.do(admin, "/software/:name/remove", func(r *req) (*Done, error) {
		return said("The program is gone.", "Program kaldırıldı.").to("/software?server=" + strconv.FormatInt(r.server(), 10)), r.P.Uninstall(r.Request.Context(), r.U, r.server(), r.Param("name"))
	})
	s.get(admin, "/security", "security", func(r *req) (any, error) {
		var w struct {
			Rules core.Firewall `json:"rules"`
			Trial bool          `json:"trial"`
			Bans  []engine.Ban  `json:"bans"`
			SSH   []int         `json:"ssh"`
		}
		if err := r.call("firewall.get", nil, &w); err != nil {
			return nil, err
		}
		servers, err := r.P.Servers(r.Request.Context())
		var waf []string
		_ = r.call("waf.log", nil, &waf)
		return gin.H{"wall": w, "server": r.server(), "servers": servers, "waf": waf, "me": ip(r.Context), "door": r.P.Door()}, err
	})
	s.do(admin, "/security", func(r *req) (*Done, error) {
		var in struct {
			On    bool     `json:"on"`
			Guard bool     `json:"guard"`
			Open  []string `json:"open"`
			Block []string `json:"block"`
			Trust []string `json:"trust"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		f := core.Firewall{On: in.On, Guard: in.Guard, Block: in.Block, Trust: in.Trust}
		for _, l := range in.Open {
			p, err := portLine(l)
			if err != nil {
				return nil, err
			}
			f.Open = append(f.Open, p)
		}
		var out struct {
			Trial int `json:"trial"`
		}
		if err := r.call("firewall.apply", f, &out); err != nil {
			return nil, err
		}
		r.P.Audit(r.Request.Context(), r.U, "firewall", "")
		if out.Trial > 0 {
			return said("The new rules are on trial for one minute. Press Keep, or the old rules come back.", "Yeni kurallar bir dakikalığına denemede. “Kalsın” düğmesine basın, yoksa eski kurallar geri gelir."), nil
		}
		return said("Saved.", "Kaydedildi."), nil
	})
	s.do(admin, "/security/confirm", func(r *req) (*Done, error) {
		return said("The new rules stay.", "Yeni kurallar kalıcı oldu."), r.call("firewall.confirm", nil, nil)
	})
	s.do(admin, "/security/:what", func(r *req) (*Done, error) {
		var in struct {
			IP string `json:"ip"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if w := r.Param("what"); w != "ban" && w != "unban" {
			return nil, core.ErrNotFound
		}
		r.P.Audit(r.Request.Context(), r.U, "firewall", r.Param("what")+" "+in.IP)
		return said("Done.", "Tamam."), r.call("firewall."+r.Param("what"), in, nil)
	})
	s.get(admin, "/settings", "settings", func(r *req) (any, error) {
		ctx := r.Request.Context()
		far := r.P.Far(ctx)
		if far == nil {
			far = &engine.Far{}
		}
		far.Secret = ""
		post := r.P.Post(ctx)
		post.Password = ""
		letters, err := r.P.Letters(ctx, 20)
		if err != nil {
			return nil, err
		}
		return gin.H{"nameservers": strings.Join(r.P.NameServers(ctx), "\n"), "far": far, "hostname": r.P.Setting(ctx, "hostname:1"), "version": brand.Version, "database": r.P.Kept(), "post": post, "can_post": r.P.CanPost(ctx), "letters": letters, "door": r.P.Door()}, nil
	})
	s.do(admin, "/settings", func(r *req) (*Done, error) {
		var in struct {
			NS []string `json:"nameservers"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		for i, n := range in.NS {
			var err error
			if in.NS[i], err = core.Domain("nameservers", n); err != nil {
				return nil, err
			}
		}
		r.P.Audit(r.Request.Context(), r.U, "settings", "nameservers")
		return said("Saved.", "Kaydedildi."), r.P.SetSetting(r.Request.Context(), "nameservers", strings.Join(in.NS, " "))
	})
	s.do(admin, "/settings/post", func(r *req) (*Done, error) {
		ctx := r.Request.Context()
		in := r.P.Post(ctx)
		in.Password = ""
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if err := r.P.SetPost(ctx, r.U, in); err != nil {
			return nil, err
		}
		r.P.Audit(ctx, r.U, "settings", "post "+in.Host)
		if err := r.P.TryPost(ctx, r.U); err != nil {
			return nil, err
		}
		return said("Saved. A test letter to "+r.U.Email+" was taken.", "Kaydedildi. "+r.U.Email+" adresine deneme iletisi gönderildi."), nil
	})
	s.do(admin, "/settings/storage", func(r *req) (*Done, error) {
		var in engine.Far
		if err := r.read(&in); err != nil {
			return nil, err
		}
		r.P.Audit(r.Request.Context(), r.U, "settings", "storage")
		return said("Saved.", "Kaydedildi."), r.P.SetFar(r.Request.Context(), in)
	})
}

// portLine reads "8080", "8080/udp" or "6000-6100/tcp Games".
func portLine(l string) (p core.Port, err error) {
	bad := core.Bad("open", core.Tf("%q is not a port. Write 8080, 8080/udp or 6000-6100/tcp.", "%q bir port değil. 8080, 8080/udp ya da 6000-6100/tcp yazın.", l))
	l, p.Note, _ = strings.Cut(strings.TrimSpace(l), " ")
	l, p.Proto, _ = strings.Cut(l, "/")
	if p.Proto == "" {
		p.Proto = "tcp"
	}
	from, to, ranged := strings.Cut(l, "-")
	if p.Number, err = strconv.Atoi(from); err != nil {
		return p, bad
	}
	if ranged {
		if p.To, err = strconv.Atoi(to); err != nil {
			return p, bad
		}
	}
	return p, nil
}

// numbers reads the limits of a form. People write gigabytes; an empty field changes nothing.
func (r *req) numbers(l *core.Limits, wrong core.Text) error {
	if err := r.Request.ParseForm(); err != nil {
		return err
	}
	for _, x := range panel.Fields {
		v := strings.ReplaceAll(strings.TrimSpace(r.Request.PostForm.Get(x.Key)), ",", ".")
		if v == "" {
			continue
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || !(n >= 0 && n <= 1e9) {
			return core.Bad(x.Key, wrong)
		}
		if x.Unit == "MB" {
			n *= 1024
		}
		x.Set(l, int(n))
	}
	return nil
}

// catalog are the programs somebody can install. Most of them need a database.
func catalog(u *panel.User) []panel.App {
	return slices.DeleteFunc(slices.Clone(panel.Catalog), func(a panel.App) bool { return a.DB != "" && slices.Contains(u.Off, panel.PartDatabases) })
}
