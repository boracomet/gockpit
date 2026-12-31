package web

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// How people get in: password, second step, Google and passkeys, and the addresses of resellers.

const (
	cookieGo   = cookie + "-go"   // on the way to Google
	cookieHalf = cookie + "-half" // the second step is still missing
)

func cookieOf(c *gin.Context, name string) string {
	if t, err := c.Request.Cookie(name); err == nil {
		return t.Value
	}
	return ""
}

// keep holds a sealed ticket for some minutes. Lax, because people come back from another site.
func keep(c *gin.Context, name, value string) {
	life := 600
	if value == "" {
		life = -1
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: life})
}

func (s *Server) entrance(c *gin.Context) panel.Entrance {
	if at, ok := c.Value("entrance").(panel.Entrance); ok {
		return at
	}
	at := s.P.EntranceAt(c.Request.Context(), c.Request.Host, c.Request.TLS != nil)
	c.Set("entrance", at)
	return at
}

func (s *Server) visit(c *gin.Context) panel.Visit {
	return panel.Visit{IP: ip(c), Agent: c.Request.UserAgent(), Entrance: s.entrance(c)}
}

// loginPage shows what somebody can do at this address, and what went wrong.
func (s *Server) loginPage(c *gin.Context, email, next string, err error) {
	at, ctx := s.entrance(c), c.Request.Context()
	d := gin.H{"next": inside(next), "email": email, "error": nil, "google": s.P.GoogleAt(ctx, at), "passkey": at.CanPasskey()}
	status := http.StatusOK
	if err != nil {
		e := core.AsError(err)
		if d["error"], status = e, e.Status; status >= 500 && status != http.StatusBadGateway {
			s.fail(c, err)
			return
		}
	} else if wantsJSON(c) {
		c.JSON(status, gin.H{"name": at.Name, "google": d["google"], "passkey": d["passkey"]})
		return
	}
	if err := s.show(c, status, "login", nil, d); err != nil {
		s.fail(c, err)
	}
}

// entered finishes every way of signing in.
func (s *Server) entered(c *gin.Context, token, next string) {
	setCookie(c, token)
	keep(c, cookieHalf, "")
	if wantsJSON(c) {
		c.JSON(http.StatusOK, Done{OK: true, Go: inside(next)})
		return
	}
	c.Redirect(http.StatusSeeOther, inside(next))
}

// strange runs f for somebody who has not signed in yet.
func (s *Server) strange(f func(r *req) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := s.guard.Check(c.Request); err != nil {
			s.fail(c, core.ErrDenied.With(err))
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<16)
		c.Header("Referrer-Policy", "no-referrer") // the address may hold a secret
		if err := f(&req{Context: c, s: s, P: s.P}); err != nil {
			s.fail(c, err)
		}
	}
}

type keyForm struct {
	auth.Shown
	Code string `json:"code"`
	Next string `json:"next"`
}

