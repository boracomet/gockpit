package web

import (
	"html/template"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// appShelf is one group of the shop with its programs.
type appShelf struct {
	Name  string      `json:"name"`
	Title core.Text   `json:"title"`
	Apps  []panel.App `json:"apps"`
}

func shelves() (out []appShelf) {
	for _, g := range panel.AppGroups {
		s := appShelf{Name: g.Name, Title: g.Title}
		for _, a := range panel.Catalog {
			if a.Group == g.Name {
				s.Apps = append(s.Apps, a)
			}
		}
		if len(s.Apps) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// appIcons is one picture for each shelf. The programs have marks of their own makers, which are not ours to copy.
var appIcons = map[string]string{"site": "globe", "shop": "box", "talk": "people", "wiki": "text", "files": "folder", "learn": "star", "work": "list", "numbers": "chart", "auto": "bolt", "tool": "gear", "code": "code"}

// appMark is a plain sign for a program: its first letters on a shape that belongs to its shelf.
func appMark(a panel.App) template.HTML {
	letters := []rune{}
	for i, w := range strings.FieldsFunc(a.Title, func(r rune) bool { return r == ' ' || r == '-' || r == '.' || r == '(' }) {
		if r := []rune(w); i < 2 && len(r) > 0 {
			letters = append(letters, r[0])
		}
	}
	if r := []rune(a.Title); len(letters) == 1 && len(r) > 1 {
		letters = append(letters, r[1])
	}
	return template.HTML(`<span class="mark `+template.HTMLEscapeString(a.Group)+`" aria-hidden="true">`) + template.HTML(template.HTMLEscapeString(string(letters))) + `</span>`
}

// appPage is what the pages of one installation show.
type appPage struct {
	A      panel.Installed  `json:"app"`
	Tab    string           `json:"-"`
	Copies []engine.AppCopy `json:"copies,omitempty"`
	Sites  []panel.Site     `json:"-"`
	Care   *panel.Care      `json:"care,omitempty"`
	Found  []panel.Addon    `json:"found,omitempty"`
	Kind   string           `json:"kind,omitempty"`
	Words  string           `json:"words,omitempty"`
	Checks []panel.Check    `json:"checks,omitempty"`
	Log    []string         `json:"log,omitempty"`
	Error  *core.Text       `json:"error,omitempty"`
}

// WordPress tells whether there are pages for plugins and safety.
func (p appPage) WordPress() bool { return p.A.Of.WordPress() }

func (s *Server) appPage(r *req, tab string) (*appPage, error) {
	a, err := r.P.AppOf(r.Request.Context(), r.U, r.id())
	return &appPage{A: a, Tab: tab}, err
}

func appPath(id int64) string { return "/apps/" + strconv.FormatInt(id, 10) }

func (s *Server) apps() {
	s.get(anyone, "/apps", "apps", func(r *req) (any, error) {
		mine, err := r.P.Apps(r.Request.Context(), r.U, 0)
		if err != nil {
			return nil, err
		}
		return gin.H{"shelves": shelves(), "installed": len(mine)}, nil
	})
	s.get(anyone, "/apps/mine", "apps-mine", func(r *req) (any, error) {
		return r.P.Apps(r.Request.Context(), r.U, 0)
	})
	s.get(anyone, "/apps/new/:name", "app-new", func(r *req) (any, error) {
		ctx := r.Request.Context()
		a, ok := panel.AppByName(r.Param("name"))
		if !ok {
			return nil, core.ErrNotFound
		}
		all, err := r.P.Sites(ctx, r.U, 0)
		if err != nil {
			return nil, err
		}
		fit := []panel.Site{}
		for _, x := range all {
			if !x.Suspended && !x.Over && (x.Kind == a.Kind || x.Kind == core.KindStatic || x.Kind == core.KindPHP) {
				fit = append(fit, x)
			}
		}
		out := gin.H{"app": a, "sites": fit, "tongues": panel.Tongues}
		if r.U.Staff() {
			if out["people"], err = r.P.People(ctx, r.U, ""); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
	s.do(anyone, "/apps", func(r *req) (*Done, error) {
		var in panel.NewApp
		if err := r.read(&in); err != nil {
			return nil, err
		}
		m, err := r.P.AddApp(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		d := said("The program is being installed.", "Program kuruluyor.").to("/apps/mine").task(m.Task).with(m)
		if m.Password != "" {
			d.secret(core.T("User", "Kullanıcı").In(r.U.Locale), m.Admin, core.T("Password", "Parola").In(r.U.Locale), m.Password)
		}
		return d, nil
	})
	s.do(anyone, "/apps/find", func(r *req) (*Done, error) {
		var in struct {
			Site int64 `json:"site"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		all, err := r.P.FindApps(r.Request.Context(), r.U, in.Site)
		if err != nil {
			return nil, err
		}
		if len(all) == 0 {
			return said("There is no other WordPress in your sites.", "Sitelerinizde başka WordPress yok.").with(all), nil
		}
		d := said("This is what was found.", "Bulunanlar.").with(all)
		for _, f := range all {
			what := core.T("is in the list now", "artık listede").In(r.U.Locale)
			if f.App == 0 {
				what = f.Why.In(r.U.Locale)
			}
			d.secret(f.Address, "WordPress "+f.Version+": "+what)
		}
		return d, nil
	})
	s.get(anyone, "/apps/:id", "app", func(r *req) (any, error) {
		ctx := r.Request.Context()
		p, err := s.appPage(r, "")
		if err != nil {
			return nil, err
		}
		if p.Copies, err = r.P.AppCopies(ctx, r.U, p.A.ID); err != nil {
			m := core.AsError(err).Msg
			p.Error = &m
		}
		if !wantsJSON(r.Context) && p.A.Of.Copies {
			all, err := r.P.Sites(ctx, r.U, 0)
			if err != nil {
				return nil, err
			}
			for _, x := range all {
				if x.User == p.A.User && x.Kind == p.A.Kind && !x.Suspended && !x.Over && (x.ID != p.A.Site || p.A.Of.Folder) {
					p.Sites = append(p.Sites, x)
				}
			}
		}
		return p, nil
	})
	s.get(anyone, "/apps/:id/plugins", "app-plugins", func(r *req) (any, error) {
		ctx := r.Request.Context()
		p, err := s.appPage(r, "plugins")
		if err != nil {
			return nil, err
		}
		if p.Care, err = r.P.Care(ctx, r.U, p.A.ID, r.Query("fresh") != ""); err != nil {
			return nil, err
		}
		if p.Kind, p.Words = r.Query("kind"), strings.TrimSpace(r.Query("q")); p.Words != "" {
			if p.Found, err = r.P.Search(ctx, p.Kind, p.Words); err != nil {
				return nil, err
			}
		}
		return p, nil
	})
	s.get(anyone, "/apps/:id/safety", "app-safety", func(r *req) (any, error) {
		p, err := s.appPage(r, "safety")
		if err == nil {
			p.Checks, err = r.P.Safety(r.Request.Context(), r.U, p.A.ID)
		}
		return p, err
	})
	s.get(anyone, "/apps/:id/log", "app-log", func(r *req) (any, error) {
		p, err := s.appPage(r, "log")
		if err != nil {
			return nil, err
		}
		if p.Log, err = r.P.DebugLog(r.Request.Context(), r.U, p.A.ID); err != nil {
			return nil, err
		}
		p.Care, err = r.P.Care(r.Request.Context(), r.U, p.A.ID, false)
		return p, err
	})
	s.do(anyone, "/apps/:id/login", func(r *req) (*Done, error) {
		to, err := r.P.AppLogin(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return said("You are signed in once with this address, within a minute.", "Bu adres bir dakika içinde, bir kez giriş yapar.").to(to).with(gin.H{"address": to}), nil
	})
	s.do(anyone, "/apps/:id/update", func(r *req) (*Done, error) {
		var in struct {
			Release string `json:"release"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		n, err := r.P.UpdateApp(r.Request.Context(), r.U, r.id(), strings.TrimSpace(in.Release))
		return said("The update has begun.", "Güncelleme başladı.").task(n), err
	})
	s.do(anyone, "/apps/:id/auto", func(r *req) (*Done, error) {
		var in struct {
			Auto string `json:"auto"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.AppAuto(r.Request.Context(), r.U, r.id(), in.Auto)
	})
	s.do(anyone, "/apps/:id/password", func(r *req) (*Done, error) {
		var in struct {
			Password string `json:"password"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		name, pw, err := r.P.AppPassword(r.Request.Context(), r.U, r.id(), in.Password)
		if err != nil {
			return nil, err
		}
		return said("The password was changed.", "Parola değişti.").with(gin.H{"admin": name, "password": pw}).secret(core.T("User", "Kullanıcı").In(r.U.Locale), name, core.T("Password", "Parola").In(r.U.Locale), pw), nil
	})
	s.do(anyone, "/apps/:id/copy", func(r *req) (*Done, error) {
		var in panel.CopyTo
		if err := r.read(&in); err != nil {
			return nil, err
		}
		site, n, err := r.P.CopyApp(r.Request.Context(), r.U, r.id(), in)
		return said("The copy is being made.", "Kopya oluşturuluyor.").to("/apps/mine").task(n).with(gin.H{"site": site}), err
	})
	s.do(anyone, "/apps/:id/live", func(r *req) (*Done, error) {
		var in struct {
			DB bool `json:"db"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		n, err := r.P.AppLive(r.Request.Context(), r.U, r.id(), in.DB)
		return said("The test copy takes the place of the live one.", "Deneme kopyası canlının yerine geçiyor.").task(n), err
	})
	s.do(anyone, "/apps/:id/save", func(r *req) (*Done, error) {
		n, err := r.P.SaveApp(r.Request.Context(), r.U, r.id())
		return said("The backup is being made.", "Yedek alınıyor.").task(n), err
	})
	s.do(anyone, "/apps/:id/back", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		n, err := r.P.BackApp(r.Request.Context(), r.U, r.id(), in.Name)
		return said("The backup comes back.", "Yedek geri yükleniyor.").task(n), err
	})
	s.do(anyone, "/apps/:id/forget", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Deleted.", "Silindi."), r.P.ForgetCopy(r.Request.Context(), r.U, r.id(), in.Name)
	})
	s.do(anyone, "/apps/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		n, err := r.P.RemoveApp(r.Request.Context(), r.U, r.id(), in.Confirm)
		return said("The program is being removed.", "Program kaldırılıyor.").to("/apps/mine").task(n), err
	})
	s.do(anyone, "/apps/:id/parts", func(r *req) (*Done, error) {
		var in struct {
			Kind string `json:"kind"`
			Do   string `json:"do"`
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		n, err := r.P.ChangePart(r.Request.Context(), r.U, r.id(), in.Kind, in.Do, in.Name)
		return said("Working on it.", "Yapılıyor.").to(appPath(r.id()) + "/plugins").task(n), err
	})
	s.do(anyone, "/apps/:id/fix", func(r *req) (*Done, error) {
		var in struct {
			Which string `json:"which"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Put right.", "Düzeltildi."), r.P.Fix(r.Request.Context(), r.U, r.id(), in.Which)
	})
	s.do(anyone, "/apps/:id/mode", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
			On   bool   `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.Mode(r.Request.Context(), r.U, r.id(), in.Name, in.On)
	})
}

func appsTitle() core.Text { return core.Text{EN: brand.Name + " Apps", TR: brand.Name + " Apps"} }
