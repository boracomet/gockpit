package web

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

const boxCookie = cookie + "-mailbox"

func setBoxCookie(c *gin.Context, token string) {
	life := 0
	if token == "" {
		life = -1
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: boxCookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: life})
}

// boxActs are what the owner of a mailbox can do with it on the small page, and whoever looks after the domain on the
// page of the mailbox.
var boxActs = map[string]func(r *req, b *panel.Box) (*Done, error){
	"password": func(r *req, b *panel.Box) (*Done, error) {
		var in struct {
			Old      string `json:"old"`
			Password string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The new password is set. Type it into your phone and mail program too.", "Yeni parola kaydedildi. Telefonunuza ve posta programınıza da yazın."), r.P.BoxPassword(r.Request.Context(), b, in.Old, in.Password)
	},
	"away": func(r *req, b *panel.Box) (*Done, error) {
		var in panel.Away
		if err := r.read(&in); err != nil {
			return nil, err
		}
		d := said("The automatic answer is off.", "Otomatik yanıt kapalı.")
		if in.On {
			d = said("The automatic answer is on.", "Otomatik yanıt açık.")
		}
		return d, r.P.BoxAway(r.Request.Context(), b, in)
	},
	"spam": func(r *req, b *panel.Box) (*Done, error) {
		in := b.Spam
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved. It counts for mail that comes from now on.", "Kaydedildi. Bundan sonra gelen postalar için geçerli."), r.P.BoxSpam(r.Request.Context(), b, in)
	},
	"filters": func(r *req, b *panel.Box) (*Done, error) {
		var in core.MailFilter
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The filter is on for mail that comes from now on.", "Süzgeç bundan sonra gelen postalar için açık."), r.P.AddFilter(r.Request.Context(), b, in)
	},
	"filters/remove": func(r *req, b *panel.Box) (*Done, error) {
		var in struct {
			N   int    `json:"n"`
			Has string `json:"has"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The filter is gone.", "Süzgeç silindi."), r.P.RemoveFilter(r.Request.Context(), b, in.N, in.Has)
	},
}

// boxPage is what both pages show.
func (s *Server) boxPage(r *req, b *panel.Box, at string) (gin.H, error) {
	place, err := s.P.MailPlace(r.Request.Context(), b.Domain)
	return gin.H{"box": b, "domain": b.Domain, "place": place, "at": at, "own": b.By == nil}, err
}

func (s *Server) openBox(r *req, b *panel.Box) error {
	to, err := s.P.OpenBox(r.Request.Context(), b, s.address(r.Context))
	if err != nil {
		return err
	}
	r.Header("Referrer-Policy", "no-referrer")
	if wantsJSON(r.Context) {
		r.JSON(http.StatusOK, gin.H{"url": to})
		return nil
	}
	r.Redirect(http.StatusSeeOther, to)
	return nil
}

func (s *Server) mailbox() {
	const at = "/mail/:id/boxes/:box"
	box := func(r *req) (*panel.Box, error) {
		return r.P.MailBox(r.Request.Context(), r.U, r.id(), r.num("box"))
	}
	s.get(anyone, at, "mail-box", func(r *req) (any, error) {
		b, err := box(r)
		if err != nil {
			return nil, err
		}
		return s.boxPage(r, b, r.Request.URL.Path)
	})
	s.router.GET(at+"/open", s.in(anyone, func(r *req) error {
		if r.U.ReadOnly {
			return core.ErrDenied
		}
		b, err := box(r)
		if err != nil {
			return err
		}
		return s.openBox(r, b)
	}))
	s.do(anyone, at+"/size", func(r *req) (*Done, error) {
		b, err := box(r)
		if err != nil {
			return nil, err
		}
		in := struct {
			Quota int  `json:"quota"`
			Off   bool `json:"off"`
		}{b.Quota, b.Off}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.BoxSize(r.Request.Context(), b, in.Quota, in.Off)
	})
	for name, f := range boxActs {
		s.do(anyone, at+"/"+name, func(r *req) (*Done, error) {
			b, err := box(r)
			if err != nil {
				return nil, err
			}
			return f(r, b)
		})
		s.owner(http.MethodPost, "/mailbox/"+name, func(r *req, b *panel.Box) error {
			d, err := f(r, b)
			if err != nil {
				return err
			}
			d.OK, d.Message = true, d.msg.In(language(r.Context))
			if wantsJSON(r.Context) {
				r.JSON(http.StatusOK, d)
			} else {
				r.Redirect(http.StatusSeeOther, "/mailbox")
			}
			return nil
		})
	}

	// The small page for the owner of a mailbox, who needs no account here
	type login struct {
		Address  string `json:"address"`
		Password string `json:"password"`
	}
	s.open(http.MethodGet, "/mailbox/login", "mailbox-login", func(*req) (any, *Done, error) { return login{}, nil, nil })
	s.open(http.MethodPost, "/mailbox/login", "mailbox-login", func(r *req) (any, *Done, error) {
		var in login
		if err := r.read(&in); err != nil {
			return in, nil, err
		}
		token, err := s.P.BoxSignIn(r.Request.Context(), in.Address, in.Password, ip(r.Context))
		in.Password = ""
		if err != nil {
			return in, nil, err
		}
		setBoxCookie(r.Context, token)
		return in, said("You are signed in.", "Giriş yaptınız.").to("/mailbox"), nil
	})
	s.open(http.MethodGet, "/mailbox/in", "mailbox-login", func(r *req) (any, *Done, error) {
		n, _ := strconv.ParseInt(r.Query("server"), 10, 64)
		token, err := s.P.BoxBack(r.Request.Context(), n, r.Query("code"), ip(r.Context))
		if err != nil {
			return login{}, nil, err
		}
		setBoxCookie(r.Context, token)
		return login{}, said("You are signed in.", "Giriş yaptınız.").to("/mailbox"), nil
	})
	s.owner(http.MethodGet, "/mailbox", func(r *req, b *panel.Box) error {
		d, err := s.boxPage(r, b, "/mailbox")
		if err != nil {
			return err
		}
		if wantsJSON(r.Context) {
			r.JSON(http.StatusOK, d)
			return nil
		}
		return s.show(r.Context, http.StatusOK, "mailbox", nil, d)
	})
	s.owner(http.MethodGet, "/mailbox/open", s.openBox)
	s.owner(http.MethodPost, "/mailbox/logout", func(r *req, b *panel.Box) error {
		setBoxCookie(r.Context, "")
		if err := s.P.BoxSignOut(r.Request.Context(), b); err != nil {
			return err
		}
		if wantsJSON(r.Context) {
			d := said("You are signed out.", "Çıkış yaptınız.").to("/mailbox/login")
			d.OK, d.Message = true, d.msg.In(language(r.Context))
			r.JSON(http.StatusOK, d)
			return nil
		}
		r.Redirect(http.StatusSeeOther, "/mailbox/login")
		return nil
	})
}

// owner runs f for somebody who is signed in to one mailbox, which opens nothing else of the panel.
func (s *Server) owner(method, path string, f func(r *req, b *panel.Box) error) {
	s.router.Handle(method, path, func(c *gin.Context) {
		if err := s.guard.Check(c.Request); err != nil {
			s.fail(c, core.ErrDenied.With(err))
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<17)
		token, _ := c.Cookie(boxCookie)
		b, err := s.P.BoxBySession(c.Request.Context(), token, ip(c))
		if err != nil {
			if core.AsError(err).Status == http.StatusUnauthorized && method == http.MethodGet && !wantsJSON(c) {
				c.Redirect(http.StatusSeeOther, "/mailbox/login")
				return
			}
			s.fail(c, err)
			return
		}
		if err := f(&req{Context: c, s: s, P: s.P}, b); err != nil {
			s.fail(c, err)
		}
	})
}