func (s *Server) login() {
	s.router.GET("/login", func(c *gin.Context) {
		if s.P.Empty(c.Request.Context()) {
			_ = s.show(c, http.StatusOK, "empty", nil, nil)
			return
		}
		s.loginPage(c, "", c.Query("next"), nil)
	})
	s.router.POST("/login", s.strange(func(r *req) error {
		var in loginForm
		if err := r.read(&in); err != nil {
			return err
		}
		token, err := s.P.SignIn(r.Request.Context(), s.visit(r.Context), panel.Login{Email: in.Email, Password: in.Password, Code: in.Code, Next: inside(in.Next)})
		var half *panel.NeedSecond
		switch {
		case err == nil:
			s.entered(r.Context, token, in.Next)
		case wantsJSON(r.Context):
			return err
		case errors.As(err, &half):
			keep(r.Context, cookieHalf, half.Half)
			r.Redirect(http.StatusSeeOther, "/login/second")
		default:
			s.loginPage(r.Context, in.Email, in.Next, err)
		}
		return nil
	}))
	second := func(r *req, err error) error {
		t := cookieOf(r.Context, cookieHalf)
		n, lost := s.P.Half(r.Request.Context(), s.visit(r.Context), t)
		if lost != nil {
			keep(r.Context, cookieHalf, "")
			if r.Request.Method == http.MethodGet && t == "" {
				r.Redirect(http.StatusSeeOther, "/login")
				return nil
			}
			s.loginPage(r.Context, "", "", lost)
			return nil
		}
		e, status := n.Why, http.StatusOK
		d := gin.H{"phone": n.Phone, "passkey": n.Passkey, "why": n.Why.Msg, "error": nil}
		if err != nil {
			if e = core.AsError(err); e.Status >= 500 {
				return err
			}
			d["error"], status = e, e.Status
		}
		if wantsJSON(r.Context) {
			r.JSON(status, d)
			return nil
		}
		return s.show(r.Context, status, "second", nil, d)
	}
	s.router.GET("/login/second", s.strange(func(r *req) error { return second(r, nil) }))
	s.router.POST("/login/second", s.strange(func(r *req) error {
		var in keyForm
		if err := r.read(&in); err != nil {
			return err
		}
		var key *auth.Shown
		if in.ID != "" {
			key = &in.Shown
		}
		t := cookieOf(r.Context, cookieHalf)
		token, next, err := s.P.FinishHalf(r.Request.Context(), s.visit(r.Context), t, strings.TrimSpace(in.Code), key)
		if err == nil {
			s.entered(r.Context, token, next)
			return nil
		}
		if wantsJSON(r.Context) {
			return err
		}
		return second(r, err)
	}))

	s.router.POST("/login/passkey/start", s.strange(func(r *req) error {
		var in struct {
			Second bool `json:"second"`
		}
		if err := r.read(&in); err != nil {
			return err
		}
		half := ""
		if in.Second {
			half = cookieOf(r.Context, cookieHalf)
		}
		q, err := s.P.AskPasskey(r.Request.Context(), s.visit(r.Context), half)
		if err == nil {
			r.JSON(http.StatusOK, Done{OK: true, Data: q})
		}
		return err
	}))
	s.router.POST("/login/passkey", s.strange(func(r *req) error {
		var in keyForm
		if err := r.read(&in); err != nil {
			return err
		}
		token, err := s.P.PasskeyIn(r.Request.Context(), s.visit(r.Context), in.Shown)
		if err == nil {
			s.entered(r.Context, token, in.Next)
		}
		return err
	}))

	s.router.GET("/login/google", s.strange(func(r *req) error {
		to, t, err := s.P.StartGoogle(r.Request.Context(), s.visit(r.Context), inside(r.Query("next")))
		if err != nil {
			if wantsJSON(r.Context) {
				return err
			}
			s.loginPage(r.Context, "", r.Query("next"), err)
			return nil
		}
		keep(r.Context, cookieGo, t)
		if wantsJSON(r.Context) {
			r.JSON(http.StatusOK, Done{OK: true, Go: to})
			return nil
		}
		r.Redirect(http.StatusSeeOther, to)
		return nil
	}))
	s.router.GET("/login/google/back", s.strange(func(r *req) error {
		ticket := cookieOf(r.Context, cookieGo)
		keep(r.Context, cookieGo, "") // good for one try
		me, _ := s.who(r.Context)
		if me != nil {
			me = me.Self()
		}
		a, err := s.P.BackFromGoogle(r.Request.Context(), me, s.visit(r.Context), ticket, r.Query("state"), r.Query("code"), r.Query("error"))
		switch {
		case err != nil && me != nil: // was connecting an account
			return s.show(r.Context, core.AsError(err).Status, "error", me, core.AsError(err))
		case err != nil && wantsJSON(r.Context):
			return err
		case err != nil:
			s.loginPage(r.Context, "", "", err)
		case a.Connected:
			r.Redirect(http.StatusSeeOther, "/account")
		case a.Half != "":
			keep(r.Context, cookieHalf, a.Half)
			r.Redirect(http.StatusSeeOther, "/login/second")
		default:
			s.entered(r.Context, a.Token, a.Next)
		}
		return nil
	}))
	// A link from a program where the person has signed in already, such as a shop
	byLink := func(r *req, word string) error {
		a, err := s.P.ByLink(r.Request.Context(), s.visit(r.Context), word)
		switch {
		case err != nil && wantsJSON(r.Context):
			return err
		case err != nil:
			s.loginPage(r.Context, "", "", err)
		case a.Half != "":
			keep(r.Context, cookieHalf, a.Half)
			r.Redirect(http.StatusSeeOther, "/login/second")
		default:
			s.entered(r.Context, a.Token, a.Next)
		}
		return nil
	}
	s.router.GET("/login/link", s.strange(func(r *req) error {
		word := r.Query("word")
		me, _ := s.known(r.Context)
		if me == nil {
			return byLink(r, word)
		}
		// Somebody is signed in here. Nobody becomes another person without being asked.
		switch to, next := s.P.LinkFor(word); {
		case to == 0:
			s.loginPage(r.Context, "", "", panel.ErrLink)
		case to == me.ID && me.By == nil:
			r.Redirect(http.StatusSeeOther, next)
		default:
			return s.show(r.Context, http.StatusOK, "link", nil, gin.H{"me": cmp.Or(me.Name, me.Email), "to": s.P.Called(r.Request.Context(), to), "word": word})
		}
		return nil
	}))
	s.router.POST("/login/link", s.strange(func(r *req) error {
		var in struct {
			Word string `json:"word"`
		}
		if err := r.read(&in); err != nil {
			return err
		}
		return byLink(r, in.Word)
	}))
	// The picture of a reseller or of the whole panel, by its stamp
	s.router.GET("/brand/logo", func(c *gin.Context) {
		s.picture(c, cmp.Or(c.Request.URL.RawQuery, s.entrance(c).Logo))
	})
	// The colours that come from the one somebody chose. They depend on nothing but the address.
	s.router.GET("/brand/colour/:hex", func(c *gin.Context) {
		v, err := core.Colour("colour", c.Param("hex"))
		if err != nil || v == "" {
			s.fail(c, core.ErrNotFound)
			return
		}
		x := core.ShadesOf(v)
		out := ":root {\n"
		for _, l := range []struct {
			name string
			of   [2]string
		}{{"fill", x.Fill}, {"press", x.Press}, {"link", x.Link}, {"sky", x.Sky}} {
			out += "\t--" + l.name + ": light-dark(" + l.of[0] + ", " + l.of[1] + ");\n"
		}
		c.Header("Cache-Control", "public, max-age=31536000, immutable") // the page asks with the number of this version
		c.Data(http.StatusOK, "text/css; charset=utf-8", []byte(out+"}\n"))
	})
}

func (s *Server) picture(c *gin.Context, stamp string) {
	b, err := s.P.Logo(c.Request.Context(), stamp)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.Header("Cache-Control", "private, max-age=31536000, immutable") // its address changes with it
	c.Data(http.StatusOK, "image/png", b)
}

// mustSecond are the addresses that somebody without a second step can still use when they have to have one.
var mustSecond = map[string]bool{"/account/second": true, "/account/2fa/start": true, "/account/2fa/confirm": true, "/account/passkeys/start": true, "/account/passkeys": true, "/logout": true}

var errOwes = &core.Error{Status: 403, Code: "second_step_needed", Msg: core.T("Set up the second step of your sign-in first.", "Önce girişinizin ikinci adımını kurun.")}

// owes leads somebody who has to set up a second step to the page for it, and tells whether it did.
func (s *Server) owes(c *gin.Context, u *panel.User) bool {
	if mustSecond[c.FullPath()] || !s.P.Owes(c.Request.Context(), u.Self()) {
		return false
	}
	if wantsJSON(c) || c.Request.Method != http.MethodGet {
		s.fail(c, errOwes)
	} else {
		c.Redirect(http.StatusSeeOther, "/account/second")
	}
	return true
}

// ways are the parts of the account page about getting in.
func (s *Server) ways(r *req, out gin.H) error {
	ctx, at := r.Request.Context(), s.entrance(r.Context)
	keys, err := r.P.Passkeys(ctx, r.U)
	if err != nil {
		return err
	}
	out["passkeys"], out["can_passkey"], out["here"], out["codes"] = keys, at.CanPasskey(), at.Host, r.P.CodesLeft(ctx, r.U)
	out["behind"] = r.U.OfAdmin() && r.P.Door() != core.DoorOpen // where the panel has a number and no name
	out["google"], out["google_on"] = r.P.GoogleLinkOf(ctx, r.U), r.P.GoogleAt(ctx, at)
	return nil
}

func (s *Server) accountWays() {
	s.get(anyone, "/account/second", "duty", func(r *req) (any, error) {
		out := gin.H{"me": r.U, "owes": r.P.Owes(r.Request.Context(), r.U)}
		if out["owes"] == false && !wantsJSON(r.Context) {
			r.Redirect(http.StatusSeeOther, "/account")
			return nil, nil
		}
		return out, s.ways(r, out)
	})
	type password struct {
		Password string `json:"password"`
	}
	s.do(anyone, "/account/2fa/codes", func(r *req) (*Done, error) {
		var in password
		if err := r.read(&in); err != nil {
			return nil, err
		}
		codes, err := r.P.NewCodes(r.Request.Context(), r.U, in.Password)
		return said("Keep these codes in a safe place. The old ones no longer work.", "Bu kodları güvenli bir yerde saklayın. Eskileri artık çalışmaz.").secret("", strings.Join(codes, "\n")).to("/account"), err
	})
	s.do(anyone, "/account/passkeys/start", func(r *req) (*Done, error) {
		var in password
		if err := r.read(&in); err != nil {
			return nil, err
		}
		q, err := r.P.StartPasskey(r.Request.Context(), r.U, s.entrance(r.Context), in.Password)
		return said("", "").with(q), err
	})
	s.do(anyone, "/account/passkeys", func(r *req) (*Done, error) {
		var in struct {
			auth.Made
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		codes, err := r.P.AddPasskey(r.Request.Context(), r.U, s.entrance(r.Context), in.Name, in.Made)
		if err != nil {
			return nil, err
		}
		if codes == nil {
			return said("The passkey is ready.", "Geçiş anahtarı hazır.").to("/account"), nil
		}
		return said("The passkey is ready. Keep these codes in a safe place: each one lets you in once when your device is gone.", "Geçiş anahtarı hazır. Bu kodları güvenli bir yerde saklayın: cihazınız yanınızda değilken her biri bir kez giriş sağlar.").secret("", strings.Join(codes, "\n")).to("/account"), nil
	})
	s.do(anyone, "/account/passkeys/:id", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi.").to("/account"), r.P.RenamePasskey(r.Request.Context(), r.U, r.id(), in.Name)
	})
	s.do(anyone, "/account/passkeys/:id/remove", func(r *req) (*Done, error) {
		var in password
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("This passkey no longer opens your account.", "Bu geçiş anahtarı artık hesabınızı açmıyor.").to("/account"), r.P.RemovePasskey(r.Request.Context(), r.U, r.id(), in.Password)
	})
	s.do(anyone, "/account/google", func(r *req) (*Done, error) {
		var in password
		if err := r.read(&in); err != nil {
			return nil, err
		}
		to, t, err := r.P.ConnectGoogle(r.Request.Context(), r.U, s.visit(r.Context), in.Password)
		if err != nil {
			return nil, err
		}
		keep(r.Context, cookieGo, t)
		return said("", "").to(to), nil
	})
	s.do(anyone, "/account/google/remove", func(r *req) (*Done, error) {
		var in password
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Google no longer opens your account.", "Google artık hesabınızı açmıyor.").to("/account"), r.P.DropGoogle(r.Request.Context(), r.U, in.Password)
	})
}

// addressRow is an address with what one wants to know about it at first sight.
type addressRow struct {
	panel.Address
	URL    string `json:"url"`
	Ready  bool   `json:"ready"`
	Google bool   `json:"google"`
}

func (s *Server) addressRow(ctx context.Context, a panel.Address) addressRow {
	return addressRow{a, s.P.At(a), a.CertUntil > time.Now().Unix(), s.P.GoogleOn(ctx, a.ID)}
}

// whose is the reseller somebody changes something for: themselves, or the one an administrator names.
func whose(r *req, id int64) int64 {
	if r.U.Role == panel.Reseller {
		return r.U.ID
	}
	return id
}

func (s *Server) signin() {
	s.get(staff, "/signin", "signin", func(r *req) (any, error) {
		ctx := r.Request.Context()
		all, err := r.P.Addresses(ctx, r.U)
		if err != nil {
			return nil, err
		}
		rows := []addressRow{}
		for _, a := range all {
			rows = append(rows, s.addressRow(ctx, a))
		}
		out := gin.H{"addresses": rows, "may_add": r.P.MayAdd(ctx, r.U)}
		if r.U.Role == panel.Reseller {
			out["reseller"] = r.P.Reseller(ctx, r.U.ID)
			return out, nil
		}
		out["brand"] = r.P.Mine(ctx, 0)
		host := r.P.Setting(ctx, "hostname:1")
		out["panel"], out["duty"] = gin.H{"name": host, "google": r.P.GoogleOn(ctx, 0)}, r.P.Duty(ctx)
		people, err := r.P.People(ctx, r.U, "")
		resellers := []gin.H{}
		for _, x := range people {
			if x.Role == panel.Reseller {
				resellers = append(resellers, gin.H{"id": x.ID, "name": cmp.Or(x.Name, x.Email), "email": x.Email})
			}
		}
		out["resellers"] = resellers
		return out, err
	})
	s.do(staff, "/signin/addresses", func(r *req) (*Done, error) {
		var in struct {
			User int64  `json:"user"`
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		a, task, err := r.P.AddAddress(r.Request.Context(), r.U, whose(r, in.User), in.Name)
		if err != nil {
			return nil, err
		}
		return said("Added. Now we look whether the name leads here.", "Eklendi. Şimdi adın buraya gelip gelmediğine bakıyoruz.").with(gin.H{"address": s.addressRow(r.Request.Context(), a), "task": task}).to("/signin/" + strconv.FormatInt(a.ID, 10)), nil
	})
	s.get(staff, "/signin/:id", "address", func(r *req) (any, error) {
		ctx := r.Request.Context()
		g, err := r.P.GoogleOf(ctx, r.U, r.id())
		if err != nil || r.Param("id") != strconv.FormatInt(r.id(), 10) {
			return nil, cmp.Or(err, error(core.ErrNotFound))
		}
		out := gin.H{"id": r.id(), "google": g}
		if r.id() == 0 {
			out["name"] = r.P.Setting(ctx, "hostname:1")
			return out, nil
		}
		a, err := r.P.Address(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		row := s.addressRow(ctx, a)
		out["name"], out["address"] = a.Name, row
		if r.Query("part") == "" {
			out["record"] = r.P.Record(ctx, a.Name)
		}
		return out, nil
	})
	s.do(staff, "/signin/:id/check", func(r *req) (*Done, error) {
		id, err := r.P.CheckAddress(r.Request.Context(), r.U, r.id())
		return said("Looking.", "Bakılıyor.").task(id), err
	})
	s.do(staff, "/signin/:id/remove", func(r *req) (*Done, error) {
		return said("The address is gone.", "Adres kaldırıldı.").to("/signin"), r.P.RemoveAddress(r.Request.Context(), r.U, r.id())
	})
	s.do(staff, "/signin/:id/google", func(r *req) (*Done, error) {
		var in struct {
			Client string `json:"client"`
			Secret string `json:"secret"`
			ByMail bool   `json:"by_mail"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved. The sign-in page now offers Google.", "Kaydedildi. Giriş sayfasında artık Google da var."), r.P.SetGoogle(r.Request.Context(), r.U, r.id(), in.Client, in.Secret, in.ByMail)
	})
	s.do(staff, "/signin/:id/google/off", func(r *req) (*Done, error) {
		return said("Sign-in with Google is off here.", "Burada Google ile giriş kapalı."), r.P.StopGoogle(r.Request.Context(), r.U, r.id())
	})
	s.do(admin, "/signin/duty", func(r *req) (*Done, error) {
		var in struct {
			Who string `json:"who"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetDuty(r.Request.Context(), r.U, in.Who)
	})
	type choice struct {
		User int64  `json:"user"`
		On   bool   `json:"on"`
		Name string `json:"name"`
	}
	s.do(staff, "/signin/customers", func(r *req) (*Done, error) {
		var in choice
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetCustomerDuty(r.Request.Context(), r.U, whose(r, in.User), in.On)
	})
	s.do(staff, "/signin/brand", func(r *req) (*Done, error) {
		var in struct {
			User   int64   `json:"user"`
			Name   *string `json:"name"` // what is left out stays
			Colour *string `json:"colour"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if f := r.Request.PostForm; f.Has("name") {
			in.Name = new(f.Get("name"))
			if f.Has("_own") { // a field for colours cannot be empty, so there is a box beside it
				in.Colour = new("")
				if f.Get("own") == "on" {
					in.Colour = new(f.Get("colour"))
				}
			}
		}
		ctx, id, err := r.Request.Context(), whose(r, in.User), error(nil)
		if in.Name != nil {
			err = r.P.SetBrand(ctx, r.U, id, *in.Name)
		}
		if err == nil && in.Colour != nil {
			err = r.P.SetColour(ctx, r.U, id, *in.Colour)
		}
		return said("Saved.", "Kaydedildi."), err
	})
	s.do(staff, "/signin/logo/remove", func(r *req) (*Done, error) {
		var in choice
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The logo is gone.", "Logo kaldırıldı."), r.P.DropLogo(r.Request.Context(), r.U, whose(r, in.User))
	})
	named := func(r *req) int64 {
		id, _ := strconv.ParseInt(r.Query("user"), 10, 64)
		return whose(r, id)
	}
	s.router.PUT("/signin/logo", s.in(staff, func(r *req) error {
		raw, err := io.ReadAll(http.MaxBytesReader(r.Writer, r.Request.Body, panel.MostLogo+1))
		if err != nil {
			return err
		}
		if err := r.P.SetLogo(r.Request.Context(), r.U, named(r), raw); err != nil {
			return err
		}
		r.JSON(http.StatusOK, Done{OK: true, Message: core.T("The logo is in place.", "Logo yerinde.").In(r.U.Locale)})
		return nil
	}))
	s.get(staff, "/signin/logo", "", func(r *req) (any, error) {
		id := named(r)
		if r.U.Role != panel.Admin || id != 0 {
			if _, err := r.P.ResellerOf(r.Request.Context(), r.U, id); err != nil {
				return nil, err
			}
		}
		s.picture(r.Context, r.P.Mine(r.Request.Context(), id).Logo)
		return nil, nil
	})
	s.do(admin, "/customers/:id/addresses", func(r *req) (*Done, error) {
		var in choice
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.LetAdd(r.Request.Context(), r.U, r.id(), in.On)
	})
	s.do(staff, "/customers/:id/second/remove", func(r *req) (*Done, error) {
		return said("The password alone opens this account again.", "Bu hesabı yeniden yalnızca parola açıyor."), r.P.DropSecond(r.Request.Context(), r.U, r.id())
	})
}
